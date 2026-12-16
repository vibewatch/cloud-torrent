package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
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
	authFailMaxTrackedIPs = 4096
	authMaxActiveSessions = 1024
	auditRingMax          = 200
	auditLogMaxBytes      = 512 << 10
)

type auditEvent struct {
	Time    string         `json:"time"`
	IP      string         `json:"ip"`
	Profile string         `json:"profile"`
	Action  string         `json:"action"`
	Detail  map[string]any `json:"detail,omitempty"`
}

func remoteHostIP(remoteAddr string) (netip.Addr, string) {
	raw := strings.TrimSpace(remoteAddr)
	host, _, err := net.SplitHostPort(raw)
	if err != nil || host == "" {
		host = raw
	}
	host = strings.Trim(host, "[]")
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Unmap(), addr.Unmap().String()
	}
	return netip.Addr{}, host
}

func parseTrustedProxyPrefixes(raw string) []netip.Prefix {
	trimmed := strings.TrimSpace(raw)
	if strings.EqualFold(trimmed, "none") || strings.EqualFold(trimmed, "off") || strings.EqualFold(trimmed, "false") {
		return nil
	}
	if trimmed == "" {
		return []netip.Prefix{
			netip.MustParsePrefix("127.0.0.1/32"),
			netip.MustParsePrefix("::1/128"),
		}
	}
	var out []netip.Prefix
	for _, part := range strings.Split(trimmed, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(p); err == nil {
			out = append(out, prefix)
		} else if addr, err := netip.ParseAddr(p); err == nil {
			unmapped := addr.Unmap()
			out = append(out, netip.PrefixFrom(unmapped, unmapped.BitLen()))
		}
	}
	return out
}

func (s *Server) trustedProxyPrefixes() []netip.Prefix {
	s.trustedProxyMu.Lock()
	defer s.trustedProxyMu.Unlock()
	if s.trustedProxyParsed && s.trustedProxyRaw == s.TrustedProxies {
		return s.trustedProxyNets
	}
	s.trustedProxyRaw = s.TrustedProxies
	s.trustedProxyParsed = true
	s.trustedProxyNets = parseTrustedProxyPrefixes(s.TrustedProxies)
	return s.trustedProxyNets
}

func isAddrInPrefixes(addr netip.Addr, prefixes []netip.Prefix) bool {
	if !addr.IsValid() || len(prefixes) == 0 {
		return false
	}
	addr = addr.Unmap()
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func (s *Server) isTrustedProxy(r *http.Request) bool {
	addr, _ := remoteHostIP(r.RemoteAddr)
	return isAddrInPrefixes(addr, s.trustedProxyPrefixes())
}

func (s *Server) isRequestHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !s.isTrustedProxy(r) {
		return false
	}
	firstProto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(firstProto), "https")
}

func (s *Server) clientIP(r *http.Request) string {
	addr, host := remoteHostIP(r.RemoteAddr)
	prefixes := s.trustedProxyPrefixes()
	if isAddrInPrefixes(addr, prefixes) {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			// Walk right-to-left to pick the closest untrusted client hop, preventing
			// attackers from spoofing left-most X-Forwarded-For entries.
			for i := len(parts) - 1; i >= 0; i-- {
				cand := strings.Trim(strings.TrimSpace(parts[i]), "[]")
				if parsed, err := netip.ParseAddr(cand); err == nil {
					unmapped := parsed.Unmap()
					if !isAddrInPrefixes(unmapped, prefixes) {
						return unmapped.String()
					}
				}
			}
		}
		if xri := strings.Trim(strings.TrimSpace(r.Header.Get("X-Real-IP")), "[]"); xri != "" {
			if parsed, err := netip.ParseAddr(xri); err == nil {
				return parsed.Unmap().String()
			}
		}
	}
	return host
}

