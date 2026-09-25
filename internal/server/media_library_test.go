package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/metainfo"
	"github.com/jpillora/cloud-torrent/internal/engine"
)

func testMediaLibrary(t *testing.T) (*Server, *mediaLibraryManager) {
	t.Helper()
	s := testServer(t)
	s.CatalogPath = filepath.Join(t.TempDir(), "catalog.json")
	manager, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	s.mediaLibrary = manager
	return s, manager
}

func TestPrimaryMediaFilePrefersFeatureOverExtras(t *testing.T) {
	files := []*engine.File{
		{Path: "Movie/sample.mkv", Size: 900, Selected: true, Ready: true},
		{Path: "Movie/feature.mkv", Size: 800, Selected: true, Ready: true},
		{Path: "Movie/trailer.mp4", Size: 1000, Selected: true, Ready: true},
		{Path: "Movie/larger-unselected.mkv", Size: 2000, Ready: true},
		{Path: "Movie/readme.txt", Size: 3000, Selected: true, Ready: true},
	}
	primary := primaryMediaFile(files)
	if primary == nil || primary.Path != "Movie/feature.mkv" {
		t.Fatalf("primary media file: %+v", primary)
	}
	primary.Path = "changed"
	if files[1].Path != "Movie/feature.mkv" {
		t.Fatal("primary media resolver returned engine-owned state")
	}
}

