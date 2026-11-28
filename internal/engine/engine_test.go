package engine

import (
	"crypto/sha1"
	"encoding/json"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/mse"
)

func testDirectory(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp(".", ".engine-test-")
	if err != nil {
		t.Fatal(err)
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func freePort(t testing.TB) int {
	t.Helper()
	for range 100 {
		listener, err := net.Listen("tcp4", "0.0.0.0:0")
		if err != nil {
			t.Fatal(err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		packet, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
		listener.Close()
		if err == nil {
			packet.Close()
			return port
		}
	}
	t.Fatal("cannot find a free TCP and UDP port")
	return 0
}

func testConfig(t testing.TB) Config {
	return Config{DownloadDirectory: testDirectory(t), StateDirectory: filepath.Join(testDirectory(t), "state"), IncomingPort: freePort(t)}
}

func testEngine(t testing.TB, c Config) *Engine {
	t.Helper()
	e := New()
	if err := e.Configure(c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	})
	return e
}

func testSpec(t *testing.T) *torrent.TorrentSpec {
	t.Helper()
	hash := sha1.Sum(make([]byte, 16384))
	info := metainfo.Info{
		Name: "sample", PieceLength: 16384,
		Pieces: append(append([]byte{}, hash[:]...), hash[:]...),
		Files: []metainfo.FileInfo{
			{Length: 16384, Path: []string{"first.bin"}},
			{Length: 16384, Path: []string{"second.bin"}},
		},
	}
	data, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(&metainfo.MetaInfo{InfoBytes: data})
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAutoStartPauseResumeAndFileSelection(t *testing.T) {
	for _, auto := range []bool{false, true} {
		t.Run(map[bool]string{false: "manual", true: "automatic"}[auto], func(t *testing.T) {
			config := testConfig(t)
			config.AutoStart = auto
			e := testEngine(t, config)
			spec := testSpec(t)
			hash := spec.InfoHash.HexString()
			requireOK(t, e.NewTorrent(spec))
			if e.GetTorrents()[hash].Started != auto {
				t.Fatal("AutoStart ignored")
			}
			requireOK(t, e.StartTorrent(hash))
			requireOK(t, e.StopFile(hash, "sample/second.bin"))
			e.mut.Lock()
			underlying := e.ts[hash].t
			e.mut.Unlock()
			requireOK(t, e.StopTorrent(hash))
			select {
			case <-underlying.Closed():
				t.Fatal("pause dropped underlying torrent")
			default:
			}
			requireOK(t, e.StartTorrent(hash))
			snapshot := e.GetTorrents()[hash]
			if !snapshot.Started || !snapshot.Files[0].Started || snapshot.Files[1].Started {
				t.Fatal("resume lost partial selection")
			}
			if underlying.Files()[0].Priority() != torrent.PiecePriorityNormal ||
				underlying.Files()[1].Priority() != torrent.PiecePriorityNone {
				t.Fatal("file priorities do not match selected files")
			}
			requireOK(t, e.StartFile(hash, "sample/second.bin"))
			if underlying.Files()[1].Priority() != torrent.PiecePriorityNormal {
				t.Fatal("starting file did not change priority")
			}
			requireOK(t, e.StopFile(hash, "sample/first.bin"))
			requireOK(t, e.StopFile(hash, "sample/second.bin"))
			if e.GetTorrents()[hash].Started {
				t.Fatal("all files stopped but torrent is running")
			}
			requireOK(t, e.StartTorrent(hash))
			if !e.GetTorrents()[hash].Files[1].Started {
				t.Fatal("starting empty selection must select all files")
			}
			if err := e.StopFile(hash, "missing"); err == nil {
				t.Fatal("missing file accepted")
			}
		})
	}
}

func TestMemoryLimitProfiles(t *testing.T) {
	defaults := torrent.NewDefaultClientConfig()
	unlimited := torrent.NewDefaultClientConfig()
	applyMemoryLimit(unlimited, math.MaxInt64)
	if unlimited.EstablishedConnsPerTorrent != defaults.EstablishedConnsPerTorrent ||
		unlimited.MaxUnverifiedBytes != defaults.MaxUnverifiedBytes ||
		unlimited.PieceHashersPerTorrent != defaults.PieceHashersPerTorrent {
		t.Fatal("default runtime memory limit changed torrent performance settings")
	}
	medium := torrent.NewDefaultClientConfig()
	applyMemoryLimit(medium, 512<<20)
	if medium.EstablishedConnsPerTorrent != 32 || medium.HalfOpenConnsPerTorrent != 8 ||
		medium.TotalHalfOpenConns != 32 || medium.TorrentPeersHighWater != 200 ||
		medium.MaxAllocPeerRequestDataPerConn != 256<<10 || medium.MaxUnverifiedBytes != 32<<20 ||
		medium.PieceHashersPerTorrent != 1 {
		t.Fatalf("unexpected 512 MiB profile: %+v", medium)
	}
	small := torrent.NewDefaultClientConfig()
	applyMemoryLimit(small, 128<<20)
	if small.EstablishedConnsPerTorrent != 16 || small.HalfOpenConnsPerTorrent != 4 ||
		small.TotalHalfOpenConns != 16 || small.TorrentPeersHighWater != 100 ||
		small.MaxAllocPeerRequestDataPerConn != 128<<10 || small.MaxUnverifiedBytes != 8<<20 ||
		small.PieceHashersPerTorrent != 1 {
		t.Fatalf("unexpected 128 MiB profile: %+v", small)
	}
}

func TestSnapshotsAndFileBusy(t *testing.T) {
	e := testEngine(t, testConfig(t))
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrent(spec))
	first := e.GetTorrents()
	first[hash].Files[0].Path = "modified"
	first[hash].Started = true
	delete(first, hash)
	next := e.GetTorrents()[hash]
	if next.Files[0].Path != "sample/first.bin" || next.Started || next.t != nil || next.Files[0].f != nil {
		t.Fatal("snapshot leaked internal state")
	}
	summary := e.GetTorrentSummaries()[hash]
	if summary.FileCount != 2 || summary.Files != nil || summary.Size != next.Size || summary.Downloaded != next.Downloaded {
		t.Fatalf("invalid lightweight summary: %+v", summary)
	}
	files, err := e.GetTorrentFiles(hash)
	requireOK(t, err)
	files[0].Path = "detached"
	files, err = e.GetTorrentFiles(hash)
	requireOK(t, err)
	if files[0].Path != "sample/first.bin" {
		t.Fatal("file-only snapshot leaked internal state")
	}
	for _, path := range []string{"sample/first.bin", "sample", ".", ".cloud-torrent/state.json"} {
		if !e.FileBusy(path) {
			t.Errorf("managed path not protected: %s", path)
		}
	}
	if e.FileBusy("sample-other") || e.FileBusy("sample/unrelated.bin") {
		t.Fatal("unrelated files incorrectly protected")
	}
	e.mut.Lock()
	underlying := e.ts[hash].t
	e.mut.Unlock()
	blocked, err := e.DeleteTorrentsUsing("sample/first.bin")
	requireOK(t, err)
	if blocked {
		t.Fatal("loaded torrent unexpectedly blocked automatic removal")
	}
	select {
	case <-underlying.Closed():
	default:
		t.Fatal("automatic removal returned before torrent storage was released")
	}
	if e.FileBusy("sample") {
		t.Fatal("automatically removed torrent still owns files")
	}
}

func TestRestartRestoresMetadataSelectionAndMagnets(t *testing.T) {
	config := testConfig(t)
	e := testEngine(t, config)
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrent(spec))
	requireOK(t, e.StartFile(hash, "sample/second.bin"))
	pending := "0123456789012345678901234567890123456789"
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btih:"+pending+"&dn=waiting"))
	if !e.FileBusy(".") {
		t.Fatal("pending metadata did not protect the download root")
	}
	if e.FileBusy("unknown-magnet-file.bin") {
		t.Fatal("pending metadata blocked unrelated download paths")
	}
	blocked, err := e.DeleteTorrentsUsing(".")
	requireOK(t, err)
	if !blocked || len(e.GetTorrents()) != 2 {
		t.Fatal("download root deletion was not blocked without changing transfers")
	}
	blocked, err = e.DeleteTorrentsUsing("unknown-magnet-file.bin")
	requireOK(t, err)
	if blocked || len(e.GetTorrents()) != 2 {
		t.Fatal("pending metadata blocked unrelated path deletion or dropped transfers")
	}
	requireOK(t, e.Close())
	restored := testEngine(t, config)
	torrents := restored.GetTorrents()
	if len(torrents) != 2 || !torrents[hash].Loaded || !torrents[hash].Started ||
		torrents[hash].Files[0].Started || !torrents[hash].Files[1].Started {
		t.Fatal("metadata or file selection not restored", torrents)
	}

	if torrents[pending].Loaded || torrents[pending].Started {
		t.Fatal("pending magnet state changed")
	}
	requireOK(t, restored.DeleteTorrent(hash))
	requireOK(t, restored.Close())
	again := testEngine(t, config)
	if _, ok := again.GetTorrents()[hash]; ok {
		t.Fatal("deleted torrent resurrected")
	}
}

func TestMetadataArrivalDoesNotRestartPausedMagnet(t *testing.T) {
	config := testConfig(t)
	config.AutoStart = true
	e := testEngine(t, config)
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btih:"+hash))
	requireOK(t, e.StopTorrent(hash))
	e.mut.Lock()
	underlying := e.ts[hash].t
	e.mut.Unlock()
	requireOK(t, underlying.SetInfoBytes(spec.InfoBytes))
	e.workers.Wait()
	snapshot := e.GetTorrents()[hash]
	if !snapshot.Loaded || snapshot.Started || underlying.Files()[0].Priority() != torrent.PiecePriorityNone {
		t.Fatal("metadata arrival restarted a paused magnet")
	}
	records, err := loadState(e.cacheDir, e.config.DownloadDirectory)
	requireOK(t, err)
	if len(records) != 1 || len(records[0].MetaInfo) == 0 {
		t.Fatal("received magnet metadata was not persisted")
	}
	requireOK(t, e.Close())
	restored := testEngine(t, config)
	if restored.GetTorrents()[hash].Started || !restored.GetTorrents()[hash].Loaded {
		t.Fatal("restored metadata lost paused state")
	}
}

func TestSavedStateIdentityValidation(t *testing.T) {
	spec := testSpec(t)
	valid := savedTorrent{InfoHash: spec.InfoHash.HexString(), Magnet: specMagnet(spec)}
	requireOK(t, validateRecords([]savedTorrent{valid}))
	if err := validateRecords([]savedTorrent{valid, valid}); err == nil {
		t.Fatal("duplicate torrent records accepted")
	}
	invalid := valid
	invalid.InfoHash = strings.Repeat("0", 40)
	if err := validateRecords([]savedTorrent{invalid}); err == nil {
		t.Fatal("metadata identity mismatch accepted")
	}
}

func TestReconfigurePreservesStateAndRollsBack(t *testing.T) {
	c := testConfig(t)
	e := testEngine(t, c)
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrent(spec))
	requireOK(t, e.StartFile(hash, "sample/first.bin"))
	for _, port := range []int{-1, 0, 65536} {
		bad := c
		bad.IncomingPort = port
		if err := e.Configure(bad); err == nil {
			t.Fatalf("invalid port %d accepted", port)
		}
		if !e.GetTorrents()[hash].Started {
			t.Fatal("invalid configuration mutated torrent")
		}
	}
	c.EnableUpload = true
	c.DisableEncryption = true
	requireOK(t, e.Configure(c))
	if !e.GetTorrents()[hash].Files[0].Started || e.GetTorrents()[hash].Files[1].Started {
		t.Fatal("reconfigure lost selection")
	}
	busy, err := net.Listen("tcp4", "0.0.0.0:0")
	requireOK(t, err)
	defer busy.Close()
	bad := c
	bad.IncomingPort = busy.Addr().(*net.TCPAddr).Port
	configErr := e.Configure(bad)
	if configErr == nil {
		t.Fatal("occupied port accepted")
	}
	snapshot := e.GetTorrents()[hash]
	if !e.Config().Equal(c) || snapshot == nil || !snapshot.Started {
		t.Fatal("failed reconfiguration did not restore old client:", configErr)
	}
	bad = c
	bad.DownloadDirectory = testDirectory(t)
	if err := e.Configure(bad); err == nil {
		t.Fatal("directory migration silently discarded existing data")
	}
}

func TestChangingDownloadDirectoryDoesNotSwitchConfigurationState(t *testing.T) {
	destination := testConfig(t)
	stored := testEngine(t, destination)
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, stored.NewTorrent(spec))
	requireOK(t, stored.StartFile(hash, "sample/second.bin"))
	requireOK(t, stored.Close())

	original := testConfig(t)
	e := testEngine(t, original)
	busy, err := net.Listen("tcp4", "0.0.0.0:0")
	requireOK(t, err)
	defer busy.Close()
	bad := original
	bad.DownloadDirectory = destination.DownloadDirectory
	bad.IncomingPort = busy.Addr().(*net.TCPAddr).Port
	if err := e.Configure(bad); err == nil {
		t.Fatal("occupied destination port was accepted")
	}
	if !e.Config().Equal(original) || len(e.GetTorrents()) != 0 {
		t.Fatal("rollback restored destination torrents into the original directory")
	}
	changed := original
	changed.DownloadDirectory = destination.DownloadDirectory
	requireOK(t, e.Configure(changed))
	if len(e.GetTorrents()) != 0 || e.Config().StateDirectory != original.StateDirectory {
		t.Fatal("changing download storage switched persistent session identity")
	}
	restored := testEngine(t, destination)
	if snapshot := restored.GetTorrents()[hash]; snapshot == nil || !snapshot.Files[1].Started || snapshot.Files[0].Started {
		t.Fatal("another configuration's saved session was modified")
	}
}

