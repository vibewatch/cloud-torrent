package engine

import (
	"encoding/json"
	"math"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"golang.org/x/time/rate"
)

func TestTransferLimits(t *testing.T) {
	c := testConfig(t)
	var legacy Config
	requireOK(t, json.Unmarshal([]byte(`{"IncomingPort":50007,"DownloadDirectory":"downloads"}`), &legacy))
	requireOK(t, legacy.Validate())
	for _, limiter := range []*rate.Limiter{legacy.clientConfig().DownloadRateLimiter, legacy.clientConfig().UploadRateLimiter} {
		if limiter == nil || limiter.Limit() != rate.Inf {
			t.Fatal("legacy configuration is not unlimited")
		}
	}
	for _, limit := range []int64{-1, 1<<40 + 1, math.MaxInt64} {
		bad := c
		bad.DownloadRateLimit = limit
		if bad.Validate() == nil {
			t.Fatalf("unsafe download limit accepted: %d", limit)
		}
		for _, change := range []func(*Config){
			func(c *Config) { c.MaxActiveDownloads = -1 },
			func(c *Config) { c.MaxActiveDownloads = 10001 },
			func(c *Config) { c.CompletedRetentionHours = -1 },
			func(c *Config) { c.CompletedRetentionHours = 87601 },
		} {
			bad := c
			change(&bad)
			if bad.Validate() == nil {
				t.Fatalf("unsafe transfer policy accepted: %+v", bad)
			}
		}
		bad = c
		bad.UploadRateLimit = limit
		if bad.Validate() == nil {
			t.Fatalf("unsafe upload limit accepted: %d", limit)
		}
	}
	for _, limit := range []int64{1, 16384, 1 << 40} {
		c.DownloadRateLimit, c.UploadRateLimit = limit, limit
		requireOK(t, c.Validate())
		upstream := c.clientConfig()
		for _, limiter := range []*rate.Limiter{upstream.DownloadRateLimiter, upstream.UploadRateLimiter} {
			if limiter.Limit() != rate.Limit(limit) || limiter.Burst() < 16384 {
				t.Fatal("rate or protocol burst not configured")
			}
			now := time.Now()
			first := limiter.ReserveN(now, limiter.Burst())
			next := limiter.ReserveN(now, 16384)
			if !first.OK() || first.DelayFrom(now) != 0 || !next.OK() || next.DelayFrom(now) <= 0 {
				t.Fatal("actual limiter does not allow chunks and enforce the cap")
			}
		}
	}
}

func TestLiveLimitsAndReady(t *testing.T) {
	e := New()
	if e.Ready() {
		t.Fatal("new engine is ready")
	}
	bad := testConfig(t)
	bad.DownloadRateLimit = -1
	if e.Configure(bad) == nil || e.Ready() {
		t.Fatal("failed configuration became ready")
	}
	c := testConfig(t)
	requireOK(t, e.Configure(c))
	t.Cleanup(func() { requireOK(t, e.Close()) })
	if !e.Ready() {
		t.Fatal("configured engine is not ready")
	}
	spec := testSpec(t)
	requireOK(t, e.NewTorrent(spec))
	e.workers.Wait()
	client, underlying := e.client, e.ts[spec.InfoHash.HexString()].t
	download, upload := e.downloadLimiter, e.uploadLimiter
	for _, limit := range []int64{1, 4096, 0} {
		c.DownloadRateLimit, c.UploadRateLimit = limit, limit
		requireOK(t, e.Configure(c))
		if e.client != client || e.ts[spec.InfoHash.HexString()].t != underlying ||
			e.downloadLimiter != download || e.uploadLimiter != upload {
			t.Fatal("limit-only configuration recreated a client or limiter")
		}
		c.MaxActiveDownloads, c.CompletedRetentionHours = 2, 24
		requireOK(t, e.Configure(c))
		if e.client != client || e.ts[spec.InfoHash.HexString()].t != underlying ||
			e.downloadLimiter != download || e.uploadLimiter != upload {
			t.Fatal("queue or retention update recreated the torrent client")
		}
		if download.Limit() != transferLimit(limit) || upload.Limit() != transferLimit(limit) || !e.Ready() {
			t.Fatal("live limit not applied")
		}
		select {
		case <-underlying.Closed():
			t.Fatal("live update dropped torrent")
		default:
		}
	}
	bad = c
	bad.UploadRateLimit = -2
	if e.Configure(bad) == nil || !e.Config().Equal(c) || download.Limit() != rate.Inf {
		t.Fatal("invalid live update mutated configuration")
	}
	requireOK(t, e.Close())
	if e.Ready() {
		t.Fatal("closed engine is ready")
	}
}

