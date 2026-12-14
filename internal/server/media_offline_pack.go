package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type offlinePackJob struct {
	ItemID    string `json:"itemId"`
	MaxHeight int    `json:"maxHeight"`
	Status    string `json:"status"` // "building" | "ready" | "error"
	Error     string `json:"error,omitempty"`
	Size      int64  `json:"size,omitempty"`
	FilePath  string `json:"-"`
}

func (s *Server) offlinePackFilePath(itemID string, maxHeight int) string {
	dir := stateDirectory(s.ConfigPath)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "offline-packs", fmt.Sprintf("%s_%dp.mp4", itemID, maxHeight))
}

func normalizeOfflinePackHeight(h int) int {
	switch {
	case h <= 0:
		return 720
	case h <= 480:
		return 480
	case h <= 720:
		return 720
	default:
		return 1080
	}
}

func (s *Server) serveMediaOfflinePack(w http.ResponseWriter, r *http.Request, rest string) {
	if s.mediaLibrary == nil {
		http.Error(w, "Media library is unavailable", http.StatusServiceUnavailable)
		return
	}
	rest = strings.Trim(rest, "/")
	if rest == "" {
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		var req struct {
			ItemID    string `json:"itemId"`
			MaxHeight int    `json:"maxHeight"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			http.Error(w, "Invalid offline-pack payload", http.StatusBadRequest)
			return
		}
		itemID := strings.TrimSpace(req.ItemID)
		if itemID == "" || strings.ContainsAny(itemID, `/\.`) {
			http.Error(w, "Invalid itemId", http.StatusBadRequest)
			return
		}
		maxH := normalizeOfflinePackHeight(req.MaxHeight)
		item, ok := s.mediaLibrary.playbackItem(itemID)
		if !ok {
			http.Error(w, "Media item not found", http.StatusNotFound)
			return
		}
		outPath := s.offlinePackFilePath(itemID, maxH)
		downloadURL := fmt.Sprintf("/api/media/offline-pack/%s?maxHeight=%d&download=1", itemID, maxH)
		if st, err := os.Stat(outPath); err == nil && st.Size() > 0 {
			writeJSON(w, map[string]any{
				"itemId":      itemID,
				"maxHeight":   maxH,
				"status":      "ready",
				"size":        st.Size(),
				"downloadUrl": downloadURL,
			})
			return
		}
		if s.media == nil || !s.media.available || s.media.ffmpeg == "" {
			http.Error(w, "ffmpeg is required on the server for compact offline transcoding", http.StatusServiceUnavailable)
			return
		}
		key := fmt.Sprintf("%s:%d", itemID, maxH)
		s.offlinePackMu.Lock()
		if s.offlinePacks == nil {
			s.offlinePacks = make(map[string]*offlinePackJob)
		}
		if existing, running := s.offlinePacks[key]; running && existing.Status == "building" {
			snap := *existing
			s.offlinePackMu.Unlock()
			writeJSON(w, map[string]any{
				"itemId":      snap.ItemID,
				"maxHeight":   snap.MaxHeight,
				"status":      snap.Status,
				"downloadUrl": downloadURL,
			})
			return
		}
		job := &offlinePackJob{ItemID: itemID, MaxHeight: maxH, Status: "building", FilePath: outPath}
		s.offlinePacks[key] = job
		s.offlinePackMu.Unlock()

		go s.buildOfflinePack(key, item, maxH, outPath)
		writeJSON(w, map[string]any{
			"itemId":      itemID,
			"maxHeight":   maxH,
			"status":      "building",
			"downloadUrl": downloadURL,
		})
		return
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	itemID := rest
	if strings.ContainsAny(itemID, `/\.`) {
		http.NotFound(w, r)
		return
	}
	maxH := 720
	if rawH := strings.TrimSpace(r.URL.Query().Get("maxHeight")); rawH != "" {
		if parsed, err := strconv.Atoi(rawH); err == nil {
			maxH = normalizeOfflinePackHeight(parsed)
		}
	}
	outPath := s.offlinePackFilePath(itemID, maxH)
	downloadURL := fmt.Sprintf("/api/media/offline-pack/%s?maxHeight=%d&download=1", itemID, maxH)

	if r.URL.Query().Get("download") == "1" {
		file, err := os.Open(outPath)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		stat, err := file.Stat()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("ETag", fmt.Sprintf(`"pack-%x-%x"`, stat.ModTime().UnixNano(), stat.Size()))
		http.ServeContent(w, r, fmt.Sprintf("%s_%dp.mp4", itemID, maxH), stat.ModTime(), file)
		return
	}

	if st, err := os.Stat(outPath); err == nil && st.Size() > 0 {
		writeJSON(w, map[string]any{
			"itemId":      itemID,
			"maxHeight":   maxH,
			"status":      "ready",
			"size":        st.Size(),
			"downloadUrl": downloadURL,
		})
		return
	}
	key := fmt.Sprintf("%s:%d", itemID, maxH)
	s.offlinePackMu.Lock()
	var snap offlinePackJob
	hasJob := false
	if job := s.offlinePacks[key]; job != nil {
		snap = *job
		hasJob = true
	}
	s.offlinePackMu.Unlock()
	if !hasJob {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, map[string]any{
		"itemId":      snap.ItemID,
		"maxHeight":   snap.MaxHeight,
		"status":      snap.Status,
		"error":       snap.Error,
		"size":        snap.Size,
		"downloadUrl": downloadURL,
	})
}

func (s *Server) buildOfflinePack(key string, item mediaLibraryItem, maxH int, outPath string) {
	setErr := func(err error) {
		s.offlinePackMu.Lock()
		if job := s.offlinePacks[key]; job != nil {
			job.Status = "error"
			job.Error = err.Error()
		}
		s.offlinePackMu.Unlock()
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
		setErr(err)
		return
	}
	srcAbs := filepath.Join(item.DownloadDirectory, filepath.FromSlash(item.Path))
	tmp := outPath + ".tmp.mp4"
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	vf := fmt.Sprintf("scale=-2:'min(%d,ih)':force_original_aspect_ratio=decrease,format=yuv420p", maxH)
	cmd := exec.CommandContext(ctx, s.media.ffmpeg,
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-i", srcAbs,
		"-map", "0:v:0", "-map", "0:a:0?",
		"-vf", vf,
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "25", "-threads", "2",
		"-c:a", "aac", "-b:a", "128k", "-ac", "2",
		"-movflags", "+faststart",
		"-y", tmp,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmp)
		setErr(fmt.Errorf("ffmpeg offline-pack: %w (%s)", err, strings.TrimSpace(string(out))))
		return
	}
	if err := os.Rename(tmp, outPath); err != nil {
		_ = os.Remove(tmp)
		setErr(err)
		return
	}
	st, _ := os.Stat(outPath)
	var sz int64
	if st != nil {
		sz = st.Size()
	}
	s.offlinePackMu.Lock()
	if job := s.offlinePacks[key]; job != nil {
		job.Status = "ready"
		job.Size = sz
	}
	s.offlinePackMu.Unlock()
}