func TestEmptyFileAndTorrentAreComplete(t *testing.T) {
	for _, entireTorrentEmpty := range []bool{false, true} {
		name := map[bool]string{false: "empty-file", true: "empty-torrent"}[entireTorrentEmpty]
		t.Run(name, func(t *testing.T) {
			info := metainfo.Info{
				Name: name, PieceLength: 16384, Pieces: []byte{},
				Files: []metainfo.FileInfo{{Length: 0, Path: []string{"empty.txt"}}},
			}
			if !entireTorrentEmpty {
				hash := sha1.Sum(make([]byte, 16384))
				info.Pieces = hash[:]
				info.Files = append(info.Files, metainfo.FileInfo{Length: 16384, Path: []string{"data.bin"}})
			}
			data, err := bencode.Marshal(info)
			requireOK(t, err)
			spec, err := torrent.TorrentSpecFromMetaInfoErr(&metainfo.MetaInfo{InfoBytes: data})
			requireOK(t, err)
			e := testEngine(t, testConfig(t))
			requireOK(t, e.NewTorrent(spec))
			snapshot := e.GetTorrents()[spec.InfoHash.HexString()]
			if snapshot.Files[0].Size != 0 || snapshot.Files[0].Percent != 100 {
				t.Fatal("zero-byte file is not complete")
			}
			if entireTorrentEmpty && snapshot.Percent != 100 {
				t.Fatal("zero-byte torrent is not complete")
			}
		})
	}
}

