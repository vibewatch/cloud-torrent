package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestReleaseQualityParsingDeduplicationAndAntiCamRanking(t *testing.T) {
	remux := enrichMovieTorrent(movieTorrent{
		Name:     "Dune.Part.Three.2026.2160p.UHD.BluRay.REMUX.DV.HDR10+.TrueHD.Atmos.简繁中字-GRP",
		Magnet:   "magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&tr=udp%3A%2F%2Ftr1.example%3A1337",
		Provider: "Knaben",
		Seeders:  18,
		Size:     58_000_000_000,
	})
	if remux.Quality != "2160p" || remux.Type != "REMUX" || remux.HDR != "DV · HDR" || remux.Audio != "Atmos" || remux.Subtitles != "简繁中字" || remux.Cam {
		t.Fatalf("unexpected parsed remux attributes: %+v", remux)
	}

	dupWeb := enrichMovieTorrent(movieTorrent{
		Name:     "Dune.Part.Three.2026.1080p.WEB-DL.H264.DDP5.1",
		Magnet:   "magnet:?xt=urn:btih:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB&tr=udp%3A%2F%2Ftr1.example%3A1337",
		Provider: "YTS",
		Seeders:  80,
	})
	dupWeb2 := enrichMovieTorrent(movieTorrent{
		Name:     "Dune.Part.Three.2026.1080p.WEB-DL.H264.DDP5.1.中字",
		Magnet:   "magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb&tr=udp%3A%2F%2Ftr2.example%3A6969",
		Provider: "TheRARBG",
		Seeders:  110,
	})
	camHighSeeds := enrichMovieTorrent(movieTorrent{
		Name:     "Dune.Part.Three.2026.1080p.HDCAM.KORSUB.x264",
		Magnet:   "magnet:?xt=urn:btih:cccccccccccccccccccccccccccccccccccccccc",
		Provider: "TPB",
		Seeders:  950,
	})
	if !camHighSeeds.Cam || camHighSeeds.Type != "CAM" {
		t.Fatalf("expected HDCAM KORSUB to be flagged Cam: %+v", camHighSeeds)
	}

	ranked := deduplicateAndRankMovieTorrents([]movieTorrent{camHighSeeds, dupWeb, dupWeb2, remux}, 6)
	if len(ranked) != 3 {
		t.Fatalf("expected InfoHash deduplication to leave 3 torrents, got %d: %+v", len(ranked), ranked)
	}
	// CAM must rank AFTER clean WEB-DL and REMUX despite 950 seeders.
	if ranked[len(ranked)-1].Cam != true {
		t.Fatalf("expected CAM release to rank last, got order: %+v", ranked)
	}
	// Merged duplicate must combine trackers from both magnets and keep the richer Chinese-sub metadata.
	var merged movieTorrent
	for _, item := range ranked {
		if strings.Contains(strings.ToLower(item.Magnet), "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb") {
			merged = item
		}
	}
	if merged.Seeders != 110 || merged.Subtitles != "中字" || !strings.Contains(merged.Magnet, "tr1.example") || !strings.Contains(merged.Magnet, "tr2.example") {
		t.Fatalf("expected duplicate InfoHash merge to preserve max seeders, Chinese subs, and union trackers: %+v", merged)
	}
}

