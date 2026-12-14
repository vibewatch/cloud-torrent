package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStorageGuardianOverviewAndConfirmedCleanup(t *testing.T) {
	srv, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, srv, library)
	handler := srv.handler()

	// Create a stored movie + a staged unimported download.
	movieDir := filepath.Join(library, "Movies")
	if err := os.MkdirAll(movieDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(movieDir, "OldFilm.2020.mp4"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	writeExistingVideo(t, srv, "StagedClip.2026.1080p.mp4")

	items := discoverMedia(t, m)
	var storedID string
	for _, it := range items {
		if it.StorageState == "stored" {
			storedID = it.ID
		}
	}
	if storedID == "" {
		t.Fatal("expected stored movie in library")
	}

	// Mark stored movie as completed 45 days ago.
	srv.watchHistoryMu.Lock()
	srv.ensureWatchHistoryLoadedLocked()
	srv.watchHistory["item:"+storedID] = watchHistoryItem{
		Key:       "item:" + storedID,
		ItemID:    storedID,
		Title:     "OldFilm",
		Completed: true,
		UpdatedAt: time.Now().Add(-45 * 24 * time.Hour).Unix(),
	}
	srv.watchHistoryMu.Unlock()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/storage/overview?days=30", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/storage/overview = %d: %s", rec.Code, rec.Body.String())
	}
	var overview struct {
		Roots               []storageRootStats `json:"roots"`
		WatchedOld          []cleanupCandidate `json:"watchedOld"`
		UnimportedDownloads []cleanupCandidate `json:"unimportedDownloads"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &overview); err != nil {
		t.Fatal(err)
	}
	if len(overview.Roots) < 2 {
		t.Fatalf("expected downloads + media roots, got %d", len(overview.Roots))
	}
	if len(overview.WatchedOld) != 1 || overview.WatchedOld[0].ItemID != storedID {
		t.Fatalf("expected 1 watchedOld item %s, got %+v", storedID, overview.WatchedOld)
	}
	if len(overview.UnimportedDownloads) != 1 {
		t.Fatalf("expected 1 unimported staged download, got %+v", overview.UnimportedDownloads)
	}

	// Reject cleanup without explicit confirm: true.
	recReject := httptest.NewRecorder()
	handler.ServeHTTP(recReject, httptest.NewRequest(http.MethodPost, "/api/storage/cleanup", bytes.NewBufferString(`{"confirm":false,"itemIds":["`+storedID+`"]}`)))
	if recReject.Code != http.StatusBadRequest {
		t.Fatalf("unconfirmed cleanup = %d, want 400", recReject.Code)
	}

	// Confirmed cleanup deletes the old watched movie and reports freed bytes.
	recClean := httptest.NewRecorder()
	handler.ServeHTTP(recClean, httptest.NewRequest(http.MethodPost, "/api/storage/cleanup", bytes.NewBufferString(`{"confirm":true,"itemIds":["`+storedID+`"]}`)))
	if recClean.Code != http.StatusOK || !strings.Contains(recClean.Body.String(), storedID) {
		t.Fatalf("confirmed cleanup = %d body=%s", recClean.Code, recClean.Body.String())
	}
}

func TestAutoPipelineRespectsOptInFlag(t *testing.T) {
	srv, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, srv, library)
	writeExistingVideo(t, srv, "AutoFilm.2025.1080p.mp4")
	discoverMedia(t, m)

	// Off by default -> must import 0 items.
	if got := srv.runAutoPipelineForNewDownloads(context.Background()); got != 0 {
		t.Fatalf("auto pipeline imported %d items when disabled", got)
	}

	// Enable AutoImportCompleted -> must import the identified canonical video.
	cfg := srv.engine.Config()
	cfg.AutoImportCompleted = true
	if err := srv.engine.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	if got := srv.runAutoPipelineForNewDownloads(context.Background()); got != 1 {
		t.Fatalf("auto pipeline imported %d items when enabled, want 1", got)
	}
}

func TestTrickplayVTTGeneration(t *testing.T) {
	interval, count := computeTrickplayInterval(7200)
	if interval < 5 || count > trickplayMaxTiles || count < 1 {
		t.Fatalf("unexpected interval=%v count=%d", interval, count)
	}
	vtt := buildTrickplayVTT("/api/media/trickplay/abc/sprite.jpg", 10, 8, 160, 90, 10)
	if !strings.HasPrefix(vtt, "WEBVTT\n\n") {
		t.Fatalf("missing WEBVTT header: %s", vtt)
	}
	if !strings.Contains(vtt, "00:00:00.000 --> 00:00:10.000\n/api/media/trickplay/abc/sprite.jpg#xywh=0,0,160,90") {
		t.Fatalf("missing first cue: %s", vtt)
	}
	if !strings.Contains(vtt, "#xywh=160,90,160,90") {
		t.Fatalf("missing second-row tile coordinate: %s", vtt)
	}
}

func TestFamilyProfilesIsolationPINAndRoleGuards(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	handler := srv.handler()

	// 1. Create a PIN-protected kid profile.
	recCreate := httptest.NewRecorder()
	handler.ServeHTTP(recCreate, httptest.NewRequest(http.MethodPost, "/api/profiles", bytes.NewBufferString(`{"name":"Kids","avatar":"🧸","role":"kid","pin":"1234"}`)))
	if recCreate.Code != http.StatusOK {
		t.Fatalf("POST /api/profiles = %d: %s", recCreate.Code, recCreate.Body.String())
	}
	var created struct {
		Profile publicUserProfile `json:"profile"`
	}
	if err := json.Unmarshal(recCreate.Body.Bytes(), &created); err != nil || !created.Profile.HasPin {
		t.Fatalf("unexpected profile response: %s", recCreate.Body.String())
	}
	kidID := created.Profile.ID

	// 2. Verify PIN check rejects wrong PIN and accepts correct PIN.
	recBadPin := httptest.NewRecorder()
	handler.ServeHTTP(recBadPin, httptest.NewRequest(http.MethodPost, "/api/profiles/"+kidID+"/verify", bytes.NewBufferString(`{"pin":"9999"}`)))
	if recBadPin.Code != http.StatusForbidden {
		t.Fatalf("wrong PIN = %d, want 403", recBadPin.Code)
	}
	recGoodPin := httptest.NewRecorder()
	handler.ServeHTTP(recGoodPin, httptest.NewRequest(http.MethodPost, "/api/profiles/"+kidID+"/verify", bytes.NewBufferString(`{"pin":"1234"}`)))
	if recGoodPin.Code != http.StatusOK {
		t.Fatalf("right PIN = %d, want 200", recGoodPin.Code)
	}

	// 3. Watch history is strictly isolated per X-Profile-Id.
	reqAdminHist := httptest.NewRequest(http.MethodPost, "/api/watch-history", bytes.NewBufferString(`{"key":"path:a.mp4","title":"Admin Movie","position":120,"duration":600}`))
	handler.ServeHTTP(httptest.NewRecorder(), reqAdminHist)

	reqKidHist := httptest.NewRequest(http.MethodPost, "/api/watch-history", bytes.NewBufferString(`{"key":"path:b.mp4","title":"Kid Cartoon","position":45,"duration":300}`))
	reqKidHist.Header.Set("X-Profile-Id", kidID)
	handler.ServeHTTP(httptest.NewRecorder(), reqKidHist)

	recAdminList := httptest.NewRecorder()
	handler.ServeHTTP(recAdminList, httptest.NewRequest(http.MethodGet, "/api/watch-history", nil))
	if !strings.Contains(recAdminList.Body.String(), "Admin Movie") || strings.Contains(recAdminList.Body.String(), "Kid Cartoon") {
		t.Fatalf("admin watch history leaked kid entry: %s", recAdminList.Body.String())
	}

	reqKidList := httptest.NewRequest(http.MethodGet, "/api/watch-history", nil)
	reqKidList.Header.Set("X-Profile-Id", kidID)
	recKidList := httptest.NewRecorder()
	handler.ServeHTTP(recKidList, reqKidList)
	if !strings.Contains(recKidList.Body.String(), "Kid Cartoon") || strings.Contains(recKidList.Body.String(), "Admin Movie") {
		t.Fatalf("kid watch history leaked admin entry: %s", recKidList.Body.String())
	}

	// 4. Kid/viewer profile is blocked from destructive admin actions.
	reqKidCfg := httptest.NewRequest(http.MethodPost, "/api/configure", bytes.NewBufferString(`{}`))
	reqKidCfg.Header.Set("X-Profile-Id", kidID)
	recKidCfg := httptest.NewRecorder()
	handler.ServeHTTP(recKidCfg, reqKidCfg)
	if recKidCfg.Code != http.StatusForbidden {
		t.Fatalf("kid /api/configure = %d, want 403", recKidCfg.Code)
	}

	// 5. Delete kid profile cleanly.
	recDel := httptest.NewRecorder()
	handler.ServeHTTP(recDel, httptest.NewRequest(http.MethodDelete, "/api/profiles/"+kidID, nil))
	if recDel.Code != http.StatusOK {
		t.Fatalf("DELETE profile = %d: %s", recDel.Code, recDel.Body.String())
	}
}

func TestDLNAParsingAndSyncCSVImportExport(t *testing.T) {
	xmlDesc := []byte(`<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <friendlyName>Living Room OLED TV</friendlyName>
    <manufacturer>LG</manufacturer>
    <UDN>uuid:tv-living-room-1</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
        <controlURL>/upnp/control/AVTransport1</controlURL>
      </service>
    </serviceList>
  </device>
</root>`)
	dev, err := parseUPnPDeviceDescription("http://192.168.1.50:49152/desc.xml", xmlDesc)
	if err != nil {
		t.Fatalf("parseUPnPDeviceDescription failed: %v", err)
	}
	if dev.Name != "Living Room OLED TV" || dev.ControlURL != "http://192.168.1.50:49152/upnp/control/AVTransport1" {
		t.Fatalf("unexpected parsed device: %+v", dev)
	}
	if got := formatDLNATime(3665); got != "01:01:05" {
		t.Fatalf("formatDLNATime(3665) = %q, want 01:01:05", got)
	}

	// Test CSV import & export for Douban / Trakt compatibility.
	srv, _ := testMediaLibrary(t)
	handler := srv.handler()
	csvBody := "标题,年份,类型,状态\n霸王别姬,1993,movie,看过\n沙丘3,2026,movie,想看\n"
	recImp := httptest.NewRecorder()
	handler.ServeHTTP(recImp, httptest.NewRequest(http.MethodPost, "/api/sync/import/csv", strings.NewReader(csvBody)))
	if recImp.Code != http.StatusOK || !strings.Contains(recImp.Body.String(), `"importedHistory":1`) || !strings.Contains(recImp.Body.String(), `"importedWatchlist":1`) {
		t.Fatalf("CSV import failed: status=%d body=%s", recImp.Code, recImp.Body.String())
	}

	recExp := httptest.NewRecorder()
	handler.ServeHTTP(recExp, httptest.NewRequest(http.MethodGet, "/api/sync/export/csv", nil))
	if recExp.Code != http.StatusOK || !strings.Contains(recExp.Body.String(), "霸王别姬") {
		t.Fatalf("CSV export failed: status=%d body=%s", recExp.Code, recExp.Body.String())
	}
}
