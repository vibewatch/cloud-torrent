package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

var (
	filmLinePattern      = regexp.MustCompile(`^(.+?)\s*[\(\[]?((?:19|20)\d{2})[\)\]]?\s*$`)
	batchYearPattern     = regexp.MustCompile(`\b((?:19|20)\d{2})\b`)
	batchBadTokensRe     = regexp.MustCompile(`(?i)\b(xxx|porn|femjoy|brazzers|cam|hdcam|hdts|telesync|ts|tc|telecine|workprint|dvdscr|screener|trailer|sample|teaser|mp3|flac|320kbps|192kbps|kbps|discography|soundtrack|ost|album|audiobook|ebook|epub|pdf|apk|dmg)\b|\.(iso|exe|zip|rar|mp3|flac)\b`)
	batchTVEpRe          = regexp.MustCompile(`(?i)\bS(\d{1,3})E(\d{1,3})\b|\bSeason\s*\d+\b|\bComplete\s+Series\b`)
	batchEpisodeCodeRe   = regexp.MustCompile(`(?i)\bS(\d{1,3})E(\d{1,3})\b`)
	batchForeignDubRe    = regexp.MustCompile(`(?i)\b(ita|italian|french|truefrench|vff|vfq|german|deutsch|spanish|castellano|latino|russian|rus|polish|pl|hindi|hin|tamil|telugu|swedish|dubbed)\b`)
	batchMultiEngRe      = regexp.MustCompile(`(?i)\b(multi|dual|eng|english)\b`)
	batchInfoHashRe      = regexp.MustCompile(`(?i)xt=urn:btih:([a-f0-9]{40}|[a-z2-7]{32})`)
	batchTrustedGroups   = []string{"yts", "yify", "psa", "qxr", "tigole", "vyndros", "neonoir", "bone", "rmteam", "galaxyrg", "rarbg", "megusta", "lama", "d3g", "silence"}
	batchEditionWordsSet = map[string]bool{
		"extended": true, "unrated": true, "directors": true, "director": true, "cut": true,
		"edition": true, "remastered": true, "repack": true, "theatrical": true, "subbed": true,
		"hybrid": true, "dc": true, "imax": true, "proper": true, "uncut": true, "final": true,
		"ultimate": true, "special": true, "anniversary": true, "movie": true, "film": true,
		"japanese": true, "french": true, "korean": true, "spanish": true, "german": true,
		"italian": true, "chinese": true, "mandarin": true, "cantonese": true, "hindi": true,
		"dual": true, "audio": true, "multi": true,
	}
)

type batchFilmRequest struct {
	Title string `json:"title"`
	Year  int    `json:"year"`
}

type batchSearchRules struct {
	Quality            string  `json:"quality"`            // "1080p" | "2160p" | "720p" | "any"
	Codec              string  `json:"codec"`              // "x265" | "x264" | "any"
	MaxSizeGiB         float64 `json:"maxSizeGiB"`         // default 3.0
	MinSizeMiB         float64 `json:"minSizeMiB"`         // default 400
	PreferYTS          bool    `json:"preferYts"`          // default true
	ExcludeForeignDubs bool    `json:"excludeForeignDubs"` // default true
}

type batchMatchedCandidate struct {
	Name     string `json:"name"`
	Magnet   string `json:"magnet"`
	InfoHash string `json:"infohash"`
	Size     int64  `json:"size"`
	Seeders  int    `json:"seeders"`
	Provider string `json:"provider"`
	IsYTS    bool   `json:"isYts"`
}

func normBatchTokens(s string) []string {
	s = strings.NewReplacer("’", "'", "‘", "'", "“", "\"", "”", "\"", "—", " ", "–", " ", "&", " and ").Replace(s)
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r == '\'' || r == '`':
			continue
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Fields(b.String())
}

func parseFilmListText(raw string) []batchFilmRequest {
	raw = strings.ReplaceAll(raw, "\x1a", "")
	lines := strings.Split(raw, "\n")
	seen := make(map[string]struct{})
	out := make([]batchFilmRequest, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := filmLinePattern.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		title := strings.TrimSpace(strings.TrimRight(m[1], "-·—–"))
		year, err := strconv.Atoi(m[2])
		if err != nil || title == "" {
			continue
		}
		key := strings.Join(normBatchTokens(title), " ") + ":" + strconv.Itoa(year)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, batchFilmRequest{Title: title, Year: year})
	}
	return out
}

