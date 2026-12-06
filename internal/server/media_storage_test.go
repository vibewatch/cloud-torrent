package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

func configureMediaStorage(t *testing.T, s *Server, roots ...string) {
	t.Helper()
	config := s.engine.Config()
	config.MediaDirectories = []engine.MediaDirectory{}
	config.DefaultMediaDirectory = ""
	for _, root := range roots {
		config.MediaDirectories = append(config.MediaDirectories, engine.MediaDirectory{Name: filepath.Base(root), Path: root})
	}
	if err := s.reconfigure(config); err != nil {
		t.Fatal(err)
	}
}

func writeMediaFixture(t *testing.T, root, name, contents string) {
	t.Helper()
	target := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMediaDirectoriesValidateAndPersist(t *testing.T) {
	s := testServer(t)
	download := s.engine.Config().DownloadDirectory
	for _, roots := range [][]string{{download}, {filepath.Join(download, "media")}, {filepath.Dir(download)}} {
		config := s.engine.Config()
		config.MediaDirectories = []engine.MediaDirectory{{Name: "Bad", Path: roots[0]}}
		if err := s.reconfigure(config); err == nil {
			t.Fatalf("accepted overlapping directory %s", roots[0])
		}
	}
	root := t.TempDir()
	configureMediaStorage(t, s, root, t.TempDir())
	before := s.engine.Config()
	config := before
	config.MediaDirectories[0].Name = "Changed"
	if s.engine.Config().MediaDirectories[0].Name == "Changed" {
		t.Fatal("configuration leaked its backing array")
	}
	config.DefaultMediaDirectory = config.MediaDirectories[1].Path
	if err := s.reconfigure(config); err != nil {
		t.Fatal(err)
	}
	var stored engine.Config
	data, err := os.ReadFile(s.ConfigPath)
	if err != nil || json.Unmarshal(data, &stored) != nil {
		t.Fatalf("configuration not durable: %s, %v", data, err)
	}
	stored.StateDirectory = filepath.Join(filepath.Dir(s.ConfigPath), "state")
	if !stored.Equal(s.engine.Config()) {
		t.Fatalf("configuration not durable: %s, %v", data, err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	for _, duplicate := range []string{root, filepath.Join(root, "child"), alias} {
		config := s.engine.Config()
		config.MediaDirectories = []engine.MediaDirectory{{Name: "One", Path: root}, {Name: "Two", Path: duplicate}}
		config.DefaultMediaDirectory = ""
		if err := s.reconfigure(config); err == nil {
			t.Fatalf("accepted duplicate/nested media roots: %s", duplicate)
		}
	}
	config = s.engine.Config()
	config.DefaultMediaDirectory = download
	if err := s.reconfigure(config); err == nil {
		t.Fatal("accepted unconfigured default")
	}
	if err := decodeConfiguration([]byte(`{"MediaDirectories":null}`), &config); err == nil {
		t.Fatal("accepted null roots")
	}
}

func TestMediaRootsIsolateIdenticalPathsAndRemoval(t *testing.T) {
	s, manager := testMediaLibrary(t)
	one, two := t.TempDir(), t.TempDir()
	configureMediaStorage(t, s, one, two)
	writeMediaFixture(t, one, "film/feature.mp4", "first root")
	writeMediaFixture(t, two, "film/feature.mp4", "other root")
	writeMediaFixture(t, s.engine.Config().DownloadDirectory, "film/feature.mp4", "downloading copy")
	discoverMedia(t, manager)
	items := discoverMedia(t, manager)
	if len(items) != 3 || items[0].ID == items[1].ID {
		t.Fatalf("roots not independently represented: %+v", items)
	}
	var first mediaLibraryItem
	for _, item := range items {
		response := request(s, "GET", "/api/media-library/"+item.ID+"/content", "")
		want := "other root"
		if item.DownloadDirectory == one {
			first, want = item, "first root"
		} else if item.DownloadDirectory == s.engine.Config().DownloadDirectory {
			want = "downloading copy"
		}
		if response.Code != 200 || response.Body.String() != want {
			t.Fatalf("wrong content for root: %d %s", response.Code, response.Body)
		}
	}
	response := request(s, "DELETE", "/api/media-library/"+first.ID+"/delete", "")
	if response.Code != 204 || response.Header().Get("X-Cloud-Torrent-Empty-Parent-Item") != first.ID {
		t.Fatalf("delete failed or lost root-specific empty parent: %d %s", response.Code, response.Header())
	}
	if response := request(s, "DELETE", "/api/media-library/"+first.ID+"/empty-parent", ""); response.Code != 204 {
		t.Fatalf("empty parent cleanup: %d %s", response.Code, response.Body)
	}
	for _, directory := range []string{two, s.engine.Config().DownloadDirectory} {
		if _, err := os.Stat(filepath.Join(directory, "film/feature.mp4")); err != nil {
			t.Fatal("deletion crossed roots:", err)
		}
	}
	var second mediaLibraryItem
	for _, item := range manager.list("") {
		if item.DownloadDirectory == two {
			second = item
		}
	}
	configureMediaStorage(t, s, one)
	if len(manager.list("")) != 1 {
		t.Fatal("removed root remains listed")
	}
	if response := request(s, "GET", "/api/media-library/"+second.ID+"/content", ""); response.Code != 409 {
		t.Fatalf("unconfigured root still serves files: %d", response.Code)
	}
	configureMediaStorage(t, s, one, two)
	if len(manager.list("")) != 2 {
		t.Fatal("restoring root lost its item identity")
	}
}

func TestCompletedArchivePreservesIdentityAndSubtitles(t *testing.T) {
	s, manager := testMediaLibrary(t)
	download := s.engine.Config().DownloadDirectory
	writeMediaFixture(t, download, "film/movie.mp4", "verified video content")
	writeMediaFixture(t, download, "film/movie.en.srt", "1\n00:00:00,000 --> 00:00:01,000\nHello")
	writeMediaFixture(t, download, "film/unrelated.srt", "leave this alone")
	discoverMedia(t, manager)
	before := discoverMedia(t, manager)[0]
	identifyImportFixtures(manager, before)
	root := t.TempDir()
	configureMediaStorage(t, s, root)
	if err := manager.archiveCompleted(context.Background()); err != nil {
		t.Fatal(err)
	}
	staged, _ := manager.item(before.ID)
	if staged.StorageState != "staged" || staged.Archive != nil {
		t.Fatal("download moved before import request")
	}
	if err := manager.requestImport(before.ID); err != nil {
		t.Fatal(err)
	}
	if len(manager.list("")) != 1 {
		t.Fatal("staged content missing from review")
	}
	sourceBefore, sourceErr := os.Stat(filepath.Join(download, before.Path))
	if sourceErr != nil {
		t.Fatal(sourceErr)
	}
	if err := manager.archiveCompleted(context.Background()); err != nil {
		t.Fatal(err)
	}
	item, ok := manager.item(before.ID)
	if !ok || item.DownloadDirectory != root || item.Archive == nil {
		t.Fatalf("archive lost identity: %+v", item)
	}
	if runtime.GOOS == "linux" {
		target, targetErr := os.Stat(filepath.Join(root, item.Path))
		if targetErr != nil || !os.SameFile(sourceBefore, target) {
			t.Fatal("same-volume import did not use the hardlink fast path", targetErr)
		}
	}
	if response := request(s, "GET", "/api/media-library/"+item.ID+"/content", ""); response.Code != 200 || response.Body.String() != "verified video content" {
		t.Fatalf("archived playback failed: %d %s", response.Code, response.Body)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(item.Archive.Subtitles[0].Path))); err != nil {
		t.Fatal("subtitle not archived:", err)
	}
	if err := manager.archiveCompleted(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"film/movie.mp4", "film/movie.en.srt"} {
		if _, err := os.Stat(filepath.Join(download, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unused staging copy remains: %s (%v)", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(download, "film/unrelated.srt")); err != nil {
		t.Fatal("unrelated sidecar was removed")
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	s.mediaLibrary = reloaded
	if items := discoverMedia(t, reloaded); len(items) != 1 || items[0].ID != before.ID {
		t.Fatalf("archive duplicated after restart: %+v", items)
	}
	if _, err := reloaded.delete(before.ID); err != nil {
		t.Fatal(err)
	}
	if items := discoverMedia(t, reloaded); len(items) != 0 {
		t.Fatalf("deleted archive reappeared: %+v", items)
	}
}

func TestArchiveFailureRetryAndDestinationConflict(t *testing.T) {
	s, manager := testMediaLibrary(t)
	writeExistingVideo(t, s, "film.mp4")
	discoverMedia(t, manager)
	item := discoverMedia(t, manager)[0]
	identifyImportFixtures(manager, item)
	root := t.TempDir()
	configureMediaStorage(t, s, root)
	if err := manager.requestImport(item.ID); err != nil {
		t.Fatal(err)
	}
	// A removed destination is a recoverable error, not permission to recreate a missing volume.
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := manager.archiveCompleted(context.Background()); err == nil {
		t.Fatal("missing destination reported success")
	}
	if _, err := os.Stat(filepath.Join(item.DownloadDirectory, item.Path)); err != nil {
		t.Fatal("failed archive lost source")
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	plan := manager.items[item.ID].Archive
	writeMediaFixture(t, root, plan.Path, "unrelated existing destination")
	if err := manager.archiveCompleted(context.Background()); err == nil {
		t.Fatal("different destination content accepted")
	}
	data, _ := os.ReadFile(filepath.Join(root, plan.Path))
	if string(data) != "unrelated existing destination" {
		t.Fatal("destination overwritten")
	}
	if err := os.Remove(filepath.Join(root, plan.Path)); err != nil {
		t.Fatal(err)
	}
	if err := manager.archiveCompleted(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(manager.list("")) != 1 {
		t.Fatal("retry did not publish archive")
	}
}

func TestCopyArchiveCancellationAndVerifiedRecovery(t *testing.T) {
	sourceDir, target := t.TempDir(), t.TempDir()
	writeMediaFixture(t, sourceDir, "movie.mp4", strings.Repeat("media bytes", 10000))
	source, info, err := openMediaFile(sourceDir, "movie.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := copyArchivedVideo(ctx, source, info, target, "title/movie.mp4", "title/.archive-reserved"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled copy: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "title/movie.mp4")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled copy published")
	}
	for range 2 {
		if _, err := source.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		if err := copyArchivedVideo(context.Background(), source, info, target, "title/movie.mp4", "title/.archive-reserved"); err != nil {
			t.Fatal("copy/restart recovery:", err)
		}
	}
}
func TestArchiveSeedingLifecycleAndTransferStatus(t *testing.T) {
	s, manager := testMediaLibrary(t)
	data, _ := torrentFileFixture(t)
	data = bytes.ReplaceAll(data, []byte("data.bin"), []byte("film.mp4"))
	data = bytes.ReplaceAll(data, []byte("6:sample"), []byte("7:release"))
	download := s.engine.Config().DownloadDirectory
	writeMediaFixture(t, download, "release/film.mp4", string(make([]byte, 16384)))
	configureMediaStorage(t, s, t.TempDir())
	config := s.engine.Config()
	config.EnableUpload, config.EnableSeeding, config.AutoStart = true, true, true
	if err := s.reconfigure(config); err != nil {
		t.Fatal(err)
	}
	if response := request(s, "POST", "/api/torrentfile", string(data)); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for !s.downloadReady("release/film.mp4") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !s.downloadReady("release/film.mp4") {
		t.Fatal("fixture never verified")
	}
	torrents := s.engine.GetTorrentSummaries()
	manager.annotateArchiveState(torrents)
	for _, torrent := range torrents {
		if torrent.ArchiveState != "" {
			t.Fatalf("undecided transfer incorrectly waiting for import: %+v", torrent)
		}
	}
	discoverMedia(t, manager)
	staged := discoverMedia(t, manager)
	identifyImportFixtures(manager, staged...)
	if err := manager.requestImport(staged[0].ID); err != nil {
		t.Fatal(err)
	}
	manager.annotateArchiveState(torrents)
	for _, torrent := range torrents {
		if torrent.ArchiveState != "pending" {
			t.Fatal("requested import missing transfer status")
		}
	}
	if err := manager.archiveCompleted(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.archiveCompleted(context.Background()); err != nil {
		t.Fatal(err)
	}
	items := manager.list("")
	if len(items) != 1 {
		t.Fatalf("missing archived torrent: %+v", items)
	}
	if _, err := os.Stat(filepath.Join(download, "release/film.mp4")); !errors.Is(err, os.ErrNotExist) || len(s.engine.GetTorrentSummaries()) != 0 {
		t.Fatal("import did not move media and stop the associated seed:", err)
	}
	torrents = s.engine.GetTorrentSummaries()
	manager.annotateArchiveState(torrents)
	for _, torrent := range torrents {
		if torrent.ArchiveState != "" {
			t.Fatal("successful archive still pending")
		}
	}
	if _, err := manager.delete(items[0].ID); err != nil {
		t.Fatal(err)
	}
	if len(s.engine.GetTorrentSummaries()) != 0 {
		t.Fatal("deleting media left associated seed")
	}
	if _, err := os.Stat(filepath.Join(download, "sample/film.mp4")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("deleting media retained seed copy:", err)
	}
	if items := discoverMedia(t, manager); len(items) != 0 {
		t.Fatalf("deleted seed reimported: %+v", items)
	}
}

func TestConfiguredMediaDoesNotMoveUntrackedDownloads(t *testing.T) {
	s, manager := testMediaLibrary(t)
	configureMediaStorage(t, s, t.TempDir())
	writeExistingVideo(t, s, "untracked.mp4")
	discoverMedia(t, manager)
	discoverMedia(t, manager)
	if err := manager.archiveCompleted(context.Background()); err != nil {
		t.Fatal(err)
	}
	if items := manager.list(""); len(items) != 1 || items[0].StorageState != "staged" || items[0].Archive != nil {
		t.Fatal("untracked media must remain staged until explicitly imported")
	}
	if _, err := os.Stat(filepath.Join(s.engine.Config().DownloadDirectory, "untracked.mp4")); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveCandidateDoesNotMistakeTypeScriptForTransportVideo(t *testing.T) {
	root := t.TempDir()
	writeMediaFixture(t, root, "module.ts", strings.Repeat("export const example = true;\n", 100))
	candidate, err := archiveCandidate(root, "module.ts")
	if err != nil || candidate {
		t.Fatalf("TypeScript treated as transport stream: %v %v", candidate, err)
	}
	for _, stride := range []int{188, 192, 204} {
		data := make([]byte, 5*stride)
		for index := range 5 {
			data[index*stride] = 0x47
		}
		writeMediaFixture(t, root, "transport.ts", string(data))
		candidate, err := archiveCandidate(root, "transport.ts")
		if err != nil || !candidate {
			t.Fatalf("transport packets %d not recognized: %v %v", stride, candidate, err)
		}
	}
}

func TestPublishArchivedVideoSameFilesystemHardlinks(t *testing.T) {
	base := t.TempDir()
	sourceDir := filepath.Join(base, "downloads")
	targetDir := filepath.Join(base, "media")
	if err := os.MkdirAll(sourceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeMediaFixture(t, sourceDir, "release/movie.mp4", strings.Repeat("fast-move", 4096))
	source, info, err := openMediaFile(sourceDir, "release/movie.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err := publishArchivedVideo(context.Background(), sourceDir, "release/movie.mp4", source, info, targetDir, "Movies/Movie.mp4", "Movies/.archive-tmp"); err != nil {
		t.Fatalf("publishArchivedVideo failed: %v", err)
	}
	destInfo, err := os.Stat(filepath.Join(targetDir, "Movies/Movie.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" && !os.SameFile(info, destInfo) {
		t.Fatal("expected same-filesystem Linux archive to hardlink without copying bytes")
	}
}

func TestCopyArchivedVideoRejectsDifferentExistingContent(t *testing.T) {
	sourceDir, targetDir := t.TempDir(), t.TempDir()
	writeMediaFixture(t, sourceDir, "movie.mp4", strings.Repeat("A", 4096))
	writeMediaFixture(t, targetDir, "title/movie.mp4", strings.Repeat("B", 4096))
	source, info, err := openMediaFile(sourceDir, "movie.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	err = copyArchivedVideo(context.Background(), source, info, targetDir, "title/movie.mp4", "title/.archive-reserved")
	if err == nil || !strings.Contains(err.Error(), "different data") {
		t.Fatalf("expected collision error for same-size different content, got: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(targetDir, "title/movie.mp4"))
	if err != nil || string(got) != strings.Repeat("B", 4096) {
		t.Fatal("existing destination file was modified on collision")
	}
}

func TestArchiveCompletedReclaimsSourceInSinglePass(t *testing.T) {
	s, manager := testMediaLibrary(t)
	mediaRoot := filepath.Join(filepath.Dir(s.engine.Config().DownloadDirectory), "media")
	if err := os.MkdirAll(mediaRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	configureMediaStorage(t, s, mediaRoot)
	writeExistingVideo(t, s, "Instant.2026.1080p.mp4")
	items := discoverMedia(t, manager)
	if len(items) != 1 {
		t.Fatalf("expected 1 discovered item, got %d", len(items))
	}
	item := items[0]
	if err := manager.requestImport(item.ID); err != nil {
		t.Fatalf("requestImport failed: %v", err)
	}
	// requestImport must signal archiveWake immediately.
	select {
	case <-manager.archiveWake:
	default:
		t.Fatal("expected requestImport to signal archiveWake")
	}
	if err := manager.archiveCompleted(context.Background()); err != nil {
		t.Fatalf("archiveCompleted failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.engine.Config().DownloadDirectory, "Instant.2026.1080p.mp4")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected source link to be reclaimed in the same pass, stat err: %v", err)
	}
	updated := manager.list("")
	if len(updated) != 1 || updated[0].StorageState != "stored" {
		t.Fatalf("expected stored item after single archive pass, got: %+v", updated)
	}
}

