package server

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	catalogDownloadsCacheTTL   = 10 * time.Minute
	catalogDownloadsCacheMax   = 256
	catalogDownloadsLiveBudget = 3500 * time.Millisecond
	catalogDownloadsLimit      = 10
)

type catalogDownloadsCacheEntry struct {
	downloads []movieTorrent
	expires   time.Time
}

type catalogDownloadsFlight struct {
	done      chan struct{}
	downloads []movieTorrent
}

func (s *Server) resolveLiveCatalogDownloads(ctx context.Context, release movieRelease) []movieTorrent {
	base := append([]movieTorrent(nil), release.Torrents...)
	if !s.multiSourceCatalog {
		return s.finalizeCatalogDownloads(base)
	}

	cacheKey := release.Kind + ":" + release.ID
	now := time.Now()

	s.catalogDownloadsMu.Lock()
	if s.catalogDownloadsCache == nil {
		s.catalogDownloadsCache = make(map[string]catalogDownloadsCacheEntry)
	}
	if s.catalogDownloadsFlights == nil {
		s.catalogDownloadsFlights = make(map[string]*catalogDownloadsFlight)
	}
	if cached, ok := s.catalogDownloadsCache[cacheKey]; ok && now.Before(cached.expires) {
		merged := rankedMovieTorrents(append(base, cached.downloads...), catalogDownloadsLimit)
		s.catalogDownloadsMu.Unlock()
		return s.finalizeCatalogDownloads(merged)
	}
	if flight, ok := s.catalogDownloadsFlights[cacheKey]; ok {
		s.catalogDownloadsMu.Unlock()
		select {
		case <-flight.done:
			return s.finalizeCatalogDownloads(rankedMovieTorrents(append(base, flight.downloads...), catalogDownloadsLimit))
		case <-ctx.Done():
			return s.finalizeCatalogDownloads(base)
		}
	}
	flight := &catalogDownloadsFlight{done: make(chan struct{})}
	s.catalogDownloadsFlights[cacheKey] = flight
	s.catalogDownloadsMu.Unlock()

	var supplement []movieTorrent
	completed := false
	defer func() {
		s.catalogDownloadsMu.Lock()
		if completed {
			if len(s.catalogDownloadsCache) >= catalogDownloadsCacheMax {
				for k, v := range s.catalogDownloadsCache {
					if now.After(v.expires) {
						delete(s.catalogDownloadsCache, k)
					}
				}
				if len(s.catalogDownloadsCache) >= catalogDownloadsCacheMax {
					clear(s.catalogDownloadsCache)
				}
			}
			s.catalogDownloadsCache[cacheKey] = catalogDownloadsCacheEntry{
				downloads: supplement,
				expires:   time.Now().Add(catalogDownloadsCacheTTL),
			}
			flight.downloads = supplement
		}
		if s.catalogDownloadsFlights[cacheKey] == flight {
			delete(s.catalogDownloadsFlights, cacheKey)
		}
		close(flight.done)
		s.catalogDownloadsMu.Unlock()
	}()

	liveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), catalogDownloadsLiveBudget)
	supplement = s.fetchLiveReleaseSupplements(liveCtx, release)
	cancel()
	completed = true

	return s.finalizeCatalogDownloads(rankedMovieTorrents(append(base, supplement...), catalogDownloadsLimit))
}

func (s *Server) finalizeCatalogDownloads(items []movieTorrent) []movieTorrent {
	ranked := rankedMovieTorrents(items, catalogDownloadsLimit)
	if len(ranked) == 0 {
		return []movieTorrent{}
	}
	hasSeeded := slices.ContainsFunc(ranked, func(t movieTorrent) bool {
		return t.Seeders > 0
	})
	if hasSeeded {
		filtered := make([]movieTorrent, 0, len(ranked))
		for _, item := range ranked {
			isDirectHTTP := item.Magnet == "" && item.ED2K == "" && strings.TrimSpace(item.Torrent) != ""
			if item.Seeders > 0 || isDirectHTTP {
				filtered = append(filtered, item)
			}
		}
		if len(filtered) > 0 {
			ranked = filtered
		}
	}
	if len(ranked) > 8 {
		ranked = ranked[:8]
	}
	return s.enrichCatalogDownloadTrackers(ranked)
}

