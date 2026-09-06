package server

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"net/url"
	"strconv"
	"strings"
)

type nyaaItem struct {
	title, link, details, published, size, infoHash string
	categoryID                                      string
	seedersRaw, leechersRaw                         string
	seeders, leechers                               *int
}

func (s *Server) searchNyaa(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	// Nyaa's RSS endpoint always returns the same latest-result window even
	// when a page is supplied, so only include it on the first aggregate page.
	if page > 1 {
		return []searchResult{}, false, nil
	}
	params := url.Values{
		"page": {"rss"},
		"q":    {query},
		"c":    {nyaaNativeCategory(selectedSearchCategories(ctx))},
		"f":    {"0"},
		"m":    {"1"},
	}
	data, err := s.fetchProviderBytes(ctx, "https://nyaa.si/?"+params.Encode(), maxSearchResponseBytes, "nyaa.si")
	if err != nil {
		return nil, false, err
	}
	items, err := parseNyaaFeed(bytes.NewReader(data), searchPageSize)
	if err != nil {
		return nil, false, errors.New("invalid Nyaa response")
	}
	results := make([]searchResult, 0, len(items))
	for _, item := range items {
		name := boundedSearchValue(item.title, 500)
		magnet := validMagnet(item.link)
		if magnet == "" {
			magnet = magnetFromHash(item.infoHash, name)
		}
		if name == "" || magnet == "" {
			continue
		}
		result := searchResult{
			Name: name, Magnet: magnet, Provider: "Nyaa",
			Categories: nyaaSearchCategories(item.categoryID),
			Seeders:    item.seeders, Leechers: item.leechers,
			Size: parseHumanSize(item.size), Published: parseSearchDate(item.published),
		}
		if details, err := url.Parse(strings.TrimSpace(item.details)); err == nil &&
			details.Scheme == "https" && strings.EqualFold(details.Host, "nyaa.si") {
			result.URL = details.String()
		}
		results = append(results, result)
	}
	return results, false, nil
}

func parseNyaaFeed(reader io.Reader, limit int) ([]nyaaItem, error) {
	decoder := xml.NewDecoder(io.LimitReader(reader, maxSearchResponseBytes+1))
	items := make([]nyaaItem, 0, min(limit, 75))
	stack := make([]string, 0, 8)
	var current *nyaaItem
	hasChannel := false
	tokens := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			if !hasChannel {
				return nil, errors.New("invalid Nyaa RSS response")
			}
			return items, nil
		}
		if err != nil {
			return nil, err
		}
		tokens++
		if tokens > maxSearchXMLTokens {
			return nil, errors.New("Nyaa response has too many XML tokens")
		}
		switch value := token.(type) {
		case xml.StartElement:
			stack = append(stack, strings.ToLower(value.Name.Local))
			if len(stack) == 1 && !hasChannel && stack[0] != "rss" {
				return nil, errors.New("invalid Nyaa RSS response")
			}
			if len(stack) == 2 && stack[0] == "rss" && stack[1] == "channel" {
				hasChannel = true
			}
			if len(stack) > maxSearchXMLDepth {
				return nil, errors.New("Nyaa response is nested too deeply")
			}
			if strings.EqualFold(value.Name.Local, "item") && len(items) < limit {
				current = &nyaaItem{}
			}
		case xml.CharData:
			if current == nil || len(stack) == 0 {
				continue
			}
			text := string(value)
			switch stack[len(stack)-1] {
			case "title":
				current.title = appendBounded(current.title, text)
			case "link":
				current.link = appendBounded(current.link, text)
			case "guid":
				current.details = appendBounded(current.details, text)
			case "pubdate":
				current.published = appendBounded(current.published, text)
			case "size":
				current.size = appendBounded(current.size, text)
			case "infohash":
				current.infoHash = appendBounded(current.infoHash, text)
			case "categoryid":
				current.categoryID = appendBounded(current.categoryID, text)
			case "seeders":
				current.seedersRaw = appendBounded(current.seedersRaw, text)
			case "leechers":
				current.leechersRaw = appendBounded(current.leechersRaw, text)
			}
		case xml.EndElement:
			if strings.EqualFold(value.Name.Local, "item") && current != nil {
				current.title = strings.TrimSpace(current.title)
				current.link = strings.TrimSpace(current.link)
				current.details = strings.TrimSpace(current.details)
				current.published = strings.TrimSpace(current.published)
				current.size = strings.TrimSpace(current.size)
				current.infoHash = strings.TrimSpace(current.infoHash)
				current.seeders = parseOptionalInt(current.seedersRaw)
				current.leechers = parseOptionalInt(current.leechersRaw)
				items = append(items, *current)
				current = nil
			}
			if len(stack) == 0 {
				return nil, errors.New("invalid Nyaa XML nesting")
			}
			stack = stack[:len(stack)-1]
		}
	}
}

func magnetFromHash(hash, name string) string {
	hash = strings.TrimSpace(hash)
	if len(hash) != 40 {
		return ""
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return ""
	}
	return "magnet:?xt=urn:btih:" + strings.ToLower(hash) + "&dn=" + url.QueryEscape(name)
}

func parseHumanSize(value string) int64 {
	fields := strings.Fields(strings.TrimSpace(value))
	if len(fields) != 2 {
		return 0
	}
	number, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || number < 0 || math.IsNaN(number) || math.IsInf(number, 0) {
		return 0
	}
	var multiplier float64
	switch fields[1] {
	case "B":
		multiplier = 1
	case "KiB":
		multiplier = 1 << 10
	case "MiB":
		multiplier = 1 << 20
	case "GiB":
		multiplier = 1 << 30
	case "TiB":
		multiplier = 1 << 40
	case "KB":
		multiplier = 1e3
	case "MB":
		multiplier = 1e6
	case "GB":
		multiplier = 1e9
	case "TB":
		multiplier = 1e12
	default:
		return 0
	}
	size := number * multiplier
	if size >= float64(math.MaxInt64) {
		return 0
	}
	return int64(size)
}

func parseOptionalInt(value string) *int {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || parsed < 0 {
		return nil
	}
	return &parsed
}
