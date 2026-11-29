package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	theRARBGFeedPages   = 4
	knabenTVFeedPages   = 3
	maxTVTitleResolve   = 120
	maxTheRARBGCandids  = 240
)

var catalogEpisodeCodePattern = regexp.MustCompile(`(?i)^(.+?)[\s._\-\[\]()]+[Ss](\d{1,2})[\s._\-]?[Ee](\d{1,3})\b`)

type theRARBGFeedItem struct {
	PK        any           `json:"pk"`
	Name      string        `json:"n"`
	Category  string        `json:"c"`
	Size      flexibleInt64 `json:"s"`
	Seeders   int           `json:"se"`
	Leechers  int           `json:"le"`
	AddedUnix flexibleInt64 `json:"a"`
	IMDB      *string       `json:"i"`
	Hash      string        `json:"h"`
	Tags      []string      `json:"tg"`
}

func parseTorrentEpisodeTitle(raw string) (showTitle string, season int, episode int, ok bool) {
	match := catalogEpisodeCodePattern.FindStringSubmatch(strings.TrimSpace(raw))
	if len(match) != 4 {
		return "", 0, 0, false
	}
	title := strings.NewReplacer(".", " ", "_", " ").Replace(match[1])
	title = strings.Join(strings.Fields(strings.Trim(title, " -([")), " ")
	// Strip trailing 4-digit year from show title when followed by SxxExx (e.g. "Doctor Who 2024 S01E02")
	// only if a base title remains.
	if parts := strings.Fields(title); len(parts) >= 2 {
		if yr, err := strconv.Atoi(strings.Trim(parts[len(parts)-1], "()[]")); err == nil && yr >= 1970 && yr <= 2100 {
			base := strings.Join(parts[:len(parts)-1], " ")
			if len([]rune(base)) >= 2 {
				title = base
			}
		}
	}
	if len([]rune(title)) < 2 {
		return "", 0, 0, false
	}
	season, sErr := strconv.Atoi(match[2])
	episode, eErr := strconv.Atoi(match[3])
	if sErr != nil || eErr != nil || season < 0 || episode < 0 {
		return "", 0, 0, false
	}
	return title, season, episode, true
}

func (s *Server) fetchTheRARBGFeedPage(ctx context.Context, category string, page int) ([]theRARBGFeedItem, string, error) {
	path := "/get-posts/category:" + category + ":paginate_by:50:format:json/?page=" + strconv.Itoa(page)
	data, usedHost, err := s.fetchProviderMirrorBytes(ctx, maxSearchResponseBytes, func(host string) string {
		return "https://" + host + path
	}, s.providerMirrors("therarbg", theRARBGMirrors...)...)
	if err != nil {
		return nil, "", err
	}
	var payload struct {
		Results []theRARBGFeedItem `json:"results"`
	}
	if json.Unmarshal(data, &payload) != nil || payload.Results == nil {
		return nil, "", errors.New("invalid TheRARBG catalog feed response")
	}
	return payload.Results, usedHost, nil
}