func (s *Server) sessionSecret() []byte {
	s.authSecMu.Lock()
	defer s.authSecMu.Unlock()
	if len(s.sessionKey) > 0 {
		return s.sessionKey
	}
	// Prefer a stable secret derived from the 0600 state master key + configured
	// auth so encrypted sessions.json survives restarts while invalidating if
	// the master key or --auth password changes.
	if master, err := s.stateMasterKey(); err == nil && len(master) == 32 {
		h := sha256.New()
		h.Write([]byte("ct-session-v2:"))
		h.Write(master)
		h.Write([]byte(":"))
		h.Write([]byte(s.Auth))
		s.sessionKey = h.Sum(nil)
		return s.sessionKey
	}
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
	if len(s.authFailures) >= authFailMaxTrackedIPs {
		for k, list := range s.authFailures {
			if len(list) == 0 || !list[len(list)-1].After(cutoff) {
				delete(s.authFailures, k)
			}
		}
		if len(s.authFailures) >= authFailMaxTrackedIPs {
			var oldestKey string
			var oldestTime time.Time
			for k, list := range s.authFailures {
				if len(list) == 0 {
					delete(s.authFailures, k)
					continue
				}
				last := list[len(list)-1]
				if oldestKey == "" || last.Before(oldestTime) {
					oldestKey, oldestTime = k, last
				}
			}
			if oldestKey != "" {
				delete(s.authFailures, oldestKey)
			}
		}
	}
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
	return s.signPrincipalSessionToken(authPrincipal{
		UserID:     "local:root",
		Username:   user,
		Role:       roleAdmin,
		AuthMethod: "session",
	}, expiresAt, "", "")
}

func (s *Server) signPrincipalSessionToken(p authPrincipal, expiresAt int64, ip, userAgent string) string {
	var jtiBuf [16]byte
	_, _ = rand.Read(jtiBuf[:])
	jti := hex.EncodeToString(jtiBuf[:])

	nowUnix := time.Now().Unix()
	if len(userAgent) > 160 {
		userAgent = userAgent[:160]
	}
	rec := authSessionRecord{
		JTI:        jti,
		UserID:     p.UserID,
		Username:   p.Username,
		Role:       p.Role,
		AuthMethod: p.AuthMethod,
		IP:         ip,
		UserAgent:  userAgent,
		CreatedAt:  nowUnix,
		ExpiresAt:  expiresAt,
		LastSeenAt: nowUnix,
	}

	s.authSecMu.Lock()
	s.ensureSessionsLoadedLocked()
	if len(s.activeSessions) >= authMaxActiveSessions {
		for id, exp := range s.activeSessions {
			if exp <= nowUnix {
				delete(s.activeSessions, id)
				delete(s.sessionRecords, id)
			}
		}
		if len(s.activeSessions) >= authMaxActiveSessions {
			var oldestID string
			var oldestExp int64
			for id, exp := range s.activeSessions {
				if oldestID == "" || exp < oldestExp {
					oldestID, oldestExp = id, exp
				}
			}
			if oldestID != "" {
				delete(s.activeSessions, oldestID)
				delete(s.sessionRecords, oldestID)
			}
		}
	}
	s.activeSessions[jti] = expiresAt
	s.sessionRecords[jti] = rec
	_ = s.saveSessionsLocked()
	s.authSecMu.Unlock()

	payload := p.Username + "|" + strconv.FormatInt(expiresAt, 10) + "|" + jti
	mac := hmac.New(sha256.New, s.sessionSecret())
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString([]byte(payload + "|" + sig))
}

