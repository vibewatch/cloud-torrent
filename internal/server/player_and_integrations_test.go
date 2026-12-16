package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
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

	// 6. 10-bit SDR HEVC (yuv420p10le with no HDR metadata, common in x265 10Bit Blu-Ray encodes)
	// must NOT invoke HDR zscale/tonemap (which fails in libzimg with "no path between colorspaces"
	// when color tags are unspecified and distorts SDR color).
	sdr10Info := mediaInfo{
		Duration: 5895,
		Streams: []mediaStream{
			{Index: 0, Type: "video", Codec: "hevc", Width: 1920, Height: 804, PixelFormat: "yuv420p10le"},
			{Index: 1, Type: "audio", Codec: "eac3", Channels: 6},
		},
	}
	sdr10Transcode, err := mediaArgs("http://127.0.0.1:9999/src", "/tmp/job9", sdr10Info, mediaOptions{
		Mode:    "transcode",
		tonemap: true,
	})
	if err != nil {
		t.Fatalf("unexpected error for 10-bit SDR transcode: %v", err)
	}
	sdr10Joined := strings.Join(sdr10Transcode, " ")
	if strings.Contains(sdr10Joined, "zscale=") || strings.Contains(sdr10Joined, "tonemap=") {
		t.Fatalf("10-bit SDR transcode must not use HDR zscale/tonemap, got: %s", sdr10Joined)
	}
	if !strings.Contains(sdr10Joined, "format=yuv420p") {
		t.Fatalf("expected 10-bit SDR transcode to down-convert to yuv420p, got: %s", sdr10Joined)
	}

	// 7. True HDR10 stream with partial/missing color tags supplies explicit zscale input hints
	// (pin=bt2020:min=bt2020nc:tin=smpte2084) so libzimg never errors on unspecified colorspace.
	hdrPartialJoined := strings.Join(transcodeArgs, " ")
	for _, want := range []string{"pin=bt2020", "min=bt2020nc", "tin=smpte2084"} {
		if !strings.Contains(hdrPartialJoined, want) {
			t.Fatalf("expected fallback zscale hint %q for HDR stream with missing color tags: %s", want, hdrPartialJoined)
		}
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

	// Verify getIntegrations returns an isolated deep copy safe under concurrent POST /api/integrations mutations.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 40 {
			snap := s.getIntegrations()
			for k, v := range snap.IndexerOverrides {
				_ = k + v.MirrorHost
			}
			for _, c := range snap.CustomIndexers {
				_ = c.Name
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 20 {
			enabled := i%2 == 0
			payload, _ := json.Marshal(integrationsUpdateRequest{
				IndexerOverrides: map[string]builtinIndexerOverride{
					"yts": {Enabled: &enabled, WeightBoost: 1.5},
				},
			})
			rec := httptest.NewRecorder()
			s.serveIntegrations(rec, httptest.NewRequest(http.MethodPost, "/api/integrations", bytes.NewReader(payload)))
			if rec.Code != http.StatusOK {
				t.Errorf("concurrent integrations update failed: %d", rec.Code)
			}
		}
	}()
	wg.Wait()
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

	// 1. Multi-hop proxy headers from a trusted proxy pick first valid host/proto, while path/header injection falls back safely.
	reqGood := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3000/api/media-library/"+item.ID+"/playlist.m3u", nil)
	reqGood.RemoteAddr = "127.0.0.1:43210"
	reqGood.Header.Set("X-Forwarded-Proto", "https, http")
	reqGood.Header.Set("X-Forwarded-Host", "cinema.example.com:8443, 10.0.0.5")
	recGood := httptest.NewRecorder()
	s.serveMediaPlaylistM3U(recGood, reqGood, item)
	if !strings.Contains(recGood.Body.String(), "https://cinema.example.com:8443/api/media-library/"+item.ID+"/content") {
		t.Fatalf("expected multi-hop X-Forwarded-Host/Proto resolution, got:\n%s", recGood.Body.String())
	}

	reqInject := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3000/api/media-library/"+item.ID+"/playlist.m3u", nil)
	reqInject.RemoteAddr = "127.0.0.1:43210"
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

func TestAutoImportCollisionBackoffAndWatchHistoryDeleteCleanup(t *testing.T) {
	s, m := testMediaLibrary(t)
	libraryDir := t.TempDir()
	configureMediaStorage(t, s, libraryDir)
	dlDir := s.engine.Config().DownloadDirectory

	// 1. Deleting a file in Downloads removes matching path-keyed watch history while preserving unrelated entries.
	if err := os.MkdirAll(filepath.Join(dlDir, "StagedFolder"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, "StagedFolder", "Episode1.mkv"), []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []watchHistoryItem{
		{Path: "StagedFolder/Episode1.mkv", Title: "Episode 1", Position: 65, Duration: 1200},
		{Path: "OtherFolder/KeepMe.mkv", Title: "Keep Me", Position: 90, Duration: 1800},
	} {
		payload, _ := json.Marshal(entry)
		rec := httptest.NewRecorder()
		s.serveWatchHistory(rec, httptest.NewRequest(http.MethodPost, "/api/watch-history", bytes.NewReader(payload)))
		if rec.Code != http.StatusOK {
			t.Fatalf("save watch history failed: %d", rec.Code)
		}
	}
	s.opMu.Lock()
	_, delErr := s.deleteDownload("StagedFolder", true)
	s.opMu.Unlock()
	if delErr != nil {
		t.Fatalf("deleteDownload failed: %v", delErr)
	}
	remaining := s.listWatchHistory()
	if len(remaining) != 1 || remaining[0].Path != "OtherFolder/KeepMe.mkv" {
		t.Fatalf("expected deleted folder entry removed and unrelated entry kept, got %+v", remaining)
	}

	// 2. ?suggest=1 returns 404 when item is in "deleting" state.
	writeExistingVideo(t, s, "Deleting.2025.1080p.mp4")
	deletingItem := discoverMedia(t, m)[0]
	m.mu.Lock()
	copyItem := m.items[deletingItem.ID]
	copyItem.DeleteState = "deleting"
	m.items[deletingItem.ID] = copyItem
	m.mu.Unlock()
	if rec := request(s, http.MethodGet, "/api/media-library/"+deletingItem.ID+"/import?suggest=1", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for deleting item suggest=1, got %d", rec.Code)
	}

	// 3. Auto-import destination collision preflight skips outbound OpenSubtitles calls and backs off cleanly.
	var outboundHits atomic.Int32
	origRemote := s.remote
	s.remote = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			outboundHits.Add(1)
			return nil, context.DeadlineExceeded
		}),
	}
	defer func() { s.remote = origRemote }()

	s.integrationsMu.Lock()
	s.integrations.AutoImportCatalog = true
	s.integrations.AutoFetchChineseSubs = true
	s.integrationsLoaded = true
	s.integrationsMu.Unlock()

	if err := os.WriteFile(filepath.Join(dlDir, "Dune.Part.Two.2024.1080p.WEB-DL.x264.mp4"), []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	conflictTarget := filepath.Join(libraryDir, "Movies", "Dune Part Two (2024)", "Dune.Part.Two.2024.1080p.WEB-DL.x264.mp4")
	if err := os.MkdirAll(filepath.Dir(conflictTarget), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conflictTarget, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, it := range discoverMedia(t, m) {
		if strings.Contains(it.FileName, "Dune.Part.Two") {
			m.mu.Lock()
			updated := m.items[it.ID]
			updated.Origin = "catalog"
			updated.ContentState = "ready"
			updated.Catalog = movieRelease{ID: "tt15239678", Name: "Dune Part Two", Kind: "movie", Year: 2024}
			updated.UpdatedAt = time.Now().UTC()
			m.items[it.ID] = updated
			m.mu.Unlock()
		}
	}

	m.autoImportVerifiedCatalogItems(context.Background())
	if outboundHits.Load() != 0 {
		t.Fatalf("expected 0 outbound OpenSubtitles requests when destination collides, got %d", outboundHits.Load())
	}
	m.mu.Lock()
	backoffCount := len(m.autoImportAttempts)
	m.mu.Unlock()
	if backoffCount != 1 {
		t.Fatalf("expected 1 autoImportAttempts backoff entry recorded, got %d", backoffCount)
	}
}

func TestSubtitleCachePruneOpenSubtitlesV1FallbackAndStreamingSidecar(t *testing.T) {
	// 1. Subtitle cache pruning removes startup temps, keeps active fresh temps, and evicts oldest cache files.
	subDir := t.TempDir()
	now := time.Now()
	writeFileWithMtime := func(name string, size int, mtime time.Time) {
		t.Helper()
		p := filepath.Join(subDir, name)
		if err := os.WriteFile(p, bytes.Repeat([]byte("x"), size), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	writeFileWithMtime("warm-leftover.vtt", 64, now)
	writeFileWithMtime("sub-leftover.tmp", 64, now)
	writeFileWithMtime("oldest.vtt", 600, now.Add(-3*time.Hour))
	writeFileWithMtime("middle.vtt", 600, now.Add(-2*time.Hour))
	writeFileWithMtime("newest.vtt", 600, now.Add(-1*time.Hour))

	pruneSubtitleCacheDir(subDir, 1300, true)
	for _, removed := range []string{"warm-leftover.vtt", "sub-leftover.tmp", "oldest.vtt"} {
		if _, err := os.Stat(filepath.Join(subDir, removed)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be pruned, stat err=%v", removed, err)
		}
	}
	for _, kept := range []string{"middle.vtt", "newest.vtt"} {
		if _, err := os.Stat(filepath.Join(subDir, kept)); err != nil {
			t.Fatalf("expected %s to be retained, stat err=%v", kept, err)
		}
	}

	writeFileWithMtime("warm-active.vtt", 64, now)
	writeFileWithMtime("warm-stale.vtt", 64, now.Add(-45*time.Minute))
	pruneSubtitleCacheDir(subDir, 2000, false)
	if _, err := os.Stat(filepath.Join(subDir, "warm-active.vtt")); err != nil {
		t.Fatalf("expected fresh active temp file to remain untouched: %v", err)
	}
	if _, err := os.Stat(filepath.Join(subDir, "warm-stale.vtt")); !os.IsNotExist(err) {
		t.Fatalf("expected stale temp file to be pruned, stat err=%v", err)
	}

	// 2. OpenSubtitles v1 queries moviehash separately from imdb_id so unknown local re-encodes still find Chinese subs.
	s := testServer(t)
	var v1Queries []string
	origRemote := s.remote
	s.remote = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			v1Queries = append(v1Queries, req.URL.RawQuery)
			body := `{"data":[]}`
			if req.URL.Query().Get("moviehash") == "" && req.URL.Query().Get("imdb_id") == "15239678" {
				body = `{"data":[{"attributes":{"language":"zh-cn","download_count":880,"ratings":9.2,"moviehash_match":false,"release":"Dune.Part.Two.2024","files":[{"file_id":424242,"file_name":"Dune.Part.Two.2024.chs.srt"}]}}]}`
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}
	defer func() { s.remote = origRemote }()

	results, err := s.searchOpenSubtitlesV1(context.Background(), "test-key", "deadbeef01234567", "tt15239678", 0, 0, "Dune Part Two")
	if err != nil {
		t.Fatalf("searchOpenSubtitlesV1: %v", err)
	}
	if len(v1Queries) != 2 {
		t.Fatalf("expected 2 separated v1 queries (moviehash then imdb_id), got %d: %v", len(v1Queries), v1Queries)
	}
	if len(results) != 1 || results[0].LangCode != "zh-CN" || results[0].Provider != "OpenSubtitles v1" {
		t.Fatalf("unexpected v1 fallback results: %+v", results)
	}

	// 3. GET /api/media/sidecar with streamMode=1 serves ready sidecars during active HTTP download without starting HLS jobs.
	sStream := testServer(t)
	sStream.setNetworkDialer(loopbackOnlyDialer)
	sentHead := make(chan struct{})
	slowVideoDone := make(chan struct{})
	videoUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/x-matroska")
		w.Header().Set("Content-Length", "1048576")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte("V"), 4096))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-sentHead:
		default:
			close(sentHead)
		}
		<-slowVideoDone
	}))
	defer func() {
		close(slowVideoDone)
		videoUpstream.Close()
	}()

	dlDir := sStream.engine.Config().DownloadDirectory
	if err := os.WriteFile(filepath.Join(dlDir, "stream_movie.zh.srt"), []byte("1\n00:00:00,000 --> 00:00:02,000\n流媒体中文字幕\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id, err := sStream.engine.NewHTTPWithOptions(videoUpstream.URL+"/stream_movie.mkv", engine.HTTPAddOptions{
		Filename:      "stream_movie.mkv",
		Size:          1048576,
		ContentType:   "video/x-matroska",
		MetadataKnown: true,
	})
	if err != nil {
		t.Fatalf("NewHTTPWithOptions: %v", err)
	}
	if err := sStream.engine.StartTorrent(id); err != nil {
		t.Fatalf("StartTorrent: %v", err)
	}
	defer func() { _ = sStream.engine.DeleteTorrent(id) }()

	<-sentHead
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := sStream.engine.StreamFileInfo("stream_movie.mkv"); ok {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	rec := request(sStream, http.MethodGet, "/api/media/sidecar?path=stream_movie.mkv&file=stream_movie.zh.srt&streamMode=1", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "流媒体中文字幕") {
		t.Fatalf("expected 200 WebVTT sidecar during active stream, got %d: %s", rec.Code, rec.Body.String())
	}
	if sStream.media != nil {
		sStream.media.mu.Lock()
		jobs := len(sStream.media.jobs)
		sStream.media.mu.Unlock()
		if jobs != 0 {
			t.Fatalf("sidecar request unexpectedly started %d media transcode jobs", jobs)
		}
	}
}

