package engine

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jpillora/cloud-torrent/internal/ed2k"
)

func allowLocalTestDialer(e *Engine) {
	e.SetNetworkDialer(func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	})
}

func TestHTTPMultiSegmentReviewPersistenceAndSSRF(t *testing.T) {
	cfg := testConfig(t)
	cfg.AutoStart = true
	cfg.EnableUpload = true
	cfg.EnableSeeding = true
	e := testEngine(t, cfg)

	// 1. Default dialer must block private/loopback HTTP & eD2K destinations (SSRF defense).
	payload := make([]byte, 5<<20+12345) // > 4 MiB so multi-range workers run
	for i := range payload {
		payload[i] = byte((i * 19) % 251)
	}
	var rangeHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Range"), "bytes=") && r.Header.Get("Range") != "bytes=0-0" {
			rangeHits.Add(1)
		}
		w.Header().Set("Content-Disposition", `attachment; filename="Sample.Movie.2026.1080p.mp4"`)
		w.Header().Set("ETag", `"v1-strong-etag"`)
		http.ServeContent(w, r, "Sample.Movie.2026.1080p.mp4", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer srv.Close()

	blockedID, err := e.NewHTTP(srv.URL + "/download?id=1")
	requireOK(t, err)
	waitFor(t, "SSRF error on loopback HTTP download", func() bool {
		snap := e.GetTorrents()[blockedID]
		return snap != nil && snap.Status == "error" && strings.Contains(snap.Error, "private or reserved")
	})
	requireOK(t, e.DeleteTorrent(blockedID))

	// 2. Enable local dialer for test server; verify Review mode probes filename/size without writing to disk.
	allowLocalTestDialer(e)
	id, err := e.NewHTTPWithOptions(srv.URL+"/download?id=2", HTTPAddOptions{AddOptions: AddOptions{Review: true}})
	requireOK(t, err)
	waitFor(t, "HTTP review metadata probe", func() bool {
		snap := e.GetTorrents()[id]
		return snap != nil && snap.Loaded && snap.Status == "review" && snap.Size == int64(len(payload))
	})
	snap := e.GetTorrents()[id]
	if snap.Protocol != ProtocolHTTP || snap.Name != "Sample.Movie.2026.1080p.mp4" {
		t.Fatalf("unexpected probed HTTP transfer: %+v", snap)
	}
	targetDisk := filepath.Join(cfg.DownloadDirectory, "Sample.Movie.2026.1080p.mp4")
	if _, err := os.Stat(targetDisk); !os.IsNotExist(err) {
		t.Fatalf("review probe must not create file in Downloads before confirmation: %v", err)
	}

	// Confirm selection -> multi-range download completes with Status == "complete" (never "seeding" for HTTP!).
	requireOK(t, e.ConfirmSelection(id, Selection{All: true}))
	waitFor(t, "multi-segment HTTP completion", func() bool {
		cur := e.GetTorrents()[id]
		return cur != nil && cur.Ready && cur.Status == "complete"
	})
	if rangeHits.Load() < 2 {
		t.Fatalf("expected multi-segment Range requests (>=2), got %d", rangeHits.Load())
	}
	diskBytes, err := os.ReadFile(targetDisk)
	requireOK(t, err)
	if !bytes.Equal(diskBytes, payload) {
		t.Fatal("downloaded HTTP file does not match served payload")
	}

	// 3. Restart Engine from state.json and verify transfer persists as verified/complete!
	requireOK(t, e.Close())
	restored := New()
	allowLocalTestDialer(restored)
	requireOK(t, restored.Configure(cfg))
	defer func() { requireOK(t, restored.Close()) }()

	rSnap := restored.GetTorrents()[id]
	if rSnap == nil || rSnap.Protocol != ProtocolHTTP || !rSnap.Ready || rSnap.Status != "complete" {
		t.Fatalf("restored HTTP transfer lost state: %+v", rSnap)
	}

	// PurgeTorrent returns the relative path for surgical cleanup.
	purged, err := restored.PurgeTorrent(id)
	requireOK(t, err)
	if len(purged) != 1 || purged[0] != "Sample.Movie.2026.1080p.mp4" {
		t.Fatalf("unexpected purge paths: %+v", purged)
	}
}

func TestED2KMultiPartEngineTransferAndHybridWebSeed(t *testing.T) {
	cfg := testConfig(t)
	cfg.AutoStart = true
	e := testEngine(t, cfg)
	allowLocalTestDialer(e)

	// Build a multi-part file (PartSize + 300 KiB = ~9.8 MiB)
	fileSize := ed2k.PartSize + 300*1024
	content := make([]byte, fileSize)
	for i := range content {
		content[i] = byte((i * 13) % 253)
	}
	fileHash, partHashes, _, err := ed2k.ComputeHashes(bytes.NewReader(content), fileSize)
	requireOK(t, err)

	// Start real TCP eD2K peer + server + HTTP webseed!
	peerLn, err := net.Listen("tcp", "127.0.0.1:0")
	requireOK(t, err)
	defer peerLn.Close()
	shared := &ed2k.SharedFile{
		Name:       "Cinema.Paradiso.1988.1080p.mkv",
		Size:       fileSize,
		Hash:       fileHash,
		PartHashes: partHashes,
		Reader:     bytes.NewReader(content),
	}
	go func() {
		for {
			c, aErr := peerLn.Accept()
			if aErr != nil {
				return
			}
			go ed2k.ServePeerConn(c, ed2k.NewUserHash(), 4662, func(h [16]byte) *ed2k.SharedFile {
				if h == fileHash {
					return shared
				}
				return nil
			}, nil)
		}
	}()

	srvLn, err := net.Listen("tcp", "127.0.0.1:0")
	requireOK(t, err)
	defer srvLn.Close()
	go func() {
		for {
			c, aErr := srvLn.Accept()
			if aErr != nil {
				return
			}
			go ed2k.ServeServerConn(c, []ed2k.IndexEntry{{
				SearchFile: ed2k.SearchFile{
					Hash:            fileHash,
					Name:            shared.Name,
					Size:            shared.Size,
					Sources:         5,
					CompleteSources: 5,
				},
				Peers: []string{peerLn.Addr().String()},
			}})
		}
	}()

	webSeed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, shared.Name, time.Unix(1700000000, 0), bytes.NewReader(content))
	}))
	defer webSeed.Close()

	// Register the local eD2K server via ed2k://|server|...|/
	srvHost, srvPort, _ := net.SplitHostPort(srvLn.Addr().String())
	_, err = e.NewED2K(fmt.Sprintf("ed2k://|server|%s|%s|/", srvHost, srvPort))
	requireOK(t, err)

	// Add the eD2K file link (without direct peer IP in the link so server source discovery + webseed work together!)
	ed2kURI := fmt.Sprintf(
		"ed2k://|file|%s|%d|%s|s=%s/cinema.mkv|/",
		shared.Name,
		fileSize,
		strings.ToUpper(hex.EncodeToString(fileHash[:])),
		webSeed.URL,
	)
	id, err := e.NewED2K(ed2kURI)
	requireOK(t, err)

	waitFor(t, "eD2K multi-part download & MD4 verification", func() bool {
		cur := e.GetTorrents()[id]
		return cur != nil && cur.Ready && (cur.Status == "complete" || cur.Status == "seeding")
	})

	snap := e.GetTorrents()[id]
	if snap.Protocol != ProtocolED2K || snap.Size != fileSize || snap.Downloaded != fileSize {
		t.Fatalf("unexpected completed eD2K snapshot: %+v", snap)
	}
	gotDisk, err := os.ReadFile(filepath.Join(cfg.DownloadDirectory, shared.Name))
	requireOK(t, err)
	if !bytes.Equal(gotDisk, content) {
		t.Fatal("downloaded eD2K file bytes do not match expected content")
	}
}