func (s *Server) parseSessionCookie(r *http.Request) (authPrincipal, string, bool) {
	cookie, err := r.Cookie(authSessionCookieName)
	if err != nil || cookie == nil || cookie.Value == "" {
		return authPrincipal{}, "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return authPrincipal{}, "", false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 4 {
		return authPrincipal{}, "", false
	}
	u, expStr, id, gotSig := parts[0], parts[1], parts[2], parts[3]
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() >= exp || id == "" {
		return authPrincipal{}, "", false
	}
	mac := hmac.New(sha256.New, s.sessionSecret())
	mac.Write([]byte(u + "|" + expStr + "|" + id))
	wantSig := hex.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(gotSig), []byte(wantSig)) != 1 {
		return authPrincipal{}, "", false
	}
	nowUnix := time.Now().Unix()
	s.authSecMu.Lock()
	s.ensureSessionsLoadedLocked()
	storedExp, active := s.activeSessions[id]
	rec, hasRec := s.sessionRecords[id]
	if active && nowUnix < storedExp && hasRec && nowUnix-rec.LastSeenAt >= 300 {
		rec.LastSeenAt = nowUnix
		s.sessionRecords[id] = rec
		_ = s.saveSessionsLocked()
	}
	s.authSecMu.Unlock()
	if !active || nowUnix >= storedExp {
		return authPrincipal{}, "", false
	}

	// Build principal and re-check live user role/disabled state if persisted in users.json.
	p := authPrincipal{
		UserID:      rec.UserID,
		Username:    u,
		DisplayName: u,
		Role:        rec.Role,
		AuthMethod:  "session",
		SessionJTI:  id,
	}
	if p.UserID == "" {
		p.UserID = "local:root"
	}
	if p.Role == "" {
		p.Role = roleAdmin
	}
	if storedUser, found := s.lookupUserByID(p.UserID); found {
		if storedUser.Disabled {
			return authPrincipal{}, "", false
		}
		p.Role = storedUser.Role
		p.Username = storedUser.Username
		if storedUser.DisplayName != "" {
			p.DisplayName = storedUser.DisplayName
		}
		p.AllowedLocations = append([]string(nil), storedUser.AllowedLocations...)
	} else if p.UserID == "local:root" && s.Auth != "" {
		wantUser, _, _ := strings.Cut(s.Auth, ":")
		if subtle.ConstantTimeCompare([]byte(u), []byte(wantUser)) != 1 {
			return authPrincipal{}, "", false
		}
	}
	return p, id, true
}

func (s *Server) verifySessionCookie(r *http.Request) bool {
	if !s.authRequired() {
		return true
	}
	_, _, ok := s.parseSessionCookie(r)
	return ok
}

func (s *Server) revokeSessionCookie(r *http.Request) {
	if _, jti, ok := s.parseSessionCookie(r); ok && jti != "" {
		s.authSecMu.Lock()
		s.ensureSessionsLoadedLocked()
		delete(s.activeSessions, jti)
		delete(s.sessionRecords, jti)
		_ = s.saveSessionsLocked()
		s.authSecMu.Unlock()
	}
}

func (s *Server) revokeAllSessions() int {
	s.authSecMu.Lock()
	s.ensureSessionsLoadedLocked()
	n := len(s.activeSessions)
	clear(s.activeSessions)
	clear(s.sessionRecords)
	_ = s.saveSessionsLocked()
	s.authSecMu.Unlock()
	return n
}

func (s *Server) checkCredentials(user, password string) bool {
	if !s.authRequired() {
		return true
	}
	_, ok := s.authenticateLocalCredentials(user, password)
	return ok
}

// authenticateRequest executes the unified authentication chain:
// 1) Persistent revocable session cookie
// 2) Scoped / Device Bearer token
// 3) Trusted Reverse Proxy Forward-Auth (CF Access JWT or trusted header + secret)
// 4) Short-lived signed media stream URL (for external players like VLC/Infuse)
// 5) Rate-limited HTTP Basic Auth (multi-user + legacy --auth)
func (s *Server) authenticateRequest(r *http.Request) (principal authPrincipal, authed bool, rateLimited bool, retryAfter int) {
	if p, _, ok := s.parseSessionCookie(r); ok {
		return p, true, false, 0
	}
	if p, ok := s.authenticateBearerToken(r); ok {
		return p, true, false, 0
	}
	if p, ok := s.authenticateForwardProxy(r); ok {
		return p, true, false, 0
	}
	// Allow signed short-lived media URLs on GET/HEAD /api/media-library/<id>/content.
	if strings.HasPrefix(r.URL.Path, "/api/media-library/") && strings.HasSuffix(r.URL.Path, "/content") {
		mid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/media-library/"), "/content")
		if mid != "" && !strings.Contains(mid, "/") {
			if p, ok := s.verifySignedMediaRequest(r, mid); ok {
				return p, true, false, 0
			}
		}
	}
	ip := s.clientIP(r)
	if blocked, retry := s.isAuthRateLimited(ip, time.Now()); blocked {
		return authPrincipal{}, false, true, retry
	}
	if !s.DisableLocalAuth {
		if gotUser, gotPassword, ok := r.BasicAuth(); ok {
			if p, valid := s.authenticateLocalCredentials(gotUser, gotPassword); valid {
				p.AuthMethod = "basic"
				s.clearAuthFailures(ip)
				return p, true, false, 0
			}
			s.recordAuthFailure(ip, time.Now())
			s.recordAudit(r, "auth_basic_failed", map[string]any{"username": gotUser})
		}
	}
	return authPrincipal{}, false, false, 0
}

