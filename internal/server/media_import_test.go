package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func identifyImportFixtures(m *mediaLibraryManager, items ...mediaLibraryItem) {
	for _, item := range items {
		item.Catalog = movieRelease{Kind: "movie", Name: "Fixture " + strings.TrimSuffix(item.FileName, filepath.Ext(item.FileName)), Year: 2026}
		m.items[item.ID] = item
	}
}

func TestKeepImportCapabilityMatchesConfiguration(t *testing.T) {
	for _, mode := range []string{"legacy", "empty", "configured"} {
		t.Run(mode, func(t *testing.T) {
			s, m := testMediaLibrary(t)
			if mode == "empty" {
				configureMediaStorage(t, s)
			} else if mode == "configured" {
				configureMediaStorage(t, s, t.TempDir())
			}
			writeExistingVideo(t, s, "movie.mp4")
			discoverMedia(t, m)
			item := discoverMedia(t, m)[0]
			identifyImportFixtures(m, item)
			response := request(s, "GET", "/api/media-library?decision=all", "")
			var payload struct {
				Items []struct {
					KeepImports *bool `json:"keepImports"`
				} `json:"items"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if response.Code != 200 || len(payload.Items) != 1 || payload.Items[0].KeepImports == nil ||
				*payload.Items[0].KeepImports != (mode != "legacy") {
				t.Fatalf("incorrect import capability: %s", response.Body)
			}
			err := m.setDecision(item.ID, "kept")
			if mode == "empty" {
				if err == nil || m.items[item.ID].Decision != "undecided" {
					t.Fatal("missing destination must not claim successful Keep")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if m.items[item.ID].ImportRequested != (mode == "configured") {
				t.Fatal("Keep action did not match its advertised effect")
			}
			if mode == "legacy" {
				if err := m.setDecision(item.ID, "undecided"); err != nil {
					t.Fatal(err)
				}
				if m.items[item.ID].Decision != "undecided" {
					t.Fatal("legacy Keep could not be undone")
				}
			}
		})
	}
}

func TestKeepImportsDirectParentWithMediaOnly(t *testing.T) {
	s, m := testMediaLibrary(t)
	download, library := s.engine.Config().DownloadDirectory, t.TempDir()
	configureMediaStorage(t, s, library)
	for name, content := range map[string]string{
		"category/Film/movie.mp4":            "video",
		"category/Film/music.flac":           "audio",
		"category/Film/extras/interview.mp4": "interview",
		"category/Film/movie.en.srt":         "subtitle",
		"category/Film/readme.txt":           "document",
		"category/Film/poster.jpg":           "image",
		"category/Film/unrelated.srt":        "unrelated subtitle",
		"category/Other/other.mp4":           "other movie",
	} {
		writeMediaFixture(t, download, name, content)
	}
	discoverMedia(t, m)
	items := discoverMedia(t, m)
	identifyImportFixtures(m, items...)
	var selected mediaLibraryItem
	for _, item := range items {
		if item.FileName == "movie.mp4" {
			selected = item
		}
	}
	if selected.ImportGroupCount != 3 {
		t.Fatalf("wrong direct-parent subtree count: %+v", selected)
	}
	if err := m.archiveCompleted(context.Background()); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(library); err != nil || len(entries) != 0 {
		t.Fatal("undecided media moved")
	}
	if err := m.setDecision(selected.ID, "kept"); err != nil {
		t.Fatal(err)
	}
	if err := m.setDecision(selected.ID, "kept"); err != nil {
		t.Fatal("repeated Keep must be idempotent:", err)
	}
	if _, err := m.delete(selected.ID); !errors.Is(err, errDownloadBusy) {
		t.Fatal("unfinished import was deletable:", err)
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	for _, relative := range []string{"movie.mp4", "movie.en.srt"} {
		if _, err := os.Stat(filepath.Join(download, "category/Film", relative)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("source was not moved: %s: %v", relative, err)
		}
	}
	for _, relative := range []string{"Fixture.movie.2026.mp4", "Fixture.movie.2026.en.srt"} {
		if _, err := os.Stat(filepath.Join(library, "Movies/Fixture movie (2026)", relative)); err != nil {
			t.Fatalf("legacy Keep did not use canonical paths: %v", err)
		}
	}
	for _, relative := range []string{"Film/music.flac", "Film/extras/interview.mp4", "Film/readme.txt", "Film/poster.jpg", "Film/unrelated.srt", "Other/other.mp4"} {
		if _, err := os.Stat(filepath.Join(download, "category", relative)); err != nil {
			t.Fatalf("unrelated source touched: %s: %v", relative, err)
		}
	}
	if _, err := os.Stat(filepath.Join(library, "category")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("import moved ancestor category instead of direct parent")
	}
	for _, item := range m.list("all", "") {
		if item.ID != selected.ID {
			if item.StorageState != "staged" {
				t.Fatal("sibling folder imported")
			}
			continue
		}
		if item.StorageState != "stored" || item.Decision != "kept" {
			t.Fatalf("group was not kept: %+v", item)
		}
		if item.MediaType == "audio" && (item.PreviewState != "not-applicable" || previewPending(item)) {
			t.Fatal("audio incorrectly queued for video previews")
		}
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	if found := discoverMedia(t, reloaded); len(found) != 4 {
		t.Fatalf("relocated group duplicated on discovery: %+v", found)
	}
}

func TestKeepParentWaitsForNestedImportAndRecoversAfterCleanup(t *testing.T) {
	s, m := testMediaLibrary(t)
	download, library := s.engine.Config().DownloadDirectory, t.TempDir()
	configureMediaStorage(t, s, library)
	for _, name := range []string{"Film/main.mp4", "Film/Related/extra.mp4", "Other/other.mp4"} {
		writeMediaFixture(t, download, name, "video")
	}
	items := discoverMedia(t, m)
	identifyImportFixtures(m, items...)
	var parent, child, unrelated mediaLibraryItem
	for _, item := range items {
		switch item.FileName {
		case "main.mp4":
			parent = item
		case "extra.mp4":
			child = item
		case "other.mp4":
			unrelated = item
		}
	}
	blocked := func(id string) bool {
		t.Helper()
		response := request(s, "GET", "/api/media-library?decision=all", "")
		var payload struct {
			Items []mediaLibraryItem `json:"items"`
		}
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &payload) != nil {
			t.Fatalf("list: %s", response.Body)
		}
		for _, item := range payload.Items {
			if item.ID == id {
				return item.ImportBlocked
			}
		}
		t.Fatal("missing item")
		return false
	}
	if err := m.requestImport(child.ID); err != nil {
		t.Fatal(err)
	}
	if !blocked(parent.ID) || blocked(child.ID) || blocked(unrelated.ID) {
		t.Fatal("overlap hint must affect only the unreserved parent")
	}
	response := request(s, "POST", "/api/media-library/"+parent.ID+"/decision", `{"decision":"kept"}`)
	if response.Code != 409 || !strings.Contains(response.Body.String(), "Wait for it to finish") {
		t.Fatalf("conflict must explain recovery: %d %s", response.Code, response.Body)
	}
	if m.items[parent.ID].ImportRequested || m.items[parent.ID].Decision != "undecided" {
		t.Fatal("blocked Keep changed parent ownership")
	}
	if err := m.archiveItem(context.Background(), child.ID); err != nil {
		t.Fatal(err)
	}
	if !blocked(parent.ID) {
		t.Fatal("published child source lost protection before cleanup")
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if blocked(parent.ID) {
		t.Fatal("parent stayed blocked after source cleanup")
	}
	if err := m.requestImport(parent.ID); err != nil {
		t.Fatal("parent could not be imported after child finished:", err)
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"Movies/Fixture main (2026)/Fixture.main.2026.mp4", "Movies/Fixture extra (2026)/Fixture.extra.2026.mp4"} {
		if _, err := os.Stat(filepath.Join(library, name)); err != nil {
			t.Fatal("imported media missing:", err)
		}
	}
	if _, err := os.Stat(filepath.Join(download, "Other/other.mp4")); err != nil {
		t.Fatal("unrelated media changed:", err)
	}
}

func TestKeepParentWaitsForNestedDeletion(t *testing.T) {
	s, m := testMediaLibrary(t)
	configureMediaStorage(t, s, t.TempDir())
	for _, name := range []string{"Film/main.mp4", "Film/Related/extra.mp4"} {
		writeExistingVideo(t, s, name)
	}
	items := discoverMedia(t, m)
	identifyImportFixtures(m, items...)
	var parent, child mediaLibraryItem
	for _, item := range items {
		if item.FileName == "main.mp4" {
			parent = item
		} else {
			child = item
		}
	}
	child.DeleteState = "deleting"
	m.items[child.ID] = child
	if err := m.requestImport(parent.ID); !errors.Is(err, errDownloadBusy) {
		t.Fatalf("parent accepted concurrent child deletion: %v", err)
	}
	child.DeleteState = "active"
	m.items[child.ID] = child
	if err := m.requestImport(parent.ID); err != nil {
		t.Fatal("restored child kept parent blocked:", err)
	}
}

func TestKeepStandaloneAudioAndRejectFolderCollision(t *testing.T) {
	s, m := testMediaLibrary(t)
	download, library := s.engine.Config().DownloadDirectory, t.TempDir()
	configureMediaStorage(t, s, library)
	writeMediaFixture(t, download, "song.flac", "standalone audio")
	writeMediaFixture(t, download, "category/Album/song.flac", "album audio")
	writeMediaFixture(t, library, "Music/Unknown Artist/Album/song.flac", "existing track")
	discoverMedia(t, m)
	for _, item := range discoverMedia(t, m) {
		if item.DownloadDirectory != download {
			continue
		}
		err := m.setDecision(item.ID, "kept")
		if item.Path != "song.flac" {
			if err == nil || m.items[item.ID].ImportRequested {
				t.Fatal("existing folder accepted or failed reservation persisted")
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(library, "Music/Unknown Artist/Singles/song.flac")); err != nil || string(data) != "standalone audio" {
		t.Fatal("standalone audio not imported:", err)
	}
	if _, err := os.Stat(filepath.Join(download, "song.flac")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("standalone audio was copied, not moved")
	}
}

func TestKeepGroupRetainsSourcesUntilEveryMediaPublished(t *testing.T) {
	s, m := testMediaLibrary(t)
	download, library := s.engine.Config().DownloadDirectory, t.TempDir()
	configureMediaStorage(t, s, library)
	writeMediaFixture(t, download, "Film/a.mp4", "first")
	writeMediaFixture(t, download, "Film/b.mp4", "second")
	discoverMedia(t, m)
	items := discoverMedia(t, m)
	identifyImportFixtures(m, items...)
	if err := m.setDecision(items[0].ID, "kept"); err != nil {
		t.Fatal(err)
	}
	writeMediaFixture(t, library, "Movies/Fixture b (2026)/Fixture.b.2026.mp4", "conflicting destination")
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err == nil {
			t.Fatal("publication conflict not reported")
		}
	}
	for _, name := range []string{"Film/a.mp4", "Film/b.mp4"} {
		if _, err := os.Stat(filepath.Join(download, name)); err != nil {
			t.Fatal("group partially reclaimed before publication:", err)
		}
	}
	if err := os.Remove(filepath.Join(library, "Movies/Fixture b (2026)/Fixture.b.2026.mp4")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(download, "Film")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("empty original media parent was not moved")
	}
}

func TestStoredDeletionPreservesSiblingAndSharedSubtitle(t *testing.T) {
	s, m := testMediaLibrary(t)
	download, library := s.engine.Config().DownloadDirectory, t.TempDir()
	configureMediaStorage(t, s, library)
	writeMediaFixture(t, download, "Film/movie.mp4", "first format")
	writeMediaFixture(t, download, "Film/movie.mkv", "second format")
	writeMediaFixture(t, download, "Film/movie.en.srt", "shared subtitle")
	discoverMedia(t, m)
	items := discoverMedia(t, m)
	identifyImportFixtures(m, items...)
	if err := m.setDecision(items[0].ID, "kept"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.delete(items[0].ID); err != nil {
		t.Fatal(err)
	}
	subtitle := "Movies/Fixture movie (2026)/Fixture.movie.2026.en.srt"
	for _, name := range []string{m.items[items[1].ID].Path, subtitle} {
		if _, err := os.Stat(filepath.Join(library, name)); err != nil {
			t.Fatal("deleting one format removed sibling/subtitle:", err)
		}
	}
	if _, err := m.delete(items[1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(library, subtitle)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unused subtitle retained:", err)
	}
}
