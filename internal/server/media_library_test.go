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

func TestMediaLibraryListOrderStableAcrossUpdatesAndReload(t *testing.T) {
	s, manager := testMediaLibrary(t)
	now := time.Now().UTC()
	for _, item := range []mediaLibraryItem{
		{ID: "z", FileName: "B.mp4", CreatedAt: now},
		{ID: "b", FileName: "a.mp4", CreatedAt: now},
		{ID: "a", FileName: "A.mp4", CreatedAt: now},
		{ID: "old", FileName: "first.mp4", CreatedAt: now.Add(-time.Hour), CompletedAt: now.Add(time.Hour)},
		{ID: "new", FileName: "last.mp4", CreatedAt: now.Add(time.Hour)},
	} {
		item.Decision, item.DeleteState, item.ContentState = "undecided", "active", "ready"
		manager.items[item.ID] = item
	}
	check := func(manager *mediaLibraryManager, filter, want string) {
		t.Helper()
		for range 100 {
			var ids []string
			for _, item := range manager.list(filter, "") {
				ids = append(ids, item.ID)
			}
			if got := strings.Join(ids, ","); got != want {
				t.Fatalf("order for %s: got %s, want %s", filter, got, want)
			}
		}
	}
	check(manager, "all", "new,a,b,z,old")
	item := manager.items["z"]
	item.CompletedAt, item.UpdatedAt = now.Add(2*time.Hour), now.Add(3*time.Hour)
	item.ContentState, item.PreviewState, item.Decision = "ready", "ready", "kept"
	item.Catalog.Name = "A newly fetched localized title"
	manager.items[item.ID] = item
	check(manager, "all", "new,a,b,z,old")
	check(manager, "pending", "new,a,b,old")
	check(manager, "kept", "z")
	item = manager.items["a"]
	item.DeleteState = "deleted"
	manager.items[item.ID] = item
	check(manager, "all", "new,b,z,old")
	manager.mu.Lock()
	err := manager.saveLocked()
	manager.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	check(reloaded, "all", "new,b,z,old")
}

func TestMediaLibraryHidesUnfinishedContentAcrossEntryPoints(t *testing.T) {
	s, manager := testMediaLibrary(t)
	directory := s.engine.Config().DownloadDirectory
	for _, state := range []string{"acquiring", "checking", "ready", "missing"} {
		manager.items[state] = mediaLibraryItem{
			ID: state, FileName: state + ".mp4", Path: state + ".mp4",
			DownloadDirectory: directory, ContentState: state, DeleteState: "active",
			Decision: "undecided", PreviewState: "pending",
		}
	}
	for _, decision := range []string{"undecided", "kept"} {
		for id, item := range manager.items {
			item.Decision = decision
			manager.items[id] = item
		}
		filter := "pending"
		if decision == "kept" {
			filter = "kept"
		}
		for _, scope := range []string{"all", filter} {
			response := request(s, "GET", "/api/media-library?decision="+scope, "")
			var payload struct {
				Items []mediaLibraryItem `json:"items"`
			}
			if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &payload) != nil {
				t.Fatalf("list failed: %s", response.Body)
			}
			if len(payload.Items) != 2 {
				t.Fatalf("unexpected visible items: %+v", payload.Items)
			}
			for _, item := range payload.Items {
				if item.ContentState != "ready" && item.ContentState != "missing" {
					t.Fatalf("unfinished content visible: %+v", item)
				}
			}
		}
	}
	files := []libraryItem{{Path: "acquiring.mp4"}, {Path: "checking.mp4"}, {Path: "ready.mp4", Ready: true}}
	manager.annotateReviews(directory, files)
	if files[0].Review != nil || files[1].Review != nil || files[2].Review == nil {
		t.Fatalf("file-manager links disagree with library visibility: %+v", files)
	}
	item := manager.items["acquiring"]
	item.ContentState, item.Decision = "ready", "undecided"
	manager.items[item.ID] = item
	if items := manager.list("pending", "acquiring"); len(items) != 1 || items[0].ID != item.ID {
		t.Fatalf("completed file did not become reviewable: %+v", items)
	}
	if len(manager.items) != 4 {
		t.Fatal("visibility filtering discarded tracked ownership")
	}
}

