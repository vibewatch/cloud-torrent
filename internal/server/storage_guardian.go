package server

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type storageRootStats struct {
	Name       string  `json:"name"`
	Path       string  `json:"path"`
	Kind       string  `json:"kind"` // "downloads" | "media"
	TotalBytes uint64  `json:"totalBytes"`
	FreeBytes  uint64  `json:"freeBytes"`
	UsedBytes  uint64  `json:"usedBytes"`
	UsedPct    float64 `json:"usedPct"`
	LowSpace   bool    `json:"lowSpace"`
}

type cleanupCandidate struct {
	ItemID    string `json:"itemId"`
	Title     string `json:"title"`
	FileName  string `json:"fileName"`
	Size      int64  `json:"size"`
	Category  string `json:"category"`
	Reason    string `json:"reason"` // "watched_old" | "unimported_staged"
	UpdatedAt int64  `json:"updatedAt"`
}

func statFilesystem(dir string) (total, free, used uint64, ok bool) {
	if strings.TrimSpace(dir) == "" {
		return 0, 0, 0, false
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, 0, 0, false
	}
	bsize := uint64(st.Bsize)
	total = st.Blocks * bsize
	free = st.Bavail * bsize
	if total >= free {
		used = total - free
	}
	return total, free, used, true
}

func (s *Server) serveStorageOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	cfg := s.engine.Config()
	warnGiB := cfg.DiskLowWarningGiB
	if warnGiB <= 0 {
		warnGiB = 10
	}
	warnBytes := uint64(warnGiB) << 30

	days := 30
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 0 && parsed <= 3650 {
			days = parsed
		}
	}
	cutoffUnix := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()

	roots := make([]storageRootStats, 0, 1+len(cfg.MediaDirectories))
	anyLow := false
	addRoot := func(name, dir, kind string) {
		total, free, used, ok := statFilesystem(dir)
		if !ok {
			return
		}
		pct := 0.0
		if total > 0 {
			pct = float64(used) * 100.0 / float64(total)
		}
		low := free < warnBytes
		if low {
			anyLow = true
		}
		roots = append(roots, storageRootStats{
			Name:       name,
			Path:       dir,
			Kind:       kind,
			TotalBytes: total,
			FreeBytes:  free,
			UsedBytes:  used,
			UsedPct:    pct,
			LowSpace:   low,
		})
	}
	addRoot("Downloads", cfg.DownloadDirectory, "downloads")
	for _, md := range cfg.MediaDirectories {
		label := strings.TrimSpace(md.Name)
		if label == "" {
			label = filepath.Base(md.Path)
		}
		addRoot(label, md.Path, "media")
	}

	watchedMap := s.snapshotWatchHistory(profileIDFromRequest(r))
	watchedOld := make([]cleanupCandidate, 0)
	unimported := make([]cleanupCandidate, 0)
	if s.mediaLibrary != nil {
		s.mediaLibrary.mu.Lock()
		for _, rawItem := range s.mediaLibrary.items {
			if rawItem.DeleteState == "deleted" || rawItem.Size <= 0 {
				continue
			}
			item := s.mediaLibrary.describeStorage(rawItem)
			title := strings.TrimSpace(item.LibraryTitle)
			if title == "" {
				title = strings.TrimSpace(item.Catalog.Name)
			}
			if title == "" {
				title = item.FileName
			}
			if item.StorageState == "stored" {
				hist, ok := watchedMap["item:"+item.ID]
				if ok && hist.Completed && hist.UpdatedAt > 0 && hist.UpdatedAt <= cutoffUnix {
					watchedOld = append(watchedOld, cleanupCandidate{
						ItemID:    item.ID,
						Title:     title,
						FileName:  item.FileName,
						Size:      item.Size,
						Category:  item.LibraryCategory,
						Reason:    "watched_old",
						UpdatedAt: hist.UpdatedAt,
					})
				}
			} else if item.StorageState == "staged" && !item.ImportRequested {
				unimported = append(unimported, cleanupCandidate{
					ItemID:    item.ID,
					Title:     title,
					FileName:  item.FileName,
					Size:      item.Size,
					Category:  item.LibraryCategory,
					Reason:    "unimported_staged",
					UpdatedAt: item.UpdatedAt.Unix(),
				})
			}
		}
		s.mediaLibrary.mu.Unlock()
	}

	sort.Slice(watchedOld, func(i, j int) bool { return watchedOld[i].Size > watchedOld[j].Size })
	sort.Slice(unimported, func(i, j int) bool { return unimported[i].Size > unimported[j].Size })

	writeJSON(w, map[string]any{
		"roots":                 roots,
		"lowSpace":              anyLow,
		"warningThresholdGiB":   warnGiB,
		"autoPauseThresholdGiB": cfg.DiskAutoPauseGiB,
		"autoPausedWarning":     s.diskAutoPauseWarning(),
		"autoImportCompleted":   cfg.AutoImportCompleted,
		"autoFetchSubtitles":    cfg.AutoFetchSubtitles,
		"autoReplaceStalled":    cfg.AutoReplaceStalled,
		"watchedDays":           days,
		"watchedOld":            watchedOld,
		"unimportedDownloads":   unimported,
	})
}

