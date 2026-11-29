package server

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

func (s *Server) search1337x(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.cachedProviderSearch(ctx, "1337x", query, page, 15*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		upstreamPage, start := htmlProviderPage(page, 20)
		address := "https://1337x.to/search/" + url.PathEscape(query) + "/" + strconv.Itoa(upstreamPage) + "/"
		document, err := s.fetchProviderHTML(operationCtx, address, "1337x.to")
		if err != nil {
			return nil, false, err
		}
		candidates := parse1337xResults(document)
		rawRows := count1337xRows(document)
		if err := validateHTMLCandidates(document, candidates, rawRows); err != nil {
			return nil, false, err
		}
		foundPagination, upstreamHasMore := htmlPaginationHasNext(document, upstreamPage, func(href string) (int, bool) {
			return pathPageNumber(href, "/search/")
		})
		if !foundPagination {
			upstreamHasMore = rawRows >= 20
		}
		selected, more := selectHTMLCandidates(candidates, start, upstreamHasMore)
		selected = filterHTMLSearchCandidates(selected, selectedSearchCategories(operationCtx))
		results, err := s.resolveHTMLCandidates(operationCtx, selected, "1337x.to")
		return results, more, err
	})
}

func parse1337xResults(document *html.Node) []htmlSearchCandidate {
	rows := htmlDescendants(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.Data == "tr"
	})
	candidates := make([]htmlSearchCandidate, 0, htmlProviderResultLimit)
	for _, row := range rows {
		if len(candidates) == maxHTMLSearchCandidates {
			continue
		}
		anchor := htmlFirst(row, func(node *html.Node) bool {
			href, _ := htmlAttr(node, "href")
			return node.Type == html.ElementNode && node.Data == "a" && strings.HasPrefix(href, "/torrent/")
		})
		if anchor == nil {
			continue
		}
		href, _ := htmlAttr(anchor, "href")
		name := boundedSearchValue(htmlText(anchor), 500)
		if name == "" {
			continue
		}
		result := searchResult{Name: name, Provider: "1337x"}
		for _, link := range htmlDescendants(row, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.Data == "a"
		}) {
			href, _ := htmlAttr(link, "href")
			if id, ok := strings.CutPrefix(href, "/sub/"); ok {
				id = strings.TrimSuffix(id, "/")
				for _, category := range nativeResultCategories("1337x", id) {
					result.Categories = addSearchCategory(result.Categories, category)
				}
			}
		}
		for _, cell := range htmlDescendants(row, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.Data == "td"
		}) {
			switch {
			case htmlClassPrefix(cell, "coll-2"):
				value := parseHTMLInt(cell)
				result.Seeders = &value
			case htmlClassPrefix(cell, "coll-3"):
				value := parseHTMLInt(cell)
				result.Leechers = &value
			case htmlClassPrefix(cell, "coll-4"):
				result.Size = parseHumanSize(strings.ReplaceAll(htmlText(cell), "\u00a0", " "))
			}
		}
		candidates = append(candidates, htmlSearchCandidate{
			result: result, detail: "https://1337x.to" + href,
		})
	}
	return candidates
}

func limeTorrentsSearchCategories(row *html.Node) []int {
	cells := htmlDescendants(row, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.Data == "td"
	})
	if len(cells) < 2 {
		return nil
	}
	text := strings.ToLower(strings.TrimSpace(htmlText(cells[1])))
	index := strings.LastIndex(text, "- in ")
	if index < 0 {
		return nil
	}
	return nativeResultCategories("limetorrents", strings.TrimSpace(text[index+len("- in "):]))
}

