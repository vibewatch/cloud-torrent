package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkflowPlainReservationNeedsCanonicalPlan(t *testing.T) {
	s, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, s, library)
	writeExistingVideo(t, s, "Film.2026.1080p.mp4")
	item := discoverMedia(t, m)[0]
	if err := m.prepareImportUnit(item.ID, false, nil, true, ""); err == nil {
		t.Fatal("planless request bypassed canonical confirmation")
	}
	if m.items[item.ID].ImportRequested {
		t.Fatal("rejected request persisted a reservation")
	}
	item.Decision = "kept"
	m.items[item.ID] = item
	if err := m.archiveCompleted(context.Background()); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(library); err != nil || len(entries) != 0 {
		t.Fatal("a stored decision flag moved undecided download files")
	}
}

func TestWorkflowSeasonFoldersDoNotBecomeShowTitles(t *testing.T) {
	for _, fixture := range []struct {
		name, title string
		identified  bool
	}{
		{"S01E01.mkv", "", false},
		{"Downloads/S01E01.mkv", "", false},
		{"Bundle/Season 01/S01E01.mkv", "", false},
		{"TV/Season 01/S01E01.mkv", "", false},
		{"Show.Name/Season 01/S01E01.mkv", "Show Name", true},
		{"Show.Name/S00/S00E01.mkv", "Show Name", true},
		{"Show.Name.S01E01.mkv", "Show Name", true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			item := mediaLibraryItem{Path: fixture.name, FileName: filepath.Base(fixture.name)}
			naming := suggestMediaOrganization(item)
			if naming.Title != fixture.title || identifiedVideo(item) != fixture.identified {
				t.Fatalf("invalid show identity: %+v, identified=%v", naming, identifiedVideo(item))
			}
		})
	}
}

