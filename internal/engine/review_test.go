package engine

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anacrolix/torrent"
)

func TestReviewRejectsMismatchedPeerMetadata(t *testing.T) {
	e := testEngine(t, testConfig(t))
	hash := strings.Repeat("a", 40)
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btih:"+hash))
	e.mut.Lock()
	source := e.ts[hash].t
	e.mut.Unlock()
	if err := source.SetInfoBytes(testSpec(t).InfoBytes); err == nil {
		t.Fatal("metadata unrelated to the requested magnet was accepted")
	}
	if source.Info() != nil {
		t.Fatal("rejected metadata initialized the torrent")
	}
}

func TestReviewRejectsWrongMetadataFormat(t *testing.T) {
	v1 := testSpec(t)
	v2, _ := testV2Spec(t, false)
	v1SHA256 := sha256.Sum256(v1.InfoBytes)
	v2SHA1 := sha1.Sum(v2.InfoBytes)
	for _, tc := range []struct {
		name, magnet string
		metadata     []byte
	}{
		{"v2-with-v1-metadata", "magnet:?xt=urn:btmh:1220" + hex.EncodeToString(v1SHA256[:]), v1.InfoBytes},
		{"hybrid-with-v1-metadata", "magnet:?xt=urn:btih:" + v1.InfoHash.HexString() + "&xt=urn:btmh:1220" + hex.EncodeToString(v1SHA256[:]), v1.InfoBytes},
		{"v1-with-v2-metadata", "magnet:?xt=urn:btih:" + hex.EncodeToString(v2SHA1[:]), v2.InfoBytes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := testEngine(t, testConfig(t))
			requireOK(t, e.NewMagnet(tc.magnet))
			e.mut.Lock()
			var source *torrent.Torrent
			for _, entry := range e.ts {
				source = entry.t
			}
			e.mut.Unlock()
			if err := source.SetInfoBytes(tc.metadata); err == nil {
				t.Fatal("metadata with the wrong torrent format was accepted")
			}
			if source.Info() != nil {
				t.Fatal("invalid metadata initialized the torrent")
			}
		})
	}
}

func TestReviewHybridPendingAliasesSurviveRestart(t *testing.T) {
	config := testConfig(t)
	e := testEngine(t, config)
	spec, _ := testV2Spec(t, true)
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btih:"+spec.InfoHash.HexString()))
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btmh:1220"+spec.InfoHashV2.Value.HexString()))
	requireOK(t, e.NewTorrent(spec))
	for _, hash := range specInfoHashes(spec) {
		requireOK(t, e.StartTorrent(hash))
		requireOK(t, e.StopTorrent(hash))
	}
	requireOK(t, e.Close())
	records, err := loadState(e.cacheDir, e.config.DownloadDirectory)
	requireOK(t, err)
	requireOK(t, validateRecords(records))
	restored := testEngine(t, config)
	if len(restored.GetTorrents()) != 1 {
		t.Fatal("separate hybrid aliases were not consolidated")
	}
}

func TestReviewPeerMetadataCheckpointBeforeWatcher(t *testing.T) {
	config := testConfig(t)
	e := testEngine(t, config)
	spec, _ := testV2Spec(t, true)
	v1, v2 := spec.InfoHash.HexString(), spec.InfoHashV2.Value.HexString()
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btih:"+v1))
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btmh:1220"+v2))
	e.mut.Lock()
	first, second := e.ts[v1], e.ts[v2]
	first.uploadedBase, second.uploadedBase = 11, 17
	err := first.t.MergeSpec(spec)
	if err == nil {
		err = second.t.MergeSpec(spec)
	}
	if err == nil {
		err = e.saveLocked()
	}
	e.mut.Unlock()
	requireOK(t, err)
	requireOK(t, e.Close())
	restored := testEngine(t, config)
	snapshot := restored.GetTorrents()
	if len(snapshot) != 1 {
		t.Fatal("late metadata checkpoint did not consolidate aliases")
	}
	for _, entry := range snapshot {
		if entry.Uploaded != 28 {
			t.Fatalf("merged upload total = %d, want 28", entry.Uploaded)
		}
	}
	requireOK(t, restored.StartFile(v1, "v2-sample/first.bin"))
	requireOK(t, restored.StopFile(v2, "v2-sample/first.bin"))
}

func TestReviewPausedAliasDoesNotExpandActiveSelection(t *testing.T) {
	e := testEngine(t, testConfig(t))
	spec, _ := testV2Spec(t, true)
	v1, v2 := spec.InfoHash.HexString(), spec.InfoHashV2.Value.HexString()
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btih:"+v1))
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btmh:1220"+v2))
	e.mut.Lock()
	active := e.ts[v1]
	active.Started, active.allFiles = true, false
	active.selected["v2-sample/second.bin"] = true
	err := active.t.MergeSpec(spec)
	if err == nil {
		err = e.mergeAliasesLocked(active)
	}
	e.mut.Unlock()
	requireOK(t, err)
	snapshot := e.GetTorrents()[v1]
	if snapshot == nil || !snapshot.Started || snapshot.Files[0].Started || !snapshot.Files[1].Started {
		t.Fatalf("paused duplicate changed the active selection: %+v", snapshot)
	}
}

