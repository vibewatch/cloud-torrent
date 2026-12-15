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

func TestJunkSweeperProtectsMainMediaAndCleansLeftovers(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	dl := srv.engine.Config().DownloadDirectory
	handler := srv.handler()

	// 1. Empty folder left after import -> eligible.
	if err := os.MkdirAll(filepath.Join(dl, "Empty.Movie.2024"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 2. Folder containing only a Sample clip + NFO -> eligible.
	sampleDir := filepath.Join(dl, "Imported.Movie.2024")
	if err := os.MkdirAll(sampleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(sampleDir, "Sample.mp4"), make([]byte, 2048), 0o644)
	_ = os.WriteFile(filepath.Join(sampleDir, "RARBG.txt"), []byte("hello"), 0o644)
	// 3. Folder containing an unimported main video -> MUST BE PROTECTED!
	mainDir := filepath.Join(dl, "Unimported.Movie.2025")
	if err := os.MkdirAll(mainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(mainDir, "Unimported.Movie.2025.1080p.mkv"), make([]byte, 4096), 0o644)

	recPrev := httptest.NewRecorder()
	handler.ServeHTTP(recPrev, httptest.NewRequest(http.MethodGet, "/api/storage/junk-preview", nil))
	if recPrev.Code != http.StatusOK {
		t.Fatalf("GET junk-preview = %d: %s", recPrev.Code, recPrev.Body.String())
	}
	var prev struct {
		Items []junkCandidate `json:"items"`
	}
	_ = json.Unmarshal(recPrev.Body.Bytes(), &prev)
	if len(prev.Items) != 2 {
		t.Fatalf("expected 2 junk candidates, got %+v", prev.Items)
	}
	for _, c := range prev.Items {
		if c.Path == "Unimported.Movie.2025" {
			t.Fatal("sweeper failed to protect folder with unimported main video")
		}
	}

	// Clean only confirmed junk and attempt to sneak in protected folder (must fail safely).
	payload, _ := json.Marshal(map[string]any{
		"confirm": true,
		"paths":   []string{"Empty.Movie.2024", "Imported.Movie.2024", "Unimported.Movie.2025"},
	})
	recClean := httptest.NewRecorder()
	handler.ServeHTTP(recClean, httptest.NewRequest(http.MethodPost, "/api/storage/junk-clean", bytes.NewReader(payload)))
	if recClean.Code != http.StatusOK {
		t.Fatalf("POST junk-clean = %d: %s", recClean.Code, recClean.Body.String())
	}
	if _, err := os.Stat(mainDir); err != nil {
		t.Fatalf("protected main movie directory was deleted: %v", err)
	}
	if _, err := os.Stat(sampleDir); !os.IsNotExist(err) {
		t.Fatal("confirmed sample junk directory was not removed")
	}
}

func TestTransferHistoryLedgerAndFiltering(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	handler := srv.handler()

	srv.recordTransferHistory(transferHistoryEntry{InfoHash: "h1", Name: "Movie A", Size: 1000, Outcome: "completed"})
	srv.recordTransferHistory(transferHistoryEntry{InfoHash: "h2", Name: "Movie B", Size: 2000, Outcome: "replaced", Detail: "Swapped"})

	recAll := httptest.NewRecorder()
	handler.ServeHTTP(recAll, httptest.NewRequest(http.MethodGet, "/api/transfer-history", nil))
	if recAll.Code != http.StatusOK || !strings.Contains(recAll.Body.String(), "Movie A") || !strings.Contains(recAll.Body.String(), "Movie B") {
		t.Fatalf("GET /api/transfer-history = %d body=%s", recAll.Code, recAll.Body.String())
	}

	recRep := httptest.NewRecorder()
	handler.ServeHTTP(recRep, httptest.NewRequest(http.MethodGet, "/api/transfer-history?outcome=replaced", nil))
	if !strings.Contains(recRep.Body.String(), "Movie B") || strings.Contains(recRep.Body.String(), "Movie A") {
		t.Fatalf("filtered transfer-history failed: %s", recRep.Body.String())
	}

	recDel := httptest.NewRecorder()
	handler.ServeHTTP(recDel, httptest.NewRequest(http.MethodDelete, "/api/transfer-history", nil))
	if recDel.Code != http.StatusOK {
		t.Fatalf("DELETE /api/transfer-history = %d", recDel.Code)
	}
}

func TestMediaLibraryPaginationMissingChineseSubAndBatchEnrich(t *testing.T) {
	srv, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, srv, library)
	handler := srv.handler()

	movieDir := filepath.Join(library, "Movies")
	_ = os.MkdirAll(movieDir, 0o755)
	_ = os.WriteFile(filepath.Join(movieDir, "Alpha.2024.mp4"), make([]byte, 2048), 0o644)
	_ = os.WriteFile(filepath.Join(movieDir, "Alpha.2024.zh.srt"), []byte("1\n00:00:01,000 --> 00:00:02,000\n你好\n"), 0o644)
	_ = os.WriteFile(filepath.Join(movieDir, "Beta.2024.mp4"), make([]byte, 2048), 0o644)
	_ = os.WriteFile(filepath.Join(movieDir, "Gamma.2024.mp4"), make([]byte, 2048), 0o644)
	discoverMedia(t, m)

	// Paginated request: limit=1&offset=1 returns 1 item with total=3.
	recPage := httptest.NewRecorder()
	handler.ServeHTTP(recPage, httptest.NewRequest(http.MethodGet, "/api/media-library?storage=stored&limit=1&offset=1", nil))
	var pageResp struct {
		Items []mediaLibraryItem `json:"items"`
		Total int                `json:"total"`
	}
	_ = json.Unmarshal(recPage.Body.Bytes(), &pageResp)
	if pageResp.Total != 3 || len(pageResp.Items) != 1 {
		t.Fatalf("pagination failed: total=%d len=%d", pageResp.Total, len(pageResp.Items))
	}

	// missingChineseSub=1 excludes Alpha (has .zh.srt) and returns Beta + Gamma.
	recMiss := httptest.NewRecorder()
	handler.ServeHTTP(recMiss, httptest.NewRequest(http.MethodGet, "/api/media-library?storage=stored&missingChineseSub=1", nil))
	var missResp struct {
		Items []mediaLibraryItem `json:"items"`
	}
	_ = json.Unmarshal(recMiss.Body.Bytes(), &missResp)
	if len(missResp.Items) != 2 {
		t.Fatalf("expected 2 videos missing Chinese sub, got %d", len(missResp.Items))
	}
}

func TestOfflinePackDownloadAndTelegramCommandsAndBrandedLogin(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	srv.Auth = "admin:pass123"
	handler := srv.handler()

	// 1. Cached offline pack file serves with HTTP 206 Partial Content & strong ETag.
	packPath := srv.offlinePackFilePath("demo123", 720)
	_ = os.MkdirAll(filepath.Dir(packPath), 0o700)
	_ = os.WriteFile(packPath, []byte("0123456789ABCDEF"), 0o600)
	reqPack := httptest.NewRequest(http.MethodGet, "/api/media/offline-pack/demo123?maxHeight=720&download=1", nil)
	reqPack.SetBasicAuth("admin", "pass123")
	reqPack.Header.Set("Range", "bytes=0-3")
	recPack := httptest.NewRecorder()
	handler.ServeHTTP(recPack, reqPack)
	if recPack.Code != http.StatusPartialContent || recPack.Body.String() != "0123" || !strings.HasPrefix(recPack.Header().Get("ETag"), `"`) {
		t.Fatalf("offline pack range download failed: status=%d body=%q etag=%q", recPack.Code, recPack.Body.String(), recPack.Header().Get("ETag"))
	}

	// 2. Telegram bot command handler returns clean status & help.
	if reply := srv.handleTelegramCommand(context.Background(), "/status"); !strings.Contains(reply, "Disk Free:") {
		t.Fatalf("unexpected /status reply: %q", reply)
	}
	if reply := srv.handleTelegramCommand(context.Background(), "/help"); !strings.Contains(reply, "/find") {
		t.Fatalf("unexpected /help reply: %q", reply)
	}

	// 3. AutoReplaceStalled sweep respects disabled config cleanly.
	if got := srv.autoReplaceSweep(context.Background(), time.Now()); got != 0 {
		t.Fatalf("autoReplaceSweep returned %d when disabled", got)
	}

	// 4. Branded /login page escapes HTML in s.Title, redirects browser HTML requests, while /api/* still returns 401 Basic Auth.
	srv.Title = `<script>alert("xss")</script>`
	reqBrowser := httptest.NewRequest(http.MethodGet, "/", nil)
	reqBrowser.Header.Set("Accept", "text/html,application/xhtml+xml")
	recBrowser := httptest.NewRecorder()
	handler.ServeHTTP(recBrowser, reqBrowser)
	if recBrowser.Code != http.StatusFound || recBrowser.Header().Get("Location") != "/login" {
		t.Fatalf("browser HTML redirect = %d loc=%q, want 302 /login", recBrowser.Code, recBrowser.Header().Get("Location"))
	}
	recLoginPage := httptest.NewRecorder()
	handler.ServeHTTP(recLoginPage, httptest.NewRequest(http.MethodGet, "/login", nil))
	if recLoginPage.Code != http.StatusOK || !strings.Contains(recLoginPage.Body.String(), "/login.js") || strings.Contains(recLoginPage.Body.String(), "<script>alert") {
		t.Fatalf("GET /login failed or unescaped title: status=%d body=%s", recLoginPage.Code, recLoginPage.Body.String())
	}
	// Verify fleet stream rejects itemId with path separators.
	reqBadFleet := httptest.NewRequest(http.MethodGet, "/api/fleet/nodes/n1/stream/a/b", nil)
	reqBadFleet.SetBasicAuth("admin", "pass123")
	recBadFleet := httptest.NewRecorder()
	handler.ServeHTTP(recBadFleet, reqBadFleet)
	if recBadFleet.Code != http.StatusNotFound {
		t.Fatalf("fleet stream traversal = %d, want 404", recBadFleet.Code)
	}
	recLoginJS := httptest.NewRecorder()
	handler.ServeHTTP(recLoginJS, httptest.NewRequest(http.MethodGet, "/login.js", nil))
	if recLoginJS.Code != http.StatusOK || !strings.Contains(recLoginJS.Body.String(), "/api/auth/login") {
		t.Fatalf("GET /login.js = %d", recLoginJS.Code)
	}
	recAPI := httptest.NewRecorder()
	handler.ServeHTTP(recAPI, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if recAPI.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/state = %d, want 401", recAPI.Code)
	}
}
