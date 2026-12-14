package server

import (
	"context"
	"net/http"
	"strings"
	"time"
)

type batchEnrichStatus struct {
	Running    bool   `json:"running"`
	Total      int    `json:"total"`
	Processed  int    `json:"processed"`
	Succeeded  int    `json:"succeeded"`
	Skipped    int    `json:"skipped"`
	LastItem   string `json:"lastItem,omitempty"`
	StartedAt  int64  `json:"startedAt,omitempty"`
	FinishedAt int64  `json:"finishedAt,omitempty"`
}

func itemHasChineseSidecar(item mediaLibraryItem) bool {
	if item.DownloadDirectory == "" || item.Path == "" {
		return false
	}
	for _, sc := range discoverSidecarSubtitles(item.DownloadDirectory, item.Path) {
		combined := strings.ToLower(sc.Language + " " + sc.Label + " " + sc.ID)
		if strings.Contains(combined, "zh") || strings.Contains(combined, "chi") || strings.Contains(combined, "中") || strings.Contains(combined, "chs") || strings.Contains(combined, "cht") {
			return true
		}
	}
	return false
}

func (s *Server) serveMediaBatchEnrich(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.enrichMu.Lock()
		st := s.enrichStatus
		s.enrichMu.Unlock()
		writeJSON(w, st)
	case http.MethodPost:
		if !s.enforceAdminProfile(w, r) {
			return
		}
		if s.mediaLibrary == nil {
			http.Error(w, "Media library is unavailable", http.StatusServiceUnavailable)
			return
		}
		s.enrichMu.Lock()
		if s.enrichStatus.Running {
			st := s.enrichStatus
			s.enrichMu.Unlock()
			writeJSON(w, st)
			return
		}
		// Collect stored video items missing Chinese sidecar subtitles.
		s.mediaLibrary.mu.Lock()
		targets := make([]mediaLibraryItem, 0)
		for _, raw := range s.mediaLibrary.items {
			if raw.DeleteState == "deleted" {
				continue
			}
			it := s.mediaLibrary.describeStorage(raw)
			if it.StorageState != "stored" || it.MediaType != "video" {
				continue
			}
			if !itemHasChineseSidecar(it) {
				targets = append(targets, it)
			}
		}
		s.mediaLibrary.mu.Unlock()

		s.enrichStatus = batchEnrichStatus{
			Running:   len(targets) > 0,
			Total:     len(targets),
			StartedAt: time.Now().Unix(),
		}
		if len(targets) == 0 {
			s.enrichStatus.FinishedAt = time.Now().Unix()
		}
		snapshot := s.enrichStatus
		s.enrichMu.Unlock()

		if len(targets) > 0 {
			s.recordAudit(r, "batch_enrich_subtitles", map[string]any{"total": len(targets)})
			go s.runBatchEnrichSubtitles(targets)
		}
		writeJSON(w, snapshot)
	default:
		methodError(w, "GET, POST")
	}
}

func (s *Server) runBatchEnrichSubtitles(targets []mediaLibraryItem) {
	ctx := context.Background()
	for _, it := range targets {
		hadBefore := itemHasChineseSidecar(it)
		if !hadBefore {
			s.autoFetchChineseSubtitle(ctx, it.ID, 0)
		}
		hasAfter := itemHasChineseSidecar(it)
		s.enrichMu.Lock()
		s.enrichStatus.Processed++
		s.enrichStatus.LastItem = it.FileName
		if !hadBefore && hasAfter {
			s.enrichStatus.Succeeded++
		} else {
			s.enrichStatus.Skipped++
		}
		s.enrichMu.Unlock()
	}
	s.enrichMu.Lock()
	s.enrichStatus.Running = false
	s.enrichStatus.FinishedAt = time.Now().Unix()
	s.enrichMu.Unlock()
}
