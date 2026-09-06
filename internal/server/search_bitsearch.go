package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"
)

const (
	bitSearchAPI          = "https://bitsearch.eu/api/v1/search"
	bitSearchPageLimit    = 20
	bitSearchQuotaReserve = 5
)

func (s *Server) searchBitSearch(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	s.bitSearchOnce.Do(func() {
		s.bitSearchLimiter = rate.NewLimiter(rate.Every(2*time.Second), 1)
	})
	// Serialize requests so a newly established quota window never overlooks
	// outstanding requests whose responses have not arrived yet.
	return s.cachedProviderSearchLimited(ctx, "bitsearch", query, page, time.Hour, 1, func(operationCtx context.Context) ([]searchResult, bool, error) {
		if err := s.bitSearchLimiter.Wait(operationCtx); err != nil {
			return nil, false, err
		}
		if !s.reserveBitSearchQuota() {
			return nil, false, errProviderQuotaUnavailable
		}
		params := url.Values{
			"q": {query}, "page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(searchPageSize)},
			"sort": {"seeders"}, "order": {"desc"},
		}
		data, headers, status, err := s.fetchBitSearch(operationCtx, bitSearchAPI+"?"+params.Encode())
		s.updateBitSearchQuota(headers, status)
		if err != nil {
			return nil, false, err
		}
		if status != http.StatusOK {
			if status == http.StatusTooManyRequests {
				return nil, false, errProviderQuotaUnavailable
			}
			return nil, false, errors.New("BitSearch request failed")
		}
		var response struct {
			Success bool `json:"success"`
			Results []struct {
				InfoHash string `json:"infohash"`
				Title    string `json:"title"`
				Size     int64  `json:"size"`
				Category *int   `json:"category"`
				Seeders  int    `json:"seeders"`
				Leechers int    `json:"leechers"`
				Created  string `json:"createdAt"`
				Updated  string `json:"updatedAt"`
			} `json:"results"`
			Pagination struct {
				Page    int  `json:"page"`
				HasNext bool `json:"hasNext"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(data, &response); err != nil || !response.Success {
			return nil, false, errors.New("invalid BitSearch response")
		}
		results := make([]searchResult, 0, min(len(response.Results), searchPageSize))
		for _, item := range response.Results {
			if len(results) == searchPageSize {
				break
			}
			name := boundedSearchValue(item.Title, 500)
			magnet := magnetFromHash(item.InfoHash, name)
			if name == "" || magnet == "" {
				continue
			}
			published := item.Created
			if published == "" {
				published = item.Updated
			}
			seeders, leechers := max(item.Seeders, 0), max(item.Leechers, 0)
			var categories []int
			if item.Category != nil {
				categories = bitSearchResultCategories(*item.Category)
			}
			results = append(results, searchResult{
				Name: name, Provider: "BitSearch", Magnet: magnet,
				Size: max(item.Size, 0), Seeders: &seeders, Leechers: &leechers,
				Published:  parseSearchDate(published),
				Categories: categories,
			})
		}
		return results, page < bitSearchPageLimit && response.Pagination.HasNext, nil
	})
}

func (s *Server) reserveBitSearchQuota() bool {
	s.bitSearchMu.Lock()
	defer s.bitSearchMu.Unlock()
	if s.bitSearchQuotaKnown && time.Now().UTC().After(s.bitSearchReset) {
		s.bitSearchQuotaKnown = false
	}
	if !s.bitSearchQuotaKnown {
		return true
	}
	if s.bitSearchRemaining <= bitSearchQuotaReserve {
		return false
	}
	s.bitSearchRemaining--
	return true
}

func (s *Server) updateBitSearchQuota(headers http.Header, status int) {
	limit, limitErr := strconv.Atoi(strings.TrimSpace(headers.Get("X-RateLimit-Limit")))
	remaining, remainingErr := strconv.Atoi(strings.TrimSpace(headers.Get("X-RateLimit-Remaining")))
	reset, resetErr := parseBitSearchReset(headers.Get("X-RateLimit-Reset"))
	s.bitSearchMu.Lock()
	defer s.bitSearchMu.Unlock()
	if limitErr == nil {
		s.bitSearchLimit = max(limit, 0)
	}
	if remainingErr == nil && resetErr == nil {
		reset = reset.UTC()
		remaining = max(remaining, 0)
		switch {
		case !s.bitSearchQuotaKnown || reset.After(s.bitSearchReset):
			s.bitSearchQuotaKnown = true
			s.bitSearchRemaining = remaining
			s.bitSearchReset = reset
		case reset.Equal(s.bitSearchReset):
			s.bitSearchRemaining = min(s.bitSearchRemaining, remaining)
		}
	} else if status == http.StatusTooManyRequests {
		s.bitSearchQuotaKnown = true
		s.bitSearchRemaining = 0
		if !s.bitSearchReset.After(time.Now().UTC()) {
			s.bitSearchReset = time.Now().UTC().Add(24 * time.Hour)
		}
	}
}

func parseBitSearchReset(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if unixSeconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		return time.Unix(unixSeconds, 0).UTC(), nil
	}
	return time.Parse(time.RFC3339, value)
}

func (s *Server) fetchBitSearch(ctx context.Context, address string) ([]byte, http.Header, int, error) {
	return s.fetchProviderData(ctx, address, maxSearchResponseBytes, "bitsearch.eu")
}
