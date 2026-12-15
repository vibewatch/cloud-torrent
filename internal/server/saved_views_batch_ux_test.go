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

func TestReleaseHintAndStrictMediaTypeMatching(t *testing.T) {
	// Rejects audio album even if year & keyword match (#43).
	hint, ok := extractReleaseHint("Maiden (2018) [1080p] [BluRay] [x265]")
	if !ok || hint.MediaType != "movie" || hint.Year != 2018 {
		t.Fatalf("expected movie hint for Maiden 2018, got ok=%v %+v", ok, hint)
	}
	if candidateMatchesHint(hint, "Iron Maiden - Greatest Songs (2018)[320Kbps]eNJoY-iT") {
		t.Fatal("must reject audio album candidate for movie hint")
	}
	if candidateMatchesHint(hint, "Maiden 2018 S01E01 1080p BluRay x265") {
		t.Fatal("must reject TV episode candidate for movie hint")
	}
	if !candidateMatchesHint(hint, "Maiden 2018 1080p BluRay x265-RARBG") {
		t.Fatal("expected valid movie candidate to match")
	}

	// Series episode hint requires exact SxxExx match (#43).
	epHint, ok := extractReleaseHint("Severance.S02E03.1080p.WEB-DL.x265")
	if !ok || epHint.MediaType != "series" || epHint.Season != 2 || epHint.Episode != 3 {
		t.Fatalf("expected series hint S02E03, got ok=%v %+v", ok, epHint)
	}
	if candidateMatchesHint(epHint, "Severance.S02E04.1080p.WEB-DL.x265") {
		t.Fatal("must reject wrong episode S02E04")
	}
	if !candidateMatchesHint(epHint, "Severance S02E03 1080p WEBRip x265-FLUX") {
		t.Fatal("expected matching episode S02E03 to pass")
	}

	// Non-video/fake ISO sources cannot be inferred as valid release hints.
	if _, ok := extractReleaseHint("Wild Horse Nine 2026 1080p WEB H264 - FLUX.iso"); ok {
		t.Fatal("must reject .iso release hint")
	}
}

