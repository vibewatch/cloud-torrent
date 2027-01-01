package server

import (
	"context"
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	doubanMovieHotLimit       = 30
	doubanMovieNewLimit       = 20
	doubanTVHotLimit          = 25
	maxED2KDiscoverTitles     = 32
	maxAsianCatalogCandidates = 60
	asianDownloadWorkers      = 4
)

var (
	ed2kPseudoPrefixPattern = regexp.MustCompile(`(?i)^\s*\[(?:torrent|kad)\s+emule-qt\.org\]\s*`)
	asianAdBracketPattern   = regexp.MustCompile(`(?:【[^】]{1,80}】|\[[^\]]{1,80}\])`)
	asianCJKRangeEpPattern  = regexp.MustCompile(`(?:第\s*(\d{1,3})\s*[-~至到]\s*(\d{1,3})\s*集|全\s*(\d{1,3})\s*集|共\s*(\d{1,3})\s*集|更新至第?\s*(\d{1,3})\s*集|EP?\s*(\d{1,3})\s*[-~]\s*EP?\s*(\d{1,3}))`)
	asianCJKSingleEpPattern = regexp.MustCompile(`(?i)(?:第\s*(\d{1,3})\s*集|\bEP(\d{1,3})\b|\bE(\d{1,3})\b)`)
	asianSeasonNumPattern   = regexp.MustCompile(`第\s*(\d{1,2})\s*季`)
	asianYearPattern        = regexp.MustCompile(`(?:^|[\s._\-\[\]()/])((?:19|20)\d{2})(?:[\s._\-\[\]()/]|$)`)
	asianNonVideoExtPattern = regexp.MustCompile(`(?i)\.(?:pdf|epub|mobi|azw3|txt|docx|xlsx|pptx|zip|rar|7z|tar|gz|exe|dmg|apk|deb|rpm|jpg|jpeg|png|gif|webp|mp3|flac|aac|wav|m4a|ogg|ape|wma|srt|ass|ssa|idx|nfo|torrent)$`)
	asianAdultBlockPattern  = regexp.MustCompile(`(?i)(?:\b(?:ipzz|ipx|ssis|ssni|sone|midv|mide|pred|jul|juq|abp|abw|stars|sdde|fc2|heyzo|carib|1pondo|mkmp|roe|miaa|cawd|fpre|ebwh|dldss|fsdss|jur)[-\s_]?\d{3,6}\b|三级片|无码破解|步兵无码|流出无码|异常性欲|成人影片)`)
	asianTechSplitPattern   = regexp.MustCompile(`(?i)(?:[\s._\-]+(?:(?:19|20)\d{2}|2160p|1080p|720p|480p|4k|hd\d*p?|web[\s._\-]?dl|webrip|bluray|bdrip|hdtv|remux|hc\d*p?|h\.?26[45]|x26[45]|hevc|avc|aac|ddp|dts|atmos|hdr|dv|s\d{1,2}e\d{1,3}|ep?\d{1,3}|国语|粤语|国粤|韩语|日语|中字|中英|简繁|双语|高码版|杜比|未删减|完整版|导演剪辑版|全\d+集|第\d+(?:-\d+)?集)\b)`)
)

type doubanHotFeedItem struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	CardSubtitle string `json:"card_subtitle"`
	Rating       struct {
		Value float64 `json:"value"`
	} `json:"rating"`
	Pic struct {
		Normal string `json:"normal"`
		Large  string `json:"large"`
	} `json:"pic"`
}

type asianDiscoveryCandidate struct {
	ID           string
	Kind         string // "movie" or "series"
	Title        string
	OriginalName string
	Year         int
	Region       string
	Rating       float64
	Runtime      int
	Genres       []string
	Director     []string
	Stars        []string
	Summary      string
	Released     string
	PosterURL    string
	SourceURL    string
	Sources      []string
	SeedED2K     []movieTorrent
}

// isED2KPseudoTorrentEntry reports whether an eD2K search entry is an
// emule-qt.org BT/Kad bridge listing whose MD4 hash cannot be fetched from
// standard eD2K peers. These entries are still valuable for title discovery,
// but must never be attached as downloadable ED2K links.
func isED2KPseudoTorrentEntry(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return true
	}
	if ed2kPseudoPrefixPattern.MatchString(trimmed) {
		return true
	}
	return strings.EqualFold(path.Ext(trimmed), ".torrent")
}

