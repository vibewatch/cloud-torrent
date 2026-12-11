package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type watchlistItem struct {
	ID               string   `json:"id"`
	CatalogID        string   `json:"catalogId"`
	Kind             string   `json:"kind"`
	Name             string   `json:"name"`
	Year             int      `json:"year,omitempty"`
	Poster           string   `json:"poster,omitempty"`
	MinQuality       string   `json:"minQuality"`
	PreferChineseSub bool     `json:"preferChineseSub"`
	ExcludeCam       bool     `json:"excludeCam"`
	AutoDownload     bool     `json:"autoDownload"`
	StartSeason      int      `json:"startSeason,omitempty"`
	StartEpisode     int      `json:"startEpisode,omitempty"`
	BestQualityGrab  string   `json:"bestQualityGrab,omitempty"`
	BestHasChsGrab   bool     `json:"bestHasChsGrab,omitempty"`
	GrabbedEpisodes  []string `json:"grabbedEpisodes,omitempty"`
	LastGrabbedName  string   `json:"lastGrabbedName,omitempty"`
	LastGrabbedAt    string   `json:"lastGrabbedAt,omitempty"`
	CreatedAt        string   `json:"createdAt"`
	UpdatedAt        string   `json:"updatedAt"`
}

func (s *Server) watchlistStatePath() string {
	if s.ConfigPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.ConfigPath), "state", "watchlist.json")
}