func TestMediaLibraryListThumbnailUsesAvailablePreview(t *testing.T) {
	s, manager := testMediaLibrary(t)
	manager.items["item"] = mediaLibraryItem{
		ID: "item", FileName: "movie.mp4", DeleteState: "active", ContentState: "ready",
		Catalog: movieRelease{Poster: "/api/movies/poster?id=movie&kind=movie"},
	}
	check := func(want string, count int) {
		t.Helper()
		response := request(s, "GET", "/api/media-library", "")
		var payload struct {
			Items []mediaLibraryItem `json:"items"`
		}
		if response.Code != 200 {
			t.Fatalf("list: %d %s", response.Code, response.Body)
		}
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if len(payload.Items) != 1 {
			t.Fatalf("items: %+v", payload.Items)
		}
		item := payload.Items[0]
		if item.PreviewThumbnail != want || item.PreviewCount != count || item.Catalog.Poster == "" {
			t.Fatalf("thumbnail: %+v, want %q (%d previews)", item, want, count)
		}
		if want != "" && request(s, "GET", want, "").Code != 200 {
			t.Fatal("thumbnail URL does not serve the available preview")
		}
	}
	check("", 0)
	directory := filepath.Join(manager.previewRoot, "item")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	// Partial generation can have gaps; never advertise a missing first frame.
	if err := os.WriteFile(filepath.Join(directory, "04.webp"), []byte("webp"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("/api/media-library/item/previews/4", 1)
	if err := os.WriteFile(filepath.Join(directory, "01.webp"), []byte("webp"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("/api/media-library/item/previews/1", 2)
	if err := os.Remove(filepath.Join(directory, "01.webp")); err != nil {
		t.Fatal(err)
	}
	check("/api/media-library/item/previews/4", 1)
	if err := os.Remove(filepath.Join(directory, "04.webp")); err != nil {
		t.Fatal(err)
	}
	check("", 0)
}

func TestMediaLibraryPersistsPrivatePathsAndExposesTwelvePreviewSlots(t *testing.T) {
	s, manager := testMediaLibrary(t)
	now := time.Now().UTC()
	item := mediaLibraryItem{
		DownloadDirectory: s.engine.Config().DownloadDirectory,
		ID:                "item", AcquisitionID: "acquisition", InfoHash: strings.Repeat("a", 40),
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
	if !ok || loaded.Path != item.Path || loaded.DeletePath != item.DeletePath || loaded.DownloadDirectory != item.DownloadDirectory {
		t.Fatalf("reloaded item: %+v, %v", loaded, ok)
	}
	response := request(s, "GET", "/api/media-library", "")
	if response.Code != 200 || strings.Contains(response.Body.String(), item.Path) ||
		strings.Contains(response.Body.String(), item.DeletePath) || strings.Contains(response.Body.String(), item.DownloadDirectory) {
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
			DownloadDirectory: root,
			ID:                id, FileName: name, Path: "pack/" + name, DeletePath: "pack",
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
	for range 2 {
		if err := manager.discoverExisting(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	items := manager.list("pending", "")
	if len(items) != 1 || items[0].Origin != "library" || items[0].ContentState != "ready" {
		t.Fatalf("existing video not enrolled: %+v", items)
	}
	item := items[0]
	manager.generatePreviews(context.Background(), item.ID)
	item, _ = manager.item(item.ID)
	if item.PreviewState != "ready" || item.PreviewCount != mediaPreviewCount {
		t.Fatalf("preview worker did not complete imported video: %+v", item)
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
	for id, item := range manager.items {
		item.DownloadDirectory = s.engine.Config().DownloadDirectory
		item.Path = id + ".mp4"
		manager.items[id] = item
	}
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
	manager.items["next"] = mediaLibraryItem{ID: "next", Path: "missing.mp4", DeleteState: "active", ContentState: "ready", PreviewState: "pending"}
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
	manager.items["a"] = mediaLibraryItem{ID: "a", Path: "pack/a.mp4", DeletePath: "pack", DeleteState: "active", DownloadDirectory: s.engine.Config().DownloadDirectory}
	manager.items["b"] = mediaLibraryItem{ID: "b", Path: "pack/b.mp4", DeletePath: "pack", DeleteState: "active", Decision: "kept", DownloadDirectory: s.engine.Config().DownloadDirectory}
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
			DownloadDirectory: s.engine.Config().DownloadDirectory,
			DeleteState:       "deleting", ContentState: "ready", PreviewState: "running"}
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
	if err := manager.recordAcquisition(acquisition, false, func() error { return addError }); !errors.Is(err, addError) {
		t.Fatalf("expected engine error, got %v", err)
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil || reloaded.items[id].DeleteState != "deleted" {
		t.Fatalf("failed re-add must preserve tombstone: %v", err)
	}
	if err := manager.recordAcquisition(acquisition, false, func() error {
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
	err := manager.recordAcquisition(mediaAcquisition{ID: "new", InfoHash: "hash"}, false, func() error {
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

func seedOwnedMedia(t *testing.T, s *Server, manager *mediaLibraryManager, id, name string) mediaLibraryItem {
	t.Helper()
	directory := s.engine.Config().DownloadDirectory
	target := filepath.Join(directory, name)
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(id), 0600); err != nil {
		t.Fatal(err)
	}
	preview := filepath.Join(manager.previewRoot, id, "01.webp")
	if err := os.MkdirAll(filepath.Dir(preview), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(preview, []byte("preview"), 0600); err != nil {
		t.Fatal(err)
	}
	item := mediaLibraryItem{ID: id, Path: name, DeletePath: strings.Split(name, "/")[0],
		DownloadDirectory: directory, ContentState: "ready", DeleteState: "active", PreviewState: "pending"}
	manager.items[id] = item
	if err := manager.saveLocked(); err != nil {
		t.Fatal(err)
	}
	return item
}

func TestMediaLibraryDeleteOffersEmptyParentForImportedVideo(t *testing.T) {
	s, manager := testMediaLibrary(t)
	item := seedOwnedMedia(t, s, manager, "imported", "folder/movie.mp4")
	item.DeletePath = item.Path
	item.Origin = "imported"
	manager.items[item.ID] = item
	response := request(s, "DELETE", "/api/media-library/imported/delete", "")
	if response.Code != 204 || response.Header().Get("X-Cloud-Torrent-Empty-Parent") != "folder" {
		t.Fatalf("delete: %d %s %v", response.Code, response.Body, response.Header())
	}
	if _, err := os.Stat(filepath.Join(item.DownloadDirectory, "folder")); err != nil {
		t.Fatalf("parent removed without confirmation: %v", err)
	}
	if response := request(s, "DELETE", "/download/folder?emptyOnly=1", ""); response.Code != 204 {
		t.Fatalf("cleanup: %d %s", response.Code, response.Body)
	}
}

func TestMediaLibraryDirectoryChangeCannotRetargetOldItems(t *testing.T) {
	s, manager := testMediaLibrary(t)
	item := seedOwnedMedia(t, s, manager, "old", "pack/movie.mp4")
	config := s.engine.Config()
	config.DownloadDirectory = t.TempDir()
	if err := s.reconfigure(config); err != nil {
		t.Fatal(err)
	}
	other := seedOwnedMedia(t, s, manager, "new", item.Path)
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	s.mediaLibrary = reloaded
	s.media = &mediaManager{available: true}
	for _, endpoint := range []struct{ method, url, body string }{
		{"GET", "/api/media-library/old/content", ""},
		{"HEAD", "/api/media-library/old/content", ""},
		{"DELETE", "/api/media-library/old/delete", ""},
		{"GET", "/api/media/info?itemId=old", ""},
		{"POST", "/api/media/prepare", `{"itemId":"old"}`},
		{"POST", "/api/media-library/old/previews", ""},
	} {
		response := request(s, endpoint.method, endpoint.url, endpoint.body)
		if response.Code != 409 && response.Code != 404 {
			t.Fatalf("old media operation was not blocked: %s %d %s", endpoint.url, response.Code, response.Body)
		}
	}
	if err := reloaded.extractPreviews(context.Background(), item); !errors.Is(err, errDownloadBusy) {
		t.Fatalf("preview extraction must reject a different directory: %v", err)
	}
	for _, candidate := range []mediaLibraryItem{item, other} {
		data, err := os.ReadFile(filepath.Join(candidate.DownloadDirectory, candidate.Path))
		if err != nil || string(data) != candidate.ID {
			t.Fatalf("wrong file changed: %+v %v", candidate, err)
		}
	}
	// Files deletion in the new root must not retire the old root's title.
	if w := request(s, "DELETE", "/download/pack?removeTorrents=1", ""); w.Code != 204 {
		t.Fatalf("new root delete: %d %s", w.Code, w.Body)
	}
	if _, ok := reloaded.item(item.ID); !ok {
		t.Fatal("deleting the new directory retired the old title")
	}
	s.media = nil
	config.DownloadDirectory = item.DownloadDirectory
	if err := s.reconfigure(config); err != nil {
		t.Fatal(err)
	}
	if w := request(s, "GET", "/api/media-library/old/content", ""); w.Code != 200 || w.Body.String() != "old" {
		t.Fatalf("restored directory playback: %d %s", w.Code, w.Body)
	}
	if w := request(s, "DELETE", "/api/media-library/old/delete", ""); w.Code != 204 {
		t.Fatalf("restored directory deletion: %d %s", w.Code, w.Body)
	}
}

func TestFilesDeletionRetiresOnlyAffectedMediaAndPreviews(t *testing.T) {
	for _, target := range []string{"pack", "pack/a.mp4"} {
		t.Run(target, func(t *testing.T) {
			s, manager := testMediaLibrary(t)
			seedOwnedMedia(t, s, manager, "a", "pack/a.mp4")
			seedOwnedMedia(t, s, manager, "b", "pack/b.mp4")
			seedOwnedMedia(t, s, manager, "unrelated", "other/movie.mp4")
			manager.enqueue("a")
			jobCtx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			manager.jobs["a"] = &previewJob{cancel: cancel, done: done}
			go func() { <-jobCtx.Done(); close(done) }()
			response := request(s, "DELETE", "/download/"+target+"?removeTorrents=1", "")
			if response.Code != 204 {
				t.Fatalf("Files deletion: %d %s", response.Code, response.Body)
			}
			reloaded, err := newMediaLibraryManager(s)
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"a", "b", "unrelated"} {
				deleted := id == "a" || id == "b" && target == "pack"
				_, visible := reloaded.item(id)
				_, err := os.Stat(filepath.Join(manager.previewRoot, id))
				if visible == deleted || os.IsNotExist(err) != deleted {
					t.Fatalf("incorrect cleanup for %s: visible=%v previewErr=%v", id, visible, err)
				}
			}
			if _, queued := manager.queued["a"]; queued {
				t.Fatal("deleted item retained queued preview work")
			}
			manager.reconcile(context.Background())
			if _, visible := manager.item("a"); visible {
				t.Fatal("reconciliation resurrected deleted media")
			}
		})
	}
}

func TestMediaLibraryCanDeleteAlreadyMissingOwnedContent(t *testing.T) {
	for _, endpoint := range []string{"/api/media-library/item/delete", "/download/pack?removeTorrents=1"} {
		t.Run(endpoint, func(t *testing.T) {
			s, manager := testMediaLibrary(t)
			item := seedOwnedMedia(t, s, manager, "item", "pack/movie.mp4")
			if err := os.RemoveAll(filepath.Join(item.DownloadDirectory, "pack")); err != nil {
				t.Fatal(err)
			}
			if w := request(s, "DELETE", endpoint, ""); w.Code != 204 {
				t.Fatalf("missing-content cleanup: %d %s", w.Code, w.Body)
			}
			reloaded, err := newMediaLibraryManager(s)
			if err != nil {
				t.Fatal(err)
			}
			if _, exists := reloaded.item("item"); exists {
				t.Fatal("missing-content review entry remains")
			}
			if _, err := os.Stat(filepath.Join(manager.previewRoot, "item")); !os.IsNotExist(err) {
				t.Fatalf("orphan previews remain: %v", err)
			}
		})
	}
}

func TestFilesDeletionRetiresCatalogAcquisitionWithTorrent(t *testing.T) {
	s, manager := testMediaLibrary(t)
	data, _ := torrentFileFixture(t)
	data = bytes.ReplaceAll(data, []byte("data.bin"), []byte("film.mp4"))
	meta, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	hash := meta.HashInfoBytes().HexString()
	if err := manager.recordAcquisition(mediaAcquisition{ID: "acquisition", InfoHash: hash}, false, func() error {
		if w := request(s, "POST", "/api/torrentfile", string(data)); w.Code != 200 {
			return errors.New(w.Body.String())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	manager.reconcile(context.Background())
	id := stableMediaItemID(hash, "sample/film.mp4")
	item, exists := manager.item(id)
	if !exists || item.DownloadDirectory != s.engine.Config().DownloadDirectory {
		t.Fatalf("missing owned catalog item: %+v", item)
	}
	if w := request(s, "DELETE", "/download/sample?removeTorrents=1", ""); w.Code != 204 {
		t.Fatalf("Files delete with torrent: %d %s", w.Code, w.Body)
	}
	if len(s.engine.GetTorrents()) != 0 {
		t.Fatal("deleted file retained its torrent")
	}
	manager.reconcile(context.Background())
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := reloaded.item(id); exists {
		t.Fatal("deleted acquisition remained visible after reconcile/restart")
	}
}

func TestFilesDeletionPersistenceFailureDoesNotRemoveContent(t *testing.T) {
	s, manager := testMediaLibrary(t)
	item := seedOwnedMedia(t, s, manager, "item", "pack/movie.mp4")
	manager.path = t.TempDir()
	if w := request(s, "DELETE", "/download/pack?removeTorrents=1", ""); w.Code != 500 {
		t.Fatalf("failed persistence not reported: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(item.DownloadDirectory, item.Path)); err != nil {
		t.Fatal("file removed despite failed deletion-state persistence")
	}
	if item, exists := manager.item("item"); !exists || item.DeleteState != "active" {
		t.Fatal("failed deletion did not restore the review entry")
	}
}

func TestMediaLibraryDoesNotTreatInvalidContentAsMissing(t *testing.T) {
	s, manager := testMediaLibrary(t)
	item := seedOwnedMedia(t, s, manager, "item", "movie.mp4")
	target := filepath.Join(item.DownloadDirectory, item.Path)
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), target); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.delete("item"); !errors.Is(err, errInvalidDownload) {
		t.Fatalf("expected invalid-download error, got %v", err)
	}
	if item, exists := manager.item("item"); !exists || item.DeleteState != "active" {
		t.Fatal("invalid content was incorrectly retired as absent")
	}
}

func TestMediaLibraryDeletionRechecksDirectoryAfterPreviewCancellation(t *testing.T) {
	s, manager := testMediaLibrary(t)
	item := seedOwnedMedia(t, s, manager, "item", "pack/movie.mp4")
	config := s.engine.Config()
	config.DownloadDirectory = t.TempDir()
	newPath := filepath.Join(config.DownloadDirectory, "pack")
	if err := os.MkdirAll(newPath, 0700); err != nil {
		t.Fatal(err)
	}
	newPath = filepath.Join(newPath, "movie.mp4")
	if err := os.WriteFile(newPath, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	jobCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	manager.jobs[item.ID] = &previewJob{cancel: cancel, done: done}
	result := make(chan error, 1)
	go func() { _, err := manager.delete(item.ID); result <- err }()
	select {
	case <-jobCtx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("deletion did not cancel the preview")
	}
	s.opMu.Lock()
	err := s.reconfigure(config)
	s.opMu.Unlock()
	close(done)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, errDownloadBusy) {
			t.Fatalf("directory switch was not rejected: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("deletion deadlocked")
	}
	if _, err := os.Stat(filepath.Join(item.DownloadDirectory, item.Path)); err != nil {
		t.Fatal("original file was deleted")
	}
	if data, err := os.ReadFile(newPath); err != nil || string(data) != "unrelated" {
		t.Fatal("new directory's unrelated file was modified")
	}
	if item, exists := manager.item(item.ID); !exists || item.DeleteState != "active" {
		t.Fatal("failed deletion was not rolled back")
	}
}

func TestLegacyMediaOwnershipRequiresRetainedTorrentEvidence(t *testing.T) {
	s, manager := testMediaLibrary(t)
	data, _ := torrentFileFixture(t)
	meta, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	hash := meta.HashInfoBytes().HexString()
	if w := request(s, "POST", "/api/torrentfile", string(data)); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	manager.acquisitions["known"] = mediaAcquisition{ID: "known", InfoHash: hash}
	manager.items["known"] = mediaLibraryItem{ID: "known", InfoHash: hash, Path: "sample/data.bin", DeletePath: "sample", DeleteState: "active"}
	manager.items["unknown"] = mediaLibraryItem{ID: "unknown", Path: "sample/data.bin", DeletePath: "sample", DeleteState: "active", ContentState: "ready"}
	if err := manager.saveLocked(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.items["known"].DownloadDirectory != s.engine.Config().DownloadDirectory ||
		reloaded.acquisitions["known"].DownloadDirectory != s.engine.Config().DownloadDirectory {
		t.Fatal("retained torrent did not establish legacy ownership")
	}
	if reloaded.items["unknown"].DownloadDirectory != "" {
		t.Fatal("legacy ownership inferred from filename alone")
	}
	if _, err := reloaded.delete("unknown"); !errors.Is(err, errDownloadBusy) {
		t.Fatalf("unowned legacy deletion was not rejected: %v", err)
	}
	if _, ok := reloaded.playbackPath("unknown"); ok {
		t.Fatal("unowned legacy playback was not rejected")
	}
	again, err := newMediaLibraryManager(s)
	if err != nil || again.items["known"].DownloadDirectory != reloaded.items["known"].DownloadDirectory {
		t.Fatalf("legacy ownership was not persisted: %v", err)
	}
}
