package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

func titleRequest(id, kind, hash string, anotherVersion bool) string {
	data, _ := json.Marshal(map[string]any{
		"catalogId": id, "kind": kind, "source": "magnet:?xt=urn:btih:" + hash,
		"anotherVersion": anotherVersion, "review": true,
	})
	return string(data)
}

func titleStatuses(t *testing.T, s *Server) []acquisitionTitleStatus {
	t.Helper()
	response := request(s, "GET", "/api/acquisitions", "")
	if response.Code != 200 {
		t.Fatalf("statuses: %d %s", response.Code, response.Body)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("title availability must not be cached")
	}
	var data struct {
		Titles []acquisitionTitleStatus `json:"titles"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil || data.Titles == nil {
		t.Fatalf("invalid status list: %s (%v)", response.Body, err)
	}
	for _, secret := range []string{"magnet:", "source", "downloadDirectory", s.engine.Config().DownloadDirectory, "path", "posterUrl"} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatalf("bulk status leaked %q: %s", secret, response.Body)
		}
	}
	return data.Titles
}

func TestAcquisitionTitleConcurrentClientsAndRestart(t *testing.T) {
	s, _ := testMediaLibrary(t)
	s.movies = []movieRelease{{ID: "tt1234567", Kind: "movie", Name: "Verified title"}}
	const clients = 12
	var wait sync.WaitGroup
	codes := make(chan int, clients)
	for i := range clients {
		wait.Add(1)
		go func() {
			defer wait.Done()
			w := request(s, "POST", "/api/acquisitions", titleRequest("tt1234567", "movie", fmt.Sprintf("%040x", i+1), false))
			codes <- w.Code
		}()
	}
	wait.Wait()
	close(codes)
	added, blocked := 0, 0
	for code := range codes {
		switch code {
		case 200:
			added++
		case 409:
			blocked++
		default:
			t.Fatalf("unexpected status: %d", code)
		}
	}
	if added != 1 || blocked != clients-1 || len(s.engine.GetTorrentSummaries()) != 1 || len(s.mediaLibrary.acquisitions) != 1 {
		t.Fatalf("concurrent adds=%d conflicts=%d acquisitions=%d", added, blocked, len(s.mediaLibrary.acquisitions))
	}
	statuses := titleStatuses(t, s)
	if len(statuses) != 1 || statuses[0].State != "downloading" || statuses[0].ItemID != "" {
		t.Fatalf("pending metadata is not playable: %+v", statuses)
	}
	config := s.engine.Config()
	if err := s.engine.Close(); err != nil {
		t.Fatal(err)
	}
	s.engine = engine.New()
	t.Cleanup(func() { s.engine.Close() })
	if err := s.engine.Configure(config); err != nil {
		t.Fatal(err)
	}
	var err error
	s.mediaLibrary, err = newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	if got := titleStatuses(t, s); len(got) != 1 || got[0] != statuses[0] {
		t.Fatalf("restart lost title status: %+v", got)
	}
	second := strings.Repeat("f", 40)
	response := request(s, "POST", "/api/acquisitions", titleRequest("tt1234567", "movie", second, false))
	var conflict struct {
		Code     string                 `json:"code"`
		Existing acquisitionTitleStatus `json:"existing"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &conflict); err != nil || response.Code != 409 ||
		conflict.Code != "title_exists" || conflict.Existing != statuses[0] {
		t.Fatalf("conflict must identify existing content: %d %s (%v)", response.Code, response.Body, err)
	}
	for range 2 {
		response = request(s, "POST", "/api/acquisitions", titleRequest("tt1234567", "movie", second, true))
		if response.Code != 200 {
			t.Fatalf("explicit version: %d %s", response.Code, response.Body)
		}
	}
	if len(s.engine.GetTorrentSummaries()) != 2 || len(s.mediaLibrary.acquisitions) != 2 {
		t.Fatal("another version bypassed seed deduplication")
	}
}