func (s *Server) serveAuthAPI(w http.ResponseWriter, r *http.Request, sub string) {
	switch {
	case sub == "status":
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		var userSummary map[string]any
		authed := !s.authRequired()
		cookieSession := false
		if s.authRequired() {
			if p, _, ok := s.parseSessionCookie(r); ok {
				authed = true
				cookieSession = true
				userSummary = map[string]any{
					"userId":           p.UserID,
					"username":         p.Username,
					"displayName":      p.DisplayName,
					"role":             p.Role,
					"authMethod":       p.AuthMethod,
					"allowedLocations": p.AllowedLocations,
				}
			} else if p, ok, _, _ := s.authenticateRequest(r); ok {
				authed = true
				userSummary = map[string]any{
					"userId":           p.UserID,
					"username":         p.Username,
					"displayName":      p.DisplayName,
					"role":             p.Role,
					"authMethod":       p.AuthMethod,
					"allowedLocations": p.AllowedLocations,
				}
			}
		} else {
			p := s.effectivePrincipal(r)
			cookieSession = true
			userSummary = map[string]any{
				"userId":      p.UserID,
				"username":    p.Username,
				"displayName": p.DisplayName,
				"role":        p.Role,
				"authMethod":  "none",
			}
		}
		writeJSON(w, map[string]any{
			"authEnabled":      s.authRequired(),
			"authenticated":    authed,
			"cookieSession":    cookieSession,
			"setupMode":        s.isSetupModeActive(),
			"localAuthEnabled": !s.DisableLocalAuth,
			"oidcEnabled":      s.oidcEnabled(),
			"oidcProviderName": s.effectiveOIDCProviderName(),
			"proxyAuthEnabled": s.authProxyEnabled(),
			"proxyLogoutUrl":   strings.TrimSpace(s.AuthProxyLogoutURL),
			"user":             userSummary,
		})
	case sub == "login":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		if s.DisableLocalAuth {
			http.Error(w, "Local password login is disabled on this server", http.StatusForbidden)
			return
		}
		ip := s.clientIP(r)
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
		p, ok := s.authenticateLocalCredentials(req.Username, req.Password)
		if !ok {
			s.recordAuthFailure(ip, time.Now())
			s.recordMetricEvent("auth_login_failed")
			s.recordAudit(r, "auth_login_failed", map[string]any{"username": req.Username})
			http.Error(w, "Invalid username or password", http.StatusUnauthorized)
			return
		}
		s.clearAuthFailures(ip)
		s.recordMetricEvent("auth_login_ok")
		exp := time.Now().Add(authSessionTTL)
		token := s.signPrincipalSessionToken(p, exp.Unix(), ip, r.UserAgent())
		http.SetCookie(w, &http.Cookie{
			Name:     authSessionCookieName,
			Value:    token,
			Path:     "/",
			Expires:  exp,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   s.isRequestHTTPS(r),
		})
		s.recordAudit(r, "auth_login_success", map[string]any{"userId": p.UserID, "username": p.Username, "role": p.Role})
		writeJSON(w, map[string]any{"ok": true, "expiresAt": exp.Unix(), "user": p})
	case sub == "logout":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		s.revokeSessionCookie(r)
		http.SetCookie(w, &http.Cookie{
			Name:     authSessionCookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   s.isRequestHTTPS(r),
		})
		http.SetCookie(w, &http.Cookie{
			Name:     profileSessionCookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			Secure:   s.isRequestHTTPS(r),
		})
		s.recordAudit(r, "auth_logout", nil)
		resp := map[string]any{"ok": true}
		if u := strings.TrimSpace(s.AuthProxyLogoutURL); u != "" {
			resp["logoutUrl"] = u
		}
		writeJSON(w, resp)
	case sub == "logout-all":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		if !s.enforceCapability(w, r, capSystemAdmin) {
			return
		}
		revoked := s.revokeAllSessions()
		http.SetCookie(w, &http.Cookie{
			Name:     authSessionCookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   s.isRequestHTTPS(r),
		})
		s.recordAudit(r, "auth_logout_all", map[string]any{"revoked": revoked})
		writeJSON(w, map[string]any{"ok": true, "revoked": revoked})
	case sub == "setup":
		s.serveAuthSetup(w, r)
	case sub == "invites":
		s.serveAuthInviteCreate(w, r)
	case sub == "invite/info":
		s.serveAuthInviteInfo(w, r)
	case sub == "invite/accept":
		s.serveAuthInviteAccept(w, r)
	case sub == "device/pair":
		s.serveAuthDevicePair(w, r)
	case sub == "device/exchange":
		s.serveAuthDeviceExchange(w, r)
	case sub == "oauth/start":
		s.serveOAuthStart(w, r)
	case sub == "oauth/callback":
		s.serveOAuthCallback(w, r)
	case sub == "users" || strings.HasPrefix(sub, "users/"):
		s.serveAuthUsersAPI(w, r, strings.TrimPrefix(sub, "users"))
	case sub == "sessions" || strings.HasPrefix(sub, "sessions/"):
		s.serveAuthSessionsAPI(w, r, strings.TrimPrefix(sub, "sessions"))
	case sub == "tokens" || strings.HasPrefix(sub, "tokens/"):
		s.serveAuthTokensAPI(w, r, strings.TrimPrefix(sub, "tokens"))
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) ensureAuditLoadedLocked() {
	if s.auditLoaded {
		return
	}
	s.auditLoaded = true
	dir := stateDirectory(s.ConfigPath)
	if dir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(dir, "audit.log"))
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > auditRingMax {
		lines = lines[len(lines)-auditRingMax:]
	}
	for _, line := range lines {
		var ev auditEvent
		if json.Unmarshal([]byte(line), &ev) == nil && ev.Action != "" {
			s.auditLog = append(s.auditLog, ev)
		}
	}
}

