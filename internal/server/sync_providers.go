package server

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type syncProvidersConfig struct {
	TraktClientID     string `json:"traktClientId,omitempty"`
	TraktAccessToken  string `json:"traktAccessToken,omitempty"`
	TraktAutoScrobble bool   `json:"traktAutoScrobble,omitempty"`
	DoubanUserID      string `json:"doubanUserId,omitempty"`
	LastSyncAt        int64  `json:"lastSyncAt,omitempty"`
}

func (s *Server) syncConfigPath() string {
	dir := stateDirectory(s.ConfigPath)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "sync-providers.json")
}

func (s *Server) loadSyncConfigLocked() syncProvidersConfig {
	if s.syncConfigLoaded {
		return s.syncConfig
	}
	s.syncConfigLoaded = true
	p := s.syncConfigPath()
	if p == "" {
		return s.syncConfig
	}
	if data, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(data, &s.syncConfig)
	}
	return s.syncConfig
}

func (s *Server) saveSyncConfigLocked(cfg syncProvidersConfig) error {
	s.syncConfig = cfg
	s.syncConfigLoaded = true
	p := s.syncConfigPath()
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicStateFile(p, data)
}

func buildTraktHistoryPayload(items []watchHistoryItem) map[string]any {
	movies := make([]map[string]any, 0)
	for _, it := range items {
		if !it.Completed || strings.TrimSpace(it.Title) == "" {
			continue
		}
		entry := map[string]any{
			"title": it.Title,
		}
		if it.UpdatedAt > 0 {
			entry["watched_at"] = time.Unix(it.UpdatedAt, 0).UTC().Format(time.RFC3339)
		}
		movies = append(movies, entry)
	}
	return map[string]any{"movies": movies}
}

