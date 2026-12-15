package engine

import (
	"crypto/sha1"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

func singleFileSpec(t *testing.T, name string, fill byte) *torrent.TorrentSpec {
	t.Helper()
	data := make([]byte, 16384)
	for i := range data {
		data[i] = fill
	}
	hash := sha1.Sum(data)
	info := metainfo.Info{
		Name: name, PieceLength: int64(len(data)), Pieces: hash[:],
		Files: []metainfo.FileInfo{{Length: int64(len(data)), Path: []string{"data.bin"}}},
	}
	infoBytes, err := bencode.Marshal(info)
	requireOK(t, err)
	spec, err := torrent.TorrentSpecFromMetaInfoErr(&metainfo.MetaInfo{InfoBytes: infoBytes})
	requireOK(t, err)
	return spec
}

func TestReviewSelectionStartsOnlyChosenFiles(t *testing.T) {
	config := testConfig(t)
	config.AutoStart = true
	e := testEngine(t, config)
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrentWithOptions(spec, AddOptions{Review: true}))
	snapshot := e.GetTorrents()[hash]
	if !snapshot.Review || snapshot.Started || snapshot.Active || snapshot.Status != "review" {
		t.Fatalf("review torrent started before confirmation: %+v", snapshot)
	}
	requireOK(t, e.Close())
	e = testEngine(t, config)
	snapshot = e.GetTorrents()[hash]
	if !snapshot.Review || snapshot.Started || snapshot.Status != "review" {
		t.Fatalf("review state was not restored: %+v", snapshot)
	}
	if err := e.StartTorrent(hash); err == nil {
		t.Fatal("review torrent bypassed confirmation")
	}
	requireOK(t, e.SetAllStarted(true))
	if e.GetTorrents()[hash].Started {
		t.Fatal("bulk resume bypassed review")
	}
	for _, files := range [][]string{
		nil,
		{"sample/first.bin", "sample/first.bin"},
		{"missing.bin"},
	} {
		if err := e.ConfirmSelection(hash, Selection{Files: files}); err == nil {
			t.Fatalf("invalid review selection accepted: %v", files)
		}
	}
	if err := e.ConfirmSelection(hash, Selection{All: true, Files: []string{"sample/first.bin"}}); err == nil {
		t.Fatal("conflicting all-files and path selection was accepted")
	}
	requireOK(t, e.ConfirmSelection(hash, Selection{Files: []string{"sample/second.bin"}}))
	snapshot = e.GetTorrents()[hash]
	if snapshot.Review || !snapshot.Started || !snapshot.Active ||
		snapshot.Files[0].Selected || !snapshot.Files[1].Selected {
		t.Fatalf("confirmed selection was not applied: %+v", snapshot)
	}
}

func TestDuplicateAddReportsReviewModeConflicts(t *testing.T) {
	config := testConfig(t)
	config.AutoStart = true
	e := testEngine(t, config)
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrent(spec))
	if err := e.NewTorrentWithOptions(spec, AddOptions{Review: true}); err == nil {
		t.Fatal("active duplicate falsely accepted review mode")
	}
	if snapshot := e.GetTorrents()[hash]; snapshot.Review || !snapshot.Started {
		t.Fatalf("review duplicate changed active transfer: %+v", snapshot)
	}
	e.mut.Lock()
	priority := e.ts[hash].t.Files()[0].Priority()
	e.mut.Unlock()
	if priority != torrent.PiecePriorityNormal {
		t.Fatal("conflicting duplicate left the active transfer paused")
	}

	otherConfig := testConfig(t)
	otherConfig.AutoStart = true
	review := testEngine(t, otherConfig)
	requireOK(t, review.NewTorrentWithOptions(spec, AddOptions{Review: true}))
	if err := review.NewTorrent(spec); err == nil {
		t.Fatal("review duplicate falsely accepted immediate start")
	}
	if snapshot := review.GetTorrents()[hash]; !snapshot.Review || snapshot.Started {
		t.Fatalf("normal duplicate changed review transfer: %+v", snapshot)
	}
}