func (s *Server) ensureWatchlistLoadedLocked() {
	if s.watchlistLoaded {
		return
	}
	s.watchlistLoaded = true
	s.watchlist = make(map[string]watchlistItem)
	path := s.watchlistStatePath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("Load watchlist state: %v", err)
		}
		return
	}
	var saved struct {
		Items []watchlistItem `json:"items"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		log.Printf("Decode watchlist state: %v", err)
		return
	}
	for _, item := range saved.Items {
		if item.ID != "" && (item.Kind == "movie" || item.Kind == "series") && item.CatalogID != "" {
			s.watchlist[item.ID] = item
		}
	}
}

func (s *Server) saveWatchlistLocked() error {
	path := s.watchlistStatePath()
	if path == "" {
		return nil
	}
	items := s.sortedWatchlistLocked()
	data, err := json.MarshalIndent(struct {
		Version int             `json:"version"`
		Items   []watchlistItem `json:"items"`
	}{
		Version: 1,
		Items:   items,
	}, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicStateFile(path, data)
}

func (s *Server) sortedWatchlistLocked() []watchlistItem {
	items := make([]watchlistItem, 0, len(s.watchlist))
	for _, item := range s.watchlist {
		items = append(items, item)
	}
	slices.SortStableFunc(items, func(a, b watchlistItem) int {
		if a.UpdatedAt != b.UpdatedAt {
			return cmp.Compare(b.UpdatedAt, a.UpdatedAt)
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return items
}

func normalizeWatchlistQuality(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "2160p", "4k", "uhd":
		return "2160p"
	case "720p":
		return "720p"
	case "any":
		return "any"
	case "1080p", "":
		return "1080p"
	default:
		return ""
	}
}

func canonicalWatchlistCatalogID(rawID, kind string) (baseID string, season int, episode int) {
	rawID = strings.TrimSpace(rawID)
	if kind == "series" {
		parts := strings.Split(rawID, ":")
		base := canonicalCatalogIMDb(parts[0])
		if base == "" && isDoubanCatalogID(parts[0]) {
			base = parts[0]
		}
		if len(parts) == 3 {
			fmt.Sscanf(parts[1], "%d", &season)
			fmt.Sscanf(parts[2], "%d", &episode)
		}
		return base, max(season, 0), max(episode, 0)
	}
	if imdb := canonicalCatalogIMDb(rawID); imdb != "" {
		return imdb, 0, 0
	}
	return rawID, 0, 0
}

func (s *Server) serveWatchlist(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.watchlistMu.Lock()
		s.ensureWatchlistLoadedLocked()
		items := s.sortedWatchlistLocked()
		s.watchlistMu.Unlock()
		writeJSON(w, struct {
			Items []watchlistItem `json:"items"`
		}{Items: items})

	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		defer r.Body.Close()
		var req struct {
			CatalogID        string `json:"catalogId"`
			Kind             string `json:"kind"`
			Name             string `json:"name"`
			Year             int    `json:"year"`
			Poster           string `json:"poster"`
			MinQuality       string `json:"minQuality"`
			PreferChineseSub *bool  `json:"preferChineseSub"`
			ExcludeCam       *bool  `json:"excludeCam"`
			AutoDownload     *bool  `json:"autoDownload"`
			StartSeason      *int   `json:"startSeason"`
			StartEpisode     *int   `json:"startEpisode"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
			http.Error(w, "Invalid watchlist request", http.StatusBadRequest)
			return
		}
		if req.Kind != "movie" && req.Kind != "series" {
			http.Error(w, "kind must be movie or series", http.StatusBadRequest)
			return
		}
		minQual := normalizeWatchlistQuality(req.MinQuality)
		if minQual == "" {
			http.Error(w, "minQuality must be any, 720p, 1080p, or 2160p", http.StatusBadRequest)
			return
		}
		baseID, startSeason, startEp := canonicalWatchlistCatalogID(req.CatalogID, req.Kind)
		if req.StartSeason != nil && *req.StartSeason >= 0 {
			startSeason = *req.StartSeason
		}
		if req.StartEpisode != nil && *req.StartEpisode >= 0 {
			startEp = *req.StartEpisode
		}
		if baseID == "" {
			http.Error(w, "catalogId is required", http.StatusBadRequest)
			return
		}

		// Populate metadata from catalog if omitted.
		if release, ok := s.lookupCatalogWatchTarget(req.CatalogID, baseID, req.Kind); ok {
			if req.Name == "" {
				req.Name = release.Name
			}
			if req.Year == 0 {
				req.Year = release.Year
			}
			if req.Poster == "" {
				req.Poster = release.Poster
			}
			if req.Kind == "series" && startSeason == 0 && startEp == 0 {
				startSeason, startEp = release.Season, release.Episode
			}
		}
		if strings.TrimSpace(req.Name) == "" {
			http.Error(w, "name is required", http.StatusBadRequest)
			return
		}

		now := time.Now().UTC().Format(time.RFC3339)
		id := req.Kind + ":" + baseID
		preferChs := true
		if req.PreferChineseSub != nil {
			preferChs = *req.PreferChineseSub
		}
		excludeCam := true
		if req.ExcludeCam != nil {
			excludeCam = *req.ExcludeCam
		}
		autoDownload := true
		if req.AutoDownload != nil {
			autoDownload = *req.AutoDownload
		}

		s.watchlistMu.Lock()
		s.ensureWatchlistLoadedLocked()
		existing, exists := s.watchlist[id]
		item := watchlistItem{
			ID:               id,
			CatalogID:        baseID,
			Kind:             req.Kind,
			Name:             boundedSearchValue(req.Name, 300),
			Year:             req.Year,
			Poster:           boundedSearchValue(req.Poster, 400),
			MinQuality:       minQual,
			PreferChineseSub: preferChs,
			ExcludeCam:       excludeCam,
			AutoDownload:     autoDownload,
			StartSeason:      startSeason,
			StartEpisode:     startEp,
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		if exists {
			item.CreatedAt = existing.CreatedAt
			item.BestQualityGrab = existing.BestQualityGrab
			item.BestHasChsGrab = existing.BestHasChsGrab
			item.GrabbedEpisodes = existing.GrabbedEpisodes
			item.LastGrabbedName = existing.LastGrabbedName
			item.LastGrabbedAt = existing.LastGrabbedAt
			if item.StartSeason == 0 && item.StartEpisode == 0 {
				item.StartSeason = existing.StartSeason
				item.StartEpisode = existing.StartEpisode
			}
		}
		s.watchlist[id] = item
		if err := s.saveWatchlistLocked(); err != nil {
			if exists {
				s.watchlist[id] = existing
			} else {
				delete(s.watchlist, id)
			}
			s.watchlistMu.Unlock()
			http.Error(w, "Unable to persist watchlist", http.StatusInternalServerError)
			return
		}
		s.watchlistMu.Unlock()

		// Evaluate immediately against the current catalog so matching releases start right away.
		if item.AutoDownload {
			s.evaluateWatchlist(r.Context())
			s.watchlistMu.Lock()
			if updated, ok := s.watchlist[id]; ok {
				item = updated
			}
			s.watchlistMu.Unlock()
		}
		writeJSON(w, item)

	case http.MethodDelete:
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			kind := strings.TrimSpace(r.URL.Query().Get("kind"))
			catalogID := strings.TrimSpace(r.URL.Query().Get("catalogId"))
			baseID, _, _ := canonicalWatchlistCatalogID(catalogID, kind)
			if kind != "" && baseID != "" {
				id = kind + ":" + baseID
			}
		}
		if id == "" {
			http.Error(w, "Specify id or kind+catalogId", http.StatusBadRequest)
			return
		}
		s.watchlistMu.Lock()
		s.ensureWatchlistLoadedLocked()
		existing, exists := s.watchlist[id]
		if !exists {
			s.watchlistMu.Unlock()
			http.NotFound(w, r)
			return
		}
		delete(s.watchlist, id)
		if err := s.saveWatchlistLocked(); err != nil {
			s.watchlist[id] = existing
			s.watchlistMu.Unlock()
			http.Error(w, "Unable to persist watchlist", http.StatusInternalServerError)
			return
		}
		s.watchlistMu.Unlock()
		w.WriteHeader(http.StatusNoContent)

	default:
		methodError(w, "GET, POST, DELETE")
	}
}