func (s *Server) selectCatalogSupplementProviders(release movieRelease) []searchProvider {
	isAnime := slices.ContainsFunc(release.Genres, func(g string) bool {
		lower := strings.ToLower(g)
		return strings.Contains(lower, "animation") || strings.Contains(lower, "anime")
	})

	categoryID := 2000
	if release.Kind == "series" {
		categoryID = 5000
	}

	preferred := []string{"therarbg", "knaben", "rutor", "bitsearch", "52bt", "ed2k", "kad", "torrentscsv"}
	if isAsianRelease(release) {
		preferred = []string{"torrentscsv", "ed2k", "kad", "52bt", "knaben", "bitsearch", "therarbg"}
	}
	for _, custom := range s.enabledCustomIndexers() {
		preferred = append([]string{custom.providerID()}, preferred...)
	}
	if !isAsianRelease(release) {
		if release.Kind == "series" {
			preferred = append([]string{"eztv"}, preferred...)
		} else {
			preferred = append([]string{"yts"}, preferred...)
		}
	}
	if isAnime {
		preferred = append([]string{"nyaa", "animetosho", "subsplease", "mikan"}, preferred...)
	}

	type candidate struct {
		spec   searchProvider
		weight float64
	}
	var pool, fallbackPool []candidate
	seen := make(map[string]struct{})
	for _, id := range preferred {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		spec, ok := s.lookupSearchProviderSpec(id)
		if !ok {
			continue
		}
		if spec.id == "kad" {
			kadNode := s.engine.KADNode()
			if kadNode == nil || kadNode.Stats().Contacts == 0 {
				continue
			}
		}
		status, _, _, effective := s.providerStatusAndWeight(spec.id, []int{categoryID})
		if strings.HasPrefix(spec.id, "custom-") {
			effective *= 1.65
		}
		if isAsianRelease(release) {
			switch spec.id {
			case "torrentscsv", "ed2k", "kad":
				effective *= 1.6
			case "52bt":
				effective *= 1.4
			}
		}
		if status == "unavailable" || status == "down" {
			fallbackPool = append(fallbackPool, candidate{spec: spec, weight: effective})
			continue
		}
		pool = append(pool, candidate{spec: spec, weight: effective})
	}
	if len(pool) == 0 {
		pool = fallbackPool
	}
	slices.SortStableFunc(pool, func(a, b candidate) int {
		return cmp.Compare(b.weight, a.weight)
	})
	limit := min(len(pool), 5)
	selected := make([]searchProvider, limit)
	for i := range limit {
		selected[i] = pool[i].spec
	}
	return selected
}

func (s *Server) lookupSearchProviderSpec(id string) (searchProvider, bool) {
	for _, spec := range s.searchProviders() {
		if spec.id == id {
			return spec, true
		}
	}
	return searchProvider{}, false
}

