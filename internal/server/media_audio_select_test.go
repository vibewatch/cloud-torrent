package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

