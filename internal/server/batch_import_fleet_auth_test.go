package server

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBatchMediaImportPreviewAndConfirm(t *testing.T) {
	srv, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, srv, library)
	handler := srv.handler()

	writeExistingVideo(t, srv, "BatchAlpha.2024.1080p.x265.mp4")
	writeExistingVideo(t, srv, "BatchBeta.2025.1080p.x265.mkv")
	discoverMedia(t, m)

	recPrev := httptest.NewRecorder()
	handler.ServeHTTP(recPrev, httptest.NewRequest(http.MethodGet, "/api/media-library/batch-import/preview", nil))
	if recPrev.Code != http.StatusOK {
		t.Fatalf("GET batch-import preview = %d: %s", recPrev.Code, recPrev.Body.String())
	}
	var prev struct {
		Ready   []batchImportReadyEntry   `json:"ready"`
		Skipped []batchImportSkippedEntry `json:"skipped"`
	}
	if err := json.Unmarshal(recPrev.Body.Bytes(), &prev); err != nil {
		t.Fatal(err)
	}
	if len(prev.Ready) != 2 {
		t.Fatalf("expected 2 ready staged movies, got ready=%d skipped=%+v", len(prev.Ready), prev.Skipped)
	}

	items := make([]map[string]string, 0, len(prev.Ready))
	for _, r := range prev.Ready {
		items = append(items, map[string]string{"itemId": r.ItemID, "token": r.Token})
	}
	payload, _ := json.Marshal(map[string]any{"items": items, "fetchSubtitles": false})
	recConf := httptest.NewRecorder()
	handler.ServeHTTP(recConf, httptest.NewRequest(http.MethodPost, "/api/media-library/batch-import/confirm", bytes.NewReader(payload)))
	if recConf.Code != http.StatusOK {
		t.Fatalf("POST batch-import confirm = %d: %s", recConf.Code, recConf.Body.String())
	}
	var conf struct {
		Imported []string          `json:"imported"`
		Failed   map[string]string `json:"failed"`
	}
	if err := json.Unmarshal(recConf.Body.Bytes(), &conf); err != nil {
		t.Fatal(err)
	}
	if len(conf.Imported) != 2 || len(conf.Failed) != 0 {
		t.Fatalf("unexpected batch confirm result: %+v", conf)
	}
}

func TestBatchFilmListParsingStrictMatchingAndReleaseHint(t *testing.T) {
	parsed := parseFilmListText("Minari (2020)\nDrive My Car (2021)\nMinari (2020)\n# comment\nAnora (2024)\x1a")
	if len(parsed) != 3 {
		t.Fatalf("expected 3 deduplicated films, got %+v", parsed)
	}
	if !strictTitleYearMatch("Anora", 2024, "Anora 2024 1080p WEBRip x265 10bit AAC5 1 YTS") {
		t.Fatal("expected exact match for Anora 2024")
	}
	if strictTitleYearMatch("Shrek", 2001, "Shrek 2 2004 1080p BluRay x265") {
		t.Fatal("must reject sequel/wrong year Shrek 2 2004")
	}
	if strictTitleYearMatch("Parallel Mothers", 2021, "Parallel 2024 1080p WEBRip x265 YTS") {
		t.Fatal("must reject wrong film Parallel 2024")
	}
	rules := batchSearchRules{Quality: "1080p", Codec: "x265", MaxSizeGiB: 3.0, MinSizeMiB: 400, PreferYTS: true, ExcludeForeignDubs: true}
	if !matchesBatchRules("Anora 2024 1080p WEBRip x265 YTS", 2<<30, 50, rules) {
		t.Fatal("expected valid 2 GiB 1080p x265 release to match rules")
	}
	if matchesBatchRules("Anora 2024 1080p WEBRip x265 YTS", 4<<30, 50, rules) {
		t.Fatal("must reject 4 GiB release over 3 GiB ceiling")
	}
	if matchesBatchRules("Sonic The Hedgehog 2020 SWEDiSH 1080p BluRay x265", 2<<30, 5, rules) {
		t.Fatal("must reject single-language SWEDiSH dub")
	}

	hint, ok := extractReleaseHint("www.UIndex.org - How the Grinch Stole Christmas 2000 1080p WEB-DL HEVC x265 5.1 BONE")
	if !ok || hint.Year != 2000 || hint.Quality != "1080p" || hint.Codec != "x265" || !strings.Contains(hint.Title, "grinch") {
		t.Fatalf("unexpected release hint: ok=%v %+v", ok, hint)
	}
}

func TestDiskAutoPauseCircuitBreaker(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	if !srv.evaluateDiskCircuitBreaker(5<<30, 20) {
		t.Fatal("expected circuit breaker to trigger at 5 GiB < 20 GiB")
	}
	if srv.diskAutoPauseWarning() == "" {
		t.Fatal("expected active disk auto-pause warning")
	}
	if srv.evaluateDiskCircuitBreaker(25<<30, 20) {
		t.Fatal("expected circuit breaker to stay clear at 25 GiB")
	}
	if srv.diskAutoPauseWarning() != "" {
		t.Fatalf("expected warning to clear above hysteresis, got %q", srv.diskAutoPauseWarning())
	}
}

