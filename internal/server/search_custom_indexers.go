package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpillora/cloud-torrent/internal/ed2k"
	"github.com/jpillora/cloud-torrent/internal/netpolicy"
	"golang.org/x/net/html"
)

const maxCustomIndexers = 20

var (
	genericSizePattern      = regexp.MustCompile(`(?i)\b([0-9]+(?:\.[0-9]+)?\s*[KMGT]i?B)\b`)
	genericExactSizePattern = regexp.MustCompile(`(?i)^([0-9]+(?:\.[0-9]+)?)\s*([KMGT])i?B$`)
	genericSeedersPattern   = regexp.MustCompile(`^\d{1,6}$`)
)

func parseHumanByteSize(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if n := parseCatalogSize(raw); n > 0 {
		return n
	}
	m := genericExactSizePattern.FindStringSubmatch(raw)
	if len(m) != 3 {
		return 0
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil || val <= 0 {
		return 0
	}
	var mult float64 = 1
	switch strings.ToUpper(m[2]) {
	case "K":
		mult = 1 << 10
	case "M":
		mult = 1 << 20
	case "G":
		mult = 1 << 30
	case "T":
		mult = 1 << 40
	}
	return int64(val * mult)
}

type builtinIndexerOverride struct {
	Enabled     *bool   `json:"enabled,omitempty"`
	MirrorHost  string  `json:"mirrorHost,omitempty"`
	WeightBoost float64 `json:"weightBoost,omitempty"`
}

type customIndexerDefinition struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"` // "rss" | "torznab" | "html"
	URL        string `json:"url"`
	APIKey     string `json:"apiKey,omitempty"`
	Cookie     string `json:"cookie,omitempty"`
	Categories []int  `json:"categories,omitempty"`
	Enabled    bool   `json:"enabled"`
}

func (c customIndexerDefinition) providerID() string {
	if strings.HasPrefix(c.ID, "custom-") {
		return c.ID
	}
	return "custom-" + c.ID
}

type builtinIndexerStatus struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Domains        []string `json:"domains,omitempty"`
	DefaultMirrors []string `json:"defaultMirrors,omitempty"`
	MirrorHost     string   `json:"mirrorHost,omitempty"`
	PreferredHost  string   `json:"preferredHost,omitempty"`
	Enabled        bool     `json:"enabled"`
	WeightBoost    float64  `json:"weightBoost"`
	EffectiveScore int      `json:"effectiveScore"`
	Status         string   `json:"status"`
	LatencyMs      int      `json:"latencyMs,omitempty"`
}

type customIndexerPublic struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	URL           string `json:"url"`
	HasAPIKey     bool   `json:"hasApiKey"`
	APIKeyPreview string `json:"apiKeyPreview,omitempty"`
	HasCookie     bool   `json:"hasCookie"`
	CookiePreview string `json:"cookiePreview,omitempty"`
	Categories    []int  `json:"categories"`
	Enabled       bool   `json:"enabled"`
	Status        string `json:"status,omitempty"`
	LatencyMs     int    `json:"latencyMs,omitempty"`
}

type customIndexerUpsert struct {
	ID          string  `json:"id,omitempty"`
	Name        string  `json:"name"`
	Kind        string  `json:"kind"`
	URL         string  `json:"url"`
	APIKey      *string `json:"apiKey,omitempty"`
	ClearAPIKey bool    `json:"clearApiKey,omitempty"`
	Cookie      *string `json:"cookie,omitempty"`
	ClearCookie bool    `json:"clearCookie,omitempty"`
	Categories  []int   `json:"categories,omitempty"`
	Enabled     bool    `json:"enabled"`
}

func newCustomIndexerID() string {
	var raw [6]byte
	_, _ = rand.Read(raw[:])
	return "custom-" + hex.EncodeToString(raw[:])
}

func validateMirrorHostname(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	trimmed = strings.TrimPrefix(strings.TrimPrefix(trimmed, "https://"), "http://")
	trimmed = strings.TrimSuffix(trimmed, "/")
	if trimmed == "" || strings.ContainsAny(trimmed, "/?#@:[] \t\r\n") || !strings.Contains(trimmed, ".") ||
		strings.EqualFold(trimmed, "localhost") || net.ParseIP(trimmed) != nil {
		return "", errors.New("mirror domain must be a bare public hostname such as mirror.example.org")
	}
	return strings.ToLower(boundedSearchValue(trimmed, 160)), nil
}

