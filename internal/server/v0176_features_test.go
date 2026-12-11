package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNetworkStatusAndRefreshAPI(t *testing.T) {
	s := testServer(t)

	w := request(s, http.MethodGet, "/api/network/status", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/network/status returned %d: %s", w.Code, w.Body.String())
	}
	var resp networkStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode network status: %v", err)
	}
	if resp.GeneratedAt == "" {
		t.Fatalf("expected non-empty generatedAt")
	}

	// State endpoint should also expose P2P and RateLimit snapshots.
	sw := request(s, http.MethodGet, "/api/state", "")
	if sw.Code != http.StatusOK {
		t.Fatalf("GET /api/state returned %d", sw.Code)
	}
	var stateObj map[string]any
	if err := json.Unmarshal(sw.Body.Bytes(), &stateObj); err != nil {
		t.Fatalf("decode /api/state: %v", err)
	}
	if _, ok := stateObj["P2P"]; !ok {
		t.Fatalf("expected P2P field in /api/state")
	}
	if _, ok := stateObj["RateLimit"]; !ok {
		t.Fatalf("expected RateLimit field in /api/state")
	}

	// Refresh respects 10s cooldown: second immediate call returns started=false.
	r1 := request(s, http.MethodPost, "/api/network/refresh", "")
	if r1.Code != http.StatusOK {
		t.Fatalf("POST /api/network/refresh returned %d", r1.Code)
	}
	r2 := request(s, http.MethodPost, "/api/network/refresh", "")
	if r2.Code != http.StatusOK {
		t.Fatalf("second POST /api/network/refresh returned %d", r2.Code)
	}
	var r2Body struct {
		Started bool `json:"started"`
	}
	if err := json.Unmarshal(r2.Body.Bytes(), &r2Body); err != nil {
		t.Fatalf("decode refresh response: %v", err)
	}
	if r2Body.Started {
		t.Fatalf("expected second immediate refresh to be rate-limited (started=false)")
	}
}

func TestScheduledRateLimitsWindowAndEngineApplication(t *testing.T) {
	// Overnight wrap: 23:00 -> 07:00 on Fridays (5) only.
	sched := rateScheduleSettings{
		Enabled:           true,
		StartTime:         "23:00",
		EndTime:           "07:00",
		DaysOfWeek:        []int{5}, // Friday
		DownloadRateLimit: 2 << 20,
		UploadRateLimit:   512 << 10,
	}
	// Friday 23:30 -> active
	friLate := time.Date(2026, 4, 3, 23, 30, 0, 0, time.Local) // 2026-04-03 is Friday
	if !isRateScheduleActive(sched, friLate) {
		t.Fatalf("expected Friday 23:30 to be active in 23:00-07:00 Friday window")
	}
	// Saturday 03:00 -> active (anchored to Friday's overnight window)
	satEarly := time.Date(2026, 4, 4, 3, 0, 0, 0, time.Local)
	if !isRateScheduleActive(sched, satEarly) {
		t.Fatalf("expected Saturday 03:00 to be active in Friday overnight window")
	}
	// Saturday 07:00 -> inactive (end exclusive)
	satEnd := time.Date(2026, 4, 4, 7, 0, 0, 0, time.Local)
	if isRateScheduleActive(sched, satEnd) {
		t.Fatalf("expected Saturday 07:00 to be inactive")
	}
	// Thursday 23:30 -> inactive (wrong day)
	thuLate := time.Date(2026, 4, 2, 23, 30, 0, 0, time.Local)
	if isRateScheduleActive(sched, thuLate) {
		t.Fatalf("expected Thursday 23:30 to be inactive")
	}

	// Live API test: schedule spanning 00:00-23:59 should immediately apply to engine without mutating base Config.
	s := testServer(t)
	body := `{"rateSchedule":{"enabled":true,"startTime":"00:00","endTime":"23:59","downloadRateLimit":1500000,"uploadRateLimit":300000}}`
	w := request(s, http.MethodPost, "/api/integrations", body)
	if w.Code != http.StatusOK {
		t.Fatalf("save rateSchedule failed (%d): %s", w.Code, w.Body.String())
	}
	dl, ul := s.engine.EffectiveRateLimits()
	if dl != 1500000 || ul != 300000 {
		t.Fatalf("expected effective limits 1500000/300000, got %d/%d", dl, ul)
	}
	if base := s.engine.Config().DownloadRateLimit; base == 1500000 {
		t.Fatalf("scheduled rate limit must not overwrite base engine.Config().DownloadRateLimit")
	}
}