func (s *Server) loadRecentTheRARBGMovies(ctx context.Context, now time.Time) ([]movieRelease, error) {
	if !s.multiSourceCatalog {
		return nil, nil
	}
	cutoff := movieReleaseCutoff(now)
	minYear := cutoff.Year()
	maxYear := now.UTC().Year()

	byIMDb := make(map[string]*movieRelease)
	byTitle := make(map[string]*knabenMovieCandidate)
	var requestErrs []error

	for page := 1; page <= theRARBGFeedPages; page++ {
		items, usedHost, err := s.fetchTheRARBGFeedPage(ctx, "Movies", page)
		if err != nil {
			requestErrs = append(requestErrs, err)
			break
		}
		for _, item := range items {
			if item.AddedUnix <= 0 {
				continue
			}
			published := time.Unix(int64(item.AddedUnix), 0).UTC()
			if published.Before(cutoff) || published.After(now.Add(24*time.Hour)) {
				continue
			}
			// Skip TV episodes accidentally filed in Movies.
			if _, _, _, isEp := parseTorrentEpisodeTitle(item.Name); isEp {
				continue
			}
			title, releaseYear := parseTorrentMovieTitle(item.Name)
			if releaseYear != 0 && (releaseYear < minYear || releaseYear > maxYear) {
				continue
			}
			magnet := magnetFromHash(item.Hash, item.Name)
			if magnet == "" {
				continue
			}
			formatted := published.Format(time.RFC3339)
			torrent := enrichMovieTorrent(movieTorrent{
				Name:      boundedSearchValue(item.Name, 200),
				Magnet:    magnet,
				Provider:  "TheRARBG",
				Size:      max(int64(item.Size), 0),
				Seeders:   max(item.Seeders, 0),
				Leechers:  max(item.Leechers, 0),
				Published: formatted,
			}, item.Tags...)

			detailURL := ""
			if pk := strings.TrimSpace(fmt.Sprint(item.PK)); pk != "" && pk != "<nil>" && validSlug(pk) != "" && usedHost != "" {
				detailURL = "https://" + usedHost + "/post-detail/" + pk + "/"
			}

			if imdb := canonicalCatalogIMDb(optionalString(item.IMDB)); imdb != "" {
				yr := releaseYear
				if yr == 0 {
					yr = published.Year()
				}
				entry := byIMDb[imdb]
				if entry == nil {
					displayTitle := title
					if displayTitle == "" {
						displayTitle = boundedSearchValue(item.Name, 200)
					}
					entry = &movieRelease{
						ID:          imdb,
						Kind:        "movie",
						Name:        boundedSearchValue(displayTitle, 300),
						Year:        yr,
						Published:   formatted,
						SearchQuery: strings.TrimSpace(displayTitle + " " + strconv.Itoa(yr)),
						SourceURL:   detailURL,
						Sources:     []string{"TheRARBG"},
					}
					byIMDb[imdb] = entry
				}
				entry.Variants++
				if formatted > entry.Published {
					entry.Published = formatted
				}
				entry.Torrents = append(entry.Torrents, torrent)
				continue
			}

			if title == "" || releaseYear < minYear || releaseYear > maxYear {
				continue
			}
			key := normalizeMovieTitle(title) + "\x00" + strconv.Itoa(releaseYear)
			cand := byTitle[key]
			if cand == nil {
				cand = &knabenMovieCandidate{title: title, year: releaseYear}
				byTitle[key] = cand
			}
			cand.variants++
			if formatted > cand.published {
				cand.published = formatted
			}
			cand.downloads = append(cand.downloads, torrent)
		}
		if len(items) < 40 {
			break
		}
	}

	if len(byIMDb) == 0 && len(byTitle) == 0 && len(requestErrs) > 0 {
		return nil, errors.Join(requestErrs...)
	}

	results := make([]movieRelease, 0, len(byIMDb)+len(byTitle))
	for _, entry := range byIMDb {
		entry.Torrents = rankedMovieTorrents(entry.Torrents, 8)
		results = append(results, *entry)
	}

	if len(byTitle) > 0 {
		ordered := make([]knabenMovieCandidate, 0, len(byTitle))
		for _, cand := range byTitle {
			ordered = append(ordered, *cand)
		}
		sort.SliceStable(ordered, func(i, j int) bool {
			return ordered[i].published > ordered[j].published
		})
		if len(ordered) > maxTheRARBGCandids {
			ordered = ordered[:maxTheRARBGCandids]
		}
		matched := s.matchTitleMovieCandidates(ctx, ordered, "TheRARBG")
		for _, m := range matched {
			if existing, ok := byIMDb[m.ID]; ok {
				for idx := range results {
					if results[idx].ID == existing.ID {
						results[idx].Variants += m.Variants
						results[idx].Torrents = rankedMovieTorrents(append(results[idx].Torrents, m.Torrents...), 8)
						if m.Published > results[idx].Published {
							results[idx].Published = m.Published
						}
						break
					}
				}
				continue
			}
			results = append(results, m)
		}
	}
	return results, nil
}

