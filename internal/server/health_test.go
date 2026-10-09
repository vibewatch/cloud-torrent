package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHealthProbeAuthenticationAndDetails(t *testing.T) {
	s := testServer(t)
	s.Auth = "user:password"
	for _, endpoint := range []string{"/healthz", "/readyz"} {
		w := request(s, "GET", endpoint, "")
		if w.Code != 200 || strings.Contains(w.Body.String(), "Checks") || strings.Contains(w.Body.String(), s.engine.Config().DownloadDirectory) {
			t.Fatalf("unsafe or unavailable orchestrator probe: %d %s", w.Code, w.Body)
		}
		w = request(s, "HEAD", endpoint, "")
		if w.Code != 200 || w.Body.Len() != 0 {
			t.Fatalf("HEAD probe: %d %s", w.Code, w.Body)
		}
		if w := request(s, "POST", endpoint, ""); w.Code != 405 {
			t.Fatal("probe allowed mutation")
		}
	}
	if w := request(s, "GET", "/api/health", ""); w.Code != 401 {
		t.Fatal("detailed health leaked without authentication")
	}
	r := httptest.NewRequest("GET", "/api/health", nil)
	r.SetBasicAuth("user", "password")
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	var health healthReport
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &health) != nil || !health.Ready || !health.Checks["state"] || health.Status != "ok" {
		t.Fatalf("health diagnostics: %d %s", w.Code, w.Body)
	}
	for _, directory := range []string{s.engine.Config().DownloadDirectory, s.engine.Config().StateDirectory, filepath.Dir(s.ConfigPath)} {
		entries, err := os.ReadDir(directory)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".cloud-torrent-health-") {
				t.Fatal("health probe left a temporary file behind")
			}
		}
	}
}

func TestReadinessDetectsUnwritableConfigurationAndClosedEngine(t *testing.T) {
	s := testServer(t)
	original := s.ConfigPath
	s.ConfigPath = filepath.Join(t.TempDir(), "missing", "config.json")
	w := request(s, "GET", "/readyz", "")
	if w.Code != 503 || strings.Contains(w.Body.String(), "configuration") {
		t.Fatalf("readiness did not fail safely: %d %s", w.Code, w.Body)
	}
	health := s.health()
	if health.Ready || health.Checks["configuration"] || len(health.Warnings) == 0 {
		t.Fatalf("write failure not diagnosed: %+v", health)
	}
	s.ConfigPath = original
	if !s.health().Ready {
		t.Fatal("configuration recovery not recognized")
	}
	if err := s.engine.Close(); err != nil {
		t.Fatal(err)
	}
	if w := request(s, "GET", "/readyz", ""); w.Code != 503 {
		t.Fatal("closed engine reported ready")
	}
	if w := request(s, "GET", "/healthz", ""); w.Code != 200 {
		t.Fatal("liveness failed just because engine is unavailable")
	}
}

func TestReadinessProbesConfigurationStateInsteadOfDownloadMetadata(t *testing.T) {
	s := testServer(t)
	config := s.engine.Config()
	if err := os.MkdirAll(filepath.Join(config.DownloadDirectory, ".cloud-torrent"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(config.StateDirectory, config.StateDirectory+".saved"); err != nil {
		t.Fatal(err)
	}
	s.invalidateHealth()
	health := s.health()
	if health.Ready || health.Checks["state"] || !health.Checks["downloads"] ||
		!strings.Contains(strings.Join(health.Warnings, " "), "configuration volume") {
		t.Fatalf("state failure was attributed to downloads: %+v", health)
	}
	if err := os.Rename(config.StateDirectory+".saved", config.StateDirectory); err != nil {
		t.Fatal(err)
	}
	s.invalidateHealth()
	if !s.health().Ready {
		t.Fatal("state recovery was not recognized")
	}
}
func TestLowDiskIsWarningNotRestartLoop(t *testing.T) {
	s := testServer(t)
	s.statsMu.Lock()
	s.system.Set = true
	s.system.DiskTotal = 100 << 30
	s.system.DiskFree = 4 << 30
	s.statsMu.Unlock()
	health := s.health()
	if health.Status != "degraded" || !health.Ready || health.DiskFree != 4<<30 || len(health.Warnings) == 0 {
		t.Fatalf("missing low-space warning: %+v", health)
	}
	if w := request(s, "GET", "/readyz", ""); w.Code != 200 {
		t.Fatal("low disk space should warn, not cause endless restarts")
	}
	s.statsMu.Lock()
	s.system.DiskFree = 20 << 30
	s.statsMu.Unlock()
	if health := s.health(); health.Status != "ok" || len(health.Warnings) != 0 {
		t.Fatal("low-space warning did not clear")
	}
}

func TestBulkTransferAPI(t *testing.T) {
	s := testServer(t)
	for _, hash := range []string{strings.Repeat("1", 40), strings.Repeat("2", 40)} {
		if err := s.engine.NewMagnet("magnet:?xt=urn:btih:" + hash); err != nil {
			t.Fatal(err)
		}
	}
	for _, command := range []string{"start", "stop"} {
		w := request(s, "POST", "/api/torrents", command)
		if w.Code != 200 {
			t.Fatalf("bulk %s: %d %s", command, w.Code, w.Body)
		}
		for _, torrent := range s.engine.GetTorrents() {
			if torrent.Started != (command == "start") {
				t.Fatalf("bulk %s did not affect every transfer", command)
			}
		}
	}
	if w := request(s, "POST", "/api/torrents", "delete"); w.Code != 400 {
		t.Fatal("unsupported destructive bulk command accepted")
	}
	if w := request(s, "GET", "/api/torrents", ""); w.Code != 405 {
		t.Fatal("bulk mutation permitted over GET")
	}
}

func TestBandwidthConfigurationRoundTrip(t *testing.T) {
	s := testServer(t)
	config := s.engine.Config()
	config.DownloadRateLimit, config.UploadRateLimit = 64<<10, 16<<10
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if w := request(s, "POST", "/api/configure", string(data)); w.Code != 200 {
		t.Fatalf("bandwidth configuration: %d %s", w.Code, w.Body)
	}
	if !s.engine.Config().Equal(config) {
		t.Fatal("bandwidth limits were not applied")
	}
	if w := request(s, "POST", "/api/configure", `{"AutoStart":true}`); w.Code != 200 {
		t.Fatalf("partial settings update: %d %s", w.Code, w.Body)
	}
	if updated := s.engine.Config(); !updated.AutoStart || updated.DownloadRateLimit != config.DownloadRateLimit || updated.UploadRateLimit != config.UploadRateLimit {
		t.Fatal("partial configuration discarded bandwidth settings")
	}
	if w := request(s, "POST", "/api/configure", "null"); w.Code != 400 {
		t.Fatal("null configuration accepted")
	}
	saved, err := os.ReadFile(s.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	var diskConfig map[string]any
	if err := json.Unmarshal(saved, &diskConfig); err != nil || diskConfig["DownloadRateLimit"] != float64(64<<10) {
		t.Fatal("bandwidth limits were not persisted")
	}
	config.UploadRateLimit = -1
	data, _ = json.Marshal(config)
	if w := request(s, "POST", "/api/configure", string(data)); w.Code != 400 {
		t.Fatal("negative bandwidth limit was accepted")
	}
}
