package server

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

func makeTestRS256JWT(t *testing.T, priv *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdrBytes, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid})
	payBytes, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(hdrBytes) + "." + base64.RawURLEncoding.EncodeToString(payBytes)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func makeTestJWKS(pub *rsa.PublicKey, kid string) []byte {
	eBytes := big.NewInt(int64(pub.E)).Bytes()
	raw, _ := json.Marshal(map[string]any{
		"keys": []map[string]any{{
			"kty": "RSA",
			"use": "sig",
			"alg": "RS256",
			"kid": kid,
			"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e":   base64.RawURLEncoding.EncodeToString(eBytes),
		}},
	})
	return raw
}

func TestAuthSetupModePersistentSessionsAndCLIBreakGlass(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	srv.SetupMode = true
	setupTok := srv.initSetupMode()
	if setupTok == "" || !srv.isSetupModeActive() {
		t.Fatal("expected active first-run setup token")
	}
	handler := srv.handler()

	// Wrong setup token is rejected.
	recBad := httptest.NewRecorder()
	handler.ServeHTTP(recBad, httptest.NewRequest(http.MethodPost, "/api/auth/setup", bytes.NewBufferString(`{"setupToken":"wrong","username":"admin@example.com","password":"Password123!"}`)))
	if recBad.Code != http.StatusUnauthorized {
		t.Fatalf("bad setup token = %d, want 401", recBad.Code)
	}

	// Valid setup token creates initial admin with email, disables setup mode, and sets session cookie.
	body, _ := json.Marshal(map[string]string{
		"setupToken": setupTok,
		"username":   "owner@example.com",
		"password":   "Password123!",
	})
	recOK := httptest.NewRecorder()
	handler.ServeHTTP(recOK, httptest.NewRequest(http.MethodPost, "/api/auth/setup", bytes.NewReader(body)))
	if recOK.Code != http.StatusOK {
		t.Fatalf("setup = %d: %s", recOK.Code, recOK.Body.String())
	}
	if srv.isSetupModeActive() {
		t.Fatal("setup mode should disable after initial admin creation")
	}
	var sessCookie *http.Cookie
	for _, c := range recOK.Result().Cookies() {
		if c.Name == authSessionCookieName {
			sessCookie = c
		}
	}
	if sessCookie == nil {
		t.Fatal("expected ct_session cookie after setup")
	}

	// Simulate server restart: new Server instance pointing to same ConfigPath keeps session valid!
	restarted := &Server{ConfigPath: srv.ConfigPath}
	if _, _, ok := restarted.parseSessionCookie(&http.Request{Header: http.Header{"Cookie": []string{sessCookie.String()}}}); !ok {
		t.Fatal("expected persisted session cookie to survive restart")
	}

	// CLI break-glass reset-admin updates password and revokes prior sessions.
	if err := RunAuthCLI([]string{"reset-admin", "--config-path", srv.ConfigPath, "--username", "owner@example.com", "--password", "Recovered999!"}); err != nil {
		t.Fatalf("RunAuthCLI reset-admin: %v", err)
	}
	reloaded := &Server{ConfigPath: srv.ConfigPath}
	if _, _, ok := reloaded.parseSessionCookie(&http.Request{Header: http.Header{"Cookie": []string{sessCookie.String()}}}); ok {
		t.Fatal("expected old session to be revoked after CLI reset-admin")
	}
	if _, ok := reloaded.authenticateLocalCredentials("owner@example.com", "Recovered999!"); !ok {
		t.Fatal("expected reset-admin password to authenticate")
	}
}