func TestBulkSelectionPersistenceAndRollback(t *testing.T) {
	c := testConfig(t)
	e := testEngine(t, c)
	requireOK(t, e.SetAllStarted(true))
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrent(spec))
	e.workers.Wait()
	pending := "0123456789012345678901234567890123456789"
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btih:"+pending))
	requireOK(t, e.StartFile(hash, "sample/second.bin"))
	requireOK(t, e.SetAllStarted(false))
	before := e.GetTorrents()
	cache := e.cacheDir
	e.cacheDir = filepath.Join(c.DownloadDirectory, "state-failure")
	requireOK(t, os.MkdirAll(filepath.Join(e.cacheDir, "state.json"), 0700))
	if e.SetAllStarted(true) == nil {
		t.Fatal("failed persistence accepted")
	}
	after := e.GetTorrents()
	for key, snapshot := range before {
		if after[key].Started != snapshot.Started || !reflect.DeepEqual(after[key].Files, snapshot.Files) {
			t.Fatal("bulk failure changed selection", key)
		}
	}
	if e.ts[hash].t.Files()[1].Priority() != torrent.PiecePriorityNone {
		t.Fatal("bulk failure started a transfer")
	}
	e.cacheDir = cache
	requireOK(t, e.SetAllStarted(true))
	snapshots := e.GetTorrents()
	if !snapshots[pending].Started || snapshots[pending].Status != "metadata" ||
		snapshots[hash].Files[0].Started || !snapshots[hash].Files[1].Started {
		t.Fatal("bulk resume lost metadata state or partial selection")
	}
	beforeFile, err := os.Stat(filepath.Join(cache, "state.json"))
	requireOK(t, err)
	requireOK(t, e.SetAllStarted(true))
	afterFile, err := os.Stat(filepath.Join(cache, "state.json"))
	requireOK(t, err)
	if !os.SameFile(beforeFile, afterFile) {
		t.Fatal("idempotent operation rewrote state")
	}
	records, err := loadState(cache, c.DownloadDirectory)
	requireOK(t, err)
	if len(records) != 2 || !records[0].Started || !records[1].Started {
		t.Fatal("bulk operation was not saved as a whole")
	}
	e.cacheDir = filepath.Join(c.DownloadDirectory, "state-failure")
	if e.SetAllStarted(false) == nil {
		t.Fatal("failed bulk pause accepted")
	}
	if !e.GetTorrents()[pending].Started || !e.GetTorrents()[hash].Started ||
		e.ts[hash].t.Files()[1].Priority() != torrent.PiecePriorityNormal {
		t.Fatal("failed bulk pause changed transfer state")
	}
	e.cacheDir = cache
	requireOK(t, e.SetAllStarted(false))
	if e.GetTorrents()[pending].Status != "paused" {
		t.Fatal("paused metadata shown as acquiring metadata")
	}
	requireOK(t, e.StopFile(hash, "sample/second.bin"))
	e.cacheDir = filepath.Join(c.DownloadDirectory, "state-failure")
	if e.SetAllStarted(true) == nil || e.ts[hash].allFiles || len(e.ts[hash].selected) != 0 ||
		e.GetTorrents()[hash].Started || e.GetTorrents()[pending].Started {
		t.Fatal("failed bulk resume did not restore empty selection")
	}
	e.cacheDir = cache
	requireOK(t, e.SetAllStarted(true))
	if !e.GetTorrents()[hash].Files[0].Started {
		t.Fatal("bulk resume did not select all for empty selection")
	}
	requireOK(t, e.Close())
	restored := testEngine(t, c)
	if !restored.GetTorrents()[pending].Started || !restored.GetTorrents()[hash].Files[0].Started {
		t.Fatal("bulk selection not restored")
	}
}

