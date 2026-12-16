package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const maxWatchHistoryEntries = 100

type watchHistoryItem struct {
	Key               string  `json:"key"`
	ItemID            string  `json:"itemId,omitempty"`
	Path              string  `json:"path,omitempty"`
	Title             string  `json:"title"`
	SeriesTitle       string  `json:"seriesTitle,omitempty"`
	Season            int     `json:"season,omitempty"`
	Episode           int     `json:"episode,omitempty"`
	Position          float64 `json:"position"`
	Duration          float64 `json:"duration,omitempty"`
	Completed         bool    `json:"completed,omitempty"`
	Favorite          bool    `json:"favorite,omitempty"`
	DismissedContinue bool    `json:"dismissedContinue,omitempty"`
	AudioTrack        *int    `json:"audioTrack,omitempty"`
	SubtitleKey       string  `json:"subtitleKey,omitempty"`
	UpdatedAt         int64   `json:"updatedAt"`
}

type watchHistoryFile struct {
	Version int                `json:"version"`
	Items   []watchHistoryItem `json:"items"`
}

func (s *Server) watchHistoryFilePath() string {
	return s.watchHistoryFilePathFor(defaultProfileID)
}

func (s *Server) watchHistoryFilePathFor(profileID string) string {
	dir := stateDirectory(s.ConfigPath)
	if dir == "" {
		return ""
	}
	if profileID == "" || profileID == defaultProfileID {
		return filepath.Join(dir, "watch-history.json")
	}
	return filepath.Join(dir, "watch-history-"+profileID+".json")
}

func (s *Server) ensureWatchHistoryLoadedLocked() {
	if s.watchHistoryLoaded {
		return
	}
	s.watchHistoryLoaded = true
	s.watchHistory = make(map[string]watchHistoryItem)
	filePath := s.watchHistoryFilePath()
	if filePath == "" {
		return
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return
	}
	var parsed watchHistoryFile
	if json.Unmarshal(data, &parsed) != nil {
		return
	}
	for _, item := range parsed.Items {
		if strings.TrimSpace(item.Key) != "" {
			s.watchHistory[item.Key] = item
		}
	}
}

func (s *Server) watchHistoryMapLocked(profileID string) map[string]watchHistoryItem {
	if profileID == "" || profileID == defaultProfileID {
		s.ensureWatchHistoryLoadedLocked()
		return s.watchHistory
	}
	if s.profileWatchHistories == nil {
		s.profileWatchHistories = make(map[string]map[string]watchHistoryItem)
	}
	if existing, ok := s.profileWatchHistories[profileID]; ok {
		return existing
	}
	m := make(map[string]watchHistoryItem)
	if fp := s.watchHistoryFilePathFor(profileID); fp != "" {
		if data, err := os.ReadFile(fp); err == nil {
			var parsed watchHistoryFile
			if json.Unmarshal(data, &parsed) == nil {
				for _, item := range parsed.Items {
					if strings.TrimSpace(item.Key) != "" {
						m[item.Key] = item
					}
				}
			}
		}
	}
	s.profileWatchHistories[profileID] = m
	return m
}

func (s *Server) saveWatchHistoryLocked() error {
	return s.saveWatchHistoryForLocked(defaultProfileID)
}

func (s *Server) saveWatchHistoryForLocked(profileID string) error {
	filePath := s.watchHistoryFilePathFor(profileID)
	if filePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(filePath), 0700); err != nil {
		return err
	}
	store := s.watchHistoryMapLocked(profileID)
	items := make([]watchHistoryItem, 0, len(store))
	for _, it := range store {
		items = append(items, it)
	}
	slices.SortFunc(items, func(a, b watchHistoryItem) int {
		return cmp.Compare(b.UpdatedAt, a.UpdatedAt)
	})
	if len(items) > maxWatchHistoryEntries {
		items = items[:maxWatchHistoryEntries]
	}
	data, err := json.MarshalIndent(watchHistoryFile{Version: 1, Items: items}, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicStateFile(filePath, data)
}