func TestNotificationsMaskingHMACAndDelivery(t *testing.T) {
	s := testServer(t)

	// Reject embedded credentials in webhook URL.
	bad := request(s, http.MethodPost, "/api/integrations", `{"notifications":{"enabled":true,"webhookUrl":"https://user:pass@example.com/hook"}}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for webhook URL with embedded creds, got %d", bad.Code)
	}

	var mu sync.Mutex
	seenHosts := make(map[string]string)
	var gotWebhookSig string
	var gotWebhookBody []byte
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		seenHosts[r.URL.Host] = string(raw)
		if r.URL.Host == "hooks.example.com" {
			gotWebhookSig = r.Header.Get("X-CloudTorrent-Signature")
			gotWebhookBody = raw
		}
		mu.Unlock()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
		}, nil
	})}

	savePayload := `{
		"notifications": {
			"enabled": true,
			"webhookUrl": "https://hooks.example.com/ct",
			"webhookSecret": "top-secret-hmac",
			"telegramBotToken": "123456:ABCDEF",
			"telegramChatId": "998877",
			"barkUrl": "https://api.day.app/mybarkkey",
			"feishuWebhookUrl": "https://open.feishu.cn/open-apis/bot/v2/hook/abc",
			"wecomWebhookUrl": "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=xyz",
			"lowDiskThresholdGb": 15
		}
	}`
	w := request(s, http.MethodPost, "/api/integrations", savePayload)
	if w.Code != http.StatusOK {
		t.Fatalf("save notifications returned %d: %s", w.Code, w.Body.String())
	}
	// Secrets must be masked in GET /api/integrations.
	bodyText := w.Body.String()
	for _, secret := range []string{"top-secret-hmac", "123456:ABCDEF", "mybarkkey", "hooks.example.com/ct"} {
		if strings.Contains(bodyText, secret) {
			t.Fatalf("secret %q leaked in /api/integrations response: %s", secret, bodyText)
		}
	}

	// Test delivery across all 5 channels + verify HMAC-SHA256 signature.
	tw := request(s, http.MethodPost, "/api/integrations/notifications/test", "")
	if tw.Code != http.StatusOK {
		t.Fatalf("test notifications returned %d: %s", tw.Code, tw.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	for _, host := range []string{"hooks.example.com", "api.telegram.org", "api.day.app", "open.feishu.cn", "qyapi.weixin.qq.com"} {
		if _, ok := seenHosts[host]; !ok {
			t.Fatalf("expected notification request to %s, got hosts=%v", host, seenHosts)
		}
	}
	mac := hmac.New(sha256.New, []byte("top-secret-hmac"))
	mac.Write(gotWebhookBody)
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if gotWebhookSig != wantSig {
		t.Fatalf("webhook HMAC signature mismatch: got %q want %q", gotWebhookSig, wantSig)
	}
}

func TestRSSSubscriptionsCRUDFilterAndDedup(t *testing.T) {
	s := testServer(t)

	rssXML := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <title>Test Feed</title>
    <item>
      <title>Great.Movie.2026.1080p.WEB-DL.CHS.mkv</title>
      <enclosure url="magnet:?xt=urn:btih:1111111111111111111111111111111111111111&amp;dn=Great.Movie.2026" length="2147483648" type="application/x-bittorrent" />
    </item>
    <item>
      <title>Great.Movie.2026.720p.CAM.mkv</title>
      <enclosure url="magnet:?xt=urn:btih:2222222222222222222222222222222222222222&amp;dn=Cam" length="800000000" type="application/x-bittorrent" />
    </item>
  </channel>
</rss>`

	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "feeds.example.org" {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/rss+xml"}},
				Body:       io.NopCloser(strings.NewReader(rssXML)),
			}, nil
		}
		t.Fatalf("unexpected RSS host: %s", r.URL.Host)
		return nil, nil
	})}

	createBody := `{
		"name": "HD Chinese Movies",
		"kind": "rss",
		"feedUrl": "https://feeds.example.org/movies.xml",
		"includeKeywords": "Great.Movie",
		"excludeKeywords": "CAM",
		"minQuality": "1080p",
		"minSizeMb": 1024,
		"preferChineseSub": true,
		"intervalMinutes": 30
	}`
	cw := request(s, http.MethodPost, "/api/subscriptions", createBody)
	if cw.Code != http.StatusOK {
		t.Fatalf("POST /api/subscriptions returned %d: %s", cw.Code, cw.Body.String())
	}
	var created subscriptionRule
	if err := json.Unmarshal(cw.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatalf("invalid created subscription: %v %+v", err, created)
	}

	// First run grabs exactly the 1080p CHS match (excluding 720p CAM).
	rw1 := request(s, http.MethodPost, "/api/subscriptions/run", `{"id":"`+created.ID+`"}`)
	if rw1.Code != http.StatusOK {
		t.Fatalf("POST /api/subscriptions/run returned %d: %s", rw1.Code, rw1.Body.String())
	}
	var run1 struct {
		Checked int                      `json:"checked"`
		Matched int                      `json:"matched"`
		Added   int                      `json:"added"`
		Results []subscriptionRunOutcome `json:"results"`
	}
	if err := json.Unmarshal(rw1.Body.Bytes(), &run1); err != nil {
		t.Fatalf("decode run1: %v", err)
	}
	if run1.Checked != 1 || run1.Matched != 1 || run1.Added != 1 || len(run1.Results) != 1 || run1.Results[0].Matched != 1 {
		t.Fatalf("expected checked=1 matched=1 added=1, got %+v", run1)
	}

	// Second run deduplicates and adds 0.
	rw2 := request(s, http.MethodPost, "/api/subscriptions/run", `{"id":"`+created.ID+`"}`)
	var run2 struct {
		Added int `json:"added"`
	}
	_ = json.Unmarshal(rw2.Body.Bytes(), &run2)
	if run2.Added != 0 {
		t.Fatalf("expected 0 grabs on duplicate RSS run, got %d", run2.Added)
	}

	// Verify url alias, array keywords, and autoDownload=false (matches without enqueuing).
	notifyOnlyBody := `{
		"name": "Notify Only RSS",
		"kind": "rss",
		"url": "https://feeds.example.org/movies.xml",
		"includeKeywords": ["Great.Movie", "1080p"],
		"excludeKeywords": ["CAM"],
		"autoDownload": false,
		"intervalMinutes": 30
	}`
	nw := request(s, http.MethodPost, "/api/subscriptions", notifyOnlyBody)
	if nw.Code != http.StatusOK {
		t.Fatalf("POST notify-only subscription returned %d: %s", nw.Code, nw.Body.String())
	}
	var notifyRule subscriptionRule
	if err := json.Unmarshal(nw.Body.Bytes(), &notifyRule); err != nil {
		t.Fatalf("decode notifyRule: %v", err)
	}
	if notifyRule.FeedURL != "https://feeds.example.org/movies.xml" || notifyRule.IncludeKeywords != "Great.Movie, 1080p" || notifyRule.autoDownloadEnabled() {
		t.Fatalf("unexpected notifyRule: %+v", notifyRule)
	}
	nrw := request(s, http.MethodPost, "/api/subscriptions/run", `{"id":"`+notifyRule.ID+`"}`)
	if nrw.Code != http.StatusOK {
		t.Fatalf("run notifyRule returned %d: %s", nrw.Code, nrw.Body.String())
	}
	var notifyRun struct {
		Checked int `json:"checked"`
		Matched int `json:"matched"`
		Added   int `json:"added"`
	}
	if err := json.Unmarshal(nrw.Body.Bytes(), &notifyRun); err != nil {
		t.Fatalf("decode notifyRun: %v", err)
	}
	if notifyRun.Checked != 1 || notifyRun.Matched != 1 || notifyRun.Added != 0 {
		t.Fatalf("expected autoDownload=false to match without adding, got %+v", notifyRun)
	}

	// Verify search rule protocol persistence and validation.
	sw := request(s, http.MethodPost, "/api/subscriptions", `{"name":"P2P Query","kind":"search","query":"Interstellar","protocol":"p2p"}`)
	if sw.Code != http.StatusOK {
		t.Fatalf("POST search subscription returned %d: %s", sw.Code, sw.Body.String())
	}
	var searchRule subscriptionRule
	if err := json.Unmarshal(sw.Body.Bytes(), &searchRule); err != nil || searchRule.Protocol != "p2p" {
		t.Fatalf("expected protocol=p2p, got %+v (err=%v)", searchRule, err)
	}
	badProto := request(s, http.MethodPost, "/api/subscriptions", `{"name":"Bad Proto","kind":"search","query":"Interstellar","protocol":"ftp"}`)
	if badProto.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid protocol, got %d", badProto.Code)
	}

	// Delete rule cleanly.
	dw := request(s, http.MethodDelete, "/api/subscriptions?id="+created.ID, "")
	if dw.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/subscriptions returned %d", dw.Code)
	}
}