func TestValidationAndEncryption(t *testing.T) {
	for _, hash := range []string{"", "0", strings.Repeat("0", 39), strings.Repeat("0", 41),
		strings.Repeat("0", 400), strings.Repeat("z", 40), strings.Repeat("z", 64)} {
		if _, err := normalizeInfoHash(hash); err == nil {
			t.Errorf("invalid hash accepted: %q", hash)
		}
	}
	for _, length := range []int{40, 64} {
		hash, err := normalizeInfoHash(strings.Repeat("A", length))
		requireOK(t, err)
		if hash != strings.Repeat("a", length) {
			t.Fatal("infohash was not normalized")
		}
	}
	c := testConfig(t)
	c.DisableEncryption = true
	config := c.clientConfig()
	if config.HeaderObfuscationPolicy.Preferred || !config.HeaderObfuscationPolicy.RequirePreferred ||
		config.CryptoProvides != mse.CryptoMethodPlaintext {
		t.Fatal("DisableEncryption not enforced")
	}
	c.DownloadDirectory = " "
	if err := c.Validate(); err == nil {
		t.Fatal("empty download directory accepted")
	}
	e := testEngine(t, testConfig(t))
	if err := e.NewTorrent(nil); err == nil {
		t.Fatal("nil torrent accepted")
	}
	if err := e.NewMagnet("https://invalid"); err == nil {
		t.Fatal("invalid magnet accepted")
	}
	for _, name := range []string{"..", "/absolute", ".cloud-torrent", "a\\b", "a/b"} {
		info := metainfo.Info{Name: name, Length: 1, PieceLength: 16384, Pieces: make([]byte, 20)}
		data, err := bencode.Marshal(info)
		requireOK(t, err)
		if err := validateInfo(data); err == nil {
			t.Errorf("unsafe metadata name accepted: %q", name)
		}
	}
}