func (s *Server) snapshotWatchHistory(profileID string) map[string]watchHistoryItem {
	s.watchHistoryMu.Lock()
	defer s.watchHistoryMu.Unlock()
	src := s.watchHistoryMapLocked(profileID)
	out := make(map[string]watchHistoryItem, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (s *Server) listWatchHistory() []watchHistoryItem {
	return s.listWatchHistoryFor(defaultProfileID)
}

func (s *Server) listWatchHistoryFor(profileID string) []watchHistoryItem {
	s.watchHistoryMu.Lock()
	store := s.watchHistoryMapLocked(profileID)
	items := make([]watchHistoryItem, 0, len(store))
	for _, it := range store {
		items = append(items, it)
	}
	s.watchHistoryMu.Unlock()

	// Filter out media library items that no longer exist or are being deleted so stale cards never appear.
	filtered := make([]watchHistoryItem, 0, len(items))
	for _, it := range items {
		if it.ItemID != "" && s.mediaLibrary != nil {
			if item, exists := s.mediaLibrary.item(it.ItemID); !exists || item.DeleteState != "active" {
				continue
			}
		}
		filtered = append(filtered, it)
	}
	slices.SortFunc(filtered, func(a, b watchHistoryItem) int {
		return cmp.Compare(b.UpdatedAt, a.UpdatedAt)
	})
	return filtered
}

func (s *Server) removeWatchHistoryDeleted(itemIDs []string, deletedPaths []string) {
	if len(itemIDs) == 0 && len(deletedPaths) == 0 {
		return
	}
	s.watchHistoryMu.Lock()
	defer s.watchHistoryMu.Unlock()
	s.ensureWatchHistoryLoadedLocked()
	if len(s.watchHistory) == 0 {
		return
	}
	itemSet := make(map[string]struct{}, len(itemIDs))
	for _, id := range itemIDs {
		if id != "" {
			itemSet[id] = struct{}{}
		}
	}
	changed := false
	for k, it := range s.watchHistory {
		if it.ItemID != "" {
			if _, ok := itemSet[it.ItemID]; ok {
				delete(s.watchHistory, k)
				changed = true
				continue
			}
		}
		if it.Path != "" {
			for _, del := range deletedPaths {
				if del != "" && overlapsPath(it.Path, del) {
					delete(s.watchHistory, k)
					changed = true
					break
				}
			}
		}
	}
	if changed {
		if err := s.saveWatchHistoryLocked(); err != nil {
			log.Printf("Save watch history after deletion: %v", err)
		}
	}
}

func (s *Server) serveWatchHistory(w http.ResponseWriter, r *http.Request) {
	pid := profileIDFromRequest(r)
	switch r.Method {
	case http.MethodGet:
		writeJSONResponse(w, http.StatusOK, map[string]any{"items": s.listWatchHistoryFor(pid)})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
		defer r.Body.Close()
		var req struct {
			Key               string   `json:"key"`
			ItemID            string   `json:"itemId,omitempty"`
			Path              string   `json:"path,omitempty"`
			Title             string   `json:"title"`
			SeriesTitle       string   `json:"seriesTitle,omitempty"`
			Season            int      `json:"season,omitempty"`
			Episode           int      `json:"episode,omitempty"`
			Position          *float64 `json:"position,omitempty"`
			Duration          *float64 `json:"duration,omitempty"`
			Completed         *bool    `json:"completed,omitempty"`
			Favorite          *bool    `json:"favorite,omitempty"`
			DismissedContinue *bool    `json:"dismissedContinue,omitempty"`
			AudioTrack        *int     `json:"audioTrack,omitempty"`
			SubtitleKey       *string  `json:"subtitleKey,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid watch history payload", http.StatusBadRequest)
			return
		}
		key := strings.TrimSpace(req.Key)
		if key == "" {
			if req.ItemID != "" {
				key = "item:" + strings.TrimSpace(req.ItemID)
			} else if req.Path != "" {
				key = "path:" + strings.TrimSpace(req.Path)
			}
		}
		if key == "" || len(key) > 300 {
			http.Error(w, "Invalid watch history key or position", http.StatusBadRequest)
			return
		}
		if req.Position != nil && (math.IsNaN(*req.Position) || math.IsInf(*req.Position, 0) || *req.Position < 0) {
			http.Error(w, "Invalid watch history key or position", http.StatusBadRequest)
			return
		}

		s.watchHistoryMu.Lock()
		store := s.watchHistoryMapLocked(pid)
		prev := store[key]

		pos := prev.Position
		if req.Position != nil {
			pos = math.Round(*req.Position*10) / 10
		}
		duration := prev.Duration
		if req.Duration != nil {
			d := max(*req.Duration, 0)
			if !math.IsNaN(d) && !math.IsInf(d, 0) {
				duration = math.Round(d*10) / 10
			}
		}
		audioTrack := prev.AudioTrack
		if req.AudioTrack != nil && *req.AudioTrack >= 0 && *req.AudioTrack <= 64 {
			idx := *req.AudioTrack
			audioTrack = &idx
		}
		subtitleKey := prev.SubtitleKey
		if req.SubtitleKey != nil {
			subtitleKey = boundedSearchValue(strings.TrimSpace(*req.SubtitleKey), 160)
		}
		completed := prev.Completed
		if req.Completed != nil {
			completed = *req.Completed
		} else if req.Position != nil && duration > 60 && pos/duration >= 0.93 {
			completed = true
		}
		favorite := prev.Favorite
		if req.Favorite != nil {
			favorite = *req.Favorite
		}
		dismissed := prev.DismissedContinue
		if req.DismissedContinue != nil {
			dismissed = *req.DismissedContinue
		} else if req.Position != nil && pos > 0 && !completed {
			dismissed = false
		}

		entry := watchHistoryItem{
			Key:               key,
			ItemID:            boundedSearchValue(cmp.Or(strings.TrimSpace(req.ItemID), prev.ItemID), 120),
			Path:              boundedSearchValue(cmp.Or(strings.TrimSpace(req.Path), prev.Path), 512),
			Title:             boundedSearchValue(cmp.Or(strings.TrimSpace(req.Title), prev.Title, strings.TrimSpace(req.Path), key), 240),
			SeriesTitle:       boundedSearchValue(cmp.Or(strings.TrimSpace(req.SeriesTitle), prev.SeriesTitle), 200),
			Season:            max(cmp.Or(req.Season, prev.Season), 0),
			Episode:           max(cmp.Or(req.Episode, prev.Episode), 0),
			Position:          pos,
			Duration:          duration,
			Completed:         completed,
			Favorite:          favorite,
			DismissedContinue: dismissed,
			AudioTrack:        audioTrack,
			SubtitleKey:       subtitleKey,
			UpdatedAt:         time.Now().Unix(),
		}

		store[key] = entry
		if len(store) > maxWatchHistoryEntries+20 {
			var all []watchHistoryItem
			for _, it := range store {
				all = append(all, it)
			}
			slices.SortFunc(all, func(a, b watchHistoryItem) int {
				return cmp.Compare(b.UpdatedAt, a.UpdatedAt)
			})
			clear(store)
			for _, it := range all[:maxWatchHistoryEntries] {
				store[it.Key] = it
			}
		}
		if err := s.saveWatchHistoryForLocked(pid); err != nil {
			log.Printf("Save watch history: %v", err)
		}
		s.watchHistoryMu.Unlock()
		writeJSONResponse(w, http.StatusOK, map[string]any{"item": entry})
	case http.MethodDelete:
		key := strings.TrimSpace(r.URL.Query().Get("key"))
		if key == "" {
			if itemID := strings.TrimSpace(r.URL.Query().Get("itemId")); itemID != "" {
				key = "item:" + itemID
			} else if pathVal := strings.TrimSpace(r.URL.Query().Get("path")); pathVal != "" {
				key = "path:" + pathVal
			}
		}
		clearAll := r.URL.Query().Get("all") == "1"
		if key == "" && !clearAll {
			http.Error(w, "Specify key, itemId, path, or all=1", http.StatusBadRequest)
			return
		}
		s.watchHistoryMu.Lock()
		store := s.watchHistoryMapLocked(pid)
		if clearAll {
			clear(store)
		} else {
			delete(store, key)
		}
		if err := s.saveWatchHistoryForLocked(pid); err != nil {
			log.Printf("Save watch history after delete: %v", err)
		}
		s.watchHistoryMu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		methodError(w, "GET, POST, DELETE")
	}
}

func sanitizeOriginHost(raw string) string {
	first, _, _ := strings.Cut(raw, ",")
	host := strings.TrimSpace(first)
	if host == "" || len(host) > 255 {
		return ""
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c <= 0x20 || c >= 0x7f || c == '/' || c == '\\' || c == '?' || c == '#' || c == '@' {
			return ""
		}
	}
	return host
}

func (s *Server) requestOriginBaseURL(r *http.Request) string {
	scheme := "http"
	if s.isRequestHTTPS(r) {
		scheme = "https"
	}
	var host string
	if s.isTrustedProxy(r) {
		host = sanitizeOriginHost(r.Header.Get("X-Forwarded-Host"))
	}
	if host == "" {
		host = sanitizeOriginHost(r.Host)
	}
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host
}

func itemSeriesSeasonEpisode(it mediaLibraryItem) (seriesTitle string, season, episode int, epTitle string) {
	if it.Organization != nil {
		seriesTitle = strings.TrimSpace(it.Organization.Title)
		season = it.Organization.Season
		episode = it.Organization.Episode
		epTitle = strings.TrimSpace(it.Organization.EpisodeTitle)
	}
	if seriesTitle == "" {
		seriesTitle = strings.TrimSpace(cmp.Or(it.LibraryGroup, it.GroupName, it.Catalog.Name))
	}
	if season == 0 && episode == 0 {
		season, episode = it.Catalog.Season, it.Catalog.Episode
	}
	if epTitle == "" {
		epTitle = strings.TrimSpace(it.Catalog.EpisodeName)
	}
	return seriesTitle, season, episode, epTitle
}

// serveMediaPlaylistM3U generates an M3U playlist for external players
// (VLC, IINA, PotPlayer, Infuse, mpv). For TV Series items, ?scope=series
// emits the entire stored series in episode order!
func (s *Server) serveMediaPlaylistM3U(w http.ResponseWriter, r *http.Request, target mediaLibraryItem) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	entries := []mediaLibraryItem{target}
	isSeries := target.LibraryCategory == "series" || target.Catalog.Kind == "series" || (target.Organization != nil && target.Organization.Category == "series")
	if strings.EqualFold(r.URL.Query().Get("scope"), "series") && isSeries && s.mediaLibrary != nil {
		all := s.mediaLibrary.list("")
		targetSeries, _, _, _ := itemSeriesSeasonEpisode(target)
		seriesName := strings.ToLower(strings.TrimSpace(targetSeries))
		if seriesName != "" {
			var siblings []mediaLibraryItem
			for _, candidate := range all {
				if candidate.StorageState != "stored" && candidate.DownloadDirectory != target.DownloadDirectory {
					continue
				}
				candSeries, _, _, _ := itemSeriesSeasonEpisode(candidate)
				if strings.ToLower(strings.TrimSpace(candSeries)) == seriesName && candidate.ContentState == "ready" {
					siblings = append(siblings, candidate)
				}
			}
			if len(siblings) > 1 {
				slices.SortFunc(siblings, func(a, b mediaLibraryItem) int {
					_, sA, eA, _ := itemSeriesSeasonEpisode(a)
					_, sB, eB, _ := itemSeriesSeasonEpisode(b)
					if sA != sB {
						return cmp.Compare(sA, sB)
					}
					if eA != eB {
						return cmp.Compare(eA, eB)
					}
					return cmp.Compare(a.FileName, b.FileName)
				})
				entries = siblings
			}
		}
	}

	base := s.canonicalPublicBaseURL(r)
	p := s.effectivePrincipal(r)
	signStreams := s.authRequired()
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for _, it := range entries {
		seriesTitle, season, episode, epTitle := itemSeriesSeasonEpisode(it)
		label := cmp.Or(strings.TrimSpace(it.LibraryTitle), strings.TrimSpace(it.Catalog.Name), strings.TrimSpace(it.FileName), it.ID)
		if (it.LibraryCategory == "series" || season > 0 || episode > 0) && seriesTitle != "" {
			label = fmt.Sprintf("%s S%02dE%02d", seriesTitle, max(season, 1), max(episode, 1))
			if epTitle != "" {
				label += " - " + epTitle
			}
		} else if it.Catalog.Year > 0 && !strings.Contains(label, fmt.Sprintf("%d", it.Catalog.Year)) {
			label = fmt.Sprintf("%s (%d)", label, it.Catalog.Year)
		}
		label = strings.NewReplacer("\r", " ", "\n", " ").Replace(label)
		b.WriteString("#EXTINF:-1,")
		b.WriteString(label)
		b.WriteByte('\n')
		contentURL := base + "/api/media-library/" + url.PathEscape(it.ID) + "/content"
		if signStreams {
			contentURL = s.appendSignedMediaQuery(contentURL, it.ID, p.UserID, signedMediaDefaultTTL)
		}
		b.WriteString(contentURL)
		b.WriteByte('\n')
	}

	payload := []byte(b.String())
	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="playlist.m3u"`)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	if r.Method == http.MethodGet {
		_, _ = w.Write(payload)
	}
}

const (
	autoImportRetryCooldown = 15 * time.Minute
	maxAutoImportAttempts   = 512
)

func autoImportAttemptKey(item mediaLibraryItem) string {
	return fmt.Sprintf("%s:%d", item.ID, item.UpdatedAt.UnixNano())
}

func (m *mediaLibraryManager) recordAutoImportSkip(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.autoImportAttempts == nil {
		m.autoImportAttempts = make(map[string]time.Time)
	}
	now := time.Now().UTC()
	if len(m.autoImportAttempts) >= maxAutoImportAttempts {
		for k, until := range m.autoImportAttempts {
			if !now.Before(until) {
				delete(m.autoImportAttempts, k)
			}
		}
		if len(m.autoImportAttempts) >= maxAutoImportAttempts {
			clear(m.autoImportAttempts)
		}
	}
	m.autoImportAttempts[key] = now.Add(autoImportRetryCooldown)
}

// autoImportVerifiedCatalogItems optionally organizes verified catalog/watchlist
// downloads into the default media root using the shared canonical naming planner,
// and optionally saves a matching Chinese sidecar subtitle next to the video.
func (m *mediaLibraryManager) autoImportVerifiedCatalogItems(ctx context.Context) {
	allowCatalog := m.server.autoImportCatalogEnabled()
	allowAll := m.server.autoImportAllMediaEnabled()
	if !allowCatalog && !allowAll {
		return
	}
	cfg := m.server.engine.Config()
	if cfg.DownloadDirectory == "" || !slices.Contains(cfg.MediaRoots(), cfg.DefaultMediaDirectory) {
		return
	}
	type autoImportCandidate struct {
		id  string
		key string
	}
	now := time.Now().UTC()
	m.mu.Lock()
	var candidates []autoImportCandidate
	pendingCleanup := false
	for id, item := range m.items {
		if item.DeleteState != "active" {
			continue
		}
		if !allowAll && item.AcquisitionID == "" && item.Origin != "catalog" {
			continue
		}
		if item.ImportRequested && item.Archive != nil && !item.Archive.SourceRemoved {
			pendingCleanup = true
			continue
		}
		if item.ContentState != "ready" || item.ImportRequested || item.DownloadDirectory != cfg.DownloadDirectory {
			continue
		}
		if !isVideoPath(item.Path) || nonFeatureVideo(item) || !identifiedVideo(item) {
			continue
		}
		if m.importBlocked(item) {
			continue
		}
		key := autoImportAttemptKey(item)
		if until, skipped := m.autoImportAttempts[key]; skipped && now.Before(until) {
			continue
		}
		candidates = append(candidates, autoImportCandidate{id: id, key: key})
	}
	m.mu.Unlock()

	importedAny := false
	for _, cand := range candidates {
		if ctx.Err() != nil {
			return
		}
		if err := m.canRequestImport(cand.id); err != nil {
			m.recordAutoImportSkip(cand.key)
			log.Printf("Auto-import catalog item %s skipped: %v", cand.id, err)
			continue
		}
		if m.server.autoFetchChineseSubsEnabled() {
			if item, ok := m.item(cand.id); ok {
				m.server.tryAutoSaveChineseSidecar(ctx, item)
			}
		}
		if err := m.requestImport(cand.id); err != nil {
			m.recordAutoImportSkip(cand.key)
			log.Printf("Auto-import catalog item %s skipped: %v", cand.id, err)
			continue
		}
		importedAny = true
	}
	passes := 0
	if importedAny {
		passes = 2
	} else if pendingCleanup {
		passes = 1
	}
	for i := 0; i < passes && ctx.Err() == nil; i++ {
		if err := m.archiveCompleted(ctx); err != nil {
			log.Printf("Auto-import catalog archive pass: %v", err)
			break
		}
	}
}

func (s *Server) tryAutoSaveChineseSidecar(ctx context.Context, item mediaLibraryItem) {
	if item.DownloadDirectory == "" || item.Path == "" || !validDownloadPath(item.Path) {
		return
	}
	existing := discoverSidecarSubtitles(item.DownloadDirectory, item.Path)
	for _, sub := range existing {
		if strings.HasPrefix(strings.ToLower(sub.Language), "zh") {
			return
		}
	}
	f, stat, err := openMediaFile(item.DownloadDirectory, item.Path)
	if err != nil {
		return
	}
	var movieHash, shooterHash string
	byteSize := stat.Size()
	movieHash, _ = computeOpenSubtitlesHash(f, byteSize)
	shooterHash, _ = computeShooterHash(f, byteSize)
	f.Close()

	subCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	baseCatalogID, _, _ := strings.Cut(item.Catalog.ID, ":")
	imdbID := canonicalCatalogIMDb(baseCatalogID)
	seriesTitle, season, episode, _ := itemSeriesSeasonEpisode(item)
	queryText := cmp.Or(strings.TrimSpace(item.LibraryTitle), strings.TrimSpace(item.Catalog.Name), seriesTitle, strings.TrimSpace(item.FileName))
	results, err := s.searchOnlineSubtitlesWithShooter(subCtx, movieHash, shooterHash, path.Base(item.Path), byteSize, imdbID, season, episode, queryText)
	if err != nil || len(results) == 0 {
		return
	}
	var chosen *onlineSubtitleResult
	for i := range results {
		if strings.HasPrefix(strings.ToLower(results[i].LangCode), "zh") {
			chosen = &results[i]
			break
		}
	}
	if chosen == nil {
		return
	}
	entry, ok := s.lookupSubtitleDownloadToken(chosen.ID)
	if !ok {
		return
	}
	var raw []byte
	fallbackFmt := entry.format
	if fileIDStr, isV1 := strings.CutPrefix(entry.downloadURL, "osv1:"); isV1 {
		raw, err = s.downloadOpenSubtitlesV1(subCtx, fileIDStr)
	} else if subIDStr, isASSRT := strings.CutPrefix(entry.downloadURL, "assrt:"); isASSRT {
		var detectedExt string
		raw, detectedExt, err = s.downloadASSRTSubtitle(subCtx, subIDStr)
		if detectedExt != "" {
			fallbackFmt = detectedExt
		}
	} else {
		raw, err = s.fetchOpenSubtitlesRaw(subCtx, entry.downloadURL, maxSubtitleBytes, entry.allowedHost)
	}
	if err != nil {
		return
	}
	unpacked, format, err := unpackOnlineSubtitleArchive(raw, fallbackFmt)
	if err != nil || (format != "srt" && format != "ass" && format != "ssa" && format != "vtt") {
		return
	}
	langSuffix := ".zh-CN"
	if strings.EqualFold(chosen.LangCode, "zh-TW") {
		langSuffix = ".zh-TW"
	}
	ext := path.Ext(item.Path)
	sidecarRel := strings.TrimSuffix(item.Path, ext) + langSuffix + "." + format
	if !validDownloadPath(sidecarRel) {
		return
	}
	if parent := path.Dir(sidecarRel); parent != "." {
		checked, err := openDownloadRoot(item.DownloadDirectory, parent)
		if err != nil {
			return
		}
		checked.Close()
	}
	root, err := os.OpenRoot(item.DownloadDirectory)
	if err != nil {
		return
	}
	defer root.Close()
	if _, statErr := root.Lstat(sidecarRel); statErr == nil {
		return
	}
	tmpRel := sidecarRel + ".tmp"
	_ = root.Remove(tmpRel)
	out, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	if _, err := out.Write(unpacked); err != nil {
		out.Close()
		_ = root.Remove(tmpRel)
		return
	}
	if err := out.Close(); err != nil {
		_ = root.Remove(tmpRel)
		return
	}
	if err := root.Rename(tmpRel, sidecarRel); err != nil {
		_ = root.Remove(tmpRel)
	}
}