func TestAcquisitionTitleIdentityIsMovieOrEpisodeNotName(t *testing.T) {
	s, _ := testMediaLibrary(t)
	s.movies = []movieRelease{{ID: "tt1", Kind: "movie", Name: "Same name"}, {ID: "tt2", Kind: "movie", Name: "Same name"}}
	s.series = []movieRelease{
		{ID: "tt1:1:1", Kind: "series", Name: "Same name", Season: 1, Episode: 1},
		{ID: "tt1:1:2", Kind: "series", Name: "Same name", Season: 1, Episode: 2},
	}
	for i, release := range append(s.movies, s.series...) {
		response := request(s, "POST", "/api/acquisitions", titleRequest(release.ID, release.Kind, fmt.Sprintf("%040x", i+1), false))
		if response.Code != 200 {
			t.Fatalf("independent identity %s: %d %s", release.ID, response.Code, response.Body)
		}
		response = request(s, "POST", "/api/acquisitions", titleRequest(release.ID, release.Kind, strings.Repeat("f", 40), false))
		if response.Code != 409 {
			t.Fatalf("duplicate identity %s: %d %s", release.ID, response.Code, response.Body)
		}
	}
	if len(titleStatuses(t, s)) != 4 {
		t.Fatal("identical display names were collapsed")
	}
}

func TestAcquisitionTitleAvailabilityUsesOwnedExistingFiles(t *testing.T) {
	for _, mode := range []string{"ready", "missing", "deleted", "partial", "truncated", "replaced", "symlink", "unknown-directory", "other-directory", "other-directory-missing", "unidentified", "deleting"} {
		t.Run(mode, func(t *testing.T) {
			s, m := testMediaLibrary(t)
			release := movieRelease{ID: "tt1", Kind: "movie", Name: "Movie"}
			item := seedOwnedMedia(t, s, m, "item", "private-title/Movie.mp4")
			item.Catalog, item.Size = release, 4
			item.InfoHash = strings.Repeat("a", 40)
			switch mode {
			case "missing":
				if err := os.Remove(filepath.Join(item.DownloadDirectory, item.Path)); err != nil {
					t.Fatal(err)
				}
			case "deleted", "deleting":
				item.DeleteState = mode
			case "partial":
				item.ContentState = "acquiring"
			case "truncated":
				item.Size++
			case "replaced":
				item.Origin = "library"
				item.FileModifiedAt = time.Unix(1, 0)
			case "symlink":
				name := filepath.Join(item.DownloadDirectory, item.Path)
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(t.TempDir(), "elsewhere"), name); err != nil {
					t.Fatal(err)
				}
			case "unknown-directory":
				item.DownloadDirectory = ""
			case "other-directory", "other-directory-missing":
				config := s.engine.Config()
				config.DownloadDirectory = t.TempDir()
				if err := s.reconfigure(config); err != nil {
					t.Fatal(err)
				}
				if mode == "other-directory-missing" {
					if err := os.Remove(filepath.Join(item.DownloadDirectory, item.Path)); err != nil {
						t.Fatal(err)
					}
				}
			case "unidentified":
				item.Catalog = movieRelease{Name: "Movie"}
			}
			m.items[item.ID] = item
			if err := m.saveLocked(); err != nil {
				t.Fatal(err)
			}
			reloaded, err := newMediaLibraryManager(s)
			if err != nil {
				t.Fatal(err)
			}
			// Interrupted deletion is recovered on load; exercise its live lock separately.
			if mode != "deleting" {
				s.mediaLibrary = reloaded
			}
			statuses := titleStatuses(t, s)
			want := mode == "ready" || mode == "kept" || mode == "deleting" || mode == "other-directory"
			if (len(statuses) != 0) != want {
				t.Fatalf("availability for %s: %+v", mode, statuses)
			}
			if want {
				state := "library"
				if mode == "deleting" {
					state = "deleting"
				} else if mode == "other-directory" {
					state = "other-directory"
				}
				if mode == "other-directory" {
					err := m.recordAcquisition(mediaAcquisition{ID: "same-seed", InfoHash: item.InfoHash, Catalog: release}, true, func() error {
						t.Fatal("explicit version must not overwrite another directory's seed ownership")
						return nil
					})
					if !errors.Is(err, errDownloadBusy) {
						t.Fatalf("cross-directory seed ownership: %v", err)
					}
				}
				if statuses[0].State != state || state == "library" && statuses[0].ItemID != item.ID {
					t.Fatalf("wrong destination: %+v", statuses)
				}
				for _, another := range []bool{false, true} {
					err := m.recordAcquisition(mediaAcquisition{ID: "new", InfoHash: strings.Repeat("b", 40), Catalog: release}, another, func() error { return nil })
					var duplicate *titleExistsError
					if (!another || mode == "deleting") != errors.As(err, &duplicate) {
						t.Fatalf("another=%v: %v", another, err)
					}
				}
			}
		})
	}
}