func ed2kLinkSize(uri string) int64 {
	parts := strings.Split(strings.TrimSpace(uri), "|")
	if len(parts) < 5 {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(parts[3]), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func isGenuineED2KVideoResult(res searchResult, kind string) bool {
	if isED2KPseudoTorrentEntry(res.Name) {
		return false
	}
	if validED2KLink(res.ED2K) == "" {
		return false
	}
	if res.Seeders == nil || *res.Seeders <= 0 {
		return false
	}
	trimmed := strings.TrimSpace(res.Name)
	if asianAdultBlockPattern.MatchString(trimmed) {
		return false
	}
	ext := strings.ToLower(path.Ext(trimmed))
	if !isVideoExtForED2K(ext) {
		return false
	}
	size := res.Size
	if size <= 0 {
		size = ed2kLinkSize(res.ED2K)
	}
	minSize := int64(200 << 20)
	if kind == "series" {
		minSize = 80 << 20
	}
	return size >= minSize
}

func inferRegionFromCountries(values ...string) string {
	joined := strings.ToLower(strings.Join(values, " "))
	if joined == "" {
		return ""
	}
	for _, token := range []string{"中国大陆", "中国香港", "中国台湾", "中国", "香港", "台湾", "china", "hong kong", "taiwan", "mandarin", "cantonese", "国语", "粤语", "华语"} {
		if strings.Contains(joined, token) {
			return "zh"
		}
	}
	for _, token := range []string{"韩国", "南韩", "korea", "korean", "韩语"} {
		if strings.Contains(joined, token) {
			return "kr"
		}
	}
	for _, token := range []string{"日本", "japan", "japanese", "日语"} {
		if strings.Contains(joined, token) {
			return "jp"
		}
	}
	for _, token := range []string{"美国", "英国", "法国", "德国", "加拿大", "澳大利亚", "西班牙", "意大利", "usa", "united states", "united kingdom", "france", "germany", "canada", "australia"} {
		if strings.Contains(joined, token) {
			return "west"
		}
	}
	return ""
}

func inferRegionFromED2KQuery(query string) string {
	switch {
	case strings.Contains(query, "韩语"):
		return "kr"
	case strings.Contains(query, "日语"):
		return "jp"
	default:
		return "zh"
	}
}

func stripAsianReleasePrefixes(raw string) string {
	s := strings.TrimSpace(raw)
	s = ed2kPseudoPrefixPattern.ReplaceAllString(s, "")
	for range 4 {
		trimmed := strings.TrimSpace(s)
		loc := asianAdBracketPattern.FindStringIndex(trimmed)
		if loc == nil || loc[0] != 0 {
			break
		}
		block := trimmed[loc[0]:loc[1]]
		// Keep leading bracket if it's purely a short title with no URL/site ad markers and nothing else follows cleanly.
		rest := strings.TrimSpace(trimmed[loc[1]:])
		if rest == "" {
			s = strings.Trim(block, "[]【】 ")
			break
		}
		s = rest
	}
	return strings.TrimSpace(s)
}

func parseAsianEpisodeInfo(raw string) (season int, episode int, packLabel string, isSeries bool) {
	cleaned := stripAsianReleasePrefixes(raw)
	if _, s, e, ok := parseTorrentEpisodeTitle(cleaned); ok {
		return max(s, 1), e, "", true
	}
	season = 1
	if sm := asianSeasonNumPattern.FindStringSubmatch(cleaned); len(sm) == 2 {
		if n, err := strconv.Atoi(sm[1]); err == nil && n > 0 {
			season = n
		}
	}
	if m := asianCJKRangeEpPattern.FindStringSubmatch(cleaned); len(m) > 0 {
		label := strings.TrimSpace(m[0])
		return season, 0, label, true
	}
	if m := asianCJKSingleEpPattern.FindStringSubmatch(cleaned); len(m) > 0 {
		for _, g := range m[1:] {
			if g != "" {
				if ep, err := strconv.Atoi(g); err == nil && ep > 0 {
					return season, ep, "", true
				}
			}
		}
	}
	return 0, 0, "", false
}

func parseAsianTorrentInfo(raw string) (title string, year int, season int, episode int, packLabel string, isSeries bool) {
	cleaned := stripAsianReleasePrefixes(raw)
	if cleaned == "" {
		return "", 0, 0, 0, "", false
	}
	// Drop file extension if present.
	if ext := strings.ToLower(path.Ext(cleaned)); isVideoExtForED2K(ext) || ext == ".torrent" {
		cleaned = strings.TrimSuffix(cleaned, path.Ext(cleaned))
	}
	season, episode, packLabel, isSeries = parseAsianEpisodeInfo(cleaned)
	if ym := asianYearPattern.FindStringSubmatch(cleaned); len(ym) == 2 {
		year, _ = strconv.Atoi(ym[1])
	}
	// Extract the leading clean title before inline brackets or technical tags.
	candidate := cleaned
	if idx := strings.IndexAny(candidate, "【["); idx > 0 {
		candidate = candidate[:idx]
	}
	if loc := asianTechSplitPattern.FindStringIndex(candidate); loc != nil && loc[0] > 0 {
		candidate = candidate[:loc[0]]
	}
	candidate = strings.NewReplacer(".", " ", "_", " ").Replace(candidate)
	candidate = strings.TrimSpace(strings.Trim(candidate, "-–—|/()[]【】 "))
	// If the title begins with Chinese characters followed by an English subtitle
	// (e.g. "欢迎来龙餐馆 Once Upon a Time"), extract the Chinese head for Douban lookup.
	if hasChineseText(candidate) {
		if head := leadingChineseTitle(candidate); head != "" {
			candidate = head
		}
	}
	if len([]rune(candidate)) < 2 {
		return "", year, season, episode, packLabel, isSeries
	}
	return candidate, year, season, episode, packLabel, isSeries
}

func leadingChineseTitle(text string) string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return ""
	}
	var kept []string
	for _, field := range fields {
		if hasChineseText(field) {
			kept = append(kept, field)
			continue
		}
		if len(kept) > 0 {
			// Allow short numeric sequel suffixes like "寒战 1994" or "老千 4", stop on English translation words.
			allDigits := true
			for _, r := range field {
				if !unicode.IsDigit(r) {
					allDigits = false
					break
				}
			}
			if allDigits && len(field) <= 4 {
				kept = append(kept, field)
				continue
			}
			break
		}
	}
	return strings.TrimSpace(strings.Join(kept, " "))
}

func parseDoubanCardSubtitle(subtitle string) (year int, region string, genres, directors, stars []string) {
	parts := strings.Split(subtitle, "/")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	if len(parts) >= 1 {
		if y, err := strconv.Atoi(parts[0]); err == nil && y >= 1900 && y <= 2100 {
			year = y
		}
	}
	if len(parts) >= 2 {
		region = inferRegionFromCountries(parts[1])
	}
	if len(parts) >= 3 && parts[2] != "" {
		genres = boundedMovieValues(strings.Fields(parts[2]), 6)
	}
	if len(parts) >= 4 && parts[3] != "" {
		directors = boundedMovieValues(strings.Fields(parts[3]), 4)
	}
	if len(parts) >= 5 && parts[4] != "" {
		stars = boundedMovieValues(strings.Fields(parts[4]), 5)
	}
	return year, region, genres, directors, stars
}

