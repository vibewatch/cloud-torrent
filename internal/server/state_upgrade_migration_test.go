package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLegacyStateUpgradeMigration verifies zero-loss cold upgrades from older
// v0.1.86-v0.1.119 plaintext JSON state files (integrations, fleet nodes, sync
// providers, salted-SHA256 profiles, and watch history) into the current
// AES-256-GCM encrypted & PBKDF2-hardened schema.
func TestLegacyStateUpgradeMigration(t *testing.T) {
	base := t.TempDir()
	cfgDir := filepath.Join(base, "config")
	stateDir := filepath.Join(cfgDir, "state")
	dlDir := filepath.Join(base, "downloads")
	mediaDir := filepath.Join(base, "media")
	for _, d := range []string{stateDir, dlDir, mediaDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfgPath := filepath.Join(cfgDir, "cloud-torrent.json")

	// 1. Seed legacy plaintext v0.1.119 config & state files.
	legacyCfg := map[string]any{
		"DownloadDirectory":     dlDir,
		"MediaDirectories":      []map[string]string{{"Name": "NAS", "Path": mediaDir}},
		"DefaultMediaDirectory": mediaDir,
		"IncomingPort":          50007,
		"AutoStart":             true,
		"EnableUpload":          true,
		"MaxActiveDownloads":    5,
	}
	rawCfg, _ := json.MarshalIndent(legacyCfg, "", "  ")
	if err := os.WriteFile(cfgPath, rawCfg, 0o600); err != nil {
		t.Fatal(err)
	}

	legacyIntegrations := `{"version":1,"tmdbApiKey":"LEGACY_TMDB_KEY_777","notifications":{"enabled":true,"telegramBotToken":"LEGACY_TG_BOT_TOKEN","telegramChatId":"12345"}}`
	if err := os.WriteFile(filepath.Join(stateDir, "integrations.json"), []byte(legacyIntegrations), 0o600); err != nil {
		t.Fatal(err)
	}

	legacyFleet := `[{"id":"node_hk","name":"HKPXY","baseUrl":"https://hkpxy.example.com","username":"admin","password":"LEGACY_PEER_PASSWORD"}]`
	if err := os.WriteFile(filepath.Join(stateDir, "fleet-nodes.json"), []byte(legacyFleet), 0o600); err != nil {
		t.Fatal(err)
	}

	legacySync := `{"traktClientId":"trakt-cid","traktAccessToken":"LEGACY_TRAKT_TOKEN","doubanUserId":"9988"}`
	if err := os.WriteFile(filepath.Join(stateDir, "sync-providers.json"), []byte(legacySync), 0o600); err != nil {
		t.Fatal(err)
	}

	// Legacy profile using old single-round salted SHA-256 PIN format.
	legacySalt := "aabbccdd11223344"
	legacyPinHash := hashProfilePIN(legacySalt, "4321")
	legacyProfiles, _ := json.Marshal([]userProfile{
		{ID: "default", Name: "Admin", Avatar: "🎬", Role: "admin", CreatedAt: 1},
		{ID: "p_kids", Name: "Kids", Avatar: "🧸", Role: "kid", PinSalt: legacySalt, PinHash: legacyPinHash, CreatedAt: 2},
	})
	if err := os.WriteFile(filepath.Join(stateDir, "profiles.json"), legacyProfiles, 0o600); err != nil {
		t.Fatal(err)
	}

	legacyHistory := `{"version":1,"items":[{"key":"path:Old.Film.mp4","title":"Old Film","position":125,"duration":600,"updatedAt":1700000000}]}`
	if err := os.WriteFile(filepath.Join(stateDir, "watch-history.json"), []byte(legacyHistory), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Boot a fresh Server pointing at the legacy config directory.
	srv := &Server{ConfigPath: cfgPath}
	c, err := srv.initialConfiguration()
	if err != nil {
		t.Fatalf("initialConfiguration failed on legacy config: %v", err)
	}
	if c.DownloadDirectory != dlDir || len(c.MediaDirectories) != 1 || c.MediaDirectories[0].Path != mediaDir {
		t.Fatalf("legacy config mismatch: %+v", c)
	}

	// 3. Verify all legacy plaintext secrets & records load without data loss.
	if got := srv.tmdbAPIKey(); got != "LEGACY_TMDB_KEY_777" {
		t.Fatalf("legacy TMDB key = %q, want LEGACY_TMDB_KEY_777", got)
	}
	if got := srv.getIntegrations().Notifications.TelegramBotToken; got != "LEGACY_TG_BOT_TOKEN" {
		t.Fatalf("legacy Telegram token = %q", got)
	}
	srv.fleetMu.Lock()
	srv.ensureFleetLoadedLocked()
	hk := srv.fleetNodes["node_hk"]
	srv.fleetMu.Unlock()
	if hk.Password != "LEGACY_PEER_PASSWORD" {
		t.Fatalf("legacy fleet node password = %q", hk.Password)
	}
	srv.syncMu.Lock()
	sc := srv.loadSyncConfigLocked()
	srv.syncMu.Unlock()
	if sc.TraktAccessToken != "LEGACY_TRAKT_TOKEN" || sc.DoubanUserID != "9988" {
		t.Fatalf("legacy sync config = %+v", sc)
	}
	hist := srv.listWatchHistory()
	if len(hist) != 1 || hist[0].Title != "Old Film" {
		t.Fatalf("legacy watch history = %+v", hist)
	}

	// 4. Verify legacy salted-SHA256 profile PIN still verifies cleanly.
	recPin := httptest.NewRecorder()
	srv.serveProfilesAPI(recPin, httptest.NewRequest(http.MethodPost, "/api/profiles/p_kids/verify", bytes.NewBufferString(`{"pin":"4321"}`)), "p_kids/verify")
	if recPin.Code != http.StatusOK {
		t.Fatalf("legacy SHA-256 PIN verify = %d: %s", recPin.Code, recPin.Body.String())
	}

	// 5. Saving transparently upgrades plaintext secret files to AES-256-GCM envelopes on disk.
	srv.integrationsMu.Lock()
	if err := srv.saveIntegrationsLocked(); err != nil {
		srv.integrationsMu.Unlock()
		t.Fatal(err)
	}
	srv.integrationsMu.Unlock()
	srv.fleetMu.Lock()
	if err := srv.saveFleetLocked(); err != nil {
		srv.fleetMu.Unlock()
		t.Fatal(err)
	}
	srv.fleetMu.Unlock()
	srv.syncMu.Lock()
	if err := srv.saveSyncConfigLocked(sc); err != nil {
		srv.syncMu.Unlock()
		t.Fatal(err)
	}
	srv.syncMu.Unlock()

	for name, secret := range map[string]string{
		"integrations.json":   "LEGACY_TMDB_KEY_777",
		"fleet-nodes.json":    "LEGACY_PEER_PASSWORD",
		"sync-providers.json": "LEGACY_TRAKT_TOKEN",
	} {
		diskBytes, err := os.ReadFile(filepath.Join(stateDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(diskBytes), secret) || !strings.Contains(string(diskBytes), secretEnvelopeTag) {
			t.Fatalf("%s was not upgraded to AES-256-GCM encrypted envelope: %s", name, string(diskBytes))
		}
	}
}