func TestHTTPRangeIntolerantIfRangeResetExpiredRedirectAndFilenameCollision(t *testing.T) {
	cfg := testConfig(t)
	cfg.AutoStart = true
	e := testEngine(t, cfg)
	allowLocalTestDialer(e)

	// 1. Server that rejects Range: bytes=0-0 with HTTP 416 must fall back to plain GET!
	bodyA := bytes.Repeat([]byte("range-intolerant-payload-"), 2000)
	longCJKName := strings.Repeat("超长文件名测试电影蓝光原盘", 10) + ".mkv"
	srvNoRange := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			http.Error(w, "range forbidden", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Type", "video/x-matroska")
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(bodyA)))
		_, _ = w.Write(bodyA)
	}))
	defer srvNoRange.Close()

	id1, err := e.NewHTTP(srvNoRange.URL + "/files/" + longCJKName + "?dl=1")
	requireOK(t, err)
	id2, err := e.NewHTTP(srvNoRange.URL + "/files/" + longCJKName + "?dl=2")
	requireOK(t, err)
	waitFor(t, "range-intolerant HTTP downloads", func() bool {
		t1 := e.GetTorrents()[id1]
		t2 := e.GetTorrents()[id2]
		return t1 != nil && t1.Ready && t2 != nil && t2.Ready
	})
	t1 := e.GetTorrents()[id1]
	t2 := e.GetTorrents()[id2]
	if t1.Name == t2.Name || len(t1.Name) > 240 || len(t2.Name) > 240 {
		t.Fatalf("expected distinct <=240B names, got %q and %q", t1.Name, t2.Name)
	}

	// 2. Presigned redirect expiry (403 on stale finalURL) + If-Range remote ETag update (200 on stale segment)!
	v1Payload := bytes.Repeat([]byte("V1-OLD-"), 750000) // > 4 MiB
	v2Payload := bytes.Repeat([]byte("V2-NEW!"), 760000) // > 4 MiB, updated content & ETag!
	var serveV2 atomic.Bool
	cdnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") == "expired" {
			http.Error(w, "presigned URL expired", http.StatusForbidden)
			return
		}
		if serveV2.Load() {
			w.Header().Set("ETag", `"v2-etag"`)
			http.ServeContent(w, r, "Release.mp4", time.Unix(1700000100, 0), bytes.NewReader(v2Payload))
			return
		}
		w.Header().Set("ETag", `"v1-etag"`)
		http.ServeContent(w, r, "Release.mp4", time.Unix(1700000000, 0), bytes.NewReader(v1Payload))
	}))
	defer cdnSrv.Close()

	originSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cdnSrv.URL+"/Release.mp4?token=fresh", http.StatusFound)
	}))
	defer originSrv.Close()

	// Pre-populate stale finalURL (expired token) + stale segment 0 from v1 while server now serves v2!
	serveV2.Store(true)
	id3, err := e.NewHTTPWithOptions(originSrv.URL+"/latest", HTTPAddOptions{
		AddOptions:    AddOptions{Review: true},
		FinalURL:      cdnSrv.URL + "/Release.mp4?token=expired",
		Filename:      "Release.mp4",
		Size:          int64(len(v1Payload)),
		ETag:          `"v1-etag"`,
		AcceptRanges:  true,
		MetadataKnown: true,
	})
	requireOK(t, err)
	// Inject a stale v1 segment on disk + completedSegs[0]=true to prove If-Range/ETag mismatch wipes stale bytes!
	stalePath := filepath.Join(cfg.DownloadDirectory, "Release.mp4")
	requireOK(t, os.WriteFile(stalePath, v1Payload[:4<<20], 0640))
	e.mut.Lock()
	e.ts[id3].ext.mu.Lock()
	e.ts[id3].ext.completedSegs[0] = true
	e.ts[id3].ext.downloaded = 4 << 20
	e.ts[id3].ext.mu.Unlock()
	e.mut.Unlock()

	requireOK(t, e.ConfirmSelection(id3, Selection{All: true}))
	waitFor(t, "expired redirect + If-Range ETag change recovery", func() bool {
		cur := e.GetTorrents()[id3]
		return cur != nil && cur.Ready && cur.Status == "complete"
	})
	gotRelease, err := os.ReadFile(stalePath)
	requireOK(t, err)
	if !bytes.Equal(gotRelease, v2Payload) {
		t.Fatalf("expected clean v2 payload (%d bytes), got %d bytes", len(v2Payload), len(gotRelease))
	}
}

func TestED2KCorruptWebSeedLateHashSetAndLiveRateLimitReconfigure(t *testing.T) {
	cfg := testConfig(t)
	cfg.AutoStart = true
	e := testEngine(t, cfg)
	allowLocalTestDialer(e)

	fileSize := ed2k.PartSize + 256*1024
	cleanContent := make([]byte, fileSize)
	for i := range cleanContent {
		cleanContent[i] = byte((i * 29) % 251)
	}
	fileHash, partHashes, _, err := ed2k.ComputeHashes(bytes.NewReader(cleanContent), fileSize)
	requireOK(t, err)

	// WebSeed serves CORRUPT bytes on the first request so Part 0 finishes BEFORE peer's delayed OP_HASHSETANSWER!
	corruptContent := append([]byte(nil), cleanContent...)
	corruptContent[100] ^= 0xFF
	var webSeedHits atomic.Int32
	badSeed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if webSeedHits.Add(1) == 1 {
			http.ServeContent(w, r, "Film.mkv", time.Unix(1700000000, 0), bytes.NewReader(corruptContent))
			return
		}
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	defer badSeed.Close()

	// Clean eD2K peer delays 250ms before accepting so WebSeed finishes corrupt Part 0 first!
	peerLn, err := net.Listen("tcp", "127.0.0.1:0")
	requireOK(t, err)
	defer peerLn.Close()
	shared := &ed2k.SharedFile{
		Name:       "LateHashSet.2026.1080p.mkv",
		Size:       fileSize,
		Hash:       fileHash,
		PartHashes: partHashes,
		Reader:     bytes.NewReader(cleanContent),
	}
	go func() {
		for {
			c, aErr := peerLn.Accept()
			if aErr != nil {
				return
			}
			go func(conn net.Conn) {
				time.Sleep(250 * time.Millisecond)
				ed2k.ServePeerConn(conn, ed2k.NewUserHash(), 4662, func(h [16]byte) *ed2k.SharedFile {
					if h == fileHash {
						return shared
					}
					return nil
				}, nil)
			}(c)
		}
	}()

	uri := fmt.Sprintf(
		"ed2k://|file|%s|%d|%s|s=%s/Film.mkv|/|sources,%s|/",
		shared.Name,
		fileSize,
		strings.ToUpper(hex.EncodeToString(fileHash[:])),
		badSeed.URL,
		peerLn.Addr().String(),
	)
	id, err := e.NewED2K(uri)
	requireOK(t, err)

	// Reconfigure DownloadRateLimit live while eD2K transfer is active to verify race-free config updates!
	updatedCfg := cfg
	updatedCfg.DownloadRateLimit = 50 << 20
	requireOK(t, e.Configure(updatedCfg))

	waitFor(t, "eD2K recovery from corrupt WebSeed part after late OP_HASHSETANSWER", func() bool {
		cur := e.GetTorrents()[id]
		return cur != nil && cur.Ready
	})

	diskData, err := os.ReadFile(filepath.Join(cfg.DownloadDirectory, shared.Name))
	requireOK(t, err)
	if !bytes.Equal(diskData, cleanContent) {
		t.Fatal("expected corrupt WebSeed part to be invalidated by late hashset and repaired by peer")
	}
}