func TestReviewSelectionSupportsCompactIndices(t *testing.T) {
	config := testConfig(t)
	config.AutoStart = true
	e := testEngine(t, config)
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrentWithOptions(spec, AddOptions{Review: true}))
	for _, selection := range []Selection{
		{FileIndices: []int{-1}},
		{All: true, ExcludeIndices: []int{0, 0}},
		{All: true, ExcludeIndices: []int{0, 1}},
	} {
		if err := e.ConfirmSelection(hash, selection); err == nil {
			t.Fatalf("invalid compact selection accepted: %+v", selection)
		}
	}
	requireOK(t, e.ConfirmSelection(hash, Selection{All: true, ExcludeIndices: []int{0}}))
	snapshot := e.GetTorrents()[hash]
	if snapshot.Files[0].Selected || !snapshot.Files[1].Selected {
		t.Fatalf("excluded file index was not applied: %+v", snapshot.Files)
	}
}

func TestActiveDownloadQueuePromotesInOrder(t *testing.T) {
	config := testConfig(t)
	config.AutoStart = true
	config.MaxActiveDownloads = 1
	e := testEngine(t, config)
	first, second := singleFileSpec(t, "first", 1), singleFileSpec(t, "second", 2)
	requireOK(t, e.NewTorrent(first))
	requireOK(t, e.NewTorrent(second))
	firstHash, secondHash := first.InfoHash.HexString(), second.InfoHash.HexString()
	snapshot := e.GetTorrents()
	if !snapshot[firstHash].Active || snapshot[firstHash].Queued ||
		snapshot[secondHash].Active || !snapshot[secondHash].Queued ||
		snapshot[secondHash].Status != "queued" {
		t.Fatalf("unexpected initial queue: first=%+v second=%+v", snapshot[firstHash], snapshot[secondHash])
	}
	requireOK(t, e.Close())
	e = testEngine(t, config)
	snapshot = e.GetTorrents()
	if !snapshot[firstHash].Active || !snapshot[secondHash].Queued {
		t.Fatalf("queue order was not restored: first=%+v second=%+v", snapshot[firstHash], snapshot[secondHash])
	}
	requireOK(t, e.StopTorrent(firstHash))
	snapshot = e.GetTorrents()
	if !snapshot[secondHash].Active || snapshot[secondHash].Queued {
		t.Fatalf("queued torrent was not promoted: %+v", snapshot[secondHash])
	}

	requireOK(t, e.StartTorrent(firstHash))
	snapshot = e.GetTorrents()
	if !snapshot[firstHash].Queued || snapshot[firstHash].Active {
		t.Fatalf("resumed torrent did not move to the queue tail: %+v", snapshot[firstHash])
	}
	requireOK(t, e.StopTorrent(secondHash))
	if !e.GetTorrents()[firstHash].Active {
		t.Fatal("tail torrent was not promoted")
	}
}

