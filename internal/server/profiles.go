package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultProfileID         = "default"
	profileSessionCookieName = "ct_profile"
	profileTokenHeaderName   = "X-Profile-Token"
	profileTokenTTL          = 7 * 24 * time.Hour
	profilePinFailWindow     = 5 * time.Minute
	profilePinMaxFails       = 5
)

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

func verifyProfilePIN(p userProfile, candidate string) bool {
	if p.PinHash == "" {
		return true
	}
	if strings.HasPrefix(p.PinHash, pbkdf2SchemePrefix) {
		return verifyPasswordSecret(p.PinHash, candidate)
	}
	// Backwards-compatible verification for legacy salted SHA-256 PINs.
	got := hashProfilePIN(p.PinSalt, candidate)
	return subtle.ConstantTimeCompare([]byte(got), []byte(p.PinHash)) == 1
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

func (s *Server) signProfileToken(profileID, role string, expiresAt int64) string {
	payload := "profile|" + profileID + "|" + role + "|" + strconv.FormatInt(expiresAt, 10)
	mac := hmac.New(sha256.New, s.sessionSecret())
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString([]byte(payload + "|" + sig))
}

func (s *Server) verifyProfileTokenValue(rawToken string) (profileID string, role string, ok bool) {
	trimmed := strings.TrimSpace(rawToken)
	if trimmed == "" {
		return "", "", false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(trimmed)
	if err != nil {
		return "", "", false
	}
	parts := strings.Split(string(decoded), "|")
	if len(parts) != 5 || parts[0] != "profile" {
		return "", "", false
	}
	pid, pRole, expStr, gotSig := parts[1], parts[2], parts[3], parts[4]
	if !validProfileIDPattern.MatchString(pid) {
		return "", "", false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() >= exp {
		return "", "", false
	}
	mac := hmac.New(sha256.New, s.sessionSecret())
	mac.Write([]byte("profile|" + pid + "|" + pRole + "|" + expStr))
	wantSig := hex.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(gotSig), []byte(wantSig)) != 1 {
		return "", "", false
	}
	return pid, pRole, true
}

func (s *Server) verifyProfileToken(r *http.Request) (profileID string, role string, ok bool) {
	if hdr := strings.TrimSpace(r.Header.Get(profileTokenHeaderName)); hdr != "" {
		if pid, pRole, valid := s.verifyProfileTokenValue(hdr); valid {
			return pid, pRole, true
		}
	}
	if cookie, err := r.Cookie(profileSessionCookieName); err == nil && cookie != nil && cookie.Value != "" {
		if pid, pRole, valid := s.verifyProfileTokenValue(cookie.Value); valid {
			return pid, pRole, true
		}
	}
	return "", "", false
}

func (s *Server) profileIDFromRequest(r *http.Request) string {
	if tokID, _, ok := s.verifyProfileToken(r); ok {
		explicit := strings.TrimSpace(r.Header.Get("X-Profile-Id"))
		if explicit == "" {
			explicit = strings.TrimSpace(r.URL.Query().Get("profile"))
		}
		if explicit == "" || explicit == tokID {
			return tokID
		}
	}
	return profileIDFromRequest(r)
}

func (s *Server) isProfilePinRateLimited(key string, now time.Time) (bool, int) {
	s.authSecMu.Lock()
	defer s.authSecMu.Unlock()
	if s.profilePinFailures == nil {
		return false, 0
	}
	cutoff := now.Add(-profilePinFailWindow)
	entries := s.profilePinFailures[key]
	kept := entries[:0]
	for _, ts := range entries {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) == 0 {
		delete(s.profilePinFailures, key)
		return false, 0
	}
	s.profilePinFailures[key] = kept
	if len(kept) >= profilePinMaxFails {
		retryAfter := int(kept[0].Add(profilePinFailWindow).Sub(now).Seconds())
		if retryAfter < 1 {
			retryAfter = 1
		}
		return true, retryAfter
	}
	return false, 0
}

func (s *Server) recordProfilePinFailure(key string, now time.Time) {
	s.authSecMu.Lock()
	defer s.authSecMu.Unlock()
	if s.profilePinFailures == nil {
		s.profilePinFailures = make(map[string][]time.Time)
	}
	cutoff := now.Add(-profilePinFailWindow)
	if len(s.profilePinFailures) >= authFailMaxTrackedIPs {
		for k, list := range s.profilePinFailures {
			if len(list) == 0 || !list[len(list)-1].After(cutoff) {
				delete(s.profilePinFailures, k)
			}
		}
	}
	entries := s.profilePinFailures[key]
	kept := entries[:0]
	for _, ts := range entries {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	s.profilePinFailures[key] = kept
}

func (s *Server) clearProfilePinFailures(key string) {
	s.authSecMu.Lock()
	defer s.authSecMu.Unlock()
	delete(s.profilePinFailures, key)
}

func (s *Server) profilesFilePath() string {
	return s.stateFilePath("profiles.json")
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
	return writeAtomicStateJSON(p, list)
}

func (s *Server) activeProfileRole(r *http.Request) string {
	s.profilesMu.Lock()
	defer s.profilesMu.Unlock()
	s.ensureProfilesLoadedLocked()

	explicit := strings.TrimSpace(r.Header.Get("X-Profile-Id"))
	if explicit == "" {
		explicit = strings.TrimSpace(r.URL.Query().Get("profile"))
	}
	// If an invalid/unrecognized profile ID was explicitly passed, fail closed.
	if explicit != "" && !validProfileIDPattern.MatchString(explicit) {
		return "viewer"
	}

	tokID, _, hasToken := s.verifyProfileToken(r)
	if hasToken {
		tokProfile, exists := s.profiles[tokID]
		if !exists {
			return "viewer"
		}
		// Prevent a signed non-admin session (e.g. HttpOnly kid/viewer cookie)
		// from elevating to admin merely by stripping or spoofing X-Profile-Id.
		if tokProfile.Role != "admin" {
			return tokProfile.Role
		}
		if explicit == "" || explicit == tokID {
			return tokProfile.Role
		}
	}

	id := explicit
	if id == "" {
		id = defaultProfileID
	}
	p, ok := s.profiles[id]
	if !ok {
		// Never default unknown profile IDs to admin.
		return "viewer"
	}
	if p.Role == "admin" && p.PinHash != "" {
		// PIN-protected admin profiles strictly require a signed profile token.
		return "viewer"
	}
	return p.Role
}

func (s *Server) enforceAdminProfile(w http.ResponseWriter, r *http.Request) bool {
	if s.effectivePrincipal(r).isAdmin() {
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
				hashed, hashErr := HashPasswordPBKDF2(strings.TrimSpace(req.Pin))
				if hashErr != nil {
					s.profilesMu.Unlock()
					http.Error(w, "Unable to hash PIN", http.StatusInternalServerError)
					return
				}
				existing.PinSalt = ""
				existing.PinHash = hashed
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
		if !validProfileIDPattern.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		rateKey := s.clientIP(r) + "|" + id
		if blocked, retryAfter := s.isProfilePinRateLimited(rateKey, time.Now()); blocked {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			http.Error(w, "Too many incorrect PIN attempts; try again later", http.StatusTooManyRequests)
			return
		}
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
		valid := verifyProfilePIN(p, strings.TrimSpace(req.Pin))
		if !valid {
			s.recordProfilePinFailure(rateKey, time.Now())
			s.recordAudit(r, "profile_pin_failed", map[string]any{"profileId": id})
			http.Error(w, "Incorrect PIN", http.StatusForbidden)
			return
		}
		s.clearProfilePinFailures(rateKey)
		exp := time.Now().Add(profileTokenTTL)
		token := s.signProfileToken(p.ID, p.Role, exp.Unix())
		http.SetCookie(w, &http.Cookie{
			Name:     profileSessionCookieName,
			Value:    token,
			Path:     "/",
			Expires:  exp,
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			Secure:   s.isRequestHTTPS(r),
		})
		writeJSON(w, map[string]any{"ok": true, "profile": p.toPublic(), "token": token})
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
