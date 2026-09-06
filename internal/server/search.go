package server

import (
	"context"
	"encoding/base32"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/anacrolix/torrent/metainfo"
)

const (
	searchPageSize         = 20
	maxSearchResponseBytes = 4 << 20
	maxSearchXMLDepth      = 32
	maxSearchXMLTokens     = 100000
	maxSearchTextLength    = 8192
	maxSearchURLLength     = 8192
	searchProviderTimeout  = 15 * time.Second
	maxConcurrentSearches  = 4
	maxProviderRequests    = 12
)

type searchResult struct {
	infoHash  string
	Name      string `json:"name"`
	Magnet    string `json:"magnet,omitempty"`
	Torrent   string `json:"torrent,omitempty"`
	URL       string `json:"url,omitempty"`
	Provider  string `json:"provider"`
	Indexer   string `json:"indexer,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Seeders   *int   `json:"seeders,omitempty"`
	Leechers  *int   `json:"leechers,omitempty"`
	Published string `json:"published,omitempty"`
}

type searchResponse struct {
	Results  []searchResult `json:"results"`
	More     bool           `json:"more"`
	Warnings []string       `json:"warnings,omitempty"`
}

type searchProvider struct {
	name    string
	maxPage int
	search  func(context.Context, string, int) ([]searchResult, bool, error)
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
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if r.URL.Query().Get("page") == "" {
		page, err = 1, nil
	}
	if len(query) < 2 || len(query) > 200 || err != nil || page < 1 || page > 1000 {
		http.Error(w, "Use a search of 2-200 characters and a page between 1 and 1000", http.StatusBadRequest)
		return
	}
	if !s.acquireSearchSlot() {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "Too many searches are already running", http.StatusTooManyRequests)
		return
	}
	defer s.releaseSearchSlot()

	providers := []searchProvider{
		{name: "Internet Archive", search: s.searchInternetArchive},
		{name: "Nyaa", maxPage: 1, search: s.searchNyaa},
		{name: "YTS", search: s.searchYTS},
		{name: "Knaben", search: s.searchKnaben},
		{name: "Anime Tosho", search: s.searchAnimeTosho},
		{name: "SubsPlease", maxPage: subsPleasePageLimit, search: s.searchSubsPlease},
		{name: "YourBittorrent", maxPage: yourBittorrentPageLimit, search: s.searchYourBittorrent},
		{name: "Bangumi Moe", search: s.searchBangumi},
		{name: "Academic Torrents", search: s.searchAcademicTorrents},
		{name: "FOSS Torrents", search: s.searchFOSSTorrents},
		{name: "Arch Linux", search: s.searchArchLinux},
		{name: "Torrents CSV", maxPage: 1, search: s.searchTorrentsCSV},
		{name: "Torlock", search: s.searchTorlock},
		{name: "ACG.RIP", search: s.searchACGRip},
		{name: "Mikan", maxPage: 1, search: s.searchMikan},
		{name: "AniRena", maxPage: 1, search: s.searchAniRena},
		{name: "APIBay", maxPage: apibayPageLimit, search: s.searchAPIBay},
		{name: "BitSearch", maxPage: bitSearchPageLimit, search: s.searchBitSearch},
		{name: "TorrentDownloads", maxPage: torrentDownloadsPageLimit, search: s.searchTorrentDownloads},
		{name: "1337x", maxPage: 8, search: s.search1337x},
		{name: "LimeTorrents", maxPage: 20, search: s.searchLimeTorrents},
		{name: "TorrentGalaxy clone", maxPage: 20, search: s.searchTorrentGalaxy},
	}

	responses := make(chan providerSearchResponse, len(providers))
	for order, provider := range providers {
		if provider.maxPage > 0 && page > provider.maxPage {
			continue
		}
		go func() {
			ctx, cancel := context.WithTimeout(r.Context(), searchProviderTimeout)
			defer cancel()
			results, more, err := provider.search(ctx, query, page)
			responses <- providerSearchResponse{
				results: results, more: more, err: err,
				name: provider.name, order: order,
			}
		}()
	}

	ordered := make([]providerSearchResponse, len(providers))
	participating := 0
	for _, provider := range providers {
		if provider.maxPage == 0 || page <= provider.maxPage {
			participating++
		}
	}
	for range participating {
		result := <-responses
		ordered[result.order] = result
	}
	response := searchResponse{Results: make([]searchResult, 0, len(providers)*searchPageSize)}
	successes := 0
	for order, provider := range ordered {
		if providers[order].maxPage > 0 && page > providers[order].maxPage {
			continue
		}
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
	writeJSON(w, response)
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

func (s *Server) acquireProviderSlot(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.providerSlotsOnce.Do(func() {
		s.providerSlots = make(chan struct{}, maxProviderRequests)
	})
	select {
	case s.providerSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Server) releaseProviderSlot() {
	<-s.providerSlots
}

func deduplicateSearchResults(results []searchResult) []searchResult {
	seen := make(map[string]struct{}, len(results))
	unique := results[:0]
	for _, result := range results {
		keys := []string{searchResultKey(result)}
		for _, hash := range magnetHashes(result.Magnet) {
			keys = append(keys, "hash:"+hash)
		}
		if result.Torrent != "" {
			keys = append(keys, "torrent:"+result.Torrent)
		}
		duplicate := false
		for _, key := range keys {
			if _, exists := seen[key]; exists {
				duplicate = true
			}
		}
		for _, key := range keys {
			seen[key] = struct{}{}
		}
		if duplicate {
			continue
		}
		unique = append(unique, result)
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
