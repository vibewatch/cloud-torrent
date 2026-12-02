package server

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	providerSearchCacheEntries = 128
	providerSearchInflightMax  = 8
	maxCachedProviderResults   = 100
	providerFailureCacheTTL    = time.Minute
)

var errProviderQuotaUnavailable = errors.New("provider request quota is nearly exhausted")

type providerSearchCache struct {
	mu                 sync.Mutex
	entries            map[string]providerSearchCacheEntry
	inflight           map[string]*providerSearchCall
	ttl                time.Duration
	slots              chan struct{}
	observedCategories map[int]struct{}
}

type providerSearchCacheEntry struct {
	results []searchResult
	more    bool
	err     error
	expires time.Time
}

type providerSearchCall struct {
	done    chan struct{}
	results []searchResult
	more    bool
	err     error
}

func (s *Server) cachedProviderSearch(
	ctx context.Context,
	provider, query string,
	page int,
	ttl time.Duration,
	fetch func(context.Context) ([]searchResult, bool, error),
) ([]searchResult, bool, error) {
	return s.cachedProviderSearchLimited(ctx, provider, query, page, ttl, 0, fetch)
}

func (s *Server) cachedProviderSearchLimited(
	ctx context.Context,
	provider, query string,
	page int,
	ttl time.Duration,
	concurrency int,
	fetch func(context.Context) ([]searchResult, bool, error),
) ([]searchResult, bool, error) {
	s.searchCacheMu.Lock()
	if s.searchCaches == nil {
		s.searchCaches = make(map[string]*providerSearchCache)
	}
	cache := s.searchCaches[provider]
	if cache == nil {
		cache = &providerSearchCache{
			entries: make(map[string]providerSearchCacheEntry), inflight: make(map[string]*providerSearchCall),
			ttl: ttl,
		}
		if concurrency > 0 {
			cache.slots = make(chan struct{}, concurrency)
		}
		s.searchCaches[provider] = cache
	}
	s.searchCacheMu.Unlock()
	key := strings.ToLower(strings.TrimSpace(query)) + "\x00" + strconv.Itoa(page)
	if categories := selectedSearchCategories(ctx); len(categories) != 0 {
		key += "\x00categories:" + searchCategoryKey(categories)
	}
	return cache.get(ctx, key, fetch)
}

type bypassSearchCacheContextKey struct{}

func shouldBypassSearchCache(ctx context.Context) bool {
	bypass, _ := ctx.Value(bypassSearchCacheContextKey{}).(bool)
	return bypass
}

func (cache *providerSearchCache) get(
	ctx context.Context,
	key string,
	fetch func(context.Context) ([]searchResult, bool, error),
) ([]searchResult, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	now := time.Now()
	bypass := shouldBypassSearchCache(ctx)
	cache.mu.Lock()
	if !bypass {
		if entry, ok := cache.entries[key]; ok && now.Before(entry.expires) {
			results := append([]searchResult(nil), entry.results...)
			cache.mu.Unlock()
			return results, entry.more, entry.err
		}
	}
	if call := cache.inflight[key]; call != nil {
		cache.mu.Unlock()
		return waitForProviderSearch(ctx, call)
	}
	if len(cache.inflight) >= providerSearchInflightMax {
		cache.mu.Unlock()
		return nil, false, errors.New("provider search is busy")
	}
	call := &providerSearchCall{done: make(chan struct{})}
	cache.inflight[key] = call
	cache.mu.Unlock()
	operationCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), searchProviderTimeout)
	go func() {
		defer cancel()
		var results []searchResult
		var more bool
		var err error
		if cache.slots != nil {
			select {
			case cache.slots <- struct{}{}:
				defer func() { <-cache.slots }()
			case <-operationCtx.Done():
				err = operationCtx.Err()
			}
		}
		if err == nil {
			results, more, err = fetch(operationCtx)
		}
		if len(results) > maxCachedProviderResults {
			results = results[:maxCachedProviderResults]
		}
		cache.mu.Lock()
		cache.storeLocked(key, results, more, err, time.Now())
		call.results, call.more, call.err = append([]searchResult(nil), results...), more, err
		delete(cache.inflight, key)
		close(call.done)
		cache.mu.Unlock()
	}()
	return waitForProviderSearch(ctx, call)
}

func waitForProviderSearch(ctx context.Context, call *providerSearchCall) ([]searchResult, bool, error) {
	select {
	case <-ctx.Done():
		return nil, false, ctx.Err()
	case <-call.done:
		return append([]searchResult(nil), call.results...), call.more, call.err
	}
}

func (cache *providerSearchCache) storeLocked(key string, results []searchResult, more bool, err error, now time.Time) {
	if errors.Is(err, errProviderQuotaUnavailable) || errors.Is(err, errProviderSlotWait) || errors.Is(err, context.Canceled) {
		return
	}
	if cache.observedCategories == nil {
		cache.observedCategories = make(map[int]struct{})
	}
	base := searchCategoryNamespaces["bitsearch"]
	for _, result := range results {
		for _, id := range result.Categories {
			if id >= base && id < base+1_000_000 && len(cache.observedCategories) < 1024 {
				cache.observedCategories[id] = struct{}{}
			}
		}
	}
	for currentKey, entry := range cache.entries {
		if now.After(entry.expires) {
			delete(cache.entries, currentKey)
		}
	}
	if len(cache.entries) >= providerSearchCacheEntries {
		var oldestKey string
		var oldest time.Time
		for currentKey, entry := range cache.entries {
			if oldestKey == "" || entry.expires.Before(oldest) {
				oldestKey, oldest = currentKey, entry.expires
			}
		}
		delete(cache.entries, oldestKey)
	}
	ttl := cache.ttl
	if err != nil {
		ttl = min(ttl, providerFailureCacheTTL)
	}
	cache.entries[key] = providerSearchCacheEntry{
		results: append([]searchResult(nil), results...),
		more:    more,
		err:     err,
		expires: now.Add(ttl),
	}
}

func (s *Server) invalidateProviderSearchCache(providerIDs ...string) {
	if len(providerIDs) == 0 {
		return
	}
	clearKnaben := false
	s.searchCacheMu.Lock()
	for _, id := range providerIDs {
		if id == "knaben" {
			clearKnaben = true
		}
		if s.searchCaches != nil {
			delete(s.searchCaches, id)
			switch id {
			case "acgrip":
				delete(s.searchCaches, "acg-rip")
			case "torrentgalaxy":
				delete(s.searchCaches, "torrentgalaxy-clone")
			case "torrentscsv":
				delete(s.searchCaches, "torrents-csv")
			case "torrentdownloads":
				delete(s.searchCaches, "torrentdownloads-rss")
			case "eztv":
				delete(s.searchCaches, "eztv-imdb")
			}
		}
	}
	s.searchCacheMu.Unlock()
	if clearKnaben {
		s.knabenSearchProvider().clearCache()
	}

	s.catalogMu.Lock()
	for _, id := range providerIDs {
		if s.catalogs != nil {
			delete(s.catalogs, id)
		}
	}
	s.catalogMu.Unlock()
}
