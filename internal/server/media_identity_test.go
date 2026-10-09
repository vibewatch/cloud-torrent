package server

import (
	"bytes"
	"context"
	"crypto/sha1"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

func TestReplacedArchivedCatalogMediaGetsFreshIdentity(t *testing.T) {
	s, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, s, library)
	writeExistingVideo(t, s, "Film/feature.mp4")
	discoverMedia(t, m)
	old := discoverMedia(t, m)[0]
	old.Origin = ""
	old.Catalog = movieRelease{Kind: "movie", ID: "tt123", Name: "Original movie", Year: 2026}
	m.items[old.ID] = old
	if err := m.setDecision(old.ID, "kept"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	old = m.items[old.ID]
	writeMediaFixture(t, library, old.Path, "replaced media")
	modified := old.FileModifiedAt.Add(time.Minute)
	if err := os.Chtimes(filepath.Join(library, old.Path), modified, modified); err != nil {
		t.Fatal(err)
	}
	discoverMedia(t, m)
	items := discoverMedia(t, m)
	if len(items) != 1 || items[0].ID == old.ID || items[0].ContentState != "ready" || items[0].Decision != "undecided" {
		t.Fatalf("replacement did not receive a fresh review: %+v", items)
	}
	if items[0].Catalog.ID != "" {
		t.Fatal("replacement inherited unrelated verified metadata")
	}
	for range 20 {
		current := discoverMedia(t, m)
		if len(current) != 1 || current[0].ID != items[0].ID || current[0].ContentState != "ready" {
			t.Fatal("retired archive obscured its replacement")
		}
	}
	if response := request(s, "GET", "/api/media-library/"+old.ID+"/content", ""); response.Code != 404 {
		t.Fatal("retired identity still serves replacement:", response.Code)
	}
	if response := request(s, "GET", "/api/media-library/"+items[0].ID+"/content", ""); response.Code != 200 {
		t.Fatal("replacement is not playable:", response.Code)
	}
}

func TestAcquisitionTracksChangedPrimarySelection(t *testing.T) {
	s, m := testMediaLibrary(t)
	piece := sha1.Sum(make([]byte, 16384))
	info, err := bencode.Marshal(metainfo.Info{
		Name: "pack", PieceLength: 16384, Pieces: append(piece[:], piece[:]...),
		Files: []metainfo.FileInfo{
			{Length: 16384, Path: []string{"first.mp4"}},
			{Length: 16384, Path: []string{"second.mp4"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	meta := metainfo.MetaInfo{InfoBytes: info}
	var data bytes.Buffer
	if err := meta.Write(&data); err != nil {
		t.Fatal(err)
	}
	if response := request(s, "POST", "/api/torrentfile", data.String()); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	hash := meta.HashInfoBytes().HexString()
	m.acquisitions[hash] = mediaAcquisition{ID: hash, InfoHash: hash, DownloadDirectory: s.engine.Config().DownloadDirectory}
	if err := s.engine.StopFile(hash, "pack/second.mp4"); err != nil {
		t.Fatal(err)
	}
	m.reconcile(context.Background())
	firstID := m.acquisitions[hash].ItemID
	if m.items[firstID].Path != "pack/first.mp4" {
		t.Fatal("first selected media not associated")
	}
	if err := s.engine.StartFile(hash, "pack/second.mp4"); err != nil {
		t.Fatal(err)
	}
	if err := s.engine.StopFile(hash, "pack/first.mp4"); err != nil {
		t.Fatal(err)
	}
	m.reconcile(context.Background())
	nextID := m.acquisitions[hash].ItemID
	if nextID == firstID || m.items[nextID].Path != "pack/second.mp4" || m.items[firstID].Path != "pack/first.mp4" {
		t.Fatalf("changed selection reuses or retargets old identity: %s %s", firstID, nextID)
	}
}

func TestMissingScanRechecksFilesPublishedAfterEnumeration(t *testing.T) {
	s, m := testMediaLibrary(t)
	writeExistingVideo(t, s, "film.mp4")
	discoverMedia(t, m)
	item := discoverMedia(t, m)[0]
	if err := m.removeMissingExisting(context.Background(), item.DownloadDirectory, map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if m.items[item.ID].ContentState != "ready" {
		t.Fatal("stale enumeration marked an existing file missing")
	}
}

func TestArchivedCatalogMissingIsRemovedAndReappearanceGetsFreshReview(t *testing.T) {
	s, m := testMediaLibrary(t)
	library := t.TempDir()
	configureMediaStorage(t, s, library)
	writeExistingVideo(t, s, "film.mp4")
	discoverMedia(t, m)
	item := discoverMedia(t, m)[0]
	item.Origin, item.AcquisitionID = "", "catalog-acquisition"
	item.Catalog = movieRelease{Kind: "movie", Name: "Fixture film", Year: 2026}
	m.items[item.ID] = item
	if err := m.setDecision(item.ID, "kept"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := m.archiveCompleted(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	item = m.items[item.ID]
	original := filepath.Join(library, item.Path)
	temporary := filepath.Join(library, ".hidden-media")
	if err := os.Rename(original, temporary); err != nil {
		t.Fatal(err)
	}
	discoverMedia(t, m)
	if _, exists := m.items[item.ID]; exists {
		t.Fatal("missing archived catalog media retained its record")
	}
	if err := os.Rename(temporary, original); err != nil {
		t.Fatal(err)
	}
	items := discoverMedia(t, m)
	if len(items) != 1 || items[0].ID == item.ID || items[0].ContentState != "ready" ||
		items[0].Decision != "undecided" || items[0].Catalog.ID != "" {
		t.Fatal("returning file did not receive a fresh review")
	}
}
