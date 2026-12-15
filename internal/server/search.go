package server

import (
	"context"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/anacrolix/torrent/metainfo"
)

const (
	searchPageSize             = 20
	maxSearchResponseBytes     = 4 << 20
	maxSearchXMLDepth          = 32
	maxSearchXMLTokens         = 100000
	maxSearchTextLength        = 8192
	maxSearchURLLength         = 8192
	searchProviderTimeout      = 15 * time.Second
	maxConcurrentSearches      = 4
	maxProviderRequests        = 12
	maxCatalogProviderRequests = maxProviderRequests / 2
)

var searchSlowProviderGrace = 3500 * time.Millisecond

type catalogProviderRequest struct{}

type searchResult struct {
	infoHash        string
	ed2kHash        string
	Name            string   `json:"name"`
	Magnet          string   `json:"magnet,omitempty"`
	ED2K            string   `json:"ed2k,omitempty"`
	Torrent         string   `json:"torrent,omitempty"`
	URL             string   `json:"url,omitempty"`
	Provider        string   `json:"provider"`
	Protocol        string   `json:"protocol,omitempty"`
	Protocols       []string `json:"protocols,omitempty"`
	Indexer         string   `json:"indexer,omitempty"`
	Size            int64    `json:"size,omitempty"`
	Seeders         *int     `json:"seeders,omitempty"`
	Leechers        *int     `json:"leechers,omitempty"`
	Sources         *int     `json:"sources,omitempty"`
	CompleteSources *int     `json:"completeSources,omitempty"`
	Published       string   `json:"published,omitempty"`
	Categories      []int    `json:"categories,omitempty"`
}

type searchResponse struct {
	Results  []searchResult `json:"results"`
	More     bool           `json:"more"`
	Warnings []string       `json:"warnings,omitempty"`
}

type searchProvider struct {
	id, name      string
	categories    []int
	filtering     string
	fixedCategory int
	maxPage       int
	search        func(context.Context, string, int) ([]searchResult, bool, error)
}

type providerSearchResponse struct {
	results []searchResult
	more    bool
	err     error
	name    string
	order   int
}

func (s *Server) serveSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	registered := s.searchProviders()
	selection, err := parseSearchSelection(r.URL.RawQuery, registered)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !s.acquireSearchSlot() {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "Too many searches are already running", http.StatusTooManyRequests)
		return
	}
	defer s.releaseSearchSlot()
	s.recordMetricEvent("search_executed")

	query, page := selection.query, selection.page
	response := searchResponse{Results: make([]searchResult, 0)}
	var providers []searchProvider
	var skipped []string
	for _, provider := range registered {
		if len(selection.providers) != 0 && !selection.providers[provider.id] {
			continue
		}
		if !matchesSearchCategories(provider.categories, selection.categories) {
			skipped = append(skipped, provider.name)
			continue
		}
		if provider.maxPage > 0 && page > provider.maxPage {
			continue
		}
		providers = append(providers, provider)
	}
	if len(skipped) != 0 {
		response.Warnings = append(response.Warnings, "Skipped providers without matching category support: "+strings.Join(skipped, ", "))
	}
	if len(providers) == 0 {
		response.Warnings = append(response.Warnings, "No selected providers support these categories on this page; the selection may be exhausted")
		writeJSON(w, response)
		return
	}

	searchCtx, cancelSearch := context.WithTimeout(r.Context(), searchProviderTimeout)
	defer cancelSearch()

	providers = s.prioritizeSearchProviders(providers, selection.categories)
	providerIDByName := make(map[string]string, len(providers))
	for _, provider := range providers {
		providerIDByName[provider.name] = provider.id
	}

	responses := make(chan providerSearchResponse, len(providers))
	for order, provider := range providers {
		status, _, _, _ := s.providerStatusAndWeight(provider.id, selection.categories)
		go func(order int, provider searchProvider, lowPriority bool) {
			if lowPriority && len(providers) > maxProviderRequests {
				// Let known-healthy servers claim outbound request slots first before retrying unavailable hosts.
				timer := time.NewTimer(60 * time.Millisecond)
				select {
				case <-timer.C:
				case <-searchCtx.Done():
					timer.Stop()
					responses <- providerSearchResponse{err: searchCtx.Err(), name: provider.name, order: order}
					return
				}
			}
			ctx := context.WithValue(searchCtx, searchCategoriesContextKey{}, selection.categories)
			started := time.Now()
			rawResults, more, err := provider.search(ctx, query, page)
			rtt := time.Since(started)
			s.recordProviderOutcome(provider.id, rtt, len(rawResults), false, err)
			results := rawResults
			if provider.fixedCategory != 0 {
				for index := range results {
					results[index].Categories = []int{provider.fixedCategory}
				}
			}
			results = filterSearchResults(results, selection.categories)
			responses <- providerSearchResponse{
				results: results, more: more, err: err,
				name: provider.name, order: order,
			}
		}(order, provider, status == "unavailable")
	}

	ordered := make([]providerSearchResponse, len(providers))
	var graceTimer *time.Timer
	var grace <-chan time.Time
	defer func() {
		if graceTimer != nil {
			graceTimer.Stop()
		}
	}()
	for remaining := len(providers); remaining > 0; {
		select {
		case result := <-responses:
			ordered[result.order] = result
			remaining--
			if result.err == nil && len(result.results) > 0 && graceTimer == nil {
				graceTimer = time.NewTimer(searchSlowProviderGrace)
				grace = graceTimer.C
			}
		case <-grace:
			grace = nil
			cancelSearch()
		}
	}
	successes := 0
	for order, provider := range ordered {
		if provider.err != nil {
			response.Warnings = append(response.Warnings, provider.name+" search is unavailable")
			continue
		}
		successes++
		response.Results = append(response.Results, provider.results...)
		response.More = response.More || (provider.more &&
			(providers[order].maxPage == 0 || page < providers[order].maxPage))
	}
	if successes == 0 {
		http.Error(w, "Search providers are unavailable", http.StatusBadGateway)
		return
	}
	response.Results = deduplicateSearchResults(response.Results)
	if successes > 1 {
		response.Results = s.rankMultiProviderSearchResults(response.Results, query, selection.categories, providerIDByName)
	}
	normalizeSearchResultProtocols(response.Results)
	writeJSON(w, response)
}

