package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const defaultProfileID = "default"

var validProfileIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,40}$`)

type userProfile struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Avatar    string `json:"avatar"`
	Role      string `json:"role"` // "admin" | "viewer" | "kid"
	PinSalt   string `json:"pinSalt,omitempty"`
	PinHash   string `json:"pinHash,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}

type publicUserProfile struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Avatar    string `json:"avatar"`
	Role      string `json:"role"`
	HasPin    bool   `json:"hasPin"`
	CreatedAt int64  `json:"createdAt"`
}

func (p userProfile) toPublic() publicUserProfile {
	return publicUserProfile{
		ID:        p.ID,
		Name:      p.Name,
		Avatar:    p.Avatar,
		Role:      p.Role,
		HasPin:    p.PinHash != "",
		CreatedAt: p.CreatedAt,
	}
}

func hashProfilePIN(salt, pin string) string {
	sum := sha256.Sum256([]byte(salt + ":" + pin))
	return hex.EncodeToString(sum[:])
}

func profileIDFromRequest(r *http.Request) string {
	raw := strings.TrimSpace(r.Header.Get("X-Profile-Id"))
	if raw == "" {
		raw = strings.TrimSpace(r.URL.Query().Get("profile"))
	}
	if raw == "" || !validProfileIDPattern.MatchString(raw) {
		return defaultProfileID
	}
	return raw
}

func (s *Server) profilesFilePath() string {
	dir := stateDirectory(s.ConfigPath)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "profiles.json")
}

func (s *Server) ensureProfilesLoadedLocked() {
	if s.profilesLoaded {
		return
	}
	s.profilesLoaded = true
	s.profiles = map[string]userProfile{
		defaultProfileID: {
			ID:        defaultProfileID,
			Name:      "Admin",
			Avatar:    "🎬",
			Role:      "admin",
			CreatedAt: 1,
		},
	}
	p := s.profilesFilePath()
	if p == "" {
		return
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var list []userProfile
	if json.Unmarshal(data, &list) != nil {
		return
	}
	for _, item := range list {
		if validProfileIDPattern.MatchString(item.ID) {
			if item.Role != "admin" && item.Role != "viewer" && item.Role != "kid" {
				item.Role = "viewer"
			}
			s.profiles[item.ID] = item
		}
	}
	if _, ok := s.profiles[defaultProfileID]; !ok {
		s.profiles[defaultProfileID] = userProfile{
			ID:        defaultProfileID,
			Name:      "Admin",
			Avatar:    "🎬",
			Role:      "admin",
			CreatedAt: 1,
		}
	}
}

func (s *Server) saveProfilesLocked() error {
	p := s.profilesFilePath()
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	list := make([]userProfile, 0, len(s.profiles))
	for _, item := range s.profiles {
		list = append(list, item)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].ID == defaultProfileID {
			return true
		}
		if list[j].ID == defaultProfileID {
			return false
		}
		return list[i].CreatedAt < list[j].CreatedAt
	})
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicStateFile(p, data)
}

func (s *Server) activeProfileRole(r *http.Request) string {
	id := profileIDFromRequest(r)
	if id == defaultProfileID {
		return "admin"
	}
	s.profilesMu.Lock()
	defer s.profilesMu.Unlock()
	s.ensureProfilesLoadedLocked()
	if p, ok := s.profiles[id]; ok {
		return p.Role
	}
	return "admin"
}

func (s *Server) enforceAdminProfile(w http.ResponseWriter, r *http.Request) bool {
	if s.activeProfileRole(r) == "admin" {
		return true
	}
	http.Error(w, "This profile does not have permission for administrative actions", http.StatusForbidden)
	return false
}

