package server

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

var (
	imdbQueryPattern      = regexp.MustCompile(`(?i)\btt(\d{6,10})\b`)
	magnetLinkPattern     = regexp.MustCompile(`(?i)magnet:\?xt=urn:btih:[a-z0-9]{32,40}[^\s"'<>]*`)
	fitGirlSizePattern    = regexp.MustCompile(`(?i)Repack Size:\s*(?:from\s*)?([0-9]+(?:\.[0-9]+)?\s*[KMGT]i?B)`)
	tokyoToshoSizePattern = regexp.MustCompile(`(?i)Size:\s*([0-9]+(?:\.[0-9]+)?\s*[KMGT]i?B)`)
	bt52SizePattern       = regexp.MustCompile(`(?i)(?:Size|大小)\s*[:：]\s*([0-9]+(?:\.[0-9]+)?\s*[KMGT]i?B)`)
	bt52DatePattern       = regexp.MustCompile(`(?:Added|收录时间|时间)\s*[:：]\s*(\d{4}-\d{2}-\d{2})`)
	dmhySortIDPattern     = regexp.MustCompile(`/sort_id/(\d+)`)
)

// 1. TheRARBG (Jackett therarbg.yml) — Movies, TV, Games, Books, Anime, Software
var theRARBGMirrors = []string{"therarbg.com", "therarbg.to"}

func (s *Server) searchTheRARBG(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	selected := selectedSearchCategories(ctx)
	if len(selected) > 0 {
		keys := nativeCategoryKeys("therarbg", selected)
		if len(keys) > 0 && len(keys) <= 3 {
			var combined []searchResult
			more := false
			for _, key := range keys {
				catIDs := nativeResultCategories("therarbg", key)
				catCtx := context.WithValue(ctx, searchCategoriesContextKey{}, catIDs[:1])
				items, next, err := s.cachedProviderSearch(catCtx, "therarbg", query, page, 15*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
					return s.fetchTheRARBGPage(opCtx, query, key, page)
				})
				if err != nil {
					return nil, false, err
				}
				combined = append(combined, items...)
				more = more || next
			}
			return combined, more, nil
		}
	}
	return s.cachedProviderSearch(ctx, "therarbg", query, page, 15*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		return s.fetchTheRARBGPage(opCtx, query, "", page)
	})
}

func (s *Server) fetchTheRARBGPage(ctx context.Context, query, categoryKey string, page int) ([]searchResult, bool, error) {
	catSegment := ""
	if categoryKey != "" {
		catSegment = "category:" + url.PathEscape(categoryKey) + ":"
	}
	path := "/get-posts/" + catSegment + "order:-se:keywords:" + url.PathEscape(query) + ":paginate_by:40:format:json/?page=" + strconv.Itoa(page)
	data, usedHost, err := s.fetchProviderMirrorBytes(ctx, maxSearchResponseBytes, func(host string) string {
		return "https://" + host + path
	}, theRARBGMirrors...)
	if err != nil {
		return nil, false, err
	}
	var payload struct {
		Links struct {
			Next *string `json:"next"`
		} `json:"links"`
		Results []struct {
			PK        any           `json:"pk"`
			Name      string        `json:"n"`
			Category  string        `json:"c"`
			Size      flexibleInt64 `json:"s"`
			Seeders   int           `json:"se"`
			Leechers  int           `json:"le"`
			AddedUnix flexibleInt64 `json:"a"`
			Hash      string        `json:"h"`
		} `json:"results"`
	}
	if err := json.Unmarshal(data, &payload); err != nil || payload.Results == nil {
		return nil, false, errors.New("invalid TheRARBG response")
	}
	results := make([]searchResult, 0, len(payload.Results))
	for _, item := range payload.Results {
		name := boundedSearchValue(item.Name, 500)
		magnet := magnetFromHash(item.Hash, name)
		if name == "" || magnet == "" {
			continue
		}
		seeders := max(item.Seeders, 0)
		leechers := max(item.Leechers, 0)
		published := ""
		if item.AddedUnix > 0 {
			published = time.Unix(int64(item.AddedUnix), 0).UTC().Format(time.RFC3339)
		}
		detailURL := ""
		if pk := strings.TrimSpace(fmt.Sprint(item.PK)); pk != "" && pk != "<nil>" && validSlug(pk) != "" {
			detailURL = "https://" + usedHost + "/post-detail/" + pk + "/"
		}
		catKey := normalizeTheRARBGCategory(item.Category)
		if catKey == "" && categoryKey != "" {
			catKey = categoryKey
		}
		results = append(results, searchResult{
			infoHash:   canonicalInfoHash(item.Hash),
			Name:       name,
			Provider:   "TheRARBG",
			Magnet:     magnet,
			URL:        detailURL,
			Size:       max(int64(item.Size), 0),
			Seeders:    &seeders,
			Leechers:   &leechers,
			Published:  published,
			Categories: nativeResultCategories("therarbg", catKey),
		})
	}
	hasMore := (payload.Links.Next != nil && strings.TrimSpace(*payload.Links.Next) != "") || len(payload.Results) >= 40
	return results, hasMore, nil
}

func normalizeTheRARBGCategory(value string) string {
	trimmed := strings.TrimSpace(value)
	switch strings.ToLower(trimmed) {
	case "e-books", "ebooks", "ebook":
		return "Books"
	case "tv shows", "tv-shows":
		return "TV"
	case "software":
		return "Apps"
	default:
		return trimmed
	}
}

// 2. EZTV (Jackett eztv.yml + official JSON API) — TV Series specialist
var eztvMirrors = []string{"eztvx.to", "eztv.wf"}