func (s *Server) lookupCatalogWatchTarget(exactID, baseID, kind string) (movieRelease, bool) {
	s.moviesMu.Lock()
	defer s.moviesMu.Unlock()
	if kind == "series" {
		for _, item := range s.series {
			if item.ID == exactID {
				return item, true
			}
		}
		for _, item := range s.series {
			imdb, _, _ := strings.Cut(item.ID, ":")
			if imdb == baseID {
				return item, true
			}
		}
		return movieRelease{}, false
	}
	for _, item := range s.movies {
		if item.ID == exactID || item.ID == baseID {
			return item, true
		}
	}
	return movieRelease{}, false
}

func hasChineseSubLabel(subLabel string) bool {
	return subLabel == "简繁中字" || subLabel == "中字"
}

func selectBestWatchlistTorrent(torrents []movieTorrent, rule watchlistItem) (movieTorrent, bool) {
	minRank := releaseQualityRank(rule.MinQuality)
	var eligible []movieTorrent
	for _, raw := range torrents {
		t := enrichMovieTorrent(raw)
		isDirectHTTP := t.Magnet == "" && t.ED2K == "" && strings.TrimSpace(t.Torrent) != ""
		if t.Seeders <= 0 && !isDirectHTTP {
			continue
		}
		if rule.ExcludeCam && t.Cam {
			continue
		}
		if releaseQualityRank(t.Quality) < minRank {
			continue
		}
		eligible = append(eligible, t)
	}
	if len(eligible) == 0 {
		return movieTorrent{}, false
	}
	slices.SortStableFunc(eligible, func(a, b movieTorrent) int {
		if rule.PreferChineseSub {
			aChs := hasChineseSubLabel(a.Subtitles)
			bChs := hasChineseSubLabel(b.Subtitles)
			if aChs != bChs {
				if aChs {
					return -1
				}
				return 1
			}
		}
		if ar, br := releaseQualityRank(a.Quality), releaseQualityRank(b.Quality); ar != br {
			return cmp.Compare(br, ar)
		}
		sa, sb := movieTorrentScore(a, true), movieTorrentScore(b, true)
		if sa != sb {
			return cmp.Compare(sb, sa)
		}
		return cmp.Compare(b.Seeders, a.Seeders)
	})
	return eligible[0], true
}