func TestInvalidTorrentIdentityIsRejected(t *testing.T) {
	e := testEngine(t, testConfig(t))
	for _, uri := range []string{
		"magnet:?xt=urn:btih:" + strings.Repeat("0", 40),
		"magnet:?xt=urn:btmh:1220" + strings.Repeat("0", 64),
		"magnet:?xt=urn:btih:" + strings.Repeat("1", 40) + "&xt=urn:btmh:1220" + strings.Repeat("1", 64),
	} {
		t.Run(uri, func(t *testing.T) {
			defer func() {
				if value := recover(); value != nil {
					t.Fatalf("invalid torrent identity panicked: %v", value)
				}
			}()
			if err := e.NewMagnet(uri); err == nil {
				t.Fatal("invalid torrent identity accepted")
			}
		})
	}
	t.Run("empty specification", func(t *testing.T) {
		if err := e.NewTorrent(&torrent.TorrentSpec{}); err == nil {
			t.Fatal("empty torrent specification accepted")
		}
	})
	if len(e.GetTorrents()) != 0 {
		t.Fatal("invalid torrents changed the engine")
	}
	requireOK(t, e.NewTorrent(testSpec(t)))
}

func TestInvalidSavedTorrentIdentityIsRejected(t *testing.T) {
	for _, record := range []savedTorrent{
		{InfoHash: strings.Repeat("0", 40), Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("0", 40)},
		{InfoHash: strings.Repeat("1", 40), Magnet: "magnet:?xt=urn:btmh:1220" + strings.Repeat("1", 64)},
		{InfoHash: strings.Repeat("1", 40), Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("1", 40) + "&xt=urn:btmh:1220" + strings.Repeat("1", 64)},
	} {
		if err := validateRecords([]savedTorrent{record}); err == nil {
			t.Errorf("invalid saved identity accepted: %s", record.Magnet)
		}
	}
}