func strictTitleYearMatch(filmTitle string, filmYear int, candidateName string) bool {
	if batchBadTokensRe.MatchString(candidateName) || batchTVEpRe.MatchString(candidateName) {
		return false
	}
	yearStr := strconv.Itoa(filmYear)
	loc := regexp.MustCompile(`\b` + yearStr + `\b`).FindStringIndex(candidateName)
	if loc == nil {
		return false
	}
	candToks := normBatchTokens(candidateName[:loc[0]])
	wantToks := normBatchTokens(filmTitle)
	if len(candToks) == 0 || len(wantToks) == 0 {
		return false
	}
	stripLead := func(toks []string) []string {
		if len(toks) > 1 && (toks[0] == "the" || toks[0] == "a" || toks[0] == "an") {
			return toks[1:]
		}
		return toks
	}
	if slices.Equal(candToks, wantToks) || slices.Equal(stripLead(candToks), stripLead(wantToks)) {
		return true
	}
	// Foreign title prefixed before English title
	if len(candToks) >= len(wantToks) && slices.Equal(candToks[len(candToks)-len(wantToks):], wantToks) {
		return true
	}
	// Primary title before ':' or '('
	primary := filmTitle
	if idx := strings.IndexAny(primary, ":("); idx > 0 {
		primary = strings.TrimSpace(primary[:idx])
	}
	pToks := normBatchTokens(primary)
	if len(pToks) > 0 && (len(pToks) >= 2 || len(pToks[0]) >= 5) {
		if slices.Equal(candToks, pToks) || slices.Equal(stripLead(candToks), stripLead(pToks)) {
			return true
		}
	}
	// Edition words after exact title
	if len(candToks) > len(wantToks) && slices.Equal(candToks[:len(wantToks)], wantToks) {
		allEdition := true
		for _, extra := range candToks[len(wantToks):] {
			if !batchEditionWordsSet[extra] {
				allEdition = false
				break
			}
		}
		if allEdition {
			return true
		}
	}
	return false
}

func matchesBatchRules(name string, sizeBytes int64, seeders int, rules batchSearchRules) bool {
	if seeders < 1 {
		return false
	}
	nl := strings.ToLower(name)
	switch strings.ToLower(strings.TrimSpace(rules.Quality)) {
	case "1080p":
		if !strings.Contains(nl, "1080p") || strings.Contains(nl, "2160p") || strings.Contains(nl, "720p") {
			return false
		}
	case "2160p":
		if !strings.Contains(nl, "2160p") && !strings.Contains(nl, "4k") {
			return false
		}
	case "720p":
		if !strings.Contains(nl, "720p") {
			return false
		}
	}
	switch strings.ToLower(strings.TrimSpace(rules.Codec)) {
	case "x265", "hevc":
		if !strings.Contains(nl, "x265") && !strings.Contains(nl, "hevc") && !strings.Contains(nl, "h265") && !strings.Contains(nl, "h.265") && !strings.Contains(nl, "h 265") {
			return false
		}
	case "x264", "h264":
		if !strings.Contains(nl, "x264") && !strings.Contains(nl, "h264") && !strings.Contains(nl, "h.264") && !strings.Contains(nl, "avc") {
			return false
		}
	}
	minB := int64(rules.MinSizeMiB * (1 << 20))
	if minB <= 0 {
		minB = 400 << 20
	}
	if sizeBytes > 0 && sizeBytes < minB {
		return false
	}
	if rules.MaxSizeGiB > 0 {
		maxB := int64(rules.MaxSizeGiB * float64(1<<30))
		if sizeBytes <= 0 || sizeBytes >= maxB {
			return false
		}
	}
	if rules.ExcludeForeignDubs && batchForeignDubRe.MatchString(name) && !batchMultiEngRe.MatchString(name) {
		return false
	}
	return true
}

func scoreBatchCandidate(c batchMatchedCandidate, preferYTS bool) int64 {
	nl := strings.ToLower(c.Name)
	var score int64
	healthy := c.Seeders >= 3
	if preferYTS && c.IsYTS {
		if healthy {
			score += 1_000_000
		} else {
			score += 500_000
		}
	}
	for _, grp := range batchTrustedGroups {
		if strings.Contains(nl, grp) && healthy {
			score += 100_000
			break
		}
	}
	if healthy {
		score += 50_000
	}
	seeds := c.Seeders
	if seeds > 500 {
		seeds = 500
	}
	score += int64(seeds) * 50
	if strings.Contains(nl, "bluray") || strings.Contains(nl, "brrip") {
		score += 1_000
	}
	return score
}