func (s *Server) diskAutoPauseWarning() string {
	s.diskWarnMu.Lock()
	defer s.diskWarnMu.Unlock()
	return s.diskAutoPausedWarning
}

func (s *Server) evaluateDiskCircuitBreaker(freeBytes uint64, thresholdGiB int) bool {
	if thresholdGiB <= 0 {
		s.diskWarnMu.Lock()
		s.diskAutoPausedWarning = ""
		s.diskWarnMu.Unlock()
		return false
	}
	thresholdBytes := uint64(thresholdGiB) << 30
	if freeBytes < thresholdBytes {
		paused := 0
		if s.engine != nil {
			paused = s.engine.PauseActiveDownloads()
		}
		freeGiB := float64(freeBytes) / float64(1<<30)
		msg := "Downloads auto-paused: free disk space (" + strconv.FormatFloat(freeGiB, 'f', 1, 64) +
			" GiB) dropped below " + strconv.Itoa(thresholdGiB) + " GiB safety threshold."
		s.diskWarnMu.Lock()
		prev := s.diskAutoPausedWarning
		s.diskAutoPausedWarning = msg
		s.diskWarnMu.Unlock()
		if paused > 0 || prev == "" {
			log.Printf("[disk-guardian] %s (paused=%d)", msg, paused)
		}
		return true
	}
	// Clear warning once space recovers with 2 GiB hysteresis.
	recoverBytes := uint64(thresholdGiB+2) << 30
	if freeBytes >= recoverBytes {
		s.diskWarnMu.Lock()
		s.diskAutoPausedWarning = ""
		s.diskWarnMu.Unlock()
	}
	return false
}

func (s *Server) runDiskWatchdog(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	check := func() {
		if s.engine == nil || !s.engine.Ready() {
			return
		}
		cfg := s.engine.Config()
		if cfg.DiskAutoPauseGiB <= 0 {
			s.evaluateDiskCircuitBreaker(0, 0)
			return
		}
		minFree := ^uint64(0)
		found := false
		for _, dir := range append([]string{cfg.DownloadDirectory}, cfg.MediaRoots()...) {
			if _, free, _, ok := statFilesystem(dir); ok {
				if free < minFree {
					minFree = free
				}
				found = true
			}
		}
		if found {
			s.evaluateDiskCircuitBreaker(minFree, cfg.DiskAutoPauseGiB)
		}
	}
	check()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check()
		}
	}
}