func (s *Server) loadSupplementalSeries(ctx context.Context, now time.Time) []movieRelease {
	if !s.multiSourceCatalog {
		return nil
	}
	var rarbgItems, knabenItems []movieRelease
	var wg sync.WaitGroup
	wg.Go(func() { rarbgItems, _ = s.loadRecentTheRARBGSeries(ctx, now) })
	wg.Go(func() { knabenItems, _ = s.loadRecentKnabenSeries(ctx, now) })
	wg.Wait()

	combined := append(rarbgItems, knabenItems...)
	if len(combined) == 0 {
		return nil
	}
	for start := 0; start < len(combined) && ctx.Err() == nil; start += 8 {
		s.enrichReleaseMetadata(ctx, combined[start:min(start+8, len(combined))], "series")
	}
	verified := combined[:0]
	for _, item := range combined {
		if !item.Metadata {
			continue
		}
		if item.Season == 0 && item.Episode == 0 {
			item.SearchQuery = strings.TrimSpace(item.Name)
		} else {
			item.SearchQuery = strings.TrimSpace(item.Name + " S" + fmtEpisodeNumber(item.Season) + "E" + fmtEpisodeNumber(item.Episode))
		}
		item.Torrents = rankedMovieTorrents(item.Torrents, 8)
		item.Variants = max(item.Variants, len(item.Torrents))
		setEpisodeID(&item)
		verified = append(verified, item)
	}
	return verified
}

func (s *Server) loadRecentTheRARBGSeries(ctx context.Context, now time.Time) ([]movieRelease, error) {
	cutoff := now.UTC().AddDate(0, -12, 0)
	type unresolvedEp struct {
		showTitle string
		season    int
		episode   int
		published string
		torrents  []movieTorrent
	}
	byEpisodeKey := make(map[string]*movieRelease)
	unresolved := make(map[string]*unresolvedEp)

	for page := 1; page <= theRARBGFeedPages; page++ {
		items, _, err := s.fetchTheRARBGFeedPage(ctx, "TV", page)
		if err != nil {
			break
		}
		for _, item := range items {
			if item.AddedUnix <= 0 {
				continue
			}
			published := time.Unix(int64(item.AddedUnix), 0).UTC()
			if published.Before(cutoff) || published.After(now.Add(24*time.Hour)) {
				continue
			}
			showTitle, season, episode, ok := parseTorrentEpisodeTitle(item.Name)
			if !ok {
				continue
			}
			magnet := magnetFromHash(item.Hash, item.Name)
			if magnet == "" {
				continue
			}
			formatted := published.Format(time.RFC3339)
			torrent := enrichMovieTorrent(movieTorrent{
				Name:      boundedSearchValue(item.Name, 160),
				Magnet:    magnet,
				Provider:  "TheRARBG",
				Size:      max(int64(item.Size), 0),
				Seeders:   max(item.Seeders, 0),
				Leechers:  max(item.Leechers, 0),
				Published: formatted,
			}, item.Tags...)

			if imdb := canonicalCatalogIMDb(optionalString(item.IMDB)); imdb != "" {
				key := imdb + ":" + strconv.Itoa(season) + ":" + strconv.Itoa(episode)
				entry := byEpisodeKey[key]
				if entry == nil {
					entry = &movieRelease{
						ID:        imdb,
						Kind:      "series",
						Name:      boundedSearchValue(showTitle, 300),
						Season:    season,
						Episode:   episode,
						Published: formatted,
						Sources:   []string{"TheRARBG"},
					}
					byEpisodeKey[key] = entry
				}
				entry.Variants++
				if formatted > entry.Published {
					entry.Published = formatted
				}
				entry.Torrents = append(entry.Torrents, torrent)
				continue
			}

			uKey := normalizeMovieTitle(showTitle) + ":" + strconv.Itoa(season) + ":" + strconv.Itoa(episode)
			ep := unresolved[uKey]
			if ep == nil {
				ep = &unresolvedEp{showTitle: showTitle, season: season, episode: episode, published: formatted}
				unresolved[uKey] = ep
			}
			if formatted > ep.published {
				ep.published = formatted
			}
			ep.torrents = append(ep.torrents, torrent)
		}
		if len(items) < 40 {
			break
		}
	}

	if len(unresolved) > 0 {
		resolvedShows := s.batchResolveSeriesTitles(ctx, func() []string {
			titles := make([]string, 0, len(unresolved))
			for _, ep := range unresolved {
				titles = append(titles, ep.showTitle)
			}
			return titles
		}())
		for _, ep := range unresolved {
			meta, ok := resolvedShows[normalizeMovieTitle(ep.showTitle)]
			if !ok {
				continue
			}
			key := meta.id + ":" + strconv.Itoa(ep.season) + ":" + strconv.Itoa(ep.episode)
			entry := byEpisodeKey[key]
			if entry == nil {
				entry = &movieRelease{
					ID:        meta.id,
					Kind:      "series",
					Name:      meta.name,
					Season:    ep.season,
					Episode:   ep.episode,
					Published: ep.published,
					Sources:   []string{"TheRARBG"},
				}
				byEpisodeKey[key] = entry
			}
			entry.Variants += len(ep.torrents)
			if ep.published > entry.Published {
				entry.Published = ep.published
			}
			entry.Torrents = append(entry.Torrents, ep.torrents...)
		}
	}

	out := make([]movieRelease, 0, len(byEpisodeKey))
	for _, entry := range byEpisodeKey {
		entry.Torrents = rankedMovieTorrents(entry.Torrents, 8)
		out = append(out, *entry)
	}
	return out, nil
}

