package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOrganizedReleaseNamingOmitsReleaseGroups(t *testing.T) {
	for _, fixture := range []struct{ source, target string }{
		{"The.Matrix.1999.1080p.BluRay.x264-SPARKS.mkv", "Movies/The Matrix (1999)/The.Matrix.1999.1080p.BluRay.x264.mkv"},
		{"Breaking.Bad.S05E14.1080p.WEB-DL.DD5.1.H.264-Chotab.mkv", "TV/Breaking Bad/Season 05/Breaking.Bad.S05E14.1080p.WEB-DL.DD5.1.H.264.mkv"},
		{"Show.Name.S00E01.720p.WEBRip.x265-GROUP.mp4", "TV/Show Name/Season 00/Show.Name.S00E01.720p.WEBRip.x265.mp4"},
		{"Film.2026.2160p.BluRay REMUX.DTS-HD MA.5.1.H.265-GROUP.mkv", "Movies/Film (2026)/Film.2026.2160p.BluRay.REMUX.DTS-HD.MA.5.1.H.265.mkv"},
	} {
		t.Run(fixture.source, func(t *testing.T) {
			item := mediaLibraryItem{Path: fixture.source, FileName: fixture.source}
			target, err := organizedMediaPath(item, suggestMediaOrganization(item))
			if err != nil || target != fixture.target {
				t.Fatalf("organized name: %q %v, want %q", target, err, fixture.target)
			}
		})
	}
	if _, err := organizedMediaPath(mediaLibraryItem{Path: "film.mp4"}, mediaOrganization{Category: "movie", Title: "Film"}); err == nil {
		t.Fatal("movie without a four-digit release year was accepted")
	}
	target, err := organizedMediaPath(mediaLibraryItem{Path: "track.flac"}, mediaOrganization{
		Category: "music", Title: "Song", Artist: "Artist", Album: "Album", Track: 2, Disc: 1,
	})
	if err != nil || target != "Music/Artist/Album/Disc 01/02 - Song.flac" {
		t.Fatalf("music naming: %q %v", target, err)
	}
}

