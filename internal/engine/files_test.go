package engine

import (
	"crypto/sha1"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

func TestPieceCountsAndReadinessAcrossSharedAndEmptyFiles(t *testing.T) {
	c := testConfig(t)
	e := testEngine(t, c)
	info := metainfo.Info{Name: "boundary", PieceLength: 16384}
	for _, size := range []int{16384, 16384, 1} {
		hash := sha1.Sum(make([]byte, size))
		info.Pieces = append(info.Pieces, hash[:]...)
	}
	requireOK(t, os.MkdirAll(filepath.Join(c.DownloadDirectory, info.Name), 0750))
	for i, length := range []int{1, 0, 16382, 1, 0, 16385, 0} {
		name := fmt.Sprintf("%d.bin", i)
		info.Files = append(info.Files, metainfo.FileInfo{Length: int64(length), Path: []string{name}})
		requireOK(t, os.WriteFile(filepath.Join(c.DownloadDirectory, info.Name, name), make([]byte, min(length, 16384)), 0600))
	}
	data, err := bencode.Marshal(info)
	requireOK(t, err)
	spec, err := torrent.TorrentSpecFromMetaInfoErr(&metainfo.MetaInfo{InfoBytes: data})
	requireOK(t, err)
	requireOK(t, e.NewTorrent(spec))
	hash := spec.InfoHash.HexString()
	waitFor(t, "boundary piece verification", func() bool { return e.GetTorrents()[hash].Downloaded == 32768 })
	snapshot := e.GetTorrents()[hash]
	e.mut.Lock()
	source := e.ts[hash].t
	e.mut.Unlock()
	names := []string{"boundary", "boundary-other", "unmanaged.txt"}
	for i, f := range snapshot.Files {
		states := source.Files()[i].State()
		completed := 0
		for _, state := range states {
			if state.Complete {
				completed++
			}
		}
		if f.Chunks != len(states) || f.Completed != completed {
			t.Errorf("%s: got %d/%d pieces; want %d/%d", f.Path, f.Completed, f.Chunks, completed, len(states))
		}
		names = append(names, f.Path)
	}
	ready := e.FilesReady(names)
	for _, name := range names {
		if ready[name] != snapshotReady(e, name) {
			t.Errorf("readiness disagrees with exact snapshot for %s", name)
		}
	}
	if ready["boundary"] || ready["boundary/5.bin"] || !ready["boundary/1.bin"] || !ready["boundary/0.bin"] {
		t.Fatalf("incorrect partial/empty/shared-piece readiness: %v", ready)
	}
	info.Pieces[0] ^= 1
	data, err = bencode.Marshal(info)
	requireOK(t, err)
	other, err := torrent.TorrentSpecFromMetaInfoErr(&metainfo.MetaInfo{InfoBytes: data})
	requireOK(t, err)
	requireOK(t, e.NewTorrent(other))
	e.mut.Lock()
	otherSource := e.ts[other.InfoHash.HexString()].t
	e.mut.Unlock()
	requireOK(t, otherSource.VerifyData())
	// VerifyData waits for hash counters, not storage marking. Upstream
	// publishes completion after marking finishes outside the client lock.
	waitFor(t, "overlap completion publication", func() bool {
		for piece := range otherSource.NumPieces() {
			state := otherSource.PieceState(piece)
			if state.Hashing || state.QueuedForHash || state.Marking {
				return false
			}
		}
		return true
	})
	if otherSource.PieceState(0).Complete {
		t.Fatal("overlapping fixture unexpectedly passed its deliberately invalid hash")
	}
	if e.FilesReady([]string{"boundary/0.bin"})["boundary/0.bin"] {
		t.Fatal("completion in one torrent hid an incomplete overlapping torrent")
	}
	requireOK(t, e.DeleteTorrent(other.InfoHash.HexString()))
	requireOK(t, e.DeleteTorrent(hash))
	if !e.FilesReady([]string{"boundary"})["boundary"] {
		t.Fatal("removed torrent still blocks readiness")
	}
}

func TestReadinessWithoutMetadataOrClient(t *testing.T) {
	e := New()
	names := []string{"unmanaged.txt", "sample/first.bin"}
	if !e.FilesReady(names)[names[0]] || len(e.FilesReady(nil)) != 0 {
		t.Fatal("unconfigured readiness changed")
	}
	requireOK(t, e.Configure(testConfig(t)))
	t.Cleanup(func() { requireOK(t, e.Close()) })
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btih:0123456789012345678901234567890123456789"))
	if !e.FilesReady(names)[names[0]] {
		t.Fatal("pending metadata blocks unrelated files")
	}
	requireOK(t, e.NewTorrent(testSpec(t)))
	if e.FilesReady(names)[names[1]] {
		t.Fatal("incomplete managed file is ready")
	}
	requireOK(t, e.Close())
	if !e.FilesReady(names)[names[1]] {
		t.Fatal("closed client still blocks readiness")
	}
}

func TestIncompleteLeftoverLifecycleAndRootPath(t *testing.T) {
	c := testConfig(t)
	e := testEngine(t, c)
	info := metainfo.Info{Name: "season", PieceLength: 16384}
	ep1 := make([]byte, 16384)
	ep2 := make([]byte, 16384)
	ep2[0] = 7
	ep3 := make([]byte, 16384)
	ep3[0] = 9
	for _, buf := range [][]byte{ep1, ep2, ep3} {
		hash := sha1.Sum(buf)
		info.Pieces = append(info.Pieces, hash[:]...)
	}
	info.Files = []metainfo.FileInfo{
		{Length: 16384, Path: []string{"ep1.mkv"}},
		{Length: 16384, Path: []string{"ep2.mkv"}},
		{Length: 16384, Path: []string{"ep3.mkv"}},
	}
	requireOK(t, os.MkdirAll(filepath.Join(c.DownloadDirectory, "season"), 0750))
	requireOK(t, os.WriteFile(filepath.Join(c.DownloadDirectory, "season", "ep1.mkv"), ep1, 0600))
	// ep2 has partial/unverified bytes on disk; ep3 was never materialized on disk.
	requireOK(t, os.WriteFile(filepath.Join(c.DownloadDirectory, "season", "ep2.mkv"), make([]byte, 4096), 0600))

	data, err := bencode.Marshal(info)
	requireOK(t, err)
	spec, err := torrent.TorrentSpecFromMetaInfoErr(&metainfo.MetaInfo{InfoBytes: data})
	requireOK(t, err)
	requireOK(t, e.NewTorrent(spec))
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btih:0123456789012345678901234567890123456789"))
	hash := spec.InfoHash.HexString()
	waitFor(t, "ep1 piece verification", func() bool { return e.GetTorrents()[hash].Downloaded == 16384 })

	summaries := e.GetTorrentSummaries()
	if summaries[hash].RootPath != "season" {
		t.Fatalf("got RootPath %q; want season", summaries[hash].RootPath)
	}
	if summaries["0123456789012345678901234567890123456789"].RootPath != "" {
		t.Fatalf("expected empty RootPath for pending magnet")
	}
	// While managed by an active torrent, paths are owned by the torrent rather than unmanaged leftovers.
	query := []string{"season", "season/ep1.mkv", "season/ep2.mkv", "season/ep3.mkv", "orphan.part"}
	activeIncomplete := e.FilesIncomplete(query)
	if activeIncomplete["season"] || activeIncomplete["season/ep2.mkv"] || !activeIncomplete["orphan.part"] {
		t.Fatalf("unexpected incomplete classification while active: %v", activeIncomplete)
	}

	requireOK(t, e.DeleteTorrent(hash))
	leftover := e.FilesIncomplete(query)
	if !leftover["season"] || !leftover["season/ep2.mkv"] {
		t.Fatalf("expected season and ep2.mkv marked incomplete after keeping files: %v", leftover)
	}
	if leftover["season/ep1.mkv"] || leftover["season/ep3.mkv"] {
		t.Fatalf("completed ep1 or uncreated ep3 wrongly marked incomplete: %v", leftover)
	}

	// Persists across engine restart.
	requireOK(t, e.Close())
	restored := New()
	requireOK(t, restored.Configure(c))
	t.Cleanup(func() { _ = restored.Close() })
	afterRestart := restored.FilesIncomplete(query)
	if !afterRestart["season"] || !afterRestart["season/ep2.mkv"] || afterRestart["season/ep1.mkv"] {
		t.Fatalf("incomplete state lost across restart: %v", afterRestart)
	}

	// Removing the partial file externally self-heals the parent folder to clean.
	requireOK(t, os.Remove(filepath.Join(c.DownloadDirectory, "season", "ep2.mkv")))
	healed := restored.FilesIncomplete(query)
	if healed["season"] || healed["season/ep2.mkv"] {
		t.Fatalf("expected external partial file removal to self-heal incomplete state: %v", healed)
	}

	// PurgeTorrent does not leave incomplete markers behind.
	requireOK(t, os.WriteFile(filepath.Join(c.DownloadDirectory, "season", "ep2.mkv"), make([]byte, 2048), 0600))
	requireOK(t, restored.NewTorrent(spec))
	purgePaths, err := restored.PurgeTorrent(hash)
	requireOK(t, err)
	if len(purgePaths) != 3 || purgePaths[0] != "season/ep1.mkv" || purgePaths[1] != "season/ep2.mkv" || purgePaths[2] != "season/ep3.mkv" {
		t.Fatalf("PurgeTorrent = %v; want [season/ep1.mkv season/ep2.mkv season/ep3.mkv]", purgePaths)
	}
	if restored.FilesIncomplete(query)["season"] {
		t.Fatalf("PurgeTorrent should not mark files as kept incomplete leftovers")
	}
}

func TestClearIncompleteRemovesMatchingSubtreeAndPersists(t *testing.T) {
	cfg := testConfig(t)
	e := testEngine(t, cfg)

	e.mut.Lock()
	e.incomplete["Show/ep1.mkv"] = true
	e.incomplete["Show/ep2.mkv"] = true
	e.incomplete["Keep/movie.mkv"] = true
	requireOK(t, e.saveLocked())
	e.mut.Unlock()

	// Clearing a non-matching path is a no-op.
	requireOK(t, e.ClearIncomplete("DoesNotExist/file.mkv"))
	// Clearing a parent folder removes all incomplete descendants while preserving sibling trees.
	requireOK(t, e.ClearIncomplete("Show"))

	e.mut.Lock()
	_, ep1 := e.incomplete["Show/ep1.mkv"]
	_, ep2 := e.incomplete["Show/ep2.mkv"]
	_, keep := e.incomplete["Keep/movie.mkv"]
	e.mut.Unlock()
	if ep1 || ep2 || !keep {
		t.Fatalf("expected Show/* cleared and Keep/movie.mkv retained: ep1=%v ep2=%v keep=%v", ep1, ep2, keep)
	}

	// Reload from persisted state to confirm ClearIncomplete wrote to disk.
	requireOK(t, e.Close())
	reloaded := New()
	requireOK(t, reloaded.Configure(cfg))
	defer func() { requireOK(t, reloaded.Close()) }()
	reloaded.mut.Lock()
	defer reloaded.mut.Unlock()
	if reloaded.incomplete["Show/ep1.mkv"] || !reloaded.incomplete["Keep/movie.mkv"] {
		t.Fatalf("incomplete cleanup did not persist across reload: %+v", reloaded.incomplete)
	}
}