func TestReviewRejectsConflictingV2ShortHashes(t *testing.T) {
	e := testEngine(t, testConfig(t))
	prefix := strings.Repeat("1", 40)
	first := prefix + strings.Repeat("a", 24)
	second := prefix + strings.Repeat("b", 24)
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btmh:1220"+first))
	if err := e.NewMagnet("magnet:?xt=urn:btmh:1220" + second); err == nil {
		t.Fatal("a different full v2 hash was accepted as a duplicate")
	}
}

func TestReviewRejectsSpecMetadataIdentityMismatch(t *testing.T) {
	e := testEngine(t, testConfig(t))
	spec := testSpec(t)
	original := spec.InfoHash
	spec.InfoHash[0] ^= 1
	if err := e.NewTorrent(spec); err == nil {
		t.Fatal("mismatched metadata was accepted")
	}
	spec.InfoHash = original
	requireOK(t, e.NewTorrent(spec))
}

func TestReviewInvalidV2LayersDoNotDamageExistingMagnet(t *testing.T) {
	e := testEngine(t, testConfig(t))
	spec, _ := testV2Spec(t, false)
	hash := spec.InfoHashV2.Value.HexString()
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btmh:1220"+hash))
	broken := *spec
	broken.PieceLayers = map[string]string{"invalid": "invalid"}
	for root := range spec.PieceLayers {
		broken.PieceLayers[root] = "invalid"
	}
	if err := e.NewTorrent(&broken); err == nil {
		t.Fatal("invalid v2 piece layers were accepted")
	}
	requireOK(t, e.NewTorrent(spec))
	requireOK(t, e.StartTorrent(hash))
	if e.GetTorrents()[hash].Files[0].f != nil {
		t.Fatal("snapshot leaked live file")
	}
}

func TestReviewAliasMergeCheckpointFailurePreservesHandles(t *testing.T) {
	e := testEngine(t, testConfig(t))
	spec, _ := testV2Spec(t, true)
	v1, v2 := spec.InfoHash.HexString(), spec.InfoHashV2.Value.HexString()
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btih:"+v1))
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btmh:1220"+v2))
	e.mut.Lock()
	e.ts[v1].uploadedBase, e.ts[v2].uploadedBase = 11, 17
	e.mut.Unlock()
	statePath := filepath.Join(e.cacheDir, "state.json")
	backup := filepath.Join(e.cacheDir, "state-backup.json")
	requireOK(t, os.Rename(statePath, backup))
	requireOK(t, os.Mkdir(statePath, 0750))
	if err := e.NewTorrent(spec); err == nil {
		t.Fatal("failed alias checkpoint was reported successful")
	}
	e.mut.Lock()
	managed, underlying := len(e.ts), len(e.client.Torrents())
	e.mut.Unlock()
	if managed != 2 || underlying != 2 {
		t.Fatalf("failed checkpoint released handles: managed=%d underlying=%d", managed, underlying)
	}
	requireOK(t, os.Rename(statePath, filepath.Join(e.cacheDir, "blocked-state-directory")))
	requireOK(t, os.Rename(backup, statePath))
	requireOK(t, e.NewTorrent(spec))
	requireOK(t, e.StartTorrent(v2))
	for _, entry := range e.GetTorrents() {
		if entry.Uploaded != 28 || entry.Error != "" {
			t.Fatalf("retry lost state or counted uploads twice: %+v", entry)
		}
	}
}

func TestReviewHybridAliasesTransfer(t *testing.T) {
	spec, files := testV2Spec(t, true)
	seedConfig := testConfig(t)
	seedConfig.AutoStart, seedConfig.EnableUpload, seedConfig.EnableSeeding = true, true, true
	requireOK(t, os.Mkdir(filepath.Join(seedConfig.DownloadDirectory, "v2-sample"), 0750))
	for name, data := range files {
		requireOK(t, os.WriteFile(filepath.Join(seedConfig.DownloadDirectory, "v2-sample", name), data, 0600))
	}
	seed := testEngine(t, seedConfig)
	requireOK(t, seed.NewTorrent(spec))
	v1, v2 := spec.InfoHash.HexString(), spec.InfoHashV2.Value.HexString()
	waitFor(t, "verified hybrid seed", func() bool { return seed.GetTorrents()[v1].Status == "seeding" })
	config := testConfig(t)
	config.AutoStart = true
	download := testEngine(t, config)
	requireOK(t, download.NewMagnet("magnet:?xt=urn:btih:"+v1))
	requireOK(t, download.NewMagnet("magnet:?xt=urn:btmh:1220"+v2))
	peer := torrent.PeerInfo{Addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: seedConfig.IncomingPort}}
	download.mut.Lock()
	first, second := download.ts[v1].t, download.ts[v2].t
	download.mut.Unlock()
	first.AddPeers([]torrent.PeerInfo{peer})
	second.AddPeers([]torrent.PeerInfo{peer})
	waitFor(t, "consolidated hybrid transfer", func() bool {
		snapshot := download.GetTorrents()
		if len(snapshot) != 1 {
			return false
		}
		for _, entry := range snapshot {
			return entry.Status == "complete"
		}
		return false
	})
	for name, expected := range files {
		actual, err := os.ReadFile(filepath.Join(config.DownloadDirectory, "v2-sample", name))
		requireOK(t, err)
		if !bytes.Equal(actual, expected) {
			t.Fatalf("merged torrent downloaded incorrect contents for %s", name)
		}
	}
	requireOK(t, download.Close())
	restored := testEngine(t, config)
	requireOK(t, restored.StopTorrent(v1))
	requireOK(t, restored.StartTorrent(v2))
}