func TestAuthFourRoleRBACStateRedactionAndLocationIsolation(t *testing.T) {
	srv, m := testMediaLibrary(t)
	srv.Auth = "root:RootPass123!"
	libA := t.TempDir()
	libB := t.TempDir()
	cfg := srv.engine.Config()
	cfg.MediaDirectories = []engine.MediaDirectory{
		{Name: "Kids", Path: libA},
		{Name: "Adults", Path: libB},
	}
	cfg.DefaultMediaDirectory = libA
	if err := srv.reconfigure(cfg); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(libA, "Cartoon.2025.mp4"), []byte("KIDS_VIDEO"), 0o644)
	_ = os.WriteFile(filepath.Join(libB, "Thriller.2025.mp4"), []byte("ADULT_VIDEO"), 0o644)
	items := discoverMedia(t, m)
	var kidsItemID, adultItemID string
	for _, it := range items {
		if strings.Contains(it.FileName, "Cartoon") {
			kidsItemID = it.ID
		} else if strings.Contains(it.FileName, "Thriller") {
			adultItemID = it.ID
		}
	}
	if kidsItemID == "" || adultItemID == "" {
		t.Fatalf("expected both discovered items, got %+v", items)
	}
	locKids := stableMediaItemID("location", libA)
	handler := srv.handler()

	// Admin creates a member user and a location-restricted viewer user.
	createUser := func(payload map[string]any) {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/auth/users", bytes.NewReader(raw))
		req.SetBasicAuth("root", "RootPass123!")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("create user %v = %d: %s", payload["username"], rec.Code, rec.Body.String())
		}
	}
	createUser(map[string]any{"username": "member1", "role": "member", "password": "MemberPass1!"})
	createUser(map[string]any{"username": "kidview", "role": "viewer", "password": "ViewerPass1!", "allowedLocations": []string{locKids}})

	// Member gets redacted /api/state (no host paths), can create share link, cannot configure or read diagnostics/metrics.
	reqState := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	reqState.SetBasicAuth("member1", "MemberPass1!")
	recState := httptest.NewRecorder()
	handler.ServeHTTP(recState, reqState)
	if recState.Code != http.StatusOK {
		t.Fatalf("member /api/state = %d", recState.Code)
	}
	if strings.Contains(recState.Body.String(), libA) || strings.Contains(recState.Body.String(), filepath.Dir(srv.ConfigPath)) {
		t.Fatalf("member /api/state leaked host filesystem paths: %s", recState.Body.String())
	}
	reqShare := httptest.NewRequest(http.MethodPost, "/api/media/share", bytes.NewBufferString(`{"itemId":"`+kidsItemID+`"}`))
	reqShare.SetBasicAuth("member1", "MemberPass1!")
	recShare := httptest.NewRecorder()
	handler.ServeHTTP(recShare, reqShare)
	if recShare.Code != http.StatusOK {
		t.Fatalf("member POST /api/media/share = %d: %s", recShare.Code, recShare.Body.String())
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/configure"},
		{http.MethodGet, "/api/diagnostics"},
		{http.MethodGet, "/metrics"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(`{}`))
		req.SetBasicAuth("member1", "MemberPass1!")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("member %s %s = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}

	// Viewer restricted to Kids location only sees Cartoon in /api/media-library and is 403 blocked on Thriller content!
	reqLib := httptest.NewRequest(http.MethodGet, "/api/media-library?storage=stored", nil)
	reqLib.SetBasicAuth("kidview", "ViewerPass1!")
	recLib := httptest.NewRecorder()
	handler.ServeHTTP(recLib, reqLib)
	if recLib.Code != http.StatusOK || !strings.Contains(recLib.Body.String(), "Cartoon") || strings.Contains(recLib.Body.String(), "Thriller") {
		t.Fatalf("location isolation failed: %d body=%s", recLib.Code, recLib.Body.String())
	}
	reqAdult := httptest.NewRequest(http.MethodGet, "/api/media-library/"+adultItemID+"/content", nil)
	reqAdult.SetBasicAuth("kidview", "ViewerPass1!")
	recAdult := httptest.NewRecorder()
	handler.ServeHTTP(recAdult, reqAdult)
	if recAdult.Code != http.StatusForbidden {
		t.Fatalf("viewer accessing disallowed location content = %d, want 403", recAdult.Code)
	}
	reqKid := httptest.NewRequest(http.MethodGet, "/api/media-library/"+kidsItemID+"/content", nil)
	reqKid.SetBasicAuth("kidview", "ViewerPass1!")
	recKid := httptest.NewRecorder()
	handler.ServeHTTP(recKid, reqKid)
	if recKid.Code != http.StatusOK || recKid.Body.String() != "KIDS_VIDEO" {
		t.Fatalf("viewer accessing allowed location content = %d body=%q", recKid.Code, recKid.Body.String())
	}
}

func TestAuthScopedTokensDevicePairingAndSignedM3U(t *testing.T) {
	srv, m := testMediaLibrary(t)
	srv.Auth = "admin:TopSecret123!"
	srv.PublicURL = "https://cinema.example.com"
	lib := t.TempDir()
	configureMediaStorage(t, srv, lib)
	_ = os.WriteFile(filepath.Join(lib, "Film.2026.mp4"), []byte("SIGNED_STREAM_BYTES"), 0o644)
	items := discoverMedia(t, m)
	itemID := items[0].ID
	handler := srv.handler()

	// 1. Create Prometheus metrics:read token -> allowed on /metrics, forbidden on /api/configure!
	reqMetTok := httptest.NewRequest(http.MethodPost, "/api/auth/tokens", bytes.NewBufferString(`{"kind":"metrics","name":"Prom"}`))
	reqMetTok.SetBasicAuth("admin", "TopSecret123!")
	recMetTok := httptest.NewRecorder()
	handler.ServeHTTP(recMetTok, reqMetTok)
	if recMetTok.Code != http.StatusOK {
		t.Fatalf("create metrics token = %d: %s", recMetTok.Code, recMetTok.Body.String())
	}
	var metResp struct {
		Token  string          `json:"token"`
		Record publicAuthToken `json:"record"`
	}
	_ = json.Unmarshal(recMetTok.Body.Bytes(), &metResp)

	reqMetrics := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqMetrics.Header.Set("Authorization", "Bearer "+metResp.Token)
	recMetrics := httptest.NewRecorder()
	handler.ServeHTTP(recMetrics, reqMetrics)
	if recMetrics.Code != http.StatusOK {
		t.Fatalf("metrics token GET /metrics = %d, want 200", recMetrics.Code)
	}
	reqMetCfg := httptest.NewRequest(http.MethodPost, "/api/configure", bytes.NewBufferString(`{}`))
	reqMetCfg.Header.Set("Authorization", "Bearer "+metResp.Token)
	recMetCfg := httptest.NewRecorder()
	handler.ServeHTTP(recMetCfg, reqMetCfg)
	if recMetCfg.Code != http.StatusForbidden {
		t.Fatalf("metrics token POST /api/configure = %d, want 403", recMetCfg.Code)
	}

	// 2. 60s One-Time Mobile Pairing Code -> exchange for Bearer device token -> single-use enforced -> revocable!
	reqPair := httptest.NewRequest(http.MethodPost, "/api/auth/device/pair", bytes.NewBufferString(`{"lanUrl":"http://192.168.1.10:3000"}`))
	reqPair.SetBasicAuth("admin", "TopSecret123!")
	recPair := httptest.NewRecorder()
	handler.ServeHTTP(recPair, reqPair)
	if recPair.Code != http.StatusOK {
		t.Fatalf("device pair = %d: %s", recPair.Code, recPair.Body.String())
	}
	var pairResp struct {
		Code       string `json:"code"`
		PairingURI string `json:"pairingUri"`
	}
	_ = json.Unmarshal(recPair.Body.Bytes(), &pairResp)
	if !strings.Contains(pairResp.PairingURI, "https%3A%2F%2Fcinema.example.com") || !strings.Contains(pairResp.PairingURI, "code=") {
		t.Fatalf("unexpected pairing URI: %s", pairResp.PairingURI)
	}

	exBody, _ := json.Marshal(map[string]string{"code": pairResp.Code, "deviceName": "iPhone 16"})
	recEx := httptest.NewRecorder()
	handler.ServeHTTP(recEx, httptest.NewRequest(http.MethodPost, "/api/auth/device/exchange", bytes.NewReader(exBody)))
	if recEx.Code != http.StatusOK {
		t.Fatalf("device exchange = %d: %s", recEx.Code, recEx.Body.String())
	}
	var exResp struct {
		Token   string `json:"token"`
		TokenID string `json:"tokenId"`
	}
	_ = json.Unmarshal(recEx.Body.Bytes(), &exResp)
	if !strings.HasPrefix(exResp.Token, "ct_dev_") {
		t.Fatalf("unexpected device token: %q", exResp.Token)
	}
	// Replay of one-time code MUST fail 401!
	recReplay := httptest.NewRecorder()
	handler.ServeHTTP(recReplay, httptest.NewRequest(http.MethodPost, "/api/auth/device/exchange", bytes.NewReader(exBody)))
	if recReplay.Code != http.StatusUnauthorized {
		t.Fatalf("pairing code replay = %d, want 401", recReplay.Code)
	}
	// Device Bearer token authenticates /api/state cleanly, and fails after DELETE revoke.
	reqDevState := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	reqDevState.Header.Set("Authorization", "Bearer "+exResp.Token)
	recDevState := httptest.NewRecorder()
	handler.ServeHTTP(recDevState, reqDevState)
	if recDevState.Code != http.StatusOK {
		t.Fatalf("device token /api/state = %d, want 200", recDevState.Code)
	}
	reqRevoke := httptest.NewRequest(http.MethodDelete, "/api/auth/tokens/"+exResp.TokenID, nil)
	reqRevoke.SetBasicAuth("admin", "TopSecret123!")
	handler.ServeHTTP(httptest.NewRecorder(), reqRevoke)
	recAfterRevoke := httptest.NewRecorder()
	handler.ServeHTTP(recAfterRevoke, reqDevState)
	if recAfterRevoke.Code != http.StatusUnauthorized {
		t.Fatalf("revoked device token = %d, want 401", recAfterRevoke.Code)
	}

	// 3. M3U playlist embeds short-lived signed URL using PublicURL; external player streams without auth!
	reqM3U := httptest.NewRequest(http.MethodGet, "/api/media-library/"+itemID+"/playlist.m3u", nil)
	reqM3U.SetBasicAuth("admin", "TopSecret123!")
	recM3U := httptest.NewRecorder()
	handler.ServeHTTP(recM3U, reqM3U)
	if recM3U.Code != http.StatusOK {
		t.Fatalf("playlist.m3u = %d", recM3U.Code)
	}
	var signedURL string
	for _, line := range strings.Split(recM3U.Body.String(), "\n") {
		if strings.HasPrefix(line, "https://cinema.example.com/api/media-library/") {
			signedURL = strings.TrimSpace(line)
			break
		}
	}
	if signedURL == "" || !strings.Contains(signedURL, "sig=") {
		t.Fatalf("expected signed URL in M3U, got:\n%s", recM3U.Body.String())
	}
	parsedSigned, _ := url.Parse(signedURL)
	recPlay := httptest.NewRecorder()
	handler.ServeHTTP(recPlay, httptest.NewRequest(http.MethodGet, parsedSigned.RequestURI(), nil))
	if recPlay.Code != http.StatusOK || recPlay.Body.String() != "SIGNED_STREAM_BYTES" {
		t.Fatalf("signed M3U stream = %d body=%q", recPlay.Code, recPlay.Body.String())
	}
	// Tampering signature must return 401!
	recTamper := httptest.NewRecorder()
	handler.ServeHTTP(recTamper, httptest.NewRequest(http.MethodGet, parsedSigned.Path+"?exp=9999999999&sig=deadbeef", nil))
	if recTamper.Code != http.StatusUnauthorized {
		t.Fatalf("tampered signed URL = %d, want 401", recTamper.Code)
	}
}

func TestAuthReverseProxyForwardAuthAndCloudflareAccessJWT(t *testing.T) {
	// 1. Fail-safe config check rejects insecure wildcard proxy without secret.
	badSrv := &Server{AuthProxyHeader: "Remote-User", TrustedProxies: "0.0.0.0/0"}
	if err := badSrv.validateAuthProxyConfig(); err == nil {
		t.Fatal("expected wildcard TrustedProxies without secret to be rejected")
	}

	// 2. Trusted-proxy Forward-Auth with X-Proxy-Secret and group mapping.
	srv, _ := testMediaLibrary(t)
	srv.AuthProxyHeader = "Remote-User"
	srv.AuthProxyGroupsHeader = "Remote-Groups"
	srv.AuthProxySecret = "shared-proxy-key"
	srv.OIDCAdminGroups = "nas-admins"
	srv.OIDCViewerGroups = "family"
	handler := srv.handler()

	// Direct untrusted IP spoofing header is rejected.
	reqSpoof := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	reqSpoof.RemoteAddr = "203.0.113.99:4444"
	reqSpoof.Header.Set("Remote-User", "alice@example.com")
	reqSpoof.Header.Set("X-Proxy-Secret", "shared-proxy-key")
	recSpoof := httptest.NewRecorder()
	handler.ServeHTTP(recSpoof, reqSpoof)
	if recSpoof.Code != http.StatusUnauthorized {
		t.Fatalf("untrusted forward-auth spoof = %d, want 401", recSpoof.Code)
	}

	// Trusted proxy with wrong secret is rejected.
	reqWrongSec := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	reqWrongSec.RemoteAddr = "127.0.0.1:4444"
	reqWrongSec.Header.Set("Remote-User", "alice@example.com")
	reqWrongSec.Header.Set("X-Proxy-Secret", "wrong")
	recWrongSec := httptest.NewRecorder()
	handler.ServeHTTP(recWrongSec, reqWrongSec)
	if recWrongSec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong X-Proxy-Secret = %d, want 401", recWrongSec.Code)
	}

	// Trusted proxy with valid secret + group authenticates cleanly.
	reqGood := httptest.NewRequest(http.MethodGet, "/api/auth/status", nil)
	reqGood.RemoteAddr = "127.0.0.1:4444"
	reqGood.Header.Set("Remote-User", "alice@example.com")
	reqGood.Header.Set("Remote-Groups", "nas-admins")
	reqGood.Header.Set("X-Proxy-Secret", "shared-proxy-key")
	recGood := httptest.NewRecorder()
	handler.ServeHTTP(recGood, reqGood)
	if recGood.Code != http.StatusOK || !strings.Contains(recGood.Body.String(), `"role":"admin"`) {
		t.Fatalf("valid forward-auth = %d body=%s", recGood.Code, recGood.Body.String())
	}

	// 3. Cloudflare Access RS256 JWT verification against JWKS endpoint.
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwksBytes := makeTestJWKS(&priv.PublicKey, "cf-key-1")
	cfMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cdn-cgi/access/certs" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(jwksBytes)
			return
		}
		http.NotFound(w, r)
	}))
	defer cfMock.Close()

	cfSrv, _ := testMediaLibrary(t)
	cfSrv.CFAccessTeamDomain = cfMock.URL
	cfSrv.CFAccessAudience = "aud-tag-123"
	cfSrv.OIDCAllowedEmails = "cfuser@example.com:admin"
	cfSrv.authOutboundClient = cfMock.Client()
	cfHandler := cfSrv.handler()

	goodJWT := makeTestRS256JWT(t, priv, "cf-key-1", map[string]any{
		"iss":   cfMock.URL,
		"aud":   []string{"aud-tag-123"},
		"sub":   "cf-sub-1",
		"email": "cfuser@example.com",
		"exp":   time.Now().Add(10 * time.Minute).Unix(),
	})
	reqCF := httptest.NewRequest(http.MethodGet, "/api/auth/status", nil)
	reqCF.Header.Set("Cf-Access-Jwt-Assertion", goodJWT)
	recCF := httptest.NewRecorder()
	cfHandler.ServeHTTP(recCF, reqCF)
	if recCF.Code != http.StatusOK || !strings.Contains(recCF.Body.String(), `"authenticated":true`) || !strings.Contains(recCF.Body.String(), `"role":"admin"`) {
		t.Fatalf("valid CF Access JWT = %d body=%s", recCF.Code, recCF.Body.String())
	}
	badAudJWT := makeTestRS256JWT(t, priv, "cf-key-1", map[string]any{
		"iss":   cfMock.URL,
		"aud":   []string{"wrong-aud"},
		"sub":   "cf-sub-1",
		"email": "cfuser@example.com",
		"exp":   time.Now().Add(10 * time.Minute).Unix(),
	})
	reqCFBad := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	reqCFBad.Header.Set("Cf-Access-Jwt-Assertion", badAudJWT)
	recCFBad := httptest.NewRecorder()
	cfHandler.ServeHTTP(recCFBad, reqCFBad)
	if recCFBad.Code != http.StatusUnauthorized {
		t.Fatalf("wrong CF Access audience = %d, want 401", recCFBad.Code)
	}
}

