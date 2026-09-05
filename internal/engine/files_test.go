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