func extractMagnetHash(magnet string) string {
	m := batchInfoHashRe.FindStringSubmatch(magnet)
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1])
}

func (s *Server) ownedTitleSet() (map[string]bool, map[string]bool) {
	owned := make(map[string]bool)
	activeHashes := make(map[string]bool)
	if s.mediaLibrary != nil {
		s.mediaLibrary.mu.Lock()
		for _, raw := range s.mediaLibrary.items {
			if raw.DeleteState == "deleted" {
				continue
			}
			year := raw.Catalog.Year
			if year == 0 && raw.Organization != nil {
				year = raw.Organization.Year
			}
			for _, cand := range []string{raw.LibraryTitle, raw.Catalog.Name, raw.FileName} {
				toks := normBatchTokens(cand)
				if year > 0 && len(toks) > 0 {
					owned[strings.Join(toks, " ")+":"+strconv.Itoa(year)] = true
				}
			}
		}
		s.mediaLibrary.mu.Unlock()
	}
	if s.engine != nil {
		for hash, t := range s.engine.GetTorrentSummaries() {
			activeHashes[strings.ToLower(hash)] = true
			if t != nil && t.Name != "" {
				if ym := batchYearPattern.FindStringIndex(t.Name); ym != nil {
					yr := t.Name[ym[0]:ym[1]]
					toks := normBatchTokens(t.Name[:ym[0]])
					if len(toks) > 0 {
						owned[strings.Join(toks, " ")+":"+yr] = true
					}
				}
			}
		}
	}
	return owned, activeHashes
}