func isWatchlistMovieUpgrade(candidate movieTorrent, current watchlistItem) bool {
	if current.BestQualityGrab == "" {
		return true
	}
	candRank := releaseQualityRank(candidate.Quality)
	bestRank := releaseQualityRank(current.BestQualityGrab)
	if candRank > bestRank {
		return true
	}
	candChs := hasChineseSubLabel(candidate.Subtitles)
	if current.PreferChineseSub && candChs && !current.BestHasChsGrab && candRank >= bestRank {
		return true
	}
	return false
}

func (s *Server) evaluateWatchlist(ctx context.Context) {
	if s.engine == nil {
		return
	}
	s.watchlistMu.Lock()
	s.ensureWatchlistLoadedLocked()
	if len(s.watchlist) == 0 {
		s.watchlistMu.Unlock()
		return
	}
	rules := s.sortedWatchlistLocked()
	s.watchlistMu.Unlock()

	zhNames := s.snapshotChineseNames()
	s.moviesMu.Lock()
	moviesSnap := append([]movieRelease(nil), s.movies...)
	seriesSnap := append([]movieRelease(nil), s.series...)
	s.moviesMu.Unlock()

	changed := false
	nowStr := time.Now().UTC().Format(time.RFC3339)

	for _, rule := range rules {
		if !rule.AutoDownload || ctx.Err() != nil {
			continue
		}
		if rule.Kind == "movie" {
			var matched *movieRelease
			for i := range moviesSnap {
				if moviesSnap[i].ID == rule.CatalogID {
					matched = &moviesSnap[i]
					break
				}
			}
			if matched == nil && (isDoubanCatalogID(rule.CatalogID) || isIMDbCatalogID(rule.CatalogID)) {
				ruleTitles := normalizedAliasTitles(rule.Name, zhNames[rule.CatalogID])
				for i := range moviesSnap {
					if !oppositeCatalogProvider(moviesSnap[i].ID, rule.CatalogID) {
						continue
					}
					candTitles, candYear := releaseTitlesAndYear(moviesSnap[i], nil, 0, zhNames)
					if !aliasYearsCompatible(rule.Year, candYear, true) {
						continue
					}
					if slices.ContainsFunc(ruleTitles, func(t string) bool { return slices.Contains(candTitles, t) }) {
						if matched != nil {
							matched = nil
							break
						}
						matched = &moviesSnap[i]
					}
				}
			}
			if matched == nil {
				continue
			}
			best, ok := selectBestWatchlistTorrent(matched.Torrents, rule)
			if !ok || !isWatchlistMovieUpgrade(best, rule) {
				continue
			}
			anotherVersion := rule.BestQualityGrab != ""
			if err := s.acquireWatchlistRelease(ctx, *matched, best, anotherVersion); err != nil {
				var dup *titleExistsError
				if !errors.As(err, &dup) {
					continue
				}
			}
			s.watchlistMu.Lock()
			if live, exists := s.watchlist[rule.ID]; exists {
				live.BestQualityGrab = best.Quality
				live.BestHasChsGrab = live.BestHasChsGrab || hasChineseSubLabel(best.Subtitles)
				live.LastGrabbedName = boundedSearchValue(best.Name, 160)
				live.LastGrabbedAt = nowStr
				live.UpdatedAt = nowStr
				s.watchlist[rule.ID] = live
				changed = true
			}
			s.watchlistMu.Unlock()
			s.notifyWatchlistMatch("watchlist_match", rule.Name, best.Name)
			continue
		}

		if rule.Kind == "series" {
			targetBaseID := rule.CatalogID
			hasExact := false
			for i := range seriesSnap {
				if catalogBaseID(seriesSnap[i].ID) == targetBaseID {
					hasExact = true
					break
				}
			}
			if !hasExact && (isDoubanCatalogID(rule.CatalogID) || isIMDbCatalogID(rule.CatalogID)) {
				ruleTitles := normalizedAliasTitles(rule.Name, zhNames[rule.CatalogID])
				matchedBases := make(map[string]struct{})
				for i := range seriesSnap {
					candBase := catalogBaseID(seriesSnap[i].ID)
					if !oppositeCatalogProvider(candBase, rule.CatalogID) {
						continue
					}
					candTitles, candYear := releaseTitlesAndYear(seriesSnap[i], nil, 0, zhNames)
					if !aliasYearsCompatible(rule.Year, candYear, true) {
						continue
					}
					if slices.ContainsFunc(ruleTitles, func(t string) bool { return slices.Contains(candTitles, t) }) {
						matchedBases[candBase] = struct{}{}
					}
				}
				if len(matchedBases) == 1 {
					for b := range matchedBases {
						targetBaseID = b
					}
				}
			}
			for i := range seriesSnap {
				ep := seriesSnap[i]
				imdb, _, _ := strings.Cut(ep.ID, ":")
				if imdb != targetBaseID {
					continue
				}
				if rule.StartSeason > 0 || rule.StartEpisode > 0 {
					if ep.Season < rule.StartSeason || (ep.Season == rule.StartSeason && ep.Episode < rule.StartEpisode) {
						continue
					}
				}
				epCode := fmt.Sprintf("S%02dE%02d", ep.Season, ep.Episode)
				if slices.Contains(rule.GrabbedEpisodes, epCode) {
					continue
				}
				best, ok := selectBestWatchlistTorrent(ep.Torrents, rule)
				if !ok {
					continue
				}
				if err := s.acquireWatchlistRelease(ctx, ep, best, false); err != nil {
					var dup *titleExistsError
					if !errors.As(err, &dup) {
						continue
					}
				}
				rule.GrabbedEpisodes = append(rule.GrabbedEpisodes, epCode)
				s.watchlistMu.Lock()
				if live, exists := s.watchlist[rule.ID]; exists {
					if !slices.Contains(live.GrabbedEpisodes, epCode) {
						live.GrabbedEpisodes = append(live.GrabbedEpisodes, epCode)
					}
					live.LastGrabbedName = boundedSearchValue(ep.Name+" "+epCode+" · "+best.Name, 160)
					live.LastGrabbedAt = nowStr
					live.UpdatedAt = nowStr
					s.watchlist[rule.ID] = live
					changed = true
				}
				s.watchlistMu.Unlock()
				s.notifyWatchlistMatch("watchlist_match", ep.Name+" "+epCode, best.Name)
			}
		}
	}

	if changed {
		s.watchlistMu.Lock()
		if err := s.saveWatchlistLocked(); err != nil {
			log.Printf("Save watchlist state after evaluation: %v", err)
		}
		s.watchlistMu.Unlock()
	}
}

