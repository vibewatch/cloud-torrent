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

func TestOrganizedFolderLeavesExtrasMusicAndUnidentifiedVideosInDownloads(t *testing.T) {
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
	if err := m.setDecision(selected.ID, "kept"); err == nil {
		t.Fatal("legacy Keep accepted an unidentified film without naming confirmation")
	}
	plan := mediaImportPlan{Scope: "folder", Naming: mediaOrganization{Category: "movie", Title: "Film", Year: 2026}}
	if err := m.prepareImportUnit(selected.ID, true, &plan, false, ""); err != nil {
		t.Fatal(err)
	}
	if len(plan.Files) != 1 || len(plan.Skipped) != 2 {
		t.Fatalf("folder must import only its confirmed feature: %+v", plan)
	}
	targets := make(map[string]bool)
	for _, file := range plan.Files {
		targets[file.Target] = true
	}
	for _, expected := range []string{"Movies/Film (2026)/Film.2026.mp4"} {
		if !targets[expected] {
			t.Fatalf("missing organized target %q in %+v", expected, plan.Files)
		}
	}
	writeMediaFixture(t, selected.DownloadDirectory, "download/unidentified.mp4", "unidentified")
	staleToken := plan.Token
	if err := m.prepareImportUnit(selected.ID, true, &plan, true, staleToken); err == nil {
		t.Fatal("changed exclusions did not invalidate confirmation")
	}
	if err := m.prepareImportUnit(selected.ID, true, &plan, false, ""); err != nil || len(plan.Files) != 1 || len(plan.Skipped) != 3 {
		t.Fatalf("unidentified sibling must be left behind explicitly: %+v %v", plan, err)
	}
	if err := m.prepareImportUnit(selected.ID, true, &plan, true, plan.Token); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"download/extras/interview.mp4", "download/soundtrack.flac", "download/notes.txt", "download/unidentified.mp4"} {
		if _, err := os.Stat(filepath.Join(selected.DownloadDirectory, name)); err != nil {
			t.Fatalf("excluded file was moved: %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(library, "Movies/Film (2026)/Film.2026.mp4")); err != nil {
		t.Fatal(err)
	}
}

func TestVideoImportIdentificationDoesNotTrustExtensionsDatesOrParentMetadata(t *testing.T) {
	for _, fixture := range []struct {
		name string
		want bool
	}{
		{"Film.2026.1080p.WEB-DL.x264.mkv", true},
		{"Show.S00E01.mkv", true},
		{"The.Interview.2014.1080p.BluRay.mkv", true},
		{"Film.2026.mp4", false},
		{"Home.2026/holiday.mp4", false},
		{"Footage.2026.07.23.1080p.mp4", false},
		{"Clip.26.07.23.1080p.mp4", false},
		{"Film.2026/extras/Film.2026.1080p.mkv", false},
		{"Film.2026/Featurettes/Meet.The.Filmmakers.mkv", false},
		{"Film.2026.Trailer.1080p.mkv", false},
		{"sample.mp4", false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			item := mediaLibraryItem{Path: fixture.name, FileName: filepath.Base(fixture.name),
				Organization: &mediaOrganization{Category: "movie", Title: "Inherited", Year: 2026}}
			if got := identifiedVideo(item); got != fixture.want {
				t.Fatalf("identifiedVideo = %v, want %v", got, fixture.want)
			}
		})
	}
	item := mediaLibraryItem{Path: "download/feature.mp4", FileName: "feature.mp4",
		Catalog: movieRelease{Kind: "movie", Name: "Verified film", Year: 2026}}
	if !identifiedVideo(item) {
		t.Fatal("valid catalog movie was not recognized")
	}
	item.Path, item.FileName = "download/Featurettes/Trailer.mkv", "Trailer.mkv"
	if identifiedVideo(item) {
		t.Fatal("parent catalog metadata validated a trailer")
	}
	item.Path, item.FileName = "download/interview.mp4", "interview.mp4"
	item.Catalog = movieRelease{Kind: "movie", Name: "Interview", Year: 2007}
	if !identifiedVideo(item) {
		t.Fatal("an actual catalog movie named Interview was treated as a featurette")
	}
}

func TestExcludedVideosCannotBeImportedThroughNamingOrLegacyDecision(t *testing.T) {
	for _, name := range []string{"Film.2026/Featurettes/Trailer.mp4", "Footage.26.07.23.mp4"} {
		t.Run(name, func(t *testing.T) {
			s, m := testMediaLibrary(t)
			library := t.TempDir()
			configureMediaStorage(t, s, library)
			writeExistingVideo(t, s, name)
			item := discoverMedia(t, m)[0]
			plan := mediaImportPlan{Scope: "file", Naming: mediaOrganization{Category: "movie", Title: "Edited", Year: 2026}}
			for _, commit := range []bool{false, true} {
				if err := m.prepareImportUnit(item.ID, false, &plan, commit, strings.Repeat("a", 64)); err == nil {
					t.Fatal("known clip accepted movie naming")
				}
			}
			if err := m.setDecision(item.ID, "kept"); err == nil {
				t.Fatal("legacy decision bypassed eligibility")
			}
			if current := m.items[item.ID]; current.ImportRequested || current.Decision != "undecided" {
				t.Fatal("rejection mutated import state")
			}
			if entries, err := os.ReadDir(library); err != nil || len(entries) != 0 {
				t.Fatal("rejection moved files")
			}
		})
	}
}

func TestOrganizedSeriesImportsOnlyIdentifiedEpisodesAndMusicStaysSeparate(t *testing.T) {
	s, m := testMediaLibrary(t)
	configureMediaStorage(t, s, t.TempDir())
	for _, name := range []string{"Show/Show.S01E01.mp4", "Show/Show.S01E02.mp4", "Show/Show.S01E02.Trailer.mp4",
		"Show/holiday.mp4", "Show/music.flac"} {
		writeExistingVideo(t, s, name)
	}
	var episode, music mediaLibraryItem
	for _, item := range discoverMedia(t, m) {
		if item.FileName == "Show.S01E01.mp4" {
			episode = item
		} else if item.FileName == "music.flac" {
			music = item
		}
	}
	plan := mediaImportPlan{Scope: "folder"}
	if err := m.prepareImportUnit(episode.ID, true, &plan, false, ""); err != nil || len(plan.Files) != 2 || len(plan.Skipped) != 3 {
		t.Fatalf("TV selection: %+v %v", plan, err)
	}
	plan = mediaImportPlan{Scope: "folder"}
	if err := m.prepareImportUnit(music.ID, true, &plan, false, ""); err != nil || len(plan.Files) != 1 || len(plan.Skipped) != 4 {
		t.Fatalf("explicit music selection: %+v %v", plan, err)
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