func TestAuthOIDCPKCEAndAdminInviteSocialOrEmailActivation(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwksBytes := makeTestJWKS(&priv.PublicKey, "oidc-k1")

	var nextEmail string
	var nextSub string
	var observedChallenge string
	var observedNonce string

	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			writeJSON(w, map[string]any{
				"issuer":                 idp.URL,
				"authorization_endpoint": idp.URL + "/authorize",
				"token_endpoint":         idp.URL + "/token",
				"jwks_uri":               idp.URL + "/jwks",
			})
		case "/jwks":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(jwksBytes)
		case "/token":
			_ = r.ParseForm()
			verifier := r.FormValue("code_verifier")
			if pkceS256Challenge(verifier) != observedChallenge {
				http.Error(w, "PKCE S256 mismatch", http.StatusBadRequest)
				return
			}
			idTok := makeTestRS256JWT(t, priv, "oidc-k1", map[string]any{
				"iss":            idp.URL,
				"aud":            "ct-client",
				"sub":            nextSub,
				"email":          nextEmail,
				"email_verified": true,
				"name":           nextEmail,
				"nonce":          observedNonce,
				"exp":            time.Now().Add(10 * time.Minute).Unix(),
			})
			writeJSON(w, map[string]any{"access_token": "at_123", "id_token": idTok})
		default:
			http.NotFound(w, r)
		}
	}))
	defer idp.Close()

	srv, _ := testMediaLibrary(t)
	srv.Auth = "admin:AdminPass123!"
	srv.PublicURL = "https://cinema.example.com"
	srv.OIDCIssuer = idp.URL
	srv.OIDCClientID = "ct-client"
	srv.OIDCClientSecret = "ct-secret"
	srv.authOutboundClient = idp.Client()
	handler := srv.handler()

	runOIDCLogin := func(email, sub string) *httptest.ResponseRecorder {
		nextEmail, nextSub = email, sub
		recStart := httptest.NewRecorder()
		handler.ServeHTTP(recStart, httptest.NewRequest(http.MethodGet, "/api/auth/oauth/start", nil))
		if recStart.Code != http.StatusFound {
			t.Fatalf("oauth start = %d: %s", recStart.Code, recStart.Body.String())
		}
		loc, _ := url.Parse(recStart.Header().Get("Location"))
		observedChallenge = loc.Query().Get("code_challenge")
		observedNonce = loc.Query().Get("nonce")
		state := loc.Query().Get("state")
		if loc.Query().Get("redirect_uri") != "https://cinema.example.com/api/auth/oauth/callback" {
			t.Fatalf("redirect_uri did not use PublicURL: %s", loc.Query().Get("redirect_uri"))
		}
		reqCb := httptest.NewRequest(http.MethodGet, "/api/auth/oauth/callback?code=authcode1&state="+url.QueryEscape(state), nil)
		for _, c := range recStart.Result().Cookies() {
			reqCb.AddCookie(c)
		}
		recCb := httptest.NewRecorder()
		handler.ServeHTTP(recCb, reqCb)
		return recCb
	}

	// 1. Uninvited stranger is denied (403) by default!
	recStranger := runOIDCLogin("stranger@gmail.com", "sub-stranger")
	if recStranger.Code != http.StatusForbidden {
		t.Fatalf("uninvited OIDC user = %d, want 403", recStranger.Code)
	}

	// 2. Admin invites friend@gmail.com as member -> friend signs in directly via Social/OIDC without even clicking invite link!
	reqInv1 := httptest.NewRequest(http.MethodPost, "/api/auth/invites", bytes.NewBufferString(`{"email":"friend@gmail.com","role":"member"}`))
	reqInv1.SetBasicAuth("admin", "AdminPass123!")
	recInv1 := httptest.NewRecorder()
	handler.ServeHTTP(recInv1, reqInv1)
	if recInv1.Code != http.StatusOK {
		t.Fatalf("invite friend = %d: %s", recInv1.Code, recInv1.Body.String())
	}

	recFriend := runOIDCLogin("friend@gmail.com", "sub-friend")
	if recFriend.Code != http.StatusFound || recFriend.Header().Get("Location") != "/" {
		t.Fatalf("invited social OIDC login = %d loc=%q body=%s", recFriend.Code, recFriend.Header().Get("Location"), recFriend.Body.String())
	}
	var friendCookie *http.Cookie
	for _, c := range recFriend.Result().Cookies() {
		if c.Name == authSessionCookieName {
			friendCookie = c
		}
	}
	if friendCookie == nil {
		t.Fatal("expected session cookie for invited OIDC user")
	}
	reqFriendStatus := httptest.NewRequest(http.MethodGet, "/api/auth/status", nil)
	reqFriendStatus.AddCookie(friendCookie)
	recFriendStatus := httptest.NewRecorder()
	handler.ServeHTTP(recFriendStatus, reqFriendStatus)
	if !strings.Contains(recFriendStatus.Body.String(), `"role":"member"`) {
		t.Fatalf("invited OIDC user should inherit member role, got: %s", recFriendStatus.Body.String())
	}

	// 3. Admin invites mom@example.com as viewer -> activates via invite link with password -> logs in via email + password!
	reqInv2 := httptest.NewRequest(http.MethodPost, "/api/auth/invites", bytes.NewBufferString(`{"email":"mom@example.com","role":"viewer"}`))
	reqInv2.SetBasicAuth("admin", "AdminPass123!")
	recInv2 := httptest.NewRecorder()
	handler.ServeHTTP(recInv2, reqInv2)
	if recInv2.Code != http.StatusOK {
		t.Fatalf("invite mom = %d: %s", recInv2.Code, recInv2.Body.String())
	}
	var inv2 struct {
		InvitePath string `json:"invitePath"`
	}
	_ = json.Unmarshal(recInv2.Body.Bytes(), &inv2)
	invParsed, _ := url.Parse(inv2.InvitePath)
	invToken := invParsed.Query().Get("invite")
	if invToken == "" {
		t.Fatalf("missing invite token in %q", inv2.InvitePath)
	}

	recInfo := httptest.NewRecorder()
	handler.ServeHTTP(recInfo, httptest.NewRequest(http.MethodGet, "/api/auth/invite/info?token="+url.QueryEscape(invToken), nil))
	if recInfo.Code != http.StatusOK || !strings.Contains(recInfo.Body.String(), "mom@example.com") {
		t.Fatalf("invite info = %d body=%s", recInfo.Code, recInfo.Body.String())
	}

	acceptBody, _ := json.Marshal(map[string]string{"token": invToken, "password": "MomPassword123!"})
	recAccept := httptest.NewRecorder()
	handler.ServeHTTP(recAccept, httptest.NewRequest(http.MethodPost, "/api/auth/invite/accept", bytes.NewReader(acceptBody)))
	if recAccept.Code != http.StatusOK {
		t.Fatalf("invite accept = %d: %s", recAccept.Code, recAccept.Body.String())
	}
	// Re-using burned invite token MUST fail 401!
	recReuse := httptest.NewRecorder()
	handler.ServeHTTP(recReuse, httptest.NewRequest(http.MethodPost, "/api/auth/invite/accept", bytes.NewReader(acceptBody)))
	if recReuse.Code != http.StatusUnauthorized {
		t.Fatalf("invite token reuse = %d, want 401", recReuse.Code)
	}
	// Mom can now log in using her email + password!
	recMomLogin := httptest.NewRecorder()
	handler.ServeHTTP(recMomLogin, httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"mom@example.com","password":"MomPassword123!"}`)))
	if recMomLogin.Code != http.StatusOK || !strings.Contains(recMomLogin.Body.String(), `"role":"viewer"`) {
		t.Fatalf("mom email login = %d body=%s", recMomLogin.Code, recMomLogin.Body.String())
	}
}
