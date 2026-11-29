package server

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"
)

const (
	torlockAPI = "https://www.torlock.com/torznab/api"
)

type torlockItem struct {
	title, magnet, link, details, published, size, infoHash, category, indexer string
	seeders, peers                                                             int
	categories                                                                 []int
}

func (s *Server) searchTorlock(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	s.torlockOnce.Do(func() {
		s.torlockLimiter = rate.NewLimiter(rate.Every(time.Second), 1)
	})
	return s.cachedProviderSearch(ctx, "torlock", query, page, time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		if err := s.torlockLimiter.Wait(operationCtx); err != nil {
			return nil, false, err
		}
		params := url.Values{
			"t": {"search"}, "q": {query},
			"limit":  {strconv.Itoa(searchPageSize)},
			"offset": {strconv.Itoa((page - 1) * searchPageSize)},
		}
		if categories := nativeCategoryKeys("torlock", selectedSearchCategories(operationCtx)); len(categories) != 0 {
			params.Set("cat", strings.Join(categories, ","))
		}
		data, err := s.fetchProviderBytes(
			operationCtx, torlockAPI+"?"+params.Encode(), maxSearchResponseBytes, "www.torlock.com",
		)
		if err != nil {
			return nil, false, err
		}
		items, err := parseTorlockFeed(bytes.NewReader(data))
		if err != nil {
			return nil, false, errors.New("invalid Torlock response")
		}
		results := make([]searchResult, 0, len(items))
		for _, item := range items {
			name := boundedSearchValue(item.title, 500)
			magnet := validMagnet(item.magnet)
			if magnet == "" {
				magnet = validMagnet(item.link)
			}
			if magnet == "" {
				magnet = magnetFromHash(item.infoHash, name)
			}
			if name == "" || magnet == "" {
				continue
			}
			seeders := max(item.seeders, 0)
			leechers := max(max(item.peers, 0)-seeders, 0)
			details := validProviderURL(item.details, "torlock.com")
			if details == "" {
				details = validProviderURL(item.link, "torlock.com")
			}
			results = append(results, searchResult{
				Name: name, Provider: "Torlock", Magnet: magnet,
				URL:  details,
				Size: parseCatalogSize(item.size), Seeders: &seeders, Leechers: &leechers,
				Published:  parseSearchDate(item.published),
				Categories: item.categories,
			})
		}
		return results, len(items) == searchPageSize, nil
	})
}

func parseTorlockFeed(reader io.Reader) ([]torlockItem, error) {
	decoder := xml.NewDecoder(io.LimitReader(reader, maxSearchResponseBytes+1))
	items := make([]torlockItem, 0, searchPageSize)
	stack := make([]string, 0, 8)
	var current *torlockItem
	hasChannel := false
	tokens := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			if !hasChannel {
				return nil, errors.New("invalid Torlock RSS response")
			}
			return items, nil
		}
		if err != nil {
			return nil, err
		}
		tokens++
		if tokens > maxSearchXMLTokens {
			return nil, errors.New("Torlock response has too many XML tokens")
		}
		switch value := token.(type) {
		case xml.StartElement:
			stack = append(stack, strings.ToLower(value.Name.Local))
			if len(stack) == 1 && !hasChannel && stack[0] != "rss" {
				return nil, errors.New("invalid Torlock RSS response")
			}
			if len(stack) == 2 && stack[0] == "rss" && stack[1] == "channel" {
				hasChannel = true
			}
			if len(stack) > maxSearchXMLDepth {
				return nil, errors.New("Torlock response is nested too deeply")
			}
			if strings.EqualFold(value.Name.Local, "item") && len(items) < searchPageSize {
				current = &torlockItem{}
			}
			if current != nil && strings.EqualFold(value.Name.Local, "category") {
				current.category = ""
			}
			if current != nil && strings.EqualFold(value.Name.Local, "attr") {
				var name, attributeValue string
				for _, attribute := range value.Attr {
					switch strings.ToLower(attribute.Name.Local) {
					case "name":
						name = strings.ToLower(attribute.Value)
					case "value":
						attributeValue = attribute.Value
					}
				}
				switch name {
				case "magneturl":
					if validMagnet(current.magnet) == "" {
						current.magnet = appendBounded("", attributeValue)
					}
				case "infohash":
					current.infoHash = boundedSearchValue(attributeValue, 100)
				case "category":
					for _, id := range torlockSearchCategories(attributeValue) {
						current.categories = addSearchCategory(current.categories, id)
					}
				case "seeders":
					current.seeders, _ = strconv.Atoi(attributeValue)
				case "peers":
					current.peers, _ = strconv.Atoi(attributeValue)
				}
			}
		case xml.CharData:
			if current == nil || len(stack) == 0 {
				continue
			}
			switch stack[len(stack)-1] {
			case "title":
				current.title = appendBounded(current.title, string(value))
			case "link":
				current.link = appendBounded(current.link, string(value))
			case "guid":
				current.details = appendBounded(current.details, string(value))
			case "pubdate":
				current.published = appendBounded(current.published, string(value))
			case "size":
				current.size = appendBounded(current.size, string(value))
			case "category":
				current.category = appendBounded(current.category, string(value))
			case "jackettindexer":
				current.indexer = appendBounded(current.indexer, string(value))
			}
		case xml.EndElement:
			if strings.EqualFold(value.Name.Local, "category") && current != nil {
				for _, id := range torlockSearchCategories(current.category) {
					current.categories = addSearchCategory(current.categories, id)
				}
			}
			if strings.EqualFold(value.Name.Local, "item") && current != nil {
				current.title = strings.TrimSpace(current.title)
				current.magnet = strings.TrimSpace(current.magnet)
				current.link = strings.TrimSpace(current.link)
				current.details = strings.TrimSpace(current.details)
				current.published = strings.TrimSpace(current.published)
				current.size = strings.TrimSpace(current.size)
				current.infoHash = strings.TrimSpace(current.infoHash)
				current.category = strings.TrimSpace(current.category)
				current.indexer = strings.TrimSpace(current.indexer)
				items = append(items, *current)
				current = nil
			}

			if len(stack) == 0 {
				return nil, errors.New("invalid Torlock XML nesting")
			}
			stack = stack[:len(stack)-1]
		}
	}
}