func (s *Server) loadRecentKnabenSeries(ctx context.Context, now time.Time) ([]movieRelease, error) {
	cutoff := now.UTC().AddDate(0, -12, 0)
	type knabenEpCandidate struct {
		showTitle string
		season    int
		episode   int
		published string
		torrents  []movieTorrent
	}
	candidates := make(map[string]*knabenEpCandidate)
	tvCategories := []int{2000000, 2001000, 2002000, 2003000, 2004000, 2005000, 2007000, 2008000}

	for page := 0; page < knabenTVFeedPages; page++ {
		hits, err := s.fetchRecentKnabenCategoryHits(ctx, "S0", tvCategories, page*100)
		if err != nil {
			break
		}
		for _, hit := range hits {
			showTitle, season, episode, ok := parseTorrentEpisodeTitle(hit.Title)
			published := parseMovieTime(hit.Date)
			if !ok || published.IsZero() || published.Before(cutoff) || published.After(now.Add(24*time.Hour)) {
				continue
			}
			magnet := validMagnet(optionalString(hit.MagnetURL))
			torrentURL := ""
			if magnet == "" {
				torrentURL = validHTTPSource(optionalString(hit.Link))
			}
			if magnet == "" && torrentURL == "" {
				magnet = magnetFromHash(optionalString(hit.Hash), hit.Title)
			}
			if magnet == "" && torrentURL == "" {
				continue
			}
			formatted := published.Format(time.RFC3339)
			key := normalizeMovieTitle(showTitle) + ":" + strconv.Itoa(season) + ":" + strconv.Itoa(episode)
			cand := candidates[key]
			if cand == nil {
				cand = &knabenEpCandidate{showTitle: showTitle, season: season, episode: episode, published: formatted}
				candidates[key] = cand
			}
			if formatted > cand.published {
				cand.published = formatted
			}
			cand.torrents = append(cand.torrents, enrichMovieTorrent(movieTorrent{
				Name:      boundedSearchValue(hit.Title, 160),
				Magnet:    magnet,
				Torrent:   torrentURL,
				Provider:  "Knaben",
				Size:      max(hit.Bytes, 0),
				Seeders:   max(hit.Seeders, 0),
				Leechers:  max(hit.Peers, 0),
				Published: formatted,
			}))
		}
		if len(hits) < 100 {
			break
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	titles := make([]string, 0, len(candidates))
	for _, cand := range candidates {
		titles = append(titles, cand.showTitle)
	}
	resolvedShows := s.batchResolveSeriesTitles(ctx, titles)

	byEpisodeKey := make(map[string]*movieRelease)
	for _, cand := range candidates {
		meta, ok := resolvedShows[normalizeMovieTitle(cand.showTitle)]
		if !ok {
			continue
		}
		epKey := meta.id + ":" + strconv.Itoa(cand.season) + ":" + strconv.Itoa(cand.episode)
		entry := byEpisodeKey[epKey]
		if entry == nil {
			entry = &movieRelease{
				ID:        meta.id,
				Kind:      "series",
				Name:      meta.name,
				Season:    cand.season,
				Episode:   cand.episode,
				Published: cand.published,
				Sources:   []string{"Knaben"},
			}
			byEpisodeKey[epKey] = entry
		}
		entry.Variants += len(cand.torrents)
		if cand.published > entry.Published {
			entry.Published = cand.published
		}
		entry.Torrents = append(entry.Torrents, cand.torrents...)
	}

	out := make([]movieRelease, 0, len(byEpisodeKey))
	for _, entry := range byEpisodeKey {
		entry.Torrents = rankedMovieTorrents(entry.Torrents, 8)
		out = append(out, *entry)
	}
	return out, nil
}

func (s *Server) fetchRecentKnabenCategoryHits(ctx context.Context, query string, categories []int, offset int) ([]knabenMovieHit, error) {
	body, err := json.Marshal(struct {
		SearchType     string `json:"search_type"`
		SearchField    string `json:"search_field"`
		Query          string `json:"query"`
		OrderBy        string `json:"order_by"`
		OrderDirection string `json:"order_direction"`
		From           int    `json:"from"`
		Size           int    `json:"size"`
		HideUnsafe     bool   `json:"hide_unsafe"`
		HideXXX        bool   `json:"hide_xxx"`
		Categories     []int  `json:"categories"`
	}{
		SearchType: "100%", SearchField: "title", Query: query,
		OrderBy: "date", OrderDirection: "desc", From: offset, Size: 100, HideUnsafe: true, HideXXX: true,
		Categories: categories,
	})
	if err != nil {
		return nil, err
	}
	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, knabenAPI, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", providerUserAgent)
	response, err := providerHTTPClient(s.remote, "api.knaben.org").Do(request)
	if err != nil {
		return nil, errors.New("Knaben catalog request failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("Knaben catalog request was rejected")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxSearchResponseBytes+1))
	if err != nil || len(data) > maxSearchResponseBytes {
		return nil, errors.New("invalid Knaben catalog response size")
	}
	var payload struct {
		Hits []knabenMovieHit `json:"hits"`
	}
	if json.Unmarshal(data, &payload) != nil || payload.Hits == nil {
		return nil, errors.New("invalid Knaben catalog response")
	}
	return payload.Hits, nil
}

type resolvedSeriesIdentity struct {
	id   string
	name string
}

func (s *Server) batchResolveSeriesTitles(ctx context.Context, rawTitles []string) map[string]resolvedSeriesIdentity {
	uniqueTitles := make([]string, 0, min(len(rawTitles), maxTVTitleResolve))
	seen := make(map[string]struct{})
	for _, raw := range rawTitles {
		norm := normalizeMovieTitle(raw)
		if len([]rune(norm)) < 2 {
			continue
		}
		if _, exists := seen[norm]; exists {
			continue
		}
		seen[norm] = struct{}{}
		uniqueTitles = append(uniqueTitles, raw)
		if len(uniqueTitles) >= maxTVTitleResolve {
			break
		}
	}

	resolved := make(map[string]resolvedSeriesIdentity, len(uniqueTitles))
	var mu sync.Mutex
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for _, title := range uniqueTitles {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			id, name, ok := s.resolveSeriesTitleToIMDb(ctx, title)
			if ok {
				mu.Lock()
				resolved[normalizeMovieTitle(title)] = resolvedSeriesIdentity{id: id, name: name}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return resolved
}