func inferSearchResultProtocol(result searchResult) string {
	if result.Protocol != "" {
		return result.Protocol
	}
	if result.ED2K != "" && result.Magnet == "" {
		if strings.EqualFold(result.Provider, "KAD Network") {
			return "kad"
		}
		return "ed2k"
	}
	if result.Magnet == "" && result.ED2K == "" && isDirectHTTPSourceURL(result.Torrent) {
		return "http"
	}
	return "bt"
}

func isDirectHTTPSourceURL(raw string) bool {
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	lowerPath := strings.ToLower(u.Path)
	return !strings.HasSuffix(lowerPath, ".torrent") && !strings.Contains(lowerPath, "/download") && !strings.Contains(lowerPath, "/torrent")
}

func normalizeSearchResultProtocols(results []searchResult) {
	for i := range results {
		p := inferSearchResultProtocol(results[i])
		results[i].Protocol = p
		if len(results[i].Protocols) == 0 {
			results[i].Protocols = []string{p}
		}
	}
}

func (s *Server) acquireSearchSlot() bool {
	s.searchSlotsOnce.Do(func() {
		s.searchSlots = make(chan struct{}, maxConcurrentSearches)
	})
	select {
	case s.searchSlots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (s *Server) releaseSearchSlot() {
	<-s.searchSlots
}

var errProviderSlotWait = errors.New("provider concurrency slot wait canceled")

func (s *Server) acquireProviderSlot(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", errProviderSlotWait, err)
	}
	s.providerSlotsOnce.Do(func() {
		s.providerSlots = make(chan struct{}, maxProviderRequests)
	})
	select {
	case s.providerSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", errProviderSlotWait, ctx.Err())
	}
}

func (s *Server) releaseProviderSlot() {
	<-s.providerSlots
}

func (s *Server) acquireProviderRequest(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", errProviderSlotWait, err)
	}
	catalog, _ := ctx.Value(catalogProviderRequest{}).(bool)
	if catalog {
		// Leave half the provider budget available to interactive requests.
		s.catalogProviderSlotsOnce.Do(func() {
			s.catalogProviderSlots = make(chan struct{}, maxCatalogProviderRequests)
		})
		select {
		case s.catalogProviderSlots <- struct{}{}:
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %w", errProviderSlotWait, ctx.Err())
		}
	}
	if err := s.acquireProviderSlot(ctx); err != nil {
		if catalog {
			<-s.catalogProviderSlots
		}
		return nil, err
	}
	return func() {
		s.releaseProviderSlot()
		if catalog {
			<-s.catalogProviderSlots
		}
	}, nil
}

