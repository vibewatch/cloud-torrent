package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"
)

const maxTransferHistoryEntries = 500

type transferHistoryEntry struct {
	ID          string  `json:"id"`
	InfoHash    string  `json:"infoHash"`
	Name        string  `json:"name"`
	Protocol    string  `json:"protocol,omitempty"`
	Size        int64   `json:"size"`
	DurationSec int64   `json:"durationSec,omitempty"`
	AvgSpeedBps float64 `json:"avgSpeedBps,omitempty"`
	Outcome     string  `json:"outcome"` // "completed" | "failed" | "replaced" | "cancelled"
	Detail      string  `json:"detail,omitempty"`
	FinishedAt  int64   `json:"finishedAt"`
}

func (s *Server) transferHistoryPath() string {
	return s.stateFilePath("transfer-history.json")
}

func (s *Server) ensureTransferHistoryLoadedLocked() {
	if s.transferHistoryLoaded {
		return
	}
	s.transferHistoryLoaded = true
	p := s.transferHistoryPath()
	if p == "" {
		return
	}
	if data, err := os.ReadFile(p); err == nil {
		var list []transferHistoryEntry
		if json.Unmarshal(data, &list) == nil {
			s.transferHistory = list
		}
	}
}

func (s *Server) saveTransferHistoryLocked() error {
	return writeAtomicStateJSON(s.transferHistoryPath(), s.transferHistory)
}

func (s *Server) recordTransferHistory(entry transferHistoryEntry) {
	if strings.TrimSpace(entry.Name) == "" && strings.TrimSpace(entry.InfoHash) == "" {
		return
	}
	if entry.ID == "" {
		buf := make([]byte, 6)
		_, _ = rand.Read(buf)
		entry.ID = "th_" + hex.EncodeToString(buf)
	}
	if entry.FinishedAt == 0 {
		entry.FinishedAt = time.Now().Unix()
	}
	if entry.Outcome == "" {
		entry.Outcome = "completed"
	}
	s.transferHistoryMu.Lock()
	defer s.transferHistoryMu.Unlock()
	s.ensureTransferHistoryLoadedLocked()
	// Deduplicate identical (infoHash, outcome) within the last 5 minutes.
	for i := len(s.transferHistory) - 1; i >= 0 && i >= len(s.transferHistory)-20; i-- {
		prev := s.transferHistory[i]
		if prev.InfoHash != "" && prev.InfoHash == entry.InfoHash && prev.Outcome == entry.Outcome &&
			entry.FinishedAt-prev.FinishedAt < 300 {
			return
		}
	}
	s.transferHistory = append(s.transferHistory, entry)
	if len(s.transferHistory) > maxTransferHistoryEntries {
		s.transferHistory = s.transferHistory[len(s.transferHistory)-maxTransferHistoryEntries:]
	}
	_ = s.saveTransferHistoryLocked()
}

func (s *Server) serveTransferHistoryAPI(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		wantOutcome := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("outcome")))
		s.transferHistoryMu.Lock()
		s.ensureTransferHistoryLoadedLocked()
		out := make([]transferHistoryEntry, 0, len(s.transferHistory))
		for i := len(s.transferHistory) - 1; i >= 0; i-- {
			it := s.transferHistory[i]
			if wantOutcome != "" && strings.ToLower(it.Outcome) != wantOutcome {
				continue
			}
			out = append(out, it)
		}
		s.transferHistoryMu.Unlock()
		writeJSON(w, map[string]any{"items": out, "total": len(out)})
	case http.MethodDelete:
		if !s.enforceAdminProfile(w, r) {
			return
		}
		s.transferHistoryMu.Lock()
		s.transferHistoryLoaded = true
		s.transferHistory = nil
		_ = s.saveTransferHistoryLocked()
		s.transferHistoryMu.Unlock()
		s.recordAudit(r, "clear_transfer_history", nil)
		writeJSON(w, map[string]any{"ok": true})
	default:
		methodError(w, "GET, DELETE")
	}
}
