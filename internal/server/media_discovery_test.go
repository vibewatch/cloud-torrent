package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeExistingVideo(t *testing.T, s *Server, name string) {
	t.Helper()
	target := filepath.Join(s.engine.Config().DownloadDirectory, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("existing video"), 0600); err != nil {
		t.Fatal(err)
	}
}

func discoverMedia(t *testing.T, manager *mediaLibraryManager) []mediaLibraryItem {
	t.Helper()
	// Existing files need two stable observations before becoming reviewable.
	for range 2 {
		if err := manager.discoverExisting(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	return manager.list("all", "")
}

func TestExistingMediaDiscoveryPersistsAndDoesNotDuplicateCatalog(t *testing.T) {
	s, manager := testMediaLibrary(t)
	for _, name := range []string{"one.mp4", "series/two.mkv", "series/music.mp3", "notes.txt", ".private/hidden.mp4", "catalog.mp4"} {
		writeExistingVideo(t, s, name)
	}
	root := s.engine.Config().DownloadDirectory
	if err := os.Symlink(filepath.Join(root, "one.mp4"), filepath.Join(root, "link.mp4")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, ".private"), filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	manager.items["catalog"] = mediaLibraryItem{
		ID: "catalog", DownloadDirectory: root, Path: "catalog.mp4",
		DeleteState: "active", Decision: "kept", ContentState: "ready",
		Catalog: movieRelease{ID: "tt123", Kind: "movie", Name: "Verified title"},
	}
	if err := manager.discoverExisting(context.Background()); err != nil {
		t.Fatal(err)
	}
	if items := manager.list("all", ""); len(items) != 1 || items[0].ID != "catalog" {
		t.Fatalf("unstable files entered the public library: %+v", items)
	}
	if len(manager.items) != 4 {
		t.Fatalf("expected two videos, audio and catalog title: %+v", manager.items)
	}
	for _, item := range manager.items {
		if item.ID == "catalog" {
			continue
		}
		previewState := "pending"
		if !isVideoPath(item.Path) {
			previewState = "not-applicable"
		}
		if item.ContentState != "checking" || item.PreviewState != previewState || item.Decision != "undecided" ||
			item.Origin != "library" || item.Path != item.DeletePath || item.Catalog.ID != "" {
			t.Fatalf("incorrect imported review: %+v", item)
		}
	}
	items := discoverMedia(t, manager)
	manager.reconcile(context.Background())
	if len(manager.queued) != 2 {
		t.Fatalf("stable videos not queued: %+v", manager.queued)
	}
	for _, item := range items {
		if item.ID != "catalog" && item.ContentState != "ready" {
			t.Fatalf("stable file not ready: %+v", item)
		}
	}
	if err := manager.setDecision(items[0].ID, "kept"); err != nil {
		t.Fatal(err)
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	again := discoverMedia(t, reloaded)
	if len(again) != 4 {
		t.Fatalf("restart duplicated imports: %+v", again)
	}
	kept, ok := reloaded.item(items[0].ID)
	if !ok || kept.Decision != "kept" {
		t.Fatal("rescan or restart lost review decision")
	}
	response := request(s, "GET", "/api/media-library", "")
	if response.Code != 200 || strings.Contains(response.Body.String(), root) || strings.Contains(response.Body.String(), "series/two.mkv") {
		t.Fatalf("public review leaks private path: %s", response.Body)
	}
	var payload struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	for _, item := range payload.Items {
		if item["origin"] == "library" && item["catalog"] != nil {
			t.Fatalf("imported file claims unverified catalog metadata: %+v", item)
		}
	}
}

func TestExistingMediaRespectsTorrentVerificationAndEmptyFiles(t *testing.T) {
	s, manager := testMediaLibrary(t)
	data, _ := torrentFileFixture(t)
	data = bytes.ReplaceAll(data, []byte("data.bin"), []byte("film.mp4"))
	if response := request(s, "POST", "/api/torrentfile", string(data)); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	writeExistingVideo(t, s, "sample/film.mp4")
	if err := os.WriteFile(filepath.Join(s.engine.Config().DownloadDirectory, "empty.mp4"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	discoverMedia(t, manager)
	items := discoverMedia(t, manager)
	if len(items) != 0 || len(manager.items) != 2 {
		t.Fatalf("unfinished videos must remain internal: visible=%+v tracked=%+v", items, manager.items)
	}
	for _, item := range manager.items {
		if item.ContentState == "ready" {
			t.Fatalf("unfinished video became ready: %+v", item)
		}
	}
	manager.reconcile(context.Background())
	if len(manager.queued) != 0 {
		t.Fatal("unfinished videos were queued for previews")
	}
}

func TestExistingMediaReplacementGetsNewReviewAndCancelsOldWork(t *testing.T) {
	s, manager := testMediaLibrary(t)
	writeExistingVideo(t, s, "video.mp4")
	discoverMedia(t, manager)
	old := discoverMedia(t, manager)[0]
	if err := manager.setDecision(old.ID, "kept"); err != nil {
		t.Fatal(err)
	}
	preview := filepath.Join(manager.previewRoot, old.ID, "01.webp")
	if err := os.MkdirAll(filepath.Dir(preview), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(preview, []byte("old preview"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager.jobs[old.ID] = &previewJob{cancel: cancel, done: make(chan struct{})}
	if err := os.WriteFile(filepath.Join(s.engine.Config().DownloadDirectory, "video.mp4"), []byte("replacement content is different"), 0600); err != nil {
		t.Fatal(err)
	}
	discoverMedia(t, manager)
	if ctx.Err() == nil {
		t.Fatal("replacement did not cancel old preview work")
	}
	delete(manager.jobs, old.ID)
	items := discoverMedia(t, manager)
	if len(items) != 1 || items[0].ID == old.ID || items[0].Decision != "undecided" || items[0].PreviewState != "pending" {
		t.Fatalf("replacement reused old review/cache: %+v", items)
	}
	if _, err := os.Stat(preview); !os.IsNotExist(err) {
		t.Fatalf("old previews remain: %v", err)
	}
	if _, ok := manager.item(old.ID); ok {
		t.Fatal("superseded item remained accessible")
	}
	discoverMedia(t, manager)
	currentID := items[0].ID
	if err := os.Remove(filepath.Join(s.engine.Config().DownloadDirectory, "video.mp4")); err != nil {
		t.Fatal(err)
	}
	items = discoverMedia(t, manager)
	if len(items) != 0 {
		t.Fatal("externally removed file remained in the library")
	}
	if _, exists := manager.items[currentID]; exists {
		t.Fatal("externally removed file retained its stored record")
	}
}

func TestExistingMediaDeletePreservesSiblingAndDoesNotResurrect(t *testing.T) {
	s, manager := testMediaLibrary(t)
	writeExistingVideo(t, s, "pack/one.mp4")
	writeExistingVideo(t, s, "pack/two.mp4")
	items := discoverMedia(t, manager)
	if err := manager.setDecision(items[1].ID, "kept"); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.delete(items[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.engine.Config().DownloadDirectory, items[1].Path)); err != nil {
		t.Fatalf("deletion affected sibling: %v", err)
	}
	remaining := discoverMedia(t, manager)
	if len(remaining) != 1 || remaining[0].ID != items[1].ID || remaining[0].Decision != "kept" {
		t.Fatalf("deleted video resurrected or sibling decision lost: %+v", remaining)
	}
}

func TestExistingMediaSaveFailureAndCancelledScanDoNotEnroll(t *testing.T) {
	s, manager := testMediaLibrary(t)
	writeExistingVideo(t, s, "video.mp4")
	manager.path = t.TempDir()
	if err := manager.discoverExisting(context.Background()); err == nil || len(manager.items) != 0 {
		t.Fatalf("failed save was not rolled back: %v %+v", err, manager.items)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := manager.discoverExisting(ctx); err != context.Canceled {
		t.Fatalf("cancelled scan continued: %v", err)
	}
}

func TestExistingMediaDirectoryIdentityAndFileAnnotations(t *testing.T) {
	s, manager := testMediaLibrary(t)
	writeExistingVideo(t, s, "same.mp4")
	old := discoverMedia(t, manager)[0]
	config := s.engine.Config()
	config.DownloadDirectory = t.TempDir()
	if err := s.reconfigure(config); err != nil {
		t.Fatal(err)
	}
	writeExistingVideo(t, s, "same.mp4")
	discoverMedia(t, manager)
	page := request(s, "GET", "/api/library", "")
	var result libraryPage
	if err := json.Unmarshal(page.Body.Bytes(), &result); err != nil || page.Code != 200 || len(result.Items) != 1 {
		t.Fatalf("library response: %s %v", page.Body, err)
	}
	review := result.Items[0].Review
	if review == nil || review.ID == old.ID || review.State != "preparing" || !result.Items[0].Ready {
		t.Fatalf("review status retargeted directory or changed download readiness: %+v", result.Items)
	}
	if _, err := manager.delete(old.ID); err == nil {
		t.Fatal("old review targeted the new directory")
	}
}

func TestExistingMediaScansAcrossBatchesWithoutRepeatedInvalidation(t *testing.T) {
	s, manager := testMediaLibrary(t)
	for index := range 260 {
		writeExistingVideo(t, s, fmt.Sprintf("pack/video-%03d.mp4", index))
	}
	if items := discoverMedia(t, manager); len(items) != 260 {
		t.Fatalf("discovery stopped at a batch boundary: %d", len(items))
	}
	discoverMedia(t, manager)
	version := manager.reviewVersion()
	discoverMedia(t, manager)
	if manager.reviewVersion() != version {
		t.Fatal("unchanged scan invalidated file listings")
	}
}

func TestExistingMediaCatalogAcquisitionReusesImportedReview(t *testing.T) {
	s, manager := testMediaLibrary(t)
	writeExistingVideo(t, s, "sample/film.mp4")
	if err := os.WriteFile(filepath.Join(s.engine.Config().DownloadDirectory, "sample", "film.mp4"), make([]byte, 16384), 0600); err != nil {
		t.Fatal(err)
	}
	discoverMedia(t, manager)
	old := discoverMedia(t, manager)[0]
	if err := manager.setDecision(old.ID, "kept"); err != nil {
		t.Fatal(err)
	}
	data, _ := torrentFileFixture(t)
	data = bytes.ReplaceAll(data, []byte("data.bin"), []byte("film.mp4"))
	if response := request(s, "POST", "/api/torrentfile", string(data)); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for !s.downloadReady("sample/film.mp4") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !s.downloadReady("sample/film.mp4") {
		t.Fatal("fixture did not finish verification")
	}
	for hash := range s.engine.GetTorrents() {
		manager.acquisitions["catalog"] = mediaAcquisition{
			ID: "catalog", InfoHash: hash, DownloadDirectory: s.engine.Config().DownloadDirectory,
			Catalog: movieRelease{ID: "tt123", Kind: "movie", Name: "Verified film"},
		}
	}
	manager.reconcile(context.Background())
	items := discoverMedia(t, manager)
	if len(items) != 1 || items[0].ID != old.ID || items[0].Decision != "kept" ||
		items[0].Catalog.Name != "Verified film" || items[0].DeletePath != old.Path {
		t.Fatalf("catalog acquisition duplicated or changed imported ownership: %+v", items)
	}
}

func TestActiveDownloadChurnDoesNotAccumulateEphemeralTombstones(t *testing.T) {
	s, manager := testMediaLibrary(t)
	data, _ := torrentFileFixture(t)
	data = bytes.ReplaceAll(data, []byte("data.bin"), []byte("film.mp4"))
	if response := request(s, "POST", "/api/torrentfile", string(data)); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	target := filepath.Join(s.engine.Config().DownloadDirectory, "sample", "film.mp4")
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("partial-chunk-1"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := manager.discoverExisting(context.Background()); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(manager.path)
	if err != nil {
		t.Fatal(err)
	}
	baseTime := time.Now().Add(time.Minute)
	for step := range 5 {
		if err := os.WriteFile(target, []byte(fmt.Sprintf("partial-chunk-%d", step+2)), 0600); err != nil {
			t.Fatal(err)
		}
		mtime := baseTime.Add(time.Duration(step) * time.Minute)
		if err := os.Chtimes(target, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		if err := manager.discoverExisting(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	after, err := os.Stat(manager.path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Fatal("active incomplete download churn rewrote media-library snapshot")
	}
	if len(manager.items) != 1 {
		t.Fatalf("expected 1 tracked item without tombstones, got %d: %+v", len(manager.items), manager.items)
	}
	if diag := s.diagnostics(); diag.Library.Pending != 0 || diag.Library.Deleted != 0 {
		t.Fatalf("expected 0 pending ready previews and 0 deleted tombstones, got %+v", diag.Library)
	}

	// Inject legacy ephemeral churn tombstones and verify reload compacts them while preserving completed tombstones.
	manager.items["legacy-ephemeral-tombstone"] = mediaLibraryItem{
		ID: "legacy-ephemeral-tombstone", Origin: "library", DownloadDirectory: s.engine.Config().DownloadDirectory,
		Path: "sample/old.mp4", DeletePath: "sample/old.mp4", Decision: "undecided",
		DeleteState: "deleted", ContentState: "deleted", PreviewState: "deleted",
	}
	manager.items["kept-completed-tombstone"] = mediaLibraryItem{
		ID: "kept-completed-tombstone", Origin: "library", DownloadDirectory: s.engine.Config().DownloadDirectory,
		Path: "sample/completed.mp4", DeletePath: "sample/completed.mp4", Decision: "kept",
		CompletedAt: time.Now().UTC(), DeleteState: "deleted", ContentState: "deleted", PreviewState: "deleted",
	}
	if err := manager.saveLocked(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := reloaded.items["legacy-ephemeral-tombstone"]; exists {
		t.Fatal("legacy ephemeral churn tombstone was not compacted on load")
	}
	if _, exists := reloaded.items["kept-completed-tombstone"]; !exists {
		t.Fatal("completed kept tombstone was unexpectedly removed")
	}

	// Orphaned uncompleted library file removed before second scan must be cleaned up.
	orphanPath := filepath.Join(s.engine.Config().DownloadDirectory, "orphan-checking.mp4")
	if err := os.WriteFile(orphanPath, []byte("transient"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := reloaded.discoverExisting(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(orphanPath); err != nil {
		t.Fatal(err)
	}
	if err := reloaded.discoverExisting(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, item := range reloaded.items {
		if item.Path == "orphan-checking.mp4" {
			t.Fatalf("orphaned checking item remained after removal: %+v", item)
		}
	}
}