func TestChineseSubtitleProvidersShooterAndASSRT(t *testing.T) {
	s := testServer(t)

	// Verify Shooter 4x4KB MD5 file hash format (4 hex MD5s separated by ';').
	sampleData := bytes.Repeat([]byte("cloud-torrent-video-frame-"), 2000)
	h, err := computeShooterHash(bytes.NewReader(sampleData), int64(len(sampleData)))
	if err != nil {
		t.Fatalf("computeShooterHash failed: %v", err)
	}
	parts := strings.Split(h, ";")
	if len(parts) != 4 || len(parts[0]) != 32 {
		t.Fatalf("unexpected shooter hash format: %q", h)
	}

	// Write a sample video file so /api/subtitles/search computes both OpenSubtitles + Shooter hashes.
	videoRel := "CNTest.2026.mkv"
	if err := os.WriteFile(filepath.Join(s.engine.Config().DownloadDirectory, videoRel), sampleData, 0640); err != nil {
		t.Fatalf("write sample video: %v", err)
	}

	// Configure ASSRT API token via /api/integrations.
	if w := request(s, http.MethodPost, "/api/integrations", `{"assrtApiToken":"assrt-test-token"}`); w.Code != http.StatusOK {
		t.Fatalf("save assrtApiToken failed: %d %s", w.Code, w.Body.String())
	}

	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "www.shooter.cn":
			return searchHTTPResponse(`[{"Desc":"Shooter 匹配中字","Delay":0,"Files":[{"Ext":"srt","Link":"https://file.shooter.cn/sub/999.srt"}]}]`), nil
		case "file.shooter.cn":
			return searchHTTPResponse("1\n00:00:01,000 --> 00:00:03,000\n射手网中文字幕\n"), nil
		case "api.assrt.net":
			if strings.Contains(r.URL.Path, "/detail") {
				return searchHTTPResponse(`{"status":0,"sub":{"subs":[{"url":"https://dl.assrt.net/123.srt","filelist":[{"f":"cn.srt","url":"https://dl.assrt.net/123.srt"}]}]}}`), nil
			}
			return searchHTTPResponse(`{"status":0,"sub":{"subs":[{"id":123,"native_name":"伪射手简英双语","subtype":"SRT","vote_score":98,"lang":{"desc":"简英双语"}}]}}`), nil
		case "dl.assrt.net":
			return searchHTTPResponse("1\n00:00:02,000 --> 00:00:04,000\nASSRT 双语字幕\n"), nil
		case "rest.opensubtitles.org":
			return searchHTTPResponse(`[]`), nil
		default:
			t.Fatalf("unexpected host: %s", r.URL.Host)
			return nil, nil
		}
	})}

	sw := request(s, http.MethodGet, "/api/subtitles/search?path="+videoRel, "")
	if sw.Code != http.StatusOK {
		t.Fatalf("subtitle search returned %d: %s", sw.Code, sw.Body.String())
	}
	var sr struct {
		Results []onlineSubtitleResult `json:"results"`
	}
	if err := json.Unmarshal(sw.Body.Bytes(), &sr); err != nil {
		t.Fatalf("decode subtitle search: %v", err)
	}
	var shooterID, assrtID string
	for _, r := range sr.Results {
		if r.Provider == "Shooter" && r.HashMatched {
			shooterID = r.ID
		}
		if r.Provider == "ASSRT" {
			assrtID = r.ID
		}
	}
	if shooterID == "" || assrtID == "" {
		t.Fatalf("expected both Shooter and ASSRT hits, got %+v", sr.Results)
	}

	// Download both as WebVTT.
	dw1 := request(s, http.MethodGet, "/api/subtitles/download?id="+shooterID, "")
	if dw1.Code != http.StatusOK || !strings.Contains(dw1.Body.String(), "射手网中文字幕") {
		t.Fatalf("Shooter subtitle download failed: %d %q", dw1.Code, dw1.Body.String())
	}
	dw2 := request(s, http.MethodGet, "/api/subtitles/download?id="+assrtID, "")
	if dw2.Code != http.StatusOK || !strings.Contains(dw2.Body.String(), "ASSRT 双语字幕") {
		t.Fatalf("ASSRT subtitle download failed: %d %q", dw2.Code, dw2.Body.String())
	}

	// Test /api/integrations/test for ASSRT.
	tw := request(s, http.MethodPost, "/api/integrations/test", `{"provider":"assrt"}`)
	if tw.Code != http.StatusOK {
		t.Fatalf("POST /api/integrations/test assrt returned %d: %s", tw.Code, tw.Body.String())
	}
}