func TestMultiSourceDiscoveryAndTVmazeMetadataFallback(t *testing.T) {
	s := testServer(t)
	s.multiSourceCatalog = true
	s.publicMetadataFallback = true
	now := time.Now().UTC()
	recentUnix := now.Add(-3 * time.Hour).Unix()
	recentISO := now.Add(-3 * time.Hour).Format(time.RFC3339)

	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "movies-api.accel.li":
			return searchHTTPResponse(`{"status":"ok","data":{"movies":[]}}`), nil
		case "api.knaben.org":
			return searchHTTPResponse(`{"hits":[]}`), nil
		case "therarbg.com", "therarbg.to":
			if strings.Contains(r.URL.Path, "category:Movies") {
				return searchHTTPResponse(fmt.Sprintf(`{"results":[
					{"pk":"r1","n":"Fresh.SciFi.%d.2160p.WEB-DL.DV.Atmos.CHS","c":"Movies","s":12884901888,"se":75,"le":8,"i":"tt7654321","a":%d,"h":"1234567890abcdef1234567890abcdef12345678"}
				]}`, now.Year(), recentUnix)), nil
			}
			return searchHTTPResponse(fmt.Sprintf(`{"results":[
				{"pk":"t1","n":"Fallback.Show.S01E03.1080p.WEB-DL.H265","c":"TV","s":2147483648,"se":54,"le":4,"i":"tt8765432","a":%d,"h":"abcdef1234567890abcdef1234567890abcdef12"}
			]}`, recentUnix)), nil
		case "eztvx.to":
			// Simulate primary EZTV outage to verify mirror failover.
			return &http.Response{StatusCode: http.StatusBadGateway, Body: io.NopCloser(strings.NewReader("bad gateway"))}, nil
		case "eztv.wf":
			return searchHTTPResponse(`{"torrents":[]}`), nil
		case "v3-cinemeta.strem.io":
			if strings.Contains(r.URL.Path, "tt7654321") {
				return searchHTTPResponse(fmt.Sprintf(`{"meta":{"name":"Fresh SciFi","year":"%d","released":%q,"genres":["Sci-Fi"],"description":"TheRARBG discovered movie"}}`, now.Year(), recentISO)), nil
			}
			// Simulate Cinemeta miss on tt8765432 so TVmaze fallback verifies it!
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		case "api.tvmaze.com":
			if r.URL.Path == "/lookup/shows" && r.URL.Query().Get("imdb") == "tt8765432" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Request:    &http.Request{URL: mustParseURL(t, "https://api.tvmaze.com/shows/999")},
					Body: io.NopCloser(strings.NewReader(fmt.Sprintf(
						`{"id":999,"name":"Fallback Show","premiered":"%d-02-10","genres":["Drama","Thriller"],"rating":{"average":8.3},"externals":{"imdb":"tt8765432"},"summary":"<p>Verified via TVmaze fallback.</p>","image":{"original":"https://static.tvmaze.com/uploads/images/original_untouched/1/999.jpg"}}`,
						now.Year(),
					))),
				}, nil
			}
			if r.URL.Path == "/shows/999/episodebynumber" {
				return searchHTTPResponse(fmt.Sprintf(`{"name":"Third Chapter","airdate":%q,"runtime":48}`, now.Format("2006-01-02"))), nil
			}
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		}
	})}

	movies, err := s.loadRecentMovies(context.Background(), now)
	if err != nil {
		t.Fatalf("loadRecentMovies failed: %v", err)
	}
	if len(movies) != 1 || movies[0].ID != "tt7654321" || movies[0].Torrents[0].HDR != "DV" || movies[0].Torrents[0].Subtitles != "中字" {
		t.Fatalf("expected TheRARBG movie discovery with parsed DV + Chinese subtitle metadata, got: %+v", movies)
	}

	series, err := s.loadRecentSeries(context.Background(), now)
	if err != nil {
		t.Fatalf("loadRecentSeries failed: %v", err)
	}
	if len(series) != 1 || series[0].ID != "tt8765432:1:3" || series[0].Name != "Fallback Show" || series[0].EpisodeName != "Third Chapter" {
		t.Fatalf("expected EZTV failover + TheRARBG TV + TVmaze metadata fallback, got: %+v", series)
	}
}