func (s *Server) serveStorageCleanup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	var req struct {
		Confirm bool     `json:"confirm"`
		ItemIDs []string `json:"itemIds"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
		return
	}
	if !req.Confirm {
		http.Error(w, "Explicit confirmation (confirm: true) is required to delete media files", http.StatusBadRequest)
		return
	}
	if s.mediaLibrary == nil {
		http.Error(w, "Media library is unavailable", http.StatusServiceUnavailable)
		return
	}
	deleted := make([]string, 0, len(req.ItemIDs))
	var freedBytes int64
	failed := make(map[string]string)
	for _, rawID := range req.ItemIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		var itemSize int64
		s.mediaLibrary.mu.Lock()
		if it, ok := s.mediaLibrary.items[id]; ok {
			itemSize = it.Size
		}
		s.mediaLibrary.mu.Unlock()
		if _, err := s.mediaLibrary.delete(id); err != nil {
			failed[id] = err.Error()
			continue
		}
		deleted = append(deleted, id)
		freedBytes += itemSize
	}
	writeJSON(w, map[string]any{
		"deleted":    deleted,
		"freedBytes": freedBytes,
		"failed":     failed,
	})
}

// runAutoPipelineForNewDownloads executes opt-in zero-touch post-download
// canonical import (strictly requiring a valid, conflict-free preview plan)
// and optional automatic Chinese subtitle fetching for newly imported items.
func (s *Server) runAutoPipelineForNewDownloads(ctx context.Context) int {
	if s.mediaLibrary == nil || s.engine == nil {
		return 0
	}
	cfg := s.engine.Config()
	if !cfg.AutoImportCompleted || strings.TrimSpace(cfg.DefaultMediaDirectory) == "" {
		return 0
	}
	s.mediaLibrary.mu.Lock()
	candidateIDs := make([]string, 0)
	for id, rawItem := range s.mediaLibrary.items {
		if rawItem.DeleteState == "deleted" || rawItem.ImportRequested || rawItem.Archive != nil {
			continue
		}
		item := s.mediaLibrary.describeStorage(rawItem)
		if item.StorageState != "staged" || item.MediaType != "video" || !identifiedVideo(item) {
			continue
		}
		if s.mediaLibrary.importBlocked(item) {
			continue
		}
		candidateIDs = append(candidateIDs, id)
	}
	s.mediaLibrary.mu.Unlock()

	imported := 0
	for _, id := range candidateIDs {
		var plan mediaImportPlan
		if err := s.mediaLibrary.prepareImportUnit(id, false, &plan, false, ""); err != nil {
			continue
		}
		if plan.Token == "" || len(plan.Files) == 0 {
			continue
		}
		if err := s.mediaLibrary.prepareImportUnit(id, false, &plan, true, plan.Token); err != nil {
			continue
		}
		imported++
		if cfg.AutoFetchSubtitles {
			itemID := id
			go s.autoFetchChineseSubtitle(ctx, itemID)
		}
	}
	if imported > 0 {
		go func() {
			if err := s.mediaLibrary.archiveCompleted(context.Background()); err != nil {
				log.Printf("[auto-pipeline] archive error: %v", err)
			}
		}()
	}
	return imported
}

func (s *Server) autoFetchChineseSubtitle(ctx context.Context, itemID string) {
	if s.mediaLibrary == nil {
		return
	}
	// Give archive goroutine a brief moment to settle the file in the library root.
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}

	item, ok := s.mediaLibrary.playbackItem(itemID)
	if !ok {
		return
	}
	// Skip if a Chinese sidecar already exists next to the media file.
	existing := discoverSidecarSubtitles(item.DownloadDirectory, item.Path)
	for _, sc := range existing {
		lang := strings.ToLower(sc.Language + " " + sc.Label)
		if strings.Contains(lang, "zh") || strings.Contains(lang, "chi") || strings.Contains(lang, "中") {
			return
		}
	}
	query := strings.TrimSpace(item.LibraryTitle)
	if query == "" {
		query = strings.TrimSpace(item.Catalog.Name)
	}
	if query == "" {
		query = strings.TrimSuffix(path.Base(item.Path), path.Ext(item.Path))
	}
	var season, episode int
	if item.Organization != nil {
		season = item.Organization.Season
		episode = item.Organization.Episode
	}
	imdbID := ""
	if strings.HasPrefix(item.Catalog.ID, "tt") {
		imdbID, _, _ = strings.Cut(item.Catalog.ID, ":")
	}
	searchCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	results, err := s.searchOnlineSubtitlesWithShooter(
		searchCtx,
		"",
		"",
		item.FileName,
		item.Size,
		imdbID,
		season,
		episode,
		query,
	)
	if err != nil || len(results) == 0 {
		return
	}
	top := results[0]
	for _, r := range results {
		lc := strings.ToLower(r.LangCode + " " + r.Language)
		if strings.Contains(lc, "zh") || strings.Contains(lc, "chi") || strings.Contains(lc, "中") {
			top = r
			break
		}
	}
	entry, ok := s.lookupSubtitleDownloadToken(top.ID)
	if !ok {
		return
	}
	raw, format, err := s.downloadAndUnpackOnlineSubtitle(searchCtx, entry)
	if err != nil || len(raw) == 0 {
		return
	}
	ext := ".srt"
	if format == "ass" || format == "ssa" || format == "vtt" {
		ext = "." + format
	}
	base := strings.TrimSuffix(item.Path, path.Ext(item.Path))
	targetRel := base + ".zh" + ext
	targetAbs := filepath.Join(item.DownloadDirectory, filepath.FromSlash(targetRel))
	if _, err := os.Stat(targetAbs); err == nil {
		return
	}
	if err := os.WriteFile(targetAbs, raw, 0o644); err != nil {
		log.Printf("[auto-pipeline] save subtitle %s: %v", targetRel, err)
		return
	}
	log.Printf("[auto-pipeline] auto-saved Chinese subtitle %s for %s", targetRel, item.FileName)
}
