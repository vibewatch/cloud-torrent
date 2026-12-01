package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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

func TestCustomIndexerCrossOriginRedirectCookieStripAndCacheInvalidation(t *testing.T) {
	// 1. Validate mirror hostname rejects ports, IP literals, and localhost.
	for _, bad := range []string{"mirror.example.org:8443", "127.0.0.1", "localhost", "[::1]"} {
		if _, err := validateMirrorHostname(bad); err == nil {
			t.Fatalf("expected validateMirrorHostname(%q) to fail", bad)
		}
	}
	if got, err := validateMirrorHostname("https://Mirror.Example.org/"); err != nil || got != "mirror.example.org" {
		t.Fatalf("unexpected validateMirrorHostname result: %q, %v", got, err)
	}

	// 2. Verify cross-origin redirect strips Cookie header while serving feed results,
	// and updating Cookie via /api/integrations immediately invalidates cached 403 failure.
	var redirectSeenCookie string
	targetTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectSeenCookie = r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><item><title>Arrival 2016 1080p</title><link>magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567</link></item></channel></rss>`))
	}))
	defer targetTS.Close()

	requireValidCookie := true
	originTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requireValidCookie && r.Header.Get("Cookie") != "uid=valid" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		// Redirect to a different host (localhost vs 127.0.0.1) to simulate cross-origin CDN redirect.
		crossOriginURL := strings.Replace(targetTS.URL, "127.0.0.1", "localhost", 1) + "/feed.xml"
		http.Redirect(w, r, crossOriginURL, http.StatusFound)
	}))
	defer originTS.Close()

	s := testServer(t)
	s.remote = targetTS.Client()

	badCookie := "uid=expired"
	saveBody, _ := json.Marshal(integrationsUpdateRequest{
		UpsertCustomIndexer: &customIndexerUpsert{
			Name:    "Private Tracker",
			Kind:    "rss",
			URL:     originTS.URL + "/rss?q={q}",
			Cookie:  &badCookie,
			Enabled: true,
		},
	})
	recSave := httptest.NewRecorder()
	s.serveIntegrations(recSave, httptest.NewRequest(http.MethodPost, "/api/integrations", bytes.NewReader(saveBody)))
	if recSave.Code != http.StatusOK {
		t.Fatalf("save custom indexer failed: %d", recSave.Code)
	}
	var saved integrationsResponse
	_ = json.Unmarshal(recSave.Body.Bytes(), &saved)
	customID := saved.CustomIndexers[0].ID

	// First search fails with 403 (cached if not invalidated later).
	recSearch1 := request(s, http.MethodGet, "/api/search?q=Arrival&provider="+customID, "")
	if recSearch1.Code != http.StatusBadGateway {
		t.Fatalf("expected initial 502 with expired cookie, got %d: %s", recSearch1.Code, recSearch1.Body.String())
	}

	// Update cookie via /api/integrations -> must invalidate search cache immediately!
	goodCookie := "uid=valid"
	updateBody, _ := json.Marshal(integrationsUpdateRequest{
		UpsertCustomIndexer: &customIndexerUpsert{
			ID:      customID,
			Name:    "Private Tracker",
			Kind:    "rss",
			URL:     originTS.URL + "/rss?q={q}",
			Cookie:  &goodCookie,
			Enabled: true,
		},
	})
	recUpdate := httptest.NewRecorder()
	s.serveIntegrations(recUpdate, httptest.NewRequest(http.MethodPost, "/api/integrations", bytes.NewReader(updateBody)))
	if recUpdate.Code != http.StatusOK {
		t.Fatalf("update custom indexer failed: %d", recUpdate.Code)
	}

	recSearch2 := request(s, http.MethodGet, "/api/search?q=Arrival&provider="+customID, "")
	if recSearch2.Code != http.StatusOK {
		t.Fatalf("expected immediate 200 after cookie update & cache invalidation, got %d: %s", recSearch2.Code, recSearch2.Body.String())
	}
	if redirectSeenCookie != "" {
		t.Fatalf("expected cross-origin redirect to strip Cookie header, got %q", redirectSeenCookie)
	}
}

func TestPlaylistM3UHostSanitizationHeadAndSeriesAutoSidecarIMDb(t *testing.T) {
	s := testServer(t)
	s.ConfigPath = filepath.Join(t.TempDir(), "config", "cloud-torrent.json")
	var err error
	if s.mediaLibrary, err = newMediaLibraryManager(s); err != nil {
		t.Fatalf("newMediaLibraryManager: %v", err)
	}

	dlDir := s.engine.Config().DownloadDirectory
	videoRel := "Severance.S02E01.1080p.mkv"
	if err := os.WriteFile(filepath.Join(dlDir, videoRel), bytes.Repeat([]byte("V"), 4096), 0o600); err != nil {
		t.Fatalf("write video: %v", err)
	}

	item := mediaLibraryItem{
		ID:                "item-severance-201",
		Path:              videoRel,
		FileName:          videoRel,
		DownloadDirectory: dlDir,
		Decision:          "kept",
		ContentState:      "ready",
		DeleteState:       "active",
		LibraryCategory:   "series",
		LibraryTitle:      "Severance",
		Catalog: movieRelease{
			ID:      "tt11280740:2:1",
			Kind:    "series",
			Name:    "Severance",
			Season:  2,
			Episode: 1,
		},
	}
	s.mediaLibrary.mu.Lock()
	s.mediaLibrary.items[item.ID] = item
	s.mediaLibrary.mu.Unlock()

	// 1. Multi-hop proxy headers pick first valid host/proto, while path/header injection falls back safely.
	reqGood := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3000/api/media-library/"+item.ID+"/playlist.m3u", nil)
	reqGood.Header.Set("X-Forwarded-Proto", "https, http")
	reqGood.Header.Set("X-Forwarded-Host", "cinema.example.com:8443, 10.0.0.5")
	recGood := httptest.NewRecorder()
	s.serveMediaPlaylistM3U(recGood, reqGood, item)
	if !strings.Contains(recGood.Body.String(), "https://cinema.example.com:8443/api/media-library/"+item.ID+"/content") {
		t.Fatalf("expected multi-hop X-Forwarded-Host/Proto resolution, got:\n%s", recGood.Body.String())
	}

	reqInject := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3000/api/media-library/"+item.ID+"/playlist.m3u", nil)
	reqInject.Header.Set("X-Forwarded-Host", "evil.example.com/../../pwn")
	recInject := httptest.NewRecorder()
	s.serveMediaPlaylistM3U(recInject, reqInject, item)
	if strings.Contains(recInject.Body.String(), "evil.example.com") || !strings.Contains(recInject.Body.String(), "http://127.0.0.1:3000/api/media-library/") {
		t.Fatalf("expected invalid X-Forwarded-Host to fall back to r.Host, got:\n%s", recInject.Body.String())
	}

	// 2. HEAD returns Content-Length with empty body.
	reqHead := httptest.NewRequest(http.MethodHead, "http://127.0.0.1:3000/api/media-library/"+item.ID+"/playlist.m3u", nil)
	recHead := httptest.NewRecorder()
	s.serveMediaPlaylistM3U(recHead, reqHead, item)
	if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 || recHead.Header().Get("Content-Length") == "" || recHead.Header().Get("Content-Length") == "0" {
		t.Fatalf("expected HEAD playlist.m3u to omit body and set non-zero Content-Length, code=%d len=%d cl=%q", recHead.Code, recHead.Body.Len(), recHead.Header().Get("Content-Length"))
	}

	// 3. Watch-history clamps out-of-range AudioTrack and hides items in "deleting" state.
	badAudio := -5
	whBody, _ := json.Marshal(watchHistoryItem{
		ItemID:     item.ID,
		Title:      "Severance S02E01",
		Position:   120,
		Duration:   3000,
		AudioTrack: &badAudio,
	})
	recWH := httptest.NewRecorder()
	s.serveWatchHistory(recWH, httptest.NewRequest(http.MethodPost, "/api/watch-history", bytes.NewReader(whBody)))
	if recWH.Code != http.StatusOK {
		t.Fatalf("save watch history failed: %d", recWH.Code)
	}
	listed := s.listWatchHistory()
	if len(listed) != 1 || listed[0].AudioTrack != nil {
		t.Fatalf("expected negative audioTrack to be sanitized to nil, got: %+v", listed)
	}
	s.mediaLibrary.mu.Lock()
	deletingCopy := item
	deletingCopy.DeleteState = "deleting"
	s.mediaLibrary.items[item.ID] = deletingCopy
	s.mediaLibrary.mu.Unlock()
	if got := s.listWatchHistory(); len(got) != 0 {
		t.Fatalf("expected deleting item to be hidden from watch history, got: %+v", got)
	}

	// 4. tryAutoSaveChineseSidecar strips :season:episode from TV Series Catalog.ID so OpenSubtitles receives base IMDb id.
	var seenIMDbPaths []string
	var seenMu sync.Mutex
	osTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "imdbid-") {
			seenMu.Lock()
			seenIMDbPaths = append(seenIMDbPaths, r.URL.Path)
			seenMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"IDSubtitleFile":"991","SubFileName":"Severance.S02E01.zh.srt","SubLanguageID":"chi","SubFormat":"srt","SubDownloadLink":"https://dl.opensubtitles.org/dl/991.srt"}]`))
			return
		}
		if r.URL.Path == "/dl/991.srt" {
			_, _ = w.Write([]byte("1\n00:00:01,000 --> 00:00:03,000\n你好，马克\n"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer osTS.Close()

	osParsed, _ := url.Parse(osTS.URL)
	origRemote := s.remote
	s.remote = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			clone := req.Clone(req.Context())
			clone.URL.Scheme = osParsed.Scheme
			clone.URL.Host = osParsed.Host
			return osTS.Client().Transport.RoundTrip(clone)
		}),
	}
	defer func() {
		s.remote = origRemote
	}()

	s.tryAutoSaveChineseSidecar(context.Background(), item)
	seenMu.Lock()
	pathsSnapshot := append([]string(nil), seenIMDbPaths...)
	seenMu.Unlock()
	if !slices.ContainsFunc(pathsSnapshot, func(p string) bool { return strings.Contains(p, "imdbid-11280740") }) {
		t.Fatalf("expected OpenSubtitles query to include series base imdbid-11280740, got paths %v", pathsSnapshot)
	}
	sidecarBytes, err := os.ReadFile(filepath.Join(dlDir, "Severance.S02E01.1080p.zh-CN.srt"))
	if err != nil || !strings.Contains(string(sidecarBytes), "你好，马克") {
		t.Fatalf("expected Chinese sidecar SRT to be saved on disk, err=%v content=%q", err, string(sidecarBytes))
	}
}


