package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpillora/cloud-torrent/internal/ed2k"
	"github.com/jpillora/cloud-torrent/internal/engine"
)

func buildTestServerMet(ip net.IP, port uint16, name string) []byte {
	var buf bytes.Buffer
	buf.WriteByte(0x0E)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1))
	ip4 := ip.To4()
	buf.Write(ip4)
	_ = binary.Write(&buf, binary.LittleEndian, port)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1))
	ed2k.WriteTagString(&buf, 0x01, name)
	return buf.Bytes()
}

func loopbackOnlyDialer(ctx context.Context, network, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if host != "127.0.0.1" && host != "::1" && !strings.EqualFold(host, "localhost") {
		return nil, errors.New("test dialer blocks non-loopback address")
	}
	var d net.Dialer
	return d.DialContext(ctx, network, address)
}

func TestSmartURLAndHTTPAndED2KEndpoints(t *testing.T) {
	s := testServer(t)

	// 1. Default SSRF policy must block loopback URLs on /api/url and /api/http.
	for _, ep := range []string{"/api/url", "/api/http"} {
		if w := request(s, http.MethodPost, ep, "http://127.0.0.1:1/test.mp4"); w.Code != http.StatusBadRequest {
			t.Fatalf("%s did not reject loopback URL: %d %s", ep, w.Code, w.Body)
		}
	}
	if w := request(s, http.MethodPost, "/api/ed2k", "not-an-ed2k-link"); w.Code != http.StatusBadRequest {
		t.Fatalf("/api/ed2k accepted invalid link: %d %s", w.Code, w.Body)
	}

	// Enable loopback-only dialer for hermetic end-to-end local server tests.
	s.setNetworkDialer(loopbackOnlyDialer)

	torrentBytes, torrentHash := torrentFileFixture(t)
	directPayload := bytes.Repeat([]byte("Direct-HTTP-Video-Stream-Bytes!"), 1024) // 31 KiB
	metBytes := buildTestServerMet(net.IPv4(198, 51, 100, 10), 14661, "Test Met Server")

	mux := http.NewServeMux()
	mux.HandleFunc("/valid.torrent", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-bittorrent")
		_, _ = w.Write(torrentBytes)
	})
	mux.HandleFunc("/broken.torrent", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><html><body>Login required</body></html>"))
	})
	mux.HandleFunc("/landing", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><body>Welcome</body></html>"))
	})
	mux.HandleFunc("/server.met", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(metBytes)
	})
	mux.HandleFunc("/downloads/Feature.Film.2026.mp4", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "Feature.Film.2026.mp4", time.Unix(1710000000, 0), bytes.NewReader(directPayload))
	})
	mux.HandleFunc("/cdn/Direct.Archive.bin", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="Direct.Archive.bin"`)
		http.ServeContent(w, r, "Direct.Archive.bin", time.Unix(1710000000, 0), bytes.NewReader(directPayload))
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// 2. Smart /api/url detects .torrent and sets X-Transfer-Protocol: bittorrent.
	w := request(s, http.MethodPost, "/api/url", ts.URL+"/valid.torrent")
	if w.Code != http.StatusOK || w.Header().Get("X-Transfer-Protocol") != engine.ProtocolBitTorrent {
		t.Fatalf("/api/url .torrent failed: code=%d proto=%q body=%s", w.Code, w.Header().Get("X-Transfer-Protocol"), w.Body)
	}
	if got := s.engine.GetTorrents()[torrentHash]; got == nil || got.Protocol != engine.ProtocolBitTorrent {
		t.Fatalf("expected bittorrent transfer %s, got %+v", torrentHash, got)
	}

	// 3. Broken .torrent and HTML landing pages are rejected cleanly instead of saved as garbage files.
	if w := request(s, http.MethodPost, "/api/url", ts.URL+"/broken.torrent"); w.Code != http.StatusBadRequest {
		t.Fatalf("broken .torrent accepted: %d %s", w.Code, w.Body)
	}
	if w := request(s, http.MethodPost, "/api/url", ts.URL+"/landing"); w.Code != http.StatusBadRequest {
		t.Fatalf("HTML landing page accepted: %d %s", w.Code, w.Body)
	}

	// 4. Smart /api/url detects direct media file and downloads via HTTP driver.
	directURL := ts.URL + "/downloads/Feature.Film.2026.mp4"
	w = request(s, http.MethodPost, "/api/url", directURL)
	if w.Code != http.StatusOK || w.Header().Get("X-Transfer-Protocol") != engine.ProtocolHTTP {
		t.Fatalf("/api/url direct HTTP failed: code=%d proto=%q body=%s", w.Code, w.Header().Get("X-Transfer-Protocol"), w.Body)
	}
	httpID, _, _, err := engine.NormalizeHTTPURL(directURL)
	if err != nil {
		t.Fatal(err)
	}
	if w := request(s, http.MethodPost, "/api/torrent", "start:"+httpID); w.Code != http.StatusOK {
		t.Fatalf("start HTTP transfer failed: %d %s", w.Code, w.Body)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		cur := s.engine.GetTorrents()[httpID]
		if cur != nil && cur.Ready && cur.Status == "complete" && cur.Protocol == engine.ProtocolHTTP {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for HTTP transfer %s: %+v", httpID, s.engine.GetTorrents()[httpID])
		}
		time.Sleep(30 * time.Millisecond)
	}
	onDisk, err := os.ReadFile(filepath.Join(s.engine.Config().DownloadDirectory, "Feature.Film.2026.mp4"))
	if err != nil || !bytes.Equal(onDisk, directPayload) {
		t.Fatalf("downloaded HTTP file mismatch: err=%v len=%d", err, len(onDisk))
	}

	// 5. Explicit /api/http?review=1 holds transfer for review until confirmed via /api/selection.
	explicitURL := ts.URL + "/cdn/Direct.Archive.bin"
	w = request(s, http.MethodPost, "/api/http?review=1", explicitURL)
	if w.Code != http.StatusOK || w.Header().Get("X-Transfer-Protocol") != engine.ProtocolHTTP {
		t.Fatalf("/api/http?review=1 failed: %d %s", w.Code, w.Body)
	}
	expID, _, _, err := engine.NormalizeHTTPURL(explicitURL)
	if err != nil {
		t.Fatal(err)
	}
	if cur := s.engine.GetTorrents()[expID]; cur == nil || !cur.Review || cur.Status != "review" {
		t.Fatalf("expected review HTTP transfer, got %+v", cur)
	}
	confirmBody := fmt.Sprintf(`{"infoHash":%q,"all":true}`, expID)
	if w := request(s, http.MethodPost, "/api/selection", confirmBody); w.Code != http.StatusOK {
		t.Fatalf("confirm HTTP review failed: %d %s", w.Code, w.Body)
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		cur := s.engine.GetTorrents()[expID]
		if cur != nil && cur.Ready && cur.Status == "complete" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for confirmed HTTP transfer: %+v", s.engine.GetTorrents()[expID])
		}
		time.Sleep(30 * time.Millisecond)
	}

	// 6. /api/ed2k supports serverlist, server, and file links and completes peer download.
	ed2kContent := bytes.Repeat([]byte("eMule-Server-Endpoint-Test!"), 512)
	fileHash, partHashes, _, err := ed2k.ComputeHashes(bytes.NewReader(ed2kContent), int64(len(ed2kContent)))
	if err != nil {
		t.Fatal(err)
	}

	peerLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer peerLn.Close()
	peerAddr := peerLn.Addr().(*net.TCPAddr)
	var peerHash [16]byte
	copy(peerHash[:], []byte("peer0123456789ab"))
	go func() {
		for {
			conn, err := peerLn.Accept()
			if err != nil {
				return
			}
			go ed2k.ServePeerConn(conn, peerHash, uint16(peerAddr.Port), func(reqHash [16]byte) *ed2k.SharedFile {
				if reqHash != fileHash {
					return nil
				}
				return &ed2k.SharedFile{
					Name:       "Classic.Doc.mkv",
					Size:       int64(len(ed2kContent)),
					Hash:       fileHash,
					PartHashes: partHashes,
					Reader:     bytes.NewReader(ed2kContent),
					Compress:   true,
				}
			}, nil)
		}
	}()

	ed2kLink := &ed2k.Link{
		Kind:    ed2k.KindFile,
		Name:    "Classic.Doc.mkv",
		Size:    int64(len(ed2kContent)),
		Hash:    fileHash,
		Sources: []string{fmt.Sprintf("127.0.0.1:%d", peerAddr.Port)},
	}
	batchBody := fmt.Sprintf("ed2k://|serverlist|%s/server.met|/\n%s", ts.URL, ed2kLink.String())
	w = request(s, http.MethodPost, "/api/ed2k", batchBody)
	if w.Code != http.StatusOK || w.Header().Get("X-Transfer-Protocol") != engine.ProtocolED2K {
		t.Fatalf("/api/ed2k failed: %d %s", w.Code, w.Body)
	}
	ed2kID := ed2kLink.TransferID()
	if w := request(s, http.MethodPost, "/api/torrent", "start:"+ed2kID); w.Code != http.StatusOK {
		t.Fatalf("start eD2K transfer failed: %d %s", w.Code, w.Body)
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		cur := s.engine.GetTorrents()[ed2kID]
		if cur != nil && cur.Ready && cur.Protocol == engine.ProtocolED2K {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for eD2K transfer: %+v", s.engine.GetTorrents()[ed2kID])
		}
		time.Sleep(30 * time.Millisecond)
	}
	gotED2K, err := os.ReadFile(filepath.Join(s.engine.Config().DownloadDirectory, "Classic.Doc.mkv"))
	if err != nil || !bytes.Equal(gotED2K, ed2kContent) {
		t.Fatalf("eD2K file content mismatch: err=%v len=%d", err, len(gotED2K))
	}
}

func TestED2KLiveWireSearchAndCustomHTMLIndexerAndAcquisitions(t *testing.T) {
	s := testServer(t)
	cfgDir := t.TempDir()
	s.ConfigPath = filepath.Join(cfgDir, "cloud-torrent.json")
	s.CatalogPath = filepath.Join(cfgDir, "release-catalog.json")
	var err error
	s.mediaLibrary, err = newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	s.setNetworkDialer(loopbackOnlyDialer)

	// Start a real binary 0xE3 eD2K search server.
	srvLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srvLn.Close()
	srvAddr := srvLn.Addr().(*net.TCPAddr)
	var sampleHash [16]byte
	copy(sampleHash[:], []byte("abcdef0123456789"))

	go func() {
		for {
			conn, err := srvLn.Accept()
			if err != nil {
				return
			}
			go ed2k.ServeServerConn(conn, []ed2k.IndexEntry{{
				SearchFile: ed2k.SearchFile{
					Hash:            sampleHash,
					Name:            "Dune.Part.Two.2024.2160p.WEB-DL.mkv",
					Size:            10737418240,
					Sources:         48,
					CompleteSources: 41,
				},
			}})
		}
	}()

	if _, err := s.engine.NewED2K(fmt.Sprintf("ed2k://|server|127.0.0.1|%d|/", srvAddr.Port)); err != nil {
		t.Fatal(err)
	}

	// 1. Live wire-protocol search via /api/search?q=dune&provider=ed2k.
	w := request(s, http.MethodGet, "/api/search?q=dune&provider=ed2k", "")
	if w.Code != http.StatusOK {
		t.Fatalf("ed2k search failed: %d %s", w.Code, w.Body)
	}
	var sr searchResponse
	if err := json.Unmarshal(w.Body.Bytes(), &sr); err != nil {
		t.Fatal(err)
	}
	if len(sr.Results) != 1 || sr.Results[0].Provider != "eD2K Network" ||
		!strings.HasPrefix(sr.Results[0].ED2K, "ed2k://|file|Dune.Part.Two.2024.2160p.WEB-DL.mkv|") ||
		sr.Results[0].Seeders == nil || *sr.Results[0].Seeders != 48 {
		t.Fatalf("unexpected ed2k search response: %+v", sr.Results)
	}

	// 2. Custom HTML indexer extracts ed2k:// links automatically.
	htmlBody := []byte(`<html><table>
		<tr>
			<td><a href="/detail/99">Blade Runner 2049 1080p BluRay</a></td>
			<td><a href="ed2k://|file|Blade.Runner.2049.1080p.mkv|4294967296|31D6CFE0D16AE931B73C59D7E0C089C0|/">eD2K</a></td>
			<td>19</td>
		</tr>
	</table></html>`)
	baseURL, _ := url.Parse("https://indexer.example.org/search")
	extracted, err := parseGenericHTMLMagnetPage(htmlBody, baseURL, "Custom eMule Site", []int{2000}, "blade", true)
	if err != nil || len(extracted) != 1 || extracted[0].ED2K == "" || extracted[0].Size != 4294967296 {
		t.Fatalf("custom HTML ed2k extraction failed: err=%v res=%+v", err, extracted)
	}

	// 3. Catalog acquisition via ed2k:// source.
	s.movies = []movieRelease{{
		ID:   "tt15239678",
		Kind: "movie",
		Name: "Dune: Part Two",
		Year: 2024,
	}}
	acqBody, _ := json.Marshal(map[string]any{
		"source":    sr.Results[0].ED2K,
		"catalogId": "tt15239678",
		"kind":      "movie",
		"review":    true,
	})
	w = request(s, http.MethodPost, "/api/acquisitions", string(acqBody))
	if w.Code != http.StatusOK {
		t.Fatalf("ed2k acquisition failed: %d %s", w.Code, w.Body)
	}
	var acq mediaAcquisition
	if err := json.Unmarshal(w.Body.Bytes(), &acq); err != nil {
		t.Fatal(err)
	}
	if acq.InfoHash == "" || s.engine.GetTorrents()[acq.InfoHash] == nil || s.engine.GetTorrents()[acq.InfoHash].Protocol != engine.ProtocolED2K {
		t.Fatalf("acquisition did not register eD2K transfer: %+v", acq)
	}
}
