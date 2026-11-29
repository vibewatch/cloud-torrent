package server

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (s *Server) searchACGRip(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	if categories := selectedSearchCategories(ctx); len(categories) != 0 {
		var results []searchResult
		more := false
		for _, key := range nativeCategoryKeys("acgrip", categories) {
			native := nativeResultCategories("acgrip", key)
			categoryCtx := context.WithValue(ctx, searchCategoriesContextKey{}, []int{native[0]})
			items, next, err := s.cachedProviderSearch(categoryCtx, "acg-rip", query, page, 30*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
				params := url.Values{"term": {query}, "page": {strconv.Itoa(page)}}
				items, next, err := s.fetchRSSResults(operationCtx, "https://acg.rip/"+key+".xml?"+params.Encode(), "ACG.RIP", "acg.rip", 30, true)
				for index := range items {
					items[index].Categories = native
				}
				return items, next, err
			})
			if err != nil {
				return nil, false, err
			}
			results = append(results, items...)
			more = more || next
		}
		return results, more, nil
	}
	return s.cachedProviderSearch(ctx, "acg-rip", query, page, 30*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		params := url.Values{"term": {query}, "page": {strconv.Itoa(page)}}
		return s.fetchRSSResults(operationCtx, "https://acg.rip/.xml?"+params.Encode(), "ACG.RIP", "acg.rip", 30, true)
	})
}

func (s *Server) searchMikan(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	if page > 1 {
		return []searchResult{}, false, nil
	}
	return s.cachedProviderSearch(ctx, "mikan", query, page, 30*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		params := url.Values{"searchstr": {query}}
		data, usedHost, err := s.fetchProviderMirrorBytes(operationCtx, maxSearchResponseBytes, func(host string) string {
			return "https://" + host + "/RSS/Search?" + params.Encode()
		}, s.providerMirrors("mikan", "mikanani.me", "mikanime.tv")...)
		if err != nil {
			return nil, false, err
		}
		results, _, err := parseRSSBytes(data, "Mikan", searchPageSize, false, usedHost, "mikanani.me", "mikanime.tv")
		return results, false, err
	})
}

func (s *Server) searchAniRena(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	if page > 1 {
		return []searchResult{}, false, nil
	}
	return s.cachedProviderSearch(ctx, "anirena", query, page, 15*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		params := url.Values{"q": {query}}
		results, _, err := s.fetchRSSResults(operationCtx, "https://www.anirena.com/rss?"+params.Encode(), "AniRena", "www.anirena.com", searchPageSize, false)
		return results, false, err
	})
}

func (s *Server) fetchRSSResults(
	ctx context.Context,
	address, provider, host string,
	resultLimit int,
	paginated bool,
) ([]searchResult, bool, error) {
	data, err := s.fetchProviderBytes(ctx, address, maxSearchResponseBytes, host)
	if err != nil {
		return nil, false, err
	}
	return parseRSSBytes(data, provider, resultLimit, paginated, host)
}

func parseRSSBytes(
	data []byte,
	provider string,
	resultLimit int,
	paginated bool,
	hosts ...string,
) ([]searchResult, bool, error) {
	items, err := parseCatalogXML(bytes.NewReader(data))
	if err != nil {
		return nil, false, errors.New("invalid " + provider + " response")
	}
	results := make([]searchResult, 0, min(len(items), resultLimit))
	for _, item := range items {
		if len(results) == resultLimit {
			break
		}
		name := boundedSearchValue(item.title, 500)
		torrent := validProviderURL(item.enclosure, hosts...)
		if name == "" || torrent == "" {
			continue
		}
		size := parseCatalogSize(item.contentLength)
		if size == 0 {
			size = parseCatalogSize(item.enclosureLength)
		}
		if size == 0 && provider == "AniRena" {
			size = parseRSSDescriptionSize(item.description)
		}
		result := searchResult{
			Name: name, Provider: provider, Torrent: torrent,
			URL: validProviderURL(item.link, hosts...), Size: size,
			Published: parseSearchDate(item.published),
		}
		if provider == "AniRena" {
			result.Categories = aniRenaSearchCategories(item.category, item.description)
		}
		results = append(results, result)
	}
	return results, paginated && len(items) >= resultLimit, nil
}

func parseRSSDescriptionSize(description string) int64 {
	const marker = "Size:"
	index := strings.Index(description, marker)
	if index < 0 {
		return 0
	}
	value := strings.TrimSpace(description[index+len(marker):])
	if end := strings.IndexByte(value, '|'); end >= 0 {
		value = strings.TrimSpace(value[:end])
	}
	return parseHumanSize(value)
}