func (s *Server) searchBestForFilm(ctx context.Context, title string, year int, rules batchSearchRules, excludeHashes map[string]bool) *batchMatchedCandidate {
	queryParts := []string{title, strconv.Itoa(year)}
	if rules.Quality != "" && rules.Quality != "any" {
		queryParts = append(queryParts, rules.Quality)
	}
	if rules.Codec != "" && rules.Codec != "any" {
		queryParts = append(queryParts, rules.Codec)
	}
	query := strings.Join(queryParts, " ")

	wantedProviders := map[string]bool{"yts": true, "therarbg": true, "apibay": true, "torrentscsv": true}
	registered := s.searchProviders()
	var providers []searchProvider
	for _, p := range registered {
		if wantedProviders[p.id] {
			providers = append(providers, p)
		}
	}
	if len(providers) == 0 {
		providers = registered
	}

	var mu sync.Mutex
	byHash := make(map[string]batchMatchedCandidate)
	var wg sync.WaitGroup
	for _, p := range providers {
		prov := p
		wg.Go(func() {
			items, _, err := prov.search(ctx, query, 1)
			if err != nil {
				return
			}
			for _, item := range items {
				magnet := strings.TrimSpace(item.Magnet)
				if !strings.HasPrefix(magnet, "magnet:") {
					continue
				}
				ih := extractMagnetHash(magnet)
				if ih == "" || excludeHashes[ih] {
					continue
				}
				seeds := 0
				if item.Seeders != nil {
					seeds = *item.Seeders
				}
				if !matchesBatchRules(item.Name, item.Size, seeds, rules) {
					continue
				}
				if !strictTitleYearMatch(title, year, item.Name) {
					continue
				}
				nl := strings.ToLower(item.Name)
				cand := batchMatchedCandidate{
					Name:     item.Name,
					Magnet:   magnet,
					InfoHash: ih,
					Size:     item.Size,
					Seeders:  seeds,
					Provider: prov.name,
					IsYTS:    strings.Contains(nl, "yts") || strings.Contains(nl, "yify") || prov.id == "yts",
				}
				mu.Lock()
				if prev, ok := byHash[ih]; !ok || scoreBatchCandidate(cand, rules.PreferYTS) > scoreBatchCandidate(prev, rules.PreferYTS) {
					byHash[ih] = cand
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if len(byHash) == 0 {
		return nil
	}
	list := make([]batchMatchedCandidate, 0, len(byHash))
	for _, c := range byHash {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		return scoreBatchCandidate(list[i], rules.PreferYTS) > scoreBatchCandidate(list[j], rules.PreferYTS)
	})
	best := list[0]
	return &best
}

func (s *Server) serveBatchListAPI(w http.ResponseWriter, r *http.Request, action string) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	switch action {
	case "parse":
		var req struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&req); err != nil {
			http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
			return
		}
		parsed := parseFilmListText(req.Text)
		owned, _ := s.ownedTitleSet()
		type parsedEntry struct {
			Title string `json:"title"`
			Year  int    `json:"year"`
			Owned bool   `json:"owned"`
		}
		items := make([]parsedEntry, 0, len(parsed))
		ownedCount := 0
		for _, f := range parsed {
			key := strings.Join(normBatchTokens(f.Title), " ") + ":" + strconv.Itoa(f.Year)
			isOwned := owned[key]
			if isOwned {
				ownedCount++
			}
			items = append(items, parsedEntry{Title: f.Title, Year: f.Year, Owned: isOwned})
		}
		writeJSON(w, map[string]any{
			"total":      len(items),
			"ownedCount": ownedCount,
			"items":      items,
		})
	case "search":
		var req struct {
			Text  string             `json:"text"`
			Items []batchFilmRequest `json:"items"`
			Rules batchSearchRules   `json:"rules"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&req); err != nil {
			http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
			return
		}
		films := req.Items
		if len(films) == 0 && strings.TrimSpace(req.Text) != "" {
			films = parseFilmListText(req.Text)
		}
		if len(films) == 0 {
			http.Error(w, "Provide at least one film (Title (Year))", http.StatusBadRequest)
			return
		}
		if len(films) > 50 {
			films = films[:50]
		}
		rules := req.Rules
		if rules.Quality == "" {
			rules.Quality = "1080p"
		}
		if rules.Codec == "" {
			rules.Codec = "x265"
		}
		if rules.MaxSizeGiB <= 0 {
			rules.MaxSizeGiB = 3.0
		}
		if rules.MinSizeMiB <= 0 {
			rules.MinSizeMiB = 400
		}
		owned, activeHashes := s.ownedTitleSet()
		type searchRow struct {
			Title string                 `json:"title"`
			Year  int                    `json:"year"`
			Owned bool                   `json:"owned"`
			Match *batchMatchedCandidate `json:"match,omitempty"`
		}
		out := make([]searchRow, len(films))
		sem := make(chan struct{}, 3)
		var wg sync.WaitGroup
		for i, f := range films {
			idx, film := i, f
			key := strings.Join(normBatchTokens(film.Title), " ") + ":" + strconv.Itoa(film.Year)
			if owned[key] {
				out[idx] = searchRow{Title: film.Title, Year: film.Year, Owned: true}
				continue
			}
			wg.Go(func() {
				sem <- struct{}{}
				defer func() { <-sem }()
				match := s.searchBestForFilm(r.Context(), film.Title, film.Year, rules, activeHashes)
				out[idx] = searchRow{Title: film.Title, Year: film.Year, Match: match}
			})
		}
		wg.Wait()
		writeJSON(w, map[string]any{"results": out})
	case "enqueue":
		if !s.enforceAdminProfile(w, r) {
			return
		}
		var req struct {
			Items []struct {
				Magnet string `json:"magnet"`
				Size   int64  `json:"size"`
			} `json:"items"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&req); err != nil {
			http.Error(w, "Invalid enqueue payload", http.StatusBadRequest)
			return
		}
		cfg := s.engine.Config()
		_, freeBytes, _, hasStat := statFilesystem(cfg.DownloadDirectory)
		reserveGiB := cfg.DiskAutoPauseGiB
		if reserveGiB < 20 {
			reserveGiB = 20
		}
		budgetBytes := int64(0)
		if hasStat && freeBytes > uint64(reserveGiB)<<30 {
			budgetBytes = int64(freeBytes - (uint64(reserveGiB) << 30))
		}
		queued := 0
		deferred := 0
		var used int64
		var errs []string
		for _, it := range req.Items {
			m := strings.TrimSpace(it.Magnet)
			if m == "" {
				continue
			}
			if hasStat && it.Size > 0 && used+it.Size > budgetBytes {
				deferred++
				continue
			}
			if _, err := s.addSmartURL(r.Context(), m, false); err != nil {
				errs = append(errs, err.Error())
				continue
			}
			queued++
			used += it.Size
		}
		s.recordAudit(r, "batch_list_enqueue", map[string]any{"queued": queued, "deferred": deferred})
		writeJSON(w, map[string]any{
			"queued":     queued,
			"deferred":   deferred,
			"queuedSize": used,
			"errors":     errs,
			"message":    fmt.Sprintf("Queued %d transfer(s)", queued),
		})
	default:
		http.NotFound(w, r)
	}
}
