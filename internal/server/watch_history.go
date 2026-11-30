package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const maxWatchHistoryEntries = 100

type watchHistoryItem struct {
	Key         string  `json:"key"`
	ItemID      string  `json:"itemId,omitempty"`
	Path        string  `json:"path,omitempty"`
	Title       string  `json:"title"`
	SeriesTitle string  `json:"seriesTitle,omitempty"`
	Season      int     `json:"season,omitempty"`
	Episode     int     `json:"episode,omitempty"`
	Position    float64 `json:"position"`
	Duration    float64 `json:"duration,omitempty"`
	Completed   bool    `json:"completed,omitempty"`
	AudioTrack  *int    `json:"audioTrack,omitempty"`
	SubtitleKey string  `json:"subtitleKey,omitempty"`
	UpdatedAt   int64   `json:"updatedAt"`
}

type watchHistoryFile struct {
	Version int                `json:"version"`
	Items   []watchHistoryItem `json:"items"`
}

func (s *Server) watchHistoryFilePath() string {
	dir := stateDirectory(s.ConfigPath)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "watch-history.json")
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

func (s *Server) saveWatchHistoryLocked() error {
	filePath := s.watchHistoryFilePath()
	if filePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(filePath), 0700); err != nil {
		return err
	}
	items := make([]watchHistoryItem, 0, len(s.watchHistory))
	for _, it := range s.watchHistory {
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

func (s *Server) listWatchHistory() []watchHistoryItem {
	s.watchHistoryMu.Lock()
	s.ensureWatchHistoryLoadedLocked()
	items := make([]watchHistoryItem, 0, len(s.watchHistory))
	for _, it := range s.watchHistory {
		items = append(items, it)
	}
	s.watchHistoryMu.Unlock()

	// Filter out media library items that no longer exist so stale cards never appear.
	filtered := make([]watchHistoryItem, 0, len(items))
	for _, it := range items {
		if it.ItemID != "" && s.mediaLibrary != nil {
			if _, exists := s.mediaLibrary.item(it.ItemID); !exists {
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

func (s *Server) serveWatchHistory(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSONResponse(w, http.StatusOK, map[string]any{"items": s.listWatchHistory()})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
		defer r.Body.Close()
		var req watchHistoryItem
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
		if key == "" || len(key) > 300 || math.IsNaN(req.Position) || math.IsInf(req.Position, 0) || req.Position < 0 {
			http.Error(w, "Invalid watch history key or position", http.StatusBadRequest)
			return
		}
		duration := max(req.Duration, 0)
		if math.IsNaN(duration) || math.IsInf(duration, 0) {
			duration = 0
		}
		completed := req.Completed || (duration > 60 && req.Position/duration >= 0.93)
		entry := watchHistoryItem{
			Key:         key,
			ItemID:      boundedSearchValue(strings.TrimSpace(req.ItemID), 120),
			Path:        boundedSearchValue(strings.TrimSpace(req.Path), 512),
			Title:       boundedSearchValue(cmp.Or(strings.TrimSpace(req.Title), strings.TrimSpace(req.Path), key), 240),
			SeriesTitle: boundedSearchValue(strings.TrimSpace(req.SeriesTitle), 200),
			Season:      max(req.Season, 0),
			Episode:     max(req.Episode, 0),
			Position:    math.Round(req.Position*10) / 10,
			Duration:    math.Round(duration*10) / 10,
			Completed:   completed,
			AudioTrack:  req.AudioTrack,
			SubtitleKey: boundedSearchValue(strings.TrimSpace(req.SubtitleKey), 160),
			UpdatedAt:   time.Now().Unix(),
		}

		s.watchHistoryMu.Lock()
		s.ensureWatchHistoryLoadedLocked()
		s.watchHistory[key] = entry
		if len(s.watchHistory) > maxWatchHistoryEntries+20 {
			var all []watchHistoryItem
			for _, it := range s.watchHistory {
				all = append(all, it)
			}
			slices.SortFunc(all, func(a, b watchHistoryItem) int {
				return cmp.Compare(b.UpdatedAt, a.UpdatedAt)
			})
			clear(s.watchHistory)
			for _, it := range all[:maxWatchHistoryEntries] {
				s.watchHistory[it.Key] = it
			}
		}
		_ = s.saveWatchHistoryLocked()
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
		s.ensureWatchHistoryLoadedLocked()
		if clearAll {
			clear(s.watchHistory)
		} else {
			delete(s.watchHistory, key)
		}
		_ = s.saveWatchHistoryLocked()
		s.watchHistoryMu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		methodError(w, "GET, POST, DELETE")
	}
}

func requestOriginBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = r.Host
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
		all := s.mediaLibrary.list("kept", "")
		targetSeries, _, _, _ := itemSeriesSeasonEpisode(target)
		seriesName := strings.ToLower(strings.TrimSpace(targetSeries))
		if seriesName != "" {
			var siblings []mediaLibraryItem
			for _, candidate := range all {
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

	base := requestOriginBaseURL(r)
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
		b.WriteString(base)
		b.WriteString("/api/media-library/")
		b.WriteString(it.ID)
		b.WriteString("/content\n")
	}

	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="playlist.m3u"`)
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write([]byte(b.String()))
}

// autoImportVerifiedCatalogItems optionally organizes verified catalog/watchlist
// downloads into the default media root using the shared canonical naming planner,
// and optionally saves a matching Chinese sidecar subtitle next to the video.
func (m *mediaLibraryManager) autoImportVerifiedCatalogItems(ctx context.Context) {
	if !m.server.autoImportCatalogEnabled() {
		return
	}
	cfg := m.server.engine.Config()
	if cfg.DownloadDirectory == "" || !slices.Contains(cfg.MediaRoots(), cfg.DefaultMediaDirectory) {
		return
	}
	m.mu.Lock()
	var candidateIDs []string
	pendingCleanup := false
	for id, item := range m.items {
		if item.DeleteState != "active" || (item.AcquisitionID == "" && item.Origin != "catalog") {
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
		candidateIDs = append(candidateIDs, id)
	}
	m.mu.Unlock()

	importedAny := false
	for _, id := range candidateIDs {
		if ctx.Err() != nil {
			return
		}
		if m.server.autoFetchChineseSubsEnabled() {
			if item, ok := m.item(id); ok {
				m.server.tryAutoSaveChineseSidecar(ctx, item)
			}
		}
		if err := m.requestImport(id); err != nil {
			log.Printf("Auto-import catalog item %s skipped: %v", id, err)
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
	if item.DownloadDirectory == "" || item.Path == "" {
		return
	}
	existing := discoverSidecarSubtitles(item.DownloadDirectory, item.Path)
	for _, sub := range existing {
		if strings.HasPrefix(strings.ToLower(sub.Language), "zh") {
			return
		}
	}
	fullVideoPath := filepath.Join(item.DownloadDirectory, filepath.FromSlash(item.Path))
	f, err := os.Open(fullVideoPath)
	if err != nil {
		return
	}
	stat, statErr := f.Stat()
	var movieHash string
	var byteSize int64
	if statErr == nil && stat.Mode().IsRegular() {
		byteSize = stat.Size()
		movieHash, _ = computeOpenSubtitlesHash(f, byteSize)
	}
	f.Close()

	subCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	imdbID := canonicalCatalogIMDb(item.Catalog.ID)
	seriesTitle, season, episode, _ := itemSeriesSeasonEpisode(item)
	queryText := cmp.Or(strings.TrimSpace(item.LibraryTitle), strings.TrimSpace(item.Catalog.Name), seriesTitle, strings.TrimSpace(item.FileName))
	results, err := s.searchOnlineSubtitles(subCtx, movieHash, byteSize, imdbID, season, episode, queryText)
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
	if fileIDStr, isV1 := strings.CutPrefix(entry.downloadURL, "osv1:"); isV1 {
		raw, err = s.downloadOpenSubtitlesV1(subCtx, fileIDStr)
	} else {
		raw, err = s.fetchOpenSubtitlesRaw(subCtx, entry.downloadURL, maxSubtitleBytes, entry.allowedHost)
	}
	if err != nil {
		return
	}
	unpacked, format, err := unpackOnlineSubtitleArchive(raw, entry.format)
	if err != nil || (format != "srt" && format != "ass" && format != "ssa" && format != "vtt") {
		return
	}
	langSuffix := ".zh-CN"
	if strings.EqualFold(chosen.LangCode, "zh-TW") {
		langSuffix = ".zh-TW"
	}
	ext := filepath.Ext(fullVideoPath)
	sidecarFullPath := strings.TrimSuffix(fullVideoPath, ext) + langSuffix + "." + format
	if _, statErr := os.Stat(sidecarFullPath); statErr == nil {
		return
	}
	_ = writeAtomicStateFile(sidecarFullPath, unpacked)
}