func (s *Server) searchEZTV(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	if match := imdbQueryPattern.FindStringSubmatch(query); len(match) == 2 {
		imdbDigits := match[1]
		return s.cachedProviderSearch(ctx, "eztv-imdb", imdbDigits, page, 15*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
			params := url.Values{"imdb_id": {imdbDigits}, "limit": {"50"}, "page": {strconv.Itoa(page)}}
			data, usedHost, err := s.fetchProviderMirrorBytes(opCtx, maxSearchResponseBytes, func(host string) string {
				return "https://" + host + "/api/get-torrents?" + params.Encode()
			}, eztvMirrors...)
			if err != nil {
				return nil, false, err
			}
			return parseEZTVSearchJSON(data, usedHost, 50)
		})
	}
	return s.searchCatalog(ctx, "eztv", query, page, 20*time.Minute, s.loadEZTVCatalog)
}

func (s *Server) loadEZTVCatalog(ctx context.Context) ([]catalogEntry, error) {
	entries := make([]catalogEntry, 0, 300)
	seen := make(map[string]struct{}, 300)
	for page := 1; page <= 3; page++ {
		params := url.Values{"limit": {"100"}, "page": {strconv.Itoa(page)}}
		data, usedHost, err := s.fetchProviderMirrorBytes(ctx, maxSearchResponseBytes, func(host string) string {
			return "https://" + host + "/api/get-torrents?" + params.Encode()
		}, eztvMirrors...)
		if err != nil {
			if len(entries) > 0 {
				break
			}
			return nil, err
		}
		items, _, err := parseEZTVSearchJSON(data, usedHost, 100)
		if err != nil {
			if len(entries) > 0 {
				break
			}
			return nil, err
		}
		for _, item := range items {
			key := searchResultKey(item)
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			entries = append(entries, catalogEntry{
				result: item,
				text:   catalogSearchText(item.Name),
			})
		}
		if len(items) < 100 {
			break
		}
	}
	return entries, nil
}

