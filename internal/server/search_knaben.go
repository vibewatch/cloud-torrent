package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	knabenAPI          = "https://api.knaben.org/v1"
	knabenCacheEntries = 128
	knabenCacheTTL     = 5 * time.Minute
	knabenInflightMax  = 8
)

type knabenProvider struct {
	limiter        *rate.Limiter
	mu             sync.Mutex
	cache          map[string]knabenCacheEntry
	inflight       map[string]*knabenCall
	acquireRequest func(context.Context) (func(), error)
	acquire        func(context.Context) error
	release        func()
	postJSON       func(context.Context, string, []byte, int64, ...string) ([]byte, int, error)
	isCoolingDown  func() bool
}

type knabenCacheEntry struct {
	results []searchResult
	more    bool
	expires time.Time
}

type knabenCall struct {
	done    chan struct{}
	results []searchResult
	more    bool
	err     error
}

func (s *Server) knabenSearchProvider() *knabenProvider {
	s.knabenOnce.Do(func() {
		s.knaben = &knabenProvider{
			limiter:        rate.NewLimiter(rate.Every(2*time.Second), 1),
			cache:          make(map[string]knabenCacheEntry),
			inflight:       make(map[string]*knabenCall),
			acquireRequest: s.acquireProviderRequest,
			postJSON:       s.postProviderJSON,
			isCoolingDown:  func() bool { return s.providerHostCoolingDown("api.knaben.org") },
		}
	})
	return s.knaben
}

func (s *Server) searchKnaben(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.knabenSearchProvider().search(ctx, s.httpClient(), query, page)
}

func (provider *knabenProvider) clearCache() {
	if provider == nil {
		return
	}
	provider.mu.Lock()
	clear(provider.cache)
	provider.mu.Unlock()
}

func (provider *knabenProvider) search(ctx context.Context, client *http.Client, query string, page int) ([]searchResult, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	cacheKey := strings.ToLower(strings.TrimSpace(query)) + "\x00" + strconv.Itoa(page)
	if categories := selectedSearchCategories(ctx); len(categories) != 0 {
		cacheKey += "\x00categories:" + searchCategoryKey(categories)
	}
	now := time.Now()
	bypass := shouldBypassSearchCache(ctx)
	provider.mu.Lock()
	if !bypass {
		if cached, ok := provider.cache[cacheKey]; ok && now.Before(cached.expires) {
			results := append([]searchResult(nil), cached.results...)
			provider.mu.Unlock()
			return results, cached.more, nil
		}
	}
	if call, ok := provider.inflight[cacheKey]; ok {
		provider.mu.Unlock()
		return waitForKnabenCall(ctx, call)
	}
	if len(provider.inflight) >= knabenInflightMax {
		provider.mu.Unlock()
		return nil, false, errors.New("Knaben search is busy")
	}
	call := &knabenCall{done: make(chan struct{})}
	provider.inflight[cacheKey] = call
	provider.mu.Unlock()
	operationCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), searchProviderTimeout)
	go func() {
		defer cancel()
		results, more, err := provider.fetch(operationCtx, client, query, page)
		provider.finishCall(cacheKey, call, results, more, err)
	}()
	return waitForKnabenCall(ctx, call)
}

func waitForKnabenCall(ctx context.Context, call *knabenCall) ([]searchResult, bool, error) {
	select {
	case <-ctx.Done():
		return nil, false, ctx.Err()
	case <-call.done:
		return append([]searchResult(nil), call.results...), call.more, call.err
	}
}

func (provider *knabenProvider) finishCall(cacheKey string, call *knabenCall, results []searchResult, more bool, err error) {
	provider.mu.Lock()
	if err == nil {
		provider.storeCacheLocked(cacheKey, results, more, time.Now())
	}
	call.results, call.more, call.err = append([]searchResult(nil), results...), more, err
	delete(provider.inflight, cacheKey)
	close(call.done)
	provider.mu.Unlock()
}

