package server

import (
	"bytes"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStructuredLoggerAndStdLogBridge(t *testing.T) {
	if _, _, err := newEventLogger("bogus", "json", "0.1.115", &bytes.Buffer{}); err == nil {
		t.Fatal("expected error for invalid log level")
	}
	if _, _, err := newEventLogger("info", "xml", "0.1.115", &bytes.Buffer{}); err == nil {
		t.Fatal("expected error for invalid log format")
	}

	var buf bytes.Buffer
	logger, lvl, err := newEventLogger("warn", "json", "0.1.115", &buf)
	if err != nil || lvl != slog.LevelWarn {
		t.Fatalf("newEventLogger failed: err=%v lvl=%v", err, lvl)
	}
	logger.Info("filtered_info_message")
	if buf.Len() != 0 {
		t.Fatalf("expected info message filtered at warn level, got: %s", buf.String())
	}
	bridge := &stdLogBridge{logger: logger}
	stdLogger := log.New(bridge, "", 0)
	stdLogger.Printf("download failed: upstream timeout")
	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &record); err != nil {
		t.Fatalf("stdLogBridge did not emit valid JSON: %v (%q)", err, buf.String())
	}
	if record["service"] != "cloud-torrent" || record["version"] != "0.1.115" || record["level"] != "WARN" || record["source"] != "runtime" {
		t.Fatalf("unexpected bridged structured log fields: %#v", record)
	}
}

