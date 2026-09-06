package server

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const (
	torrentDownloadsRSS       = "https://www.torrentdownloads.pro/rss.xml"
	torrentDownloadsRSSLimit  = 50
	torrentDownloadsPageLimit = torrentDownloadsRSSLimit / htmlProviderResultLimit
)

func (s *Server) searchTorrentDownloads(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	if page > torrentDownloadsPageLimit {
		return []searchResult{}, false, nil
	}
	return s.cachedProviderSearch(ctx, "torrentdownloads", query, page, 15*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		results, _, err := s.torrentDownloadsFeed(operationCtx, query)
		if err != nil {
			return nil, false, err
		}
		start := (page - 1) * htmlProviderResultLimit
		if start >= len(results) {
			return []searchResult{}, false, nil
		}
		end := min(start+htmlProviderResultLimit, len(results))
		classified := make([]searchResult, 0, end-start)
		for _, result := range results[start:end] {
			document, err := s.fetchProviderHTML(operationCtx, result.URL, "www.torrentdownloads.pro")
			if err != nil {
				return nil, false, err
			}
			category, known := parseTorrentDownloadsCategory(document)
			if !known {
				return nil, false, errors.New("invalid TorrentDownloads detail page")
			}
			if torrentDownloadsSafeCategory(category) {
				classified = append(classified, result)
			}
		}
		return classified, end < len(results), nil
	})
}

func (s *Server) torrentDownloadsFeed(ctx context.Context, query string) ([]searchResult, bool, error) {
	return s.cachedProviderSearch(ctx, "torrentdownloads-rss", query, 1, 15*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		params := url.Values{"type": {"search"}, "search": {query}}
		data, err := s.fetchProviderBytes(
			operationCtx, torrentDownloadsRSS+"?"+params.Encode(), maxSearchResponseBytes, "www.torrentdownloads.pro",
		)
		if err != nil {
			return nil, false, err
		}
		items, err := parseCatalogXML(bytes.NewReader(escapeBareXMLAmpersands(data)))
		if err != nil {
			return nil, false, errors.New("invalid TorrentDownloads response")
		}
		results := make([]searchResult, 0, min(len(items), torrentDownloadsRSSLimit))
		for _, item := range items {
			if len(results) == torrentDownloadsRSSLimit {
				break
			}
			name := boundedSearchValue(item.title, 500)
			magnet := magnetFromHash(item.infoHash, name)
			if name == "" || magnet == "" {
				continue
			}
			path := normalizedRelativePath(item.link)
			if !strings.HasPrefix(path, "/torrent/") {
				continue
			}
			details := "https://www.torrentdownloads.pro" + path
			seeders, leechers := parseNonnegativeInt(item.seeders), parseNonnegativeInt(item.leechers)
			results = append(results, searchResult{
				Name: name, Provider: "TorrentDownloads", Magnet: magnet, URL: details,
				Size: parseCatalogSize(item.size), Seeders: &seeders, Leechers: &leechers,
				Published: parseSearchDate(item.published),
			})
		}
		return results, false, nil
	})
}

func parseTorrentDownloadsCategory(document *html.Node) (int, bool) {
	heading := htmlFirst(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.Data == "h1" && htmlHasClass(node, "movies")
	})
	if heading == nil {
		return 0, false
	}
	image := htmlFirst(heading, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.Data == "img"
	})
	if image == nil {
		return 0, false
	}
	source, _ := htmlAttr(image, "src")
	start := strings.LastIndex(source, "menu_icon")
	end := strings.LastIndex(source, ".png")
	if start < 0 || end <= start+len("menu_icon") {
		return 0, false
	}
	category, err := strconv.Atoi(source[start+len("menu_icon") : end])
	return category, err == nil
}

func normalizedRelativePath(value string) string {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || !strings.HasPrefix(parsed.Path, "/") ||
		len(parsed.EscapedPath()) >= maxSearchURLLength {
		return ""
	}
	return parsed.EscapedPath()
}

func torrentDownloadsSafeCategory(category int) bool {
	switch category {
	case 1, 2, 3, 4, 5, 7, 8:
		return true
	default:
		return false
	}
}

func escapeBareXMLAmpersands(data []byte) []byte {
	output := make([]byte, 0, len(data))
	for index := 0; index < len(data); index++ {
		if data[index] != '&' || validXMLEntityPrefix(data[index:]) {
			output = append(output, data[index])
			continue
		}
		output = append(output, "&amp;"...)
	}
	return output
}

func validXMLEntityPrefix(data []byte) bool {
	for _, entity := range [][]byte{
		[]byte("&amp;"), []byte("&lt;"), []byte("&gt;"), []byte("&apos;"), []byte("&quot;"),
	} {
		if bytes.HasPrefix(data, entity) {
			return true
		}
	}
	if len(data) < 4 || data[1] != '#' {
		return false
	}
	end := bytes.IndexByte(data[:min(len(data), 13)], ';')
	if end < 3 || end > 12 {
		return false
	}
	digits := data[2:end]
	if len(digits) > 1 && (digits[0] == 'x' || digits[0] == 'X') {
		digits = digits[1:]
		for _, digit := range digits {
			if !((digit >= '0' && digit <= '9') || (digit >= 'a' && digit <= 'f') || (digit >= 'A' && digit <= 'F')) {
				return false
			}
		}
		return len(digits) != 0
	}
	for _, digit := range digits {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return len(digits) != 0
}