func (s *Server) serveProfilesAPI(w http.ResponseWriter, r *http.Request, sub string) {
	switch {
	case sub == "":
		switch r.Method {
		case http.MethodGet:
			s.profilesMu.Lock()
			s.ensureProfilesLoadedLocked()
			list := make([]publicUserProfile, 0, len(s.profiles))
			for _, item := range s.profiles {
				list = append(list, item.toPublic())
			}
			s.profilesMu.Unlock()
			sort.Slice(list, func(i, j int) bool {
				if list[i].ID == defaultProfileID {
					return true
				}
				if list[j].ID == defaultProfileID {
					return false
				}
				return list[i].CreatedAt < list[j].CreatedAt
			})
			writeJSON(w, map[string]any{
				"activeId": profileIDFromRequest(r),
				"profiles": list,
			})
		case http.MethodPost:
			if !s.enforceAdminProfile(w, r) {
				return
			}
			var req struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				Avatar   string `json:"avatar"`
				Role     string `json:"role"`
				Pin      string `json:"pin"`
				ClearPin bool   `json:"clearPin"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
				http.Error(w, "Invalid profile payload", http.StatusBadRequest)
				return
			}
			name := strings.TrimSpace(req.Name)
			if name == "" || len(name) > 48 {
				http.Error(w, "Profile name must be 1-48 characters", http.StatusBadRequest)
				return
			}
			role := strings.TrimSpace(req.Role)
			if role == "" {
				role = "viewer"
			}
			if role != "admin" && role != "viewer" && role != "kid" {
				http.Error(w, "Role must be admin, viewer, or kid", http.StatusBadRequest)
				return
			}
			avatar := strings.TrimSpace(req.Avatar)
			if avatar == "" {
				avatar = "🍿"
			}
			id := strings.TrimSpace(req.ID)
			if id == "" {
				buf := make([]byte, 6)
				_, _ = rand.Read(buf)
				id = "p_" + hex.EncodeToString(buf)
			}
			if !validProfileIDPattern.MatchString(id) {
				http.Error(w, "Invalid profile ID", http.StatusBadRequest)
				return
			}
			if id == defaultProfileID {
				role = "admin"
			}
			s.profilesMu.Lock()
			s.ensureProfilesLoadedLocked()
			existing := s.profiles[id]
			if existing.CreatedAt == 0 {
				existing.CreatedAt = time.Now().Unix()
			}
			existing.ID = id
			existing.Name = name
			existing.Avatar = avatar
			existing.Role = role
			if req.ClearPin {
				existing.PinSalt = ""
				existing.PinHash = ""
			} else if strings.TrimSpace(req.Pin) != "" {
				saltBuf := make([]byte, 12)
				_, _ = rand.Read(saltBuf)
				salt := hex.EncodeToString(saltBuf)
				existing.PinSalt = salt
				existing.PinHash = hashProfilePIN(salt, strings.TrimSpace(req.Pin))
			}
			s.profiles[id] = existing
			err := s.saveProfilesLocked()
			s.profilesMu.Unlock()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, map[string]any{"profile": existing.toPublic()})
		default:
			methodError(w, "GET, POST")
		}
	case strings.HasSuffix(sub, "/verify"):
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		id := strings.TrimSuffix(sub, "/verify")
		var req struct {
			Pin string `json:"pin"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		s.profilesMu.Lock()
		s.ensureProfilesLoadedLocked()
		p, ok := s.profiles[id]
		s.profilesMu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		valid := p.PinHash == ""
		if !valid {
			candidate := hashProfilePIN(p.PinSalt, strings.TrimSpace(req.Pin))
			valid = subtle.ConstantTimeCompare([]byte(candidate), []byte(p.PinHash)) == 1
		}
		if !valid {
			http.Error(w, "Incorrect PIN", http.StatusForbidden)
			return
		}
		writeJSON(w, map[string]any{"ok": true, "profile": p.toPublic()})
	default:
		if r.Method != http.MethodDelete {
			methodError(w, "DELETE")
			return
		}
		if !s.enforceAdminProfile(w, r) {
			return
		}
		id := strings.Trim(sub, "/")
		if id == "" || id == defaultProfileID {
			http.Error(w, "Cannot delete the default admin profile", http.StatusBadRequest)
			return
		}
		s.profilesMu.Lock()
		s.ensureProfilesLoadedLocked()
		if _, ok := s.profiles[id]; !ok {
			s.profilesMu.Unlock()
			http.NotFound(w, r)
			return
		}
		delete(s.profiles, id)
		_ = s.saveProfilesLocked()
		s.profilesMu.Unlock()
		if p := s.watchHistoryFilePathFor(id); p != "" {
			_ = os.Remove(p)
		}
		writeJSON(w, map[string]any{"deleted": id})
	}
}