func TestPrometheusMetricsAndSecurityHeaders(t *testing.T) {
	s := testServer(t)
	s.version = "0.1.115"
	s.started = time.Now().Add(-5 * time.Second)
	s.recordMetricEvent("search_executed")

	// Regular HTTP response has Permissions-Policy but not HSTS over plain HTTP.
	w := request(s, http.MethodGet, "/healthz", "")
	if w.Code != http.StatusOK {
		t.Fatalf("healthz status = %d", w.Code)
	}
	if got := w.Header().Get("Permissions-Policy"); !strings.Contains(got, "camera=()") {
		t.Fatalf("missing Permissions-Policy header: %q", got)
	}
	if got := w.Header().Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("unexpected HSTS header over plain HTTP: %q", got)
	}

	// Behind a trusted HTTPS proxy, Strict-Transport-Security must be emitted.
	reqHTTPS := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	reqHTTPS.RemoteAddr = "127.0.0.1:45678"
	reqHTTPS.Header.Set("X-Forwarded-Proto", "https")
	recHTTPS := httptest.NewRecorder()
	s.handler().ServeHTTP(recHTTPS, reqHTTPS)
	if got := recHTTPS.Header().Get("Strict-Transport-Security"); !strings.Contains(got, "max-age=31536000") {
		t.Fatalf("expected HSTS header on HTTPS request, got: %q", got)
	}

	// Untrusted direct client spoofing X-Forwarded-Proto must NOT trigger HSTS.
	reqSpoof := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	reqSpoof.RemoteAddr = "203.0.113.55:45678"
	reqSpoof.Header.Set("X-Forwarded-Proto", "https")
	recSpoof := httptest.NewRecorder()
	s.handler().ServeHTTP(recSpoof, reqSpoof)
	if got := recSpoof.Header().Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("untrusted X-Forwarded-Proto must not emit HSTS, got: %q", got)
	}

	// Prometheus /metrics contains version info, HTTP RED counters, latency histogram, and domain counters.
	wm := request(s, http.MethodGet, "/metrics", "")
	if wm.Code != http.StatusOK {
		t.Fatalf("/metrics status = %d body=%s", wm.Code, wm.Body.String())
	}
	if ct := wm.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("unexpected /metrics Content-Type: %q", ct)
	}
	body := wm.Body.String()
	for _, want := range []string{
		`cloud_torrent_info{version="0.1.115"`,
		`cloud_torrent_http_requests_total{method="GET",route="/healthz",status_class="2xx"}`,
		`cloud_torrent_http_request_duration_seconds_bucket{route="/healthz",le="+Inf"}`,
		`cloud_torrent_events_total{event="search_executed"} 1`,
		`cloud_torrent_go_goroutines`,
		`cloud_torrent_torrents{state="total"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics missing expected metric %q", want)
		}
	}

	// Auth protection applies to /metrics when --auth is configured.
	s.Auth = "admin:secret"
	if wUnauth := request(s, http.MethodGet, "/metrics", ""); wUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /metrics, got %d", wUnauth.Code)
	}
}

func TestClientTelemetryIngestionSanitizationAndSummary(t *testing.T) {
	s := testServer(t)
	var logBuf bytes.Buffer
	s.eventLog = slog.New(slog.NewJSONHandler(&logBuf, nil))

	payload := `{
		"events": [
			{"type":"page_view","view":"movies"},
			{"type":"page_view","view":"discover"},
			{"type":"action","view":"discover","name":"search"},
			{"type":"vital","view":"movies","metric":"fcp","valueMs":320},
			{"type":"vital","view":"movies","metric":"fcp","valueMs":840},
			{"type":"playback","view":"media","name":"start","valueMs":610},
			{"type":"js_error","view":"media","name":"TypeError","message":"Failed reading /data/secret/Movie.mkv from https://tracker.example/announce?passkey=xyz"},
			{"type":"js_error","view":"media","name":"TypeError","message":"Failed reading /data/secret/Movie.mkv from https://tracker.example/announce?passkey=xyz"},
			{"type":"api_error","view":"library","route":"/api/library?path=SecretFolder","status":502,"message":"Bad Gateway"},
			{"type":"disallowed_event","view":"movies"}
		]
	}`
	w := request(s, http.MethodPost, "/api/telemetry", payload)
	if w.Code != http.StatusAccepted {
		t.Fatalf("POST /api/telemetry status = %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Accepted int `json:"accepted"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Accepted != 9 {
		t.Fatalf("unexpected telemetry accept response: %s", w.Body.String())
	}

	// Structured server log must contain sanitized client_error without secret filename or URL.
	logText := logBuf.String()
	if !strings.Contains(logText, `"msg":"client_error"`) {
		t.Fatalf("expected client_error structured log, got: %s", logText)
	}
	for _, secret := range []string{"Movie.mkv", "passkey=xyz", "SecretFolder", "tracker.example"} {
		if strings.Contains(logText, secret) {
			t.Fatalf("client_error log leaked PII/secret %q: %s", secret, logText)
		}
	}

	// Summary exposes views, vitals p50/p95, deduplicated recent errors, and topRoutes.
	ws := request(s, http.MethodGet, "/api/telemetry/summary", "")
	if ws.Code != http.StatusOK {
		t.Fatalf("GET /api/telemetry/summary status = %d", ws.Code)
	}
	var summary telemetrySummary
	if err := json.Unmarshal(ws.Body.Bytes(), &summary); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if summary.TotalEvents != 9 || summary.TotalErrors != 3 {
		t.Fatalf("unexpected totals: events=%d errors=%d", summary.TotalEvents, summary.TotalErrors)
	}
	if summary.Views["movies"] != 1 || summary.Actions["search"] != 1 {
		t.Fatalf("unexpected views/actions: %#v %#v", summary.Views, summary.Actions)
	}
	if summary.Vitals["fcp"].Samples != 2 || summary.Vitals["ttff"].Samples != 1 {
		t.Fatalf("unexpected vitals: %#v", summary.Vitals)
	}
	if len(summary.RecentErrors) != 2 {
		t.Fatalf("expected 2 deduplicated recent error records, got %d: %#v", len(summary.RecentErrors), summary.RecentErrors)
	}
	for _, rec := range summary.RecentErrors {
		if strings.Contains(rec.Message, "Movie.mkv") || strings.Contains(rec.Route, "SecretFolder") {
			t.Fatalf("telemetry summary leaked PII: %#v", rec)
		}
		if rec.Kind == "js_error" && rec.Count != 2 {
			t.Fatalf("expected duplicate js_error to aggregate count=2, got %d", rec.Count)
		}
	}

	// Diagnostics report embeds memory, route latency summaries, and telemetry snapshot.
	wd := request(s, http.MethodGet, "/api/diagnostics", "")
	if wd.Code != http.StatusOK {
		t.Fatalf("GET /api/diagnostics status = %d", wd.Code)
	}
	var diag diagnosticsReport
	if err := json.Unmarshal(wd.Body.Bytes(), &diag); err != nil {
		t.Fatalf("decode diagnostics: %v", err)
	}
	if diag.Memory.SysBytes == 0 || len(diag.HTTP.Routes) == 0 || diag.Telemetry.TotalEvents != 9 {
		t.Fatalf("diagnostics missing enriched fields: mem=%#v routes=%d telemetry=%#v", diag.Memory, len(diag.HTTP.Routes), diag.Telemetry)
	}

	// Rate limit protects POST /api/telemetry from flood abuse.
	now := time.Now().UTC()
	for i := 0; i < telemetryMaxBatchesPerMin; i++ {
		if !s.telemetry.allowIP("203.0.113.9", now) {
			t.Fatalf("rate limit tripped early at %d", i)
		}
	}
	if s.telemetry.allowIP("203.0.113.9", now) {
		t.Fatal("expected telemetry rate limit to reject burst beyond per-minute cap")
	}
}
