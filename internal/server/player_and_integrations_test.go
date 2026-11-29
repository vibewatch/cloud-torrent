package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMediaArgsSupportsHEVCDirectFMP4QualityProfilesAndHDRTonemap(t *testing.T) {
	hevcInfo := mediaInfo{
		Duration: 7200,
		Streams: []mediaStream{
			{Index: 0, Type: "video", Codec: "hevc", Width: 3840, Height: 2160, PixelFormat: "yuv420p10le", HDR: "HDR10"},
			{Index: 1, Type: "audio", Codec: "eac3", Channels: 6, Language: "eng"},
		},
	}

	// 1. Direct HEVC fMP4 copy when browser supports HEVC and MaxHeight is Auto (0).
	directArgs, err := mediaArgs("http://127.0.0.1:9999/src", "/tmp/job1", hevcInfo, mediaOptions{
		Mode:      "auto",
		AllowHEVC: true,
	})
	if err != nil {
		t.Fatalf("unexpected error for HEVC direct stream: %v", err)
	}
	if !slices.Contains(directArgs, "fmp4") || !slices.Contains(directArgs, "hvc1") || !slices.Contains(directArgs, "copy") {
		t.Fatalf("expected fMP4 HEVC direct stream args, got: %v", directArgs)
	}

	// 2. Adaptive 720p transcode with HDR tone-mapping and NVENC hardware acceleration.
	transcodeArgs, err := mediaArgs("http://127.0.0.1:9999/src", "/tmp/job2", hevcInfo, mediaOptions{
		Mode:      "auto",
		AllowHEVC: true,
		MaxHeight: 720,
		hwEncoder: "h264_nvenc",
		tonemap:   true,
	})
	if err != nil {
		t.Fatalf("unexpected error for 720p NVENC HDR transcode: %v", err)
	}
	joined := strings.Join(transcodeArgs, " ")
	for _, want := range []string{"tonemap=tonemap=hable", "scale=-2:'min(ih,720)'", "h264_nvenc", "4500k", "aresample=ocl=stereo:clev=1.0:slev=0.707", "256k"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in transcode args: %s", want, joined)
		}
	}

	// 3. Direct AV1 fMP4 copy + AAC copy when client supports AV1 natively.
	av1Info := mediaInfo{
		Duration: 3600,
		Streams: []mediaStream{
			{Index: 0, Type: "video", Codec: "av1", Width: 3840, Height: 2160, PixelFormat: "yuv420p10le", HDR: "HDR10"},
			{Index: 1, Type: "audio", Codec: "aac", Channels: 6, Language: "eng"},
		},
	}
	av1Args, err := mediaArgs("http://127.0.0.1:9999/src", "/tmp/job3", av1Info, mediaOptions{
		Mode:     "auto",
		AllowAV1: true,
	})
	if err != nil {
		t.Fatalf("unexpected error for AV1 direct stream: %v", err)
	}
	av1Joined := strings.Join(av1Args, " ")
	if !strings.Contains(av1Joined, "-c:v copy") || !strings.Contains(av1Joined, "-c:a copy") || !slices.Contains(av1Args, "fmp4") {
		t.Fatalf("expected zero-transcode fMP4 AV1+AAC copy, got: %v", av1Args)
	}

	// 4. When client supports 8-bit HEVC but explicitly lacks 10-bit Main10 (allowHevc10=false),
	// 10-bit HEVC falls back to clean H.264 SDR transcode while 8-bit HEVC still copies directly.
	no10Bit := false
	fallbackArgs, err := mediaArgs("http://127.0.0.1:9999/src", "/tmp/job4", hevcInfo, mediaOptions{
		Mode:        "auto",
		AllowHEVC:   true,
		AllowHEVC10: &no10Bit,
		tonemap:     true,
	})
	if err != nil {
		t.Fatalf("unexpected error for 10-bit HEVC fallback: %v", err)
	}
	fallbackJoined := strings.Join(fallbackArgs, " ")
	if strings.Contains(fallbackJoined, "-c:v copy") || !strings.Contains(fallbackJoined, "tonemap=tonemap=hable") {
		t.Fatalf("expected 10-bit HEVC to transcode when allowHevc10=false, got: %v", fallbackArgs)
	}

	hevc8Info := mediaInfo{
		Duration: 3600,
		Streams: []mediaStream{
			{Index: 0, Type: "video", Codec: "hevc", Width: 1920, Height: 1080, PixelFormat: "yuv420p"},
		},
	}
	hevc8Args, err := mediaArgs("http://127.0.0.1:9999/src", "/tmp/job5", hevc8Info, mediaOptions{
		Mode:        "auto",
		AllowHEVC:   true,
		AllowHEVC10: &no10Bit,
	})
	if err != nil || !slices.Contains(hevc8Args, "hvc1") || !slices.Contains(hevc8Args, "copy") {
		t.Fatalf("expected 8-bit HEVC direct copy when allowHevc10=false, got: %v (err=%v)", hevc8Args, err)
	}

	// 5. Dolby Vision Profile 5 (proprietary IPT-PQ-C2, no HDR10 base layer) must NOT be copied as hvc1
	// onto browsers without native Dolby Vision (avoiding purple/green output), while Safari (AllowDolbyVision=true)
	// gets fMP4 -tag:v dvh1, and Profile 8 (HDR10 base layer) still copies directly as hvc1 everywhere.
	doviP5Info := mediaInfo{
		Duration: 3600,
		Streams: []mediaStream{
			{Index: 0, Type: "video", Codec: "hevc", Width: 3840, Height: 2160, PixelFormat: "yuv420p10le", HDR: "Dolby Vision", DoViProfile: 5},
			{Index: 1, Type: "audio", Codec: "eac3", Channels: 6, Language: "eng"},
		},
	}
	doviP5NonSafari, err := mediaArgs("http://127.0.0.1:9999/src", "/tmp/job6", doviP5Info, mediaOptions{
		Mode:      "auto",
		AllowHEVC: true,
	})
	if err != nil || slices.Contains(doviP5NonSafari, "hvc1") || strings.Contains(strings.Join(doviP5NonSafari, " "), "-c:v copy") {
		t.Fatalf("expected DoVi Profile 5 to avoid hvc1 copy when AllowDolbyVision=false, got: %v (err=%v)", doviP5NonSafari, err)
	}

	doviP5Safari, err := mediaArgs("http://127.0.0.1:9999/src", "/tmp/job7", doviP5Info, mediaOptions{
		Mode:             "auto",
		AllowHEVC:        true,
		AllowDolbyVision: true,
	})
	if err != nil || !slices.Contains(doviP5Safari, "dvh1") || !slices.Contains(doviP5Safari, "fmp4") {
		t.Fatalf("expected DoVi Profile 5 to direct-copy as dvh1 fMP4 when AllowDolbyVision=true, got: %v (err=%v)", doviP5Safari, err)
	}

	doviP8Info := mediaInfo{
		Duration: 3600,
		Streams: []mediaStream{
			{Index: 0, Type: "video", Codec: "hevc", Width: 3840, Height: 2160, PixelFormat: "yuv420p10le", ColorTransfer: "smpte2084", HDR: "Dolby Vision", DoViProfile: 8, DoViCompatID: 1},
		},
	}
	doviP8Args, err := mediaArgs("http://127.0.0.1:9999/src", "/tmp/job8", doviP8Info, mediaOptions{
		Mode:      "auto",
		AllowHEVC: true,
	})
	if err != nil || !slices.Contains(doviP8Args, "hvc1") || !slices.Contains(doviP8Args, "copy") {
		t.Fatalf("expected DoVi Profile 8 (HDR10 base layer) to direct-copy as hvc1, got: %v (err=%v)", doviP8Args, err)
	}
}

