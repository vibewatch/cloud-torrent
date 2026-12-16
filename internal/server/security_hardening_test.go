package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecurityStorageRootConfinementAndLocking(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	handler := srv.handler()

	// 1. Sensitive host directories (/etc, /root, ~/.ssh, exact user home) are always rejected.
	for _, badDir := range []string{"/etc", "/proc", "/root", filepath.Join(t.TempDir(), ".ssh")} {
		payload, _ := json.Marshal(map[string]any{"DownloadDirectory": badDir})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/configure", bytes.NewReader(payload)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected sensitive DownloadDirectory %q to be rejected (400), got %d: %s", badDir, rec.Code, rec.Body.String())
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		payload, _ := json.Marshal(map[string]any{
			"MediaDirectories": []map[string]string{{"Name": "Home", "Path": home}},
		})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/configure", bytes.NewReader(payload)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected exact home directory %q in MediaDirectories to be rejected, got %d: %s", home, rec.Code, rec.Body.String())
		}
	}

	// 2. AllowedStorageRoots blocks escaping into sibling directories outside allowlist.
	allowedParent := t.TempDir()
	allowedMedia := filepath.Join(allowedParent, "media")
	outsideDir := t.TempDir()
	srv.AllowedStorageRoots = allowedParent + "," + srv.engine.Config().DownloadDirectory

	badMediaPayload, _ := json.Marshal(map[string]any{
		"MediaDirectories": []map[string]string{{"Name": "Outside", "Path": outsideDir}},
	})
	recOutside := httptest.NewRecorder()
	handler.ServeHTTP(recOutside, httptest.NewRequest(http.MethodPost, "/api/configure", bytes.NewReader(badMediaPayload)))
	if recOutside.Code != http.StatusBadRequest {
		t.Fatalf("expected MediaDirectory outside AllowedStorageRoots to be rejected, got %d: %s", recOutside.Code, recOutside.Body.String())
	}

	goodMediaPayload, _ := json.Marshal(map[string]any{
		"MediaDirectories": []map[string]string{{"Name": "Allowed", "Path": allowedMedia}},
	})
	recAllowed := httptest.NewRecorder()
	handler.ServeHTTP(recAllowed, httptest.NewRequest(http.MethodPost, "/api/configure", bytes.NewReader(goodMediaPayload)))
	if recAllowed.Code != http.StatusOK {
		t.Fatalf("expected MediaDirectory inside AllowedStorageRoots to succeed, got %d: %s", recAllowed.Code, recAllowed.Body.String())
	}

	// 3. LockStoragePaths blocks changing DownloadDirectory or adding MediaDirectories via API.
	srv.LockStoragePaths = true
	lockedPayload, _ := json.Marshal(map[string]any{
		"DownloadDirectory": filepath.Join(allowedParent, "new-downloads"),
	})
	recLocked := httptest.NewRecorder()
	handler.ServeHTTP(recLocked, httptest.NewRequest(http.MethodPost, "/api/configure", bytes.NewReader(lockedPayload)))
	if recLocked.Code != http.StatusBadRequest {
		t.Fatalf("expected LockStoragePaths to reject DownloadDirectory change, got %d: %s", recLocked.Code, recLocked.Body.String())
	}
}