func (s *Server) serveSyncAPI(w http.ResponseWriter, r *http.Request, sub string) {
	switch sub {
	case "config":
		switch r.Method {
		case http.MethodGet:
			s.syncMu.Lock()
			cfg := s.loadSyncConfigLocked()
			s.syncMu.Unlock()
			writeJSON(w, map[string]any{
				"traktClientId":     cfg.TraktClientID,
				"traktConnected":    cfg.TraktClientID != "" && cfg.TraktAccessToken != "",
				"traktAutoScrobble": cfg.TraktAutoScrobble,
				"doubanUserId":      cfg.DoubanUserID,
				"lastSyncAt":        cfg.LastSyncAt,
			})
		case http.MethodPost:
			if !s.enforceAdminProfile(w, r) {
				return
			}
			var req struct {
				TraktClientID     *string `json:"traktClientId"`
				TraktAccessToken  *string `json:"traktAccessToken"`
				TraktAutoScrobble *bool   `json:"traktAutoScrobble"`
				DoubanUserID      *string `json:"doubanUserId"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&req); err != nil {
				http.Error(w, "Invalid sync config payload", http.StatusBadRequest)
				return
			}
			s.syncMu.Lock()
			cfg := s.loadSyncConfigLocked()
			if req.TraktClientID != nil {
				cfg.TraktClientID = strings.TrimSpace(*req.TraktClientID)
			}
			if req.TraktAccessToken != nil {
				cfg.TraktAccessToken = strings.TrimSpace(*req.TraktAccessToken)
			}
			if req.TraktAutoScrobble != nil {
				cfg.TraktAutoScrobble = *req.TraktAutoScrobble
			}
			if req.DoubanUserID != nil {
				cfg.DoubanUserID = strings.TrimSpace(*req.DoubanUserID)
			}
			err := s.saveSyncConfigLocked(cfg)
			s.syncMu.Unlock()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, map[string]any{
				"ok":             true,
				"traktConnected": cfg.TraktClientID != "" && cfg.TraktAccessToken != "",
			})
		default:
			methodError(w, "GET, POST")
		}
	case "trakt/push":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		s.syncMu.Lock()
		cfg := s.loadSyncConfigLocked()
		s.syncMu.Unlock()
		if cfg.TraktClientID == "" || cfg.TraktAccessToken == "" {
			http.Error(w, "Configure Trakt Client ID and Access Token first", http.StatusBadRequest)
			return
		}
		items := s.listWatchHistoryFor(profileIDFromRequest(r))
		payload := buildTraktHistoryPayload(items)
		raw, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "https://api.trakt.tv/sync/history", bytes.NewReader(raw))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("trakt-api-version", "2")
		req.Header.Set("trakt-api-key", cfg.TraktClientID)
		req.Header.Set("Authorization", "Bearer "+cfg.TraktAccessToken)
		client := s.remote
		if client == nil {
			client = &http.Client{Timeout: 15 * time.Second}
		}
		resp, err := client.Do(req)
		if err != nil {
			http.Error(w, "Trakt sync failed: "+err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if resp.StatusCode >= 400 {
			http.Error(w, fmt.Sprintf("Trakt returned %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody))), http.StatusBadGateway)
			return
		}
		s.syncMu.Lock()
		cfg.LastSyncAt = time.Now().Unix()
		_ = s.saveSyncConfigLocked(cfg)
		s.syncMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(respBody)
	case "export/csv":
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		items := s.listWatchHistoryFor(profileIDFromRequest(r))
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="cloud-torrent-watch-history.csv"`)
		// UTF-8 BOM so Douban / Excel opens Chinese titles cleanly.
		_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{"Title", "Series", "Season", "Episode", "Completed", "Favorite", "PositionSec", "DurationSec", "UpdatedAt"})
		for _, it := range items {
			_ = cw.Write([]string{
				it.Title,
				it.SeriesTitle,
				strconv.Itoa(it.Season),
				strconv.Itoa(it.Episode),
				strconv.FormatBool(it.Completed),
				strconv.FormatBool(it.Favorite),
				fmt.Sprintf("%.1f", it.Position),
				fmt.Sprintf("%.1f", it.Duration),
				time.Unix(it.UpdatedAt, 0).UTC().Format(time.RFC3339),
			})
		}
		cw.Flush()
	case "import/csv":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			http.Error(w, "Failed to read CSV body", http.StatusBadRequest)
			return
		}
		raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
		cr := csv.NewReader(bytes.NewReader(raw))
		cr.FieldsPerRecord = -1
		rows, err := cr.ReadAll()
		if err != nil || len(rows) < 2 {
			http.Error(w, "Provide a valid CSV with header and at least one row", http.StatusBadRequest)
			return
		}
		header := rows[0]
		colTitle, colYear, colKind, colDone := -1, -1, -1, -1
		for i, h := range header {
			key := strings.ToLower(strings.TrimSpace(h))
			switch {
			case key == "title" || key == "name" || key == "标题" || key == "片名":
				colTitle = i
			case key == "year" || key == "年份":
				colYear = i
			case key == "kind" || key == "type" || key == "类型":
				colKind = i
			case key == "completed" || key == "watched" || key == "status" || key == "状态":
				colDone = i
			}
		}
		if colTitle < 0 {
			http.Error(w, "CSV must contain a Title / Name / 标题 column", http.StatusBadRequest)
			return
		}
		importedWatchlist := 0
		importedHistory := 0
		pid := profileIDFromRequest(r)
		for _, row := range rows[1:] {
			if colTitle >= len(row) {
				continue
			}
			title := strings.TrimSpace(row[colTitle])
			if title == "" {
				continue
			}
			done := false
			if colDone >= 0 && colDone < len(row) {
				v := strings.ToLower(strings.TrimSpace(row[colDone]))
				done = v == "true" || v == "1" || v == "watched" || v == "看过" || v == "已看"
			}
			if done {
				key := "import:" + strings.ToLower(title)
				s.watchHistoryMu.Lock()
				m := s.watchHistoryMapLocked(pid)
				m[key] = watchHistoryItem{
					Key:       key,
					Title:     title,
					Completed: true,
					UpdatedAt: time.Now().Unix(),
				}
				_ = s.saveWatchHistoryForLocked(pid)
				s.watchHistoryMu.Unlock()
				importedHistory++
			} else {
				yearNum := 0
				if colYear >= 0 && colYear < len(row) {
					if y, err := strconv.Atoi(strings.TrimSpace(row[colYear])); err == nil {
						yearNum = y
					}
				}
				kind := "movie"
				if colKind >= 0 && colKind < len(row) && strings.Contains(strings.ToLower(row[colKind]), "series") {
					kind = "series"
				}
				id := "csv:" + strings.ToLower(title)
				if yearNum > 0 {
					id += ":" + strconv.Itoa(yearNum)
				}
				s.watchlistMu.Lock()
				s.ensureWatchlistLoadedLocked()
				if _, exists := s.watchlist[id]; !exists {
					s.watchlist[id] = watchlistItem{
						ID:        id,
						CatalogID: id,
						Kind:      kind,
						Name:      title,
						Year:      yearNum,
						CreatedAt: time.Now().UTC().Format(time.RFC3339),
					}
					_ = s.saveWatchlistLocked()
					importedWatchlist++
				}
				s.watchlistMu.Unlock()
			}
		}
		writeJSON(w, map[string]any{
			"ok":                true,
			"importedWatchlist": importedWatchlist,
			"importedHistory":   importedHistory,
		})
	default:
		http.NotFound(w, r)
	}
}