func deduplicateSearchResults(results []searchResult) []searchResult {
	seen := make(map[string]int, len(results))
	unique := make([]searchResult, 0, len(results))
	for _, result := range results {
		keys := []string{searchResultKey(result)}
		for _, hash := range magnetHashes(result.Magnet) {
			keys = append(keys, "hash:"+hash)
		}
		if result.ed2kHash != "" {
			keys = append(keys, "ed2k:"+strings.ToLower(result.ed2kHash))
		} else if parsed, err := parseED2KFileLink(result.ED2K); err == nil {
			keys = append(keys, "ed2k:"+parsed.TransferID())
		} else if ed2kURI := validED2KLink(result.ED2K); ed2kURI != "" {
			keys = append(keys, "ed2k:"+ed2kURI)
		}
		if result.Torrent != "" {
			keys = append(keys, "torrent:"+result.Torrent)
		}
		existingIndex := -1
		for _, key := range keys {
			if idx, exists := seen[key]; exists {
				existingIndex = idx
				break
			}
		}
		if existingIndex >= 0 {
			mergeDuplicateSearchResult(&unique[existingIndex], result)
			for _, key := range keys {
				if _, exists := seen[key]; !exists {
					seen[key] = existingIndex
				}
			}
			continue
		}
		idx := len(unique)
		unique = append(unique, result)
		for _, key := range keys {
			seen[key] = idx
		}
	}
	return unique
}

func paginateSearchResults(results []searchResult, page int) ([]searchResult, bool) {
	start := (page - 1) * searchPageSize
	if start >= len(results) {
		return []searchResult{}, false
	}
	end := min(start+searchPageSize, len(results))
	return append([]searchResult(nil), results[start:end]...), end < len(results)
}

func searchResultKey(result searchResult) string {
	if hash := magnetHash(result.Magnet); hash != "" {
		return "hash:" + strings.ToLower(hash)
	}
	if hash := canonicalInfoHash(result.infoHash); hash != "" {
		return "hash:" + hash
	}
	if result.ed2kHash != "" {
		return "ed2k:" + strings.ToLower(result.ed2kHash)
	}
	if parsed, err := parseED2KFileLink(result.ED2K); err == nil {
		return "ed2k:" + parsed.TransferID()
	}
	if ed2kURI := validED2KLink(result.ED2K); ed2kURI != "" {
		return "ed2k:" + ed2kURI
	}
	if result.Torrent != "" {
		return "torrent:" + result.Torrent
	}
	return "title:" + strings.ToLower(strings.TrimSpace(result.Name)) + "\x00" + strconv.FormatInt(result.Size, 10)
}

func magnetHash(magnet string) string {
	hashes := magnetHashes(magnet)
	if len(hashes) != 0 {
		return hashes[0]
	}
	return ""
}

func magnetHashes(magnet string) []string {
	parsed, err := url.Parse(magnet)
	if err != nil || !strings.EqualFold(parsed.Scheme, "magnet") {
		return nil
	}
	var v1, v2 []string
	for _, exactTopic := range parsed.Query()["xt"] {
		topic := strings.ToLower(exactTopic)
		if hash, ok := strings.CutPrefix(topic, "urn:btih:"); ok {
			if canonical := canonicalInfoHash(hash); canonical != "" {
				v1 = append(v1, canonical)
			}
		} else if strings.HasPrefix(topic, "urn:btmh:") {
			m, err := metainfo.ParseMagnetV2Uri("magnet:?xt=" + url.QueryEscape(topic))
			if err == nil && m.V2InfoHash.Ok && !m.V2InfoHash.Value.ToShort().IsZero() {
				v2 = append(v2, m.V2InfoHash.Value.HexString())
			}
		}
	}
	return append(v1, v2...)
}

func canonicalInfoHash(value string) string {
	value = strings.TrimSpace(value)
	switch len(value) {
	case 40:
		decoded, err := hex.DecodeString(value)
		if err == nil && len(decoded) == 20 {
			return hex.EncodeToString(decoded)
		}
	case 32:
		decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(value))
		if err == nil && len(decoded) == 20 {
			return hex.EncodeToString(decoded)
		}
	}
	return ""
}

func validProviderURL(value string, hosts ...string) string {
	if len(value) > maxSearchURLLength {
		return ""
	}
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	for _, allowed := range hosts {
		allowed = strings.ToLower(allowed)
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return parsed.String()
		}
	}
	return ""
}

func boundedSearchValue(value string, limit int) string {
	value = strings.TrimSpace(strings.ToValidUTF8(value, ""))
	if len(value) <= limit {
		return value
	}
	value = value[:limit]
	for !utf8.ValidString(value) {
		value = value[:len(value)-1]
	}
	return value
}

func appendBounded(current, value string) string {
	if len(current) >= maxSearchTextLength {
		return current
	}
	remaining := maxSearchTextLength - len(current)
	if len(value) > remaining {
		value = value[:remaining]
	}
	return current + value
}

func parseSearchDate(value string) string {
	for _, layout := range []string{
		time.RFC3339,
		"Mon, 02 Jan 2006 15:04:05 -0700",
		"Mon, 02 Jan 2006 15:04:05 MST",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if parsed, err := time.Parse(layout, strings.TrimSpace(value)); err == nil {
			return parsed.UTC().Format(time.RFC3339)
		}
	}
	return ""
}
