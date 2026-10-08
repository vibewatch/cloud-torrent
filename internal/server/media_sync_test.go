package server

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMissingMediaCleanupRemovesRecordsAndPreviewsWithoutTouchingSiblings(t *testing.T) {
	for _, fixture := range []struct {
		name    string
		library bool
		catalog bool
		state   string
	}{
		{"download-local", false, false, "ready"},
		{"download-catalog", false, true, "ready"},
		{"kept-library-catalog", true, true, "ready"},
		{"legacy-missing-library", true, false, "missing"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			s, m := testMediaLibrary(t)
			library := t.TempDir()
			configureMediaStorage(t, s, library)
			directory := s.engine.Config().DownloadDirectory
			if fixture.library {
				directory = library
			}
			for _, name := range []string{"pack/film.mp4", "pack/music.flac", "pack/notes.txt"} {
				writeMediaFixture(t, directory, name, "original contents")
			}
			discoverMedia(t, m)
			var item mediaLibraryItem
			for _, candidate := range m.items {
				if candidate.Path == "pack/film.mp4" {
					item = candidate
				}
			}
			if item.ID == "" {
				t.Fatal("fixture was not discovered")
			}
			item.ContentState, item.Decision = fixture.state, "kept"
			if fixture.catalog {
				item.Origin, item.AcquisitionID = "", "catalog"
				item.Catalog = movieRelease{Kind: "movie", ID: "tt123"}
				m.acquisitions["catalog"] = mediaAcquisition{
					ID: "catalog", ItemID: item.ID, DownloadDirectory: s.engine.Config().DownloadDirectory,
					ContentState: "ready", Catalog: item.Catalog,
				}
			}
			if fixture.library && fixture.catalog {
				item.Archive = &mediaArchive{
					Directory: library, Path: item.Path, SourceDirectory: s.engine.Config().DownloadDirectory,
					SourcePath: item.Path, SourceRemoved: true, Layout: "original",
				}
			}
			m.items[item.ID] = item
			preview := filepath.Join(m.previewRoot, item.ID, "01.webp")
			if err := os.MkdirAll(filepath.Dir(preview), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(preview, []byte("preview"), 0600); err != nil {
				t.Fatal(err)
			}
			m.queued[item.ID] = struct{}{}
			revision := m.reviewVersion()
			if err := os.Remove(filepath.Join(directory, item.Path)); err != nil {
				t.Fatal(err)
			}
			discoverMedia(t, m)
			if _, exists := m.items[item.ID]; exists {
				t.Fatal("missing media record remains")
			}
			if _, exists := m.queued[item.ID]; exists {
				t.Fatal("missing media remains queued")
			}
			if _, err := os.Stat(preview); !os.IsNotExist(err) {
				t.Fatalf("orphan preview remains: %v", err)
			}
			if m.reviewVersion() <= revision {
				t.Fatal("cleanup did not invalidate library views")
			}
			for _, name := range []string{"pack/music.flac", "pack/notes.txt"} {
				data, err := os.ReadFile(filepath.Join(directory, name))
				if err != nil || string(data) != "original contents" {
					t.Fatalf("sibling changed: %s %v", name, err)
				}
			}
			if fixture.catalog {
				acquisition := m.acquisitions["catalog"]
				if acquisition.ItemID != "" || acquisition.ContentState != "missing" {
					t.Fatal("acquisition retains a stale library reference")
				}
			}
			reloaded, err := newMediaLibraryManager(s)
			if err != nil {
				t.Fatal(err)
			}
			if _, exists := reloaded.items[item.ID]; exists {
				t.Fatal("removed record returned after restart")
			}
			before, err := os.Stat(m.path)
			if err != nil {
				t.Fatal(err)
			}
			discoverMedia(t, m)
			after, err := os.Stat(m.path)
			if err != nil || !os.SameFile(before, after) {
				t.Fatal("unchanged cleanup rewrote the snapshot")
			}
		})
	}
}

func TestMissingMediaCleanupPreservesRecordsWhenScanCannotComplete(t *testing.T) {
	for _, reason := range []string{"offline-root", "unreadable-folder", "removed-location", "cancelled"} {
		t.Run(reason, func(t *testing.T) {
			s, m := testMediaLibrary(t)
			library := t.TempDir()
			configureMediaStorage(t, s, library)
			writeMediaFixture(t, library, "pack/film.mp4", "media")
			discoverMedia(t, m)
			item := discoverMedia(t, m)[0]
			if err := os.Remove(filepath.Join(library, item.Path)); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			switch reason {
			case "offline-root":
				offline := library + "-offline"
				if err := os.Rename(library, offline); err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := os.Rename(offline, library); err != nil {
						t.Error(err)
					}
				}()
			case "unreadable-folder":
				if os.Geteuid() == 0 {
					t.Skip("root bypasses permission restrictions")
				}
				folder := filepath.Join(library, "pack")
				if err := os.Chmod(folder, 0); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(folder, 0700)
			case "removed-location":
				config := s.engine.Config()
				config.MediaDirectories, config.DefaultMediaDirectory = nil, ""
				if err := s.reconfigure(config); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			err := m.discoverExisting(ctx)
			if reason != "removed-location" && err == nil {
				t.Fatal("failed scan was reported as successful")
			}
			if _, exists := m.items[item.ID]; !exists {
				t.Fatal("incomplete scan removed a library record")
			}
		})
	}
}