func TestSecurityFleetSSRFAndPathTruncationBlocked(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	handler := srv.handler()

	blockedURLs := []string{
		"http://169.254.169.254",
		"http://169.254.169.254/latest/meta-data/?#",
		"http://127.0.0.1:3000",
		"http://localhost:8080",
		"http://10.0.0.5:3000",
		"https://peer.example.com/extra/path",
		"https://peer.example.com?foo=bar",
		"https://peer.example.com#frag",
		"https://user:pass@peer.example.com",
	}
	for _, u := range blockedURLs {
		body, _ := json.Marshal(map[string]any{"name": "Evil", "baseUrl": u})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/fleet/nodes", bytes.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected Fleet node %q to be rejected (400), got %d: %s", u, rec.Code, rec.Body.String())
		}
	}

	// Even if AllowPrivateFleet contains 0.0.0.0/0, loopback & cloud IMDS 169.254.169.254 remain blocked.
	allowAll := parseAllowedPrivateFleetCIDRs("0.0.0.0/0,::/0")
	if isAllowedFleetIP(netip.MustParseAddr("127.0.0.1"), allowAll) {
		t.Fatal("loopback IP must never be allowed in Fleet")
	}
	if isAllowedFleetIP(netip.MustParseAddr("169.254.169.254"), allowAll) {
		t.Fatal("cloud IMDS 169.254.169.254 must never be allowed in Fleet")
	}
	if !isAllowedFleetIP(netip.MustParseAddr("10.20.30.40"), parseAllowedPrivateFleetCIDRs("10.20.0.0/16")) {
		t.Fatal("explicitly allowed RFC1918 peer CIDR should be permitted")
	}
}

func TestSecurityDLNALANPolicyAndSameOriginControlURL(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	handler := srv.handler()

	// Cross-host controlURL pointing to loopback/IMDS must be rejected by UPnP parser.
	maliciousXML := []byte(`<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <friendlyName>Evil TV</friendlyName>
    <UDN>uuid:evil-1</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
        <controlURL>http://169.254.169.254/latest/meta-data/</controlURL>
      </service>
    </serviceList>
  </device>
</root>`)
	if _, err := parseUPnPDeviceDescription("http://192.168.1.50:49152/desc.xml", maliciousXML); err == nil {
		t.Fatal("expected cross-host UPnP controlURL to be rejected")
	}

	// DLNA IP policy blocks loopback, cloud metadata, and public IPs, while allowing RFC1918 LAN.
	for _, blocked := range []string{"127.0.0.1", "169.254.169.254", "8.8.8.8", "::1", "fe80::1"} {
		if isDLNALANAddress(netip.MustParseAddr(blocked)) {
			t.Fatalf("expected %s to be blocked by DLNA LAN policy", blocked)
		}
	}
	for _, allowed := range []string{"192.168.1.50", "10.0.0.12", "172.16.5.9"} {
		if !isDLNALANAddress(netip.MustParseAddr(allowed)) {
			t.Fatalf("expected %s to be allowed by DLNA LAN policy", allowed)
		}
	}

	// POST /api/cast/devices rejects cloud IMDS / loopback URLs.
	for _, target := range []string{"http://169.254.169.254/latest/meta-data/", "http://127.0.0.1:3000/desc.xml"} {
		body, _ := json.Marshal(map[string]string{"location": target})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/cast/devices", bytes.NewReader(body)))
		if rec.Code == http.StatusOK {
			t.Fatalf("expected DLNA add %q to fail, got 200", target)
		}
	}
}