func parseEZTVSearchJSON(data []byte, usedHost string, pageSize int) ([]searchResult, bool, error) {
	var payload struct {
		Torrents []struct {
			Hash         string        `json:"hash"`
			Magnet       string        `json:"magnet_url"`
			Title        string        `json:"title"`
			TorrentURL   string        `json:"torrent_url"`
			EpisodeURL   string        `json:"episode_url"`
			IMDB         string        `json:"imdb_id"`
			Seeds        int           `json:"seeds"`
			Peers        int           `json:"peers"`
			ReleasedUnix flexibleInt64 `json:"date_released_unix"`
			SizeBytes    flexibleInt64 `json:"size_bytes"`
		} `json:"torrents"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, false, errors.New("invalid EZTV response")
	}
	results := make([]searchResult, 0, len(payload.Torrents))
	for _, item := range payload.Torrents {
		name := boundedSearchValue(item.Title, 500)
		magnet := validMagnet(item.Magnet)
		if magnet == "" {
			magnet = magnetFromHash(item.Hash, name)
		}
		if name == "" || magnet == "" {
			continue
		}
		seeders := max(item.Seeds, 0)
		leechers := max(max(item.Peers, 0)-seeders, 0)
		published := ""
		if item.ReleasedUnix > 0 {
			published = time.Unix(int64(item.ReleasedUnix), 0).UTC().Format(time.RFC3339)
		}
		results = append(results, searchResult{
			infoHash:   canonicalInfoHash(item.Hash),
			Name:       name,
			Provider:   "EZTV",
			Magnet:     magnet,
			Torrent:    validProviderURL(item.TorrentURL, usedHost, "zoink.ch", "eztvx.to", "eztv.wf"),
			URL:        validProviderURL(item.EpisodeURL, usedHost, "eztvx.to", "eztv.wf"),
			Size:       max(int64(item.SizeBytes), 0),
			Seeders:    &seeders,
			Leechers:   &leechers,
			Published:  published,
			Categories: []int{5000},
		})
	}
	return results, len(payload.Torrents) >= pageSize, nil
}

// 3. RuTor (Jackett rutor.yml) — Movies, TV, Games, Books, Science/Docs, Software
var rutorMirrors = []string{"rutor.is", "rutor.info"}

func (s *Server) searchRuTor(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	selected := selectedSearchCategories(ctx)
	if len(selected) > 0 {
		keys := nativeCategoryKeys("rutor", selected)
		if len(keys) > 0 && len(keys) <= 8 {
			var combined []searchResult
			more := false
			for _, key := range keys {
				catIDs := nativeResultCategories("rutor", key)
				catCtx := context.WithValue(ctx, searchCategoriesContextKey{}, catIDs[:1])
				items, next, err := s.cachedProviderSearch(catCtx, "rutor", query, page, 15*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
					return s.fetchRuTorPage(opCtx, query, key, page)
				})
				if err != nil {
					return nil, false, err
				}
				combined = append(combined, items...)
				more = more || next
			}
			return combined, more, nil
		}
	}
	return s.cachedProviderSearch(ctx, "rutor", query, page, 15*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		return s.fetchRuTorPage(opCtx, query, "0", page)
	})
}

func (s *Server) fetchRuTorPage(ctx context.Context, query, catKey string, page int) ([]searchResult, bool, error) {
	rutorPage := max(page-1, 0)
	path := "/search/" + strconv.Itoa(rutorPage) + "/" + url.PathEscape(catKey) + "/100/2/" + url.PathEscape(query)
	document, usedHost, err := s.fetchProviderMirrorHTML(ctx, func(host string) string {
		return "https://" + host + path
	}, rutorMirrors...)
	if err != nil {
		return nil, false, err
	}
	rows := htmlDescendants(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.Data == "tr" &&
			(htmlHasClass(node, "gai") || htmlHasClass(node, "tum"))
	})
	results := make([]searchResult, 0, min(len(rows), 40))
	var assignedCategories []int
	if catKey != "" && catKey != "0" {
		assignedCategories = nativeResultCategories("rutor", catKey)
	}
	for _, row := range rows {
		if len(results) >= 40 {
			break
		}
		var magnet, name, detailHref string
		for _, link := range htmlDescendants(row, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.Data == "a"
		}) {
			href, ok := htmlAttr(link, "href")
			if !ok {
				continue
			}
			if magnet == "" {
				if m := validMagnet(href); m != "" {
					magnet = m
					continue
				}
			}
			if strings.HasPrefix(href, "/torrent/") && name == "" {
				detailHref = href
				name = boundedSearchValue(htmlText(link), 500)
			}
		}
		if name == "" || magnet == "" {
			continue
		}
		var size int64
		cells := htmlDescendants(row, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.Data == "td"
		})
		for _, cell := range cells {
			cleaned := strings.ReplaceAll(htmlText(cell), "\u00a0", " ")
			if parsed := parseHumanSize(cleaned); parsed > 0 {
				size = parsed
				break
			}
		}
		var seedersPtr, leechersPtr *int
		if green := htmlFirst(row, func(node *html.Node) bool { return htmlHasClass(node, "green") }); green != nil {
			sVal := parseHTMLInt(green)
			seedersPtr = &sVal
		}
		if red := htmlFirst(row, func(node *html.Node) bool { return htmlHasClass(node, "red") }); red != nil {
			lVal := parseHTMLInt(red)
			leechersPtr = &lVal
		}
		detailURL := ""
		if detailHref != "" {
			detailURL = validProviderURL("https://"+usedHost+detailHref, usedHost)
		}
		results = append(results, searchResult{
			Name:       name,
			Provider:   "RuTor",
			Magnet:     magnet,
			URL:        detailURL,
			Size:       size,
			Seeders:    seedersPtr,
			Leechers:   leechersPtr,
			Categories: slices.Clone(assignedCategories),
		})
	}
	return results, len(rows) >= 50, nil
}

// 4. Byrutor (Jackett byrutor.yml) — Dedicated PC Games specialist
func (s *Server) searchByrutor(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	if page > 1 {
		return []searchResult{}, false, nil
	}
	if shouldBypassSearchCache(ctx) {
		return s.fetchByrutorResults(ctx, query, 1)
	}
	return s.cachedProviderSearch(ctx, "byrutor", query, page, 30*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		return s.fetchByrutorResults(opCtx, query, 8)
	})
}

func (s *Server) fetchByrutorResults(opCtx context.Context, query string, maxDetails int) ([]searchResult, bool, error) {
	params := url.Values{"mod": {"game_search"}, "action": {"suggest"}, "q": {query}}
	data, err := s.fetchProviderBytes(opCtx, "https://byrutgame.org/engine/ajax/controller.php?"+params.Encode(), maxSearchResponseBytes, "byrutgame.org")
	if err != nil {
		return nil, false, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || string(trimmed) == "[]" {
		return []searchResult{}, false, nil
	}
	var payload struct {
		Items []struct {
			Title string `json:"title"`
			Year  string `json:"year"`
			URL   string `json:"url"`
		} `json:"items"`
	}
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return nil, false, errors.New("invalid Byrutor response")
	}
	limit := min(len(payload.Items), maxDetails)
	results := make([]searchResult, 0, limit)
	for _, item := range payload.Items[:limit] {
		if opCtx.Err() != nil {
			break
		}
		detailURL := validProviderURL(item.URL, "byrutgame.org")
		if detailURL == "" {
			continue
		}
		document, err := s.fetchProviderHTML(opCtx, detailURL, "byrutgame.org")
		if err != nil {
			continue
		}
		magnet := firstHTMLMagnet(document)
		var torrentURL string
		if magnet == "" {
			if dlLink := htmlFirst(document, func(node *html.Node) bool {
				if node.Type != html.ElementNode || node.Data != "a" {
					return false
				}
				href, _ := htmlAttr(node, "href")
				return htmlHasClass(node, "itemdown_games") || strings.Contains(href, "do=download&id=")
			}); dlLink != nil {
				href, _ := htmlAttr(dlLink, "href")
				if strings.HasPrefix(href, "/") {
					href = "https://byrutgame.org" + href
				}
				if dl := validProviderURL(href, "byrutgame.org"); dl != "" {
					magnet = s.resolveProviderMagnetRedirect(opCtx, dl+"&magnet=1", "byrutgame.org")
					if magnet == "" {
						torrentURL = dl
					}
				}
			}
		}
		if magnet == "" && torrentURL == "" {
			continue
		}
		title := strings.TrimSpace(item.Title)
		if h1 := htmlFirst(document, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.Data == "h1"
		}); h1 != nil {
			if full := boundedSearchValue(htmlText(h1), 500); full != "" {
				title = full
			}
		}
		if year := strings.TrimSpace(item.Year); year != "" && !strings.Contains(title, year) {
			title = boundedSearchValue(title+" ("+year+")", 500)
		}
		var size int64
		if sizeNode := htmlFirst(document, func(node *html.Node) bool {
			return htmlHasClass(node, "persize_bottom") || htmlHasClass(node, "size")
		}); sizeNode != nil {
			size = parseHumanSize(strings.ReplaceAll(htmlText(sizeNode), "\u00a0", " "))
		}
		results = append(results, searchResult{
			Name:       boundedSearchValue(title, 500),
			Provider:   "Byrutor",
			Magnet:     magnet,
			Torrent:    torrentURL,
			URL:        detailURL,
			Size:       size,
			Categories: []int{1000},
		})
	}
	if len(payload.Items) > 0 && len(results) == 0 {
		return nil, false, errors.New("Byrutor game pages were unavailable")
	}
	return results, false, nil
}

func (s *Server) resolveProviderMagnetRedirect(ctx context.Context, address string, hosts ...string) string {
	if !exactProviderURL(address, hosts...) {
		return ""
	}
	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return ""
	}
	defer release()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", providerUserAgent)
	client := *s.remote
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return validMagnet(resp.Header.Get("Location"))
}

// 5. FitGirl Repacks — Dedicated PC Game Repacks specialist
func (s *Server) searchFitGirl(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	if page > 1 {
		return []searchResult{}, false, nil
	}
	return s.cachedProviderSearch(ctx, "fitgirl", query, page, 30*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		params := url.Values{"s": {query}, "feed": {"rss2"}}
		data, err := s.fetchProviderBytes(opCtx, "https://fitgirl-repacks.site/?"+params.Encode(), maxSearchResponseBytes, "fitgirl-repacks.site")
		if err != nil {
			return nil, false, err
		}
		return parseFitGirlRSS(bytes.NewReader(data))
	})
}

func parseFitGirlRSS(reader io.Reader) ([]searchResult, bool, error) {
	decoder := xml.NewDecoder(io.LimitReader(reader, maxSearchResponseBytes+1))
	decoder.CharsetReader = charset.NewReaderLabel
	type item struct {
		title, link, pubDate, body string
	}
	var results []searchResult
	var stack []string
	var current *item
	hasChannel := false
	tokens := 0
	for {
		tok, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			if !hasChannel {
				return nil, false, errors.New("invalid FitGirl RSS response")
			}
			return results, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		tokens++
		if tokens > maxCatalogXMLTokens {
			return nil, false, errors.New("FitGirl RSS has too many tokens")
		}
		switch v := tok.(type) {
		case xml.StartElement:
			local := strings.ToLower(v.Name.Local)
			stack = append(stack, local)
			if len(stack) == 2 && stack[0] == "rss" && stack[1] == "channel" {
				hasChannel = true
			}
			if len(stack) > maxSearchXMLDepth {
				return nil, false, errors.New("FitGirl RSS nested too deeply")
			}
			if local == "item" && len(results) < searchPageSize {
				current = &item{}
			}
		case xml.CharData:
			if current == nil || len(stack) == 0 {
				continue
			}
			text := string(v)
			switch stack[len(stack)-1] {
			case "title":
				current.title = appendBounded(current.title, text)
			case "link":
				current.link = appendBounded(current.link, text)
			case "pubdate":
				current.pubDate = appendBounded(current.pubDate, text)
			case "description", "encoded":
				if len(current.body) < 65536 {
					rem := 65536 - len(current.body)
					if len(text) > rem {
						text = text[:rem]
					}
					current.body += text
				}
			}
		case xml.EndElement:
			if strings.EqualFold(v.Name.Local, "item") && current != nil {
				name := boundedSearchValue(current.title, 500)
				rawBody := html.UnescapeString(current.body)
				magnet := ""
				for _, match := range magnetLinkPattern.FindAllString(rawBody, 4) {
					if m := validMagnet(match); m != "" {
						magnet = m
						break
					}
				}
				if name != "" && magnet != "" {
					var size int64
					if m := fitGirlSizePattern.FindStringSubmatch(rawBody); len(m) == 2 {
						size = parseHumanSize(m[1])
					}
					if size == 0 {
						size = magnetSize(magnet)
					}
					results = append(results, searchResult{
						Name:       name,
						Provider:   "FitGirl Repacks",
						Magnet:     magnet,
						URL:        validProviderURL(current.link, "fitgirl-repacks.site"),
						Size:       size,
						Published:  parseSearchDate(current.pubDate),
						Categories: []int{1000},
					})
				}
				current = nil
			}
			if len(stack) == 0 {
				return nil, false, errors.New("invalid FitGirl XML")
			}
			stack = stack[:len(stack)-1]
		}
	}
}

// 6. Kiwix Library — Offline Wikipedia, StackExchange, Gutenberg & Medical ZIM Archives
func (s *Server) searchKiwix(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.cachedProviderSearch(ctx, "kiwix", query, page, 30*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		params := url.Values{
			"q":     {query},
			"count": {strconv.Itoa(searchPageSize)},
			"start": {strconv.Itoa((page - 1) * searchPageSize)},
		}
		data, err := s.fetchProviderBytes(opCtx, "https://opds.library.kiwix.org/catalog/v2/entries?"+params.Encode(), maxSearchResponseBytes, "opds.library.kiwix.org", "library.kiwix.org")
		if err != nil {
			return nil, false, err
		}
		return parseKiwixOPDS(bytes.NewReader(data))
	})
}

func parseKiwixOPDS(reader io.Reader) ([]searchResult, bool, error) {
	decoder := xml.NewDecoder(io.LimitReader(reader, maxSearchResponseBytes+1))
	decoder.CharsetReader = charset.NewReaderLabel
	type entry struct {
		title, summary, updated, torrentURL, webURL string
		size                                        int64
	}
	var results []searchResult
	var stack []string
	var current *entry
	hasFeed := false
	tokens := 0
	for {
		tok, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			if !hasFeed {
				return nil, false, errors.New("invalid Kiwix OPDS feed")
			}
			return results, len(results) >= searchPageSize, nil
		}
		if err != nil {
			return nil, false, err
		}
		tokens++
		if tokens > maxCatalogXMLTokens {
			return nil, false, errors.New("Kiwix OPDS has too many tokens")
		}
		switch v := tok.(type) {
		case xml.StartElement:
			local := strings.ToLower(v.Name.Local)
			stack = append(stack, local)
			if len(stack) == 1 && local == "feed" {
				hasFeed = true
			}
			if len(stack) > maxSearchXMLDepth {
				return nil, false, errors.New("Kiwix OPDS nested too deeply")
			}
			if local == "entry" && len(results) < searchPageSize {
				current = &entry{}
			} else if current != nil && local == "link" {
				var rel, href, length, typ string
				for _, attr := range v.Attr {
					switch strings.ToLower(attr.Name.Local) {
					case "rel":
						rel = attr.Value
					case "href":
						href = attr.Value
					case "length":
						length = attr.Value
					case "type":
						typ = attr.Value
					}
				}
				if strings.Contains(rel, "open-access") || strings.HasSuffix(href, ".zim.meta4") || strings.HasSuffix(href, ".zim.torrent") || typ == "application/x-bittorrent" {
					candidate := strings.TrimSuffix(href, ".meta4")
					if strings.HasSuffix(candidate, ".zim") {
						candidate += ".torrent"
					}
					if valid := validProviderURL(candidate, "kiwix.org"); valid != "" {
						current.torrentURL = valid
						if parsedLen := parseCatalogSize(length); parsedLen > 0 {
							current.size = parsedLen
						}
					}
				} else if current.webURL == "" && strings.HasPrefix(href, "https://") {
					current.webURL = validProviderURL(href, "kiwix.org")
				}
			}
		case xml.CharData:
			if current == nil || len(stack) == 0 {
				continue
			}
			text := string(v)
			switch stack[len(stack)-1] {
			case "title":
				current.title = appendBounded(current.title, text)
			case "summary":
				current.summary = appendBounded(current.summary, text)
			case "updated", "published":
				if current.updated == "" {
					current.updated = appendBounded(current.updated, text)
				}
			}
		case xml.EndElement:
			if strings.EqualFold(v.Name.Local, "entry") && current != nil {
				title := strings.TrimSpace(current.title)
				summary := strings.TrimSpace(current.summary)
				if summary != "" && !strings.EqualFold(summary, title) && len(title) < 60 {
					title = title + " — " + summary
				}
				name := boundedSearchValue(title, 500)
				if name != "" && current.torrentURL != "" {
					results = append(results, searchResult{
						Name:       name,
						Provider:   "Kiwix Library",
						Torrent:    current.torrentURL,
						URL:        current.webURL,
						Size:       current.size,
						Published:  parseSearchDate(current.updated),
						Categories: []int{7000},
					})
				}
				current = nil
			}
			if len(stack) == 0 {
				return nil, false, errors.New("invalid Kiwix XML")
			}
			stack = stack[:len(stack)-1]
		}
	}
}

// 7. LinuxTracker (Jackett linuxtracker.yml) — Open-source OS images & distributions
func (s *Server) searchLinuxTracker(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.cachedProviderSearch(ctx, "linuxtracker", query, page, 30*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		params := url.Values{"q": {query}, "page": {strconv.Itoa(page)}}
		document, err := s.fetchProviderHTML(opCtx, "https://linuxtracker.org/torrents/?"+params.Encode(), "linuxtracker.org")
		if err != nil {
			return nil, false, err
		}
		rows := htmlDescendants(document, func(node *html.Node) bool {
			return node.Type == html.ElementNode && node.Data == "tr"
		})
		results := make([]searchResult, 0, searchPageSize)
		for _, row := range rows {
			if len(results) >= searchPageSize {
				break
			}
			anchor := htmlFirst(row, func(node *html.Node) bool {
				href, _ := htmlAttr(node, "href")
				return node.Type == html.ElementNode && node.Data == "a" && strings.HasPrefix(href, "/torrents/")
			})
			if anchor == nil {
				continue
			}
			href, _ := htmlAttr(anchor, "href")
			rawHash := strings.Trim(strings.TrimPrefix(href, "/torrents/"), "/")
			hash := canonicalInfoHash(rawHash)
			name := boundedSearchValue(htmlText(anchor), 500)
			if hash == "" || name == "" {
				continue
			}
			result := searchResult{
				infoHash:   hash,
				Name:       name,
				Provider:   "LinuxTracker",
				Magnet:     magnetFromHash(hash, name),
				URL:        "https://linuxtracker.org/torrents/" + hash + "/",
				Categories: []int{4000},
			}
			cells := htmlDescendants(row, func(node *html.Node) bool {
				return node.Type == html.ElementNode && node.Data == "td"
			})
			for _, cell := range cells {
				switch {
				case htmlHasClass(cell, "seeds"):
					v := parseHTMLInt(cell)
					result.Seeders = &v
				case htmlHasClass(cell, "leeches"):
					v := parseHTMLInt(cell)
					result.Leechers = &v
				default:
					text := strings.ReplaceAll(htmlText(cell), "\u00a0", " ")
					if result.Size == 0 {
						if sz := parseHumanSize(text); sz > 0 {
							result.Size = sz
						}
					}
					if result.Published == "" {
						if dt := parseSearchDate(text); dt != "" {
							result.Published = dt
						}
					}
				}
			}
			results = append(results, result)
		}
		return results, len(results) >= searchPageSize, nil
	})
}

// 8. DMHY / 动漫花园 (Jackett dmhy.yml) — Anime, Manga, Games, Music, JP Drama
func (s *Server) searchDMHY(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	if page > 1 {
		return []searchResult{}, false, nil
	}
	selected := selectedSearchCategories(ctx)
	if len(selected) > 0 {
		keys := nativeCategoryKeys("dmhy", selected)
		if len(keys) > 0 && len(keys) <= 6 {
			var combined []searchResult
			for _, key := range keys {
				catIDs := nativeResultCategories("dmhy", key)
				catCtx := context.WithValue(ctx, searchCategoriesContextKey{}, catIDs[:1])
				items, _, err := s.cachedProviderSearch(catCtx, "dmhy", query, 1, 20*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
					return s.fetchDMHYFeed(opCtx, query, key)
				})
				if err != nil {
					return nil, false, err
				}
				combined = append(combined, items...)
			}
			return combined, false, nil
		}
	}
	return s.cachedProviderSearch(ctx, "dmhy", query, 1, 20*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		return s.fetchDMHYFeed(opCtx, query, "")
	})
}

func (s *Server) fetchDMHYFeed(ctx context.Context, query, sortID string) ([]searchResult, bool, error) {
	params := url.Values{"keyword": {query}}
	if sortID != "" {
		params.Set("sort_id", sortID)
	}
	data, err := s.fetchProviderBytes(ctx, "https://share.dmhy.org/topics/rss/rss.xml?"+params.Encode(), maxSearchResponseBytes, "share.dmhy.org")
	if err != nil {
		return nil, false, err
	}
	return parseDMHYRSS(bytes.NewReader(data), sortID)
}

func parseDMHYRSS(reader io.Reader, fallbackSortID string) ([]searchResult, bool, error) {
	decoder := xml.NewDecoder(io.LimitReader(reader, maxSearchResponseBytes+1))
	decoder.CharsetReader = charset.NewReaderLabel
	type item struct {
		title, link, pubDate, enclosure, enclosureLength, catDomain, catLabel string
	}
	var results []searchResult
	var stack []string
	var current *item
	hasChannel := false
	tokens := 0
	for {
		tok, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			if !hasChannel {
				return nil, false, errors.New("invalid DMHY RSS response")
			}
			return results, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		tokens++
		if tokens > maxCatalogXMLTokens {
			return nil, false, errors.New("DMHY RSS has too many tokens")
		}
		switch v := tok.(type) {
		case xml.StartElement:
			local := strings.ToLower(v.Name.Local)
			stack = append(stack, local)
			if len(stack) == 2 && stack[0] == "rss" && stack[1] == "channel" {
				hasChannel = true
			}
			if len(stack) > maxSearchXMLDepth {
				return nil, false, errors.New("DMHY RSS nested too deeply")
			}
			if local == "item" && len(results) < 40 {
				current = &item{}
			} else if current != nil && local == "enclosure" {
				for _, attr := range v.Attr {
					switch strings.ToLower(attr.Name.Local) {
					case "url":
						current.enclosure = attr.Value
					case "length":
						current.enclosureLength = attr.Value
					}
				}
			} else if current != nil && local == "category" {
				for _, attr := range v.Attr {
					if strings.EqualFold(attr.Name.Local, "domain") {
						current.catDomain = attr.Value
					}
				}
			}
		case xml.CharData:
			if current == nil || len(stack) == 0 {
				continue
			}
			text := string(v)
			switch stack[len(stack)-1] {
			case "title":
				current.title = appendBounded(current.title, text)
			case "link":
				current.link = appendBounded(current.link, text)
			case "pubdate":
				current.pubDate = appendBounded(current.pubDate, text)
			case "category":
				current.catLabel = appendBounded(current.catLabel, text)
			}
		case xml.EndElement:
			if strings.EqualFold(v.Name.Local, "item") && current != nil {
				name := boundedSearchValue(current.title, 500)
				magnet := validMagnet(current.enclosure)
				if magnet == "" {
					magnet = validMagnet(current.link)
				}
				if name != "" && magnet != "" {
					catKey := ""
					if m := dmhySortIDPattern.FindStringSubmatch(current.catDomain); len(m) == 2 {
						catKey = m[1]
					}
					if catKey == "" {
						catKey = strings.TrimSpace(current.catLabel)
					}
					if catKey == "" {
						catKey = fallbackSortID
					}
					size := parseCatalogSize(current.enclosureLength)
					if size == 0 {
						size = magnetSize(magnet)
					}
					results = append(results, searchResult{
						Name:       name,
						Provider:   "DMHY",
						Magnet:     magnet,
						URL:        validProviderURL(current.link, "dmhy.org"),
						Size:       size,
						Published:  parseSearchDate(current.pubDate),
						Categories: nativeResultCategories("dmhy", catKey),
					})
				}
				current = nil
			}
			if len(stack) == 0 {
				return nil, false, errors.New("invalid DMHY XML")
			}
			stack = stack[:len(stack)-1]
		}
	}
}

// 9. Tokyo Toshokan (Jackett tokyotosho.yml) — Anime, Manga, Drama, Music
var tokyoToshoMirrors = []string{"www.tokyotosho.se", "www.tokyotosho.info"}

func (s *Server) searchTokyoTosho(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	if page > 1 {
		return []searchResult{}, false, nil
	}
	selected := selectedSearchCategories(ctx)
	if len(selected) > 0 {
		keys := nativeCategoryKeys("tokyotosho", selected)
		if len(keys) > 0 && len(keys) <= 6 {
			var combined []searchResult
			for _, key := range keys {
				catIDs := nativeResultCategories("tokyotosho", key)
				catCtx := context.WithValue(ctx, searchCategoriesContextKey{}, catIDs[:1])
				items, _, err := s.cachedProviderSearch(catCtx, "tokyotosho", query, 1, 20*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
					return s.fetchTokyoToshoFeed(opCtx, query, key)
				})
				if err != nil {
					return nil, false, err
				}
				combined = append(combined, items...)
			}
			return combined, false, nil
		}
	}
	return s.cachedProviderSearch(ctx, "tokyotosho", query, 1, 20*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		return s.fetchTokyoToshoFeed(opCtx, query, "")
	})
}

func (s *Server) fetchTokyoToshoFeed(ctx context.Context, query, typeKey string) ([]searchResult, bool, error) {
	params := url.Values{"terms": {query}}
	if typeKey != "" {
		params.Set("type", typeKey)
	}
	data, usedHost, err := s.fetchProviderMirrorBytes(ctx, maxSearchResponseBytes, func(host string) string {
		return "https://" + host + "/rss.php?" + params.Encode()
	}, tokyoToshoMirrors...)
	if err != nil {
		return nil, false, err
	}
	items, err := parseCatalogXML(bytes.NewReader(data))
	if err != nil {
		return nil, false, errors.New("invalid Tokyo Toshokan response")
	}
	results := make([]searchResult, 0, min(len(items), 40))
	for _, item := range items {
		if len(results) >= 40 {
			break
		}
		name := boundedSearchValue(item.title, 500)
		if name == "" {
			continue
		}
		desc := html.UnescapeString(item.description)
		magnet := validMagnet(item.link)
		if magnet == "" {
			if match := magnetLinkPattern.FindString(desc); match != "" {
				magnet = validMagnet(match)
			}
		}
		if magnet == "" && item.infoHash != "" {
			magnet = magnetFromHash(item.infoHash, name)
		}
		torrentURL := validProviderURL(item.enclosure, usedHost, "tokyotosho.se", "tokyotosho.info", "nyaa.si")
		if torrentURL == "" {
			torrentURL = validProviderURL(item.link, "nyaa.si")
		}
		if magnet == "" && torrentURL == "" {
			continue
		}
		var size int64
		if m := tokyoToshoSizePattern.FindStringSubmatch(desc); len(m) == 2 {
			size = parseHumanSize(m[1])
		}
		if size == 0 {
			size = parseCatalogSize(item.size)
		}
		catKey := tokyoToshoCategoryKey(item.category)
		if catKey == "" {
			catKey = typeKey
		}
		results = append(results, searchResult{
			Name:       name,
			Provider:   "Tokyo Toshokan",
			Magnet:     magnet,
			Torrent:    torrentURL,
			URL:        validProviderURL(item.guid, usedHost, "tokyotosho.se", "tokyotosho.info"),
			Size:       size,
			Published:  parseSearchDate(item.published),
			Categories: nativeResultCategories("tokyotosho", catKey),
		})
	}
	return results, false, nil
}

func tokyoToshoCategoryKey(label string) string {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "1", "anime":
		return "1"
	case "10", "non-english", "non-english anime":
		return "10"
	case "3", "manga":
		return "3"
	case "8", "drama":
		return "8"
	case "2", "music":
		return "2"
	case "9", "music video":
		return "9"
	case "7", "raw", "raws":
		return "7"
	case "11", "batch":
		return "11"
	case "5", "other":
		return "5"
	case "4", "hentai":
		return "4"
	case "12", "hentai (anime)":
		return "12"
	case "13", "hentai (manga)":
		return "13"
	case "14", "hentai (games)":
		return "14"
	case "15", "jav":
		return "15"
	default:
		return strings.TrimSpace(label)
	}
}

// 10. 52BT (Jackett 52bt.yml) — Video, Documents/Books, Archives, Software
var bt52Mirrors = []string{"ytxwhdnw.529075.xyz", "u5m2egbz.529076.xyz"}

func (s *Server) search52BT(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	selected := selectedSearchCategories(ctx)
	if len(selected) > 0 {
		keys := nativeCategoryKeys("52bt", selected)
		if len(keys) > 0 && len(keys) <= 4 {
			var combined []searchResult
			more := false
			for _, key := range keys {
				catIDs := nativeResultCategories("52bt", key)
				catCtx := context.WithValue(ctx, searchCategoriesContextKey{}, catIDs[:1])
				items, next, err := s.cachedProviderSearch(catCtx, "52bt", query, page, 15*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
					return s.fetch52BTPage(opCtx, query, key, page)
				})
				if err != nil {
					return nil, false, err
				}
				combined = append(combined, items...)
				more = more || next
			}
			return combined, more, nil
		}
	}
	return s.cachedProviderSearch(ctx, "52bt", query, page, 15*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		return s.fetch52BTPage(opCtx, query, "0", page)
	})
}

func (s *Server) fetch52BTPage(ctx context.Context, query, catKey string, page int) ([]searchResult, bool, error) {
	path := "/search-" + url.PathEscape(query) + "-" + url.PathEscape(catKey) + "-2-" + strconv.Itoa(page) + ".html?lang=en"
	document, usedHost, err := s.fetchProviderMirrorHTML(ctx, func(host string) string {
		return "https://" + host + path
	}, bt52Mirrors...)
	if err != nil {
		return nil, false, err
	}
	cards := htmlDescendants(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && (node.Data == "article" || htmlHasClass(node, "resource-card"))
	})
	results := make([]searchResult, 0, searchPageSize)
	for _, card := range cards {
		if len(results) >= searchPageSize {
			break
		}
		anchor := htmlFirst(card, func(node *html.Node) bool {
			href, _ := htmlAttr(node, "href")
			return node.Type == html.ElementNode && node.Data == "a" && strings.HasPrefix(href, "/hash/")
		})
		if anchor == nil {
			continue
		}
		href, _ := htmlAttr(anchor, "href")
		rawHash := strings.TrimSuffix(strings.TrimPrefix(href, "/hash/"), ".html")
		rawHash = strings.Trim(rawHash, "/")
		hash := canonicalInfoHash(rawHash)
		if hash == "" {
			continue
		}
		rawTitle := htmlText(anchor)
		detectedCatKey, cleanTitle := parse52BTBadgeAndTitle(rawTitle)
		if detectedCatKey == "" && catKey != "0" {
			detectedCatKey = catKey
		}
		name := boundedSearchValue(cleanTitle, 500)
		if name == "" {
			continue
		}
		cardText := strings.ReplaceAll(htmlText(card), "\u00a0", " ")
		var size int64
		if m := bt52SizePattern.FindStringSubmatch(cardText); len(m) == 2 {
			size = parseHumanSize(m[1])
		}
		var published string
		if m := bt52DatePattern.FindStringSubmatch(cardText); len(m) == 2 {
			published = parseSearchDate(m[1])
		}
		results = append(results, searchResult{
			infoHash:   hash,
			Name:       name,
			Provider:   "52BT",
			Magnet:     magnetFromHash(hash, name),
			URL:        validProviderURL("https://"+usedHost+href, usedHost),
			Size:       size,
			Published:  published,
			Categories: nativeResultCategories("52bt", detectedCatKey),
		})
	}
	return results, len(cards) >= 10, nil
}

func parse52BTBadgeAndTitle(raw string) (string, string) {
	trimmed := strings.TrimSpace(raw)
	for _, pair := range [][2]string{
		{"【Video】", "1"}, {"[Video]", "1"}, {"【影视】", "1"}, {"【视频】", "1"},
		{"【Music】", "2"}, {"[Music]", "2"}, {"【音乐】", "2"}, {"【音频】", "2"},
		{"【Images】", "3"}, {"[Images]", "3"}, {"【图像】", "3"}, {"【图片】", "3"},
		{"【Documents】", "4"}, {"[Documents]", "4"}, {"【Books】", "4"}, {"【文档】", "4"}, {"【电子书】", "4"},
		{"【Archives】", "5"}, {"[Archives]", "5"}, {"【压缩包】", "5"}, {"【压缩】", "5"},
		{"【Software】", "6"}, {"[Software]", "6"}, {"【软件】", "6"},
		{"【Other】", "7"}, {"[Other]", "7"}, {"【其他】", "7"},
	} {
		if after, ok := strings.CutPrefix(trimmed, pair[0]); ok {
			return pair[1], strings.TrimSpace(after)
		}
	}
	return "", trimmed
}

// 11. Optional custom Jackett / Prowlarr Torznab endpoint (JACKETT_URL + JACKETT_API_KEY)
func (s *Server) jackettConfigured() bool {
	return strings.TrimSpace(s.JackettURL) != ""
}

func (s *Server) searchJackettTorznab(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	endpoint, err := url.Parse(strings.TrimSpace(s.JackettURL))
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.Host == "" {
		return nil, false, errors.New("invalid Jackett Torznab URL")
	}
	return s.cachedProviderSearch(ctx, "jackett", query, page, 2*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		release, err := s.acquireProviderRequest(opCtx)
		if err != nil {
			return nil, false, err
		}
		defer release()

		target := *endpoint
		params := target.Query()
		params.Set("t", "search")
		params.Set("q", query)
		params.Set("limit", strconv.Itoa(searchPageSize))
		params.Set("offset", strconv.Itoa((page-1)*searchPageSize))
		if key := strings.TrimSpace(s.JackettAPIKey); key != "" {
			params.Set("apikey", key)
		}
		if selected := selectedSearchCategories(opCtx); len(selected) > 0 {
			var stdCats []string
			for _, id := range selected {
				if id >= 1000 && id <= 8999 {
					stdCats = append(stdCats, strconv.Itoa(id))
				}
			}
			if len(stdCats) > 0 {
				params.Set("cat", strings.Join(stdCats, ","))
			}
		}
		target.RawQuery = params.Encode()

		req, err := http.NewRequestWithContext(opCtx, http.MethodGet, target.String(), nil)
		if err != nil {
			return nil, false, err
		}
		req.Header.Set("User-Agent", providerUserAgent)
		client := &http.Client{Timeout: searchProviderTimeout}
		if s.remote != nil && s.remote.Transport != nil && endpoint.Scheme == "https" {
			// Reuse custom transport in tests while allowing admin-configured local Jackett HTTP endpoints in production.
			if _, isCustom := s.remote.Transport.(*http.Transport); !isCustom {
				client.Transport = s.remote.Transport
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, false, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, false, errors.New("Jackett Torznab request failed")
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxSearchResponseBytes+1))
		if err != nil || int64(len(data)) > maxSearchResponseBytes {
			return nil, false, errors.New("invalid Jackett Torznab response size")
		}
		items, err := parseTorlockFeed(bytes.NewReader(data))
		if err != nil {
			return nil, false, errors.New("invalid Jackett Torznab XML")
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
			torrentURL := validHTTPSource(item.link)
			if name == "" || (magnet == "" && torrentURL == "") {
				continue
			}
			seeders := max(item.seeders, 0)
			leechers := max(max(item.peers, 0)-seeders, 0)
			var cats []int
			for _, id := range item.categories {
				cats = addSearchCategory(cats, id)
			}
			if c, err := strconv.Atoi(strings.TrimSpace(item.category)); err == nil {
				if _, ok := searchCategoriesByID[c]; ok {
					cats = addSearchCategory(cats, c)
				} else if base := (c / 1000) * 1000; base >= 1000 && base <= 8000 {
					cats = addSearchCategory(cats, base)
				}
			}
			results = append(results, searchResult{
				infoHash:   canonicalInfoHash(item.infoHash),
				Name:       name,
				Provider:   "Jackett",
				Indexer:    boundedSearchValue(item.indexer, 120),
				Magnet:     magnet,
				Torrent:    torrentURL,
				URL:        validHTTPSource(item.details),
				Size:       parseCatalogSize(item.size),
				Seeders:    &seeders,
				Leechers:   &leechers,
				Published:  parseSearchDate(item.published),
				Categories: cats,
			})
		}
		return results, len(items) >= searchPageSize, nil
	})
}