func TestMediaLibraryPersistsPrivatePathsAndExposesTwelvePreviewSlots(t *testing.T) {
	s, manager := testMediaLibrary(t)
	now := time.Now().UTC()
	item := mediaLibraryItem{
		ID: "item", AcquisitionID: "acquisition", InfoHash: strings.Repeat("a", 40),
		Catalog:  movieRelease{ID: "movie", Kind: "movie", Name: "Public title"},
		FileName: "movie.mkv", Path: "private-root/movie.mkv", DeletePath: "private-root",
		ContentState: "ready", PreviewState: "pending", Decision: "undecided",
		DeleteState: "active", CreatedAt: now, UpdatedAt: now,
	}
	manager.mu.Lock()
	manager.items[item.ID] = item
	if err := manager.saveLocked(); err != nil {
		manager.mu.Unlock()
		t.Fatal(err)
	}
	manager.mu.Unlock()

	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	loaded, ok := reloaded.item(item.ID)
	if !ok || loaded.Path != item.Path || loaded.DeletePath != item.DeletePath {
		t.Fatalf("reloaded item: %+v, %v", loaded, ok)
	}
	response := request(s, "GET", "/api/media-library", "")
	if response.Code != 200 || strings.Contains(response.Body.String(), item.Path) ||
		strings.Contains(response.Body.String(), item.DeletePath) {
		t.Fatalf("library response leaked a server path: %d %s", response.Code, response.Body)
	}

	for index := 1; index <= mediaPreviewCount; index++ {
		name := filepath.Join(manager.previewRoot, item.ID, previewFileName(index))
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("webp"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	status := request(s, "GET", "/api/media-library/item/previews", "")
	if status.Code != 200 {
		t.Fatalf("preview status: %d %s", status.Code, status.Body)
	}
	var payload struct {
		Images []struct {
			Index int `json:"index"`
		} `json:"images"`
	}
	if err := json.Unmarshal(status.Body.Bytes(), &payload); err != nil || len(payload.Images) != mediaPreviewCount {
		t.Fatalf("preview payload: %+v, %v", payload, err)
	}
}

func TestMediaLibraryDeleteRemovesWholeOwnershipGroup(t *testing.T) {
	s, manager := testMediaLibrary(t)
	root := s.engine.Config().DownloadDirectory
	if err := os.MkdirAll(filepath.Join(root, "pack"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one.mkv", "two.mkv"} {
		if err := os.WriteFile(filepath.Join(root, "pack", name), []byte("video"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	manager.mu.Lock()
	for index, name := range []string{"one.mkv", "two.mkv"} {
		id := string(rune('a' + index))
		manager.items[id] = mediaLibraryItem{
			ID: id, FileName: name, Path: "pack/" + name, DeletePath: "pack",
			ContentState: "ready", PreviewState: "ready", Decision: "undecided",
			DeleteState: "active", CreatedAt: now, UpdatedAt: now,
		}
	}
	if err := manager.saveLocked(); err != nil {
		manager.mu.Unlock()
		t.Fatal(err)
	}
	manager.mu.Unlock()

	response := request(s, "DELETE", "/api/media-library/a/delete", "")
	if response.Code != 204 {
		t.Fatalf("delete: %d %s", response.Code, response.Body)
	}
	if _, err := os.Stat(filepath.Join(root, "pack")); !os.IsNotExist(err) {
		t.Fatalf("ownership root still exists: %v", err)
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	for _, id := range []string{"a", "b"} {
		if manager.items[id].DeleteState != "deleted" {
			t.Fatalf("item %s not deleted: %+v", id, manager.items[id])
		}
	}
}

func TestMediaLibraryGeneratesExactlyTwelvePreviews(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("install ffmpeg and ffprobe to run media integration")
	}
	s, manager := testMediaLibrary(t)
	media, err := newMediaManager()
	if err != nil {
		t.Fatal(err)
	}
	if !media.available {
		media.close()
		t.Skip("ffprobe is unavailable")
	}
	s.media = media
	t.Cleanup(media.close)
	name := "preview-source.mp4"
	runFFmpeg(t, "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=8", "-t", "4",
		"-c:v", "mpeg4", filepath.Join(s.engine.Config().DownloadDirectory, name))
	item := mediaLibraryItem{ID: "preview-item", Path: name}
	if err := manager.extractPreviews(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(manager.previewRoot, item.ID))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != mediaPreviewCount {
		t.Fatalf("generated %d previews, want %d", len(entries), mediaPreviewCount)
	}
	for index, entry := range entries {
		if entry.Name() != previewFileName(index+1) {
			t.Fatalf("preview %d is %q", index+1, entry.Name())
		}
		data, err := os.ReadFile(filepath.Join(manager.previewRoot, item.ID, entry.Name()))
		if err != nil || len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
			t.Fatalf("preview %q is not WebP: %v", entry.Name(), err)
		}
	}
}

func previewFileName(index int) string {
	return fmt.Sprintf("%02d.webp", index)
}

func TestMediaLibraryResumesRetainedPreviewsWithoutRetryingFailures(t *testing.T) {
	s, manager := testMediaLibrary(t)
	manager.items["pending"] = mediaLibraryItem{ID: "pending", ContentState: "ready", DeleteState: "active", PreviewState: "running"}
	manager.items["missing"] = mediaLibraryItem{ID: "missing", ContentState: "ready", DeleteState: "active", PreviewState: "ready"}
	manager.items["failed"] = mediaLibraryItem{ID: "failed", ContentState: "ready", DeleteState: "active", PreviewState: "error"}
	manager.items["deleted"] = mediaLibraryItem{ID: "deleted", ContentState: "deleted", DeleteState: "deleted", PreviewState: "deleted"}
	if err := manager.saveLocked(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.reconcile(context.Background())
	if len(reloaded.queue) != 2 {
		t.Fatal("restart must resume interrupted and missing previews without an engine record")
	}
	for range 2 {
		if id := <-reloaded.queue; id != "pending" && id != "missing" {
			t.Fatalf("restart retried ineligible preview %q", id)
		}
	}
}

func TestMediaLibraryCancelledQueueCannotRestartDeletedPreview(t *testing.T) {
	_, manager := testMediaLibrary(t)
	manager.items["deleted"] = mediaLibraryItem{ID: "deleted", DeleteState: "deleted", ContentState: "ready", PreviewState: "pending"}
	manager.items["next"] = mediaLibraryItem{ID: "next", DeleteState: "active", ContentState: "ready", PreviewState: "pending"}
	manager.queue <- "deleted"
	manager.queue <- "next"
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); manager.previewWorker(ctx) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		manager.mu.Lock()
		next := manager.items["next"]
		deleted := manager.items["deleted"]
		manager.mu.Unlock()
		if deleted.PreviewState != "pending" {
			t.Fatal("a stale queue entry restarted deleted media")
		}
		if next.PreviewState == "error" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not process the next item")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMediaLibraryProtectsKeptAndDeletingItems(t *testing.T) {
	s, manager := testMediaLibrary(t)
	manager.items["a"] = mediaLibraryItem{ID: "a", Path: "pack/a.mp4", DeletePath: "pack", DeleteState: "active"}
	manager.items["b"] = mediaLibraryItem{ID: "b", Path: "pack/b.mp4", DeletePath: "pack", DeleteState: "active", Decision: "kept"}
	if w := request(s, "DELETE", "/api/media-library/a/delete", ""); w.Code != 409 {
		t.Fatalf("must protect kept sibling: %d %s", w.Code, w.Body)
	}
	item := manager.items["a"]
	item.DeleteState = "deleting"
	item.ContentState = "ready"
	manager.items["a"] = item
	if w := request(s, "DELETE", "/api/media-library/a/delete", ""); w.Code != 409 {
		t.Fatalf("must reject duplicate deletion: %d", w.Code)
	}
	if w := request(s, "GET", "/api/media-library/a/content", ""); w.Code != 409 {
		t.Fatalf("must block deleting content: %d", w.Code)
	}
	if err := manager.setDecision("a", "kept"); err == nil {
		t.Fatal("must not keep an item during deletion")
	}
	if err := manager.retryPreview("a"); err == nil {
		t.Fatal("must not retry an item during deletion")
	}
}

func TestMediaLibraryMutationValidationAndRollback(t *testing.T) {
	s, manager := testMediaLibrary(t)
	manager.items["item"] = mediaLibraryItem{ID: "item", DeleteState: "active", Decision: "undecided",
		ContentState: "ready", PreviewState: "error", PreviewError: "original error"}
	for _, body := range []string{`{"decision":"kept","extra":1}`, `{"decision":"kept"} {}`, `null`} {
		if w := request(s, "POST", "/api/media-library/item/decision", body); w.Code != 400 {
			t.Fatalf("invalid decision accepted: %d %s", w.Code, body)
		}
	}
	if w := request(s, "POST", "/api/media-library/item/decision/extra", `{"decision":"kept"}`); w.Code != 404 {
		t.Fatalf("extra route accepted: %d", w.Code)
	}
	manager.path = t.TempDir() // Renaming the snapshot over a directory must fail.
	if err := manager.setDecision("item", "kept"); err == nil {
		t.Fatal("expected persistence failure")
	}
	if err := manager.retryPreview("item"); err == nil {
		t.Fatal("expected retry persistence failure")
	}
	item := manager.items["item"]
	if item.Decision != "undecided" || item.PreviewState != "error" || item.PreviewError != "original error" || len(manager.queue) != 0 {
		t.Fatalf("failed mutation changed memory: %+v", item)
	}
}

func TestMediaLibraryRecoversInterruptedDeletion(t *testing.T) {
	s, manager := testMediaLibrary(t)
	if err := os.WriteFile(filepath.Join(s.engine.Config().DownloadDirectory, "remaining.mp4"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"remaining.mp4", "missing.mp4"} {
		manager.items[name] = mediaLibraryItem{ID: name, Path: name, DeletePath: name,
			DeleteState: "deleting", ContentState: "ready", PreviewState: "running"}
	}
	if err := manager.saveLocked(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.items["remaining.mp4"].DeleteState != "active" || reloaded.items["missing.mp4"].DeleteState != "deleted" {
		t.Fatal("interrupted delete recovery does not reflect files on disk")
	}
}

func TestMediaLibraryCannotOverrideLiveVerification(t *testing.T) {
	s, manager := testMediaLibrary(t)
	data, _ := torrentFileFixture(t)
	if w := request(s, "POST", "/api/torrentfile", string(data)); w.Code != 200 {
		t.Fatal(w.Body.String())
	}

	manager.items["stale"] = mediaLibraryItem{ID: "stale", Path: "sample/data.bin", ContentState: "ready", DeleteState: "active"}
	if s.downloadReady("sample/data.bin") {
		t.Fatal("persisted readiness bypassed incomplete live torrent")
	}
}

func TestMediaLibraryReacquisitionRestoresDeletedTitle(t *testing.T) {
	s, manager := testMediaLibrary(t)
	data, _ := torrentFileFixture(t)
	data = bytes.ReplaceAll(data, []byte("data.bin"), []byte("film.mp4"))
	meta, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	hash := meta.HashInfoBytes().HexString()
	acquisition := mediaAcquisition{ID: "acquisition", InfoHash: hash, Catalog: movieRelease{Name: "Re-added film"}}
	id := stableMediaItemID(hash, "sample/film.mp4")
	manager.acquisitions[acquisition.ID] = acquisition
	manager.items[id] = mediaLibraryItem{ID: id, InfoHash: hash, DeleteState: "deleted", ContentState: "deleted"}
	addError := errors.New("engine add failed")
	if err := manager.recordAcquisition(acquisition, func() error { return addError }); !errors.Is(err, addError) {
		t.Fatalf("expected engine error, got %v", err)
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil || reloaded.items[id].DeleteState != "deleted" {
		t.Fatalf("failed re-add must preserve tombstone: %v", err)
	}
	if err := manager.recordAcquisition(acquisition, func() error {
		response := request(s, "POST", "/api/torrentfile", string(data))
		if response.Code != 200 {
			return errors.New(response.Body.String())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, exists := manager.items[id]; exists {
		t.Fatal("deleted item still prevents reconciliation of a new acquisition")
	}
	reloaded, err = newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := reloaded.items[id]; exists {
		t.Fatal("reacquisition was not persisted")
	}
	manager.reconcile(context.Background())
	item, exists := manager.item(id)
	if !exists || item.DeleteState != "active" || item.ContentState != "acquiring" || item.Decision != "undecided" {
		t.Fatalf("re-added title is not available for review: %+v", item)
	}
}

func TestMediaLibraryAcquisitionRejectsConcurrentDeletion(t *testing.T) {
	_, manager := testMediaLibrary(t)
	manager.items["deleting"] = mediaLibraryItem{ID: "deleting", InfoHash: "hash", DeleteState: "deleting"}
	err := manager.recordAcquisition(mediaAcquisition{ID: "new", InfoHash: "hash"}, func() error {
		t.Fatal("engine add must not run while deletion is pending")
		return nil
	})
	if !errors.Is(err, errDownloadBusy) {
		t.Fatalf("expected busy error, got %v", err)
	}
	if len(manager.acquisitions) != 0 {
		t.Fatal("blocked acquisition was persisted")
	}
}