func TestHeuristicSchedulerRotatesStalledTorrents(t *testing.T) {
	config := testConfig(t)
	config.AutoStart = true
	config.MaxActiveDownloads = 1
	e := testEngine(t, config)

	first, second := singleFileSpec(t, "stalled-first", 11), singleFileSpec(t, "waiting-second", 12)
	requireOK(t, e.NewTorrent(first))
	requireOK(t, e.NewTorrent(second))
	firstHash, secondHash := first.InfoHash.HexString(), second.InfoHash.HexString()

	e.mut.Lock()
	base := time.Now()
	e.ts[firstHash].activeSince = base
	e.ts[firstHash].lastProgressAt = base
	e.ts[firstHash].lastProgressBytes = 0

	// Inside the 60s grace period: first keeps its active slot.
	requireOK(t, e.maintainLocked(base.Add(30*time.Second)))
	if !e.ts[firstHash].Active || !e.ts[secondHash].Queued {
		e.mut.Unlock()
		t.Fatalf("rotated too early during grace period: first=%+v second=%+v", e.ts[firstHash], e.ts[secondHash])
	}

	// After 65s at 0 B/s with a queued candidate waiting: first rotates to tail & second is promoted.
	requireOK(t, e.maintainLocked(base.Add(65*time.Second)))
	if e.ts[firstHash].Active || !e.ts[firstHash].Queued || e.ts[firstHash].StallCount != 1 {
		e.mut.Unlock()
		t.Fatalf("stalled first torrent did not rotate out: %+v", e.ts[firstHash])
	}
	if !e.ts[secondHash].Active || e.ts[secondHash].Queued {
		e.mut.Unlock()
		t.Fatalf("queued second torrent was not promoted: %+v", e.ts[secondHash])
	}

	// Second torrent making active progress (>= 50 KiB/s) must NOT be rotated out even after 180s.
	e.ts[secondHash].DownloadRate = 500_000
	e.ts[secondHash].lastProgressAt = base.Add(65 * time.Second)
	requireOK(t, e.maintainLocked(base.Add(245*time.Second)))
	if !e.ts[secondHash].Active {
		e.mut.Unlock()
		t.Fatalf("healthy downloading torrent was wrongly rotated out: %+v", e.ts[secondHash])
	}

	// Slow-leech (< 50 KiB/s) for > 2m at < 85% completion MUST rotate out!
	e.ts[secondHash].DownloadRate = 15_000
	e.ts[secondHash].Percent = 12.0
	e.ts[secondHash].slowSince = base.Add(250 * time.Second)
	e.ts[secondHash].lastProgressAt = base.Add(375 * time.Second)
	e.ts[firstHash].cooldownUntil = time.Time{} // ready candidate waiting
	requireOK(t, e.maintainLocked(base.Add(380*time.Second)))
	if e.ts[secondHash].Active || !e.ts[firstHash].Active {
		e.mut.Unlock()
		t.Fatalf("slow-leech (<50 KiB/s) torrent was not rotated out: first=%+v second=%+v", e.ts[firstHash], e.ts[secondHash])
	}

	// Almost-done (>= 85%) torrent running slow (< 50 KiB/s) MUST be protected!
	e.ts[firstHash].DownloadRate = 15_000
	e.ts[firstHash].Percent = 92.0
	e.ts[firstHash].slowSince = base.Add(380 * time.Second)
	e.ts[firstHash].lastProgressAt = base.Add(520 * time.Second)
	e.heuristicRotateStalledLocked(base.Add(530 * time.Second))
	e.scheduleAtLocked(base.Add(530*time.Second), false)
	if !e.ts[firstHash].Active {
		e.mut.Unlock()
		t.Fatalf("almost-done (>=85%%) torrent was wrongly evicted for slow speed: %+v", e.ts[firstHash])
	}

	// Metadata timeout pauses unresolved magnet cleanly after 10 minutes.
	e.ts[secondHash].metadataReady = false
	e.ts[secondHash].Started = true
	e.ts[secondHash].Error = ""
	e.ts[secondHash].metadataStartedAt = base.Add(530 * time.Second)
	requireOK(t, e.maintainLocked(base.Add(530*time.Second + 11*time.Minute)))
	if e.ts[secondHash].Started || e.ts[secondHash].Error == "" {
		e.mut.Unlock()
		t.Fatalf("metadata-stuck magnet was not paused on timeout: %+v", e.ts[secondHash])
	}

	// Verify default memory caps in clientConfig (#14).
	cc := config.clientConfig()
	if cc.EstablishedConnsPerTorrent > defaultEstablishedConnsPerTorrent || cc.MaxUnverifiedBytes > defaultMaxUnverifiedBytes {
		e.mut.Unlock()
		t.Fatalf("clientConfig caps not applied: conns=%d unverified=%d", cc.EstablishedConnsPerTorrent, cc.MaxUnverifiedBytes)
	}

	// Verify progressive cooldown backoff caps at stallMaxCooldown.
	if got := stallCooldownFor(1); got != 2*time.Minute {
		e.mut.Unlock()
		t.Fatalf("stallCooldownFor(1) = %v, want 2m", got)
	}
	if got := stallCooldownFor(2); got != 4*time.Minute {
		e.mut.Unlock()
		t.Fatalf("stallCooldownFor(2) = %v, want 4m", got)
	}
	if got := stallCooldownFor(10); got != stallMaxCooldown {
		e.mut.Unlock()
		t.Fatalf("stallCooldownFor(10) = %v, want %v", got, stallMaxCooldown)
	}
	e.mut.Unlock()
}