func TestBulkResumeRetriesRecoverableErrors(t *testing.T) {
	e := testEngine(t, testConfig(t))
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrent(spec))
	e.workers.Wait()
	requireOK(t, e.StartTorrent(hash))
	e.mut.Lock()
	e.ts[hash].Error = "saving metadata: temporary storage failure"
	e.applyLocked(e.ts[hash])
	e.mut.Unlock()
	requireOK(t, e.SetAllStarted(true))
	if snapshot := e.GetTorrents()[hash]; snapshot.Error != "" || !snapshot.Started {
		t.Fatal("bulk resume did not retry an already-started torrent halted by a recoverable error")
	}
	if e.ts[hash].t.Files()[0].Priority() != torrent.PiecePriorityNormal {
		t.Fatal("bulk retry left file downloads disabled")
	}
}

func TestBulkCannotResumeInvalidMetadata(t *testing.T) {
	e := testEngine(t, testConfig(t))
	info := metainfo.Info{Name: "invalid:name", Length: 0, PieceLength: 16384}
	data, err := bencode.Marshal(info)
	requireOK(t, err)
	spec, err := torrent.TorrentSpecFromMetaInfoErr(&metainfo.MetaInfo{InfoBytes: data})
	requireOK(t, err)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btih:"+hash))
	e.mut.Lock()
	underlying := e.ts[hash].t
	e.mut.Unlock()
	if err := underlying.SetInfoBytes(data); err == nil {
		t.Fatal("invalid metadata reached storage initialization")
	}
	e.workers.Wait()
	valid := testSpec(t)
	requireOK(t, e.NewTorrent(valid))
	e.workers.Wait()
	if e.SetAllStarted(true) == nil {
		t.Fatal("invalid metadata resumed")
	}
	if e.GetTorrents()[valid.InfoHash.HexString()].Started {
		t.Fatal("bulk validation failure partially resumed torrents")
	}
	requireOK(t, e.StartTorrent(valid.InfoHash.HexString()))
	requireOK(t, e.SetAllStarted(false))
	snapshot := e.GetTorrents()[hash]
	if snapshot.Error == "" || snapshot.Status != "error" || snapshot.Started {
		t.Fatal("bulk pause erased invalid metadata error")
	}
	if underlying.Info() != nil {
		t.Fatal("invalid metadata initialized files before rejection")
	}
}