func TestAcquisitionTitleLiveVerificationAndMissingRetainedItem(t *testing.T) {
	s, m, id := testReconciledAcquisition(t)
	release := movieRelease{ID: "tt1", Kind: "movie"}
	item := m.items[id]
	item.Catalog, item.ContentState = release, "ready"
	item.CompletedAt = time.Now().UTC()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(item.DownloadDirectory, item.Path)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(item.DownloadDirectory, item.Path), bytes.Repeat([]byte{1}, int(item.Size)), 0600); err != nil {
		t.Fatal(err)
	}
	m.items[id] = item
	acquisition := m.acquisitions["acquisition"]
	acquisition.Catalog = release
	m.acquisitions["acquisition"] = acquisition
	statuses := titleStatuses(t, s)
	if len(statuses) != 1 || statuses[0].State != "downloading" || statuses[0].ItemID != "" {
		t.Fatalf("unfinished preallocated file advertised as playable: %+v", statuses)
	}
	if err := os.Remove(filepath.Join(item.DownloadDirectory, item.Path)); err != nil {
		t.Fatal(err)
	}
	if got := titleStatuses(t, s); len(got) != 0 {
		t.Fatalf("missing completed item blocked by retained transfer: %+v", got)
	}
	m.reconcile(context.Background())
	if got := titleStatuses(t, s); len(got) != 0 {
		t.Fatalf("reconciliation resurrected a missing completed title: %+v", got)
	}
}

func TestAcquisitionTitleDeletionAndFailedAddPermitRetry(t *testing.T) {
	for _, endpoint := range []string{"/api/media-library/item/delete", "/download/private?removeTorrents=1"} {
		t.Run(endpoint, func(t *testing.T) {
			s, m := testMediaLibrary(t)
			release := movieRelease{ID: "tt1", Kind: "movie"}
			s.movies = []movieRelease{release}
			item := seedOwnedMedia(t, s, m, "item", "private/movie.mp4")
			item.Catalog, item.Size = release, 4
			m.items[item.ID] = item
			response := request(s, "DELETE", endpoint, "")
			if response.Code != 204 && response.Code != 202 {
				t.Fatalf("delete: %d %s", response.Code, response.Body)
			}
			if got := titleStatuses(t, s); len(got) != 0 {
				t.Fatalf("deleted title retained: %+v", got)
			}
			if m.items[item.ID].DeleteState != "deleted" {
				t.Fatal("deletion did not retire the owned title")
			}
			acquisition := mediaAcquisition{ID: "new", InfoHash: strings.Repeat("b", 40), Catalog: release}
			failed := errors.New("engine add failed")
			if err := m.recordAcquisition(acquisition, false, func() error { return failed }); !errors.Is(err, failed) {
				t.Fatalf("add failure: %v", err)
			}
			reloaded, err := newMediaLibraryManager(s)
			if err != nil {
				t.Fatal(err)
			}
			if _, exists := reloaded.acquisitions["new"]; exists {
				t.Fatal("failed add left a reservation")
			}
			response = request(s, "POST", "/api/acquisitions", titleRequest(release.ID, release.Kind, acquisition.InfoHash, false))
			if response.Code != 200 {
				t.Fatalf("redownload: %d %s", response.Code, response.Body)
			}
		})
	}
}