func TestSecurityRBACFailClosedSignedProfileTokensAndAdminCoverage(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	handler := srv.handler()

	// 1. Unknown profile ID must fail closed (never fall back to admin).
	reqUnknown := httptest.NewRequest(http.MethodPost, "/api/integrations", bytes.NewBufferString(`{}`))
	reqUnknown.Header.Set("X-Profile-Id", "nonexistent_attacker")
	recUnknown := httptest.NewRecorder()
	handler.ServeHTTP(recUnknown, reqUnknown)
	if recUnknown.Code != http.StatusForbidden {
		t.Fatalf("unknown X-Profile-Id /api/integrations = %d, want 403", recUnknown.Code)
	}

	// 2. Create a kid profile and verify via /verify to receive an HttpOnly ct_profile cookie.
	recKid := httptest.NewRecorder()
	handler.ServeHTTP(recKid, httptest.NewRequest(http.MethodPost, "/api/profiles", bytes.NewBufferString(`{"name":"Kid","role":"kid","pin":"2468"}`)))
	if recKid.Code != http.StatusOK {
		t.Fatalf("create kid profile = %d: %s", recKid.Code, recKid.Body.String())
	}
	var created struct {
		Profile publicUserProfile `json:"profile"`
	}
	_ = json.Unmarshal(recKid.Body.Bytes(), &created)

	recVerifyKid := httptest.NewRecorder()
	handler.ServeHTTP(recVerifyKid, httptest.NewRequest(http.MethodPost, "/api/profiles/"+created.Profile.ID+"/verify", bytes.NewBufferString(`{"pin":"2468"}`)))
	if recVerifyKid.Code != http.StatusOK {
		t.Fatalf("verify kid PIN = %d: %s", recVerifyKid.Code, recVerifyKid.Body.String())
	}
	var kidCookie *http.Cookie
	for _, c := range recVerifyKid.Result().Cookies() {
		if c.Name == profileSessionCookieName {
			kidCookie = c
		}
	}
	if kidCookie == nil || !kidCookie.HttpOnly {
		t.Fatalf("expected HttpOnly %s cookie on verify", profileSessionCookieName)
	}

	// 3. Kid session cookie trying to spoof X-Profile-Id: default is STILL blocked on admin endpoints!
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodPost, "/api/integrations", `{}`},
		{http.MethodPost, "/api/magnet", `magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567`},
		{http.MethodDelete, "/download/nonexistent.mkv", ``},
		{http.MethodPost, "/api/media/share", `{"itemId":"x"}`},
		{http.MethodPost, "/api/subscriptions", `{}`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		req.AddCookie(kidCookie)
		req.Header.Set("X-Profile-Id", "default")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("kid cookie spoofing default on %s %s = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}

	// 4. Setting a PIN on the default Admin profile requires a signed token (unsigned default fails closed).
	recAdminPin := httptest.NewRecorder()
	handler.ServeHTTP(recAdminPin, httptest.NewRequest(http.MethodPost, "/api/profiles", bytes.NewBufferString(`{"id":"default","name":"Admin","role":"admin","pin":"9876"}`)))
	if recAdminPin.Code != http.StatusOK {
		t.Fatalf("set admin PIN = %d: %s", recAdminPin.Code, recAdminPin.Body.String())
	}
	recUnsignedAdmin := httptest.NewRecorder()
	handler.ServeHTTP(recUnsignedAdmin, httptest.NewRequest(http.MethodPost, "/api/integrations", bytes.NewBufferString(`{}`)))
	if recUnsignedAdmin.Code != http.StatusForbidden {
		t.Fatalf("unsigned request with PIN-protected admin = %d, want 403", recUnsignedAdmin.Code)
	}

	// 5. Brute-force PIN attempts trigger 429 rate limit, while verified token unlocks admin.
	for i := 0; i < profilePinMaxFails; i++ {
		reqBad := httptest.NewRequest(http.MethodPost, "/api/profiles/default/verify", bytes.NewBufferString(`{"pin":"0000"}`))
		reqBad.RemoteAddr = "198.51.100.10:5555"
		recBad := httptest.NewRecorder()
		handler.ServeHTTP(recBad, reqBad)
		if recBad.Code != http.StatusForbidden {
			t.Fatalf("bad PIN attempt %d = %d, want 403", i+1, recBad.Code)
		}
	}
	reqBlocked := httptest.NewRequest(http.MethodPost, "/api/profiles/default/verify", bytes.NewBufferString(`{"pin":"9876"}`))
	reqBlocked.RemoteAddr = "198.51.100.10:5555"
	recBlocked := httptest.NewRecorder()
	handler.ServeHTTP(recBlocked, reqBlocked)
	if recBlocked.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after PIN brute force, got %d", recBlocked.Code)
	}

	// Verify from a clean IP -> obtain signed token -> admin endpoint allowed.
	reqGoodAdmin := httptest.NewRequest(http.MethodPost, "/api/profiles/default/verify", bytes.NewBufferString(`{"pin":"9876"}`))
	reqGoodAdmin.RemoteAddr = "198.51.100.20:5555"
	recGoodAdmin := httptest.NewRecorder()
	handler.ServeHTTP(recGoodAdmin, reqGoodAdmin)
	if recGoodAdmin.Code != http.StatusOK {
		t.Fatalf("verify admin PIN = %d: %s", recGoodAdmin.Code, recGoodAdmin.Body.String())
	}
	var adminVerify struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(recGoodAdmin.Body.Bytes(), &adminVerify)
	if adminVerify.Token == "" {
		t.Fatal("expected signed profile token in /verify response")
	}
	reqWithTok := httptest.NewRequest(http.MethodGet, "/api/audit-log", nil)
	reqWithTok.Header.Set(profileTokenHeaderName, adminVerify.Token)
	recWithTok := httptest.NewRecorder()
	handler.ServeHTTP(recWithTok, reqWithTok)
	if recWithTok.Code != http.StatusOK {
		t.Fatalf("admin endpoint with signed X-Profile-Token = %d, want 200", recWithTok.Code)
	}
}