func TestWriteFailureReleasesQueueSlot(t *testing.T) {
	config := testConfig(t)
	config.AutoStart = true
	config.MaxActiveDownloads = 1
	e := testEngine(t, config)
	first, second := singleFileSpec(t, "write-failure", 4), singleFileSpec(t, "queued-after-failure", 5)
	requireOK(t, e.NewTorrent(first))
	requireOK(t, e.NewTorrent(second))
	firstHash, secondHash := first.InfoHash.HexString(), second.InfoHash.HexString()
	e.mut.Lock()
	entry, cancel := e.ts[firstHash], e.cancel
	underlying := entry.t
	generation := entry.writeGeneration
	e.mut.Unlock()
	e.handleWriteError(cancel, entry, underlying, generation, errors.New("disk full"))
	snapshot := e.GetTorrents()
	if snapshot[firstHash].Started || snapshot[firstHash].Active || snapshot[firstHash].Error == "" {
		t.Fatalf("write failure did not pause the active transfer: %+v", snapshot[firstHash])
	}
	if !snapshot[secondHash].Active || snapshot[secondHash].Queued {
		t.Fatalf("write failure did not promote the queue: %+v", snapshot[secondHash])
	}
	requireOK(t, e.StartTorrent(firstHash))
	snapshot = e.GetTorrents()
	if snapshot[firstHash].Error != "" || !snapshot[firstHash].Queued {
		t.Fatalf("retry did not rejoin the queue: %+v", snapshot[firstHash])
	}
	e.handleWriteError(cancel, entry, underlying, generation, errors.New("late disk full"))
	snapshot = e.GetTorrents()
	if !snapshot[firstHash].Started || snapshot[firstHash].Error != "" {
		t.Fatalf("late write callback cancelled a successful retry: %+v", snapshot[firstHash])
	}
}

func TestSelectionChangeResetsCompletionRetention(t *testing.T) {
	config := testConfig(t)
	config.AutoStart = true
	for _, name := range []string{"first.bin", "second.bin"} {
		requireOK(t, os.MkdirAll(filepath.Join(config.DownloadDirectory, "sample"), 0750))
		requireOK(t, os.WriteFile(filepath.Join(config.DownloadDirectory, "sample", name), make([]byte, 16384), 0600))
	}
	e := testEngine(t, config)
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrent(spec))
	waitFor(t, "selection verification", func() bool { return e.GetTorrents()[hash].Ready })
	requireOK(t, e.StopFile(hash, "sample/second.bin"))
	old := time.Now().Add(-48 * time.Hour).Unix()
	e.mut.Lock()
	e.ts[hash].CompletedAt = old
	e.mut.Unlock()
	requireOK(t, e.StartFile(hash, "sample/second.bin"))
	if completedAt := e.GetTorrents()[hash].CompletedAt; completedAt == old {
		t.Fatal("expanded selection retained its obsolete completion timestamp")
	}
}

func TestMergedLifecycleIgnoresPausedQueuePriority(t *testing.T) {
	paused := &Torrent{Started: false, queueOrder: 1, CompletedAt: 10}
	active := &Torrent{Started: true, queueOrder: 3, CompletedAt: 30}
	review, order, completedAt := mergedLifecycle([]*Torrent{paused, active}, true)
	if review || order != 3 || completedAt != 30 {
		t.Fatalf("paused alias affected active lifecycle: review=%t order=%d completed=%d", review, order, completedAt)
	}
	activeEarlier := &Torrent{Started: true, queueOrder: 4, CompletedAt: 20}
	_, _, completedAt = mergedLifecycle([]*Torrent{active, activeEarlier}, true)
	if completedAt != 30 {
		t.Fatalf("merged selection did not preserve the latest completion: %d", completedAt)
	}
	activeEarlier.CompletedAt = 0
	_, _, completedAt = mergedLifecycle([]*Torrent{active, activeEarlier}, true)
	if completedAt != 0 {
		t.Fatalf("unknown contributor completion was treated as complete: %d", completedAt)
	}
}

