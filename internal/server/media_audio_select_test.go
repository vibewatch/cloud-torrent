package server

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func syntheticDualAudioMatroska() []byte {
	ebmlElem := func(id []byte, body []byte) []byte {
		if len(body) >= 0x7f {
			panic("synthetic EBML helper expects body < 127 bytes")
		}
		out := make([]byte, 0, len(id)+1+len(body))
		out = append(out, id...)
		out = append(out, byte(0x80|len(body)))
		out = append(out, body...)
		return out
	}

	ebmlHeader := ebmlElem([]byte{0x1A, 0x45, 0xDF, 0xA3}, []byte{0x42, 0x86, 0x81, 0x01})
	trackEntry := func(trackNum byte, trackType byte, flagDefault byte) []byte {
		var body []byte
		body = append(body, 0xD7, 0x81, trackNum)    // TrackNumber
		body = append(body, 0x83, 0x81, trackType)   // TrackType (1=video, 2=audio)
		body = append(body, 0x88, 0x81, flagDefault) // FlagDefault
		body = append(body, 0xB9, 0x81, 0x01)        // FlagEnabled
		return ebmlElem([]byte{0xAE}, body)
	}

	var tracksBody []byte
	tracksBody = append(tracksBody, trackEntry(1, 1, 1)...) // stream 0: video
	tracksBody = append(tracksBody, trackEntry(2, 2, 1)...) // stream 1: audio #1 (default)
	tracksBody = append(tracksBody, trackEntry(3, 2, 0)...) // stream 2: audio #2
	tracks := ebmlElem([]byte{0x16, 0x54, 0xAE, 0x6B}, tracksBody)

	// Append a Cluster + deterministic trailing bytes so Range/If-Range seeks past headers are realistic.
	clusterPayload := bytes.Repeat([]byte("CLUSTERDATA-0123"), 64) // 1024 bytes
	cluster := append([]byte{0x1F, 0x43, 0xB6, 0x75, 0x44, 0x00}, clusterPayload...)

	var seg []byte
	seg = append(seg, 0x18, 0x53, 0x80, 0x67, 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF) // unknown-size Segment
	seg = append(seg, tracks...)
	seg = append(seg, cluster...)

	return append(ebmlHeader, seg...)
}