func TestOrganizedImportPreviewCommitPreservesIdentityAndRenamesSubtitles(t *testing.T) {
	s, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, s, library)
	source := "download/The.Matrix.1999.1080p.BluRay.x264-SPARKS.mkv"
	subtitle := strings.TrimSuffix(source, ".mkv") + ".en.forced.srt"
	for _, name := range []string{source, subtitle, "download/notes.txt"} {
		writeMediaFixture(t, s.engine.Config().DownloadDirectory, name, "original contents")
	}
	item := discoverMedia(t, m)[0]
	for index := 1; index <= mediaPreviewCount; index++ {
		preview := filepath.Join(m.previewRoot, item.ID, previewFileName(index))
		if err := os.MkdirAll(filepath.Dir(preview), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(preview, []byte("preview"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	url := "/api/media-library/" + item.ID + "/import"
	response := request(s, "GET", url+"?scope=file", "")
	var plan mediaImportPlan
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &plan) != nil {
		t.Fatalf("preview: %d %s", response.Code, response.Body)
	}
	if len(plan.Files) != 1 || len(plan.Token) != 64 || m.items[item.ID].ImportRequested {
		t.Fatal("preview was incomplete or mutated library state")
	}
	if entries, err := os.ReadDir(library); err != nil || len(entries) != 0 {
		t.Fatal("preview moved files")
	}
	body, err := json.Marshal(struct {
		Scope  string            `json:"scope"`
		Naming mediaOrganization `json:"naming"`
		Token  string            `json:"token"`
	}{plan.Scope, plan.Naming, plan.Token})
	if err != nil {
		t.Fatal(err)
	}
	if response := request(s, "POST", url, string(body)); response.Code != 200 {
		t.Fatalf("import: %d %s", response.Code, response.Body)
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	stored := m.items[item.ID]
	if stored.ID != item.ID || stored.LibraryCategory != "movie" || stored.LibraryGroup != "Movies/The Matrix (1999)" ||
		stored.DownloadDirectory != library || stored.Decision != "kept" {
		t.Fatalf("organized import lost identity or classification: %+v", stored)
	}
	for _, name := range []string{
		"Movies/The Matrix (1999)/The.Matrix.1999.1080p.BluRay.x264.mkv",
		"Movies/The Matrix (1999)/The.Matrix.1999.1080p.BluRay.x264.en.forced.srt",
	} {
		if data, err := os.ReadFile(filepath.Join(library, name)); err != nil || string(data) != "original contents" {
			t.Fatalf("organized content: %s %v", name, err)
		}
	}
	if m.availablePreviewCount(item.ID) != 12 {
		t.Fatal("import discarded immutable previews")
	}
	if _, err := os.Stat(filepath.Join(s.engine.Config().DownloadDirectory, "download/notes.txt")); err != nil {
		t.Fatal("import moved non-media files")
	}
	for _, storage := range []string{"stored", "staged"} {
		response := request(s, "GET", "/api/media-library?grouped=1&storage="+storage, "")
		var payload struct {
			Items []mediaLibraryItem `json:"items"`
		}
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &payload) != nil {
			t.Fatal(response.Body.String())
		}
		if storage == "stored" && (len(payload.Items) != 1 || payload.Items[0].GroupName != "The Matrix (1999)") ||
			storage == "staged" && len(payload.Items) != 0 {
			t.Fatalf("storage/category grouping: %s", response.Body)
		}
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := reloaded.restoreLegacyArchives(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reloaded.items[item.ID].DownloadDirectory != library {
		t.Fatal("organized import was mistaken for a legacy automatic import")
	}
}

func TestOrganizedImportRejectsStalePlansAndDestinationCollisions(t *testing.T) {
	s, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, s, library)
	writeExistingVideo(t, s, "Film.2026.1080p.WEB-DL.x264-GROUP.mp4")
	item := discoverMedia(t, m)[0]
	url := "/api/media-library/" + item.ID + "/import"
	response := request(s, "GET", url+"?scope=file", "")
	var plan mediaImportPlan
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &plan) != nil {
		t.Fatal(response.Body.String())
	}
	body, _ := json.Marshal(map[string]any{"scope": plan.Scope, "naming": plan.Naming, "token": plan.Token})
	file := filepath.Join(item.DownloadDirectory, item.Path)
	now := time.Now().Add(time.Second)
	if err := os.Chtimes(file, now, now); err != nil {
		t.Fatal(err)
	}
	if response := request(s, "POST", url, string(body)); response.Code != 409 || m.items[item.ID].ImportRequested {
		t.Fatal("stale file identity was imported")
	}
	if err := os.Chtimes(file, item.FileModifiedAt, item.FileModifiedAt); err != nil {
		t.Fatal(err)
	}
	writeMediaFixture(t, library, plan.Files[0].Target, "already stored")
	if response := request(s, "POST", url, string(body)); response.Code != 409 || m.items[item.ID].ImportRequested {
		t.Fatal("existing organized destination was accepted")
	}
	if data, err := os.ReadFile(filepath.Join(library, plan.Files[0].Target)); err != nil || string(data) != "already stored" {
		t.Fatal("collision overwrote existing media")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("failed import removed its source")
	}
}

func TestOrganizedImportRejectsSubtitleCollisionAndRollsBackFailedSave(t *testing.T) {
	s, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, s, library)
	source := "Film.2026.1080p.WEB-DL.x264-GROUP.mp4"
	writeExistingVideo(t, s, source)
	writeMediaFixture(t, s.engine.Config().DownloadDirectory, strings.TrimSuffix(source, ".mp4")+".en.srt", "captions")
	item := discoverMedia(t, m)[0]
	plan := mediaImportPlan{Scope: "file"}
	if err := m.prepareImportUnit(item.ID, false, &plan, false, ""); err != nil {
		t.Fatal(err)
	}
	if len(plan.Subtitles) != 1 {
		t.Fatal("subtitle target is missing from the preview")
	}
	writeMediaFixture(t, library, plan.Subtitles[0].Target, "existing subtitle")
	if err := m.prepareImportUnit(item.ID, false, &plan, true, plan.Token); err == nil {
		t.Fatal("subtitle collision was not rejected before publication")
	}
	if err := os.Remove(filepath.Join(library, plan.Subtitles[0].Target)); err != nil {
		t.Fatal(err)
	}
	m.path = t.TempDir()
	if err := m.prepareImportUnit(item.ID, false, &plan, true, plan.Token); err == nil {
		t.Fatal("failed reservation persistence was ignored")
	}
	if current := m.items[item.ID]; current.ImportRequested || current.Archive != nil || current.Organization != nil {
		t.Fatal("failed save left an import reservation or naming behind")
	}
	if _, err := os.Stat(filepath.Join(item.DownloadDirectory, source)); err != nil {
		t.Fatal("failed reservation removed original media")
	}
}

func TestOrganizedNamesPreservePartsAndMultipleEpisodes(t *testing.T) {
	for _, fixture := range []struct{ source, target string }{
		{"download/Film.2026.Part.2.1080p.BluRay.x264-GROUP.mkv", "Movies/Film (2026)/Film.2026.Part02.1080p.BluRay.x264.mkv"},
		{"Show.S01E01E02.1080p.WEB-DL.x265-GROUP.mkv", "TV/Show/Season 01/Show.S01E01E02.1080p.WEB-DL.x265.mkv"},
		{"Show.S01E01-E03.1080p.WEB-DL.x265-GROUP.mkv", "TV/Show/Season 01/Show.S01E01-E03.1080p.WEB-DL.x265.mkv"},
		{"Show.S01E01.Pilot.1080p.WEB-DL.AAC.x264-GROUP.mkv", "TV/Show/Season 01/Show.S01E01.Pilot.1080p.WEB-DL.AAC.x264.mkv"},
	} {
		item := mediaLibraryItem{Path: fixture.source, FileName: filepath.Base(fixture.source)}
		target, err := organizedMediaPath(item, suggestMediaOrganization(item))
		if err != nil || target != fixture.target {
			t.Fatalf("lost part/episode identity: %q %v, want %q", target, err, fixture.target)
		}
	}
	if _, err := validateMediaOrganization(mediaOrganization{Category: "movie", Title: "Film", Year: 2026, Codec: "x264-GROUP"}); err == nil {
		t.Fatal("manually supplied release group was accepted")
	}
	if _, err := organizedMediaPath(mediaLibraryItem{Path: "show.mp4"}, mediaOrganization{
		Category: "series", Title: strings.Repeat("\u7535\u5f71", 30), EpisodeTitle: strings.Repeat("\u5267\u96c6", 30), Episode: 1,
	}); err == nil || !strings.Contains(err.Error(), "255 bytes") {
		t.Fatalf("final filename byte limit was not enforced: %v", err)
	}
}

func TestOrganizedFolderKeepsExtrasAndMusicSeparate(t *testing.T) {
	s, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, s, library)
	for _, source := range []string{"download/feature.mp4", "download/extras/interview.mp4", "download/soundtrack.flac", "download/notes.txt"} {
		writeMediaFixture(t, s.engine.Config().DownloadDirectory, source, "media")
	}
	var selected mediaLibraryItem
	for _, item := range discoverMedia(t, m) {
		if item.FileName == "feature.mp4" {
			selected = item
		}
	}
	folders := []libraryItem{{Path: "download", Directory: true, Ready: true}}
	m.annotateReviews(selected.DownloadDirectory, folders)
	if folders[0].Review == nil || folders[0].Review.ID != selected.ID {
		t.Fatal("collapsed folder did not open its main video for inspection")
	}
	plan := mediaImportPlan{Scope: "folder", Naming: mediaOrganization{Category: "movie", Title: "Film", Year: 2026}}
	if err := m.prepareImportUnit(selected.ID, true, &plan, false, ""); err != nil {
		t.Fatal(err)
	}
	if len(plan.Files) != 3 {
		t.Fatal("folder did not contain exactly its audio/video")
	}
	targets := make(map[string]bool)
	for _, file := range plan.Files {
		targets[file.Target] = true
	}
	for _, expected := range []string{"Movies/Film (2026)/Film.2026.mp4", "Movies/Film (2026)/extras/interview.mp4", "Music/Unknown Artist/download/soundtrack.flac"} {
		if !targets[expected] {
			t.Fatalf("missing organized target %q in %+v", expected, plan.Files)
		}
	}
	writeMediaFixture(t, selected.DownloadDirectory, "download/unidentified.mp4", "unidentified")
	if err := m.prepareImportUnit(selected.ID, true, &plan, false, ""); err == nil {
		t.Fatal("an unrelated movie without a year was guessed from the selected movie")
	}
}

func TestOrganizedDiscoveryPersistsLogicalGroupsAndRollback(t *testing.T) {
	for _, fail := range []bool{false, true} {
		s, m := testMediaLibrary(t)
		library := t.TempDir()
		configureMediaStorage(t, s, library)
		name := "TV/Show/Season 01/Show.S01E01.mp4"
		writeMediaFixture(t, library, name, "media")
		if err := m.discoverDirectory(context.Background(), library); err != nil {
			t.Fatal(err)
		}
		var id string
		for key := range m.items {
			id = key
		}
		m.items[id] = func() mediaLibraryItem { item := m.items[id]; item.LibraryGroup = ""; return item }()
		if fail {
			m.path = t.TempDir()
		}
		err := m.importExisting(context.Background(), library, []libraryItem{{Path: name}})
		if fail {
			if err == nil || m.items[id].LibraryGroup != "" {
				t.Fatal("failed discovery changed logical grouping")
			}
		} else {
			if err != nil {
				t.Fatal(err)
			}
			reloaded, err := newMediaLibraryManager(s)
			if err != nil || reloaded.items[id].LibraryGroup != "TV/Show" {
				t.Fatalf("group not persisted: %v", err)
			}
		}
	}
}