func TestEngineToEngineED2KSeedingHTTPCompleteAndStreamUnblockOnStop(t *testing.T) {
	seederCfg := testConfig(t)
	seederCfg.AutoStart = true
	seederCfg.EnableUpload = true
	seederCfg.EnableSeeding = true
	seederCfg.CompletedRetentionHours = 0
	seeder := testEngine(t, seederCfg)
	allowLocalTestDialer(seeder)

	seedPort := seeder.ED2KListenPort()
	if seedPort <= 0 {
		t.Fatalf("expected active eD2K listen port when EnableUpload=true, got %d", seedPort)
	}

	// Prepare a 2-part eD2K file served initially via WebSeed to seeder, then seeded purely over eD2K TCP to leecher!
	fileSize := ed2k.PartSize + 128*1024
	payload := make([]byte, fileSize)
	for i := range payload {
		payload[i] = byte((i * 19) % 253)
	}
	fileHash, _, _, err := ed2k.ComputeHashes(bytes.NewReader(payload), fileSize)
	requireOK(t, err)

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Seeded.Film.2026.mkv", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer origin.Close()

	seedURI := fmt.Sprintf("ed2k://|file|Seeded.Film.2026.mkv|%d|%s|s=%s/Seeded.Film.2026.mkv|/",
		fileSize, strings.ToUpper(hex.EncodeToString(fileHash[:])), origin.URL)
	ed2kID, err := seeder.NewED2K(seedURI)
	requireOK(t, err)

	waitFor(t, "seeder eD2K download complete and seeding", func() bool {
		cur := seeder.GetTorrents()[ed2kID]
		return cur != nil && cur.Ready && cur.Status == "seeding"
	})

	// CompleteTorrent must keep seeding eD2K transfers while EnableSeeding=true!
	completedED2K, err := seeder.CompleteTorrent(ed2kID)
	requireOK(t, err)
	if completedED2K {
		t.Fatal("expected seeding eD2K transfer not to be removed by CompleteTorrent when EnableSeeding=true")
	}

	// HTTP transfer on the same seeding engine MUST auto-complete via CompleteTorrent since HTTP does not seed!
	httpID, err := seeder.NewHTTP(origin.URL + "/Seeded.Film.2026.mkv")
	requireOK(t, err)
	waitFor(t, "HTTP download complete on seeder", func() bool {
		cur := seeder.GetTorrents()[httpID]
		return cur != nil && cur.Ready && cur.Status == "complete" && cur.CompletedAt > 0
	})
	completedHTTP, err := seeder.CompleteTorrent(httpID)
	requireOK(t, err)
	if !completedHTTP {
		t.Fatal("expected finished HTTP transfer to complete when CompletedRetentionHours=0 even with EnableSeeding=true")
	}
	if _, stillPresent := seeder.GetTorrents()[httpID]; stillPresent {
		t.Fatal("expected completed HTTP transfer to leave active map while keeping file on disk")
	}

	// Leecher downloads purely from seeder's inbound eD2K listener (no WebSeed)!
	leecherCfg := testConfig(t)
	leecherCfg.AutoStart = true
	leecher := testEngine(t, leecherCfg)
	allowLocalTestDialer(leecher)

	leechURI := fmt.Sprintf("ed2k://|file|Seeded.Film.2026.mkv|%d|%s|/|sources,127.0.0.1:%d|/",
		fileSize, strings.ToUpper(hex.EncodeToString(fileHash[:])), seedPort)
	leechID, err := leecher.NewED2K(leechURI)
	requireOK(t, err)

	waitFor(t, "leecher eD2K download from seeder engine", func() bool {
		cur := leecher.GetTorrents()[leechID]
		return cur != nil && cur.Ready
	})

	leechedData, err := os.ReadFile(filepath.Join(leecherCfg.DownloadDirectory, "Seeded.Film.2026.mkv"))
	requireOK(t, err)
	if !bytes.Equal(leechedData, payload) {
		t.Fatal("leeched eD2K file mismatch")
	}
	if seeder.GetTorrents()[ed2kID].Uploaded <= 0 {
		t.Fatalf("expected seeder Uploaded > 0 after serving leecher, got %d", seeder.GetTorrents()[ed2kID].Uploaded)
	}

	// Stream reader on an in-progress stalled HTTP transfer must unblock immediately when paused!
	releaseSlow := make(chan struct{})
	defer close(releaseSlow)
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", "1048576")
		if r.Header.Get("Range") == "bytes=0-0" {
			w.Header().Set("Content-Range", "bytes 0-0/1048576")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte{'A'})
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("HEAD"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-r.Context().Done():
		case <-releaseSlow:
		}
	}))
	defer slowSrv.Close()

	slowID, err := leecher.NewHTTP(slowSrv.URL + "/Stalled.2026.mp4")
	requireOK(t, err)
	waitFor(t, "stalled HTTP metadata loaded", func() bool {
		cur := leecher.GetTorrents()[slowID]
		return cur != nil && cur.Loaded && len(cur.Files) == 1
	})

	streamReader, _, err := leecher.OpenStreamReader(context.Background(), "Stalled.2026.mp4")
	requireOK(t, err)
	defer streamReader.Close()
	_, err = streamReader.Seek(512*1024, io.SeekStart)
	requireOK(t, err)

	readErrCh := make(chan error, 1)
	go func() {
		buf := make([]byte, 1024)
		_, rErr := streamReader.Read(buf)
		readErrCh <- rErr
	}()

	time.Sleep(80 * time.Millisecond)
	requireOK(t, leecher.StopTorrent(slowID))

	select {
	case rErr := <-readErrCh:
		if !errors.Is(rErr, ErrStreamUnavailable) {
			t.Fatalf("expected ErrStreamUnavailable on paused external stream, got %v", rErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("externalStreamReader.Read hung after transfer was paused")
	}
}

func TestExternalTransferSecurityBoundsAndSymlinkGuard(t *testing.T) {
	// 1. Oversized eD2K file size (>256 GiB) must be rejected at parse time.
	if _, err := ed2k.ParseLink("ed2k://|file|bomb.mkv|9223372036854775807|31D6CFE0D16AE931B73C59D7E0C089C0|/"); err == nil {
		t.Fatal("expected oversized eD2K file link to be rejected")
	}

	// 2. ParseServerMet must drop 169.254.169.254 link-local metadata & 224.0.0.1 multicast entries.
	var met bytes.Buffer
	met.WriteByte(0x0E)
	_ = binary.Write(&met, binary.LittleEndian, uint32(3))
	for _, ip := range [][4]byte{{169, 254, 169, 254}, {224, 0, 0, 1}, {198, 51, 100, 42}} {
		met.Write(ip[:])
		_ = binary.Write(&met, binary.LittleEndian, uint16(4661))
		_ = binary.Write(&met, binary.LittleEndian, uint32(0))
	}
	servers, err := ed2k.ParseServerMet(met.Bytes())
	requireOK(t, err)
	if len(servers) != 1 || servers[0].Addr != "198.51.100.42:4661" {
		t.Fatalf("expected link-local and multicast server.met entries to be filtered, got %+v", servers)
	}

	cfg := testConfig(t)
	cfg.AutoStart = true
	e := New()
	defer e.Close()
	requireOK(t, e.Configure(cfg))
	allowLocalTestDialer(e)

	// 3. Oversized HTTP Content-Length (>512 GiB) must fail cleanly without OOM or sparse allocation.
	if _, err := e.NewHTTPWithOptions("https://example.com/huge.iso", HTTPAddOptions{Size: MaxHTTPFileSize + 1}); err == nil {
		t.Fatal("expected oversized HTTPAddOptions.Size to be rejected")
	}

	victimPath := filepath.Join(t.TempDir(), "secret.txt")
	requireOK(t, os.WriteFile(victimPath, []byte("DO-NOT-OVERWRITE"), 0600))

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oom.bin":
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", "9000000000000000")
			w.WriteHeader(http.StatusOK)
		case "/planted.mp4":
			_, _ = w.Write([]byte("evil-payload-bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	oomID, err := e.NewHTTP(ts.URL + "/oom.bin")
	requireOK(t, err)
	waitFor(t, "oversized HTTP rejected with error", func() bool {
		cur := e.GetTorrents()[oomID]
		return cur != nil && !cur.Started && strings.Contains(cur.Error, "exceeds maximum supported limit")
	})

	// 4. Pre-planted symlink at target path must never be followed or overwritten!
	plantedID, err := e.NewHTTPWithOptions(ts.URL+"/planted.mp4", HTTPAddOptions{
		Filename:      "planted.mp4",
		Size:          18,
		MetadataKnown: true,
		AddOptions:    AddOptions{Review: true},
	})
	requireOK(t, err)
	symlinkTarget := filepath.Join(cfg.DownloadDirectory, "planted.mp4")
	requireOK(t, os.Symlink(victimPath, symlinkTarget))
	requireOK(t, e.ConfirmSelection(plantedID, Selection{All: true}))

	waitFor(t, "symlink target refused", func() bool {
		cur := e.GetTorrents()[plantedID]
		return cur != nil && !cur.Started && strings.Contains(cur.Error, "non-regular file or symlink")
	})
	gotVictim, err := os.ReadFile(victimPath)
	requireOK(t, err)
	if string(gotVictim) != "DO-NOT-OVERWRITE" {
		t.Fatalf("symlink victim was modified: %q", gotVictim)
	}

	// 5. sanitizeTransferFilename must strip space-padded leading dots and reject dot-traversal.
	if got := sanitizeTransferFilename(" .hidden.mkv ", "fallback.bin"); got != "hidden.mkv" {
		t.Fatalf("expected leading dot after space to be stripped, got %q", got)
	}
	if got := sanitizeTransferFilename(" .. ", "fallback.bin"); got != "fallback.bin" {
		t.Fatalf("expected space-padded traversal to fall back, got %q", got)
	}
}

func TestHTTPTruncatedPartialResumeAndExactPartSizeHashSet(t *testing.T) {
	// 1. Exact PartSize (9,728,000 B) eD2K file must reject poisoned [fileHash] hashset and accept [part0MD4, EmptyMD4].
	exactBuf := bytes.Repeat([]byte{0x5A}, int(ed2k.PartSize))
	rootHash, dataHashes, wireHashes, err := ed2k.ComputeHashes(bytes.NewReader(exactBuf), ed2k.PartSize)
	requireOK(t, err)
	if _, err := ed2k.VerifyHashSet(ed2k.PartSize, rootHash, [][16]byte{rootHash}); err == nil {
		t.Fatal("expected poisoned [rootHash] hashset for exact PartSize file to be rejected")
	}
	verified, err := ed2k.VerifyHashSet(ed2k.PartSize, rootHash, wireHashes)
	requireOK(t, err)
	if len(verified) != 1 || verified[0] != dataHashes[0] {
		t.Fatalf("expected verified dataHashes[0], got %+v", verified)
	}

	// 2. Partial multi-segment HTTP download whose backing file was truncated on disk while offline
	// must NOT zero-fill and skip previously checkpointed segments!
	payload := make([]byte, 5<<20+8192)
	for i := range payload {
		payload[i] = byte((i*31 + 7) % 251)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"stable-etag"`)
		http.ServeContent(w, r, "ResumeCheck.mkv", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer srv.Close()

	cfg := testConfig(t)
	cfg.AutoStart = false
	e := New()
	allowLocalTestDialer(e)
	requireOK(t, e.Configure(cfg))

	id, err := e.NewHTTPWithOptions(srv.URL+"/ResumeCheck.mkv", HTTPAddOptions{
		Filename:      "ResumeCheck.mkv",
		Size:          int64(len(payload)),
		ETag:          `"stable-etag"`,
		AcceptRanges:  true,
		MetadataKnown: true,
	})
	requireOK(t, err)

	// Simulate partial checkpoint where seg 0 was marked complete, then file on disk was truncated to 128 bytes offline.
	diskPath := filepath.Join(cfg.DownloadDirectory, "ResumeCheck.mkv")
	requireOK(t, os.WriteFile(diskPath, payload[:128], 0640))
	e.mut.Lock()
	e.ts[id].ext.mu.Lock()
	e.ts[id].ext.completedSegs[0] = true
	e.ts[id].ext.downloaded = 4 << 20
	e.ts[id].ext.mu.Unlock()
	requireOK(t, e.saveLocked())
	e.mut.Unlock()
	requireOK(t, e.Close())

	restored := New()
	allowLocalTestDialer(restored)
	requireOK(t, restored.Configure(cfg))
	defer func() { requireOK(t, restored.Close()) }()

	if rSnap := restored.GetTorrents()[id]; rSnap == nil || rSnap.Downloaded != 0 {
		t.Fatalf("expected truncated partial HTTP backing file to reset Downloaded to 0, got %+v", rSnap)
	}

	requireOK(t, restored.StartTorrent(id))
	waitFor(t, "re-downloaded full HTTP payload after truncation", func() bool {
		cur := restored.GetTorrents()[id]
		return cur != nil && cur.Ready && cur.Status == "complete"
	})
	got, err := os.ReadFile(diskPath)
	requireOK(t, err)
	if !bytes.Equal(got, payload) {
		t.Fatal("resumed HTTP file had zero-filled/corrupt segment 0 after truncation")
	}
}

func TestChunkedHTTPProgressiveStreamAndCrossProtocolIdentityGuard(t *testing.T) {
	cfg := testConfig(t)
	cfg.AutoStart = true
	e := testEngine(t, cfg)
	allowLocalTestDialer(e)

	// 1. Chunked HTTP stream without Content-Length must NOT prematurely return io.EOF
	// when OpenStreamReader is opened after chunk 1 before chunk 2 arrives!
	chunk1 := bytes.Repeat([]byte("A"), 32*1024)
	chunk2 := bytes.Repeat([]byte("B"), 32*1024)
	sentChunk1 := make(chan struct{})
	releaseChunk2 := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "bytes=0-0" {
			// Simulate server without Content-Length or Range support
			w.Header().Set("Content-Disposition", `attachment; filename="LiveStream.mp4"`)
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="LiveStream.mp4"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(chunk1)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-sentChunk1:
		default:
			close(sentChunk1)
		}
		<-releaseChunk2
		_, _ = w.Write(chunk2)
	}))
	defer srv.Close()

	httpID, err := e.NewHTTP(srv.URL + "/live")
	requireOK(t, err)
	<-sentChunk1
	waitFor(t, "chunk 1 written to disk", func() bool {
		cur := e.GetTorrents()[httpID]
		return cur != nil && cur.Loaded && cur.Downloaded >= int64(len(chunk1)) && !cur.Ready
	})
	midSnap := e.GetTorrents()[httpID]
	if midSnap.Percent != 0 || midSnap.Status == "checking" {
		t.Fatalf("expected unknown-length in-progress HTTP stream to report Percent=0 and not Status=checking, got Percent=%v Status=%q", midSnap.Percent, midSnap.Status)
	}

	reader, _, err := e.OpenStreamReader(context.Background(), "LiveStream.mp4")
	requireOK(t, err)
	defer reader.Close()

	// Release chunk 2 slightly after reader starts reading past chunk 1!
	go func() {
		time.Sleep(150 * time.Millisecond)
		close(releaseChunk2)
	}()
	streamed, err := io.ReadAll(reader)
	requireOK(t, err)
	if len(streamed) != len(chunk1)+len(chunk2) {
		t.Fatalf("expected full %d streamed bytes across chunked HTTP growth, got %d", len(chunk1)+len(chunk2), len(streamed))
	}

	// 2. Adding a BitTorrent magnet whose 40-char v1 infohash collides with an existing HTTP transfer ID must fail cleanly.
	if err := e.NewMagnet("magnet:?xt=urn:btih:" + httpID); err == nil {
		t.Fatal("expected colliding BitTorrent magnet to be rejected when external transfer owns that ID")
	}
}

func TestHTTPDispositionExtensionContiguousRangeAndStreamInfo(t *testing.T) {
	// RFC 5987 filename*, quoted filename, and malformed Content-Disposition parsing.
	for _, tc := range []struct {
		header string
		want   string
	}{
		{`attachment; filename="Movie.2026.mp4"`, "Movie.2026.mp4"},
		{`attachment; filename="fallback.mp4"; filename*=UTF-8''%E4%B8%AD%E6%96%87%E7%94%B5%E5%BD%B1.mkv`, "中文电影.mkv"},
		{`inline; filename*=utf-8'en'Space%20Name.mp4`, "Space Name.mp4"},
		{"", ""},
		{"not-valid;;;", ""},
	} {
		if got := parseContentDispositionFilename(tc.header); got != tc.want {
			t.Fatalf("parseContentDispositionFilename(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}

	// MIME type -> extension mapping including parameters and unknown types.
	for _, tc := range []struct {
		ct   string
		want string
	}{
		{"video/mp4; codecs=avc1", ".mp4"},
		{"video/x-matroska", ".mkv"},
		{"video/webm", ".webm"},
		{"audio/mpeg", ".mp3"},
		{"audio/flac", ".flac"},
		{"application/zip", ".zip"},
		{"application/pdf", ".pdf"},
		{"application/octet-stream", ""},
	} {
		if got := extensionForContentType(tc.ct); got != tc.want {
			t.Fatalf("extensionForContentType(%q) = %q, want %q", tc.ct, got, tc.want)
		}
	}

	// contiguousEndFrom for ranged HTTP segments, non-ranged HTTP, eD2K parts, and verified files.
	httpSegExt := &externalTransfer{
		protocol:      ProtocolHTTP,
		acceptRanges:  true,
		size:          3*httpSegmentSize + 1024,
		completedSegs: map[int]bool{0: true, 1: true, 3: true},
	}
	if got := httpSegExt.contiguousEndFrom(0); got != 2*httpSegmentSize {
		t.Fatalf("ranged HTTP contiguousEndFrom(0) = %d, want %d", got, 2*httpSegmentSize)
	}
	if got := httpSegExt.contiguousEndFrom(3 * httpSegmentSize); got != httpSegExt.size {
		t.Fatalf("ranged HTTP tail contiguousEndFrom = %d, want %d", got, httpSegExt.size)
	}
	httpLinear := &externalTransfer{protocol: ProtocolHTTP, acceptRanges: false, size: 10 << 20, downloaded: 12345}
	if got := httpLinear.contiguousEndFrom(0); got != 12345 {
		t.Fatalf("linear HTTP contiguousEndFrom = %d, want 12345", got)
	}
	ed2kExt := &externalTransfer{
		protocol:      ProtocolED2K,
		size:          2*ed2k.PartSize + 512,
		completedSegs: map[int]bool{0: true, 2: true},
	}
	if got := ed2kExt.contiguousEndFrom(0); got != ed2k.PartSize {
		t.Fatalf("eD2K contiguousEndFrom(0) = %d, want %d", got, ed2k.PartSize)
	}
	if got := ed2kExt.contiguousEndFrom(2 * ed2k.PartSize); got != ed2kExt.size {
		t.Fatalf("eD2K tail contiguousEndFrom = %d, want %d", got, ed2kExt.size)
	}
	ed2kExt.verified = true
	if got := ed2kExt.contiguousEndFrom(0); got != ed2kExt.size {
		t.Fatalf("verified contiguousEndFrom = %d, want %d", got, ed2kExt.size)
	}

	// StreamFileInfo & OpenStreamReader contract across missing, review-blocked, and verified transfers.
	cfg := testConfig(t)
	cfg.AutoStart = false
	e := testEngine(t, cfg)
	allowLocalTestDialer(e)
	if _, ok := e.StreamFileInfo(""); ok {
		t.Fatal("empty path should not report stream info")
	}
	if _, _, err := e.OpenStreamReader(context.Background(), "missing.mp4"); !errors.Is(err, ErrStreamUnavailable) {
		t.Fatalf("expected ErrStreamUnavailable for missing file, got %v", err)
	}

	payload := []byte("0123456789abcdef-stream-body")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "stream-check.mp4", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer srv.Close()

	id, err := e.NewHTTPWithOptions(srv.URL+"/stream-check.mp4", HTTPAddOptions{
		Filename:      "stream-check.mp4",
		Size:          int64(len(payload)),
		MetadataKnown: true,
		AddOptions:    AddOptions{Review: true},
	})
	requireOK(t, err)
	if meta, ok := e.StreamFileInfo("stream-check.mp4"); !ok || !meta.SizeKnown || meta.Size != int64(len(payload)) || meta.Ready {
		t.Fatalf("unexpected pre-confirmation StreamFileInfo: ok=%v meta=%+v", ok, meta)
	}
	// Review/stopped unverified transfer must not open a stream reader.
	if _, _, err := e.OpenStreamReader(context.Background(), "stream-check.mp4"); !errors.Is(err, ErrStreamUnavailable) {
		t.Fatalf("expected ErrStreamUnavailable while in review mode, got %v", err)
	}

	requireOK(t, e.ConfirmSelection(id, Selection{All: true}))
	waitFor(t, "stream-check.mp4 verified", func() bool {
		meta, ok := e.StreamFileInfo("stream-check.mp4")
		return ok && meta.Ready && meta.Completed == int64(len(payload))
	})
	r, meta, err := e.OpenStreamReader(context.Background(), "stream-check.mp4")
	requireOK(t, err)
	defer r.Close()
	if !meta.Ready || meta.Size != int64(len(payload)) {
		t.Fatalf("unexpected verified stream meta: %+v", meta)
	}
	if pos, err := r.Seek(10, io.SeekStart); err != nil || pos != 10 {
		t.Fatalf("Seek(10) = %d, %v", pos, err)
	}
	tail, err := io.ReadAll(r)
	requireOK(t, err)
	if string(tail) != string(payload[10:]) {
		t.Fatalf("stream tail = %q, want %q", tail, payload[10:])
	}
}


func TestBogusAcceptRangesFallbackMisrangedResumeAndFixedSizeSeekEnd(t *testing.T) {
	cfg := testConfig(t)
	cfg.AutoStart = true
	e := testEngine(t, cfg)
	allowLocalTestDialer(e)

	// 1. Server sends bogus "Accept-Ranges: bytes" on 200 OK while ignoring Range requests (>4 MiB file),
	// even when pre-seeded with AcceptRanges: true via NewHTTPWithOptions! Must fall back to single-stream cleanly.
	payload := make([]byte, (4<<20)+131072)
	for i := range payload {
		payload[i] = byte((i*17 + 3) % 251)
	}
	bogusRangeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer bogusRangeSrv.Close()

	bogusID, err := e.NewHTTPWithOptions(bogusRangeSrv.URL+"/BogusRange.mkv", HTTPAddOptions{
		Filename:      "BogusRange.mkv",
		Size:          int64(len(payload)),
		AcceptRanges:  true,
		MetadataKnown: true,
	})
	requireOK(t, err)
	waitFor(t, "bogus Accept-Ranges fallback completed", func() bool {
		cur := e.GetTorrents()[bogusID]
		return cur != nil && cur.Ready && cur.Status == "complete"
	})
	gotBogus, err := os.ReadFile(filepath.Join(cfg.DownloadDirectory, "BogusRange.mkv"))
	requireOK(t, err)
	if !bytes.Equal(gotBogus, payload) {
		t.Fatal("bogus Accept-Ranges fallback produced mismatched file content")
	}

	// 2. Non-Range HTTP stream with known Content-Length must return io.EOF immediately on SeekEnd + Read
	// while download is still in progress (instead of hanging until full stream completion).
	sentHead := make(chan struct{})
	releaseTail := make(chan struct{})
	fixedTotal := 128 * 1024
	fixedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", fixedTotal))
		w.WriteHeader(http.StatusOK)
		if r.Header.Get("Range") == "bytes=0-0" {
			return
		}
		_, _ = w.Write(bytes.Repeat([]byte("X"), 16*1024))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-sentHead:
		default:
			close(sentHead)
		}
		select {
		case <-r.Context().Done():
		case <-releaseTail:
			_, _ = w.Write(bytes.Repeat([]byte("Y"), fixedTotal-16*1024))
		}
	}))
	defer fixedSrv.Close()
	defer close(releaseTail)

	fixedID, err := e.NewHTTP(fixedSrv.URL + "/FixedNoRange.mp4")
	requireOK(t, err)
	<-sentHead
	waitFor(t, "fixed non-range prefix written", func() bool {
		cur := e.GetTorrents()[fixedID]
		return cur != nil && cur.Loaded && cur.Downloaded >= 16*1024 && !cur.Ready
	})

	sr, srMeta, err := e.OpenStreamReader(context.Background(), "FixedNoRange.mp4")
	requireOK(t, err)
	defer sr.Close()
	if srMeta.Size != int64(fixedTotal) {
		t.Fatalf("expected known stream size %d, got %d", fixedTotal, srMeta.Size)
	}
	endPos, err := sr.Seek(0, io.SeekEnd)
	requireOK(t, err)
	if endPos != int64(fixedTotal) {
		t.Fatalf("expected SeekEnd %d, got %d", fixedTotal, endPos)
	}
	eofCh := make(chan error, 1)
	go func() {
		buf := make([]byte, 64)
		_, rErr := sr.Read(buf)
		eofCh <- rErr
	}()
	select {
	case rErr := <-eofCh:
		if !errors.Is(rErr, io.EOF) {
			t.Fatalf("expected immediate io.EOF at SeekEnd on fixed-size stream, got %v", rErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Read at SeekEnd hung on in-progress non-Range HTTP transfer with known Content-Length")
	}

	// 3. Mis-ranged 206 Partial Content on single-stream resume (Content-Range starting at 0 instead of resumeOffset)
	// must reset cleanly rather than appending offset-0 bytes onto resumeOffset!
	smallData := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz!!")
	misrangeCalls := 0
	misrangeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" && misrangeCalls == 0 {
			misrangeCalls++
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(smallData)-1, len(smallData)))
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(smallData)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(smallData)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(smallData)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(smallData)
	}))
	defer misrangeSrv.Close()

	requireOK(t, os.WriteFile(filepath.Join(cfg.DownloadDirectory, "Misrange.bin"), smallData[:16], 0640))
	e.mut.Lock()
	misID, _, _, nErr := NormalizeHTTPURL(misrangeSrv.URL + "/Misrange.bin")
	requireOK(t, nErr)
	tr, rErr := e.restoreTransferLocked(savedTransfer{
		InfoHash:     misID,
		Protocol:     ProtocolHTTP,
		URI:          misrangeSrv.URL + "/Misrange.bin",
		Path:         "Misrange.bin",
		Name:         "Misrange.bin",
		Size:         int64(len(smallData)),
		Downloaded:   16,
		Loaded:       true,
		AcceptRanges: true,
		Started:      true,
		AllFiles:     true,
	})
	requireOK(t, rErr)
	e.ts[misID] = tr
	e.applyLocked(tr)
	e.mut.Unlock()

	waitFor(t, "mis-ranged 206 reset and completed cleanly", func() bool {
		cur := e.GetTorrents()[misID]
		return cur != nil && cur.Ready && cur.Status == "complete"
	})
	gotMis, err := os.ReadFile(filepath.Join(cfg.DownloadDirectory, "Misrange.bin"))
	requireOK(t, err)
	if !bytes.Equal(gotMis, smallData) {
		t.Fatalf("mis-ranged 206 corrupted resumed file: got %q want %q", gotMis, smallData)
	}
}

func TestED2KBatchedServerQueryAndLowIDTotalPeers(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	requireOK(t, err)
	defer ln.Close()

	var loginCount atomic.Int32
	var mu sync.Mutex
	seenHashes := make(map[[16]byte]int)

	go func() {
		for {
			conn, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(8 * time.Second))
				for {
					_, opcode, payload, rErr := ed2k.ReadPacket(c)
					if rErr != nil {
						return
					}
					switch opcode {
					case ed2k.OpLoginRequest:
						loginCount.Add(1)
						// Reply OP_IDCHANGE with HighID clientID=0x01020304 + TCP flags
						var idBody [8]byte
						binary.LittleEndian.PutUint32(idBody[0:4], 0x01020304)
						binary.LittleEndian.PutUint32(idBody[4:8], 0x00000001)
						_ = ed2k.WritePacket(c, ed2k.ProtoEDonkey, ed2k.OpIDChange, idBody[:])
					case ed2k.OpGetSources:
						if len(payload) < 16 {
							continue
						}
						var fh [16]byte
						copy(fh[:], payload[:16])
						mu.Lock()
						seenHashes[fh]++
						mu.Unlock()
						// Return one LowID peer source (clientID=123456 < 16777216, port=4662).
						var ans bytes.Buffer
						ans.Write(fh[:])
						ans.WriteByte(1)
						var cid [4]byte
						binary.LittleEndian.PutUint32(cid[:], 123456)
						ans.Write(cid[:])
						var port [2]byte
						binary.LittleEndian.PutUint16(port[:], 4662)
						ans.Write(port[:])
						_ = ed2k.WritePacket(c, ed2k.ProtoEDonkey, ed2k.OpFoundSources, ans.Bytes())
					}
				}
			}(conn)
		}
	}()

	cfg := testConfig(t)
	cfg.AutoStart = true
	e := testEngine(t, cfg)
	allowLocalTestDialer(e)
	e.mut.Lock()
	e.ed2kServers = []ed2k.ServerEntry{{Name: "mock", Addr: ln.Addr().String()}}
	e.mut.Unlock()

	h1, _, _, err := ed2k.ComputeHashes(bytes.NewReader([]byte("batched-file-one")), 16)
	requireOK(t, err)
	h2, _, _, err := ed2k.ComputeHashes(bytes.NewReader([]byte("batched-file-two")), 16)
	requireOK(t, err)
	uri1 := fmt.Sprintf("ed2k://|file|batch1.bin|16|%s|/", hex.EncodeToString(h1[:]))
	uri2 := fmt.Sprintf("ed2k://|file|batch2.bin|16|%s|/", hex.EncodeToString(h2[:]))

	id1, err := e.NewED2K(uri1)
	requireOK(t, err)
	id2, err := e.NewED2K(uri2)
	requireOK(t, err)

	waitFor(t, "both transfers queried and counted LowID TotalPeers", func() bool {
		ts := e.GetTorrents()
		t1, t2 := ts[id1], ts[id2]
		return t1 != nil && t2 != nil && t1.TotalPeers >= 1 && t2.TotalPeers >= 1
	})

	mu.Lock()
	c1, c2 := seenHashes[h1], seenHashes[h2]
	mu.Unlock()
	if c1 == 0 || c2 == 0 {
		t.Fatalf("expected mock server to receive OP_GETSOURCES for both files, got h1=%d h2=%d", c1, c2)
	}
	if logins := loginCount.Load(); logins != 1 {
		t.Fatalf("expected 1 batched TCP login for simultaneous eD2K transfers, got %d", logins)
	}
}

func TestED2KPartialBlockPersistenceAndResume(t *testing.T) {
	// 3 full 180 KiB blocks + trailing 1024 bytes (~541 KiB, fits in 1 eD2K part).
	fileSize := int64(3*ed2k.BlockSize + 1024)
	payload := make([]byte, fileSize)
	for i := range payload {
		payload[i] = byte((i*31 + 17) & 0xff)
	}
	rootHash, _, _, err := ed2k.ComputeHashes(bytes.NewReader(payload), fileSize)
	requireOK(t, err)

	// Phase 1 mock peer: sends ONLY block 0 and block 1, then abruptly disconnects.
	var phase atomic.Int32
	phase.Store(1)
	var mu sync.Mutex
	var phase2RequestedStarts []uint64

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	requireOK(t, err)
	defer ln.Close()
	go func() {
		for {
			c, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				curPhase := phase.Load()
				sentBlocks := 0
				for {
					proto, op, body, rErr := ed2k.ReadPacket(conn)
					if rErr != nil {
						return
					}
					if proto != ed2k.ProtoEDonkey {
						continue
					}
					switch op {
					case ed2k.OpHello:
						var ans bytes.Buffer
						ans.Write(make([]byte, 16))
						ans.Write([]byte{127, 0, 0, 1, 0, 0})
						ans.Write([]byte{0, 0, 0, 0})
						ans.Write([]byte{0, 0, 0, 0, 0, 0})
						_ = ed2k.WritePacket(conn, ed2k.ProtoEDonkey, ed2k.OpHelloAnswer, ans.Bytes())
					case ed2k.OpRequestFileName:
						var fn bytes.Buffer
						fn.Write(rootHash[:])
						name := "partial.bin"
						_ = binary.Write(&fn, binary.LittleEndian, uint16(len(name)))
						fn.WriteString(name)
						_ = ed2k.WritePacket(conn, ed2k.ProtoEDonkey, ed2k.OpReqFileNameAns, fn.Bytes())
					case ed2k.OpSetReqFileID:
						var fs bytes.Buffer
						fs.Write(rootHash[:])
						_ = binary.Write(&fs, binary.LittleEndian, uint16(0))
						_ = ed2k.WritePacket(conn, ed2k.ProtoEDonkey, ed2k.OpFileStatus, fs.Bytes())
					case ed2k.OpStartUploadReq:
						_ = ed2k.WritePacket(conn, ed2k.ProtoEDonkey, ed2k.OpAcceptUploadReq, nil)
					case ed2k.OpRequestParts:
						if len(body) < 40 {
							return
						}
						for i := range 3 {
							s := binary.LittleEndian.Uint32(body[16+i*4 : 20+i*4])
							e := binary.LittleEndian.Uint32(body[28+i*4 : 32+i*4])
							if e <= s || int64(e) > fileSize {
								continue
							}
							if curPhase == 2 {
								mu.Lock()
								phase2RequestedStarts = append(phase2RequestedStarts, uint64(s))
								mu.Unlock()
							}
							// Send block in 32 KiB slices
							for off := uint64(s); off < uint64(e); off += 32768 {
								chunkEnd := min(off+32768, uint64(e))
								var pkt bytes.Buffer
								pkt.Write(rootHash[:])
								_ = binary.Write(&pkt, binary.LittleEndian, uint32(off))
								_ = binary.Write(&pkt, binary.LittleEndian, uint32(chunkEnd))
								pkt.Write(payload[off:chunkEnd])
								if wErr := ed2k.WritePacket(conn, ed2k.ProtoEDonkey, ed2k.OpSendingPart, pkt.Bytes()); wErr != nil {
									return
								}
							}
							sentBlocks++
							if curPhase == 1 && sentBlocks >= 2 {
								return // Drop connection mid-part after 2 blocks (360 KiB)
							}
						}
					}
				}
			}(c)
		}
	}()

	cfg := testConfig(t)
	cfg.AutoStart = true
	e1 := New()
	allowLocalTestDialer(e1)
	requireOK(t, e1.Configure(cfg))

	uri := fmt.Sprintf("ed2k://|file|partial.bin|%d|%s|/|sources,%s|/", fileSize, hex.EncodeToString(rootHash[:]), ln.Addr().String())
	id, err := e1.NewED2K(uri)
	requireOK(t, err)

	// Wait until 2 blocks (360 KiB) are recorded in partialBlocks and checkpointed.
	waitFor(t, "phase 1 records 2 partial 180 KiB blocks", func() bool {
		e1.mut.Lock()
		tr := e1.ts[id]
		var mask uint64
		if tr != nil && tr.ext != nil {
			tr.ext.mu.Lock()
			mask = tr.ext.partialBlocks[0]
			tr.ext.mu.Unlock()
		}
		e1.mut.Unlock()
		return mask&0x3 == 0x3
	})
	// Persist final state and shut down engine 1 (simulating server restart).
	e1.mut.Lock()
	requireOK(t, e1.saveLocked())
	e1.mut.Unlock()
	requireOK(t, e1.Close())

	// Switch mock peer to phase 2 (complete remaining blocks) and boot a brand-new engine.
	phase.Store(2)
	e2 := New()
	allowLocalTestDialer(e2)
	requireOK(t, e2.Configure(cfg))
	defer func() { requireOK(t, e2.Close()) }()

	waitFor(t, "phase 2 resumes remaining blocks and verifies MD4", func() bool {
		tr := e2.GetTorrents()[id]
		return tr != nil && tr.Percent == 100 && tr.Downloaded == fileSize
	})

	mu.Lock()
	gotStarts := append([]uint64(nil), phase2RequestedStarts...)
	mu.Unlock()
	for _, s := range gotStarts {
		if s == 0 || s == uint64(ed2k.BlockSize) {
			t.Fatalf("expected resumed engine not to re-request persisted blocks 0 or 1, got requested starts=%v", gotStarts)
		}
	}
	diskBytes, err := os.ReadFile(filepath.Join(cfg.DownloadDirectory, "partial.bin"))
	requireOK(t, err)
	if !bytes.Equal(diskBytes, payload) {
		t.Fatalf("resumed file content mismatch after MD4 verification")
	}
}


func TestExternalRetryOnReAddSymlinkStreamGuardAndVerifiedSegmentCount(t *testing.T) {
	cfg := testConfig(t)
	cfg.AutoStart = true
	e := testEngine(t, cfg)
	allowLocalTestDialer(e)

	// 1. Re-submitting an errored HTTP download via NewHTTP must clear the stale error and retry cleanly.
	var serveOK atomic.Bool
	body := []byte("recovered-http-transfer-payload")
	retrySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !serveOK.Load() {
			http.Error(w, "upstream temporary 503", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}))
	defer retrySrv.Close()

	retryID, err := e.NewHTTP(retrySrv.URL + "/Recoverable.mkv")
	requireOK(t, err)
	waitFor(t, "initial HTTP failure recorded", func() bool {
		cur := e.GetTorrents()[retryID]
		return cur != nil && cur.Error != "" && !cur.Started
	})
	serveOK.Store(true)
	sameID, err := e.NewHTTP(retrySrv.URL + "/Recoverable.mkv")
	requireOK(t, err)
	if sameID != retryID {
		t.Fatalf("expected same transfer ID %s, got %s", retryID, sameID)
	}
	waitFor(t, "re-added HTTP transfer recovered to completion", func() bool {
		cur := e.GetTorrents()[retryID]
		return cur != nil && cur.Error == "" && cur.Ready && cur.Status == "complete"
	})

	// 2. OpenStreamReader on an external transfer must refuse symlink backing files via ensureFile().
	targetOutside := filepath.Join(t.TempDir(), "secret.txt")
	requireOK(t, os.WriteFile(targetOutside, []byte("secret"), 0600))
	requireOK(t, os.Remove(filepath.Join(cfg.DownloadDirectory, "Recoverable.mkv")))
	requireOK(t, os.Symlink(targetOutside, filepath.Join(cfg.DownloadDirectory, "Recoverable.mkv")))
	if r, _, sErr := e.OpenStreamReader(context.Background(), "Recoverable.mkv"); sErr == nil {
		_ = r.Close()
		t.Fatal("expected OpenStreamReader to refuse symlink backing file")
	}

	// 3. Verified segment counts on eD2K transfers reflect actual verified parts rather than raw downloaded/PartSize.
	e.mut.Lock()
	ed2kEntry := &Torrent{
		InfoHash: "0123456789abcdef0123456789abcdef01234567",
		Protocol: ProtocolED2K,
		Started:  true,
		allFiles: true,
		selected: make(map[string]bool),
		ext: &externalTransfer{
			protocol:      ProtocolED2K,
			path:          "TwoPart.mkv",
			name:          "TwoPart.mkv",
			size:          ed2k.PartSize + 2048, // 2 parts: 9.28 MiB + 2 KiB tail
			downloaded:    2048,                 // tail part verified, part 0 still pending
			loaded:        true,
			completedSegs: map[int]bool{1: true},
		},
	}
	ed2kEntry.updateFromExternal()
	gotChunks, gotCompleted := ed2kEntry.Files[0].Chunks, ed2kEntry.Files[0].Completed
	e.mut.Unlock()
	if gotChunks != 2 || gotCompleted != 1 {
		t.Fatalf("expected 1/2 verified eD2K chunks when tail part is verified, got %d/%d", gotCompleted, gotChunks)
	}
}

func TestED2KMultiFileCallbackRoutingPreservesAllFiles(t *testing.T) {
	cfg := testConfig(t)
	cfg.AutoStart = false
	cfg.EnableUpload = true
	e := testEngine(t, cfg)

	port := e.ED2KListenPort()
	if port <= 0 {
		t.Fatal("expected active eD2K listener port")
	}

	peerHash := ed2k.NewUserHash()
	fileA := ed2k.MD4Sum([]byte("multi-file-A"))
	fileB := ed2k.MD4Sum([]byte("multi-file-B"))

	var triedMu sync.Mutex
	var tried []string
	done := make(chan struct{})

	hookA := &ed2kTransferHook{
		fileHash: fileA,
		handleInboundPeer: func(conn net.Conn, remoteHash [16]byte, alreadyAccepted bool) bool {
			triedMu.Lock()
			tried = append(tried, "A")
			triedMu.Unlock()
			close(done)
			return true
		},
	}
	hookB := &ed2kTransferHook{
		fileHash: fileB,
		handleInboundPeer: func(conn net.Conn, remoteHash [16]byte, alreadyAccepted bool) bool {
			triedMu.Lock()
			tried = append(tried, "B")
			triedMu.Unlock()
			// Simulate OP_FILEREQANSNOFIL for file B so the same connection tries file A next.
			return false
		},
	}
	e.registerED2KTransferHook(hookA)
	e.registerED2KTransferHook(hookB)
	defer e.unregisterED2KTransferHook(fileA, hookA)
	defer e.unregisterED2KTransferHook(fileB, hookB)

	// Register expectations for BOTH files for the SAME peer userHash and IP;
	// registering fileB must NOT overwrite fileA!
	e.expectED2KCallbackWithTTL(peerHash, fileA, 5*time.Minute)
	e.expectED2KIPCallback("127.0.0.1", fileA, 5*time.Minute)
	e.expectED2KCallbackWithTTL(peerHash, fileB, 10*time.Minute)
	e.expectED2KIPCallback("127.0.0.1", fileB, 10*time.Minute)

	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 2*time.Second)
	requireOK(t, err)
	defer conn.Close()

	// Send minimal OP_HELLO carrying peerHash
	var hello bytes.Buffer
	hello.WriteByte(16)
	hello.Write(peerHash[:])
	_ = binary.Write(&hello, binary.LittleEndian, uint32(0x01020304))
	_ = binary.Write(&hello, binary.LittleEndian, uint16(4662))
	_ = binary.Write(&hello, binary.LittleEndian, uint32(0)) // 0 tags
	_ = binary.Write(&hello, binary.LittleEndian, uint32(0))
	_ = binary.Write(&hello, binary.LittleEndian, uint16(0))
	requireOK(t, ed2k.WritePacket(conn, ed2k.ProtoEDonkey, ed2k.OpHello, hello.Bytes()))

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for multi-file inbound callback routing")
	}

	triedMu.Lock()
	defer triedMu.Unlock()
	// fileB has newer expiry so it is tried first, declines, and fileA succeeds on the same connection!
	if len(tried) != 2 || tried[0] != "B" || tried[1] != "A" {
		t.Fatalf("expected multi-file callback order [B A], got %v", tried)
	}
}

func TestRestoreTransferClearsPartialBlocksOnOfflineSizeMismatchAndRefreshP2PRace(t *testing.T) {
	cfg := testConfig(t)
	cfg.AutoStart = false
	e1 := New()
	allowLocalTestDialer(e1)
	requireOK(t, e1.Configure(cfg))

	fileSize := int64(2 * ed2k.BlockSize)
	fileHash := ed2k.MD4Sum(make([]byte, fileSize))
	uri := fmt.Sprintf("ed2k://|file|truncated.bin|%d|%s|/", fileSize, hex.EncodeToString(fileHash[:]))
	id, err := e1.NewED2K(uri)
	requireOK(t, err)

	// Simulate partial block progress persisted before shutdown, then truncate the file offline.
	fullPath := filepath.Join(cfg.DownloadDirectory, "truncated.bin")
	requireOK(t, os.WriteFile(fullPath, make([]byte, fileSize), 0600))
	e1.mut.Lock()
	tr := e1.ts[id]
	tr.ext.mu.Lock()
	tr.ext.downloaded = ed2k.BlockSize
	tr.ext.partialBlocks = map[int]uint64{0: 0x1}
	tr.ext.mu.Unlock()
	requireOK(t, e1.saveLocked())
	e1.mut.Unlock()
	requireOK(t, e1.Close())

	// Truncate the backing file while offline to a mismatched size.
	requireOK(t, os.WriteFile(fullPath, []byte("short"), 0600))

	e2 := New()
	allowLocalTestDialer(e2)
	requireOK(t, e2.Configure(cfg))
	defer func() { requireOK(t, e2.Close()) }()

	e2.mut.Lock()
	restored := e2.ts[id]
	if restored == nil || restored.ext == nil {
		e2.mut.Unlock()
		t.Fatal("expected restored eD2K transfer")
	}
	restored.ext.mu.Lock()
	gotDown := restored.ext.downloaded
	gotPartial := len(restored.ext.partialBlocks)
	restored.ext.mu.Unlock()
	e2.mut.Unlock()
	if gotDown != 0 || gotPartial != 0 {
		t.Fatalf("expected truncated offline file to reset downloaded and partialBlocks, got downloaded=%d partialBlocks=%d", gotDown, gotPartial)
	}

	// Verify RefreshP2P uses e.ed2kCallbackMu safely alongside eD2K listener teardown/restart under -race.
	e2.mut.Lock()
	e2.p2pLastRefresh = time.Time{}
	e2.mut.Unlock()
	_ = e2.RefreshP2P()
}