func TestCompletedRetentionSaveFailureKeepsRecordAndHandle(t *testing.T) {
	config := testConfig(t)
	config.AutoStart = true
	data := make([]byte, 16384)
	for i := range data {
		data[i] = 9
	}
	requireOK(t, os.MkdirAll(filepath.Join(config.DownloadDirectory, "retained"), 0750))
	requireOK(t, os.WriteFile(filepath.Join(config.DownloadDirectory, "retained", "data.bin"), data, 0600))
	e := testEngine(t, config)
	spec := singleFileSpec(t, "retained", 9)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrent(spec))
	waitFor(t, "retained torrent verification", func() bool { return e.GetTorrents()[hash].Ready })

	statePath := filepath.Join(e.cacheDir, "state.json")
	backup := filepath.Join(e.cacheDir, "state-backup.json")
	requireOK(t, os.Rename(statePath, backup))
	requireOK(t, os.Mkdir(statePath, 0750))
	e.mut.Lock()
	e.config.CompletedRetentionHours = 1
	e.ts[hash].CompletedAt = time.Now().Add(-2 * time.Hour).Unix()
	underlying := e.ts[hash].t
	err := e.maintainLocked(time.Now())
	_, retained := e.ts[hash]
	e.mut.Unlock()
	if err == nil || !retained {
		t.Fatal("failed cleanup checkpoint removed the transfer")
	}
	select {
	case <-underlying.Closed():
		t.Fatal("failed cleanup checkpoint dropped the torrent handle")
	default:
	}
	requireOK(t, os.Remove(statePath))
	requireOK(t, os.Rename(backup, statePath))
}

func TestCompletedRetentionRemovesRecordButKeepsFiles(t *testing.T) {
	config := testConfig(t)
	config.AutoStart = true
	config.CompletedRetentionHours = 1
	data := make([]byte, 16384)
	for i := range data {
		data[i] = 7
	}
	requireOK(t, os.MkdirAll(filepath.Join(config.DownloadDirectory, "complete"), 0750))
	path := filepath.Join(config.DownloadDirectory, "complete", "data.bin")
	requireOK(t, os.WriteFile(path, data, 0600))
	e := testEngine(t, config)
	spec := singleFileSpec(t, "complete", 7)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrent(spec))
	waitFor(t, "completed torrent verification", func() bool { return e.GetTorrents()[hash].Ready })
	e.mut.Lock()
	e.ts[hash].CompletedAt = time.Now().Add(-2 * time.Hour).Unix()
	saveErr := e.saveLocked()
	maintainErr := e.maintainLocked(time.Now())
	e.mut.Unlock()
	requireOK(t, saveErr)
	requireOK(t, maintainErr)
	if _, ok := e.GetTorrents()[hash]; ok {
		t.Fatal("expired completed transfer was not removed")
	}
	if actual, err := os.ReadFile(path); err != nil || len(actual) != len(data) {
		t.Fatalf("cleanup removed downloaded data: size=%d err=%v", len(actual), err)
	}
}

func TestCompleteTorrentHonorsSeedingRetentionAndSaveRollback(t *testing.T) {
	config := testConfig(t)
	config.AutoStart = true
	data := make([]byte, 16384)
	for i := range data {
		data[i] = 5
	}
	requireOK(t, os.MkdirAll(filepath.Join(config.DownloadDirectory, "auto"), 0750))
	filePath := filepath.Join(config.DownloadDirectory, "auto", "data.bin")
	requireOK(t, os.WriteFile(filePath, data, 0600))
	e := testEngine(t, config)
	spec := singleFileSpec(t, "auto", 5)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrent(spec))
	waitFor(t, "auto-complete torrent verification", func() bool { return e.GetTorrents()[hash].Ready })

	e.mut.Lock()
	e.ts[hash].CompletedAt = 0
	e.mut.Unlock()
	if completed, err := e.CompleteTorrent(hash); err != nil || completed {
		t.Fatalf("completed before maintenance stamp: completed=%v err=%v", completed, err)
	}
	requireOK(t, e.Maintain())

	seeding := config
	seeding.EnableUpload, seeding.EnableSeeding = true, true
	requireOK(t, e.Configure(seeding))
	if completed, err := e.CompleteTorrent(hash); err != nil || completed {
		t.Fatalf("completed while seeding enabled: completed=%v err=%v", completed, err)
	}

	retained := config
	retained.CompletedRetentionHours = 2
	requireOK(t, e.Configure(retained))
	if completed, err := e.CompleteTorrent(hash); err != nil || completed {
		t.Fatalf("completed while retention hours set: completed=%v err=%v", completed, err)
	}

	requireOK(t, e.Configure(config))
	waitFor(t, "auto-complete torrent re-verification", func() bool { return e.GetTorrents()[hash].Ready })
	statePath := filepath.Join(e.cacheDir, "state.json")
	backup := filepath.Join(e.cacheDir, "state-backup.json")
	requireOK(t, os.Rename(statePath, backup))
	requireOK(t, os.Mkdir(statePath, 0750))
	if completed, err := e.CompleteTorrent(hash); err == nil || completed || e.GetTorrents()[hash] == nil {
		t.Fatalf("failed state save did not roll back: completed=%v err=%v", completed, err)
	}
	requireOK(t, os.Remove(statePath))
	requireOK(t, os.Rename(backup, statePath))

	completed, err := e.CompleteTorrent(hash)
	requireOK(t, err)
	if !completed || e.GetTorrents()[hash] != nil {
		t.Fatal("verified download task did not auto-complete")
	}
	if actual, err := os.ReadFile(filePath); err != nil || len(actual) != len(data) {
		t.Fatalf("auto-completing task modified downloaded file: size=%d err=%v", len(actual), err)
	}
}