func TestSecurityRevocableSessionTrustedProxyAuthFileEncryptedStateAndCSV(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	hashed, err := HashPasswordPBKDF2("UltraStrong#2026")
	if err != nil {
		t.Fatal(err)
	}
	authFile := filepath.Join(t.TempDir(), "auth.cred")
	if err := os.WriteFile(authFile, []byte("# comment\nadmin:"+hashed+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadAuthFromFile(authFile)
	if err != nil {
		t.Fatalf("loadAuthFromFile failed: %v", err)
	}
	srv.Auth = loaded
	handler := srv.handler()

	// 1. Login with PBKDF2-backed credential -> cookie works -> logout revokes cookie server-side!
	recLogin := httptest.NewRecorder()
	handler.ServeHTTP(recLogin, httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"admin","password":"UltraStrong#2026"}`)))
	if recLogin.Code != http.StatusOK {
		t.Fatalf("PBKDF2 login = %d: %s", recLogin.Code, recLogin.Body.String())
	}
	sessionCookie := recLogin.Result().Cookies()[0]

	reqLogout := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	reqLogout.AddCookie(sessionCookie)
	recLogout := httptest.NewRecorder()
	handler.ServeHTTP(recLogout, reqLogout)
	if recLogout.Code != http.StatusOK {
		t.Fatalf("logout = %d", recLogout.Code)
	}

	// Replaying the revoked session cookie MUST fail with 401!
	reqReplay := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	reqReplay.AddCookie(sessionCookie)
	recReplay := httptest.NewRecorder()
	handler.ServeHTTP(recReplay, reqReplay)
	if recReplay.Code != http.StatusUnauthorized {
		t.Fatalf("replaying logged-out session cookie = %d, want 401", recReplay.Code)
	}

	// 2. Trusted proxy extracts real client IP from X-Forwarded-For so one attacker does not lock out another user.
	reqProxy := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	reqProxy.RemoteAddr = "127.0.0.1:43210"
	reqProxy.Header.Set("X-Forwarded-For", "1.1.1.1, 198.51.100.77")
	if got := srv.clientIP(reqProxy); got != "198.51.100.77" {
		t.Fatalf("trusted proxy clientIP = %q, want right-most untrusted 198.51.100.77", got)
	}
	reqDirect := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	reqDirect.RemoteAddr = "203.0.113.9:9999"
	reqDirect.Header.Set("X-Forwarded-For", "10.0.0.1")
	if got := srv.clientIP(reqDirect); got != "203.0.113.9" {
		t.Fatalf("untrusted X-Forwarded-For must be ignored, got %q", got)
	}

	// 3. Default listen host binds to 127.0.0.1 when auth is disabled.
	unauthSrv := &Server{}
	if host, loopback := unauthSrv.effectiveListenHost(); host != "127.0.0.1" || !loopback {
		t.Fatalf("unauthenticated default host = (%q, %v), want (127.0.0.1, true)", host, loopback)
	}
	authSrv := &Server{Auth: "admin:pass"}
	if host, loopback := authSrv.effectiveListenHost(); host != "" || loopback {
		t.Fatalf("authenticated default host = (%q, %v), want ('', false)", host, loopback)
	}

	// 4. Integrations state file is AES-256-GCM encrypted on disk (plaintext secret absent).
	srv.integrationsMu.Lock()
	srv.integrations.TMDBAPIKey = "SUPER_SECRET_TMDB_TOKEN_999"
	if err := srv.saveIntegrationsLocked(); err != nil {
		srv.integrationsMu.Unlock()
		t.Fatalf("saveIntegrationsLocked: %v", err)
	}
	srv.integrationsMu.Unlock()
	rawDisk, err := os.ReadFile(srv.integrationsFilePath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawDisk), "SUPER_SECRET_TMDB_TOKEN_999") || !strings.Contains(string(rawDisk), secretEnvelopeTag) {
		t.Fatalf("integrations.json should be AES-256-GCM encrypted on disk, got: %s", string(rawDisk))
	}
	srv.integrationsMu.Lock()
	srv.integrationsLoaded = false
	srv.integrations = integrationsFile{}
	srv.ensureIntegrationsLoadedLocked()
	gotKey := srv.integrations.TMDBAPIKey
	srv.integrationsMu.Unlock()
	if gotKey != "SUPER_SECRET_TMDB_TOKEN_999" {
		t.Fatalf("decrypted TMDB key = %q, want SUPER_SECRET_TMDB_TOKEN_999", gotKey)
	}

	// 5. CSV export escapes formula injection payloads (=, +, -, @).
	if got := escapeCSVCell("=CMD|' /C calc'!A0"); got != "'=CMD|' /C calc'!A0" {
		t.Fatalf("escapeCSVCell did not neutralize formula: %q", got)
	}
	if got := escapeCSVCell("Inception"); got != "Inception" {
		t.Fatalf("escapeCSVCell altered benign title: %q", got)
	}
}

func TestSecurityShareLinkRangeBypassBlocked(t *testing.T) {
	srv, m := testMediaLibrary(t)
	handler := srv.handler()

	library := t.TempDir()
	configureMediaStorage(t, srv, library)
	movieDir := filepath.Join(library, "Movies")
	_ = os.MkdirAll(movieDir, 0o755)
	_ = os.WriteFile(filepath.Join(movieDir, "Guard.2026.mp4"), []byte("0123456789abcdefghijklmnopqrstuvwxyz"), 0o644)
	items := discoverMedia(t, m)
	link, err := srv.createMediaShareLink(items[0].ID, 3600, 1)
	if err != nil {
		t.Fatal(err)
	}

	// First request skipping byte 0 (Range: bytes=1-10) MUST count as view #1!
	req1 := httptest.NewRequest(http.MethodGet, "/api/share/"+link.Token+"/stream", nil)
	req1.RemoteAddr = "198.51.100.31:1234"
	req1.Header.Set("Range", "bytes=1-10")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusPartialContent {
		t.Fatalf("first range request = %d, want 206", rec1.Code)
	}

	// A second distinct IP attempting Range: bytes=1-10 MUST be rejected (maxViews=1 exhausted)!
	req2 := httptest.NewRequest(http.MethodGet, "/api/share/"+link.Token+"/stream", nil)
	req2.RemoteAddr = "198.51.100.32:1234"
	req2.Header.Set("Range", "bytes=1-10")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotFound {
		t.Fatalf("second client Range: bytes=1- bypass = %d, want 404", rec2.Code)
	}
}