func (s *Server) acquireWatchlistRelease(ctx context.Context, release movieRelease, chosen movieTorrent, anotherVersion bool) error {
	enriched := s.enrichCatalogDownloadTrackers([]movieTorrent{chosen})
	if len(enriched) > 0 {
		chosen = enriched[0]
	}
	source := strings.TrimSpace(chosen.Magnet)
	if source == "" {
		source = strings.TrimSpace(chosen.ED2K)
	}
	if source == "" {
		source = strings.TrimSpace(chosen.Torrent)
	}
	if source == "" {
		return errors.New("empty torrent source")
	}

	infoHash, _, addFn, err := s.prepareAcquisitionSource(ctx, source, false)
	if err != nil {
		return err
	}

	acquisition := mediaAcquisition{
		ID:           stableMediaItemID(infoHash, release.Kind+"\x00"+release.ID),
		InfoHash:     strings.ToLower(infoHash),
		Source:       source,
		Catalog:      release,
		PosterURL:    release.posterURL,
		CreatedAt:    time.Now().UTC(),
		ContentState: "acquiring",
	}
	acquisition.Catalog.Torrents = nil
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.mediaLibrary != nil {
		return s.mediaLibrary.recordAcquisition(acquisition, anotherVersion, addFn)
	}
	return addFn()
}