func validateCustomIndexerURL(raw, kind string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("custom indexer URL is required")
	}
	sample := strings.ReplaceAll(trimmed, "{q}", "test")
	sample = strings.ReplaceAll(sample, "{page}", "1")
	parsed, err := url.Parse(sample)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("custom indexer URL must be a valid http(s) URL")
	}
	if parsed.User != nil {
		return "", errors.New("custom indexer URL must not embed username/password credentials")
	}
	if kind != "rss" && kind != "torznab" && kind != "html" {
		return "", errors.New("custom indexer kind must be rss, torznab, or html")
	}
	return boundedSearchValue(trimmed, 1024), nil
}

func customIndexerOrigin(raw string) (scheme, host, port string, ok bool) {
	sample := strings.ReplaceAll(strings.TrimSpace(raw), "{q}", "test")
	sample = strings.ReplaceAll(sample, "{page}", "1")
	parsed, err := url.Parse(sample)
	if err != nil || parsed.Host == "" {
		return "", "", "", false
	}
	scheme = strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", "", false
	}
	host = strings.TrimRight(strings.ToLower(parsed.Hostname()), ".")
	if host == "" {
		return "", "", "", false
	}
	port = parsed.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return scheme, host, port, true
}

func sameCustomIndexerOrigin(a, b string) bool {
	sa, ha, pa, oka := customIndexerOrigin(a)
	sb, hb, pb, okb := customIndexerOrigin(b)
	return oka && okb && sa == sb && ha == hb && pa == pb
}

func sanitizeCustomCategories(cats []int) []int {
	var out []int
	for _, c := range cats {
		if c >= 1000 && c <= 12000 && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return []int{2000, 5000}
	}
	return out
}

func (s *Server) providerMirrors(providerID string, defaults ...string) []string {
	ov, ok := s.getIntegrations().IndexerOverrides[providerID]
	if !ok || strings.TrimSpace(ov.MirrorHost) == "" {
		return defaults
	}
	custom := strings.TrimSpace(ov.MirrorHost)
	out := make([]string, 0, len(defaults)+1)
	out = append(out, custom)
	for _, host := range defaults {
		if !strings.EqualFold(host, custom) {
			out = append(out, host)
		}
	}
	return out
}

func (s *Server) enabledCustomIndexers() []customIndexerDefinition {
	cfg := s.getIntegrations()
	var list []customIndexerDefinition
	for _, item := range cfg.CustomIndexers {
		if item.Enabled && strings.TrimSpace(item.URL) != "" {
			list = append(list, item)
		}
	}
	return list
}

func (s *Server) customSearchProviders() []searchProvider {
	enabled := s.enabledCustomIndexers()
	providers := make([]searchProvider, 0, len(enabled))
	for _, item := range enabled {
		def := item
		pid := def.providerID()
		cats := sanitizeCustomCategories(def.Categories)
		maxPage := 1
		if def.Kind == "torznab" || strings.Contains(def.URL, "{page}") {
			maxPage = 10
		}
		providers = append(providers, searchProvider{
			id:         pid,
			name:       def.Name,
			categories: cats,
			filtering:  "native",
			maxPage:    maxPage,
			search: func(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
				return s.executeCustomIndexer(ctx, def, query, page)
			},
		})
	}
	return providers
}

func (s *Server) executeCustomIndexer(ctx context.Context, def customIndexerDefinition, query string, page int) ([]searchResult, bool, error) {
	return s.cachedProviderSearch(ctx, def.providerID(), query, page, 3*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		return s.runCustomIndexerDirect(opCtx, def, query, page)
	})
}

