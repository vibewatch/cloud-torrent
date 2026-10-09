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

func TestGroupedMediaListsWholeFoldersAndStandaloneFiles(t *testing.T) {
	s, m := testMediaLibrary(t)
	for _, name := range []string{"Bundle/one.mp4", "Bundle/extras/two.flac", "Other/three.mp4", "standalone.mp4"} {
		writeExistingVideo(t, s, name)
	}
	discoverMedia(t, m)
	members := m.listGrouped("all", "")
	if len(members) != 4 {
		t.Fatalf("missing members: %+v", members)
	}
	var folder, standalone mediaLibraryItem
	for _, member := range members {
		if member.FileName == "one.mp4" {
			folder = member
		}
		if member.FileName == "standalone.mp4" {
			standalone = member
		}
	}
	if !folder.GroupFolder || folder.GroupName != "Bundle" || folder.GroupID == "" ||
		standalone.GroupFolder || standalone.GroupID == folder.GroupID {
		t.Fatalf("incorrect unit metadata: folder=%+v standalone=%+v", folder, standalone)
	}
	for _, member := range members {
		if member.FileName == "two.flac" && member.GroupMemberName != "extras/two.flac" {
			t.Fatal("nested member label lost its subfolder")
		}
	}
	item := m.items[folder.ID]
	item.Decision = "kept"
	m.items[item.ID] = item
	for _, decision := range []string{"pending", "kept", "all"} {
		items := m.listGrouped(decision, "Bundle")
		if len(items) != 2 || items[0].GroupID != folder.GroupID || items[1].GroupID != folder.GroupID {
			t.Fatalf("%s split a folder into decisions: %+v", decision, items)
		}
	}
	if items := m.listGrouped("kept", "two"); len(items) != 2 {
		t.Fatalf("query and decision did not match at folder level: %+v", items)
	}
	response := request(s, "GET", "/api/media-library?grouped=1&decision=pending&q=two", "")
	var payload struct {
		Items []mediaLibraryItem `json:"items"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &payload) != nil || len(payload.Items) != 2 {
		t.Fatalf("member search did not retain the folder: %s", response.Body)
	}
	if strings.Contains(response.Body.String(), s.engine.Config().DownloadDirectory) {
		t.Fatal("group metadata leaked a storage root")
	}
	item.ContentState = "acquiring"
	m.items[item.ID] = item
	if items := m.listGrouped("all", "Bundle"); len(items) != 1 || items[0].FileName != "two.flac" {
		t.Fatalf("completed sibling must remain visible without exposing unfinished media: %+v", items)
	}
	files := []libraryItem{{Path: "Bundle/extras/two.flac", Ready: true}, {Path: "standalone.mp4", Ready: true}}
	m.annotateReviews(s.engine.Config().DownloadDirectory, files)
	if files[0].Review == nil || files[1].Review == nil {
		t.Fatal("unfinished siblings blocked completed-file inspection")
	}
}

func TestGroupedKeepImportsWholeRootAndPreservesNonMedia(t *testing.T) {
	s, m := testMediaLibrary(t)
	download, library := s.engine.Config().DownloadDirectory, t.TempDir()
	configureMediaStorage(t, s, library)
	for name, content := range map[string]string{
		"Bundle/main.mp4": "main", "Bundle/extras/two.flac": "audio",
		"Bundle/main.en.srt": "subtitle", "Bundle/note.txt": "document", "Other/other.mp4": "other",
	} {
		writeMediaFixture(t, download, name, content)
	}
	discoverMedia(t, m)
	identifyImportFixtures(m, m.listGrouped("all", "")...)
	var selected mediaLibraryItem
	for _, item := range m.listGrouped("all", "") {
		if item.FileName == "main.mp4" {
			selected = item
		}
	}
	response := request(s, "POST", "/api/media-library/"+selected.ID+"/decision?scope=group", `{"decision":"kept"}`)
	if response.Code != 200 {
		t.Fatalf("folder Keep: %s", response.Body)
	}
	for _, item := range m.items {
		if item.ID == selected.ID &&
			(!item.ImportRequested || item.Archive.Group != "Bundle" || item.Decision != "kept") {
			t.Fatalf("folder member not reserved together: %+v", item)
		}
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"Movies/Fixture main (2026)/Fixture.main.2026.mp4", "Movies/Fixture main (2026)/Fixture.main.2026.en.srt"} {
		if _, err := os.Stat(filepath.Join(library, name)); err != nil {
			t.Fatal("legacy folder request bypassed canonical naming:", err)
		}
	}
	for _, name := range []string{"Bundle/main.mp4", "Bundle/main.en.srt"} {
		if _, err := os.Stat(filepath.Join(download, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("media source not moved:", err)
		}
	}
	for _, name := range []string{"Bundle/extras/two.flac", "Bundle/note.txt", "Other/other.mp4"} {
		if _, err := os.Stat(filepath.Join(download, name)); err != nil {
			t.Fatal("unrelated file moved:", err)
		}
	}
}

func TestGroupedDeleteDistinguishesMemberFolderAndStandalone(t *testing.T) {
	s, m := testMediaLibrary(t)
	download := s.engine.Config().DownloadDirectory
	for _, name := range []string{"Bundle/one.mp4", "Bundle/extras/two.mp4", "Other/other.mp4", "standalone.mp4"} {
		writeExistingVideo(t, s, name)
	}
	writeMediaFixture(t, download, "Bundle/note.txt", "document")
	discoverMedia(t, m)
	ids := make(map[string]string)
	for _, item := range m.items {
		ids[item.FileName] = item.ID
		if mediaUnitPath(item) == "Bundle" {
			item.DeletePath, item.Decision = "Bundle", "kept"
			m.items[item.ID] = item
		}
	}
	member := request(s, "DELETE", "/api/media-library/"+ids["one.mp4"]+"/delete?scope=file", "")
	if member.Code != 204 && member.Code != 202 {
		t.Fatalf("member delete: %d %s", member.Code, member.Body)
	}
	if _, err := os.Stat(filepath.Join(download, "Bundle/one.mp4")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("member was not deleted")
	}
	for _, name := range []string{"Bundle/extras/two.mp4", "Bundle/note.txt", "standalone.mp4"} {
		if _, err := os.Stat(filepath.Join(download, name)); err != nil {
			t.Fatal("member deletion affected sibling:", err)
		}
	}
	folder := request(s, "DELETE", "/api/media-library/"+ids["two.mp4"]+"/delete?scope=group", "")
	if folder.Code != 204 && folder.Code != 202 {
		t.Fatalf("folder delete: %d %s", folder.Code, folder.Body)
	}
	if _, err := os.Stat(filepath.Join(download, "Bundle")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("whole folder including documents was not deleted")
	}
	single := request(s, "DELETE", "/api/media-library/"+ids["standalone.mp4"]+"/delete?scope=file", "")
	if single.Code != 204 && single.Code != 202 {
		t.Fatalf("standalone delete: %s", single.Body)
	}
	if _, err := os.Stat(filepath.Join(download, "Other/other.mp4")); err != nil {
		t.Fatal("another download folder was affected:", err)
	}
}

func TestGroupedDecisionsPersistAllMembersAndRollbackFailures(t *testing.T) {
	s, m := testMediaLibrary(t)
	for _, name := range []string{"Bundle/one.mp4", "Bundle/two.mp4"} {
		writeExistingVideo(t, s, name)
	}
	items := discoverMedia(t, m)
	if err := m.setGroupDecision(items[0].ID, "kept"); err != nil {
		t.Fatal(err)
	}
	for _, member := range m.items {
		if member.Decision != "kept" || member.ImportRequested {
			t.Fatal("legacy group decision moved files or split decisions")
		}
	}
	m.path = t.TempDir()
	if err := m.setGroupDecision(items[0].ID, "undecided"); err == nil {
		t.Fatal("failed persistence returned success")
	}
	for _, member := range m.items {
		if member.Decision != "kept" {
			t.Fatal("failed group decision was not rolled back")
		}
	}
}

func TestGroupedKeepRejectsMissingMemberAndOldNestedReservation(t *testing.T) {
	s, m := testMediaLibrary(t)
	configureMediaStorage(t, s, t.TempDir())
	for _, name := range []string{"Bundle/main.mp4", "Bundle/Related/extra.mp4"} {
		writeExistingVideo(t, s, name)
	}
	items := discoverMedia(t, m)
	identifyImportFixtures(m, items...)
	var main, extra mediaLibraryItem
	for _, item := range items {
		if item.FileName == "main.mp4" {
			main = item
		} else {
			extra = m.items[item.ID]
		}
	}
	extra.ContentState = "missing"
	m.items[extra.ID] = extra
	if err := m.setGroupDecision(main.ID, "kept"); err == nil || m.items[main.ID].ImportRequested {
		t.Fatal("missing group member was silently omitted")
	}
	extra.ContentState = "ready"
	m.items[extra.ID] = extra
	if err := m.requestImport(extra.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.setGroupDecision(extra.ID, "kept"); !errors.Is(err, errDownloadBusy) {
		t.Fatalf("old nested reservation reported whole-folder success: %v", err)
	}
}

func TestGroupedIdentitiesAndDeletionStayWithinStorageLocation(t *testing.T) {
	s, m := testMediaLibrary(t)
	download, first, second := s.engine.Config().DownloadDirectory, t.TempDir(), t.TempDir()
	configureMediaStorage(t, s, first, second)
	for _, root := range []string{download, first, second} {
		writeMediaFixture(t, root, "Bundle/video.mp4", "video")
	}
	discoverMedia(t, m)
	items := m.listGrouped("all", "Bundle")
	if len(items) != 3 {
		t.Fatalf("same-named folders disappeared: %+v", items)
	}
	ids := make(map[string]bool)
	var source mediaLibraryItem
	for _, item := range items {
		ids[item.GroupID] = true
		if item.DownloadDirectory == download {
			source = item
		}
	}
	if len(ids) != 3 {
		t.Fatal("same-named folders in different locations merged")
	}
	response := request(s, "DELETE", "/api/media-library/"+source.ID+"/delete?scope=group", "")
	if response.Code != 204 && response.Code != 202 {
		t.Fatalf("folder deletion failed: %s", response.Body)
	}
	for _, root := range []string{first, second} {
		if _, err := os.Stat(filepath.Join(root, "Bundle/video.mp4")); err != nil {
			t.Fatal("group deletion escaped its storage location:", err)
		}
	}
}
