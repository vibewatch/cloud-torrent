package server

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"
)

type batchImportReadyEntry struct {
	ItemID    string   `json:"itemId"`
	Title     string   `json:"title"`
	FileName  string   `json:"fileName"`
	Source    string   `json:"source"`
	Target    string   `json:"target"`
	Category  string   `json:"category"`
	Size      int64    `json:"size"`
	Token     string   `json:"token"`
	Subtitles []string `json:"subtitles,omitempty"`
}

type batchImportSkippedEntry struct {
	ItemID   string `json:"itemId"`
	FileName string `json:"fileName"`
	Source   string `json:"source"`
	Kind     string `json:"kind"` // "conflict" | "blocked" | "unresolved"
	Reason   string `json:"reason"`
}

func classifyBatchSkipKind(reason string) string {
	rl := strings.ToLower(reason)
	if strings.Contains(rl, "exists") || strings.Contains(rl, "conflict") || strings.Contains(rl, "collision") || strings.Contains(rl, "duplicate") {
		return "conflict"
	}
	if strings.Contains(rl, "blocked") || strings.Contains(rl, "busy") || strings.Contains(rl, "active transfer") {
		return "blocked"
	}
	return "unresolved"
}

func (s *Server) serveMediaBatchImport(w http.ResponseWriter, r *http.Request, action string) {
	if s.mediaLibrary == nil {
		http.Error(w, "Media library is unavailable", http.StatusServiceUnavailable)
		return
	}
	switch action {
	case "preview":
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		cfg := s.engine.Config()
		if strings.TrimSpace(cfg.DefaultMediaDirectory) == "" {
			http.Error(w, "Configure a default media library folder first", http.StatusBadRequest)
			return
		}
		s.mediaLibrary.mu.Lock()
		staged := make([]mediaLibraryItem, 0)
		for _, raw := range s.mediaLibrary.items {
			if raw.DeleteState == "deleted" || raw.ImportRequested || raw.Archive != nil {
				continue
			}
			item := s.mediaLibrary.describeStorage(raw)
			if item.StorageState != "staged" || item.MediaType != "video" {
				continue
			}
			staged = append(staged, item)
		}
		s.mediaLibrary.mu.Unlock()
		sort.Slice(staged, func(i, j int) bool { return staged[i].FileName < staged[j].FileName })

		ready := make([]batchImportReadyEntry, 0, len(staged))
		skipped := make([]batchImportSkippedEntry, 0)
		seenTargets := make(map[string]string)

		for _, item := range staged {
			if s.mediaLibrary.importBlocked(item) {
				skipped = append(skipped, batchImportSkippedEntry{
					ItemID: item.ID, FileName: item.FileName, Source: item.Path,
					Kind:   "blocked",
					Reason: "Import blocked (active transfer or busy file)",
				})
				continue
			}
			var plan mediaImportPlan
			if err := s.mediaLibrary.prepareImportUnit(item.ID, false, &plan, false, ""); err != nil {
				skipped = append(skipped, batchImportSkippedEntry{
					ItemID: item.ID, FileName: item.FileName, Source: item.Path,
					Kind:   classifyBatchSkipKind(err.Error()),
					Reason: err.Error(),
				})
				continue
			}
			if plan.Token == "" || len(plan.Files) == 0 {
				skipped = append(skipped, batchImportSkippedEntry{
					ItemID: item.ID, FileName: item.FileName, Source: item.Path,
					Kind:   "unresolved",
					Reason: "No eligible canonical destination",
				})
				continue
			}
			target := plan.Files[0].Target
			if prev, dup := seenTargets[target]; dup {
				skipped = append(skipped, batchImportSkippedEntry{
					ItemID: item.ID, FileName: item.FileName, Source: item.Path,
					Kind:   "conflict",
					Reason: "Duplicate target name with " + prev,
				})
				continue
			}
			seenTargets[target] = item.FileName
			subs := make([]string, 0, len(plan.Subtitles))
			for _, sub := range plan.Subtitles {
				subs = append(subs, sub.Target)
			}
			title := strings.TrimSpace(item.LibraryTitle)
			if title == "" {
				title = item.FileName
			}
			ready = append(ready, batchImportReadyEntry{
				ItemID:    item.ID,
				Title:     title,
				FileName:  item.FileName,
				Source:    item.Path,
				Target:    target,
				Category:  plan.Files[0].Category,
				Size:      item.Size,
				Token:     plan.Token,
				Subtitles: subs,
			})
		}

		conflicts, unresolved := 0, 0
		for _, sk := range skipped {
			if sk.Kind == "conflict" {
				conflicts++
			} else {
				unresolved++
			}
		}

		writeJSON(w, map[string]any{
			"ready":     ready,
			"skipped":   skipped,
			"previewAt": time.Now().Unix(),
			"counts": map[string]int{
				"ready":      len(ready),
				"conflicts":  conflicts,
				"unresolved": unresolved,
				"skipped":    len(skipped),
				"total":      len(ready) + len(skipped),
			},
		})
	case "confirm":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		if !s.enforceAdminProfile(w, r) {
			return
		}
		var req struct {
			Items []struct {
				ItemID string `json:"itemId"`
				Token  string `json:"token"`
			} `json:"items"`
			FetchSubtitles bool `json:"fetchSubtitles"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&req); err != nil {
			http.Error(w, "Invalid batch import payload", http.StatusBadRequest)
			return
		}
		if len(req.Items) == 0 {
			http.Error(w, "No items provided for batch import", http.StatusBadRequest)
			return
		}
		imported := make([]string, 0, len(req.Items))
		failed := make(map[string]string)
		stale := false
		seen := make(map[string]struct{}, len(req.Items))
		for _, entry := range req.Items {
			id := strings.TrimSpace(entry.ItemID)
			tok := strings.TrimSpace(entry.Token)
			if id == "" || tok == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			var plan mediaImportPlan
			if err := s.mediaLibrary.prepareImportUnit(id, false, &plan, true, tok); err != nil {
				msg := err.Error()
				failed[id] = msg
				if strings.Contains(strings.ToLower(msg), "preview") || strings.Contains(strings.ToLower(msg), "token") || strings.Contains(strings.ToLower(msg), "changed") {
					stale = true
				}
				continue
			}
			imported = append(imported, id)
			if req.FetchSubtitles {
				itemID := id
				go s.autoFetchChineseSubtitle(context.Background(), itemID, 2*time.Second)
			}
		}
		if len(imported) > 0 {
			s.recordAudit(r, "batch_import", map[string]any{"count": len(imported), "failed": len(failed)})
			if err := s.mediaLibrary.archiveCompleted(r.Context()); err != nil {
				log.Printf("[batch-import] archive error: %v", err)
			}
		}
		writeJSON(w, map[string]any{
			"imported": imported,
			"failed":   failed,
			"stale":    stale,
		})
	default:
		http.NotFound(w, r)
	}
}
