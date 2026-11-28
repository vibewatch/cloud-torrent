package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLibraryNaturalNamePagination(t *testing.T) {
	s := testServer(t)
	for _, name := range []string{"Episode 10.mp4", "Episode 2.mp4", "Episode 1.mp4", "Episode 100000000000000000000.mp4"} {
		if err := os.WriteFile(filepath.Join(s.engine.Config().DownloadDirectory, name), []byte("video"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var names []string
	query := url.Values{"limit": {"1"}}
	for range 4 {
		response := request(s, "GET", "/api/library?"+query.Encode(), "")
		var page libraryPage
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Items) != 1 {
			t.Fatalf("invalid page: %d %s", response.Code, response.Body)
		}
		names = append(names, page.Items[0].Name)
		query.Set("cursor", page.NextCursor)
	}
	want := []string{"Episode 1.mp4", "Episode 2.mp4", "Episode 10.mp4", "Episode 100000000000000000000.mp4"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("natural pagination: %v", names)
	}
}

func TestLibraryPagesSortFilterAndConfinement(t *testing.T) {
	s := testServer(t)
	dir := s.engine.Config().DownloadDirectory
	for _, name := range []string{"folder", "empty"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for i, name := range []string{"z.txt", "A #1.mp4", "a.txt", "b.txt", ".private", "folder/nested.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Repeat("x", i+1)), 0600); err != nil {
			t.Fatal(err)
		}
		modified := time.Unix(1700000000+int64(i), 0)
		if err := os.Chtimes(filepath.Join(dir, name), modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	for _, order := range []string{"name", "size", "newest"} {
		t.Run(order, func(t *testing.T) {
			query := url.Values{"sort": {order}, "limit": {"2"}}
			var items []libraryItem
			for pageNumber := 0; pageNumber < 5; pageNumber++ {
				w := request(s, "GET", "/api/library?"+query.Encode(), "")
				if w.Code != 200 {
					t.Fatalf("page: %d %s", w.Code, w.Body)
				}
				var page libraryPage
				if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
					t.Fatal(err)
				}
				if page.Total != 6 || len(page.Items) > 2 {
					t.Fatalf("page bounds: %+v", page)
				}
				items = append(items, page.Items...)
				if page.NextCursor == "" {
					break
				}
				query.Set("cursor", page.NextCursor)
			}
			if len(items) != 6 || !items[0].Directory || !items[1].Directory {
				t.Fatalf("incomplete pages: %+v", items)
			}
			for i := 1; i < len(items); i++ {
				if !libraryLess(items[i-1], items[i], order) {
					t.Fatalf("unstable ordering for %s: %+v", order, items)
				}
			}
		})
	}
	w := request(s, "GET", "/api/library?q=a%20%231&sort=name", "")
	var page libraryPage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].Path != "A #1.mp4" {
		t.Fatalf("case-insensitive filter failed: %d %s", w.Code, w.Body)
	}
	w = request(s, "GET", "/api/library?path=folder", "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].Path != "folder/nested.txt" {
		t.Fatalf("nested page failed: %d %s", w.Code, w.Body)
	}
	w = request(s, "GET", "/api/library?path=empty", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("empty folder failed: %d %s", w.Code, w.Body)
	}
	for _, query := range []string{"path=../", "path=.cloud-torrent", "path=folder%2F..", "limit=0", "limit=201", "sort=unknown", "cursor=%%"} {
		if w := request(s, "GET", "/api/library?"+query, ""); w.Code != 400 {
			t.Errorf("invalid query %s returned %d", query, w.Code)
		}
	}
	if w := request(s, "POST", "/api/library", ""); w.Code != 405 {
		t.Fatal("library allowed mutation")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err == nil {
		if w := request(s, "GET", "/api/library?path=link", ""); w.Code != 404 {
			t.Fatal("symlink library exposed")
		}
	}
}

func TestLibraryCursorBelongsToQuery(t *testing.T) {
	// Produce a real cursor through the page reader instead of accepting arbitrary offsets.
	dir := t.TempDir()
	for _, name := range []string{"one", "two"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	page, err := readLibrary(context.Background(), dir, libraryQuery{Limit: 1, Sort: "name"})
	if err != nil || page.NextCursor == "" {
		t.Fatalf("no cursor: %+v %v", page, err)
	}
	for _, changed := range []string{"q=other", "path=other", "sort=size", "status=completed"} {
		r := httptest.NewRequest("GET", "/api/library?cursor="+url.QueryEscape(page.NextCursor)+"&"+changed, nil)
		if _, err := parseLibraryQuery(r); err == nil {
			t.Errorf("cursor accepted across query change: %s", changed)
		}
	}
}

func TestLibraryMissingFolderReturnsNotFound(t *testing.T) {
	s := testServer(t)
	directory := s.engine.Config().DownloadDirectory
	for _, name := range []string{"a-visible", "z-expanded/child"} {
		if err := os.MkdirAll(filepath.Join(directory, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	w := request(s, "GET", "/api/library?limit=1", "")
	var page libraryPage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil ||
		len(page.Items) != 1 || page.Items[0].Name != "a-visible" || page.NextCursor == "" {
		t.Fatalf("unexpected first parent page: %d %s", w.Code, w.Body)
	}
	for _, name := range []string{"z-expanded", "z-expanded/child"} {
		if w := request(s, "GET", "/api/library?path="+url.QueryEscape(name), ""); w.Code != 200 {
			t.Fatalf("folder omitted from parent page must still be accessible: %d %s", w.Code, w.Body)
		}
	}
	if err := os.RemoveAll(filepath.Join(directory, "z-expanded")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"z-expanded", "z-expanded/child"} {
		if w := request(s, "GET", "/api/library?path="+url.QueryEscape(name), ""); w.Code != 404 {
			t.Fatalf("removed folder must return 404: %d %s", w.Code, w.Body)
		}
	}
}

func TestLibrarySkipsUnaddressableNames(t *testing.T) {
	s := testServer(t)
	dir := s.engine.Config().DownloadDirectory
	for _, name := range []string{"a\\file", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			if name == "a\\file" {
				t.Skipf("filesystem does not support backslash filenames: %v", err)
			}
			t.Fatal(err)
		}
	}
	query := url.Values{"limit": {"1"}}
	for _, expected := range []string{"b.txt", "c.txt"} {
		w := request(s, "GET", "/api/library?"+query.Encode(), "")
		var page libraryPage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil {
			t.Fatalf("unaddressable filename broke pagination: %d %s", w.Code, w.Body)
		}
		if page.Total != 2 || len(page.Items) != 1 || page.Items[0].Name != expected {
			t.Fatalf("unaddressable filename was included: %+v", page)
		}
		query.Set("cursor", page.NextCursor)
	}
	tree, err := listFiles(dir)
	if err != nil || len(tree.Children) != 2 {
		t.Fatalf("legacy listing included unaddressable filenames: %+v %v", tree, err)
	}
}

func TestLibraryBeyondLegacyEnumerationLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("large-directory regression")
	}
	dir := t.TempDir()
	for i := 0; i < fileNumberLimit+5; i++ {
		file, err := os.Create(filepath.Join(dir, fmt.Sprintf("%05d.txt", i)))
		if err != nil {
			t.Fatal(err)
		}
		file.Close()
	}
	page, err := readLibrary(context.Background(), dir, libraryQuery{Limit: 2, Sort: "name", After: &libraryItem{Name: "09999.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != fileNumberLimit+5 || len(page.Items) != 2 || page.Items[0].Name != "10000.txt" || page.NextCursor == "" {
		t.Fatalf("files beyond old limit were lost: %+v", page)
	}
}

func TestLibraryBoundsConcurrentScans(t *testing.T) {
	s := testServer(t)
	s.libraryOnce.Do(func() { s.librarySlots = make(chan struct{}, 2) })
	s.librarySlots <- struct{}{}
	s.librarySlots <- struct{}{}
	w := request(s, "GET", "/api/library", "")
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("unbounded concurrent enumeration: %d %s", w.Code, w.Body)
	}
	<-s.librarySlots
	if w := request(s, "GET", "/api/library", ""); w.Code != 200 {
		t.Fatal("library did not recover after a scan slot was available")
	}
	<-s.librarySlots
}

func TestLibrarySnapshotSkipsFilesystemAndPreservesLegacyAPI(t *testing.T) {
	s := testServer(t)
	first := request(s, "GET", "/api/state", "")
	var legacy map[string]json.RawMessage
	if first.Code != 200 || json.Unmarshal(first.Body.Bytes(), &legacy) != nil || legacy["Downloads"] == nil {
		t.Fatal("legacy file tree removed")
	}
	second := request(s, "GET", "/api/state?files=0&torrentFiles=0", "")
	var lean map[string]json.RawMessage
	if second.Code != 200 || json.Unmarshal(second.Body.Bytes(), &lean) != nil || lean["Downloads"] != nil {
		t.Fatalf("lean state still walks downloads: %d %s", second.Code, second.Body)
	}
	if !reflect.DeepEqual(legacy["Config"], lean["Config"]) ||
		!strings.Contains(string(lean["Capabilities"]), `"Library":true`) ||
		!strings.Contains(string(lean["Capabilities"]), `"TransferFiles":true`) {
		t.Fatal("lean state lost configuration or capabilities")
	}
	if w := request(s, "GET", "/api/state?torrentFiles=all", ""); w.Code != http.StatusBadRequest {
		t.Fatal("invalid torrent file mode accepted")
	}
	if w := request(s, "GET", "/api/torrent/files?hash=missing", ""); w.Code != http.StatusNotFound {
		t.Fatal("missing torrent file request did not return 404")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := readLibrary(ctx, s.engine.Config().DownloadDirectory, libraryQuery{Limit: 2, Sort: "name"}); err == nil {
		t.Fatal("cancelled scan kept running")
	}
}

func TestLibraryStatusFilterSummaryAndTorrentPurge(t *testing.T) {
	s := testServer(t)
	dir := s.engine.Config().DownloadDirectory
	if err := os.WriteFile(filepath.Join(dir, "completed.mp4"), []byte("movie"), 0600); err != nil {
		t.Fatal(err)
	}
	data, _ := torrentFileFixture(t)
	if err := os.MkdirAll(filepath.Join(dir, "sample"), 0750); err != nil {
		t.Fatal(err)
	}
	// Write partial unverified data for sample/data.bin.
	if err := os.WriteFile(filepath.Join(dir, "sample", "data.bin"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := request(s, "POST", "/api/torrentfile?review=1", string(data)); w.Code != http.StatusOK {
		t.Fatalf("add torrent: %d %s", w.Code, w.Body)
	}
	var hash string
	for h := range s.engine.GetTorrentSummaries() {
		hash = h
	}
	// Stopping the task while keeping files records sample as an incomplete leftover.
	if w := request(s, "POST", "/api/torrent", "delete:"+hash); w.Code != http.StatusOK {
		t.Fatalf("delete torrent keeping files: %d %s", w.Code, w.Body)
	}

	w := request(s, "GET", "/api/library", "")
	var rootPage libraryPage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &rootPage) != nil {
		t.Fatalf("root library: %d %s", w.Code, w.Body)
	}
	if rootPage.Summary == nil || rootPage.Summary.Completed != 1 || rootPage.Summary.Incomplete != 1 {
		t.Fatalf("unexpected library summary: %+v", rootPage.Summary)
	}

	wInc := request(s, "GET", "/api/library?status=incomplete", "")
	var incPage libraryPage
	if wInc.Code != http.StatusOK || json.Unmarshal(wInc.Body.Bytes(), &incPage) != nil ||
		len(incPage.Items) != 1 || incPage.Items[0].Path != "sample" || !incPage.Items[0].Incomplete {
		t.Fatalf("incomplete status filter failed: %d %s", wInc.Code, wInc.Body)
	}

	wComp := request(s, "GET", "/api/library?status=completed", "")
	var compPage libraryPage
	if wComp.Code != http.StatusOK || json.Unmarshal(wComp.Body.Bytes(), &compPage) != nil ||
		len(compPage.Items) != 1 || compPage.Items[0].Path != "completed.mp4" || compPage.Items[0].Incomplete {
		t.Fatalf("completed status filter failed: %d %s", wComp.Code, wComp.Body)
	}

	// Re-add and purge:<hash> cleans up both the torrent and its partial disk folder,
	// preserves unrelated completed sibling files inside a shared folder,
	// and succeeds cleanly for a pending magnet without disk files.
	if err := os.WriteFile(filepath.Join(dir, "sample", "data.bin"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := request(s, "POST", "/api/torrentfile?review=1", string(data)); w.Code != http.StatusOK {
		t.Fatalf("re-add torrent: %d %s", w.Code, w.Body)
	}
	if w := request(s, "POST", "/api/torrent", "purge:"+hash); w.Code != http.StatusOK {
		t.Fatalf("purge torrent with disk folder: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "sample")); !os.IsNotExist(err) {
		t.Fatalf("expected empty sample folder removed by purge, got err=%v", err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "sample"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sample", "keep.mp4"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sample", "data.bin"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := request(s, "POST", "/api/torrentfile?review=1", string(data)); w.Code != http.StatusOK {
		t.Fatalf("re-add torrent in shared folder: %d %s", w.Code, w.Body)
	}
	if w := request(s, "POST", "/api/torrent", "purge:"+hash); w.Code != http.StatusOK {
		t.Fatalf("purge torrent in shared folder: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "sample", "data.bin")); !os.IsNotExist(err) {
		t.Fatalf("expected purged torrent file removed, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sample", "keep.mp4")); err != nil {
		t.Fatalf("expected unrelated sibling file preserved: %v", err)
	}
	magnetHash := "0123456789012345678901234567890123456789"
	if w := request(s, "POST", "/api/magnet", "magnet:?xt=urn:btih:"+magnetHash); w.Code != http.StatusOK {
		t.Fatalf("add magnet: %d %s", w.Code, w.Body)
	}
	if w := request(s, "POST", "/api/torrent", "purge:"+magnetHash); w.Code != http.StatusOK {
		t.Fatalf("purge pending magnet: %d %s", w.Code, w.Body)
	}
	if len(s.engine.GetTorrentSummaries()) != 0 {
		t.Fatalf("expected all torrents purged")
	}
}

func TestLibraryDirectorySizesAndSizeSorting(t *testing.T) {
	s := testServer(t)
	dir := s.engine.Config().DownloadDirectory
	if err := os.MkdirAll(filepath.Join(dir, "season-small", "subs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "season-large"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "season-small", "ep1.mkv"), make([]byte, 120), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "season-small", "subs", "ep1.srt"), make([]byte, 30), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "season-small", ".hidden"), make([]byte, 999), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "season-large", "ep1.mkv"), make([]byte, 400), 0o600); err != nil {
		t.Fatal(err)
	}
	w := request(s, "GET", "/api/library?sort=size", "")
	var page libraryPage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Items) != 2 {
		t.Fatalf("unexpected library size page: %d %s", w.Code, w.Body)
	}
	if page.Items[0].Name != "season-large" || page.Items[0].Size != 400 ||
		page.Items[1].Name != "season-small" || page.Items[1].Size != 150 {
		t.Fatalf("directory sizes or size ordering incorrect: %+v", page.Items)
	}
}


