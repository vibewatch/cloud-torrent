package server

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html/charset"
)

const (
	maxCatalogEntries    = 5000
	maxCatalogSearchText = 2048
	maxCatalogXMLTokens  = 250000
	catalogRetryDelay    = 5 * time.Minute
)

type catalogEntry struct {
	result searchResult
	text   string
}

type catalogProvider struct {
	mu      sync.Mutex
	entries []catalogEntry
	expires time.Time
	loaded  bool
	loading *catalogLoad
	ttl     time.Duration
	load    func(context.Context) ([]catalogEntry, error)
}

type catalogLoad struct {
	done    chan struct{}
	entries []catalogEntry
	err     error
}

type catalogXMLItem struct {
	title, description, category, infoHash, link, guid, published, size string
	enclosure, enclosureLength, contentLength                           string
	seeders, leechers                                                   string
}

func (s *Server) searchCatalog(
	ctx context.Context,
	key, query string,
	page int,
	ttl time.Duration,
	load func(context.Context) ([]catalogEntry, error),
) ([]searchResult, bool, error) {
	s.catalogMu.Lock()
	if s.catalogs == nil {
		s.catalogs = make(map[string]*catalogProvider)
	}
	provider := s.catalogs[key]
	if provider == nil {
		provider = &catalogProvider{ttl: ttl, load: load}
		s.catalogs[key] = provider
	}
	s.catalogMu.Unlock()
	entries, err := provider.get(ctx)
	if err != nil {
		return nil, false, err
	}
	results, more := searchCatalogEntriesFiltered(entries, query, page, selectedSearchCategories(ctx))
	return results, more, nil
}

func (provider *catalogProvider) get(ctx context.Context) ([]catalogEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	provider.mu.Lock()
	now := time.Now()
	if provider.loaded && !shouldBypassSearchCache(ctx) {
		entries := provider.entries
		if now.After(provider.expires) && provider.loading == nil {
			load := &catalogLoad{done: make(chan struct{})}
			provider.loading = load
			provider.startLoad(ctx, load)
		}
		provider.mu.Unlock()
		return entries, nil
	}
	if load := provider.loading; load != nil {
		provider.mu.Unlock()
		return waitForCatalog(ctx, load)
	}
	load := &catalogLoad{done: make(chan struct{})}
	provider.loading = load
	provider.startLoad(ctx, load)
	provider.mu.Unlock()
	return waitForCatalog(ctx, load)
}

func (provider *catalogProvider) startLoad(ctx context.Context, load *catalogLoad) {
	operationCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), searchProviderTimeout)
	go func() {
		defer cancel()
		entries, err := provider.load(operationCtx)
		provider.mu.Lock()
		if err == nil {
			provider.entries = entries
			provider.expires = time.Now().Add(provider.ttl)
			provider.loaded = true
		} else if provider.loaded {
			entries, err = provider.entries, nil
			provider.expires = time.Now().Add(catalogRetryDelay)
		}
		load.entries, load.err = entries, err
		provider.loading = nil
		close(load.done)
		provider.mu.Unlock()
	}()
}

func waitForCatalog(ctx context.Context, load *catalogLoad) ([]catalogEntry, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-load.done:
		return load.entries, load.err
	}
}

func searchCatalogEntries(entries []catalogEntry, query string, page int) ([]searchResult, bool) {
	return searchCatalogEntriesFiltered(entries, query, page, nil)
}

func searchCatalogEntriesFiltered(entries []catalogEntry, query string, page int, categories []int) ([]searchResult, bool) {
	start, end := (page-1)*searchPageSize, page*searchPageSize
	results := make([]searchResult, 0, searchPageSize)
	matched := 0
	for _, entry := range entries {
		if !catalogMatches(entry.text, query) || !matchesSearchCategories(entry.result.Categories, categories) {
			continue
		}
		if matched >= start && matched < end {
			results = append(results, entry.result)
		}
		matched++
		if matched > end {
			return results, true
		}
	}
	return results, false
}

func catalogMatches(text, query string) bool {
	for _, term := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}

func catalogSearchText(values ...string) string {
	var text string
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		if text != "" {
			text += " "
		}
		remaining := maxCatalogSearchText - len(text)
		if remaining <= 0 {
			break
		}
		if len(value) > remaining {
			value = value[:remaining]
		}
		text += value
	}
	return text
}