func TestHybridMagnetIdentitySurvivesRestart(t *testing.T) {
	config := testConfig(t)
	e := testEngine(t, config)
	hash := strings.Repeat("2", 40)
	uri := "magnet:?xt=urn:btih:" + hash + "&xt=urn:btmh:1220" + strings.Repeat("3", 64)
	requireOK(t, e.NewMagnet(uri))
	requireOK(t, e.Close())
	restored := testEngine(t, config)
	if restored.GetTorrents()[hash] == nil {
		t.Fatal("valid hybrid magnet was not restored")
	}
}

func TestCorruptStateAndSymlinkAreRejected(t *testing.T) {
	c := testConfig(t)
	dir, err := prepareStateDirectory(c.StateDirectory)
	requireOK(t, err)
	requireOK(t, os.WriteFile(filepath.Join(dir, "state.json"), []byte("{"), 0600))
	e := New()
	if err := e.Configure(c); err == nil {
		e.Close()
		t.Fatal("corrupt state ignored")
	}
	requireOK(t, os.Remove(filepath.Join(dir, "state.json")))
	requireOK(t, os.Rename(dir, dir+".real"))
	requireOK(t, os.Symlink(testDirectory(t), dir))
	if err := e.Configure(c); err == nil {
		e.Close()
		t.Fatal("symlink state directory accepted")
	}
}