func TestAcquisitionTitleMissingOwnershipCanBeReacquiredWithoutTouchingOtherFiles(t *testing.T) {
	s, m := testMediaLibrary(t)
	release := movieRelease{ID: "tt1", Kind: "movie"}
	s.movies = []movieRelease{release}
	item := seedOwnedMedia(t, s, m, "item", "private/movie.mp4")
	item.Catalog, item.Size, item.InfoHash = release, 4, strings.Repeat("a", 40)
	m.items[item.ID] = item
	if err := os.Remove(filepath.Join(item.DownloadDirectory, item.Path)); err != nil {
		t.Fatal(err)
	}
	sibling := filepath.Join(item.DownloadDirectory, "private/keep.txt")
	if err := os.WriteFile(sibling, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	config := s.engine.Config()
	config.DownloadDirectory = t.TempDir()
	if err := s.reconfigure(config); err != nil {
		t.Fatal(err)
	}
	response := request(s, "POST", "/api/acquisitions", titleRequest(release.ID, release.Kind, item.InfoHash, false))
	if response.Code != 200 {
		t.Fatalf("missing owned file blocked reacquisition: %d %s", response.Code, response.Body)
	}
	if _, exists := m.items[item.ID]; exists {
		t.Fatal("missing old ownership was reused in the new directory")
	}
	if data, err := os.ReadFile(sibling); err != nil || string(data) != "keep" {
		t.Fatalf("unrelated old-directory content changed: %q (%v)", data, err)
	}
	reloaded, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	s.mediaLibrary = reloaded
	statuses := titleStatuses(t, s)
	if len(statuses) != 1 || statuses[0].State != "downloading" {
		t.Fatalf("reacquisition was not persisted: %+v", statuses)
	}
}

func TestAcquisitionAnotherVersionStrictBoolean(t *testing.T) {
	s, _ := testMediaLibrary(t)
	s.movies = []movieRelease{{ID: "tt1", Kind: "movie"}}
	for _, value := range []string{`null`, `"true"`, `1`, `{}`, `[]`} {
		body := `{"catalogId":"tt1","kind":"movie","source":"magnet:?xt=urn:btih:` + strings.Repeat("a", 40) + `","anotherVersion":` + value + `}`
		if response := request(s, "POST", "/api/acquisitions", body); response.Code != 400 {
			t.Fatalf("accepted non-boolean %s: %d", value, response.Code)
		}
	}
	for _, body := range []string{`{"anotherVersions":true}`, `{"anotherVersion":false} {}`} {
		if response := request(s, "POST", "/api/acquisitions", body); response.Code != 400 {
			t.Fatalf("accepted invalid body %s: %d", body, response.Code)
		}
	}
	s.mediaLibrary = nil
	if response := request(s, "GET", "/api/acquisitions", ""); response.Code != 503 {
		t.Fatalf("unavailable manager: %d", response.Code)
	}
}

func TestAcquisitionTitleStatusesBridgeDoubanAndIMDbMovies(t *testing.T) {
	s, _ := testMediaLibrary(t)
	dir := s.engine.Config().DownloadDirectory
	writeFile := func(rel string) (string, os.FileInfo) {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("video-data"), 0o644); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		return rel, info
	}

	p1, i1 := writeFile("Movies/欢迎来龙餐馆.2026.mkv")
	p2, i2 := writeFile("Movies/Kung.Fu.Soccer.2026.mkv")
	p3, i3 := writeFile("Movies/The.Odyssey.2026.mkv")

	s.movies = []movieRelease{
		{ID: "tt34386754", Kind: "movie", Name: "Once Upon a Time in the Middle East", Year: 2026},
		{ID: "db36452545", Kind: "movie", Name: "功夫女足", Year: 2026},
		{ID: "tt41605854", Kind: "movie", Name: "The Odyssey", Year: 2026},
		{ID: "db99999999", Kind: "movie", Name: "欢迎来龙餐馆", Year: 2019}, // year mismatch -> must not match
	}
	s.chineseMetadata = &chineseMetadataCache{
		entries: map[string]chineseMetadataEntry{
			"tt34386754": {Metadata: localizedMetadata{Name: "欢迎来龙餐馆"}},
			"tt36103784": {Metadata: localizedMetadata{Name: "功夫女足"}},
		},
	}

	s.mediaLibrary.mu.Lock()
	s.mediaLibrary.items["item-db"] = mediaLibraryItem{
		ID:                "item-db",
		Path:              p1,
		DownloadDirectory: dir,
		Origin:            "library",
		DeleteState:       "active",
		ContentState:      "ready",
		Size:              i1.Size(),
		FileModifiedAt:    i1.ModTime(),
		LibraryTitle:      "欢迎来龙餐馆",
		Catalog:           movieRelease{ID: "db35811064", Kind: "movie", Name: "欢迎来龙餐馆", Year: 2026},
	}
	s.mediaLibrary.items["item-tt"] = mediaLibraryItem{
		ID:                "item-tt",
		Path:              p2,
		DownloadDirectory: dir,
		Origin:            "library",
		DeleteState:       "active",
		ContentState:      "ready",
		Size:              i2.Size(),
		FileModifiedAt:    i2.ModTime(),
		LibraryTitle:      "Kung Fu Soccer",
		Catalog:           movieRelease{ID: "tt36103784", Kind: "movie", Name: "Kung Fu Soccer", Year: 2026},
	}
	s.mediaLibrary.items["item-odyssey"] = mediaLibraryItem{
		ID:                "item-odyssey",
		Path:              p3,
		DownloadDirectory: dir,
		Origin:            "library",
		DeleteState:       "active",
		ContentState:      "ready",
		Size:              i3.Size(),
		FileModifiedAt:    i3.ModTime(),
		LibraryTitle:      "The Odyssey",
		Catalog:           movieRelease{ID: "tt33764258", Kind: "movie", Name: "The Odyssey", Year: 2026},
	}
	s.mediaLibrary.mu.Unlock()

	byID := make(map[string]acquisitionTitleStatus)
	for _, st := range titleStatuses(t, s) {
		byID[st.CatalogID] = st
	}
	if st, ok := byID["tt34386754"]; !ok || st.State != "library" || st.ItemID != "item-db" {
		t.Fatalf("expected Douban library movie to bridge to IMDb tt34386754, got %+v", byID)
	}
	if st, ok := byID["db36452545"]; !ok || st.State != "library" || st.ItemID != "item-tt" {
		t.Fatalf("expected IMDb library movie to bridge to Douban db36452545, got %+v", byID)
	}
	if _, ok := byID["tt41605854"]; ok {
		t.Fatalf("distinct IMDb movie tt41605854 must not be conflated with tt33764258: %+v", byID["tt41605854"])
	}
	if _, ok := byID["db99999999"]; ok {
		t.Fatalf("mismatched-year movie db99999999 must not be bridged: %+v", byID["db99999999"])
	}

	// Filtered single-title lookup (used by POST /api/acquisitions duplicate check) must also see the bridge.
	s.mediaLibrary.mu.Lock()
	filtered, err := s.mediaLibrary.titleStatusesLocked("movie:tt34386754")
	s.mediaLibrary.mu.Unlock()
	if err != nil || len(filtered) != 1 || filtered[0].CatalogID != "tt34386754" || filtered[0].ItemID != "item-db" {
		t.Fatalf("expected filtered bridge for movie:tt34386754, got %+v err=%v", filtered, err)
	}
}