func (s *Server) searchLimeTorrents(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.cachedProviderSearch(ctx, "limetorrents", query, page, 15*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		upstreamPage, start := htmlProviderPage(page, 40)
		address := "https://www.limetorrents.fun/search/all/" + url.PathEscape(query) + "/date/" + strconv.Itoa(upstreamPage) + "/"
		document, err := s.fetchProviderHTML(operationCtx, address, "www.limetorrents.fun")
		if err != nil {
			return nil, false, err
		}
		candidates := parseLimeTorrentsResults(document)
		rawRows := countLimeTorrentsRows(document)
		if err := validateHTMLCandidates(document, candidates, rawRows); err != nil {
			return nil, false, err
		}
		foundPagination, upstreamHasMore := htmlPaginationHasNext(document, upstreamPage, func(href string) (int, bool) {
			return pathPageNumber(href, "/search/")
		})
		if !foundPagination {
			upstreamHasMore = rawRows >= 40
		}
		selected, more := selectHTMLCandidates(candidates, start, upstreamHasMore)
		selected = filterHTMLSearchCandidates(selected, selectedSearchCategories(operationCtx))
		results, err := s.resolveHTMLCandidates(operationCtx, selected, "www.limetorrents.fun")
		return results, more, err
	})
}

func parseLimeTorrentsResults(document *html.Node) []htmlSearchCandidate {
	rows := htmlDescendants(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.Data == "tr"
	})
	candidates := make([]htmlSearchCandidate, 0, htmlProviderResultLimit)
	for _, row := range rows {
		if len(candidates) == maxHTMLSearchCandidates {
			break
		}
		anchor := htmlFirst(row, func(node *html.Node) bool {
			href, _ := htmlAttr(node, "href")
			return node.Type == html.ElementNode && node.Data == "a" &&
				strings.HasPrefix(href, "/") && strings.Contains(href, "-torrent-") && strings.HasSuffix(href, ".html")
		})
		if anchor == nil {
			continue
		}
		href, _ := htmlAttr(anchor, "href")
		name := boundedSearchValue(htmlText(anchor), 500)
		if name == "" {
			continue
		}
		result := searchResult{Name: name, Provider: "LimeTorrents", Categories: limeTorrentsSearchCategories(row)}
		if node := htmlFirst(row, func(node *html.Node) bool { return htmlHasClass(node, "tdseed") }); node != nil {
			value := parseHTMLInt(node)
			result.Seeders = &value
		}
		if node := htmlFirst(row, func(node *html.Node) bool { return htmlHasClass(node, "tdleech") }); node != nil {
			value := parseHTMLInt(node)
			result.Leechers = &value
		}
		cells := htmlDescendants(row, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.Data == "td"
		})
		if len(cells) >= 3 {
			result.Size = parseHumanSize(strings.ReplaceAll(htmlText(cells[2]), "\u00a0", " "))
		}
		candidates = append(candidates, htmlSearchCandidate{
			result: result, detail: "https://www.limetorrents.fun" + href,
		})
	}
	return candidates
}

func (s *Server) searchTorrentGalaxy(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.cachedProviderSearch(ctx, "torrentgalaxy-clone", query, page, 15*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		upstreamPage, start := htmlProviderPage(page, 50)
		document, usedHost, err := s.fetchProviderMirrorHTML(operationCtx, func(host string) string {
			return "https://" + host + "/get-posts/keywords:" + url.PathEscape(query) + "/?page=" + strconv.Itoa(upstreamPage)
		}, s.providerMirrors("torrentgalaxy", "torrentgalaxy.info", "torrentgalaxy.online")...)
		if err != nil {
			return nil, false, err
		}
		candidates := parseTorrentGalaxyResultsWithHost(document, usedHost)
		rawRows := countTorrentGalaxyRows(document)
		if err := validateHTMLCandidates(document, candidates, rawRows); err != nil {
			return nil, false, err
		}
		foundPagination, upstreamHasMore := htmlPaginationHasNext(document, upstreamPage, queryPageNumber)
		if !foundPagination {
			upstreamHasMore = rawRows >= 50
		}
		selected, more := selectHTMLCandidates(candidates, start, upstreamHasMore)
		selected = filterHTMLSearchCandidates(selected, selectedSearchCategories(operationCtx))
		results, err := s.resolveHTMLCandidates(operationCtx, selected, usedHost)
		return results, more, err
	})
}

func rowsWithClass(document *html.Node, element, class string) []*html.Node {
	return htmlDescendants(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.Data == element && (class == "" || htmlHasClass(node, class))
	})
}