func TestStateFailureDoesNotChangeSelection(t *testing.T) {
	e := testEngine(t, testConfig(t))
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrent(spec))
	// A directory at the destination forces atomic rename to fail, even as root.
	e.mut.Lock()
	e.cacheDir = filepath.Join(e.config.DownloadDirectory, "state-failure")
	requireOK(t, os.MkdirAll(filepath.Join(e.cacheDir, "state.json"), 0700))
	e.mut.Unlock()
	if err := e.StartTorrent(hash); err == nil {
		t.Fatal("state write unexpectedly succeeded")
	}
	if e.GetTorrents()[hash].Started {
		t.Fatal("selection changed despite failed persistence")
	}
	if blocked, err := e.DeleteTorrentsUsing("sample"); blocked || err == nil {
		t.Fatal("automatic torrent removal accepted failed persistence")
	}
	if e.GetTorrents()[hash] == nil {
		t.Fatal("automatic torrent removal was not rolled back")
	}
	e.mut.Lock()
	e.cacheDir = e.config.StateDirectory
	e.mut.Unlock()
}

func TestConcurrentOperationsAndClose(t *testing.T) {
	c := testConfig(t)
	e := testEngine(t, c)
	spec := testSpec(t)
	hash := spec.InfoHash.HexString()
	requireOK(t, e.NewTorrent(spec))
	requireOK(t, e.NewMagnet("magnet:?xt=urn:btih:0123456789012345678901234567890123456789"))
	var workers sync.WaitGroup
	for i := range 7 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for range 20 {
				switch i {
				case 0:
					e.Config()
				case 1:
					snapshots := e.GetTorrents()
					for _, snapshot := range snapshots {
						snapshot.Name = "client change"
					}
				case 2:
					_ = e.StartTorrent(hash)
					_ = e.StopTorrent(hash)
				case 3:
					_ = e.StartFile(hash, "sample/first.bin")
					_ = e.StopFile(hash, "sample/first.bin")
				case 4:
					e.FileBusy("sample")
				case 5:
					_ = e.Configure(c)
				case 6:
					e.FilesReady([]string{"sample", "sample/first.bin", "unmanaged.txt"})
				}
			}
		}()
	}
	workers.Wait()
	done := make(chan error, 1)
	go func() { done <- e.Close() }()
	select {
	case err := <-done:
		requireOK(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not cancel pending metadata worker")
	}
	if err := e.Configure(c); err == nil {
		t.Fatal("closed engine reopened")
	}
	if err := e.StartTorrent(hash); err == nil {
		t.Fatal("closed engine accepted operation")
	}
	data, err := os.ReadFile(filepath.Join(c.StateDirectory, "state.json"))
	requireOK(t, err)
	var state savedState
	requireOK(t, json.Unmarshal(data, &state))
	if len(state.Torrents) != 2 {
		t.Fatal("concurrent updates corrupted state")
	}
}