func TestAcquisitionTitleStatusesBridgeDoubanAndIMDbSeries(t *testing.T) {
	s, _ := testMediaLibrary(t)
	dir := s.engine.Config().DownloadDirectory
	writeFile := func(rel string) (string, os.FileInfo) {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("video"), 0o644); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		return rel, info
	}
	p1, i1 := writeFile("TV/Lanxiang.S01E03.mkv")
	p2, i2 := writeFile("TV/Other.S01E03.mkv")

	s.series = []movieRelease{
		{ID: "tt32500958:1:3", Kind: "series", Name: "The Heir", Year: 2026, Season: 1, Episode: 3},
		{ID: "tt32500958:1:4", Kind: "series", Name: "The Heir", Year: 2026, Season: 1, Episode: 4},
		{ID: "tt99999902:1:3", Kind: "series", Name: "Twin Show", Year: 2026, Season: 1, Episode: 3},
	}
	s.chineseMetadata = &chineseMetadataCache{
		entries: map[string]chineseMetadataEntry{
			"tt32500958": {Metadata: localizedMetadata{Name: "兰香如故"}},
		},
	}

	s.mediaLibrary.mu.Lock()
	s.mediaLibrary.items["ep-db"] = mediaLibraryItem{
		ID:                "ep-db",
		Path:              p1,
		DownloadDirectory: dir,
		Origin:            "library",
		DeleteState:       "active",
		ContentState:      "ready",
		Size:              i1.Size(),
		FileModifiedAt:    i1.ModTime(),
		LibraryTitle:      "兰香如故",
		Catalog:           movieRelease{ID: "db36449295:1:3", Kind: "series", Name: "兰香如故", Year: 2026, Season: 1, Episode: 3},
	}
	s.mediaLibrary.items["ep-tt"] = mediaLibraryItem{
		ID:                "ep-tt",
		Path:              p2,
		DownloadDirectory: dir,
		Origin:            "library",
		DeleteState:       "active",
		ContentState:      "ready",
		Size:              i2.Size(),
		FileModifiedAt:    i2.ModTime(),
		LibraryTitle:      "Twin Show",
		Catalog:           movieRelease{ID: "tt99999901:1:3", Kind: "series", Name: "Twin Show", Year: 2026, Season: 1, Episode: 3},
	}
	s.mediaLibrary.mu.Unlock()

	byID := make(map[string]acquisitionTitleStatus)
	for _, st := range titleStatuses(t, s) {
		byID[st.CatalogID] = st
	}
	if st, ok := byID["tt32500958:1:3"]; !ok || st.State != "library" || st.ItemID != "ep-db" {
		t.Fatalf("expected Douban episode db36449295:1:3 to bridge to IMDb tt32500958:1:3, got %+v", byID)
	}
	if _, ok := byID["tt32500958:1:4"]; ok {
		t.Fatalf("different episode tt32500958:1:4 must not be bridged from S01E03: %+v", byID["tt32500958:1:4"])
	}
	if _, ok := byID["tt99999902:1:3"]; ok {
		t.Fatalf("distinct IMDb series tt99999902 must not be conflated with tt99999901: %+v", byID["tt99999902:1:3"])
	}

	s.mediaLibrary.mu.Lock()
	filtered, err := s.mediaLibrary.titleStatusesLocked("series:tt32500958:1:3")
	s.mediaLibrary.mu.Unlock()
	if err != nil || len(filtered) != 1 || filtered[0].CatalogID != "tt32500958:1:3" || filtered[0].ItemID != "ep-db" {
		t.Fatalf("expected filtered bridge for series:tt32500958:1:3, got %+v err=%v", filtered, err)
	}
}