func TestIntegrationsTestEndpointProvidersAndErrors(t *testing.T) {
	s := testServer(t)
	origRemote := s.remote
	s.remote = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Host {
			case "api.themoviedb.org":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"images":{"secure_base_url":"https://image.tmdb.org/t/p/"}}`)),
				}, nil
			case "www.omdbapi.com":
				if req.URL.Query().Get("apikey") == "bad" {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"Response":"False","Error":"Invalid API key!"}`)),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"Response":"True","Title":"The Matrix"}`)),
				}, nil
			case "api.opensubtitles.com":
				if req.Header.Get("Api-Key") == "denied" {
					return &http.Response{
						StatusCode: http.StatusUnauthorized,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{}`)),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"data":[]}`)),
				}, nil
			default:
				return nil, context.DeadlineExceeded
			}
		}),
	}
	defer func() { s.remote = origRemote }()

	// Method check & malformed body.
	if rec := request(s, http.MethodGet, "/api/integrations/test", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET /api/integrations/test, got %d", rec.Code)
	}
	if rec := request(s, http.MethodPost, "/api/integrations/test", "{bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed JSON, got %d", rec.Code)
	}

	// Missing API keys return 400.
	for _, provider := range []string{"tmdb", "omdb", "opensubtitles"} {
		rec := request(s, http.MethodPost, "/api/integrations/test", `{"provider":"`+provider+`"}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for missing %s key, got %d: %s", provider, rec.Code, rec.Body.String())
		}
	}

	// Valid TMDB, OMDb, and OpenSubtitles keys succeed with 200 JSON.
	for _, tc := range []struct {
		body string
		want string
	}{
		{`{"provider":"tmdb","apiKey":"k1"}`, "TMDB API v3 connected"},
		{`{"provider":"omdb","apiKey":"k2"}`, "The Matrix"},
		{`{"provider":"opensubtitles","apiKey":"k3"}`, "OpenSubtitles REST API v1 connected"},
	} {
		rec := request(s, http.MethodPost, "/api/integrations/test", tc.body)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("body %s -> got %d: %s", tc.body, rec.Code, rec.Body.String())
		}
	}

	// Upstream rejection maps to 502 with error detail.
	if rec := request(s, http.MethodPost, "/api/integrations/test", `{"provider":"omdb","apiKey":"bad"}`); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "Invalid API key!") {
		t.Fatalf("expected 502 Invalid API key! for bad OMDb key, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := request(s, http.MethodPost, "/api/integrations/test", `{"provider":"opensubtitles","apiKey":"denied"}`); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "HTTP 401") {
		t.Fatalf("expected 502 HTTP 401 for denied OpenSubtitles key, got %d: %s", rec.Code, rec.Body.String())
	}
}