func TestFleetFederationOverviewMediaAndProxiedStream(t *testing.T) {
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/state":
			writeJSON(w, map[string]any{"Stats": map[string]any{"Version": "0.1.94"}, "Torrents": map[string]any{"h1": map[string]any{}}})
		case "/api/storage/overview":
			writeJSON(w, map[string]any{"roots": []map[string]any{{"freeBytes": 999999}}})
		case "/api/media-library":
			writeJSON(w, map[string]any{"items": []map[string]any{{"id": "remote1", "libraryTitle": "Remote Cinema"}}})
		case "/api/media-library/remote1/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("PEER_VIDEO_DATA"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer peer.Close()

	srv, _ := testMediaLibrary(t)
	// Explicitly opt into loopback peer dialing for this local httptest peer.
	srv.fleetDialer = (&net.Dialer{}).DialContext
	handler := srv.handler()

	// Register peer node.
	body, _ := json.Marshal(map[string]any{"name": "HKPXY", "baseUrl": peer.URL})
	recAdd := httptest.NewRecorder()
	handler.ServeHTTP(recAdd, httptest.NewRequest(http.MethodPost, "/api/fleet/nodes", bytes.NewReader(body)))
	if recAdd.Code != http.StatusOK {
		t.Fatalf("POST /api/fleet/nodes = %d: %s", recAdd.Code, recAdd.Body.String())
	}
	var added struct {
		Node publicFleetNode `json:"node"`
	}
	_ = json.Unmarshal(recAdd.Body.Bytes(), &added)

	// Overview probes peer cleanly.
	recOv := httptest.NewRecorder()
	handler.ServeHTTP(recOv, httptest.NewRequest(http.MethodGet, "/api/fleet/overview", nil))
	if recOv.Code != http.StatusOK || !strings.Contains(recOv.Body.String(), `"online":true`) {
		t.Fatalf("GET /api/fleet/overview = %d body=%s", recOv.Code, recOv.Body.String())
	}

	// Aggregated media + proxied stream.
	recMedia := httptest.NewRecorder()
	handler.ServeHTTP(recMedia, httptest.NewRequest(http.MethodGet, "/api/fleet/media", nil))
	if recMedia.Code != http.StatusOK || !strings.Contains(recMedia.Body.String(), "Remote Cinema") {
		t.Fatalf("GET /api/fleet/media = %d body=%s", recMedia.Code, recMedia.Body.String())
	}
	recStream := httptest.NewRecorder()
	handler.ServeHTTP(recStream, httptest.NewRequest(http.MethodGet, "/api/fleet/nodes/"+added.Node.ID+"/stream/remote1", nil))
	if recStream.Code != http.StatusOK || recStream.Body.String() != "PEER_VIDEO_DATA" {
		t.Fatalf("proxied peer stream = %d body=%q", recStream.Code, recStream.Body.String())
	}
}

func TestAuthRateLimitSessionCookieAndAuditLog(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	srv.Auth = "admin:topsecret"
	handler := srv.handler()

	// 1. Login via /api/auth/login issues HttpOnly session cookie that grants access without Basic Auth.
	recLogin := httptest.NewRecorder()
	handler.ServeHTTP(recLogin, httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"admin","password":"topsecret"}`)))
	if recLogin.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/login = %d: %s", recLogin.Code, recLogin.Body.String())
	}
	cookies := recLogin.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != authSessionCookieName || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly session cookie, got %+v", cookies)
	}
	reqAudit := httptest.NewRequest(http.MethodGet, "/api/audit-log", nil)
	reqAudit.AddCookie(cookies[0])
	recAudit := httptest.NewRecorder()
	handler.ServeHTTP(recAudit, reqAudit)
	if recAudit.Code != http.StatusOK || !strings.Contains(recAudit.Body.String(), "auth_login_success") {
		t.Fatalf("cookie-authenticated /api/audit-log = %d body=%s", recAudit.Code, recAudit.Body.String())
	}

	// 2. Logout clears cookie.
	recOut := httptest.NewRecorder()
	handler.ServeHTTP(recOut, httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil))
	if recOut.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/logout = %d", recOut.Code)
	}

	// 3. Repeated bad logins from same IP trigger 429 brute-force lockout.
	for i := 0; i < authFailMaxPerIP; i++ {
		reqBad := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"admin","password":"wrong"}`))
		reqBad.RemoteAddr = "203.0.113.42:12345"
		recBad := httptest.NewRecorder()
		handler.ServeHTTP(recBad, reqBad)
		if recBad.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i+1, recBad.Code)
		}
	}
	reqBlocked := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"admin","password":"topsecret"}`))
	reqBlocked.RemoteAddr = "203.0.113.42:12345"
	recBlocked := httptest.NewRecorder()
	handler.ServeHTTP(recBlocked, reqBlocked)
	if recBlocked.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 lockout after %d failures, got %d", authFailMaxPerIP, recBlocked.Code)
	}
}