func (s *Server) fetchLiveReleaseSupplements(ctx context.Context, release movieRelease) []movieTorrent {
	providers := s.selectCatalogSupplementProviders(release)
	if len(providers) == 0 {
		return nil
	}

	imdb, _, _ := strings.Cut(release.ID, ":")
	imdb = canonicalCatalogIMDb(imdb)

	categoryID := 2000
	if release.Kind == "series" {
		categoryID = 5000
	}
	searchCtx := context.WithValue(ctx, searchCategoriesContextKey{}, []int{categoryID})

	query := strings.TrimSpace(release.SearchQuery)
	if query == "" {
		if release.Kind == "series" && (release.Season > 0 || release.Episode > 0) {
			query = strings.TrimSpace(release.Name + " S" + fmtEpisodeNumber(release.Season) + "E" + fmtEpisodeNumber(release.Episode))
		} else if release.Year > 0 {
			query = strings.TrimSpace(release.Name + " " + strconv.Itoa(release.Year))
		} else {
			query = strings.TrimSpace(release.Name)
		}
	}
	if len([]rune(query)) < 2 {
		return nil
	}

	var mu sync.Mutex
	var collected []movieTorrent
	var wg sync.WaitGroup

	for _, spec := range providers {
		wg.Go(func() {
			q, ok := selectCatalogQueryForProvider(spec.id, release, imdb, query)
			if !ok {
				return
			}
			results, _, err := spec.search(searchCtx, q, 1)
			if err != nil || len(results) == 0 {
				return
			}
			var matched []movieTorrent
			for _, res := range results {
				if !matchesCatalogRelease(res, release, imdb) {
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
				magnet := validMagnet(res.Magnet)
				ed2kURI := validED2KLink(res.ED2K)
				if ed2kURI != "" && !isGenuineED2KVideoResult(res, release.Kind) {
					ed2kURI = ""
				}
				torrentURL := ""
				if magnet == "" && ed2kURI == "" {
					torrentURL = validHTTPSource(res.Torrent)
				}
				isDirectHTTP := magnet == "" && ed2kURI == "" && torrentURL != ""
				if seeders <= 0 && !isDirectHTTP {
					continue
				}
				if magnet == "" && ed2kURI == "" && torrentURL == "" {
					continue
				}
				matched = append(matched, enrichMovieTorrent(movieTorrent{
					Name:      boundedSearchValue(res.Name, 200),
					Magnet:    magnet,
					ED2K:      ed2kURI,
					Torrent:   torrentURL,
					Provider:  res.Provider,
					Size:      max(res.Size, 0),
					Seeders:   seeders,
					Leechers:  leechers,
					Published: res.Published,
				}))
			}
			if len(matched) > 0 {
				mu.Lock()
				collected = append(collected, matched...)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return collected
}

func matchesCatalogRelease(res searchResult, target movieRelease, targetIMDb string) bool {
	if target.Kind == "series" {
		showTitle, season, episode, ok := parseTorrentEpisodeTitle(res.Name)
		if !ok {
			if isAsianRelease(target) {
				if !matchesAsianDownloadName(res.Name, target.Name, target.OriginalName, target.Year, "series") {
					return false
				}
				aSeason, aEpisode, _, isEp := parseAsianEpisodeInfo(res.Name)
				if target.Episode == 0 {
					return true
				}
				return isEp && aSeason == target.Season && aEpisode == target.Episode
			}
			if target.Season == 0 && target.Episode == 0 {
				return normalizeMovieTitle(res.Name) == normalizeMovieTitle(target.Name)
			}
			return false
		}
		if target.Episode > 0 && (season != target.Season || episode != target.Episode) {
			return false
		}
		if targetIMDb != "" && strings.Contains(strings.ToLower(res.URL+" "+res.Name), targetIMDb) {
			return true
		}
		normShow := normalizeMovieTitle(showTitle)
		if normShow != "" {
			if normShow == normalizeMovieTitle(target.Name) {
				return true
			}
			if target.OriginalName != "" && normShow == normalizeMovieTitle(target.OriginalName) {
				return true
			}
		}
		if isAsianRelease(target) {
			return matchesAsianDownloadName(res.Name, target.Name, target.OriginalName, target.Year, "series")
		}
		return false
	}

	// Movie matching: must not be an episode and must match (title, year) or exact IMDb.
	if _, _, _, isEp := parseTorrentEpisodeTitle(res.Name); isEp {
		return false
	}
	if targetIMDb != "" && strings.Contains(strings.ToLower(res.URL+" "+res.Name), targetIMDb) {
		return true
	}
	if isAsianRelease(target) && matchesAsianDownloadName(res.Name, target.Name, target.OriginalName, target.Year, "movie") {
		return true
	}
	parsedTitle, parsedYear := parseTorrentMovieTitle(res.Name)
	if parsedTitle == "" || parsedYear != target.Year {
		return false
	}
	normParsed := normalizeMovieTitle(parsedTitle)
	if normParsed == normalizeMovieTitle(target.Name) {
		return true
	}
	return target.OriginalName != "" && normParsed == normalizeMovieTitle(target.OriginalName)
}