func (s *Server) runCustomIndexerDirect(ctx context.Context, def customIndexerDefinition, query string, page int) ([]searchResult, bool, error) {
	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, false, err
	}
	defer release()

	targetStr := def.URL
	hasQueryPlaceholder := strings.Contains(targetStr, "{q}")
	if hasQueryPlaceholder {
		targetStr = strings.ReplaceAll(targetStr, "{q}", url.QueryEscape(query))
	}
	targetStr = strings.ReplaceAll(targetStr, "{page}", strconv.Itoa(max(page, 1)))

	parsed, err := url.Parse(targetStr)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, false, errors.New("invalid custom indexer URL")
	}

	if def.Kind == "torznab" {
		params := parsed.Query()
		if params.Get("t") == "" {
			params.Set("t", "search")
		}
		if !hasQueryPlaceholder && query != "" {
			params.Set("q", query)
		}
		params.Set("limit", strconv.Itoa(searchPageSize))
		params.Set("offset", strconv.Itoa((max(page, 1)-1)*searchPageSize))
		if key := strings.TrimSpace(def.APIKey); key != "" {
			params.Set("apikey", key)
		}
		parsed.RawQuery = params.Encode()
	} else if key := strings.TrimSpace(def.APIKey); key != "" && parsed.Query().Get("passkey") == "" && parsed.Query().Get("apikey") == "" {
		params := parsed.Query()
		params.Set("passkey", key)
		parsed.RawQuery = params.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, false, errors.New("invalid custom indexer request")
	}
	req.Header.Set("User-Agent", providerUserAgent)
	if cookie := strings.TrimSpace(def.Cookie); cookie != "" {
		req.Header.Set("Cookie", cookie)
	}

	baseClient := s.httpClient()
	client := *baseClient
	client.Timeout = searchProviderTimeout
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 5 || next.URL.User != nil || (next.URL.Scheme != "http" && next.URL.Scheme != "https") {
			return errInvalidProviderRedirect
		}
		if len(via) > 0 {
			if via[0].URL.Scheme == "https" && next.URL.Scheme != "https" {
				return errInvalidProviderRedirect
			}
			if !strings.EqualFold(next.URL.Hostname(), via[0].URL.Hostname()) {
				next.Header.Del("Cookie")
				next.Header.Del("Authorization")
			}
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		switch {
		case errors.Is(err, errInvalidProviderRedirect):
			return nil, false, errInvalidProviderRedirect
		case errors.Is(err, netpolicy.ErrDisallowedDestination):
			return nil, false, netpolicy.ErrDisallowedDestination
		case errors.Is(err, context.DeadlineExceeded):
			return nil, false, errors.New("custom indexer request timed out")
		case errors.Is(err, context.Canceled):
			return nil, false, context.Canceled
		default:
			return nil, false, errors.New("custom indexer connection failed")
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("custom indexer returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSearchResponseBytes+1))
	if err != nil || int64(len(data)) > maxSearchResponseBytes {
		return nil, false, errors.New("custom indexer response exceeded size limit")
	}

	defaultCats := sanitizeCustomCategories(def.Categories)
	if def.Kind == "html" {
		results, parseErr := parseGenericHTMLMagnetPage(data, parsed, def.Name, defaultCats, query, !hasQueryPlaceholder)
		return results, false, parseErr
	}

	items, err := parseTorlockFeed(bytes.NewReader(data))
	if err != nil {
		return nil, false, errors.New("invalid RSS or Torznab XML feed")
	}
	needLocalFilter := def.Kind == "rss" && !hasQueryPlaceholder && strings.TrimSpace(query) != ""
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))

	results := make([]searchResult, 0, len(items))
	for _, item := range items {
		name := boundedSearchValue(item.title, 500)
		if name == "" {
			continue
		}
		if needLocalFilter {
			lowerName := strings.ToLower(name)
			matchedAll := true
			for _, tok := range tokens {
				if !strings.Contains(lowerName, tok) {
					matchedAll = false
					break
				}
			}
			if !matchedAll {
				continue
			}
		}
		magnet := validMagnet(item.magnet)
		if magnet == "" {
			magnet = validMagnet(item.link)
		}
		if magnet == "" {
			magnet = magnetFromHash(item.infoHash, name)
		}
		ed2kURI := validED2KLink(item.link)
		if ed2kURI == "" {
			ed2kURI = validED2KLink(item.magnet)
		}
		torrentURL := validHTTPSource(item.link)
		if magnet == "" && ed2kURI == "" && torrentURL == "" {
			continue
		}
		var ed2kID string
		var sizeBytes = parseCatalogSize(item.size)
		if ed2kURI != "" {
			if parsedED2K, err := parseED2KFileLink(ed2kURI); err == nil {
				ed2kID = parsedED2K.TransferID()
				if sizeBytes <= 0 {
					sizeBytes = parsedED2K.Size
				}
			}
		}
		seeders := max(item.seeders, 0)
		leechers := max(max(item.peers, 0)-seeders, 0)
		cats := slices.Clone(defaultCats)
		for _, id := range item.categories {
			cats = addSearchCategory(cats, id)
		}
		if c, err := strconv.Atoi(strings.TrimSpace(item.category)); err == nil && c >= 1000 {
			if _, ok := searchCategoriesByID[c]; ok {
				cats = addSearchCategory(cats, c)
			}
		}
		results = append(results, searchResult{
			infoHash:   canonicalInfoHash(item.infoHash),
			ed2kHash:   ed2kID,
			Name:       name,
			Provider:   def.Name,
			Indexer:    boundedSearchValue(item.indexer, 120),
			Magnet:     magnet,
			ED2K:       ed2kURI,
			Torrent:    torrentURL,
			URL:        validHTTPSource(item.details),
			Size:       sizeBytes,
			Seeders:    &seeders,
			Leechers:   &leechers,
			Published:  parseSearchDate(item.published),
			Categories: cats,
		})
	}
	return results, def.Kind == "torznab" && len(items) >= searchPageSize, nil
}

