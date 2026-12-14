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
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	authSessionCookieName = "ct_session"
	authSessionTTL        = 7 * 24 * time.Hour
	authFailWindow        = 5 * time.Minute
	authFailMaxPerIP      = 10
	auditRingMax          = 200
)

type auditEvent struct {
	Time    string         `json:"time"`
	IP      string         `json:"ip"`
	Profile string         `json:"profile"`
	Action  string         `json:"action"`
	Detail  map[string]any `json:"detail,omitempty"`
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (s *Server) sessionSecret() []byte {
	s.authSecMu.Lock()
	defer s.authSecMu.Unlock()
	if len(s.sessionKey) > 0 {
		return s.sessionKey
	}
	// Derive deterministic key from configured auth + random runtime salt so
	// cookies remain unforgeable and invalidate automatically if password changes.
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	sum := sha256.Sum256(append([]byte(s.Auth+":"), buf...))
	s.sessionKey = sum[:]
	return s.sessionKey
}

func (s *Server) isAuthRateLimited(ip string, now time.Time) (bool, int) {
	s.authSecMu.Lock()
	defer s.authSecMu.Unlock()
	if s.authFailures == nil {
		return false, 0
	}
	cutoff := now.Add(-authFailWindow)
	entries := s.authFailures[ip]
	kept := entries[:0]
	for _, ts := range entries {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) == 0 {
		delete(s.authFailures, ip)
		return false, 0
	}
	s.authFailures[ip] = kept
	if len(kept) >= authFailMaxPerIP {
		retryAfter := int(kept[0].Add(authFailWindow).Sub(now).Seconds())
		if retryAfter < 1 {
			retryAfter = 1
		}
		return true, retryAfter
	}
	return false, 0
}

func (s *Server) recordAuthFailure(ip string, now time.Time) {
	s.authSecMu.Lock()
	defer s.authSecMu.Unlock()
	if s.authFailures == nil {
		s.authFailures = make(map[string][]time.Time)
	}
	cutoff := now.Add(-authFailWindow)
	entries := s.authFailures[ip]
	kept := entries[:0]
	for _, ts := range entries {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	s.authFailures[ip] = kept
}

func (s *Server) clearAuthFailures(ip string) {
	s.authSecMu.Lock()
	defer s.authSecMu.Unlock()
	delete(s.authFailures, ip)
}

func (s *Server) signSessionToken(user string, expiresAt int64) string {
	payload := user + "|" + strconv.FormatInt(expiresAt, 10)
	mac := hmac.New(sha256.New, s.sessionSecret())
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString([]byte(payload + "|" + sig))
}

func (s *Server) verifySessionCookie(r *http.Request) bool {
	if s.Auth == "" {
		return true
	}
	cookie, err := r.Cookie(authSessionCookieName)
	if err != nil || cookie == nil || cookie.Value == "" {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 {
		return false
	}
	user, expStr, gotSig := parts[0], parts[1], parts[2]
	wantUser, _, _ := strings.Cut(s.Auth, ":")
	if subtle.ConstantTimeCompare([]byte(user), []byte(wantUser)) != 1 {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() >= exp {
		return false
	}
	mac := hmac.New(sha256.New, s.sessionSecret())
	mac.Write([]byte(user + "|" + expStr))
	wantSig := hex.EncodeToString(mac.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(gotSig), []byte(wantSig)) == 1
}

func (s *Server) checkCredentials(user, password string) bool {
	if s.Auth == "" {
		return true
	}
	wantUser, wantPass, _ := strings.Cut(s.Auth, ":")
	a, b := sha256.Sum256([]byte(wantUser)), sha256.Sum256([]byte(user))
	c, d := sha256.Sum256([]byte(wantPass)), sha256.Sum256([]byte(password))
	return (subtle.ConstantTimeCompare(a[:], b[:]) & subtle.ConstantTimeCompare(c[:], d[:])) == 1
}

func (s *Server) serveAuthAPI(w http.ResponseWriter, r *http.Request, sub string) {
	switch sub {
	case "status":
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		authed := s.Auth == "" || s.verifySessionCookie(r)
		if !authed {
			u, p, ok := r.BasicAuth()
			authed = ok && s.checkCredentials(u, p)
		}
		writeJSON(w, map[string]any{
			"authEnabled":   s.Auth != "",
			"authenticated": authed,
			"cookieSession": s.verifySessionCookie(r),
		})
	case "login":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		ip := clientIP(r)
		if blocked, retryAfter := s.isAuthRateLimited(ip, time.Now()); blocked {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			http.Error(w, "Too many failed login attempts; try again later", http.StatusTooManyRequests)
			return
		}
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
			http.Error(w, "Invalid login payload", http.StatusBadRequest)
			return
		}
		if !s.checkCredentials(req.Username, req.Password) {
			s.recordAuthFailure(ip, time.Now())
			s.recordAudit(r, "auth_login_failed", map[string]any{"username": req.Username})
			http.Error(w, "Invalid username or password", http.StatusUnauthorized)
			return
		}
		s.clearAuthFailures(ip)
		exp := time.Now().Add(authSessionTTL)
		token := s.signSessionToken(req.Username, exp.Unix())
		http.SetCookie(w, &http.Cookie{
			Name:     authSessionCookieName,
			Value:    token,
			Path:     "/",
			Expires:  exp,
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		})
		s.recordAudit(r, "auth_login_success", map[string]any{"username": req.Username})
		writeJSON(w, map[string]any{"ok": true, "expiresAt": exp.Unix()})
	case "logout":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     authSessionCookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
		s.recordAudit(r, "auth_logout", nil)
		writeJSON(w, map[string]any{"ok": true})
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) recordAudit(r *http.Request, action string, detail map[string]any) {
	ev := auditEvent{
		Time:    time.Now().UTC().Format(time.RFC3339),
		IP:      clientIP(r),
		Profile: profileIDFromRequest(r),
		Action:  action,
		Detail:  detail,
	}
	s.auditMu.Lock()
	s.auditLog = append(s.auditLog, ev)
	if len(s.auditLog) > auditRingMax {
		s.auditLog = s.auditLog[len(s.auditLog)-auditRingMax:]
	}
	dir := stateDirectory(s.ConfigPath)
	s.auditMu.Unlock()
	if dir != "" {
		_ = os.MkdirAll(dir, 0o700)
		if line, err := json.Marshal(ev); err == nil {
			if f, err := os.OpenFile(filepath.Join(dir, "audit.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				_, _ = f.Write(append(line, '\n'))
				_ = f.Close()
			}
		}
	}
}

func (s *Server) serveAuditLog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	if !s.enforceAdminProfile(w, r) {
		return
	}
	s.auditMu.Lock()
	items := make([]auditEvent, len(s.auditLog))
	copy(items, s.auditLog)
	s.auditMu.Unlock()
	// Return newest first.
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	writeJSON(w, map[string]any{"items": items})
}