func TestWorkflowSingleImportRetainsSharedSourceSubtitles(t *testing.T) {
	s, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, s, library)
	stem := "Film.2026.1080p"
	for _, name := range []string{stem + ".mp4", stem + ".mkv", stem + ".en.srt"} {
		writeMediaFixture(t, s.engine.Config().DownloadDirectory, name, "unchanged contents")
	}
	var selected mediaLibraryItem
	for _, item := range discoverMedia(t, m) {
		if item.FileName == stem+".mp4" {
			selected = item
		}
	}
	plan := mediaImportPlan{Scope: "file"}
	if err := m.prepareImportUnit(selected.ID, false, &plan, false, ""); err != nil {
		t.Fatal(err)
	}
	if len(plan.Files) != 1 || len(plan.Subtitles) != 1 {
		t.Fatalf("unexpected selected file preview: %+v", plan)
	}
	if err := m.prepareImportUnit(selected.ID, false, &plan, true, plan.Token); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{stem + ".mkv", stem + ".en.srt"} {
		if data, err := os.ReadFile(filepath.Join(selected.DownloadDirectory, name)); err != nil || string(data) != "unchanged contents" {
			t.Fatalf("single import removed a sibling dependency: %s: %v", name, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(library, plan.Subtitles[0].Target)); err != nil || string(data) != "unchanged contents" {
		t.Fatal("shared subtitle was not copied to the library")
	}
	if _, err := m.delete(selected.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(selected.DownloadDirectory, stem+".en.srt")); err != nil {
		t.Fatal("stored-file deletion removed a remaining download's shared subtitle")
	}
}

func TestWorkflowBatchSharesOnlyIdenticalSourceSubtitle(t *testing.T) {
	for _, sameSource := range []bool{false, true} {
		s, m := testMediaLibrary(t)
		library := t.TempDir()
		configureMediaStorage(t, s, library)
		sources := []string{"Pack/Film.2026.1080p.mp4", "Pack/Film.2026.1080p.mkv"}
		if !sameSource {
			sources[1] = "Pack/nested/Film.2026.1080p.mkv"
		}
		for _, source := range sources {
			writeMediaFixture(t, s.engine.Config().DownloadDirectory, source, "media")
			writeMediaFixture(t, s.engine.Config().DownloadDirectory, strings.TrimSuffix(source, filepath.Ext(source))+".en.srt", source)
		}
		var selected mediaLibraryItem
		for _, item := range discoverMedia(t, m) {
			if item.FileName == "Film.2026.1080p.mp4" {
				selected = item
			}
		}
		plan := mediaImportPlan{Scope: "folder"}
		err := m.prepareImportUnit(selected.ID, true, &plan, false, "")
		if !sameSource {
			if err == nil || m.items[selected.ID].ImportRequested {
				t.Fatal("different source subtitles collided without rejection")
			}
			continue
		}
		if err != nil || len(plan.Files) != 2 || len(plan.Subtitles) != 1 {
			t.Fatalf("shared subtitle preview: %+v %v", plan, err)
		}
		if err := m.prepareImportUnit(selected.ID, true, &plan, true, plan.Token); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := m.archiveCompleted(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		for _, source := range append(sources, "Pack/Film.2026.1080p.en.srt") {
			if _, err := os.Stat(filepath.Join(selected.DownloadDirectory, source)); !os.IsNotExist(err) {
				t.Fatal("batch retained a source after every dependency moved:", source, err)
			}
		}
	}
}

func TestWorkflowLegacyTVAndMusicUseCanonicalTargets(t *testing.T) {
	s, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, s, library)
	writeExistingVideo(t, s, "Show.S00E01.1080p.mp4")
	writeMediaFixture(t, s.engine.Config().DownloadDirectory, "Song.flac", "audio")
	for _, item := range discoverMedia(t, m) {
		response := request(s, "POST", "/api/media-library/"+item.ID+"/decision", `{"decision":"kept"}`)
		if response.Code != 200 {
			t.Fatal(response.Body.String())
		}
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	for _, target := range []string{"TV/Show/Season 00/Show.S00E01.1080p.mp4", "Music/Unknown Artist/Singles/Song.flac"} {
		if _, err := os.Stat(filepath.Join(library, target)); err != nil {
			t.Fatalf("legacy request used noncanonical destination: %s %v", target, err)
		}
	}
}

func TestWorkflowCompletedCatalogItemSurvivesUnfinishedSibling(t *testing.T) {
	s, m := testMediaLibrary(t)
	completed := seedOwnedMedia(t, s, m, "completed", "Pack/main.mp4")
	completed.Catalog = movieRelease{ID: "tt123", Kind: "movie", Name: "Completed", Year: 2026}
	completed.Size = int64(len(completed.ID))
	completed.FileName = "main.mp4"
	m.items[completed.ID] = completed
	pending := seedOwnedMedia(t, s, m, "pending", "Pack/other.mp4")
	pending.ContentState = "checking"
	m.items[pending.ID] = pending
	response := request(s, "GET", "/api/acquisitions", "")
	var data struct {
		Titles []acquisitionTitleStatus `json:"titles"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &data) != nil ||
		len(data.Titles) != 1 || data.Titles[0].ItemID != completed.ID || data.Titles[0].StorageState != "staged" {
		t.Fatalf("completed catalog link hidden by unfinished sibling: %s", response.Body)
	}
}

func TestWorkflowReadinessAppliesToChosenScope(t *testing.T) {
	s, m := testMediaLibrary(t)
	configureMediaStorage(t, s, t.TempDir())
	for _, name := range []string{"Pack/Film.2026.1080p.mp4", "Pack/Other.2026.1080p.mp4"} {
		writeExistingVideo(t, s, name)
	}
	var selected mediaLibraryItem
	for _, item := range discoverMedia(t, m) {
		if item.FileName == "Film.2026.1080p.mp4" {
			selected = item
		} else {
			item.ContentState = "checking"
			m.items[item.ID] = item
		}
	}
	files := []libraryItem{
		{Path: selected.Path, Ready: true},
		{Path: "Pack/Other.2026.1080p.mp4", Ready: false},
		{Path: "Pack", Directory: true, Ready: false},
	}
	m.annotateReviews(selected.DownloadDirectory, files)
	if files[0].Review == nil || files[1].Review != nil || files[2].Review != nil {
		t.Fatal("inspection ignored individual file/folder readiness")
	}
	for _, scope := range []string{"file", "parent", "folder"} {
		plan := mediaImportPlan{Scope: scope}
		err := m.prepareImportUnit(selected.ID, scope == "folder", &plan, false, "")
		if scope == "file" && (err != nil || len(plan.Files) != 1) ||
			scope != "file" && err == nil {
			t.Fatalf("incorrect %s readiness: %v %+v", scope, err, plan)
		}
	}
}
