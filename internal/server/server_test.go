package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/jpillora/cloud-torrent/internal/engine"
	"github.com/jpillora/cloud-torrent/internal/netpolicy"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	s := &Server{Title: "Test Cloud", ConfigPath: filepath.Join(t.TempDir(), "config.json"), engine: engine.New(),
		static: http.NotFoundHandler(), remote: remoteClient()}
	t.Cleanup(func() { s.engine.Close() })
	dir := t.TempDir()
	var err error
	for range 5 {
		err = s.reconfigure(engine.Config{DownloadDirectory: dir, IncomingPort: freeIncomingPort(t)})
		if err == nil || !strings.Contains(err.Error(), "address already in use") {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func freeIncomingPort(t *testing.T) int {
	t.Helper()
	for range 100 {
		listener, err := net.Listen("tcp4", "0.0.0.0:0")
		if err != nil {
			t.Fatal(err)
		}

		port := listener.Addr().(*net.TCPAddr).Port
		packet4, err4 := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
		packet6, err6 := net.ListenUDP("udp6", &net.UDPAddr{Port: port})
		listener.Close()
		if packet4 != nil {
			packet4.Close()
		}
		if packet6 != nil {
			packet6.Close()
		}
		if err4 == nil && err6 == nil {
			return port
		}
	}
	t.Fatal("could not find a free TCP and UDP port")
	return 0
}

func TestUnfinishedBulkRequestValidation(t *testing.T) {
	s := testServer(t)
	for _, query := range []string{"unfinished=2", "unfinished=", "unfinished=1&unfinished=0"} {
		if w := request(s, "POST", "/api/torrents?"+query, "stop"); w.Code != 400 {
			t.Fatalf("invalid scope accepted: %s (%d)", query, w.Code)
		}
	}
	for _, query := range []string{"", "?unfinished=0", "?unfinished=1"} {
		if w := request(s, "POST", "/api/torrents"+query, "stop"); w.Code != 200 {
			t.Fatalf("valid scope rejected: %s (%d %s)", query, w.Code, w.Body)
		}
	}
	if w := request(s, "POST", "/api/torrents?unfinished=1", "delete"); w.Code != 400 {
		t.Fatal("invalid scoped bulk command accepted")
	}
}

func torrentFileFixture(t *testing.T) ([]byte, string) {
	t.Helper()
	piece := sha1.Sum(make([]byte, 16384))
	info, err := bencode.Marshal(metainfo.Info{
		Name: "sample", PieceLength: 16384, Pieces: piece[:],
		Files: []metainfo.FileInfo{{Length: 16384, Path: []string{"data.bin"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	meta := metainfo.MetaInfo{InfoBytes: info}
	var data bytes.Buffer
	if err := meta.Write(&data); err != nil {
		t.Fatal(err)
	}
	return data.Bytes(), meta.HashInfoBytes().HexString()
}

func request(s *Server, method, target, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	return w
}

func TestAppContentSecurityPolicySupportsEmbeddedPlayerAssets(t *testing.T) {
	csp := request(testServer(t), "GET", "/", "").Header().Get("Content-Security-Policy")
	for _, directive := range []string{"script-src 'self'", "style-src 'self'", "font-src 'self' data:", "media-src 'self' blob:", "connect-src 'self' blob:"} {
		if !strings.Contains(csp, directive) {
			t.Errorf("Content-Security-Policy missing %q: %s", directive, csp)
		}
	}
}

func TestDownloadConfinementAndRanges(t *testing.T) {
	s := testServer(t)
	dir := s.engine.Config().DownloadDirectory
	if err := os.WriteFile(filepath.Join(dir, "movie #1.mp4"), []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "danger.html"), []byte("<script>alert(1)</script>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".private"), []byte("hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../outside", "..%2foutside", "%2e%2e/outside", ".private", "./movie.mp4", "", "a/%5C../outside"} {
		for _, method := range []string{"GET", "DELETE"} {
			w := request(s, method, "/download/"+name, "")
			if w.Code < 400 {
				t.Errorf("%s %q returned %d", method, name, w.Code)
			}
		}
	}
	r := httptest.NewRequest("GET", "/download/movie%20%231.mp4", nil)
	r.Header.Set("Range", "bytes=2-5")
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 206 || w.Body.String() != "2345" || w.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("range response: %d %v %s", w.Code, w.Header(), w.Body)
	}
	w = request(s, "HEAD", "/download/movie%20%231.mp4", "")
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "10" {
		t.Fatalf("HEAD response: %d %v", w.Code, w.Header())
	}
	w = request(s, "GET", "/download/danger.html", "")
	if !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatal("non-media download must not execute as same-origin HTML")
	}
	outside := filepath.Join(t.TempDir(), "outside.mp4")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link.mp4")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, method := range []string{"GET", "HEAD", "DELETE"} {
		w = request(s, method, "/download/link.mp4", "")
		if w.Code != 404 {
			t.Errorf("symlink %s returned %d", method, w.Code)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("outside file changed")
	}
}

func TestDirectoryListingAndZIP(t *testing.T) {
	s := testServer(t)
	dir := s.engine.Config().DownloadDirectory
	if err := os.MkdirAll(filepath.Join(dir, "collection", "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"collection/example.txt", "collection/.hidden"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("example"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tree, err := listFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	var collection *fsNode
	for _, node := range tree.Children {
		if node.Name == "collection" {
			collection = node
		}
	}
	if collection == nil || !collection.Directory || collection.Size != 7 || len(collection.Children) != 2 {
		t.Fatalf("unexpected tree: %+v", collection)
	}
	w := request(s, "GET", "/download/collection", "")
	if w.Code != 200 {
		t.Fatalf("archive: %d %s", w.Code, w.Body)
	}
	archive, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := make(map[string]bool)
	for _, file := range archive.File {
		names[file.Name] = true
	}
	if len(names) != 3 || !names["collection/"] || !names["collection/empty/"] || !names["collection/example.txt"] {
		t.Fatalf("archive files: %v", names)
	}
	w = request(s, "DELETE", "/download/collection", "")
	if w.Code != 204 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "collection")); !os.IsNotExist(err) {
		t.Fatal("directory not deleted")
	}
}

func TestDeleteDownloadRemovesOwningTorrentWhenRequested(t *testing.T) {
	s := testServer(t)
	data, hash := torrentFileFixture(t)
	if w := request(s, http.MethodPost, "/api/torrentfile", string(data)); w.Code != http.StatusOK {
		t.Fatalf("add torrent: %d %s", w.Code, w.Body)
	}
	file := filepath.Join(s.engine.Config().DownloadDirectory, "sample", "data.bin")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("download"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := request(s, http.MethodDelete, "/download/sample", ""); w.Code != http.StatusConflict {
		t.Fatalf("unguarded delete: %d %s", w.Code, w.Body)
	}
	if w := request(s, http.MethodDelete, "/download/sample?removeTorrents=1", ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete with owning torrent: %d %s", w.Code, w.Body)
	}
	if _, exists := s.engine.GetTorrents()[hash]; exists {
		t.Fatal("owning torrent was not removed")
	}
	if _, err := os.Stat(filepath.Dir(file)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("download was not deleted: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(s.engine.Config().DownloadDirectory, deletingDirectory))
	if err != nil || len(entries) != 0 {
		t.Fatalf("quarantined download was not cleaned: %v %v", entries, err)
	}
}

func TestDeleteDownloadOffersOnlyAnActuallyEmptyParent(t *testing.T) {
	for _, remaining := range []string{"", "other.txt", ".hidden", "subfolder", "subfolder/keep.txt"} {
		t.Run(remaining, func(t *testing.T) {
			s := testServer(t)
			directory := s.engine.Config().DownloadDirectory
			parent := "电影 + test"
			if err := os.MkdirAll(filepath.Join(directory, parent, "subfolder"), 0700); err != nil {
				t.Fatal(err)
			}
			if remaining != "" && remaining != "subfolder" {
				if err := os.WriteFile(filepath.Join(directory, parent, remaining), []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			// An empty child folder still counts as content.
			if remaining != "subfolder" && remaining != "subfolder/keep.txt" {
				if err := os.Remove(filepath.Join(directory, parent, "subfolder")); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(directory, parent, "delete.txt"), []byte("delete"), 0600); err != nil {
				t.Fatal(err)
			}
			response := request(s, "DELETE", "/download/"+url.PathEscape(parent)+"/delete.txt?removeTorrents=1", "")
			if response.Code != 204 {
				t.Fatalf("delete: %d %s", response.Code, response.Body)
			}
			want := ""
			if remaining == "" {
				want = url.PathEscape(parent)
			}
			if got := response.Header().Get("X-Cloud-Torrent-Empty-Parent"); got != want {
				t.Fatalf("empty parent: got %q want %q", got, want)
			}
			if _, err := os.Stat(filepath.Join(directory, parent)); err != nil {
				t.Fatalf("parent must remain until separately confirmed: %v", err)
			}
		})
	}
}

func TestEmptyFolderDeletionNeverRemovesContents(t *testing.T) {
	s := testServer(t)
	directory := s.engine.Config().DownloadDirectory
	for _, name := range []string{"empty", "changed", "hidden", "nested"} {
		if err := os.Mkdir(filepath.Join(directory, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"changed/new.txt", "hidden/.keep", "file.txt"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(directory, "nested", "child"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"changed", "hidden", "nested", "file.txt"} {
		response := request(s, "DELETE", "/download/"+name+"?emptyOnly=1&removeTorrents=1", "")
		if response.Code != 409 {
			t.Fatalf("%s: %d %s", name, response.Code, response.Body)
		}
		if _, err := os.Stat(filepath.Join(directory, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"changed/new.txt", "hidden/.keep", "file.txt"} {
		if data, err := os.ReadFile(filepath.Join(directory, name)); err != nil || string(data) != "keep" {
			t.Fatalf("contents changed: %s %q %v", name, data, err)
		}
	}
	if response := request(s, "DELETE", "/download/empty?emptyOnly=1", ""); response.Code != 204 {
		t.Fatalf("empty: %d %s", response.Code, response.Body)
	}
	if response := request(s, "DELETE", "/download/file.txt?removeTorrents=1", ""); response.Code != 204 ||
		response.Header().Get("X-Cloud-Torrent-Empty-Parent") != "" {
		t.Fatalf("root-level deletion must never offer the download root: %d %v", response.Code, response.Header())
	}
	if _, err := os.Stat(filepath.Join(directory, "empty")); !os.IsNotExist(err) {
		t.Fatalf("empty folder remains: %v", err)
	}
	for _, name := range []string{"", ".", ".cloud-torrent", ".."} {
		if response := request(s, "DELETE", "/download/"+name+"?emptyOnly=1", ""); response.Code < 400 {
			t.Fatalf("protected path accepted: %q %d", name, response.Code)
		}
	}
}

func TestEmptyFolderDeletionPreservesActiveTransfers(t *testing.T) {
	s := testServer(t)
	directory := s.engine.Config().DownloadDirectory
	if err := os.Mkdir(filepath.Join(directory, "sample"), 0700); err != nil {
		t.Fatal(err)
	}
	data, hash := torrentFileFixture(t)
	if response := request(s, "POST", "/api/torrentfile", string(data)); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	response := request(s, "DELETE", "/download/sample?emptyOnly=1&removeTorrents=1", "")
	if response.Code != 409 {
		t.Fatalf("busy: %d %s", response.Code, response.Body)
	}
	if _, exists := s.engine.GetTorrents()[hash]; !exists {
		t.Fatal("cleanup removed a torrent")
	}
}

func TestPendingMagnetAllowsUnrelatedDownloadDeletionAndReservedPathsBlockBeforeQuarantine(t *testing.T) {
	s := testServer(t)
	dir := s.engine.Config().DownloadDirectory
	unrelated := filepath.Join(dir, "Аркейн.Arcane.S02")
	if err := os.MkdirAll(unrelated, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unrelated, "episode.mkv"), []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("1", 40)
	if err := s.engine.NewMagnet("magnet:?xt=urn:btih:" + hash + "&dn=Inside.No.9.S08"); err != nil {
		t.Fatal(err)
	}
	w := request(s, http.MethodDelete, "/download/"+url.PathEscape("Аркейн.Arcane.S02")+"?removeTorrents=1", "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("unrelated deletion with pending magnet failed: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(unrelated); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted folder still exists: %v", err)
	}
	if _, exists := s.engine.GetTorrents()[hash]; !exists {
		t.Fatal("unrelated deletion removed pending magnet")
	}

	data, _ := torrentFileFixture(t)
	if response := request(s, "POST", "/api/torrentfile", string(data)); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	managedDir := filepath.Join(dir, "sample")
	if err := os.MkdirAll(managedDir, 0700); err != nil {
		t.Fatal(err)
	}
	managedFile := filepath.Join(managedDir, "data.bin")
	if err := os.WriteFile(managedFile, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	stateFile := filepath.Join(s.engine.Config().StateDirectory, "state.json")
	if err := os.Remove(stateFile); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateFile, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(stateFile) })
	w = request(s, http.MethodDelete, "/download/sample/data.bin?removeTorrents=1", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("failed torrent removal deletion: %d %s", w.Code, w.Body)
	}
	if content, err := os.ReadFile(managedFile); err != nil || string(content) != "keep" {
		t.Fatalf("blocked deletion changed managed file: %q %v", content, err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, deletingDirectory))
	if (err != nil && !errors.Is(err, os.ErrNotExist)) || len(entries) != 0 {
		t.Fatalf("blocked deletion created a quarantine: %v %v", entries, err)
	}
}

func TestDeferredQuarantineCleanupRunsAtRuntime(t *testing.T) {
	s := testServer(t)
	dir := s.engine.Config().DownloadDirectory
	target := filepath.Join(dir, deletingDirectory, "pending")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "data"), []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	s.scheduleQuarantineCleanup(dir)
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, err := os.Stat(target)
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("scheduled quarantine cleanup did not run")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAPIValidationAndAuth(t *testing.T) {
	s := testServer(t)
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{"GET", "/api/magnet", "", 405},
		{"POST", "/api/missing", "", 404},
		{"POST", "/api/torrent", "start:" + strings.Repeat("a", 100), 400},
		{"POST", "/api/magnet", "magnet:?xt=urn:btih:" + strings.Repeat("0", 40), 400},
		{"POST", "/api/magnet", "magnet:?xt=urn:btmh:1220" + strings.Repeat("0", 64), 400},
		{"POST", "/api/magnet", "magnet:?xt=urn:btih:" + strings.Repeat("1", 40) + "&xt=urn:btmh:1220" + strings.Repeat("1", 64), 400},
		{"POST", "/api/torrentfile", "not a torrent", 400},
		{"POST", "/api/magnet?review=2", "magnet:?xt=urn:btih:" + strings.Repeat("0", 40), 400},
		{"POST", "/api/magnet?review=1&review=0", "magnet:?xt=urn:btih:" + strings.Repeat("0", 40), 400},
		{"POST", "/api/selection", `{"infoHash":"abc","files":[],"unknown":true}`, 400},
		{"POST", "/api/configure", `{"DownloadDirectory":"","IncomingPort":1234}`, 400},
		{"POST", "/api/configure", `{} {}`, 400},
		{"POST", "/api/configure", `{"Unknown":true}`, 400},
		{"POST", "/api/magnet", strings.Repeat("x", maxRequestBytes+1), 413},
		{"GET", "/api/state", "", 200},
	} {
		w := request(s, tc.method, tc.path, tc.body)
		if w.Code != tc.code {
			t.Errorf("%s %s: got %d, want %d: %s", tc.method, tc.path, w.Code, tc.code, w.Body)
		}
	}
	r := httptest.NewRequest("POST", "/api/torrent", strings.NewReader("delete:abc"))
	r.Header.Set("Origin", "https://evil.example")
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("cross-origin request: %d", w.Code)
	}
	r = httptest.NewRequest("POST", "/api/torrent", strings.NewReader("delete:abc"))
	r.Header.Set("Referer", "https://evil.example/transfers")
	w = httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("cross-origin referer: %d", w.Code)
	}
	r = httptest.NewRequest("POST", "/api/missing", nil)
	r.Host = "cloud-torrent.example"
	r.Header.Set("Referer", "https://cloud-torrent.example/transfers")
	w = httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatalf("same-origin referer: %d", w.Code)
	}
	s.Auth = "user:password:with:colons"
	w = request(s, "GET", "/api/state", "")
	if w.Code != 401 {
		t.Fatal("missing authentication accepted")
	}
	r = httptest.NewRequest("GET", "/api/state", nil)
	r.SetBasicAuth("user", "password:with:colons")
	w = httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("valid authentication: %d", w.Code)
	}
	if !json.Valid(w.Body.Bytes()) {
		t.Fatal("state is not JSON")
	}
}

func TestAPIReviewsAndConfirmsTorrentFiles(t *testing.T) {
	s := testServer(t)
	data, hash := torrentFileFixture(t)
	if w := request(s, "POST", "/api/torrentfile?review=1", string(data)); w.Code != http.StatusOK {
		t.Fatalf("add review torrent: %d %s", w.Code, w.Body)
	}
	torrent := s.engine.GetTorrents()[hash]
	if torrent == nil || !torrent.Review || torrent.Started || torrent.Status != "review" {
		t.Fatalf("torrent was not held for review: %+v", torrent)
	}
	mixed := fmt.Sprintf(`{"infoHash":%q,"all":true,"files":["sample/data.bin"]}`, hash)
	if w := request(s, "POST", "/api/selection", mixed); w.Code != http.StatusBadRequest {
		t.Fatalf("mixed all/path selection accepted: %d %s", w.Code, w.Body)
	}
	body := fmt.Sprintf(`{"infoHash":%q,"all":false,"files":["sample/data.bin"]}`, hash)
	if w := request(s, "POST", "/api/selection", body); w.Code != http.StatusOK {
		t.Fatalf("confirm review torrent: %d %s", w.Code, w.Body)
	}
	torrent = s.engine.GetTorrents()[hash]
	if torrent.Review || !torrent.Started || !torrent.Files[0].Selected {
		t.Fatalf("review confirmation did not start selection: %+v", torrent)
	}
}

func TestConfigurationDecodeIsStrictAndPreservesMissingFields(t *testing.T) {
	config := engine.Config{
		AutoStart: true, DownloadDirectory: "/existing", EnableUpload: true,
		IncomingPort: 50007, DownloadRateLimit: 1024,
	}
	if err := decodeConfiguration([]byte(`{"IncomingPort":43100,"EnableUpload":false}`), &config); err != nil {
		t.Fatal(err)
	}
	if !config.AutoStart || config.DownloadDirectory != "/existing" || config.EnableUpload ||
		config.IncomingPort != 43100 || config.DownloadRateLimit != 1024 {
		t.Fatalf("partial configuration discarded existing values: %+v", config)
	}
	for _, data := range []string{
		`null`,
		`[]`,
		`{"DownloadDirecotry":"/unexpected"}`,
		`{"IncomingPort":50007} {}`,
	} {
		current := config
		if err := decodeConfiguration([]byte(data), &current); err == nil {
			t.Errorf("invalid configuration accepted: %s", data)
		}
	}
}

func TestPublicRemoteAddresses(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.1", "169.254.169.254", "::1", "::ffff:127.0.0.1", "fc00::1", "100.100.100.200", "198.18.0.1", "64:ff9b::7f00:1", "2002:7f00:1::"} {
		if netpolicy.PublicIP(netip.MustParseAddr(ip)) {
			t.Errorf("private/reserved address allowed: %s", ip)
		}
	}
	if !netpolicy.PublicIP(netip.MustParseAddr("8.8.8.8")) || !netpolicy.PublicIP(netip.MustParseAddr("2606:4700:4700::1111")) {
		t.Fatal("public addresses rejected")
	}
	s := &Server{remote: remoteClient()}
	for _, address := range []string{"http://127.0.0.1:1", "http://[::1]:1", "file:///etc/passwd", "https://user:pass@example.com"} {
		if _, err := s.fetchRemote(context.Background(), address, 20); err == nil {
			t.Errorf("accepted remote address %s", address)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRemoteResponseLimits(t *testing.T) {
	closed := false
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: &closeReader{Reader: strings.NewReader("12345"), closed: &closed}, Header: http.Header{}}, nil
	})}}
	if _, err := s.fetchRemote(context.Background(), "https://example.com/file", 4); err == nil {
		t.Fatal("oversized response accepted")
	}
	if !closed {
		t.Fatal("remote body leaked")
	}
}

type closeReader struct {
	io.Reader
	closed *bool
}

func (r *closeReader) Close() error { *r.closed = true; return nil }

func TestConfigurationWriteFailurePreservesEngine(t *testing.T) {
	s := testServer(t)
	before := s.engine.Config()
	s.ConfigPath = filepath.Join(t.TempDir(), "missing", "config.json")
	after := before
	after.AutoStart = !before.AutoStart
	if err := s.reconfigure(after); err == nil {
		t.Fatal("configuration write failure ignored")
	}
	if !s.engine.Config().Equal(before) {
		t.Fatal("failed configuration changed the live engine")
	}
}

func TestFailedReconfigureRestoresConfigurationFile(t *testing.T) {
	s := testServer(t)
	previous, err := os.ReadFile(s.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	before := s.engine.Config()
	busy, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	invalid := before
	invalid.IncomingPort = busy.Addr().(*net.TCPAddr).Port
	if err := s.reconfigure(invalid); err == nil {
		t.Fatal("occupied incoming port was accepted")
	}
	current, err := os.ReadFile(s.ConfigPath)
	if err != nil || !bytes.Equal(previous, current) || !s.engine.Config().Equal(before) {
		t.Fatal("failed reconfiguration changed the saved or running configuration")
	}
}

func TestDirectoryEnumerationBudget(t *testing.T) {
	for _, prefix := range []string{"file", ".hidden"} {
		t.Run(prefix, func(t *testing.T) {
			dir := t.TempDir()
			for _, suffix := range []string{"a", "b", "c", "d", "e"} {
				if err := os.WriteFile(filepath.Join(dir, prefix+suffix), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			tree, err := listFilesWithin(dir, 3)
			if err != nil {
				t.Fatal(err)
			}
			if !tree.Truncated || len(tree.Children) > 3 {
				t.Fatalf("directory budget was not enforced: %+v", tree)
			}
			if prefix == ".hidden" && len(tree.Children) != 0 {
				t.Fatal("hidden files were exposed")
			}
		})
	}
}

func TestShutdownWaitsForActiveHandlers(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, "complete")
	})}
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() { serveDone <- serveUntilShutdown(ctx, server, func() error { return server.Serve(listener) }) }()
	responseDone := make(chan string, 1)
	go func() {
		response, err := http.Get("http://" + listener.Addr().String())
		if err != nil {
			responseDone <- err.Error()
			return
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			responseDone <- err.Error()
			return
		}
		responseDone <- string(body)
	}()
	<-started
	cancel()
	select {
	case err := <-serveDone:
		close(release)
		t.Fatalf("server returned before its handler finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case response := <-responseDone:
		if response != "complete" {
			t.Fatalf("active response truncated: %q", response)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("active response did not finish")
	}
	if err := <-serveDone; err != nil {
		t.Fatal(err)
	}
}