func TestWatchHistoryFavoriteDismissAndPartialPreservation(t *testing.T) {
	s := testServer(t)

	// 1. Save initial progress.
	w1 := request(s, http.MethodPost, "/api/watch-history", `{"itemId":"m1","title":"Demo Movie","position":120,"duration":3600}`)
	if w1.Code != http.StatusOK {
		t.Fatalf("save initial watch history failed: %d %s", w1.Code, w1.Body.String())
	}
	// 2. Toggle favorite without sending position/duration — must preserve position=120!
	w2 := request(s, http.MethodPost, "/api/watch-history", `{"itemId":"m1","favorite":true}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("toggle favorite failed: %d %s", w2.Code, w2.Body.String())
	}
	// 3. Dismiss from Continue Watching — must preserve favorite=true and position=120!
	w3 := request(s, http.MethodPost, "/api/watch-history", `{"itemId":"m1","dismissedContinue":true}`)
	if w3.Code != http.StatusOK {
		t.Fatalf("dismiss continue failed: %d %s", w3.Code, w3.Body.String())
	}
	var resp struct {
		Item watchHistoryItem `json:"item"`
	}
	if err := json.Unmarshal(w3.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode watch history item: %v", err)
	}
	if !resp.Item.Favorite || !resp.Item.DismissedContinue || resp.Item.Position != 120 || resp.Item.Duration != 3600 {
		t.Fatalf("partial watch history update lost fields: %+v", resp.Item)
	}

	// Verify AutoImportAllMedia persists cleanly via /api/integrations.
	ai := request(s, http.MethodPost, "/api/integrations", `{"autoImportAllMedia":true}`)
	if ai.Code != http.StatusOK || !strings.Contains(ai.Body.String(), `"autoImportAllMedia":true`) {
		t.Fatalf("save autoImportAllMedia failed: %d %s", ai.Code, ai.Body.String())
	}
}
