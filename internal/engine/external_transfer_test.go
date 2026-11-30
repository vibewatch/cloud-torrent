package engine

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
