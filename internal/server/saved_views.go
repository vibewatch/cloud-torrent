package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const maxSavedViewsPerProfile = 64

type savedFilterView struct {
	ID        string         `json:"id"`
	Scope     string         `json:"scope"` // "discovery" | "library"
	Name      string         `json:"name"`
	Filters   map[string]any `json:"filters"`
	Sort      string         `json:"sort,omitempty"`
	CreatedAt int64          `json:"createdAt"`
	UpdatedAt int64          `json:"updatedAt"`
}

func (s *Server) savedViewsFilePath() string {
	dir := stateDirectory(s.ConfigPath)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "saved_views.json")
}

func (s *Server) ensureSavedViewsLoadedLocked() {
	if s.savedViewsLoaded {
		return
	}
	s.savedViewsLoaded = true
	s.savedViews = make(map[string][]savedFilterView)
	p := s.savedViewsFilePath()
	if p == "" {
		return
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var parsed map[string][]savedFilterView
	if json.Unmarshal(data, &parsed) == nil && parsed != nil {
		s.savedViews = parsed
	}
}

func (s *Server) saveSavedViewsLocked() error {
	p := s.savedViewsFilePath()
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.savedViews, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicStateFile(p, data)
}

func newSavedViewID() string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return "sv-" + hex.EncodeToString(buf[:])
}

func (s *Server) serveSavedViewsAPI(w http.ResponseWriter, r *http.Request, subpath string) {
	profileID := profileIDFromRequest(r)
	id := strings.TrimSpace(strings.TrimPrefix(subpath, "/"))

	switch r.Method {
	case http.MethodGet:
		scope := strings.TrimSpace(r.URL.Query().Get("scope"))
		s.savedViewsMu.Lock()
		s.ensureSavedViewsLoadedLocked()
		src := s.savedViews[profileID]
		out := make([]savedFilterView, 0, len(src))
		for _, v := range src {
			if scope != "" && v.Scope != scope {
				continue
			}
			out = append(out, v)
		}
		s.savedViewsMu.Unlock()
		sort.Slice(out, func(i, j int) bool {
			if out[i].CreatedAt != out[j].CreatedAt {
				return out[i].CreatedAt < out[j].CreatedAt
			}
			return out[i].Name < out[j].Name
		})
		writeJSON(w, map[string]any{"items": out, "profileId": profileID})

	case http.MethodPost:
		var req struct {
			ID      string         `json:"id"`
			Scope   string         `json:"scope"`
			Name    string         `json:"name"`
			Filters map[string]any `json:"filters"`
			Sort    string         `json:"sort"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&req); err != nil {
			http.Error(w, "Invalid saved view payload", http.StatusBadRequest)
			return
		}
		req.Scope = strings.TrimSpace(req.Scope)
		if req.Scope != "discovery" && req.Scope != "library" {
			http.Error(w, "Scope must be 'discovery' or 'library'", http.StatusBadRequest)
			return
		}
		req.Name = strings.TrimSpace(req.Name)
		if req.Name == "" || len([]rune(req.Name)) > 60 {
			http.Error(w, "View name must be 1 to 60 characters", http.StatusBadRequest)
			return
		}
		if req.Filters == nil {
			req.Filters = map[string]any{}
		}
		now := time.Now().Unix()

		s.savedViewsMu.Lock()
		s.ensureSavedViewsLoadedLocked()
		list := s.savedViews[profileID]
		targetID := strings.TrimSpace(req.ID)
		if targetID == "" {
			targetID = id
		}
		var saved savedFilterView
		updated := false
		if targetID != "" {
			for i := range list {
				if list[i].ID == targetID && list[i].Scope == req.Scope {
					list[i].Name = req.Name
					list[i].Filters = req.Filters
					list[i].Sort = strings.TrimSpace(req.Sort)
					list[i].UpdatedAt = now
					saved = list[i]
					updated = true
					break
				}
			}
		}
		if !updated {
			if len(list) >= maxSavedViewsPerProfile {
				s.savedViewsMu.Unlock()
				http.Error(w, "Maximum number of saved views reached", http.StatusBadRequest)
				return
			}
			saved = savedFilterView{
				ID:        newSavedViewID(),
				Scope:     req.Scope,
				Name:      req.Name,
				Filters:   req.Filters,
				Sort:      strings.TrimSpace(req.Sort),
				CreatedAt: now,
				UpdatedAt: now,
			}
			list = append(list, saved)
		}
		s.savedViews[profileID] = list
		err := s.saveSavedViewsLocked()
		s.savedViewsMu.Unlock()
		if err != nil {
			http.Error(w, "Unable to save view", http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"item": saved})

	case http.MethodDelete:
		if id == "" {
			id = strings.TrimSpace(r.URL.Query().Get("id"))
		}
		if id == "" {
			http.Error(w, "Missing saved view ID", http.StatusBadRequest)
			return
		}
		s.savedViewsMu.Lock()
		s.ensureSavedViewsLoadedLocked()
		list := s.savedViews[profileID]
		next := make([]savedFilterView, 0, len(list))
		found := false
		for _, v := range list {
			if v.ID == id {
				found = true
				continue
			}
			next = append(next, v)
		}
		if !found {
			s.savedViewsMu.Unlock()
			http.Error(w, "Saved view not found", http.StatusNotFound)
			return
		}
		s.savedViews[profileID] = next
		err := s.saveSavedViewsLocked()
		s.savedViewsMu.Unlock()
		if err != nil {
			http.Error(w, "Unable to delete saved view", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)

	default:
		methodError(w, "GET, POST, DELETE")
	}
}