func TestPrioritizeTorrentPreemptsAndPersists(t *testing.T) {
	config := testConfig(t)
	config.AutoStart = true
	config.MaxActiveDownloads = 1
	e := testEngine(t, config)

	specA := singleFileSpec(t, "movie-a", 1)
	specB := singleFileSpec(t, "movie-b", 2)
	specReview := singleFileSpec(t, "movie-review", 3)
	hashA := specA.InfoHash.HexString()
	hashB := specB.InfoHash.HexString()
	hashReview := specReview.InfoHash.HexString()

	requireOK(t, e.NewTorrent(specA))
	requireOK(t, e.NewTorrent(specB))
	requireOK(t, e.NewTorrentWithOptions(specReview, AddOptions{Review: true}))

	snaps := e.GetTorrentSummaries()
	if !snaps[hashA].Active || snaps[hashA].Queued {
		t.Fatalf("expected A active first, got %+v", snaps[hashA])
	}
	if snaps[hashB].Active || !snaps[hashB].Queued {
		t.Fatalf("expected B queued initially, got %+v", snaps[hashB])
	}
	if snaps[hashA].QueueOrder == 0 || snaps[hashB].QueueOrder <= snaps[hashA].QueueOrder {
		t.Fatalf("expected QueueOrder exposed with A < B, got A=%d B=%d", snaps[hashA].QueueOrder, snaps[hashB].QueueOrder)
	}

	// Review torrent cannot be prioritized before file selection.
	if err := e.PrioritizeTorrent(hashReview); err == nil {
		t.Fatal("expected review torrent prioritize to fail")
	}

	// Pause B, then prioritize it: B should unpause, move to QueueOrder 1, become Active, and preempt A to Queued.
	requireOK(t, e.StopTorrent(hashB))
	requireOK(t, e.PrioritizeTorrent(hashB))

	snaps = e.GetTorrentSummaries()
	if snaps[hashB].QueueOrder != 1 || !snaps[hashB].Started || !snaps[hashB].Active || snaps[hashB].Queued || snaps[hashB].PausedReason != "" {
		t.Fatalf("expected B prioritized & active at QueueOrder=1, got %+v", snaps[hashB])
	}
	if snaps[hashA].Active || !snaps[hashA].Queued || snaps[hashA].QueueOrder <= snaps[hashB].QueueOrder {
		t.Fatalf("expected A preempted to queued behind B, got %+v", snaps[hashA])
	}

	// Persists across restart.
	requireOK(t, e.Close())
	e = testEngine(t, config)
	snaps = e.GetTorrentSummaries()
	if snaps[hashB].QueueOrder != 1 || !snaps[hashB].Active || !snaps[hashA].Queued {
		t.Fatalf("prioritized order did not persist across restart: B=%+v A=%+v", snaps[hashB], snaps[hashA])
	}
}


