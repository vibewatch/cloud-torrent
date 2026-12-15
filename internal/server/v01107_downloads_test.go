package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLibrarySortDirectionAndMoveEndpoint(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	handler := srv.handler()
	dlDir := srv.engine.Config().DownloadDirectory

	// Create two completed items (one file, one folder) and an existing collision inside done/.
	if err := os.WriteFile(filepath.Join(dlDir, "Alpha.mkv"), []byte("alpha-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dlDir, "Zeta (2025)"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, "Zeta (2025)", "movie.mkv"), []byte("zeta-data-longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, "Collide.mkv"), []byte("new-version"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dlDir, "done"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, "done", "Collide.mkv"), []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Verify /api/library supports dir=desc for name sort (directories stay first, files reversed).
	recSort := httptest.NewRecorder()
	handler.ServeHTTP(recSort, httptest.NewRequest(http.MethodGet, "/api/library?sort=name&dir=desc", nil))
	if recSort.Code != http.StatusOK {
		t.Fatalf("GET /api/library?sort=name&dir=desc = %d: %s", recSort.Code, recSort.Body.String())
	}
	var page libraryPage
	if err := json.Unmarshal(recSort.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	var fileNames []string
	for _, it := range page.Items {
		if !it.Directory {
			fileNames = append(fileNames, it.Name)
		}
	}
	if len(fileNames) < 2 || fileNames[0] != "Collide.mkv" || fileNames[1] != "Alpha.mkv" {
		t.Fatalf("expected descending file order [Collide.mkv, Alpha.mkv], got %v", fileNames)
	}

	// Invalid dir must return 400.
	recBadDir := httptest.NewRecorder()
	handler.ServeHTTP(recBadDir, httptest.NewRequest(http.MethodGet, "/api/library?sort=name&dir=sideways", nil))
	if recBadDir.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid dir, got %d", recBadDir.Code)
	}

	// Reject traversal / hidden destination.
	for _, badDest := range []string{"../outside", ".hidden", ""} {
		payload, _ := json.Marshal(map[string]any{"paths": []string{"Alpha.mkv"}, "destination": badDest})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/library/move", bytes.NewReader(payload)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("destination %q: expected 400, got %d: %s", badDest, rec.Code, rec.Body.String())
		}
	}

	// Move Alpha.mkv, Zeta (2025), Collide.mkv, and done (self-move) into "done".
	payload, _ := json.Marshal(map[string]any{
		"paths":       []string{"Alpha.mkv", "Zeta (2025)", "Collide.mkv", "done"},
		"destination": "done",
	})
	recMove := httptest.NewRecorder()
	handler.ServeHTTP(recMove, httptest.NewRequest(http.MethodPost, "/api/library/move", bytes.NewReader(payload)))
	if recMove.Code != http.StatusOK {
		t.Fatalf("POST /api/library/move = %d: %s", recMove.Code, recMove.Body.String())
	}
	var resp struct {
		Destination string               `json:"destination"`
		Moved       []libraryMovedItem   `json:"moved"`
		Skipped     []librarySkippedMove `json:"skipped"`
	}
	if err := json.Unmarshal(recMove.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Destination != "done" || len(resp.Moved) != 2 || len(resp.Skipped) != 2 {
		t.Fatalf("unexpected move response: %+v", resp)
	}
	if _, err := os.Stat(filepath.Join(dlDir, "done", "Alpha.mkv")); err != nil {
		t.Fatalf("Alpha.mkv not moved into done/: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dlDir, "done", "Zeta (2025)", "movie.mkv")); err != nil {
		t.Fatalf("Zeta (2025) not moved into done/: %v", err)
	}
	// Collision must preserve both source and destination intact.
	if _, err := os.Stat(filepath.Join(dlDir, "Collide.mkv")); err != nil {
		t.Fatalf("Collide.mkv should remain untouched on collision: %v", err)
	}
}

func TestTorrentPrioritizeEndpoint(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	handler := srv.handler()

	// Missing torrent returns 404.
	rec404 := httptest.NewRecorder()
	handler.ServeHTTP(rec404, httptest.NewRequest(http.MethodPost, "/api/torrents/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/prioritize", nil))
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown hash, got %d: %s", rec404.Code, rec404.Body.String())
	}

	// Non-POST returns 405.
	rec405 := httptest.NewRecorder()
	handler.ServeHTTP(rec405, httptest.NewRequest(http.MethodGet, "/api/torrents/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/prioritize", nil))
	if rec405.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET prioritize, got %d", rec405.Code)
	}
}