func TestProbeHelpersDetectHDRFrameRateAndChapterKinds(t *testing.T) {
	if fps := parseProbeFrameRate("24000/1001"); fps < 23.97 || fps > 23.98 {
		t.Fatalf("unexpected parsed frame rate: %v", fps)
	}
	if hdr, prof, _ := detectProbeHDR("smpte2084", "bt2020nc", "", nil); hdr != "HDR10" || prof != 0 {
		t.Fatalf("expected HDR10 profile 0, got %q profile %d", hdr, prof)
	}
	if hdr, prof, compat := detectProbeHDR("", "bt2020nc", "dvh1", []probeSideData{
		{Type: "DOVI configuration record", DvProfile: 5, DvCompatID: 0},
	}); hdr != "Dolby Vision" || prof != 5 || compat != 0 {
		t.Fatalf("expected Dolby Vision profile 5 compat 0, got %q profile %d compat %d", hdr, prof, compat)
	}
	if kind := classifyChapterKind("Opening Credits"); kind != "intro" {
		t.Fatalf("expected intro chapter kind, got %q", kind)
	}
	if kind := classifyChapterKind("End Credits"); kind != "credits" {
		t.Fatalf("expected credits chapter kind, got %q", kind)
	}

	// Verify playlistHasPlayableSegment guards fMP4 init.mp4 non-empty readiness.
	dir := t.TempDir()
	fmp4M3u8 := "#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:4.000,\n000000.m4s\n"
	if err := os.WriteFile(filepath.Join(dir, "index.m3u8"), []byte(fmp4M3u8), 0o600); err != nil {
		t.Fatal(err)
	}
	if playlistHasPlayableSegment(dir) {
		t.Fatalf("expected fMP4 playlist without init.mp4 to remain not-yet-ready")
	}
	if err := os.WriteFile(filepath.Join(dir, "init.mp4"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if playlistHasPlayableSegment(dir) {
		t.Fatalf("expected fMP4 playlist with 0-byte init.mp4 to remain not-yet-ready")
	}
	if err := os.WriteFile(filepath.Join(dir, "init.mp4"), []byte("ftypisom"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !playlistHasPlayableSegment(dir) {
		t.Fatalf("expected fMP4 playlist with populated init.mp4 to be ready")
	}
}

func TestWatchHistoryAndIntegrationsEndpointsPersistCleanly(t *testing.T) {
	s := testServer(t)
	s.ConfigPath = filepath.Join(t.TempDir(), "config", "cloud-torrent.json")

	// Save watch history position + preferred tracks
	audioIdx := 2
	body, _ := json.Marshal(watchHistoryItem{
		Path:        "Movies/Dune.Part.Two.2024.mkv",
		Title:       "Dune: Part Two (2024)",
		Position:    1425.6,
		Duration:    9960,
		AudioTrack:  &audioIdx,
		SubtitleKey: "sidecar:Dune.zh.srt",
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/watch-history", bytes.NewReader(body))
	s.serveWatchHistory(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 saving watch history, got %d: %s", rec.Code, rec.Body.String())
	}

	recGet := httptest.NewRecorder()
	s.serveWatchHistory(recGet, httptest.NewRequest(http.MethodGet, "/api/watch-history", nil))
	var historyPayload struct {
		Items []watchHistoryItem `json:"items"`
	}
	if err := json.Unmarshal(recGet.Body.Bytes(), &historyPayload); err != nil || len(historyPayload.Items) != 1 {
		t.Fatalf("unexpected watch history response: %v %s", err, recGet.Body.String())
	}
	if historyPayload.Items[0].SubtitleKey != "sidecar:Dune.zh.srt" || historyPayload.Items[0].AudioTrack == nil || *historyPayload.Items[0].AudioTrack != 2 {
		t.Fatalf("watch history lost track preferences: %+v", historyPayload.Items[0])
	}

	// Save API keys & custom indexer via /api/integrations and verify secrets stay masked
	tmdbKey := "tmdb-secret-123456"
	cookieVal := "uid=99; pass=secretcookie"
	preferDirect := true
	intBody, _ := json.Marshal(integrationsUpdateRequest{
		TMDBAPIKey:         &tmdbKey,
		PreferDirectStream: &preferDirect,
		UpsertCustomIndexer: &customIndexerUpsert{
			Name:    "Private Cinema Feed",
			Kind:    "rss",
			URL:     "https://pt.example.org/rss?q={q}",
			Cookie:  &cookieVal,
			Enabled: true,
		},
	})
	recInt := httptest.NewRecorder()
	s.serveIntegrations(recInt, httptest.NewRequest(http.MethodPost, "/api/integrations", bytes.NewReader(intBody)))
	if recInt.Code != http.StatusOK {
		t.Fatalf("expected 200 saving integrations, got %d: %s", recInt.Code, recInt.Body.String())
	}
	rawResp := recInt.Body.String()
	if strings.Contains(rawResp, "tmdb-secret-123456") || strings.Contains(rawResp, "secretcookie") {
		t.Fatalf("integrations endpoint leaked raw secret: %s", rawResp)
	}
	if s.tmdbAPIKey() != "tmdb-secret-123456" {
		t.Fatalf("expected stored TMDB API key, got %q", s.tmdbAPIKey())
	}
}