func TestLiveCatalogDownloadsSupplementsPrunesDeadAndInjectsTrackers(t *testing.T) {
	s := testServer(t)
	s.multiSourceCatalog = true
	now := time.Now().UTC()

	// Seed a healthy curated UDP tracker in trackerMetrics so magnet injection appends it.
	curatedTracker := engine.CuratedPublicTrackers[0]
	s.trackerHealthMu.Lock()
	s.trackerMetrics = map[string]trackerHealthRecord{
		curatedTracker: {
			URL:         curatedTracker,
			Reliability: 0.98,
			LatencyMs:   45,
			Samples:     5,
		},
	}
	s.trackerHealthMu.Unlock()

	s.moviesMu.Lock()
	s.movies = []movieRelease{{
		ID:        "tt1122334",
		Kind:      "movie",
		Name:      "Live Supplement Film",
		Year:      now.Year(),
		Published: now.Format(time.RFC3339),
		Torrents: []movieTorrent{
			{
				Name:     "Dead.Release.1080p.WEB-DL",
				Magnet:   "magnet:?xt=urn:btih:0000000000000000000000000000000000000001",
				Provider: "YTS",
				Quality:  "1080p",
				Seeders:  0,
			},
		},
	}}
	s.moviesUpdated = now
	s.moviesMu.Unlock()

	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "therarbg.com", "therarbg.to":
			return searchHTTPResponse(fmt.Sprintf(`{"results":[
				{"pk":"live1","n":"Live.Supplement.Film.%d.2160p.WEB-DL.DV.Atmos.简繁中字","c":"Movies","s":16106127360,"se":64,"le":5,"i":"tt1122334","a":%d,"h":"9999999999999999999999999999999999999999"}
			]}`, now.Year(), now.Unix())), nil
		default:
			return searchHTTPResponse(`{"hits":[],"data":{"movies":[]},"torrents":[]}`), nil
		}
	})}

	req := httptest.NewRequest(http.MethodGet, "/api/catalog/downloads?id=tt1122334&kind=movie", nil)
	rec := httptest.NewRecorder()
	s.serveAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from /api/catalog/downloads, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Downloads []movieTorrent `json:"downloads"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode downloads response: %v", err)
	}
	if len(payload.Downloads) != 1 {
		t.Fatalf("expected dead 0-seeder release pruned once live 64-seeder release found, got %+v", payload.Downloads)
	}
	got := payload.Downloads[0]
	if got.Quality != "2160p" || got.HDR != "DV" || got.Audio != "Atmos" || got.Subtitles != "简繁中字" {
		t.Fatalf("expected live enriched metadata on download option, got %+v", got)
	}
	if !strings.Contains(got.Magnet, url.QueryEscape(curatedTracker)) {
		t.Fatalf("expected healthy UDP tracker %q injected into magnet URI, got %s", curatedTracker, got.Magnet)
	}
}

func TestSidecarSubtitlesGB18030ASSConversionAndOnlineSubtitles(t *testing.T) {
	s := testServer(t)
	if s.media == nil {
		s.media = &mediaManager{available: false}
	} else {
		s.media.available = false
	}
	dlRoot := s.engine.Config().DownloadDirectory
	movieDir := filepath.Join(dlRoot, "Sample.Movie.2026")
	subsDir := filepath.Join(movieDir, "Subs")
	if err := os.MkdirAll(subsDir, 0o755); err != nil {
		t.Fatalf("mkdir subs: %v", err)
	}
	// Create a 128 KB synthetic video file to also exercise OpenSubtitles 64-bit moviehash.
	videoBytes := bytes.Repeat([]byte("CLOUDTORRENTVIDEO"), 8192)
	videoPath := filepath.Join(movieDir, "Sample.Movie.2026.mkv")
	if err := os.WriteFile(videoPath, videoBytes, 0o644); err != nil {
		t.Fatalf("write video: %v", err)
	}
	vf, err := os.Open(videoPath)
	if err != nil {
		t.Fatalf("open video: %v", err)
	}
	hash, ok := computeOpenSubtitlesHash(vf, int64(len(videoBytes)))
	_ = vf.Close()
	if !ok || len(hash) != 16 {
		t.Fatalf("unexpected OpenSubtitles hash (%q, %v)", hash, ok)
	}

	// Write a GB18030-encoded Chinese SRT sidecar in the same folder and a UTF-8 ASS sidecar in Subs/.
	gbkSRT, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("1\r\n00:00:01,200 --> 00:00:04,500\r\n你好，世界！\r\n"))
	if err != nil {
		t.Fatalf("encode GB18030: %v", err)
	}
	if err := os.WriteFile(filepath.Join(movieDir, "Sample.Movie.2026.chs.srt"), gbkSRT, 0o644); err != nil {
		t.Fatalf("write gbk srt: %v", err)
	}
	assContent := "[Script Info]\nTitle: Demo\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:05.00,0:00:08.25,Default,,0,0,0,,{\\pos(192,240)\\b1}雙語字幕\\NSecond Line\n"
	if err := os.WriteFile(filepath.Join(subsDir, "Sample.Movie.2026.cht.ass"), []byte(assContent), 0o644); err != nil {
		t.Fatalf("write ass: %v", err)
	}

	// Verify /api/media/info discovers sidecars (Chinese sorted first) even without ffprobe!
	infoReq := httptest.NewRequest(http.MethodGet, "/api/media/info?path=Sample.Movie.2026/Sample.Movie.2026.mkv", nil)
	infoRec := httptest.NewRecorder()
	s.serveAPI(infoRec, infoReq)
	if infoRec.Code != http.StatusOK {
		t.Fatalf("expected /api/media/info 200, got %d: %s", infoRec.Code, infoRec.Body.String())
	}
	var info mediaInfo
	if err := json.Unmarshal(infoRec.Body.Bytes(), &info); err != nil {
		t.Fatalf("unmarshal mediaInfo: %v", err)
	}
	if len(info.Sidecars) != 2 {
		t.Fatalf("expected 2 discovered sidecar subtitles, got %+v", info.Sidecars)
	}

	// Fetch both sidecars via /api/media/sidecar and verify WebVTT output!
	for _, sc := range info.Sidecars {
		scReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/media/sidecar?path=Sample.Movie.2026/Sample.Movie.2026.mkv&file=%s", url.QueryEscape(sc.ID)), nil)
		scRec := httptest.NewRecorder()
		s.serveAPI(scRec, scReq)
		if scRec.Code != http.StatusOK {
			t.Fatalf("sidecar %s returned %d: %s", sc.ID, scRec.Code, scRec.Body.String())
		}
		body := scRec.Body.String()
		if !strings.HasPrefix(body, "WEBVTT") {
			t.Fatalf("sidecar %s was not converted to WEBVTT: %q", sc.ID, body)
		}
		if sc.Format == "srt" && !strings.Contains(body, "你好，世界！") {
			t.Fatalf("GB18030 SRT was not decoded to UTF-8 Chinese: %q", body)
		}
		if sc.Format == "ass" && (!strings.Contains(body, "<b>雙語字幕</b>\n<b>Second Line</b>") || strings.Contains(body, `\pos`)) {
			t.Fatalf("ASS tags/linebreaks were not converted cleanly: %q", body)
		}
	}

	// Verify /api/subtitles/search + /api/subtitles/download (gzipped SRT -> WebVTT).
	var gzBuf bytes.Buffer
	gzWriter := gzip.NewWriter(&gzBuf)
	_, _ = gzWriter.Write([]byte("1\n00:00:10,000 --> 00:00:12,500\n在线中文字幕测试\n"))
	_ = gzWriter.Close()
	gzippedPayload := gzBuf.Bytes()

	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "rest.opensubtitles.org":
			return searchHTTPResponse(`[
				{"IDSubtitleFile":"901","SubFileName":"Sample.Movie.2026.CHS.srt","SubLanguageID":"chi","LanguageName":"Chinese (simplified)","SubFormat":"srt","SubDownloadsCnt":"420","SubRating":"9.5","MatchedBy":"moviehash","SubDownloadLink":"https://dl.opensubtitles.org/en/download/src-api/file/901.gz"}
			]`), nil
		case "dl.opensubtitles.org":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/x-gzip"}},
				Body:       io.NopCloser(bytes.NewReader(gzippedPayload)),
			}, nil
		case "www.shooter.cn":
			return searchHTTPResponse(""), nil
		default:
			t.Fatalf("unexpected subtitle host: %s", r.URL.Host)
			return nil, nil
		}
	})}

	searchReq := httptest.NewRequest(http.MethodGet, "/api/subtitles/search?path=Sample.Movie.2026/Sample.Movie.2026.mkv", nil)
	searchRec := httptest.NewRecorder()
	s.serveAPI(searchRec, searchReq)
	if searchRec.Code != http.StatusOK {
		t.Fatalf("subtitle search returned %d: %s", searchRec.Code, searchRec.Body.String())
	}
	var searchResp struct {
		Results []onlineSubtitleResult `json:"results"`
	}
	if err := json.Unmarshal(searchRec.Body.Bytes(), &searchResp); err != nil || len(searchResp.Results) == 0 {
		t.Fatalf("expected online subtitle results, got %v / %+v", err, searchResp)
	}
	if !searchResp.Results[0].HashMatched || searchResp.Results[0].ID == "" {
		t.Fatalf("expected hash-matched subtitle with server token, got %+v", searchResp.Results[0])
	}

	dlReq := httptest.NewRequest(http.MethodGet, "/api/subtitles/download?id="+searchResp.Results[0].ID, nil)
	dlRec := httptest.NewRecorder()
	s.serveAPI(dlRec, dlReq)
	if dlRec.Code != http.StatusOK || !strings.Contains(dlRec.Body.String(), "在线中文字幕测试") {
		t.Fatalf("expected unpacked WebVTT from /api/subtitles/download, got %d: %q", dlRec.Code, dlRec.Body.String())
	}
}

func TestWatchlistPersistenceCamExclusionAndQualityUpgrade(t *testing.T) {
	s := testServer(t)
	now := time.Now().UTC()

	// Seed catalog with a CAM release initially: watchlist with ExcludeCam=true must NOT grab it!
	s.moviesMu.Lock()
	s.movies = []movieRelease{{
		ID:        "tt5566778",
		Kind:      "movie",
		Name:      "Watchlist Blockbuster",
		Year:      now.Year(),
		Published: now.Format(time.RFC3339),
		Torrents: []movieTorrent{{
			Name:     "Watchlist.Blockbuster.2026.1080p.HDCAM.x264",
			Magnet:   "magnet:?xt=urn:btih:1111222233334444555566667777888899990000",
			Provider: "TPB",
			Quality:  "1080p",
			Type:     "CAM",
			Cam:      true,
			Seeders:  100,
		}},
	}}
	s.moviesUpdated = now
	s.moviesMu.Unlock()

	postBody := `{"catalogId":"tt5566778","kind":"movie","name":"Watchlist Blockbuster","year":2026,"minQuality":"1080p","preferChineseSub":true,"excludeCam":true,"autoDownload":true}`
	postReq := httptest.NewRequest(http.MethodPost, "/api/watchlist", strings.NewReader(postBody))
	postRec := httptest.NewRecorder()
	s.serveAPI(postRec, postReq)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST /api/watchlist returned %d: %s", postRec.Code, postRec.Body.String())
	}

	// Verify state persisted in config/state/watchlist.json and CAM was skipped.
	statePath := filepath.Join(filepath.Dir(s.ConfigPath), "state", "watchlist.json")
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("expected watchlist state file at %s: %v", statePath, err)
	}
	s.watchlistMu.Lock()
	entry := s.watchlist["movie:tt5566778"]
	s.watchlistMu.Unlock()
	if entry.BestQualityGrab != "" {
		t.Fatalf("expected CAM release to be excluded by watchlist, but grabbed: %+v", entry)
	}

	// Now publish a clean 2160p Chinese-subtitled WEB-DL release and run evaluateWatchlist!
	s.moviesMu.Lock()
	s.movies[0].Torrents = append(s.movies[0].Torrents, enrichMovieTorrent(movieTorrent{
		Name:     "Watchlist.Blockbuster.2026.2160p.WEB-DL.DV.Atmos.简繁中字",
		Magnet:   "magnet:?xt=urn:btih:aaaa22223333444455556666777788889999bbbb",
		Provider: "Knaben",
		Seeders:  88,
	}))
	s.moviesMu.Unlock()

	s.evaluateWatchlist(context.Background())

	s.watchlistMu.Lock()
	upgraded := s.watchlist["movie:tt5566778"]
	s.watchlistMu.Unlock()
	if upgraded.BestQualityGrab != "2160p" || !upgraded.BestHasChsGrab {
		t.Fatalf("expected watchlist to auto-grab 2160p Chinese-sub release, got %+v", upgraded)
	}

	// Also verify TV series episode auto-follow (StartSeason=1, StartEpisode=2 skips S01E01 and grabs S01E02).
	s.moviesMu.Lock()
	s.series = []movieRelease{
		{
			ID:      "tt9988776:1:1",
			Kind:    "series",
			Name:    "Auto Follow Show",
			Year:    now.Year(),
			Season:  1,
			Episode: 1,
			Torrents: []movieTorrent{{
				Name:    "Auto.Follow.Show.S01E01.1080p.WEB-DL",
				Magnet:  "magnet:?xt=urn:btih:cccc111122223333444455556666777788880001",
				Quality: "1080p",
				Seeders: 40,
			}},
		},
		{
			ID:      "tt9988776:1:2",
			Kind:    "series",
			Name:    "Auto Follow Show",
			Year:    now.Year(),
			Season:  1,
			Episode: 2,
			Torrents: []movieTorrent{{
				Name:    "Auto.Follow.Show.S01E02.1080p.WEB-DL",
				Magnet:  "magnet:?xt=urn:btih:cccc111122223333444455556666777788880002",
				Quality: "1080p",
				Seeders: 52,
			}},
		},
	}
	s.seriesUpdated = now
	s.moviesMu.Unlock()

	seriesBody := `{"catalogId":"tt9988776:1:2","kind":"series","name":"Auto Follow Show","minQuality":"1080p","excludeCam":true,"autoDownload":true,"startSeason":1,"startEpisode":2}`
	seriesReq := httptest.NewRequest(http.MethodPost, "/api/watchlist", strings.NewReader(seriesBody))
	seriesRec := httptest.NewRecorder()
	s.serveAPI(seriesRec, seriesReq)
	if seriesRec.Code != http.StatusOK {
		t.Fatalf("POST series /api/watchlist returned %d: %s", seriesRec.Code, seriesRec.Body.String())
	}
	s.watchlistMu.Lock()
	seriesEntry := s.watchlist["series:tt9988776"]
	s.watchlistMu.Unlock()
	if len(seriesEntry.GrabbedEpisodes) != 1 || seriesEntry.GrabbedEpisodes[0] != "S01E02" {
		t.Fatalf("expected series watchlist to skip S01E01 and auto-grab S01E02, got %+v", seriesEntry)
	}

	// Clean up added torrents & verify DELETE /api/watchlist.
	_ = s.engine.DeleteTorrent("aaaa22223333444455556666777788889999bbbb")
	_ = s.engine.DeleteTorrent("cccc111122223333444455556666777788880002")
	delReq := httptest.NewRequest(http.MethodDelete, "/api/watchlist?id=movie:tt5566778", nil)
	delRec := httptest.NewRecorder()
	s.serveAPI(delRec, delReq)
	if delRec.Code != http.StatusNoContent && delRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/watchlist returned %d: %s", delRec.Code, delRec.Body.String())
	}
}

func TestWatchlistRollbackOnSaveFailure(t *testing.T) {
	s := testServer(t)

	// Seed one persisted watchlist item first.
	seedBody := `{"catalogId":"tt1122334","kind":"movie","name":"Rollback Film","year":2026,"minQuality":"1080p","autoDownload":false}`
	seedRec := httptest.NewRecorder()
	s.serveAPI(seedRec, httptest.NewRequest(http.MethodPost, "/api/watchlist", strings.NewReader(seedBody)))
	if seedRec.Code != http.StatusOK {
		t.Fatalf("seed POST /api/watchlist returned %d: %s", seedRec.Code, seedRec.Body.String())
	}

	// Replace watchlist.json with a non-empty directory so atomic rename fails reliably.
	statePath := s.watchlistStatePath()
	if err := os.Remove(statePath); err != nil {
		t.Fatalf("remove watchlist state: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(statePath, "blocker"), 0755); err != nil {
		t.Fatalf("create blocker dir: %v", err)
	}

	// 1. New POST must fail and roll back insertion.
	newBody := `{"catalogId":"tt9988775","kind":"movie","name":"Should Roll Back","year":2026,"minQuality":"2160p","autoDownload":false}`
	newRec := httptest.NewRecorder()
	s.serveAPI(newRec, httptest.NewRequest(http.MethodPost, "/api/watchlist", strings.NewReader(newBody)))
	if newRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on unwritable watchlist POST, got %d: %s", newRec.Code, newRec.Body.String())
	}
	s.watchlistMu.Lock()
	_, inserted := s.watchlist["movie:tt9988775"]
	s.watchlistMu.Unlock()
	if inserted {
		t.Fatalf("expected failed POST to roll back new watchlist entry")
	}

	// 2. Update POST must fail and restore prior item fields.
	updBody := `{"catalogId":"tt1122334","kind":"movie","name":"Rollback Film","year":2026,"minQuality":"2160p","autoDownload":false}`
	updRec := httptest.NewRecorder()
	s.serveAPI(updRec, httptest.NewRequest(http.MethodPost, "/api/watchlist", strings.NewReader(updBody)))
	if updRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on unwritable watchlist update POST, got %d: %s", updRec.Code, updRec.Body.String())
	}
	s.watchlistMu.Lock()
	existing, ok := s.watchlist["movie:tt1122334"]
	s.watchlistMu.Unlock()
	if !ok || existing.MinQuality != "1080p" {
		t.Fatalf("expected failed update POST to preserve MinQuality=1080p, got ok=%v entry=%+v", ok, existing)
	}

	// 3. DELETE must fail and restore deleted entry.
	delRec := httptest.NewRecorder()
	s.serveAPI(delRec, httptest.NewRequest(http.MethodDelete, "/api/watchlist?id=movie:tt1122334", nil))
	if delRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on unwritable watchlist DELETE, got %d: %s", delRec.Code, delRec.Body.String())
	}
	s.watchlistMu.Lock()
	restored, stillPresent := s.watchlist["movie:tt1122334"]
	s.watchlistMu.Unlock()
	if !stillPresent || restored.Name != "Rollback Film" {
		t.Fatalf("expected failed DELETE to restore watchlist entry, got present=%v entry=%+v", stillPresent, restored)
	}
}

func TestWatchlistSupportsDoubanSeriesAndAnyQuality(t *testing.T) {
	s := testServer(t)
	now := time.Now().UTC()

	// Seed IMDb series in catalog with Chinese metadata matching Douban series db36449295.
	s.moviesMu.Lock()
	s.series = []movieRelease{{
		ID:      "tt32500958:1:1",
		Kind:    "series",
		Name:    "The Heir",
		Year:    now.Year(),
		Season:  1,
		Episode: 1,
		Torrents: []movieTorrent{{
			Name:    "The.Heir.S01E01.720p.WEB-DL",
			Magnet:  "magnet:?xt=urn:btih:dddd111122223333444455556666777788880001",
			Quality: "720p",
			Seeders: 25,
		}},
	}}
	s.seriesUpdated = now
	s.moviesMu.Unlock()

	s.chineseMetadataMu.Lock()
	s.chineseMetadata = &chineseMetadataCache{
		entries: map[string]chineseMetadataEntry{
			"tt32500958": {Metadata: localizedMetadata{Name: "兰香如故"}},
		},
	}
	s.chineseMetadataMu.Unlock()

	// POST Douban series ID with minQuality="any" must succeed and cross-provider evaluate against tt32500958.
	body := `{"catalogId":"db36449295:1:1","kind":"series","name":"兰香如故","year":2026,"minQuality":"any","excludeCam":true,"autoDownload":true,"startSeason":1,"startEpisode":1}`
	rec := httptest.NewRecorder()
	s.serveAPI(rec, httptest.NewRequest(http.MethodPost, "/api/watchlist", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST Douban series /api/watchlist returned %d: %s", rec.Code, rec.Body.String())
	}

	s.watchlistMu.Lock()
	entry, ok := s.watchlist["series:db36449295"]
	s.watchlistMu.Unlock()
	if !ok {
		t.Fatalf("expected watchlist entry keyed as series:db36449295")
	}
	if entry.MinQuality != "any" {
		t.Fatalf("expected MinQuality=any, got %q", entry.MinQuality)
	}
	if len(entry.GrabbedEpisodes) != 1 || entry.GrabbedEpisodes[0] != "S01E01" {
		t.Fatalf("expected cross-provider watchlist evaluation to grab S01E01, got %+v", entry)
	}
	_ = s.engine.DeleteTorrent("dddd111122223333444455556666777788880001")
}


func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse url %s: %v", raw, err)
	}
	return parsed
}