func parseCatalogXML(reader io.Reader) ([]catalogXMLItem, error) {
	decoder := xml.NewDecoder(io.LimitReader(reader, maxSearchResponseBytes+1))
	decoder.CharsetReader = charset.NewReaderLabel
	items := make([]catalogXMLItem, 0, 1024)
	stack := make([]string, 0, 8)
	var current *catalogXMLItem
	linkDepth := 0
	linkSeen := false
	hasChannel := false
	tokens := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			if !hasChannel {
				return nil, errors.New("invalid catalog RSS response")
			}
			return items, nil
		}
		if err != nil {
			return nil, err
		}
		tokens++
		if tokens > maxCatalogXMLTokens {
			return nil, errors.New("catalog response has too many XML tokens")
		}
		switch value := token.(type) {
		case xml.StartElement:
			stack = append(stack, strings.ToLower(value.Name.Local))
			if len(stack) == 1 && !hasChannel && stack[0] != "rss" {
				return nil, errors.New("invalid catalog RSS response")
			}
			if len(stack) == 2 && stack[0] == "rss" && stack[1] == "channel" {
				hasChannel = true
			}
			if len(stack) > maxSearchXMLDepth {
				return nil, errors.New("catalog response is nested too deeply")
			}
			if strings.EqualFold(value.Name.Local, "item") && len(items) < maxCatalogEntries {
				current = &catalogXMLItem{}
				linkSeen = false
				linkDepth = 0
			}
			if current != nil && strings.EqualFold(value.Name.Local, "link") && !linkSeen {
				linkSeen = true
				linkDepth = len(stack)
			}
			if current != nil && strings.EqualFold(value.Name.Local, "enclosure") {
				for _, attribute := range value.Attr {
					switch strings.ToLower(attribute.Name.Local) {
					case "url":
						current.enclosure = appendCatalogField(current.enclosure, attribute.Value)
					case "length":
						current.enclosureLength = appendCatalogField(current.enclosureLength, attribute.Value)
					}
				}
			}
		case xml.CharData:
			if current == nil || len(stack) == 0 {
				continue
			}
			text := string(value)
			switch stack[len(stack)-1] {
			case "title":
				current.title = appendCatalogField(current.title, text)
			case "description":
				current.description = appendCatalogField(current.description, text)
			case "category":
				current.category = appendCatalogField(current.category, text)
			case "infohash", "info_hash":
				current.infoHash = appendCatalogField(current.infoHash, text)
			case "link":
				if linkDepth == len(stack) {
					current.link = appendCatalogField(current.link, text)
				}
			case "guid":
				current.guid = appendCatalogField(current.guid, text)
			case "pubdate":
				current.published = appendCatalogField(current.published, text)
			case "size":
				current.size = appendCatalogField(current.size, text)
			case "contentlength":
				current.contentLength = appendCatalogField(current.contentLength, text)
			case "seeders":
				current.seeders = appendCatalogField(current.seeders, text)
			case "leechers":
				current.leechers = appendCatalogField(current.leechers, text)
			}
		case xml.EndElement:
			if linkDepth == len(stack) {
				linkDepth = 0
			}
			if strings.EqualFold(value.Name.Local, "item") && current != nil {
				current.title = strings.TrimSpace(current.title)
				current.description = strings.TrimSpace(current.description)
				current.category = strings.TrimSpace(current.category)
				current.infoHash = strings.TrimSpace(current.infoHash)
				current.link = strings.TrimSpace(current.link)
				current.guid = strings.TrimSpace(current.guid)
				current.published = strings.TrimSpace(current.published)
				current.size = strings.TrimSpace(current.size)
				current.enclosure = strings.TrimSpace(current.enclosure)
				current.enclosureLength = strings.TrimSpace(current.enclosureLength)
				current.contentLength = strings.TrimSpace(current.contentLength)
				current.seeders = strings.TrimSpace(current.seeders)
				current.leechers = strings.TrimSpace(current.leechers)
				items = append(items, *current)
				current = nil
			}
			if len(stack) == 0 {
				return nil, errors.New("invalid catalog XML nesting")
			}
			stack = stack[:len(stack)-1]
		}
	}
}

func appendCatalogField(current, value string) string {
	if len(current) >= maxCatalogSearchText {
		return current
	}
	remaining := maxCatalogSearchText - len(current)
	if len(value) > remaining {
		value = value[:remaining]
	}
	return current + value
}

func parseCatalogSize(value string) int64 {
	size, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || size < 0 {
		return 0
	}
	return size
}

func decodeCatalogJSON(data []byte, target any) error {
	if err := json.Unmarshal(data, target); err != nil {
		return errors.New("invalid catalog response")
	}
	return nil
}
