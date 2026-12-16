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
	// Derive key from configured auth + random runtime salt so cookies remain
	// unforgeable and invalidate automatically if password changes or restarts.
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
	var jtiBuf [16]byte
	_, _ = rand.Read(jtiBuf[:])
	jti := hex.EncodeToString(jtiBuf[:])

	s.authSecMu.Lock()
	if s.activeSessions == nil {
		s.activeSessions = make(map[string]int64)
	}
	nowUnix := time.Now().Unix()
	if len(s.activeSessions) >= authMaxActiveSessions {
		for id, exp := range s.activeSessions {
			if exp <= nowUnix {
				delete(s.activeSessions, id)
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
			}
		}
	}
	s.activeSessions[jti] = expiresAt
	s.authSecMu.Unlock()

	payload := user + "|" + strconv.FormatInt(expiresAt, 10) + "|" + jti
	mac := hmac.New(sha256.New, s.sessionSecret())
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString([]byte(payload + "|" + sig))
}

func (s *Server) parseSessionCookie(r *http.Request) (user string, jti string, ok bool) {
	cookie, err := r.Cookie(authSessionCookieName)
	if err != nil || cookie == nil || cookie.Value == "" {
		return "", "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return "", "", false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 4 {
		return "", "", false
	}
	u, expStr, id, gotSig := parts[0], parts[1], parts[2], parts[3]
	wantUser, _, _ := strings.Cut(s.Auth, ":")
	if subtle.ConstantTimeCompare([]byte(u), []byte(wantUser)) != 1 {
		return "", "", false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() >= exp || id == "" {
		return "", "", false
	}
	mac := hmac.New(sha256.New, s.sessionSecret())
	mac.Write([]byte(u + "|" + expStr + "|" + id))
	wantSig := hex.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(gotSig), []byte(wantSig)) != 1 {
		return "", "", false
	}
	s.authSecMu.Lock()
	storedExp, active := s.activeSessions[id]
	s.authSecMu.Unlock()
	if !active || time.Now().Unix() >= storedExp {
		return "", "", false
	}
	return u, id, true
}

func (s *Server) verifySessionCookie(r *http.Request) bool {
	if s.Auth == "" {
		return true
	}
	_, _, ok := s.parseSessionCookie(r)
	return ok
}

func (s *Server) revokeSessionCookie(r *http.Request) {
	if _, jti, ok := s.parseSessionCookie(r); ok && jti != "" {
		s.authSecMu.Lock()
		delete(s.activeSessions, jti)
		s.authSecMu.Unlock()
	}
}

func (s *Server) revokeAllSessions() int {
	s.authSecMu.Lock()
	n := len(s.activeSessions)
	clear(s.activeSessions)
	s.authSecMu.Unlock()
	return n
}