func TestAudioSelectedContentStrongETagPreservesIfRange(t *testing.T) {
	s := testServer(t)
	raw := syntheticDualAudioMatroska()
	target := filepath.Join(s.engine.Config().DownloadDirectory, "dual.mkv")
	if err := os.WriteFile(target, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	handler := s.handler()

	for _, endpoint := range []string{"/download/dual.mkv?audio=2", "/api/stream/dual.mkv?audio=2"} {
		req1 := httptest.NewRequest(http.MethodGet, endpoint, nil)
		req1.Header.Set("Range", "bytes=0-63")
		rec1 := httptest.NewRecorder()
		handler.ServeHTTP(rec1, req1)
		if rec1.Code != http.StatusPartialContent {
			t.Fatalf("%s initial Range status = %d, want 206", endpoint, rec1.Code)
		}
		etag := rec1.Header().Get("ETag")
		if etag == "" || strings.HasPrefix(etag, "W/") || !strings.HasPrefix(etag, `"`) {
			t.Fatalf("%s ETag = %q, want strong quoted ETag so If-Range stays 206", endpoint, etag)
		}

		// Simulate Chromium seeking to Matroska Cues / resume offset using Range + If-Range: <ETag>.
		// A weak ETag (W/"...") would cause net/http ServeContent to downgrade 206 -> 200 OK full file!
		req2 := httptest.NewRequest(http.MethodGet, endpoint, nil)
		req2.Header.Set("Range", "bytes=256-511")
		req2.Header.Set("If-Range", etag)
		rec2 := httptest.NewRecorder()
		handler.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusPartialContent {
			t.Fatalf("%s Range+If-Range(%s) status = %d (len=%d), want 206 Partial Content", endpoint, etag, rec2.Code, rec2.Body.Len())
		}
		if rec2.Body.Len() != 256 {
			t.Fatalf("%s Range+If-Range body len = %d, want 256", endpoint, rec2.Body.Len())
		}

		// Verify full virtual container places audio stream 2 (TrackNumber 3) ahead of audio stream 1 (TrackNumber 2).
		reqFull := httptest.NewRequest(http.MethodGet, endpoint, nil)
		recFull := httptest.NewRecorder()
		handler.ServeHTTP(recFull, reqFull)
		if recFull.Code != http.StatusOK {
			t.Fatalf("%s full GET status = %d, want 200", endpoint, recFull.Code)
		}
		patched := recFull.Body.Bytes()
		idxTrack3 := bytes.Index(patched, []byte{0xD7, 0x81, 0x03, 0x83, 0x81, 0x02, 0x88, 0x81, 0x01})
		idxTrack2 := bytes.Index(patched, []byte{0xD7, 0x81, 0x02, 0x83, 0x81, 0x02, 0x88, 0x81, 0x00})
		if idxTrack3 < 0 || idxTrack2 < 0 || idxTrack3 >= idxTrack2 {
			t.Fatalf("%s expected TrackNumber 3 (default=1) before TrackNumber 2 (default=0), got idx3=%d idx2=%d", endpoint, idxTrack3, idxTrack2)
		}
	}

	// Base (unpatched) endpoint must also return a distinct strong ETag so switching
	// back to track 0 never collides with ?audio=2 in browser HTTP/Range caches.
	baseReq := httptest.NewRequest(http.MethodGet, "/download/dual.mkv", nil)
	baseReq.Header.Set("Range", "bytes=0-31")
	baseRec := httptest.NewRecorder()
	handler.ServeHTTP(baseRec, baseReq)
	baseETag := baseRec.Header().Get("ETag")
	audioReq := httptest.NewRequest(http.MethodGet, "/download/dual.mkv?audio=2", nil)
	audioReq.Header.Set("Range", "bytes=0-31")
	audioRec := httptest.NewRecorder()
	handler.ServeHTTP(audioRec, audioReq)
	if baseETag == "" || baseETag == audioRec.Header().Get("ETag") {
		t.Fatalf("expected distinct strong ETags for base (%q) vs ?audio=2 (%q)", baseETag, audioRec.Header().Get("ETag"))
	}
}

func TestBOMLessUTF16SubtitleAndArrowEscaping(t *testing.T) {
	if !strings.Contains(inputFormats, ",rm") {
		t.Fatalf("expected inputFormats whitelist to include rm for .rmvb/.rm files: %q", inputFormats)
	}
	srtText := "1\r\n00:00:01,000 --> 00:00:03,500\r\n中文字幕 A --> B 测试\r\n\r\n"
	// Encode as UTF-16LE WITHOUT BOM (0xFF 0xFE), a common Windows/eMule sidecar format.
	var utf16LE []byte
	for _, r := range srtText {
		utf16LE = append(utf16LE, byte(r), byte(r>>8))
	}
	vtt, err := convertSubtitleToWebVTT(utf16LE, "srt")
	if err != nil {
		t.Fatalf("BOM-less UTF-16LE SRT conversion failed: %v", err)
	}
	got := string(vtt)
	if !strings.HasPrefix(got, "WEBVTT\n\n00:00:01.000 --> 00:00:03.500\n") ||
		!strings.Contains(got, "中文字幕 A -- > B 测试") {
		t.Fatalf("unexpected WebVTT output for BOM-less UTF-16LE SRT: %q", got)
	}
}

func TestOpenSubtitlesHostGuardZipMacOSXASSNumericTimeAndLiveM3U8No304(t *testing.T) {
	// 1. OpenSubtitles V1 download URL host suffix guard must reject evilopensubtitles.com.
	for _, bad := range []string{
		"https://evilopensubtitles.com/file.srt",
		"http://dl.opensubtitles.com/file.srt",
		"https://dl.opensubtitles.com:8443/file.srt",
		"https://user:pass@dl.opensubtitles.com/file.srt",
	} {
		if _, ok := allowedOpenSubtitlesDownloadURL(bad); ok {
			t.Fatalf("expected %q to be rejected by allowedOpenSubtitlesDownloadURL", bad)
		}
	}
	for _, good := range []string{
		"https://dl.opensubtitles.com/en/download/sub/123",
		"https://vip.opensubtitles.org/en/download/file/456.gz",
	} {
		if _, ok := allowedOpenSubtitlesDownloadURL(good); !ok {
			t.Fatalf("expected %q to be accepted by allowedOpenSubtitlesDownloadURL", good)
		}
	}

	// 2. ZIP unpacker skips __MACOSX/._* AppleDouble resource forks and .sup files.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	f1, _ := zw.Create("__MACOSX/._Movie.zh.srt")
	_, _ = f1.Write([]byte("\x00\x05\x16\x07binary-appledouble"))
	f2, _ := zw.Create("Movie.sup")
	_, _ = f2.Write([]byte("PG\x00\x00\x00\x00\x00\x00\x00\x00\x80\x00\x00"))
	f3, _ := zw.Create("Subs/Movie.zh.srt")
	_, _ = f3.Write([]byte("1\n00:00:01,000 --> 00:00:02,500\n真实中文字幕\n"))
	_ = zw.Close()

	unpacked, format, err := unpackOnlineSubtitleArchive(zipBuf.Bytes(), "srt")
	if err != nil || format != "srt" || !strings.Contains(string(unpacked), "真实中文字幕") {
		t.Fatalf("expected real SRT from macOS zip, got format=%q err=%v body=%q", format, err, string(unpacked))
	}

	// 3. ASS timestamp numeric comparison handles 20h -> 100h and rejects negative hours.
	assSample := "[Script Info]\nTitle: Test\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
		"Dialogue: 0,-1:00:01.00,0:00:05.00,Default,,0,0,0,,Invalid negative\n" +
		"Dialogue: 0,20:00:00.00,100:00:02.50,Default,,0,0,0,,Long stream cue\n"
	assVTT, err := convertSubtitleToWebVTT([]byte(assSample), "ass")
	if err != nil {
		t.Fatalf("convertASSToWebVTT failed: %v", err)
	}
	if strings.Contains(string(assVTT), "Invalid negative") || !strings.Contains(string(assVTT), "20:00:00.000 --> 100:00:02.500\nLong stream cue") {
		t.Fatalf("unexpected ASS WebVTT output:\n%s", string(assVTT))
	}

	// 4. Sidecar discovery rejects symlinked .srt files inside DownloadDirectory.
	s := testServer(t)
	dlDir := s.engine.Config().DownloadDirectory
	secretFile := filepath.Join(dlDir, ".secret-notes")
	_ = os.WriteFile(secretFile, []byte("1\n00:00:01,000 --> 00:00:02,000\nsecret\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dlDir, "Film.mkv"), []byte("video"), 0o600)
	_ = os.Symlink(secretFile, filepath.Join(dlDir, "Film.zh.srt"))
	if sidecars := discoverSidecarSubtitles(dlDir, "Film.mkv"); len(sidecars) != 0 {
		t.Fatalf("expected symlinked sidecar subtitle to be ignored, got: %+v", sidecars)
	}

	// 5. Live HLS .m3u8 playlist never returns 304 Not Modified on If-Modified-Since, and cleanMediaJobDir wipes partial files.
	jobDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(jobDir, "stale.tmp"), []byte("partial"), 0o600)
	cleanMediaJobDir(jobDir)
	if entries, _ := os.ReadDir(jobDir); len(entries) != 0 {
		t.Fatalf("expected cleanMediaJobDir to remove stale files, got %d entries", len(entries))
	}
	m3u8Body := "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4.0,\n000000.ts\n"
	_ = os.WriteFile(filepath.Join(jobDir, "index.m3u8"), []byte(m3u8Body), 0o600)
	if s.media == nil {
		s.media = &mediaManager{jobs: make(map[string]*mediaJob)}
	}
	s.media.mu.Lock()
	s.media.jobs["joblive1"] = &mediaJob{
		ID:      "joblive1",
		Status:  "ready",
		dir:     jobDir,
		touched: time.Now(),
		readMu:  &sync.RWMutex{},
	}
	s.media.mu.Unlock()

	reqM3U8 := httptest.NewRequest(http.MethodGet, "/media/joblive1/index.m3u8", nil)
	reqM3U8.Header.Set("If-Modified-Since", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
	recM3U8 := httptest.NewRecorder()
	s.serveMedia(recM3U8, reqM3U8)
	if recM3U8.Code != http.StatusOK || recM3U8.Body.String() != m3u8Body {
		t.Fatalf("expected live index.m3u8 to return 200 OK ignoring If-Modified-Since, got status=%d body=%q", recM3U8.Code, recM3U8.Body.String())
	}
}

func TestHealthChecksCloneIdempotentMediaCloseAndDiagnosticsGoroutines(t *testing.T) {
	s := testServer(t)

	// 1. Mutating returned healthReport.Checks must not mutate cached s.healthCache.Checks.
	r1 := s.health()
	r1.Checks["tampered"] = true
	r2 := s.health()
	if r2.Checks["tampered"] {
		t.Fatalf("expected health() to return a cloned Checks map, got shared reference: %+v", r2.Checks)
	}

	// 2. diagnostics() includes positive Goroutines count.
	diag := s.diagnostics()
	if diag.Goroutines < 1 {
		t.Fatalf("expected positive diagnostics Goroutines count, got %d", diag.Goroutines)
	}

	// 3. mediaManager.close() is idempotent, closes open sources, and removes non-empty session dir.
	mm, err := newMediaManagerWithCacheRoot(t.TempDir())
	if err != nil {
		t.Fatalf("newMediaManagerWithCacheRoot: %v", err)
	}
	srcPath := filepath.Join(t.TempDir(), "probe.mkv")
	_ = os.WriteFile(srcPath, []byte("media"), 0o600)
	f, err := os.Open(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	srcID, err := mm.addSource(f, "probe.mkv")
	if err != nil {
		t.Fatal(err)
	}
	if mm.dir != "" {
		_ = os.WriteFile(filepath.Join(mm.dir, "leftover.tmp"), []byte("partial"), 0o600)
	}
	mm.close()
	mm.close() // must not panic on second call
	if mm.hasSource(srcID) {
		t.Fatalf("expected mediaManager.close() to release registered source %s", srcID)
	}
	if mm.dir != "" {
		if _, statErr := os.Stat(mm.dir); !os.IsNotExist(statErr) {
			t.Fatalf("expected non-empty media cache dir %s to be removed on close, statErr=%v", mm.dir, statErr)
		}
	}
}

func TestEBMLVintOverflowAndMP4BoxBounds(t *testing.T) {
	// Crafted Tracks payload with 8-byte VINT size near 2^56-2 must cleanly return false, never panic.
	craftedTracks := []byte{
		0xAE,                                           // TrackEntry ID
		0x01, 0x7F, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFE, // 8-byte VINT size = (1<<55)-2
		0x83, 0x81, 0x02,
	}
	if _, ok := reorderMatroskaTracksPayload(craftedTracks, 0); ok {
		t.Fatal("expected crafted huge EBML VINT Tracks payload to be rejected")
	}

	// Crafted EBML file header with huge EBML size must not overflow segStart.
	craftedHeader := make([]byte, 64)
	copy(craftedHeader, []byte{
		0x1A, 0x45, 0xDF, 0xA3,                         // EBML ID
		0x01, 0x7F, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFE, // huge EBML size
	})
	if _, _, ok := buildMatroskaAudioTrackPatch(bytes.NewReader(craftedHeader), int64(len(craftedHeader)), 0); ok {
		t.Fatal("expected crafted huge EBML header size to be rejected")
	}

	// Crafted MP4 box claiming 0xFFFFFFFF bytes must be rejected without panic.
	craftedMP4 := []byte{0xFF, 0xFF, 0xFF, 0xFF, 'h', 'v', 'c', 'C', 0, 1, 2, 3}
	if got := findMP4BoxPayload(craftedMP4, "hvcC"); got != nil {
		t.Fatalf("expected oversized MP4 box to return nil, got %x", got)
	}
}