func TestMissingMediaCleanupRollsBackFailedSaveBeforeCancellingWork(t *testing.T) {
	s, m := testMediaLibrary(t)
	writeExistingVideo(t, s, "film.mp4")
	item := discoverMedia(t, m)[0]
	m.acquisitions["catalog"] = mediaAcquisition{ID: "catalog", ItemID: item.ID, ContentState: "ready"}
	preview := filepath.Join(m.previewRoot, item.ID, "01.webp")
	if err := os.MkdirAll(filepath.Dir(preview), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(preview, []byte("preview"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.jobs[item.ID] = &previewJob{cancel: cancel, done: make(chan struct{})}
	m.queued[item.ID] = struct{}{}
	if err := os.Remove(filepath.Join(item.DownloadDirectory, item.Path)); err != nil {
		t.Fatal(err)
	}
	target := m.path
	m.path = t.TempDir()
	if err := m.discoverExisting(context.Background()); err == nil {
		t.Fatal("failed save was not reported")
	}
	if _, exists := m.items[item.ID]; !exists || m.acquisitions["catalog"].ItemID != item.ID {
		t.Fatal("failed save removed in-memory records")
	}
	if ctx.Err() != nil {
		t.Fatal("failed save cancelled existing work")
	}
	if _, err := os.Stat(preview); err != nil {
		t.Fatal("failed save removed previews")
	}
	m.path = target
	if err := m.discoverExisting(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil {
		t.Fatal("committed cleanup did not cancel stale preview work")
	}
	writeExistingVideo(t, s, item.Path)
	if err := os.Chtimes(filepath.Join(item.DownloadDirectory, item.Path), item.FileModifiedAt, item.FileModifiedAt); err != nil {
		t.Fatal(err)
	}
	if err := m.discoverExisting(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, exists := m.items[item.ID]; exists {
		t.Fatal("returning media was enrolled before its cancelled preview worker finished")
	}
	delete(m.jobs, item.ID)
	m.removePreviewCacheLocked(item.ID)
	if items := discoverMedia(t, m); len(items) != 1 || items[0].Decision != "undecided" || items[0].PreviewCount != 0 {
		t.Fatal("returning media reused a removed review or stale previews")
	}
}

func TestMissingAcquiredMediaDoesNotReturnFromRetainedTorrent(t *testing.T) {
	s, m := testMediaLibrary(t)
	writeMediaFixture(t, s.engine.Config().DownloadDirectory, "sample/film.mp4", string(make([]byte, 16384)))
	data, _ := torrentFileFixture(t)
	data = bytes.ReplaceAll(data, []byte("data.bin"), []byte("film.mp4"))
	if response := request(s, "POST", "/api/torrentfile", string(data)); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	for hash := range s.engine.GetTorrents() {
		m.acquisitions["acquisition"] = mediaAcquisition{
			ID: "acquisition", InfoHash: hash, DownloadDirectory: s.engine.Config().DownloadDirectory,
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for !s.downloadReady("sample/film.mp4") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !s.downloadReady("sample/film.mp4") {
		t.Fatal("fixture did not finish verification")
	}
	m.reconcile(context.Background())
	id := m.acquisitions["acquisition"].ItemID
	if err := os.Remove(filepath.Join(s.engine.Config().DownloadDirectory, "sample/film.mp4")); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := m.discoverExisting(context.Background()); err != nil {
			t.Fatal(err)
		}
		m.reconcile(context.Background())
		if _, exists := m.items[id]; exists {
			t.Fatal("retained torrent recreated the missing library record")
		}
	}
	data, err := os.ReadFile(m.path)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot mediaLibrarySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || len(snapshot.Items) != 0 {
		t.Fatal("cleanup did not persist")
	}
}

func TestMissingMediaDiscoveryWorkerCleansWithoutAPIRequests(t *testing.T) {
	s, m := testMediaLibrary(t)
	writeExistingVideo(t, s, "film.mp4")
	item := discoverMedia(t, m)[0]
	if err := os.Remove(filepath.Join(item.DownloadDirectory, item.Path)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.discoveryWorker(ctx)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, exists := m.item(item.ID); !exists {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("discovery worker did not stop")
	}
	if _, exists := m.item(item.ID); exists {
		t.Fatal("background discovery did not remove the missing file record")
	}
}