func TestDiagnosticsStatusAndETA(t *testing.T) {
	for _, tc := range []struct {
		name, status                                       string
		started, loaded, upload, seed                      bool
		size, downloaded, selectedSize, selectedDownloaded int64
		rate                                               float32
		errorText                                          string
		eta                                                int64
		checking                                           bool
	}{
		{name: "error precedence", status: "error", errorText: "bad metadata", eta: -1},
		{name: "paused magnet", status: "paused", eta: -1},
		{name: "metadata", status: "metadata", started: true, eta: -1},
		{name: "waiting", status: "waiting", started: true, loaded: true, size: 100, selectedSize: 50, eta: -1},
		{name: "downloading selection", status: "downloading", started: true, loaded: true, size: 100, selectedSize: 50, selectedDownloaded: 20, rate: 7, eta: 5},
		{name: "subset complete", status: "selected-complete", started: true, loaded: true, size: 100, downloaded: 50, selectedSize: 50, selectedDownloaded: 50, upload: true, seed: true, eta: 0},
		{name: "empty selected file", status: "selected-complete", started: true, loaded: true, size: 100, eta: 0},
		{name: "complete no seeding", status: "complete", started: true, loaded: true, size: 100, downloaded: 100, upload: true, eta: 0},
		{name: "upload disabled", status: "complete", started: true, loaded: true, size: 100, downloaded: 100, seed: true, eta: 0},
		{name: "seeding enabled", status: "seeding", started: true, loaded: true, size: 100, downloaded: 100, seed: true, upload: true, eta: 0},
		{name: "empty complete", status: "complete", started: true, loaded: true, eta: 0},
		{name: "paused complete", status: "paused", loaded: true, size: 100, downloaded: 100, eta: -1},
		{name: "not display percent", status: "waiting", started: true, loaded: true, size: 100, selectedSize: 100, downloaded: 99, eta: -1},
		{name: "tiny rate overflow", status: "downloading", started: true, loaded: true, size: 100, selectedSize: 100, rate: math.SmallestNonzeroFloat32, eta: -1},
		{name: "unverified full transfer", status: "checking", started: true, loaded: true, size: 100, downloaded: 100, selectedSize: 100, selectedDownloaded: 100, checking: true, eta: -1},
		{name: "unverified selection", status: "checking", started: true, loaded: true, size: 100, downloaded: 50, selectedSize: 50, selectedDownloaded: 50, checking: true, eta: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := &Torrent{Started: tc.started, Loaded: tc.loaded, Size: tc.size, Downloaded: tc.downloaded,
				DownloadRate: tc.rate, UploadRate: 5, Error: tc.errorText, Percent: 100,
				verified: !tc.checking && tc.downloaded >= tc.size,
				selected: map[string]bool{"selected": true}, Files: []*File{
					{Path: "selected", Size: tc.selectedSize, Downloaded: tc.selectedDownloaded, Ready: !tc.checking && tc.selectedDownloaded >= tc.selectedSize},
					{Path: "not selected", Size: tc.size - tc.selectedSize},
				}}
			entry.updateDiagnostics(Config{EnableUpload: tc.upload, EnableSeeding: tc.seed})
			if entry.Status != tc.status || entry.ETASeconds != tc.eta ||
				entry.SelectedSize != tc.selectedSize || entry.SelectedDownloaded != tc.selectedDownloaded {
				t.Fatalf("incorrect diagnostics: %+v", entry)
			}
			if entry.Ready != (tc.loaded && !tc.checking && tc.downloaded >= tc.size) ||
				entry.SelectedReady != (tc.loaded && !tc.checking && tc.selectedDownloaded >= tc.selectedSize) {
				t.Fatalf("incorrect verification flags: %+v", entry)
			}
			if !tc.upload && entry.UploadRate != 0 {
				t.Fatal("upload shown when disabled")
			}
		})
	}
}

func TestRatesUseStableNetworkSamples(t *testing.T) {
	entry := &Torrent{Started: true, uploadedBase: 500}
	now := time.Unix(100, 0)
	stats := &torrent.TorrentStats{}
	stats.ActivePeers, stats.TotalPeers = 3, 7
	stats.BytesReadUsefulData.Add(100)
	stats.BytesWrittenData.Add(200)
	entry.updateStats(now, stats)
	stats.BytesReadUsefulData.Add(1000)
	stats.BytesWrittenData.Add(500)
	entry.updateStats(now.Add(time.Second), stats)
	if entry.DownloadRate != 1000 || entry.UploadRate != 500 || entry.Uploaded != 1200 ||
		entry.ActivePeers != 3 || entry.TotalPeers != 7 {
		t.Fatalf("incorrect transfer stats: %+v", entry)
	}
	for i := 1; i < 1000; i++ {
		stats.BytesReadUsefulData.Add(1)
		entry.updateStats(now.Add(time.Second+time.Duration(i)*time.Microsecond), stats)
		if entry.DownloadRate != 1000 || entry.UploadRate != 500 {
			t.Fatal("frequent reads disturbed sampled rates")
		}
	}
	entry.updateStats(now.Add(2*time.Second), stats)
	if entry.DownloadRate != 999 || entry.UploadRate != 0 {
		t.Fatal("rates did not include intermediate reads")
	}
	entry.updateStats(now.Add(3*time.Second), stats)
	if entry.DownloadRate != 0 {
		t.Fatal("idle rate never decayed")
	}
	entry.Started = false
	entry.updateStats(now.Add(4*time.Second), stats)
	if entry.DownloadRate != 0 || entry.UploadRate != 0 {
		t.Fatal("paused rates nonzero")
	}
	entry.Started = true
	entry.updateStats(now.Add(5*time.Second), &torrent.TorrentStats{})
	if entry.DownloadRate != 0 || entry.UploadRate != 0 {
		t.Fatal("counter reset generated a rate")
	}
}