func countLimeTorrentsRows(document *html.Node) int {
	count := 0
	for _, row := range rowsWithClass(document, "tr", "") {
		if htmlFirst(row, func(node *html.Node) bool {
			href, _ := htmlAttr(node, "href")
			return node.Type == html.ElementNode && node.Data == "a" &&
				strings.HasPrefix(href, "/") && strings.Contains(href, "-torrent-") && strings.HasSuffix(href, ".html")
		}) != nil {
			count++
		}
	}
	return count
}

func count1337xRows(document *html.Node) int {
	return countRowsWithLink(document, "tr", "", func(href string) bool {
		return strings.HasPrefix(href, "/torrent/")
	})
}

func countTorrentGalaxyRows(document *html.Node) int {
	return countRowsWithLink(document, "div", "tgxtablerow", func(href string) bool {
		return strings.HasPrefix(href, "/post-detail/")
	})
}

func countRowsWithLink(document *html.Node, element, class string, matches func(string) bool) int {
	count := 0
	for _, row := range rowsWithClass(document, element, class) {
		if htmlFirst(row, func(node *html.Node) bool {
			href, _ := htmlAttr(node, "href")
			return node.Type == html.ElementNode && node.Data == "a" && matches(href)
		}) != nil {
			count++
		}
	}
	return count
}

func parseTorrentGalaxyResults(document *html.Node) []htmlSearchCandidate {
	return parseTorrentGalaxyResultsWithHost(document, "torrentgalaxy.info")
}

func parseTorrentGalaxyResultsWithHost(document *html.Node, host string) []htmlSearchCandidate {
	if host == "" {
		host = "torrentgalaxy.info"
	}
	rows := htmlDescendants(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && htmlHasClass(node, "tgxtablerow")
	})
	candidates := make([]htmlSearchCandidate, 0, htmlProviderResultLimit)
	for _, row := range rows {
		if len(candidates) == maxHTMLSearchCandidates {
			break
		}
		anchor := htmlFirst(row, func(node *html.Node) bool {
			href, _ := htmlAttr(node, "href")
			return node.Type == html.ElementNode && node.Data == "a" && strings.HasPrefix(href, "/post-detail/")
		})
		if anchor == nil {
			continue
		}
		href, _ := htmlAttr(anchor, "href")
		name, _ := htmlAttr(anchor, "title")
		if name = boundedSearchValue(name, 500); name == "" {
			name = boundedSearchValue(htmlText(anchor), 500)
		}
		if name == "" {
			continue
		}
		result := searchResult{Name: name, Provider: "TorrentGalaxy clone"}
		for _, link := range htmlDescendants(row, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.Data == "a"
		}) {
			href, _ := htmlAttr(link, "href")
			if category, ok := strings.CutPrefix(href, "/get-posts/category:"); ok {
				for _, id := range nativeResultCategories("torrentgalaxy", strings.TrimSuffix(category, "/")) {
					result.Categories = addSearchCategory(result.Categories, id)
				}
			}
		}
		for _, node := range htmlDescendants(row, func(node *html.Node) bool {
			return node.Type == html.ElementNode && htmlHasClass(node, "badge-secondary")
		}) {
			if size := parseHumanSize(strings.ReplaceAll(htmlText(node), "\u00a0", " ")); size > 0 {
				result.Size = size
				break
			}
		}
		if health := htmlFirst(row, func(node *html.Node) bool {
			title, _ := htmlAttr(node, "title")
			return strings.EqualFold(title, "Seeders/Leechers")
		}); health != nil {
			parts := strings.Split(strings.NewReplacer("[", "", "]", "", " ", "").Replace(htmlText(health)), "/")
			if len(parts) == 2 {
				seeders, leechers := parseNonnegativeInt(parts[0]), parseNonnegativeInt(parts[1])
				result.Seeders, result.Leechers = &seeders, &leechers
			}
		}
		candidates = append(candidates, htmlSearchCandidate{
			result: result, detail: "https://" + host + href,
		})
	}
	return candidates
}

func filterHTMLSearchCandidates(candidates []htmlSearchCandidate, categories []int) []htmlSearchCandidate {
	if len(categories) == 0 {
		return candidates
	}
	filtered := make([]htmlSearchCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		if matchesSearchCategories(candidate.result.Categories, categories) {
			filtered = append(filtered, candidate)
		}
	}
	return filtered
}