func (s *Server) fetchDoubanHotFeed(ctx context.Context, kind, category, feedType string, limit int) ([]doubanHotFeedItem, error) {
	endpoint := "movie"
	if kind == "series" {
		endpoint = "tv"
	}
	params := url.Values{
		"start":    {"0"},
		"limit":    {strconv.Itoa(limit)},
		"category": {category},
		"type":     {feedType},
	}
	target := "https://m.douban.com/rexxar/api/v2/subject/recent_hot/" + endpoint + "?" + params.Encode()
	data, err := s.fetchProviderBytes(ctx, target, maxSearchResponseBytes, "m.douban.com")
	if err != nil {
		return nil, err
	}
	var payload struct {
		Items []doubanHotFeedItem `json:"items"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	return payload.Items, nil
}

func (s *Server) resolveTitleViaDoubanSuggest(ctx context.Context, title string, targetYear int, kind string) (asianDiscoveryCandidate, bool) {
	trimmed := strings.TrimSpace(title)
	if len([]rune(trimmed)) < 2 {
		return asianDiscoveryCandidate{}, false
	}
	suggestURL := "https://movie.douban.com/j/subject_suggest?q=" + url.QueryEscape(trimmed)
	data, err := s.fetchProviderBytes(ctx, suggestURL, maxSearchResponseBytes, "movie.douban.com")
	if err != nil {
		return asianDiscoveryCandidate{}, false
	}
	var hits []struct {
		ID       string `json:"id"`
		Title    string `json:"title"`
		SubTitle string `json:"sub_title"`
		Year     string `json:"year"`
		Img      string `json:"img"`
		Type     string `json:"type"`
		Episode  string `json:"episode"`
	}
	if err := json.Unmarshal(data, &hits); err != nil || len(hits) == 0 {
		return asianDiscoveryCandidate{}, false
	}
	normQuery := normalizeMovieTitle(trimmed)
	for _, hit := range hits {
		if !isNumericID(hit.ID) {
			continue
		}
		hitYear, _ := strconv.Atoi(strings.TrimSpace(hit.Year))
		if targetYear > 0 && hitYear > 0 && absInt(hitYear-targetYear) > 1 {
			continue
		}
		isTV := hit.Type == "tv" || strings.TrimSpace(hit.Episode) != ""
		if kind == "movie" && isTV {
			continue
		}
		if kind == "series" && hit.Type == "movie" && strings.TrimSpace(hit.Episode) == "" {
			continue
		}
		normTitle := normalizeMovieTitle(hit.Title)
		normSub := normalizeMovieTitle(hit.SubTitle)
		if normTitle != normQuery && normSub != normQuery &&
			!strings.Contains(normTitle, normQuery) && !strings.Contains(normQuery, normTitle) {
			continue
		}
		posterURL := ""
		if exactProviderURL(hit.Img, doubanPosterHosts...) {
			posterURL = hit.Img
		}
		origName := ""
		if sub := strings.TrimSpace(hit.SubTitle); sub != "" && !hasChineseText(sub) {
			origName = sub
		}
		return asianDiscoveryCandidate{
			ID:           "db" + hit.ID,
			Kind:         kind,
			Title:        boundedSearchValue(strings.TrimSpace(hit.Title), 300),
			OriginalName: boundedSearchValue(origName, 300),
			Year:         hitYear,
			PosterURL:    posterURL,
			SourceURL:    "https://movie.douban.com/subject/" + hit.ID + "/",
			Sources:      []string{"eD2K", "Douban"},
		}, true
	}
	return asianDiscoveryCandidate{}, false
}

func isNumericID(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (s *Server) discoverAsianCandidatesViaED2K(ctx context.Context, kind string, now time.Time, existingTitles map[string]struct{}) ([]asianDiscoveryCandidate, map[string][]movieTorrent) {
	yearStr := strconv.Itoa(now.UTC().Year())
	previousYearStr := strconv.Itoa(now.UTC().Year() - 1)
	queries := []string{
		"国语 " + yearStr,
		"粤语 " + yearStr,
		"中字 " + yearStr,
		"韩语中字 " + yearStr,
	}
	if now.UTC().Month() == time.January {
		queries = append(queries, "国语 "+previousYearStr, "韩语中字 "+previousYearStr)
	}
	type discoveredTitle struct {
		title  string
		year   int
		region string
	}
	discovered := make(map[string]discoveredTitle)
	genuineByTitle := make(map[string][]movieTorrent)

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, q := range queries {
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			qCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			results, _, err := s.searchED2K(qCtx, q, 1)
			if err != nil || len(results) == 0 {
				return
			}
			defaultRegion := inferRegionFromED2KQuery(q)
			nowFormatted := now.UTC().Format(time.RFC3339)
			mu.Lock()
			defer mu.Unlock()
			for _, res := range results {
				title, year, _, _, _, isSeries := parseAsianTorrentInfo(res.Name)
				if title == "" {
					continue
				}
				if kind == "movie" && isSeries {
					continue
				}
				if kind == "series" && !isSeries {
					continue
				}
				if year != 0 && (year < now.UTC().Year()-1 || year > now.UTC().Year()) {
					continue
				}
				norm := normalizeMovieTitle(title)
				if norm == "" {
					continue
				}
				if isGenuineED2KVideoResult(res, kind) {
					seeders := 0
					if res.Seeders != nil {
						seeders = max(*res.Seeders, 0)
					}
					leechers := 0
					if res.Leechers != nil {
						leechers = max(*res.Leechers, 0)
					}
					genuineByTitle[norm] = append(genuineByTitle[norm], enrichMovieTorrent(movieTorrent{
						Name:      boundedSearchValue(res.Name, 200),
						ED2K:      validED2KLink(res.ED2K),
						Provider:  "eD2K Network",
						Size:      max(res.Size, 0),
						Seeders:   seeders,
						Leechers:  leechers,
						Published: nowFormatted,
					}))
				}
				if _, known := existingTitles[norm]; known {
					continue
				}
				if _, exists := discovered[norm]; !exists && len(discovered) < maxED2KDiscoverTitles {
					yr := year
					if yr == 0 {
						yr = now.UTC().Year()
					}
					discovered[norm] = discoveredTitle{title: title, year: yr, region: defaultRegion}
				}
			}
		})
	}
	wg.Wait()

	if len(discovered) == 0 {
		return nil, genuineByTitle
	}
	var resolved []asianDiscoveryCandidate
	var resolveMu sync.Mutex
	sem := make(chan struct{}, 3)
	var rwg sync.WaitGroup
	for norm, item := range discovered {
		if ctx.Err() != nil {
			break
		}
		rwg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			cand, ok := s.resolveTitleViaDoubanSuggest(ctx, item.title, item.year, kind)
			if !ok {
				return
			}
			if cand.Region == "" {
				cand.Region = item.region
			}
			if cand.Year == 0 {
				cand.Year = item.year
			}
			if genuine := genuineByTitle[norm]; len(genuine) > 0 {
				cand.SeedED2K = append(cand.SeedED2K, genuine...)
			}
			resolveMu.Lock()
			resolved = append(resolved, cand)
			resolveMu.Unlock()
		})
	}
	rwg.Wait()
	return resolved, genuineByTitle
}

func (s *Server) collectDoubanCandidates(ctx context.Context, kind string, now time.Time) []asianDiscoveryCandidate {
	type feedSpec struct {
		category string
		feedType string
		region   string
		limit    int
	}
	var feeds []feedSpec
	if kind == "movie" {
		feeds = []feedSpec{
			{"热门", "华语", "zh", doubanMovieHotLimit},
			{"最新", "华语", "zh", doubanMovieNewLimit},
			{"热门", "韩国", "kr", 25},
			{"热门", "日本", "jp", 20},
		}
	} else {
		feeds = []feedSpec{
			{"tv", "tv_domestic", "zh", doubanTVHotLimit},
			{"tv", "tv_korean", "kr", 20},
			{"tv", "tv_japanese", "jp", 15},
		}
	}

	byID := make(map[string]*asianDiscoveryCandidate)
	var order []string
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, feed := range feeds {
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			items, err := s.fetchDoubanHotFeed(ctx, kind, feed.category, feed.feedType, feed.limit)
			if err != nil || len(items) == 0 {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, item := range items {
				if !isNumericID(item.ID) || strings.TrimSpace(item.Title) == "" {
					continue
				}
				year, parsedRegion, genres, directors, stars := parseDoubanCardSubtitle(item.CardSubtitle)
				if kind == "movie" && (year < movieReleaseCutoff(now).Year() || year > now.UTC().Year()) {
					continue
				}
				if kind == "series" && year > 0 && year < now.UTC().Year()-1 {
					continue
				}
				id := "db" + item.ID
				if existing, ok := byID[id]; ok {
					if existing.Region == "" {
						existing.Region = firstNonEmpty(parsedRegion, feed.region)
					}
					continue
				}
				posterURL := ""
				for _, candidateURL := range []string{item.Pic.Large, item.Pic.Normal} {
					if exactProviderURL(candidateURL, doubanPosterHosts...) {
						posterURL = candidateURL
						break
					}
				}
				cand := &asianDiscoveryCandidate{
					ID:        id,
					Kind:      kind,
					Title:     boundedSearchValue(strings.TrimSpace(item.Title), 300),
					Year:      year,
					Region:    firstNonEmpty(parsedRegion, feed.region),
					Rating:    item.Rating.Value,
					Genres:    genres,
					Director:  directors,
					Stars:     stars,
					PosterURL: posterURL,
					SourceURL: "https://movie.douban.com/subject/" + item.ID + "/",
					Sources:   []string{"Douban"},
				}
				byID[id] = cand
				order = append(order, id)
			}
		})
	}
	wg.Wait()

	existingTitles := make(map[string]struct{}, len(byID))
	for _, c := range byID {
		if n := normalizeMovieTitle(c.Title); n != "" {
			existingTitles[n] = struct{}{}
		}
	}

	ed2kDiscovered, genuineByTitle := s.discoverAsianCandidatesViaED2K(ctx, kind, now, existingTitles)
	for _, c := range byID {
		if n := normalizeMovieTitle(c.Title); n != "" {
			if genuine := genuineByTitle[n]; len(genuine) > 0 {
				c.SeedED2K = append(c.SeedED2K, genuine...)
				c.Sources = addMovieSource(c.Sources, "eD2K")
			}
		}
	}
	for _, item := range ed2kDiscovered {
		if kind == "movie" && (item.Year < movieReleaseCutoff(now).Year() || item.Year > now.UTC().Year()) {
			continue
		}
		if existing, ok := byID[item.ID]; ok {
			existing.SeedED2K = append(existing.SeedED2K, item.SeedED2K...)
			existing.Sources = addMovieSource(existing.Sources, "eD2K")
			continue
		}
		copyItem := item
		byID[item.ID] = &copyItem
		order = append(order, item.ID)
	}

	out := make([]asianDiscoveryCandidate, 0, min(len(order), maxAsianCatalogCandidates))
	for _, id := range order {
		out = append(out, *byID[id])
		if len(out) >= maxAsianCatalogCandidates {
			break
		}
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func matchesAsianDownloadName(resName string, title, originalName string, year int, kind string) bool {
	rawTrimmed := strings.TrimSpace(resName)
	if rawTrimmed == "" {
		return false
	}
	if asianNonVideoExtPattern.MatchString(rawTrimmed) || asianAdultBlockPattern.MatchString(rawTrimmed) {
		return false
	}
	// Validate years against the raw filename BEFORE stripping leading brackets
	// so old releases like "[2018] ..." or "...2015.epub" cannot match a 2026 title.
	if year > 0 {
		years := extractYearsFromFilename(rawTrimmed)
		if len(years) > 0 {
			anyCompatible := false
			for _, parsedYear := range years {
				if absInt(parsedYear-year) <= 1 {
					anyCompatible = true
					break
				}
			}
			if !anyCompatible {
				return false
			}
		}
	}

	cleaned := stripAsianReleasePrefixes(rawTrimmed)
	if cleaned == "" {
		return false
	}
	_, _, _, isSeries := parseAsianEpisodeInfo(cleaned)
	if kind == "movie" && isSeries {
		return false
	}
	parsedTitle, _, _, _, _, _ := parseAsianTorrentInfo(rawTrimmed)
	normParsed := normalizeMovieTitle(parsedTitle)
	normRes := normalizeMovieTitle(cleaned)
	if normRes == "" {
		return false
	}

	// Require the release to start with (or parse cleanly to) the target title,
	// preventing incidental substring collisions such as "绝密 档案" matching "密档".
	matchedTitle := false
	for _, candidateTitle := range []string{title, originalName} {
		normCand := normalizeMovieTitle(candidateTitle)
		candRunes := len([]rune(normCand))
		if candRunes < 2 {
			continue
		}
		if normParsed != "" && normParsed == normCand {
			matchedTitle = true
			break
		}
		if strings.HasPrefix(normRes, normCand) {
			// For short 2-3 char CJK titles (e.g. "密档", "希望"), require a token
			// boundary immediately after the title in the cleaned string.
			if candRunes <= 3 && hasChineseText(candidateTitle) {
				if hasCleanAsianTitleBoundary(cleaned, candidateTitle) {
					matchedTitle = true
					break
				}
				continue
			}
			matchedTitle = true
			break
		}
	}
	return matchedTitle
}

func extractYearsFromFilename(name string) []int {
	var years []int
	for i := 0; i < len(name); {
		if name[i] < '0' || name[i] > '9' {
			i++
			continue
		}
		start := i
		for i < len(name) && name[i] >= '0' && name[i] <= '9' {
			i++
		}
		run := name[start:i]
		// Standalone 4-digit year (e.g. 2026, 1994) or 8-digit YYYYMMDD date (e.g. 20250807).
		if len(run) == 4 || len(run) == 8 {
			if y, err := strconv.Atoi(run[:4]); err == nil && y >= 1900 && y <= 2099 {
				if len(run) == 8 {
					m, _ := strconv.Atoi(run[4:6])
					d, _ := strconv.Atoi(run[6:8])
					if m < 1 || m > 12 || d < 1 || d > 31 {
						continue
					}
				}
				years = append(years, y)
			}
		}
	}
	return years
}

func hasCleanAsianTitleBoundary(cleaned, title string) bool {
	trimmedTitle := strings.TrimSpace(title)
	if !strings.HasPrefix(cleaned, trimmedTitle) {
		return false
	}
	rest := cleaned[len(trimmedTitle):]
	if rest == "" {
		return true
	}
	for _, r := range rest {
		return unicode.IsSpace(r) || r == '.' || r == '_' || r == '-' || r == '[' || r == '(' || r == '【' || r == '（' || r == ':' || r == '：' || r == '/' || (r >= '0' && r <= '9')
	}
	return true
}

func (s *Server) searchAsianCandidateDownloads(ctx context.Context, cand asianDiscoveryCandidate, now time.Time) []movieTorrent {
	collected := append([]movieTorrent(nil), cand.SeedED2K...)
	categoryID := 2000
	if cand.Kind == "series" {
		categoryID = 5000
	}
	searchCtx := context.WithValue(ctx, searchCategoriesContextKey{}, []int{categoryID})
	nowISO := now.UTC().Format(time.RFC3339)

	// 1. TorrentsCSV: fast CJK-capable BT indexer.
	queryTorrentsCSV := func(q string) {
		if len([]rune(strings.TrimSpace(q))) < 2 {
			return
		}
		csvCtx, cancelCSV := context.WithTimeout(searchCtx, 6*time.Second)
		csvResults, _, csvErr := s.searchTorrentsCSV(csvCtx, q, 1)
		cancelCSV()
		if csvErr != nil {
			return
		}
		for _, res := range csvResults {
			if !matchesAsianDownloadName(res.Name, cand.Title, cand.OriginalName, cand.Year, cand.Kind) {
				continue
			}
			magnet := validMagnet(res.Magnet)
			if magnet == "" {
				continue
			}
			seeders := 0
			if res.Seeders != nil {
				seeders = max(*res.Seeders, 0)
			}
			leechers := 0
			if res.Leechers != nil {
				leechers = max(*res.Leechers, 0)
			}
			if seeders <= 0 {
				continue
			}
			pub := res.Published
			if pub == "" {
				pub = nowISO
			}
			collected = append(collected, enrichMovieTorrent(movieTorrent{
				Name:      boundedSearchValue(res.Name, 200),
				Magnet:    magnet,
				Provider:  firstNonEmpty(res.Provider, "TorrentsCSV"),
				Size:      max(res.Size, 0),
				Seeders:   seeders,
				Leechers:  leechers,
				Published: pub,
			}))
		}
	}
	queryTorrentsCSV(cand.Title)
	if len(collected) == 0 && cand.OriginalName != "" {
		altQ := cand.OriginalName
		if cand.Kind == "movie" && cand.Year > 0 {
			altQ = strings.TrimSpace(altQ + " " + strconv.Itoa(cand.Year))
		}
		queryTorrentsCSV(altQ)
	}

	// 2. Genuine eD2K video files (skipping [torrent emule-qt.org] pseudo-bridge items).
	if len(collected) < 4 {
		ed2kCtx, cancelED2K := context.WithTimeout(searchCtx, 12*time.Second)
		ed2kResults, _, ed2kErr := s.searchED2K(ed2kCtx, cand.Title, 1)
		cancelED2K()
		if ed2kErr == nil {
			for _, res := range ed2kResults {
				if !isGenuineED2KVideoResult(res, cand.Kind) {
					continue
				}
				if !matchesAsianDownloadName(res.Name, cand.Title, cand.OriginalName, cand.Year, cand.Kind) {
					continue
				}
				seeders := max(*res.Seeders, 0)
				leechers := 0
				if res.Leechers != nil {
					leechers = max(*res.Leechers, 0)
				}
				collected = append(collected, enrichMovieTorrent(movieTorrent{
					Name:      boundedSearchValue(res.Name, 200),
					ED2K:      validED2KLink(res.ED2K),
					Provider:  "eD2K Network",
					Size:      max(res.Size, 0),
					Seeders:   seeders,
					Leechers:  leechers,
					Published: nowISO,
				}))
			}
		}
	}

	return collected
}

func (s *Server) enrichAsianCandidateDetail(ctx context.Context, cand *asianDiscoveryCandidate) {
	subjectID := strings.TrimPrefix(cand.ID, "db")
	if !isNumericID(subjectID) {
		return
	}
	targetType := "movie"
	if cand.Kind == "series" {
		targetType = "tv"
	}
	detailCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	detail, err := s.fetchDoubanSubjectDetail(detailCtx, subjectID, targetType)
	if err != nil {
		return
	}
	if cand.Year == 0 {
		cand.Year, _ = strconv.Atoi(strings.TrimSpace(detail.Year))
	}
	if region := inferRegionFromCountries(detail.Countries...); region != "" {
		cand.Region = region
	}
	if cand.Summary == "" {
		cand.Summary = boundedSearchValue(strings.TrimSpace(detail.Intro), 2000)
	}
	if len(cand.Genres) == 0 {
		cand.Genres = boundedMovieValues(detail.Genres, 6)
	}
	if len(cand.Director) == 0 {
		for _, d := range detail.Directors {
			if n := strings.TrimSpace(d.Name); n != "" {
				cand.Director = append(cand.Director, n)
				if len(cand.Director) == 4 {
					break
				}
			}
		}
	}
	if len(cand.Stars) == 0 {
		for _, a := range detail.Actors {
			if n := strings.TrimSpace(a.Name); n != "" {
				cand.Stars = append(cand.Stars, n)
				if len(cand.Stars) == 5 {
					break
				}
			}
		}
	}
	if cand.Rating == 0 {
		cand.Rating = detail.Rating.Value
	}
	if cand.Runtime == 0 {
		for _, dur := range detail.Durations {
			if m := doubanDurationMinutes.FindStringSubmatch(dur); len(m) >= 2 {
				cand.Runtime, _ = strconv.Atoi(m[1])
				if cand.Runtime > 0 {
					break
				}
			}
		}
	}
	if cand.OriginalName == "" {
		for _, aka := range detail.AKA {
			trimmed := strings.TrimSpace(aka)
			if isLatinTitle(trimmed) {
				cand.OriginalName = boundedSearchValue(trimmed, 300)
				break
			}
		}
	}
	if cand.PosterURL == "" {
		for _, u := range []string{detail.Pic.Large, detail.Pic.Normal} {
			if exactProviderURL(u, doubanPosterHosts...) {
				cand.PosterURL = u
				break
			}
		}
	}
	if cand.Released == "" && len(detail.Pubdate) > 0 {
		rawDate := strings.TrimSpace(detail.Pubdate[0])
		if idx := strings.IndexByte(rawDate, '('); idx > 0 {
			rawDate = strings.TrimSpace(rawDate[:idx])
		}
		if parsed := parseMovieTime(rawDate); !parsed.IsZero() {
			cand.Released = parsed.Format(time.RFC3339)
		}
	}
}

func (s *Server) loadAsianCatalogMovies(ctx context.Context, now time.Time) []movieRelease {
	if !s.multiSourceCatalog {
		return nil
	}
	candidates := s.collectDoubanCandidates(ctx, "movie", now)
	if len(candidates) == 0 {
		return nil
	}
	var mu sync.Mutex
	var releases []movieRelease
	sem := make(chan struct{}, asianDownloadWorkers)
	var wg sync.WaitGroup
	nowISO := now.UTC().Format(time.RFC3339)

	for _, cand := range candidates {
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			downloads := s.searchAsianCandidateDownloads(ctx, cand, now)
			detailFetched := false
			if len(downloads) == 0 && cand.OriginalName == "" {
				s.enrichAsianCandidateDetail(ctx, &cand)
				detailFetched = true
				if cand.OriginalName != "" {
					downloads = s.searchAsianCandidateDownloads(ctx, cand, now)
				}
			}
			if len(downloads) == 0 {
				return
			}
			if !detailFetched {
				s.enrichAsianCandidateDetail(ctx, &cand)
			}
			if cand.Year < movieReleaseCutoff(now).Year() || cand.Year > now.UTC().Year() {
				return
			}
			ranked := rankedMovieTorrents(downloads, 8)
			published := nowISO
			for _, dl := range ranked {
				if dl.Published != "" && dl.Published > published {
					published = dl.Published
				}
			}
			sources := append([]string(nil), cand.Sources...)
			for _, dl := range ranked {
				if dl.ED2K != "" {
					sources = addMovieSource(sources, "eD2K")
				} else if dl.Provider != "" {
					sources = addMovieSource(sources, dl.Provider)
				}
			}
			rel := movieRelease{
				ID:           cand.ID,
				Kind:         "movie",
				Name:         cand.Title,
				OriginalName: cand.OriginalName,
				Year:         cand.Year,
				Region:       firstNonEmpty(cand.Region, "zh"),
				Rating:       cand.Rating,
				Runtime:      cand.Runtime,
				Genres:       cand.Genres,
				Summary:      cand.Summary,
				posterURL:    cand.PosterURL,
				Director:     cand.Director,
				Stars:        cand.Stars,
				Metadata:     true,
				Released:     cand.Released,
				Published:    published,
				SearchQuery:  strings.TrimSpace(cand.Title + " " + strconv.Itoa(cand.Year)),
				Variants:     len(ranked),
				Sources:      sources,
				SourceURL:    cand.SourceURL,
				Torrents:     ranked,
			}
			if cand.PosterURL != "" {
				rel.Poster = "/api/movies/poster?id=" + url.QueryEscape(rel.ID) + "&kind=movie"
			}
			mu.Lock()
			releases = append(releases, rel)
			mu.Unlock()
		})
	}
	wg.Wait()
	sort.SliceStable(releases, func(i, j int) bool {
		return releases[i].Published > releases[j].Published
	})
	return releases
}

func (s *Server) loadAsianCatalogSeries(ctx context.Context, now time.Time) []movieRelease {
	if !s.multiSourceCatalog {
		return nil
	}
	candidates := s.collectDoubanCandidates(ctx, "series", now)
	if len(candidates) == 0 {
		return nil
	}
	var mu sync.Mutex
	var releases []movieRelease
	sem := make(chan struct{}, asianDownloadWorkers)
	var wg sync.WaitGroup
	nowISO := now.UTC().Format(time.RFC3339)

	for _, cand := range candidates {
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			downloads := s.searchAsianCandidateDownloads(ctx, cand, now)
			detailFetched := false
			if len(downloads) == 0 && cand.OriginalName == "" {
				s.enrichAsianCandidateDetail(ctx, &cand)
				detailFetched = true
				if cand.OriginalName != "" {
					downloads = s.searchAsianCandidateDownloads(ctx, cand, now)
				}
			}
			if len(downloads) == 0 {
				return
			}
			if !detailFetched {
				s.enrichAsianCandidateDetail(ctx, &cand)
			}

			type epBucket struct {
				season    int
				episode   int
				packLabel string
				torrents  []movieTorrent
				published string
			}
			buckets := make(map[string]*epBucket)
			for _, dl := range downloads {
				season, episode, packLabel, isSeries := parseAsianEpisodeInfo(dl.Name)
				if !isSeries {
					season, episode, packLabel = 1, 0, "全集 / 合集"
				}
				key := strconv.Itoa(season) + ":" + strconv.Itoa(episode)
				b := buckets[key]
				if b == nil {
					b = &epBucket{season: season, episode: episode, packLabel: packLabel, published: nowISO}
					buckets[key] = b
				}
				if b.packLabel == "" && packLabel != "" {
					b.packLabel = packLabel
				}
				if dl.Published != "" && dl.Published > b.published {
					b.published = dl.Published
				}
				b.torrents = append(b.torrents, dl)
			}

			var built []movieRelease
			for _, b := range buckets {
				ranked := rankedMovieTorrents(b.torrents, 8)
				sources := append([]string(nil), cand.Sources...)
				for _, dl := range ranked {
					if dl.ED2K != "" {
						sources = addMovieSource(sources, "eD2K")
					} else if dl.Provider != "" {
						sources = addMovieSource(sources, dl.Provider)
					}
				}
				searchQuery := cand.Title
				if b.episode > 0 {
					searchQuery = strings.TrimSpace(cand.Title + " S" + fmtEpisodeNumber(b.season) + "E" + fmtEpisodeNumber(b.episode))
				}
				rel := movieRelease{
					ID:           cand.ID,
					Kind:         "series",
					Name:         cand.Title,
					OriginalName: cand.OriginalName,
					Year:         cand.Year,
					Region:       firstNonEmpty(cand.Region, "zh"),
					Rating:       cand.Rating,
					Runtime:      cand.Runtime,
					Genres:       cand.Genres,
					Summary:      cand.Summary,
					posterURL:    cand.PosterURL,
					Director:     cand.Director,
					Stars:        cand.Stars,
					Metadata:     true,
					Released:     cand.Released,
					Published:    b.published,
					Season:       b.season,
					Episode:      b.episode,
					EpisodeName:  b.packLabel,
					SearchQuery:  searchQuery,
					Variants:     len(ranked),
					Sources:      sources,
					SourceURL:    cand.SourceURL,
					Torrents:     ranked,
				}
				if cand.PosterURL != "" {
					rel.Poster = "/api/movies/poster?id=" + url.QueryEscape(rel.ID) + "&kind=series"
				}
				setEpisodeID(&rel)
				built = append(built, rel)
			}
			if len(built) > 0 {
				mu.Lock()
				releases = append(releases, built...)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	sort.SliceStable(releases, func(i, j int) bool {
		return releases[i].Published > releases[j].Published
	})
	return releases
}

func isAsianRelease(release movieRelease) bool {
	if release.Region == "zh" || release.Region == "kr" || release.Region == "jp" {
		return true
	}
	baseID, _, _ := strings.Cut(release.ID, ":")
	if strings.HasPrefix(baseID, "db") {
		return true
	}
	return hasChineseText(release.Name)
}

type crossProviderMerge struct {
	CanonicalID string
	Kind        string
	Douban      movieRelease
}

func isAsianRegionCode(region string) bool {
	return region == "zh" || region == "kr" || region == "jp"
}

func mergeDoubanMetadataIntoCanonical(dst *movieRelease, db movieRelease) {
	if isAsianRegionCode(db.Region) || dst.Region == "" {
		if db.Region != "" {
			dst.Region = db.Region
		}
	}
	if dst.OriginalName == "" && db.OriginalName != "" && !strings.EqualFold(db.OriginalName, dst.Name) {
		dst.OriginalName = db.OriginalName
	}
	if dst.Summary == "" && db.Summary != "" {
		dst.Summary = db.Summary
	}
	if len(dst.Genres) == 0 && len(db.Genres) > 0 {
		dst.Genres = append([]string(nil), db.Genres...)
	}
	if len(dst.Director) == 0 && len(db.Director) > 0 {
		dst.Director = append([]string(nil), db.Director...)
	}
	if len(dst.Stars) == 0 && len(db.Stars) > 0 {
		dst.Stars = append([]string(nil), db.Stars...)
	}
	if dst.Rating <= 0 && db.Rating > 0 {
		dst.Rating = db.Rating
	}
	if dst.Runtime <= 0 && db.Runtime > 0 {
		dst.Runtime = db.Runtime
	}
	for _, src := range db.Sources {
		dst.Sources = addMovieSource(dst.Sources, src)
	}
	dst.Torrents = rankedMovieTorrents(append(append([]movieTorrent(nil), dst.Torrents...), db.Torrents...), 8)
	dst.Variants = max(dst.Variants, db.Variants, len(dst.Torrents))
	if db.Published > dst.Published {
		dst.Published = db.Published
	}
}

func dedupeCrossProviderMovies(releases []movieRelease, zhNames map[string]string) ([]movieRelease, []crossProviderMerge) {
	if len(releases) < 2 {
		return releases, nil
	}
	out := make([]movieRelease, 0, len(releases))
	ttByNorm := make(map[string][]int)
	var dbItems []movieRelease
	for _, item := range releases {
		if isDoubanCatalogID(item.ID) {
			dbItems = append(dbItems, item)
			continue
		}
		idx := len(out)
		out = append(out, item)
		if isIMDbCatalogID(item.ID) {
			titles, _ := releaseTitlesAndYear(item, nil, 0, zhNames)
			for _, norm := range titles {
				ttByNorm[norm] = append(ttByNorm[norm], idx)
			}
		}
	}
	if len(dbItems) == 0 {
		return releases, nil
	}
	var merges []crossProviderMerge
	for _, db := range dbItems {
		titles, dbYear := releaseTitlesAndYear(db, nil, 0, zhNames)
		matched := make(map[int]struct{})
		if dbYear > 0 {
			for _, norm := range titles {
				for _, idx := range ttByNorm[norm] {
					if out[idx].Year > 0 && absInt(out[idx].Year-dbYear) <= 1 {
						matched[idx] = struct{}{}
					}
				}
			}
		}
		if len(matched) == 1 {
			var targetIdx int
			for idx := range matched {
				targetIdx = idx
			}
			mergeDoubanMetadataIntoCanonical(&out[targetIdx], db)
			merges = append(merges, crossProviderMerge{
				CanonicalID: out[targetIdx].ID,
				Kind:        "movie",
				Douban:      db,
			})
			continue
		}
		out = append(out, db)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Published != out[j].Published {
			return out[i].Published > out[j].Published
		}
		return out[i].ID < out[j].ID
	})
	return out, merges
}

func dedupeCrossProviderSeries(releases []movieRelease, zhNames map[string]string) ([]movieRelease, []crossProviderMerge) {
	if len(releases) < 2 {
		return releases, nil
	}
	type ttShowInfo struct {
		baseID  string
		year    int
		sample  movieRelease
		indices []int
	}
	out := make([]movieRelease, 0, len(releases))
	epIndex := make(map[string]int, len(releases))
	ttShows := make(map[string]*ttShowInfo)
	ttTitles := make(map[string][]string)
	var dbOrder []string
	dbGroups := make(map[string][]movieRelease)

	for _, item := range releases {
		base := catalogBaseID(item.ID)
		if isDoubanCatalogID(base) {
			if _, exists := dbGroups[base]; !exists {
				dbOrder = append(dbOrder, base)
			}
			dbGroups[base] = append(dbGroups[base], item)
			continue
		}
		idx := len(out)
		out = append(out, item)
		epIndex[item.ID] = idx
		if isIMDbCatalogID(base) {
			show := ttShows[base]
			if show == nil {
				show = &ttShowInfo{baseID: base, sample: item}
				ttShows[base] = show
			}
			show.indices = append(show.indices, idx)
			titles, yr := releaseTitlesAndYear(item, nil, 0, zhNames)
			if show.year <= 0 && yr > 0 {
				show.year = yr
			}
			ttTitles[base] = append(ttTitles[base], titles...)
		}
	}
	if len(dbOrder) == 0 || len(ttShows) == 0 {
		return releases, nil
	}
	ttByNorm := make(map[string][]string, len(ttShows)*2)
	for base := range ttShows {
		for _, norm := range normalizedAliasTitles(ttTitles[base]...) {
			ttByNorm[norm] = append(ttByNorm[norm], base)
		}
	}

	var merges []crossProviderMerge
	for _, dbBase := range dbOrder {
		eps := dbGroups[dbBase]
		var allTitles []string
		dbYear := 0
		dbRegion := ""
		for _, ep := range eps {
			t, yr := releaseTitlesAndYear(ep, nil, 0, zhNames)
			allTitles = append(allTitles, t...)
			if dbYear <= 0 && yr > 0 {
				dbYear = yr
			}
			if !isAsianRegionCode(dbRegion) && ep.Region != "" {
				dbRegion = ep.Region
			}
		}
		matched := make(map[string]struct{})
		for _, norm := range normalizedAliasTitles(allTitles...) {
			for _, ttBase := range ttByNorm[norm] {
				if aliasYearsCompatible(dbYear, ttShows[ttBase].year, true) {
					matched[ttBase] = struct{}{}
				}
			}
		}
		if len(matched) != 1 {
			out = append(out, eps...)
			continue
		}
		var ttBase string
		for k := range matched {
			ttBase = k
		}
		targetShow := ttShows[ttBase]
		if isAsianRegionCode(dbRegion) {
			for _, idx := range targetShow.indices {
				out[idx].Region = dbRegion
			}
		}
		for _, ep := range eps {
			_, s, e := parseSeriesCatalogCoords(ep.ID, ep.Season, ep.Episode)
			rekeyedID := ttBase + ":" + strconv.Itoa(s) + ":" + strconv.Itoa(e)
			if existingIdx, ok := epIndex[rekeyedID]; ok {
				mergeDoubanMetadataIntoCanonical(&out[existingIdx], ep)
				if out[existingIdx].EpisodeName == "" && ep.EpisodeName != "" {
					out[existingIdx].EpisodeName = ep.EpisodeName
				}
				continue
			}
			cloned := ep
			cloned.ID = rekeyedID
			cloned.Season = s
			cloned.Episode = e
			if targetShow.sample.Name != "" {
				cloned.Name = targetShow.sample.Name
			}
			if cloned.Year <= 0 {
				cloned.Year = targetShow.year
			}
			if isAsianRegionCode(dbRegion) {
				cloned.Region = dbRegion
			}
			if targetShow.sample.Poster != "" || cloned.Poster != "" {
				cloned.Poster = "/api/movies/poster?id=" + url.QueryEscape(cloned.ID) + "&kind=series"
			}
			if cloned.posterURL == "" {
				cloned.posterURL = targetShow.sample.posterURL
			}
			idx := len(out)
			out = append(out, cloned)
			epIndex[cloned.ID] = idx
			targetShow.indices = append(targetShow.indices, idx)
		}
		merges = append(merges, crossProviderMerge{
			CanonicalID: ttBase,
			Kind:        "series",
			Douban:      eps[0],
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Published != out[j].Published {
			return out[i].Published > out[j].Published
		}
		return out[i].ID < out[j].ID
	})
	return out, merges
}

func (s *Server) seedChineseMetadataFromMerges(merges []crossProviderMerge) {
	if s == nil || len(merges) == 0 {
		return
	}
	s.chineseMetadataMu.Lock()
	defer s.chineseMetadataMu.Unlock()
	cache, err := s.chineseMetadataCacheLocked()
	if err != nil || cache == nil {
		return
	}
	now := time.Now()
	changed := false
	entries := make(map[string]chineseMetadataEntry, len(cache.entries)+len(merges))
	for k, v := range cache.entries {
		entries[k] = v
	}
	for _, m := range merges {
		key := catalogBaseID(m.CanonicalID)
		if key == "" || !hasChineseText(m.Douban.Name) {
			continue
		}
		if existing, ok := entries[key]; ok && strings.TrimSpace(existing.Metadata.Name) != "" {
			continue
		}
		meta := localizedMetadata{
			Name:       strings.TrimSpace(m.Douban.Name),
			Summary:    strings.TrimSpace(m.Douban.Summary),
			Director:   append([]string(nil), m.Douban.Director...),
			Stars:      append([]string(nil), m.Douban.Stars...),
			SourceName: "Douban",
			SourceURL:  m.Douban.SourceURL,
		}
		if m.Douban.SourceURL != "" {
			meta.Sources = []metadataSource{{Name: "Douban", URL: m.Douban.SourceURL}}
		}
		entries[key] = chineseMetadataEntry{
			Metadata:  meta,
			FetchedAt: now,
		}
		changed = true
	}
	if !changed {
		return
	}
	data, err := json.Marshal(chineseMetadataSnapshot{Version: 1, Entries: entries})
	if err != nil {
		return
	}
	if err := writePrivateFileAtomic(cache.path, data); err != nil {
		return
	}
	cache.entries = entries
}

func mergeAsianMoviesIntoCatalog(candidates []movieRelease, asian []movieRelease) []movieRelease {
	combined := make([]movieRelease, 0, len(candidates)+len(asian))
	byID := make(map[string]int, len(candidates))
	for _, c := range candidates {
		byID[c.ID] = len(combined)
		combined = append(combined, c)
	}
	for _, item := range asian {
		if idx, ok := byID[item.ID]; ok {
			mergeDoubanMetadataIntoCanonical(&combined[idx], item)
			continue
		}
		byID[item.ID] = len(combined)
		combined = append(combined, item)
	}
	deduped, _ := dedupeCrossProviderMovies(combined, nil)
	return deduped
}

// isWesternOnlySearchProvider reports providers that cannot handle CJK queries
// reliably (for example APIBay returns unrelated top English torrents when
// queried with Chinese characters).
func isWesternOnlySearchProvider(providerID string) bool {
	switch providerID {
	case "apibay", "yts", "eztv", "1337x", "limetorrents", "torrentgalaxy", "therarbg":
		return true
	default:
		return false
	}
}

func hasNonASCII(s string) bool {
	for _, r := range s {
		if r > 127 {
			return true
		}
	}
	return false
}

func isLatinTitle(s string) bool {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 {
		return false
	}
	hasLetter := false
	for _, r := range trimmed {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hangul, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			return false
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			hasLetter = true
		}
	}
	return hasLetter
}

func selectCatalogQueryForProvider(specID string, release movieRelease, imdb, defaultQuery string) (string, bool) {
	if imdb != "" && (specID == "yts" || specID == "eztv") {
		return imdb, true
	}
	if isAsianRelease(release) && (specID == "torrentscsv" || specID == "ed2k" || specID == "52bt") && hasChineseText(release.Name) {
		return strings.TrimSpace(release.Name), true
	}
	if isWesternOnlySearchProvider(specID) && hasNonASCII(defaultQuery) {
		alt := strings.TrimSpace(release.OriginalName)
		if alt == "" || hasNonASCII(alt) {
			if imdb != "" && (specID == "therarbg" || specID == "apibay") {
				return imdb, true
			}
			return "", false
		}
		if release.Kind == "series" && (release.Season > 0 || release.Episode > 0) {
			return strings.TrimSpace(alt + " S" + fmtEpisodeNumber(release.Season) + "E" + fmtEpisodeNumber(release.Episode)), true
		}
		if release.Year > 0 {
			return strings.TrimSpace(alt + " " + strconv.Itoa(release.Year)), true
		}
		return alt, true
	}
	return defaultQuery, true
}

func ensureDefaultCatalogRegion(release *movieRelease) {
	if release == nil || release.Region != "" {
		return
	}
	if hasChineseText(release.Name) {
		release.Region = "zh"
		return
	}
	if slices.ContainsFunc(release.Sources, func(src string) bool {
		return src == "YTS" || src == "EZTV" || src == "TheRARBG" || src == "Knaben"
	}) {
		release.Region = "west"
	}
}