func waitFor(t *testing.T, description string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for", description)
}

func TestLoopbackUploadsPersistAcrossReconfigurationAndRestart(t *testing.T) {
	seedConfig := testConfig(t)
	seedConfig.EnableUpload, seedConfig.EnableSeeding, seedConfig.AutoStart = true, true, true
	requireOK(t, os.MkdirAll(filepath.Join(seedConfig.DownloadDirectory, "sample"), 0750))
	for _, name := range []string{"first.bin", "second.bin"} {
		requireOK(t, os.WriteFile(filepath.Join(seedConfig.DownloadDirectory, "sample", name), make([]byte, 16384), 0600))
	}
	seed := testEngine(t, seedConfig)
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, seed.NewTorrent(spec))
	waitFor(t, "seed verification", func() bool { return seed.GetTorrents()[hash].Downloaded == 32768 })
	downloadConfig := testConfig(t)
	download := testEngine(t, downloadConfig)
	requireOK(t, download.NewTorrent(spec))
	requireOK(t, download.StartFile(hash, "sample/second.bin"))
	download.mut.Lock()
	underlying := download.ts[hash].t
	download.mut.Unlock()
	underlying.AddPeers([]torrent.PeerInfo{{Addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: seedConfig.IncomingPort}}})
	waitFor(t, "selected loopback download", func() bool {
		return download.GetTorrents()[hash].Status == "selected-complete"
	})
	selected := download.GetTorrents()[hash]
	if selected.Downloaded != 16384 || selected.SelectedSize != 16384 ||
		selected.SelectedDownloaded != 16384 || selected.ETASeconds != 0 {
		t.Fatalf("selected completion is inaccurate: %+v", selected)
	}
	requireOK(t, download.SetUnfinishedStarted(false))
	if !download.GetTorrents()[hash].Started {
		t.Fatal("unfinished bulk pause stopped a completed selection")
	}
	requireOK(t, seed.SetUnfinishedStarted(false))
	if !seed.GetTorrents()[hash].Started {
		t.Fatal("unfinished bulk pause stopped completed seeding")
	}
	requireOK(t, download.StartFile(hash, "sample/first.bin"))
	waitFor(t, "verified loopback download", func() bool { return download.GetTorrents()[hash].Status == "complete" })
	seed.mut.Lock()
	stats := seed.ts[hash].t.Stats()
	seed.mut.Unlock()
	before := seed.GetTorrents()[hash]
	if before.Uploaded < 32768 || before.Uploaded < stats.BytesWrittenData.Int64() {
		t.Fatalf("real upload bytes not reported: %+v", before)
	}
	// Completion is independent from network rates and live upload policy.
	if before.Status != "seeding" || download.GetTorrents()[hash].Status != "complete" {
		t.Fatal("completed transfer status ignores seeding configuration")
	}
	requireOK(t, download.Close())
	seedConfig.DisableEncryption = true
	requireOK(t, seed.Configure(seedConfig))
	after := seed.GetTorrents()[hash]
	if after.Uploaded < before.Uploaded {
		t.Fatal("reconfiguration lost upload bytes")
	}
	requireOK(t, seed.Close())
	restored := testEngine(t, seedConfig)
	if restored.GetTorrents()[hash].Uploaded != after.Uploaded {
		t.Fatal("restart lost or double-counted uploads")
	}
	records, err := loadState(restored.cacheDir, seedConfig.DownloadDirectory)
	requireOK(t, err)
	if len(records) != 1 || records[0].Uploaded != after.Uploaded {
		t.Fatal("upload checkpoint not persisted")
	}
}

func TestUploadedStateValidationAndSaturation(t *testing.T) {
	spec := testSpec(t)
	record := savedTorrent{InfoHash: spec.InfoHash.HexString(), Magnet: specMagnet(spec), Uploaded: -1}
	if validateRecords([]savedTorrent{record}) == nil {
		t.Fatal("negative persisted upload bytes accepted")
	}
	record.Uploaded = math.MaxInt64
	requireOK(t, validateRecords([]savedTorrent{record}))
	if addUploaded(math.MaxInt64-1, 10) != math.MaxInt64 {
		t.Fatal("large upload total overflowed")
	}
}