func (s *Server) recordAudit(r *http.Request, action string, detail map[string]any) {
	ev := auditEvent{
		Time:    time.Now().UTC().Format(time.RFC3339),
		IP:      s.clientIP(r),
		Profile: s.profileIDFromRequest(r),
		Action:  action,
		Detail:  detail,
	}
	s.auditMu.Lock()
	s.ensureAuditLoadedLocked()
	s.auditLog = append(s.auditLog, ev)
	if len(s.auditLog) > auditRingMax {
		s.auditLog = s.auditLog[len(s.auditLog)-auditRingMax:]
	}
	dir := stateDirectory(s.ConfigPath)
	s.auditMu.Unlock()
	if dir != "" {
		_ = os.MkdirAll(dir, 0o700)
		logPath := filepath.Join(dir, "audit.log")
		if st, err := os.Stat(logPath); err == nil && st.Size() > auditLogMaxBytes {
			// Compact audit.log to the bounded in-memory ring so disk usage stays capped.
			s.auditMu.Lock()
			var buf strings.Builder
			for _, item := range s.auditLog {
				if raw, err := json.Marshal(item); err == nil {
					buf.Write(raw)
					buf.WriteByte('\n')
				}
			}
			s.auditMu.Unlock()
			_ = writeAtomicStateFile(logPath, []byte(buf.String()))
			return
		}
		if line, err := json.Marshal(ev); err == nil {
			if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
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
	s.ensureAuditLoadedLocked()
	items := make([]auditEvent, len(s.auditLog))
	copy(items, s.auditLog)
	s.auditMu.Unlock()
	// Return newest first.
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	writeJSON(w, map[string]any{"items": items})
}

func (s *Server) serveLoginPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	inviteToken := strings.TrimSpace(r.URL.Query().Get("invite"))
	if inviteToken == "" && (!s.authRequired() || s.verifySessionCookie(r)) {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	title := strings.TrimSpace(s.Title)
	if title == "" {
		title = "Cloud Torrent"
	}
	safeTitle := html.EscapeString(title)
	isZh := strings.Contains(strings.ToLower(r.Header.Get("Accept-Language")), "zh")
	langAttr := "en"
	subtitle := "Sign in to access your private cinema &amp; downloads."
	userLabel := "Email or Username"
	passLabel := "Password"
	submitText := "Sign in"
	orText := "or"
	oauthBtnLabel := "Continue with " + html.EscapeString(s.effectiveOIDCProviderName())
	if isZh {
		langAttr = "zh-CN"
		subtitle = "登录以访问你的私人影院与云端下载。"
		userLabel = "邮箱或用户名"
		passLabel = "密码"
		submitText = "登录"
		orText = "或"
		oauthBtnLabel = "使用 " + html.EscapeString(s.effectiveOIDCProviderName()) + " 登录"
	}

	var oauthSection string
	if s.oidcEnabled() {
		oauthSection = `<a class="oauth-btn" href="/api/auth/oauth/start">` + oauthBtnLabel + `</a>`
		if !s.DisableLocalAuth {
			oauthSection += `<div class="divider"><span>` + orText + `</span></div>`
		}
	}

	var bodyForm string
	switch {
	case inviteToken != "":
		invHeading := "Accept invitation"
		invSub := "Set a password for email login, or sign in directly with your social account."
		setPassBtn := "Activate account"
		if isZh {
			invHeading = "接受邀请激活账号"
			invSub = "设置密码以使用邮箱登录，或直接点击下方社交账号登录（邮箱匹配即自动激活）。"
			setPassBtn = "激活并登录"
		}
		bodyForm = `<form class="card" id="invite-form" data-invite="` + html.EscapeString(inviteToken) + `">
    <h1><span class="dot"></span>` + safeTitle + `</h1>
    <p class="sub" id="invite-sub">` + invSub + `</p>
    ` + oauthSection + `
    <label>` + userLabel + `<input id="invite-email" name="email" readonly></label>
    <label>` + passLabel + `<input name="password" type="password" minlength="8" autocomplete="new-password" required autofocus></label>
    <button id="submit-btn" type="submit">` + setPassBtn + `</button>
    <p id="err" role="alert"></p>
  </form>`
		_ = invHeading
	case s.isSetupModeActive():
		setupSub := "First-run setup: enter the setup token from server logs to create the initial admin."
		tokLabel := "Setup Token"
		createBtn := "Create Admin Account"
		if isZh {
			setupSub = "首次初始化：请输入服务端日志中的一次性 Setup Token 创建首个管理员账号。"
			tokLabel = "初始化令牌 (Setup Token)"
			createBtn = "创建管理员并登录"
		}
		bodyForm = `<form class="card" id="setup-form">
    <h1><span class="dot"></span>` + safeTitle + `</h1>
    <p class="sub">` + setupSub + `</p>
    <label>` + tokLabel + `<input name="setupToken" required autofocus></label>
    <label>` + userLabel + `<input name="username" value="admin" autocomplete="username" required></label>
    <label>` + passLabel + `<input name="password" type="password" minlength="8" autocomplete="new-password" required></label>
    <button id="submit-btn" type="submit">` + createBtn + `</button>
    <p id="err" role="alert"></p>
  </form>`
	default:
		localFields := ""
		if !s.DisableLocalAuth {
			localFields = `<label>` + userLabel + `<input name="username" autocomplete="username" required autofocus></label>
    <label>` + passLabel + `<input name="password" type="password" autocomplete="current-password" required></label>
    <button id="submit-btn" type="submit">` + submitText + `</button>`
		}
		bodyForm = `<form class="card" id="login-form">
    <h1><span class="dot"></span>` + safeTitle + `</h1>
    <p class="sub">` + subtitle + `</p>
    ` + oauthSection + localFields + `
    <p id="err" role="alert"></p>
  </form>`
	}

	_, _ = io.WriteString(w, `<!doctype html>
<html lang="`+langAttr+`">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>`+submitText+` · `+safeTitle+`</title>
<style>
  *{box-sizing:border-box}
  body{margin:0;min-height:100vh;display:grid;place-items:center;background:radial-gradient(circle at top,#1c1f2e,#090a0f 65%);color:#f3f4f6;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;padding:20px}
  .card{width:100%;max-width:400px;background:#131520;border:1px solid rgba(255,255,255,.1);border-radius:16px;padding:28px;box-shadow:0 24px 64px rgba(0,0,0,.6)}
  h1{margin:0 0 6px;font-size:22px;display:flex;align-items:center;gap:10px}
  .dot{width:12px;height:12px;border-radius:50%;background:#e50914;display:inline-block}
  p.sub{margin:0 0 20px;color:#9ca3af;font-size:14px;line-height:1.5}
  label{display:block;font-size:13px;font-weight:600;margin-bottom:14px;color:#d1d5db}
  input{width:100%;margin-top:6px;padding:11px 12px;border-radius:10px;border:1px solid rgba(255,255,255,.14);background:#0c0e16;color:#fff;font-size:14px}
  input[readonly]{opacity:.75}
  input:focus{outline:2px solid #e50914;border-color:transparent}
  button,.oauth-btn{display:block;width:100%;margin-top:6px;padding:12px;border:0;border-radius:10px;background:#e50914;color:#fff;font-size:14px;font-weight:700;cursor:pointer;text-align:center;text-decoration:none}
  .oauth-btn{background:#1f2437;border:1px solid rgba(255,255,255,.18);margin-bottom:14px}
  .oauth-btn:hover{background:#282f48}
  .divider{display:flex;align-items:center;gap:10px;margin:14px 0;color:#6b7280;font-size:12px}
  .divider::before,.divider::after{content:"";flex:1;height:1px;background:rgba(255,255,255,.1)}
  button:disabled{opacity:.6;cursor:wait}
  #err{margin:12px 0 0;min-height:20px;color:#f87171;font-size:13px}
</style>
</head>
<body>
  `+bodyForm+`
  <script src="/login.js" defer></script>
</body>
</html>`)
}

func (s *Server) serveLoginScript(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.WriteString(w, `(function(){
  var loginForm=document.getElementById('login-form');
  if(loginForm){
    loginForm.addEventListener('submit',async function(e){
      e.preventDefault();
      var btn=document.getElementById('submit-btn');
      var err=document.getElementById('err');
      err.textContent='';
      if(btn)btn.disabled=true;
      try{
        var fd=new FormData(e.target);
        var res=await fetch('/api/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({username:String(fd.get('username')||''),password:String(fd.get('password')||'')})});
        if(!res.ok){err.textContent=(await res.text()).trim()||'Sign in failed';if(btn)btn.disabled=false;return;}
        location.replace('/');
      }catch(ex){err.textContent=String(ex);if(btn)btn.disabled=false;}
    });
  }
  var setupForm=document.getElementById('setup-form');
  if(setupForm){
    setupForm.addEventListener('submit',async function(e){
      e.preventDefault();
      var btn=document.getElementById('submit-btn');
      var err=document.getElementById('err');
      err.textContent='';
      if(btn)btn.disabled=true;
      try{
        var fd=new FormData(e.target);
        var res=await fetch('/api/auth/setup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({setupToken:String(fd.get('setupToken')||''),username:String(fd.get('username')||''),password:String(fd.get('password')||'')})});
        if(!res.ok){err.textContent=(await res.text()).trim()||'Setup failed';if(btn)btn.disabled=false;return;}
        location.replace('/');
      }catch(ex){err.textContent=String(ex);if(btn)btn.disabled=false;}
    });
  }
  var inviteForm=document.getElementById('invite-form');
  if(inviteForm){
    var tok=inviteForm.getAttribute('data-invite')||'';
    var emailInput=document.getElementById('invite-email');
    var err=document.getElementById('err');
    fetch('/api/auth/invite/info?token='+encodeURIComponent(tok)).then(function(r){return r.ok?r.json():Promise.reject('Invite invalid or expired');}).then(function(info){
      if(emailInput&&info.email)emailInput.value=info.email;
    }).catch(function(msg){if(err)err.textContent=String(msg);});
    inviteForm.addEventListener('submit',async function(e){
      e.preventDefault();
      var btn=document.getElementById('submit-btn');
      err.textContent='';
      if(btn)btn.disabled=true;
      try{
        var fd=new FormData(e.target);
        var res=await fetch('/api/auth/invite/accept',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({token:tok,password:String(fd.get('password')||'')})});
        if(!res.ok){err.textContent=(await res.text()).trim()||'Activation failed';if(btn)btn.disabled=false;return;}
        location.replace('/');
      }catch(ex){err.textContent=String(ex);if(btn)btn.disabled=false;}
    });
  }
})();`)
}