// parseGenericHTMLMagnetPage implements a Cardigann-style generic HTML magnet
// extractor: it walks table rows / list items / cards containing magnet links
// and extracts the release title, file size, and seeders automatically.
func parseGenericHTMLMagnetPage(
	body []byte,
	baseURL *url.URL,
	providerName string,
	defaultCats []int,
	query string,
	filterByQuery bool,
) ([]searchResult, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid HTML response")
	}
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	seen := make(map[string]struct{})
	var results []searchResult

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if len(results) >= 60 {
			return
		}
		if n.Type == html.ElementNode && n.Data == "a" {
			rawHref, _ := htmlAttr(n, "href")
			href := strings.TrimSpace(rawHref)
			if magnet := validMagnet(href); magnet != "" {
				hash := magnetHash(magnet)
				key := hash
				if key == "" {
					key = magnet
				}
				if _, exists := seen[key]; !exists {
					seen[key] = struct{}{}
					container := findMagnetRowContainer(n)
					title, detailURL, sizeBytes, seeders := extractMagnetRowDetails(container, n, magnet, baseURL)
					if title != "" {
						keep := true
						if filterByQuery && len(tokens) > 0 {
							lower := strings.ToLower(title)
							for _, tok := range tokens {
								if !strings.Contains(lower, tok) {
									keep = false
									break
								}
							}
						}
						if keep {
							res := searchResult{
								infoHash:   hash,
								Name:       boundedSearchValue(title, 500),
								Provider:   providerName,
								Magnet:     magnet,
								URL:        detailURL,
								Size:       sizeBytes,
								Categories: slices.Clone(defaultCats),
							}
							if seeders >= 0 {
								s := seeders
								res.Seeders = &s
							}
							results = append(results, res)
						}
					}
				}
			} else if parsedED2K, pErr := parseED2KFileLink(href); pErr == nil {
				key := "ed2k:" + parsedED2K.TransferID()
				if _, exists := seen[key]; !exists {
					seen[key] = struct{}{}
					container := findMagnetRowContainer(n)
					title, detailURL, sizeBytes, seeders := extractMagnetRowDetails(container, n, "", baseURL)
					if title == "" {
						title = parsedED2K.Name
					}
					if sizeBytes <= 0 {
						sizeBytes = parsedED2K.Size
					}
					if title != "" {
						keep := true
						if filterByQuery && len(tokens) > 0 {
							lower := strings.ToLower(title)
							for _, tok := range tokens {
								if !strings.Contains(lower, tok) {
									keep = false
									break
								}
							}
						}
						if keep {
							res := searchResult{
								ed2kHash:   parsedED2K.TransferID(),
								Name:       boundedSearchValue(title, 500),
								Provider:   providerName,
								ED2K:       parsedED2K.String(),
								URL:        detailURL,
								Size:       sizeBytes,
								Categories: slices.Clone(defaultCats),
							}
							if seeders >= 0 {
								s := seeders
								res.Seeders = &s
							}
							results = append(results, res)
						}
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if len(results) == 0 {
		for _, lnk := range ed2k.ExtractLinks(bytes.NewReader(body), 60) {
			if lnk.Kind != ed2k.KindFile {
				continue
			}
			key := "ed2k:" + lnk.TransferID()
			if _, exists := seen[key]; exists {
				continue
			}
			if filterByQuery && len(tokens) > 0 {
				lower := strings.ToLower(lnk.Name)
				matched := true
				for _, tok := range tokens {
					if !strings.Contains(lower, tok) {
						matched = false
						break
					}
				}
				if !matched {
					continue
				}
			}
			seen[key] = struct{}{}
			results = append(results, searchResult{
				ed2kHash:   lnk.TransferID(),
				Name:       boundedSearchValue(lnk.Name, 500),
				Provider:   providerName,
				ED2K:       lnk.String(),
				Size:       lnk.Size,
				Categories: slices.Clone(defaultCats),
			})
		}
	}
	return results, nil
}

func findMagnetRowContainer(anchor *html.Node) *html.Node {
	for p := anchor.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode {
			switch p.Data {
			case "tr", "li", "article":
				return p
			case "div":
				rawClass, _ := htmlAttr(p, "class")
				cls := strings.ToLower(rawClass)
				if strings.Contains(cls, "row") || strings.Contains(cls, "item") || strings.Contains(cls, "result") || strings.Contains(cls, "torrent") || strings.Contains(cls, "card") || strings.Contains(cls, "entry") {
					return p
				}
			}
		}
	}
	if anchor.Parent != nil {
		return anchor.Parent
	}
	return anchor
}

func extractMagnetRowDetails(container, magnetAnchor *html.Node, magnet string, baseURL *url.URL) (title, detailURL string, size int64, seeders int) {
	seeders = -1
	// 1. Try longest descriptive non-magnet/non-ed2k link text inside the row container.
	var inspect func(*html.Node)
	inspect = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" && n != magnetAnchor {
			rawHref, _ := htmlAttr(n, "href")
			href := strings.TrimSpace(rawHref)
			lowerHref := strings.ToLower(href)
			if !strings.HasPrefix(lowerHref, "magnet:") && !strings.HasPrefix(lowerHref, "ed2k://") && !strings.HasPrefix(lowerHref, "javascript:") {
				txt := strings.TrimSpace(htmlText(n))
				if len([]rune(txt)) > len([]rune(title)) && len([]rune(txt)) >= 4 {
					title = txt
					if baseURL != nil && href != "" {
						if ref, err := baseURL.Parse(href); err == nil && (ref.Scheme == "http" || ref.Scheme == "https") {
							detailURL = ref.String()
						}
					}
				}
			}
		}
		if n.Type == html.ElementNode && (n.Data == "td" || n.Data == "span") {
			txt := strings.TrimSpace(htmlText(n))
			if size == 0 {
				if m := genericSizePattern.FindStringSubmatch(txt); len(m) == 2 {
					size = parseHumanByteSize(m[1])
				}
			}
			if seeders < 0 && genericSeedersPattern.MatchString(txt) {
				if v, err := strconv.Atoi(txt); err == nil {
					seeders = v
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			inspect(c)
		}
	}
	inspect(container)

	if size == 0 {
		full := htmlText(container)
		if m := genericSizePattern.FindStringSubmatch(full); len(m) == 2 {
			size = parseHumanByteSize(m[1])
		}
	}
	if title == "" {
		if parsed, err := url.Parse(magnet); err == nil {
			title = strings.TrimSpace(parsed.Query().Get("dn"))
		}
	}
	if title == "" {
		title = strings.TrimSpace(htmlText(magnetAnchor))
	}
	return title, detailURL, size, seeders
}

func (s *Server) buildBuiltinIndexerStatuses() []builtinIndexerStatus {
	s.loadProviderHealth()
	overrides := s.getIntegrations().IndexerOverrides
	all := s.builtinSearchProviders()
	out := make([]builtinIndexerStatus, 0, len(all))
	for _, p := range all {
		prof := providerProfiles[p.id]
		enabled := true
		mirrorHost := ""
		boost := 1.0
		if ov, ok := overrides[p.id]; ok {
			if ov.Enabled != nil {
				enabled = *ov.Enabled
			}
			mirrorHost = ov.MirrorHost
			if ov.WeightBoost >= 0.25 && ov.WeightBoost <= 3.0 {
				boost = ov.WeightBoost
			}
		}
		status, weight, latencyMs, _ := s.providerStatusAndWeight(p.id, p.categories)
		if !enabled {
			status = "disabled"
		}
		out = append(out, builtinIndexerStatus{
			ID:             p.id,
			Name:           p.name,
			Domains:        prof.domains,
			DefaultMirrors: prof.mirrors,
			MirrorHost:     mirrorHost,
			PreferredHost:  s.providerPreferredHost(p.id),
			Enabled:        enabled,
			WeightBoost:    boost,
			EffectiveScore: weight,
			Status:         status,
			LatencyMs:      latencyMs,
		})
	}
	return out
}

func (s *Server) buildCustomIndexersPublic(defs []customIndexerDefinition) []customIndexerPublic {
	s.loadProviderHealth()
	out := make([]customIndexerPublic, 0, len(defs))
	for _, d := range defs {
		status, _, latencyMs, _ := s.providerStatusAndWeight(d.providerID(), d.Categories)
		if !d.Enabled {
			status = "disabled"
		}
		out = append(out, customIndexerPublic{
			ID:            d.ID,
			Name:          d.Name,
			Kind:          d.Kind,
			URL:           d.URL,
			HasAPIKey:     strings.TrimSpace(d.APIKey) != "",
			APIKeyPreview: maskSecretPreview(d.APIKey),
			HasCookie:     strings.TrimSpace(d.Cookie) != "",
			CookiePreview: maskSecretPreview(d.Cookie),
			Categories:    sanitizeCustomCategories(d.Categories),
			Enabled:       d.Enabled,
			Status:        status,
			LatencyMs:     latencyMs,
		})
	}
	return out
}