func (provider *knabenProvider) fetch(ctx context.Context, client *http.Client, query string, page int) ([]searchResult, bool, error) {
	bypassCooldown, _ := ctx.Value(bypassProviderCooldownKey{}).(bool)
	if !bypassCooldown && provider.isCoolingDown != nil && provider.isCoolingDown() {
		return nil, false, errProviderCooldown
	}
	if err := provider.limiter.Wait(ctx); err != nil {
		return nil, false, err
	}
	if provider.postJSON == nil {
		if provider.acquireRequest != nil {
			release, err := provider.acquireRequest(ctx)
			if err != nil {
				return nil, false, err
			}
			defer release()
		} else if provider.acquire != nil {
			if err := provider.acquire(ctx); err != nil {
				return nil, false, err
			}
			defer provider.release()
		}
	}

	var categories []int
	for _, key := range nativeCategoryKeys("knaben", selectedSearchCategories(ctx)) {
		id, err := strconv.Atoi(key)
		if err != nil {
			return nil, false, errors.New("invalid Knaben category")
		}
		categories = append(categories, id)
	}
	requestBody, err := json.Marshal(struct {
		SearchType     string `json:"search_type"`
		SearchField    string `json:"search_field"`
		Query          string `json:"query"`
		OrderBy        string `json:"order_by"`
		OrderDirection string `json:"order_direction"`
		From           int    `json:"from"`
		Size           int    `json:"size"`
		HideUnsafe     bool   `json:"hide_unsafe"`
		HideXXX        bool   `json:"hide_xxx"`
		Categories     []int  `json:"categories,omitempty"`
	}{
		SearchType: "100%", SearchField: "title", Query: query,
		OrderBy: "seeders", OrderDirection: "desc",
		From: (page - 1) * searchPageSize, Size: searchPageSize,
		HideUnsafe: true, HideXXX: false, Categories: categories,
	})
	if err != nil {
		return nil, false, err
	}
	var data []byte
	if provider.postJSON != nil {
		var status int
		data, status, err = provider.postJSON(ctx, knabenAPI, requestBody, maxSearchResponseBytes, "api.knaben.org")
		if err != nil {
			if errors.Is(err, errProviderCooldown) || errors.Is(err, errProviderSlotWait) || errors.Is(err, context.Canceled) {
				return nil, false, err
			}
			return nil, false, errors.New("Knaben request failed")
		}
		if status != http.StatusOK {
			return nil, false, errors.New("Knaben request was rejected")
		}
	} else {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, knabenAPI, bytes.NewReader(requestBody))
		if err != nil {
			return nil, false, errors.New("invalid Knaben request")
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("User-Agent", providerUserAgent)
		response, err := providerHTTPClient(client, "api.knaben.org").Do(request)
		if err != nil {
			return nil, false, errors.New("Knaben request failed")
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, false, errors.New("Knaben request was rejected")
		}
		data, err = io.ReadAll(io.LimitReader(response.Body, maxSearchResponseBytes+1))
		if err != nil || len(data) > maxSearchResponseBytes {
			return nil, false, errors.New("invalid Knaben response size")
		}
	}
	var payload struct {
		Total struct {
			Value int `json:"value"`
		} `json:"total"`
		Hits []struct {
			Title       string  `json:"title"`
			Bytes       int64   `json:"bytes"`
			Date        string  `json:"date"`
			Details     string  `json:"details"`
			Hash        *string `json:"hash"`
			Link        *string `json:"link"`
			MagnetURL   *string `json:"magnetUrl"`
			Tracker     string  `json:"tracker"`
			Seeders     int     `json:"seeders"`
			Peers       int     `json:"peers"`
			CategoryIDs []int   `json:"categoryId"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(data, &payload); err != nil || payload.Hits == nil {
		return nil, false, errors.New("invalid Knaben response")
	}
	results := make([]searchResult, 0, min(len(payload.Hits), searchPageSize))
	for _, hit := range payload.Hits {
		if len(results) == searchPageSize {
			break
		}
		name := boundedSearchValue(hit.Title, 500)
		if name == "" {
			continue
		}
		magnet := validMagnet(optionalString(hit.MagnetURL))
		torrent := ""
		if magnet == "" {
			torrent = validHTTPSource(optionalString(hit.Link))
		}
		if magnet == "" && torrent == "" {
			magnet = magnetFromHash(optionalString(hit.Hash), name)
		}
		if magnet == "" && torrent == "" {
			continue
		}
		seeders, leechers := max(hit.Seeders, 0), max(hit.Peers, 0)
		var categories []int
		for _, category := range hit.CategoryIDs {
			for _, id := range nativeResultCategories("knaben", strconv.Itoa(category)) {
				categories = addSearchCategory(categories, id)
			}
		}
		results = append(results, searchResult{
			infoHash: canonicalInfoHash(optionalString(hit.Hash)),
			Name:     name, Provider: "Knaben",
			Indexer: boundedLabel(hit.Tracker),
			Magnet:  magnet, Torrent: torrent, URL: validHTTPSource(hit.Details),
			Size: max(hit.Bytes, 0), Seeders: &seeders, Leechers: &leechers,
			Published:  parseSearchDate(hit.Date),
			Categories: categories,
		})
	}

	more := payload.Total.Value > (page-1)*searchPageSize+min(len(payload.Hits), searchPageSize)
	return results, more, nil
}

func (provider *knabenProvider) storeCacheLocked(cacheKey string, results []searchResult, more bool, now time.Time) {
	for key, cached := range provider.cache {
		if now.After(cached.expires) {
			delete(provider.cache, key)
		}
	}
	if len(provider.cache) >= knabenCacheEntries {
		var oldestKey string
		var oldest time.Time
		for key, cached := range provider.cache {
			if oldestKey == "" || cached.expires.Before(oldest) {
				oldestKey, oldest = key, cached.expires
			}
		}
		delete(provider.cache, oldestKey)
	}
	provider.cache[cacheKey] = knabenCacheEntry{
		results: append([]searchResult(nil), results...),
		more:    more, expires: now.Add(knabenCacheTTL),
	}
}

func boundedLabel(value string) string {
	return boundedSearchValue(value, 100)
}

func optionalString(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func validMagnet(value string) string {
	if len(value) > maxSearchURLLength {
		return ""
	}
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || !strings.EqualFold(parsed.Scheme, "magnet") || magnetHash(parsed.String()) == "" {
		return ""
	}
	return parsed.String()
}

func validHTTPSource(value string) string {
	if len(value) > maxSearchURLLength {
		return ""
	}
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Host == "" || parsed.User != nil {
		return ""
	}
	return parsed.String()
}