func TestSavedViewsProfileIsolationAndCRUD(t *testing.T) {
	srv, _ := testMediaLibrary(t)
	handler := srv.handler()

	// Create a Discovery saved view under default profile.
	body, _ := json.Marshal(map[string]any{
		"scope":   "discovery",
		"name":    "New 90d Unowned",
		"sort":    "released",
		"filters": map[string]any{"releasePeriod": "90", "hideOwned": true},
	})
	recCreate := httptest.NewRecorder()
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/saved-views", bytes.NewReader(body))
	reqCreate.Header.Set("X-Profile-Id", "default")
	handler.ServeHTTP(recCreate, reqCreate)
	if recCreate.Code != http.StatusOK {
		t.Fatalf("POST /api/saved-views = %d: %s", recCreate.Code, recCreate.Body.String())
	}
	var created struct {
		Item savedFilterView `json:"item"`
	}
	if err := json.Unmarshal(recCreate.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Item.ID == "" || created.Item.Name != "New 90d Unowned" {
		t.Fatalf("unexpected created view: %+v", created.Item)
	}

	// Kids profile must NOT see default profile's saved view (#44 isolation).
	recKids := httptest.NewRecorder()
	reqKids := httptest.NewRequest(http.MethodGet, "/api/saved-views?scope=discovery", nil)
	reqKids.Header.Set("X-Profile-Id", "kids")
	handler.ServeHTTP(recKids, reqKids)
	var kidsResp struct {
		Items []savedFilterView `json:"items"`
	}
	_ = json.Unmarshal(recKids.Body.Bytes(), &kidsResp)
	if len(kidsResp.Items) != 0 {
		t.Fatalf("expected 0 saved views for isolated kids profile, got %+v", kidsResp.Items)
	}

	// Rename & update default profile's view.
	updBody, _ := json.Marshal(map[string]any{
		"id":      created.Item.ID,
		"scope":   "discovery",
		"name":    "Fresh Cinema 90d",
		"sort":    "released",
		"filters": map[string]any{"releasePeriod": "90", "hideOwned": true},
	})
	recUpd := httptest.NewRecorder()
	reqUpd := httptest.NewRequest(http.MethodPost, "/api/saved-views", bytes.NewReader(updBody))
	reqUpd.Header.Set("X-Profile-Id", "default")
	handler.ServeHTTP(recUpd, reqUpd)
	if recUpd.Code != http.StatusOK {
		t.Fatalf("update saved view = %d: %s", recUpd.Code, recUpd.Body.String())
	}

	// Reload from disk verifies persistence.
	srv.savedViewsMu.Lock()
	srv.savedViewsLoaded = false
	srv.savedViews = nil
	srv.savedViewsMu.Unlock()

	recList := httptest.NewRecorder()
	reqList := httptest.NewRequest(http.MethodGet, "/api/saved-views?scope=discovery", nil)
	reqList.Header.Set("X-Profile-Id", "default")
	handler.ServeHTTP(recList, reqList)
	var listed struct {
		Items []savedFilterView `json:"items"`
	}
	_ = json.Unmarshal(recList.Body.Bytes(), &listed)
	if len(listed.Items) != 1 || listed.Items[0].Name != "Fresh Cinema 90d" {
		t.Fatalf("expected persisted renamed view, got %+v", listed.Items)
	}

	// Delete view.
	recDel := httptest.NewRecorder()
	reqDel := httptest.NewRequest(http.MethodDelete, "/api/saved-views/"+created.Item.ID, nil)
	reqDel.Header.Set("X-Profile-Id", "default")
	handler.ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusNoContent {
		t.Fatalf("DELETE saved view = %d: %s", recDel.Code, recDel.Body.String())
	}
}

func TestBatchImportPreviewCategorizesConflictsAndExplicitSelectionOnly(t *testing.T) {
	srv, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, srv, library)
	handler := srv.handler()

	writeExistingVideo(t, srv, "SelectOne.2024.1080p.x265.mp4")
	writeExistingVideo(t, srv, "SelectTwo.2024.1080p.x265.mp4")
	// Pre-create a conflicting target in library for SelectTwo to test conflict classification.
	conflictDir := filepath.Join(library, "Movies", "SelectTwo (2024)")
	if err := os.MkdirAll(conflictDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(conflictDir, "SelectTwo.2024.1080p.x265.mp4"), []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	discoverMedia(t, m)

	recPrev := httptest.NewRecorder()
	handler.ServeHTTP(recPrev, httptest.NewRequest(http.MethodGet, "/api/media-library/batch-import/preview", nil))
	if recPrev.Code != http.StatusOK {
		t.Fatalf("preview = %d: %s", recPrev.Code, recPrev.Body.String())
	}
	var prev struct {
		Ready   []batchImportReadyEntry   `json:"ready"`
		Skipped []batchImportSkippedEntry `json:"skipped"`
		Counts  map[string]int            `json:"counts"`
	}
	if err := json.Unmarshal(recPrev.Body.Bytes(), &prev); err != nil {
		t.Fatal(err)
	}
	if prev.Counts["ready"] != 1 || prev.Counts["conflicts"] != 1 {
		t.Fatalf("expected ready=1 conflicts=1, got counts=%+v skipped=%+v", prev.Counts, prev.Skipped)
	}
	if prev.Skipped[0].Kind != "conflict" {
		t.Fatalf("expected skipped kind=conflict, got %+v", prev.Skipped[0])
	}

	// Submitting a stale token reports stale=true without importing.
	staleBody, _ := json.Marshal(map[string]any{
		"items": []map[string]string{{"itemId": prev.Ready[0].ItemID, "token": "stale-token-xyz"}},
	})
	recStale := httptest.NewRecorder()
	handler.ServeHTTP(recStale, httptest.NewRequest(http.MethodPost, "/api/media-library/batch-import/confirm", bytes.NewReader(staleBody)))
	var staleResp struct {
		Imported []string          `json:"imported"`
		Failed   map[string]string `json:"failed"`
		Stale    bool              `json:"stale"`
	}
	_ = json.Unmarshal(recStale.Body.Bytes(), &staleResp)
	if len(staleResp.Imported) != 0 || len(staleResp.Failed) != 1 || !staleResp.Stale {
		t.Fatalf("expected stale failure report, got %+v", staleResp)
	}
}
