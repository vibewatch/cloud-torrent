package server

import (
	"bytes"
	"compress/gzip"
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

func TestSmartURLGzipServerMetMultiHopWeakETagAndWhitespaceCommands(t *testing.T) {
	s := testServer(t)
	s.setNetworkDialer(loopbackOnlyDialer)

	// Build a gzipped server.met.gz payload.
	var metRaw bytes.Buffer
	metRaw.WriteByte(0x0E)
	_ = binary.Write(&metRaw, binary.LittleEndian, uint32(1))
	metRaw.Write([]byte{198, 51, 100, 9})
	_ = binary.Write(&metRaw, binary.LittleEndian, uint16(4661))
	_ = binary.Write(&metRaw, binary.LittleEndian, uint32(0))
	var metGz bytes.Buffer
	gw := gzip.NewWriter(&metGz)
	_, _ = gw.Write(metRaw.Bytes())
	_ = gw.Close()

	payload := bytes.Repeat([]byte("multi-hop-weak-etag-payload!"), 512)
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/server.met.gz":
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(metGz.Bytes())
		case "/hop1", "/hop2", "/hop3", "/hop4", "/hop5", "/hop6":
			hopNum := int(r.URL.Path[len(r.URL.Path)-1] - '0')
			next := "/final.mp4"
			if hopNum < 6 {
				next = fmt.Sprintf("/hop%d", hopNum+1)
			}
			http.Redirect(w, r, ts.URL+next, http.StatusFound)
		case "/final.mp4":
			// Weak ETag + Range-intolerant 416 on Range probe!
			if r.Header.Get("Range") != "" {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			w.Header().Set("ETag", `W/"weak-etag-1"`)
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	// 1. /api/url imports .met.gz and sets X-Transfer-Protocol: ed2k.
	w := request(s, http.MethodPost, "/api/url", ts.URL+"/server.met.gz?mirror=1")
	if w.Code != http.StatusOK || w.Header().Get("X-Transfer-Protocol") != engine.ProtocolED2K {
		t.Fatalf("expected /api/url .met.gz to succeed as ed2k: code=%d proto=%q body=%s", w.Code, w.Header().Get("X-Transfer-Protocol"), w.Body)
	}

	// 2. /api/url routes ed2k://|file|... directly.
	ed2kURI := "ed2k://|file|SmartRoute.2026.mkv|1048576|31D6CFE0D16AE931B73C59D7E0C089C0|/"
	w = request(s, http.MethodPost, "/api/url?review=1", ed2kURI)
	if w.Code != http.StatusOK || w.Header().Get("X-Transfer-Protocol") != engine.ProtocolED2K {
		t.Fatalf("expected /api/url ed2k:// to succeed: code=%d body=%s", w.Code, w.Body)
	}

	// 3. /api/http follows 6 redirects + survives Range-intolerant 416 + strips weak ETag, and /api/torrent accepts trailing newline!
	w = request(s, http.MethodPost, "/api/http", ts.URL+"/hop1\n")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 6-hop /api/http to succeed: %d %s", w.Code, w.Body)
	}
	httpID, _, _, _ := engine.NormalizeHTTPURL(ts.URL + "/hop1")
	if w := request(s, http.MethodPost, "/api/torrent", "start:"+httpID+"\n"); w.Code != http.StatusOK {
		t.Fatalf("expected /api/torrent start with trailing newline to succeed: %d %s", w.Code, w.Body)
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		cur := s.engine.GetTorrents()[httpID]
		if cur != nil && cur.Ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for 6-hop HTTP download: %+v", s.engine.GetTorrents()[httpID])
		}
		time.Sleep(25 * time.Millisecond)
	}
	if w := request(s, http.MethodPost, "/api/torrent", "purge:"+httpID+"\n"); w.Code != http.StatusOK {
		t.Fatalf("expected /api/torrent purge with trailing newline to succeed: %d %s", w.Code, w.Body)
	}
}

