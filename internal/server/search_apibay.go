package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	apibayAPI       = "https://apibay.org/q.php"
	apibayPageLimit = maxCachedProviderResults / searchPageSize
)

func (s *Server) searchAPIBay(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	results, _, err := s.cachedProviderSearch(ctx, "apibay", query, 1, 15*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		params := url.Values{"q": {query}}
		if categories := apibayNativeCategories(selectedSearchCategories(operationCtx)); categories != "" {
			params.Set("cat", categories)
		}
		data, err := s.fetchProviderBytes(operationCtx, apibayAPI+"?"+params.Encode(), maxSearchResponseBytes, "apibay.org")
		if err != nil {
			return nil, false, err
		}
		var payload []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			InfoHash string `json:"info_hash"`
			Category string `json:"category"`
			Size     string `json:"size"`
			Seeders  string `json:"seeders"`
			Leechers string `json:"leechers"`
			Added    string `json:"added"`
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			return nil, false, errors.New("invalid APIBay response")
		}
		results := make([]searchResult, 0, min(len(payload), maxCachedProviderResults))
		for _, item := range payload {
			if len(results) == maxCachedProviderResults {
				break
			}
			if item.ID == "0" {
				continue
			}
			name := boundedSearchValue(item.Name, 500)
			magnet := magnetFromHash(item.InfoHash, name)
			if name == "" || magnet == "" {
				continue
			}
			seeders, leechers := parseNonnegativeInt(item.Seeders), parseNonnegativeInt(item.Leechers)
			results = append(results, searchResult{
				Name: name, Provider: "APIBay", Magnet: magnet,
				Size: parseNonnegativeInt64(item.Size), Seeders: &seeders, Leechers: &leechers,
				Published:  unixSearchDate(parseNonnegativeInt64(item.Added)),
				Categories: apibaySearchCategories(item.Category),
			})
		}
		return results, false, nil
	})
	if err != nil {
		return nil, false, err
	}
	results, more := paginateSearchResults(filterSearchResults(results, selectedSearchCategories(ctx)), page)
	return results, more, nil
}

func parseNonnegativeInt(value string) int {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || parsed < 0 {
		return 0
	}
	return parsed
}

func parseNonnegativeInt64(value string) int64 {
	parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || parsed < 0 {
		return 0
	}
	return parsed
}