func FuzzMediaBinaryAndSubtitleParsers(f *testing.F) {
	f.Add([]byte("1\n00:00:01,000 --> 00:00:03,500\nHello <i>world</i>\n"), 1)
	f.Add([]byte("[Script Info]\nPlayResY: 1080\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:01.00,0:00:04.00,Default,,0,0,0,,{\\pos(960,50)}Top cue\\NLine 2\n"), 2)
	f.Add([]byte{'P', 'G', 0, 0, 1, 0, 0, 0, 0, 0, 0x80, 0, 0}, 0)
	f.Add([]byte{0x00, 0x00, 0x00, 0x18, 'm', 'o', 'o', 'v', 0x00, 0x00, 0x00, 0x10, 't', 'r', 'a', 'k', 0x00, 0x00, 0x00, 0x08, 't', 'k', 'h', 'd'}, 1)

	f.Fuzz(func(t *testing.T, data []byte, targetTrack int) {
		if len(data) > 64<<10 {
			return
		}
		_, _ = reorderMatroskaTracksPayload(data, targetTrack)
		_, _ = reorderMP4MoovPayload(data, targetTrack)
		_, _ = convertSubtitleToWebVTT(data, "srt")
		_, _ = convertSubtitleToWebVTT(data, "ass")
		_ = decodeSubtitlePacketText("mov_text", data)
		_ = decodeSubtitlePacketText("ass", data)
		_ = validPGSPayload(data)
		_ = inferFMP4VideoCodec(data)
	})
}