func (s *Server) checkCredentials(user, password string) bool {
	if s.Auth == "" {
		return true
	}
	wantUser, wantPass, _ := strings.Cut(s.Auth, ":")
	a, b := sha256.Sum256([]byte(wantUser)), sha256.Sum256([]byte(user))
	userOK := subtle.ConstantTimeCompare(a[:], b[:]) == 1
	passOK := verifyPasswordSecret(wantPass, password)
	return userOK && passOK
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
		if !s.checkCredentials(req.Username, req.Password) {
			s.recordAuthFailure(ip, time.Now())
			s.recordMetricEvent("auth_login_failed")
			s.recordAudit(r, "auth_login_failed", map[string]any{"username": req.Username})
			http.Error(w, "Invalid username or password", http.StatusUnauthorized)
			return
		}
		s.clearAuthFailures(ip)
		s.recordMetricEvent("auth_login_ok")
		exp := time.Now().Add(authSessionTTL)
		token := s.signSessionToken(req.Username, exp.Unix())
		http.SetCookie(w, &http.Cookie{
			Name:     authSessionCookieName,
			Value:    token,
			Path:     "/",
			Expires:  exp,
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			Secure:   s.isRequestHTTPS(r),
		})
		s.recordAudit(r, "auth_login_success", map[string]any{"username": req.Username})
		writeJSON(w, map[string]any{"ok": true, "expiresAt": exp.Unix()})
	case "logout":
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
			SameSite: http.SameSiteStrictMode,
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
		writeJSON(w, map[string]any{"ok": true})
	case "logout-all":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		authed := s.Auth == "" || s.verifySessionCookie(r)
		if !authed {
			u, p, ok := r.BasicAuth()
			authed = ok && s.checkCredentials(u, p)
		}
		if !authed {
			http.Error(w, "Authentication required", http.StatusUnauthorized)
			return
		}
		if !s.enforceAdminProfile(w, r) {
			return
		}
		revoked := s.revokeAllSessions()
		http.SetCookie(w, &http.Cookie{
			Name:     authSessionCookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			Secure:   s.isRequestHTTPS(r),
		})
		s.recordAudit(r, "auth_logout_all", map[string]any{"revoked": revoked})
		writeJSON(w, map[string]any{"ok": true, "revoked": revoked})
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
	if s.Auth == "" || s.verifySessionCookie(r) {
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
	_, _ = io.WriteString(w, `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Sign in · `+safeTitle+`</title>
<style>
  *{box-sizing:border-box}
  body{margin:0;min-height:100vh;display:grid;place-items:center;background:radial-gradient(circle at top,#1c1f2e,#090a0f 65%);color:#f3f4f6;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;padding:20px}
  .card{width:100%;max-width:380px;background:#131520;border:1px solid rgba(255,255,255,.1);border-radius:16px;padding:28px;box-shadow:0 24px 64px rgba(0,0,0,.6)}
  h1{margin:0 0 6px;font-size:22px;display:flex;align-items:center;gap:10px}
  .dot{width:12px;height:12px;border-radius:50%;background:#e50914;display:inline-block}
  p.sub{margin:0 0 20px;color:#9ca3af;font-size:14px}
  label{display:block;font-size:13px;font-weight:600;margin-bottom:14px;color:#d1d5db}
  input{width:100%;margin-top:6px;padding:11px 12px;border-radius:10px;border:1px solid rgba(255,255,255,.14);background:#0c0e16;color:#fff;font-size:14px}
  input:focus{outline:2px solid #e50914;border-color:transparent}
  button{width:100%;margin-top:6px;padding:12px;border:0;border-radius:10px;background:#e50914;color:#fff;font-size:14px;font-weight:700;cursor:pointer}
  button:disabled{opacity:.6;cursor:wait}
  #err{margin:12px 0 0;min-height:20px;color:#f87171;font-size:13px}
</style>
</head>
<body>
  <form class="card" id="login-form">
    <h1><span class="dot"></span>`+safeTitle+`</h1>
    <p class="sub">Sign in to access your private cinema &amp; downloads.</p>
    <label>Username<input name="username" autocomplete="username" required autofocus></label>
    <label>Password<input name="password" type="password" autocomplete="current-password" required></label>
    <button id="submit-btn" type="submit">Sign in</button>
    <p id="err" role="alert"></p>
  </form>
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
	_, _ = io.WriteString(w, `document.getElementById('login-form').addEventListener('submit',async function(e){
  e.preventDefault();
  var btn=document.getElementById('submit-btn');
  var err=document.getElementById('err');
  err.textContent='';
  btn.disabled=true;
  try{
    var fd=new FormData(e.target);
    var res=await fetch('/api/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({username:String(fd.get('username')||''),password:String(fd.get('password')||'')})});
    if(!res.ok){err.textContent=(await res.text()).trim()||'Sign in failed';btn.disabled=false;return;}
    location.replace('/');
  }catch(ex){err.textContent=String(ex);btn.disabled=false;}
});`)
}