func TestCustomIndexerSSRFGuardED2KHTMLInputAndBuiltinED2KProbe(t *testing.T) {
	// 1. Default Server (without loopbackOnlyDialer) MUST block SSRF to 127.0.0.1 in custom indexers!
	sGuard := testServer(t)
	localHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><input value="ed2k://|file|Clip.2024.mkv|2097152|31D6CFE0D16AE931B73C59D7E0C089C0|/"></html>`))
	}))
	defer localHTTP.Close()

	testBody, _ := json.Marshal(map[string]any{
		"provider": "custom-indexer",
		"name":     "Loopback SSRF Attempt",
		"kind":     "html",
		"url":      localHTTP.URL + "/search?q={q}",
	})
	w := request(sGuard, http.MethodPost, "/api/integrations/test", string(testBody))
	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected SSRF-guarded custom indexer to reject 127.0.0.1 with 502, got %d: %s", w.Code, w.Body)
	}

	// 2. With loopbackOnlyDialer enabled for local testing, <input value="ed2k://..."> + dual magnet/ed2k rows extract cleanly,
	//    and builtin-indexer probe for "ed2k" succeeds with FTFileType + embedded HighID PeerSources!
	s := testServer(t)
	s.setNetworkDialer(loopbackOnlyDialer)

	w = request(s, http.MethodPost, "/api/integrations/test", string(testBody))
	if w.Code != http.StatusOK {
		t.Fatalf("expected HTML <input value=ed2k://> custom indexer test to succeed: %d %s", w.Code, w.Body)
	}

	// Dual magnet + ed2k row without separate /detail anchor must preserve magnet dn instead of "eD2K Download" button text!
	dualHTML := []byte(`<html><div class="result-card">
		<a href="magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Arrival.2016.2160p">Magnet</a>
		<a href="ed2k://|file|Arrival.2016.2160p.mkv|8589934592|31D6CFE0D16AE931B73C59D7E0C089C0|/">eD2K Download</a>
	</div></html>`)
	u, _ := url.Parse("https://example.org/list")
	dualRes, err := parseGenericHTMLMagnetPage(dualHTML, u, "DualSite", []int{2000}, "", false)
	if err != nil || len(dualRes) != 2 || dualRes[0].Name != "Arrival.2016.2160p" {
		t.Fatalf("unexpected dual magnet+ed2k extraction: err=%v res=%+v", err, dualRes)
	}

	// Built-in indexer probe for "ed2k" with FTFileType="Audio" (extensionless filename) and HighID source!
	srvLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srvLn.Close()
	srvAddr := srvLn.Addr().(*net.TCPAddr)
	var audioHash [16]byte
	copy(audioHash[:], []byte("audiohash0123456"))
	go func() {
		for {
			conn, err := srvLn.Accept()
			if err != nil {
				return
			}
			go ed2k.ServeServerConn(conn, []ed2k.IndexEntry{{
				SearchFile: ed2k.SearchFile{
					Hash:            audioHash,
					Name:            "Concert_2024_Lossless_Master",
					Size:            52428800,
					FileType:        "Audio",
					Sources:         12,
					CompleteSources: 10,
				},
				Peers: []string{"198.51.100.42:4662"},
			}})
		}
	}()
	if _, err := s.engine.NewED2K(fmt.Sprintf("ed2k://|server|127.0.0.1|%d|/", srvAddr.Port)); err != nil {
		t.Fatal(err)
	}
	probeBody, _ := json.Marshal(map[string]any{
		"provider": "builtin-indexer",
		"id":       "ed2k",
	})
	w = request(s, http.MethodPost, "/api/integrations/test", string(probeBody))
	if w.Code != http.StatusOK {
		t.Fatalf("builtin-indexer ed2k probe failed: %d %s", w.Code, w.Body)
	}
	w = request(s, http.MethodGet, "/api/search?q=Concert:+2024&provider=ed2k", "")
	if w.Code != http.StatusOK {
		t.Fatalf("ed2k punctuation search failed: %d %s", w.Code, w.Body)
	}
	var sr searchResponse
	if err := json.Unmarshal(w.Body.Bytes(), &sr); err != nil {
		t.Fatal(err)
	}
	if len(sr.Results) != 1 || !strings.Contains(sr.Results[0].ED2K, "|sources,198.51.100.42:4662|/") {
		t.Fatalf("expected embedded HighID peer source in ed2k link, got %+v", sr.Results)
	}
	hasAudioCat := false
	for _, c := range sr.Results[0].Categories {
		if c == 3000 {
			hasAudioCat = true
		}
	}
	if !hasAudioCat {
		t.Fatalf("expected FTFileType=Audio to assign category 3000 even without file extension, got %+v", sr.Results[0].Categories)
	}
}

func TestCatalogAutoImportForHTTPAndED2KAcquisitionsAndWatchlist(t *testing.T) {
	s := testServer(t)
	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := s.engine.Config()
	cfg.MediaDirectories = []engine.MediaDirectory{{Name: "Media", Path: mediaDir}}
	cfg.DefaultMediaDirectory = mediaDir
	cfg.AutoStart = true
	if err := s.reconfigure(cfg); err != nil {
		t.Fatal(err)
	}
	var err error
	s.mediaLibrary, err = newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	s.setNetworkDialer(loopbackOnlyDialer)

	// Enable AutoImportCatalog via /api/integrations.
	if w := request(s, http.MethodPost, "/api/integrations", `{"autoImportCatalog":true}`); w.Code != http.StatusOK {
		t.Fatalf("enable autoImportCatalog failed: %d %s", w.Code, w.Body)
	}

	// Serve a classic .rmvb movie over HTTP and a TV episode over eD2K peer!
	rmvbBytes := bytes.Repeat([]byte("RealMedia-Classic-Movie-2024!"), 1024)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "In.the.Mood.for.Love.2000.1080p.rmvb", time.Now().UTC(), bytes.NewReader(rmvbBytes))
	}))
	defer ts.Close()

	epBytes := bytes.Repeat([]byte("Severance-S02E01-ED2K-Stream!"), 1024)
	epHash, epPartHashes, _, err := ed2k.ComputeHashes(bytes.NewReader(epBytes), int64(len(epBytes)))
	if err != nil {
		t.Fatal(err)
	}
	peerLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer peerLn.Close()
	peerPort := uint16(peerLn.Addr().(*net.TCPAddr).Port)
	var peerHash [16]byte
	copy(peerHash[:], []byte("peer_ed2k_auto01"))
	go func() {
		for {
			conn, aErr := peerLn.Accept()
			if aErr != nil {
				return
			}
			go ed2k.ServePeerConn(conn, peerHash, peerPort, func(reqHash [16]byte) *ed2k.SharedFile {
				if reqHash != epHash {
					return nil
				}
				return &ed2k.SharedFile{
					Name:       "Severance.S02E01.1080p.WEB-DL.mkv",
					Size:       int64(len(epBytes)),
					Hash:       epHash,
					PartHashes: epPartHashes,
					Reader:     bytes.NewReader(epBytes),
					Compress:   true,
				}
			}, nil)
		}
	}()
	epLink := (&ed2k.Link{
		Kind:    ed2k.KindFile,
		Name:    "Severance.S02E01.1080p.WEB-DL.mkv",
		Size:    int64(len(epBytes)),
		Hash:    epHash,
		Sources: []string{fmt.Sprintf("127.0.0.1:%d", peerPort)},
	}).String()

	// Also verify deduplicateAndRankMovieTorrents preserves ED2K-only variants and merges peer sources!
	linkA := "ed2k://|file|Severance.S02E01.1080p.WEB-DL.mkv|29696|3620ED486009EDDF8F16C1F65A7817AB|sources,198.51.100.10:4662|/"
	linkB := "ed2k://|file|Severance.S02E01.1080p.WEB-DL.mkv|29696|3620ED486009EDDF8F16C1F65A7817AB|sources,198.51.100.20:4662|/"
	deduped := deduplicateAndRankMovieTorrents([]movieTorrent{
		{Name: "Severance.S02E01.1080p.WEB-DL.mkv", ED2K: linkA, Seeders: 8},
		{Name: "Severance.S02E01.1080p.WEB-DL.mkv", ED2K: linkB, Seeders: 15},
	}, 8)
	if len(deduped) != 1 || deduped[0].Seeders != 15 ||
		!strings.Contains(deduped[0].ED2K, "198.51.100.10:4662") ||
		!strings.Contains(deduped[0].ED2K, "198.51.100.20:4662") {
		t.Fatalf("expected ED2K deduplication to preserve entry and merge peer sources, got %+v", deduped)
	}

	// Seed catalog with both a direct-HTTP movie (Seeders == 0!) and an eD2K TV episode.
	s.movies = []movieRelease{{
		ID:   "tt0118694",
		Kind: "movie",
		Name: "In the Mood for Love",
		Year: 2000,
		Torrents: []movieTorrent{{
			Name:    "In.the.Mood.for.Love.2000.1080p.rmvb",
			Quality: "1080p",
			Torrent: ts.URL + "/In.the.Mood.for.Love.2000.1080p.rmvb",
			Seeders: 0, // Direct HTTP release has no BitTorrent seeders!
		}},
	}}
	s.series = []movieRelease{{
		ID:      "tt11280740:2:1",
		Kind:    "series",
		Name:    "Severance",
		Year:    2022,
		Season:  2,
		Episode: 1,
		Torrents: []movieTorrent{{
			Name:    "Severance.S02E01.1080p.WEB-DL.mkv",
			Quality: "1080p",
			ED2K:    epLink,
			Seeders: 12,
		}},
	}}

	// Subscribe both via Watchlist — evaluation triggers immediately on POST!
	if w := request(s, http.MethodPost, "/api/watchlist", `{"catalogId":"tt0118694","kind":"movie","minQuality":"720p"}`); w.Code != http.StatusOK {
		t.Fatalf("movie watchlist POST failed: %d %s", w.Code, w.Body)
	}
	if w := request(s, http.MethodPost, "/api/watchlist", `{"catalogId":"tt11280740","kind":"series","minQuality":"720p"}`); w.Code != http.StatusOK {
		t.Fatalf("series watchlist POST failed: %d %s", w.Code, w.Body)
	}

	// Wait for both transfers to finish, then run reconcile -> autoImportVerifiedCatalogItems -> archiveCompleted!
	deadline := time.Now().Add(10 * time.Second)
	for {
		s.mediaLibrary.reconcile(context.Background())
		stored := s.mediaLibrary.list("kept", "")
		if len(stored) == 2 && stored[0].StorageState == "stored" && stored[1].StorageState == "stored" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for auto-imported HTTP .rmvb + eD2K TV episode: items=%+v torrents=%+v",
				s.mediaLibrary.list("all", ""), s.engine.GetTorrents())
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Verify both files now live inside mediaDir under canonical Movies/ and TV Series/ paths and source downloads were cleaned!
	stored := s.mediaLibrary.list("kept", "")
	for _, it := range stored {
		if it.DownloadDirectory != mediaDir {
			t.Fatalf("expected item %s in mediaDir %q, got %q", it.ID, mediaDir, it.DownloadDirectory)
		}
		if _, statErr := os.Stat(filepath.Join(mediaDir, filepath.FromSlash(it.Path))); statErr != nil {
			t.Fatalf("organized file missing at %s: %v", it.Path, statErr)
		}
	}
	if len(s.engine.GetTorrents()) != 0 {
		t.Fatalf("expected source HTTP & eD2K transfers to be released after auto-import, got %+v", s.engine.GetTorrents())
	}
}

func TestRFC5987FilenameBatchURLCapAndRouteTemplates(t *testing.T) {
	// 1. RFC 5987 filename* with non-empty language tag (UTF-8'en'...) decodes cleanly.
	got := parseDispositionFilename(`attachment; filename*=UTF-8'en'Seven%20Samurai%201954.mkv`)
	if got != "Seven Samurai 1954.mkv" {
		t.Fatalf("unexpected RFC 5987 filename: %q", got)
	}

	// 2. Observability route templates cover watchlist, integrations, watch-history, stream, and subtitles without leaking paths.
	for _, exact := range []string{"/api/watchlist", "/api/integrations", "/api/integrations/test", "/api/watch-history"} {
		if gotRoute := requestRoute(exact); gotRoute != exact {
			t.Fatalf("requestRoute(%q) = %q, want %q", exact, gotRoute, exact)
		}
	}
	if gotRoute := requestRoute("/api/stream/Downloads/Secret.mkv"); gotRoute != "/api/stream/{resource}" {
		t.Fatalf("requestRoute(/api/stream/...) = %q", gotRoute)
	}
	if gotRoute := requestRoute("/api/subtitles/Downloads/Secret.mkv"); gotRoute != "/api/subtitles/{resource}" {
		t.Fatalf("requestRoute(/api/subtitles/...) = %q", gotRoute)
	}

	// 3. Batch /api/url and /api/http submissions exceeding 64 URLs fail immediately without outbound probe amplification.
	s := testServer(t)
	many := strings.Repeat("https://example.com/file.mp4\n", 65)
	if w := request(s, http.MethodPost, "/api/url", many); w.Code != http.StatusBadRequest {
		t.Fatalf("expected >64 URLs in /api/url to return 400, got %d", w.Code)
	}
	if w := request(s, http.MethodPost, "/api/http", many); w.Code != http.StatusBadRequest {
		t.Fatalf("expected >64 URLs in /api/http to return 400, got %d", w.Code)
	}
	manyMagnets := strings.Repeat("magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567\n", 65)
	if w := request(s, http.MethodPost, "/api/magnet", manyMagnets); w.Code != http.StatusBadRequest {
		t.Fatalf("expected >64 magnets in /api/magnet to return 400, got %d", w.Code)
	}
	batchMagnets := "magnet:?xt=urn:btih:1111111111111111111111111111111111111111&dn=BatchOne\n\nmagnet:?xt=urn:btih:2222222222222222222222222222222222222222&dn=BatchTwo\n"
	if w := request(s, http.MethodPost, "/api/magnet?review=1", batchMagnets); w.Code != http.StatusOK {
		t.Fatalf("expected multi-line batch /api/magnet to succeed, got %d: %s", w.Code, w.Body)
	}
	torrents := s.engine.GetTorrents()
	if torrents["1111111111111111111111111111111111111111"] == nil || torrents["2222222222222222222222222222222222222222"] == nil {
		t.Fatalf("expected both batch magnets to be registered, got %+v", torrents)
	}

	// 4. GET /api/stream/<file> with Range: bytes=0- on an active unknown-length chunked HTTP download
	// must progressively stream all chunks (200 OK) rather than truncating at chunk 1 via http.ServeContent!
	sStream := testServer(t)
	sStream.setNetworkDialer(loopbackOnlyDialer)
	chunk1 := bytes.Repeat([]byte("M"), 24*1024)
	chunk2 := bytes.Repeat([]byte("N"), 24*1024)
	sentChunk1 := make(chan struct{})
	releaseChunk2 := make(chan struct{})
	chunkTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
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
	defer chunkTS.Close()

	streamID, err := sStream.engine.NewHTTPWithOptions(chunkTS.URL+"/ChunkedStream.mp4", engine.HTTPAddOptions{
		Filename:      "ChunkedStream.mp4",
		ContentType:   "video/mp4",
		MetadataKnown: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sStream.engine.StartTorrent(streamID); err != nil {
		t.Fatal(err)
	}
	<-sentChunk1
	deadline := time.Now().Add(5 * time.Second)
	for {
		if info, ok := sStream.engine.StreamFileInfo("ChunkedStream.mp4"); ok && info.Completed >= int64(len(chunk1)) && !info.SizeKnown {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for chunk 1 on ChunkedStream.mp4")
		}
		time.Sleep(20 * time.Millisecond)
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		close(releaseChunk2)
	}()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/ChunkedStream.mp4", nil)
	req.Header.Set("Range", "bytes=0-")
	rec := httptest.NewRecorder()
	sStream.handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK progressive stream for unknown-length chunked HTTP download, got %d", rec.Code)
	}
	if rec.Body.Len() != len(chunk1)+len(chunk2) {
		t.Fatalf("expected full progressive stream of %d bytes, got %d (truncated at chunk 1!)", len(chunk1)+len(chunk2), rec.Body.Len())
	}
}

func TestSearchCacheInvalidationKnabenCapacityAndMultiProtocolMerge(t *testing.T) {
	// 1. Custom indexer URL validation expands both {q} and {page}.
	if _, err := validateCustomIndexerURL("https://indexer.example.org/page/{page}?q={q}", "html"); err != nil {
		t.Fatalf("expected {page} template to validate cleanly, got %v", err)
	}

	// 2. invalidateProviderSearchCache clears aliased cache keys and Knaben's dedicated cache.
	s := testServer(t)
	s.searchCaches = map[string]*providerSearchCache{
		"torrentgalaxy-clone":  {entries: map[string]providerSearchCacheEntry{"q": {}}},
		"torrents-csv":         {entries: map[string]providerSearchCacheEntry{"q": {}}},
		"torrentdownloads-rss": {entries: map[string]providerSearchCacheEntry{"q": {}}},
		"eztv-imdb":            {entries: map[string]providerSearchCacheEntry{"q": {}}},
		"acg-rip":              {entries: map[string]providerSearchCacheEntry{"q": {}}},
	}
	kp := s.knabenSearchProvider()
	kp.mu.Lock()
	kp.cache["dune\x001"] = knabenCacheEntry{expires: time.Now().Add(time.Minute)}
	kp.mu.Unlock()
	s.invalidateProviderSearchCache("torrentgalaxy", "torrentscsv", "torrentdownloads", "eztv", "acgrip", "knaben")
	if len(s.searchCaches) != 0 {
		t.Fatalf("expected aliased provider search caches to be invalidated, remaining=%v", s.searchCaches)
	}
	kp.mu.Lock()
	knabenRemaining := len(kp.cache)
	kp.mu.Unlock()
	if knabenRemaining != 0 {
		t.Fatalf("expected Knaben search cache to be invalidated, remaining=%d", knabenRemaining)
	}

	// 3. searchKnaben honors maxCatalogProviderRequests (6 of 12) when marked as a catalog background request.
	sCap := unlimitedTaxonomyServer(func(r *http.Request) (*http.Response, error) {
		return searchHTTPResponse(`{"hits":[],"total":{"value":0}}`), nil
	})
	catalogCtx := context.WithValue(t.Context(), catalogProviderRequest{}, true)
	var releases []func()
	for range maxCatalogProviderRequests {
		rel, err := sCap.acquireProviderRequest(catalogCtx)
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, rel)
	}
	defer func() {
		for _, rel := range releases {
			rel()
		}
	}()
	shortCatalogCtx, cancel := context.WithTimeout(catalogCtx, 80*time.Millisecond)
	defer cancel()
	if _, _, err := sCap.searchKnaben(shortCatalogCtx, "dune", 1); err == nil {
		t.Fatal("expected catalog-scoped searchKnaben to block when all 6 catalog provider slots are occupied")
	}

	// 4. Multi-protocol deduplicateSearchResults merges Magnet, Torrent, and ED2K Sources + WebSeeds + AICHHash.
	ed2kFirst := "ed2k://|file|Arrival.2016.1080p.mkv|29696|3620ED486009EDDF8F16C1F65A7817AB|s=https://cdn1.example.org/Arrival.mkv|/|sources,198.51.100.10:4662|/"
	ed2kSecond := "ed2k://|file|Arrival.2016.1080p.mkv|29696|3620ED486009EDDF8F16C1F65A7817AB|h=QWERTYUIOPASDFGHJKLZXCVBNM123456|s=https://cdn2.example.org/Arrival.mkv|/|sources,198.51.100.20:4662|/"
	magnetURI := "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Arrival.2016.1080p.mkv"
	merged := deduplicateSearchResults([]searchResult{
		{Name: "Arrival.2016.1080p.mkv", ED2K: ed2kFirst},
		{Name: "Arrival.2016.1080p.mkv", ED2K: ed2kSecond, Magnet: magnetURI, Torrent: "https://mirror.example.org/Arrival.torrent"},
	})
	if len(merged) != 1 {
		t.Fatalf("expected ED2K + Magnet+ED2K results with identical MD4/size to deduplicate, got %d", len(merged))
	}
	if merged[0].Magnet != magnetURI || merged[0].Torrent != "https://mirror.example.org/Arrival.torrent" ||
		!strings.Contains(merged[0].ED2K, "198.51.100.10:4662") ||
		!strings.Contains(merged[0].ED2K, "198.51.100.20:4662") ||
		!strings.Contains(merged[0].ED2K, "cdn1.example.org") ||
		!strings.Contains(merged[0].ED2K, "cdn2.example.org") ||
		!strings.Contains(merged[0].ED2K, "|h=QWERTYUIOPASDFGHJKLZXCVBNM123456|") {
		t.Fatalf("expected multi-protocol duplicate merge to preserve Magnet, Torrent, WebSeeds, Sources, and AICH, got %+v", merged[0])
	}
}




