package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProviderHealthWeightingDomainBoostAndPersistence(t *testing.T) {
	s := testServer(t)
	s.ConfigPath = filepath.Join(t.TempDir(), "cloud-torrent.json")

	// Record fast, high-yield outcomes for Kiwix Library and repeated failures for APIBay.
	for range 3 {
		s.recordProviderOutcome("kiwix", 120*time.Millisecond, 10, false, nil)
		s.recordProviderOutcome("apibay", 5*time.Second, 0, false, errors.New("connection reset"))
	}
	s.saveProviderHealth()

	stateFile := s.providerHealthStatePath()
	if _, err := os.Stat(stateFile); err != nil {
		t.Fatalf("expected provider health state file at %s: %v", stateFile, err)
	}

	reloaded := testServer(t)
	reloaded.ConfigPath = s.ConfigPath
	reloaded.loadProviderHealth()

	kiwixStatus, kiwixArchiveWeight, kiwixLatency, _ := reloaded.providerStatusAndWeight("kiwix", []int{7000})
	_, kiwixGamesWeight, _, _ := reloaded.providerStatusAndWeight("kiwix", []int{1000})
	if kiwixStatus != "healthy" {
		t.Fatalf("expected kiwix status healthy, got %q", kiwixStatus)
	}
	if kiwixLatency <= 0 {
		t.Fatalf("expected positive latency for kiwix, got %d", kiwixLatency)
	}
	if kiwixArchiveWeight <= kiwixGamesWeight {
		t.Fatalf("expected archive domain boost (%d) > games weight (%d) for kiwix", kiwixArchiveWeight, kiwixGamesWeight)
	}

	apibayStatus, apibayWeight, _, _ := reloaded.providerStatusAndWeight("apibay", []int{2000})
	if apibayStatus != "unavailable" || apibayWeight > 32 {
		t.Fatalf("expected apibay unavailable with capped weight <= 32, got status=%q weight=%d", apibayStatus, apibayWeight)
	}
}

func TestProviderMirrorFailoverPromotesWorkingMirror(t *testing.T) {
	s := testServer(t)
	var primaryCalls, backupCalls atomic.Int32
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "therarbg.com":
			primaryCalls.Add(1)
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Body:       http.NoBody,
				Header:     make(http.Header),
			}, nil
		case "therarbg.to":
			backupCalls.Add(1)
			return searchHTTPResponse(`{"links":{"next":null},"results":[{"pk":"abc123","n":"Dune Part Two 2024 2160p","c":"Movies","s":8589934592,"se":120,"le":9,"a":1756987200,"h":"0123456789abcdef0123456789abcdef01234567"}]}`), nil
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
			return nil, nil
		}
	})}

	results, _, err := s.searchTheRARBG(context.Background(), "dune", 1)
	if err != nil {
		t.Fatalf("expected mirror failover to succeed, got %v", err)
	}
	if len(results) != 1 || results[0].Provider != "TheRARBG" || !strings.Contains(results[0].URL, "therarbg.to") {
		t.Fatalf("unexpected TheRARBG results: %+v", results)
	}
	if primaryCalls.Load() != 1 || backupCalls.Load() != 1 {
		t.Fatalf("expected 1 primary call and 1 backup call on first request, got %d and %d", primaryCalls.Load(), backupCalls.Load())
	}

	// Bypass search cache on the second query: orderedProviderMirrors should try therarbg.to first!
	bypassCtx := context.WithValue(context.Background(), bypassSearchCacheContextKey{}, true)
	if _, _, err := s.searchTheRARBG(bypassCtx, "dune", 1); err != nil {
		t.Fatalf("second search failed: %v", err)
	}
	if primaryCalls.Load() != 1 || backupCalls.Load() != 2 {
		t.Fatalf("expected healthy backup mirror to be tried first without touching failed primary, got primary=%d backup=%d", primaryCalls.Load(), backupCalls.Load())
	}
}

func TestNativeDomainAndCustomIndexersParseFeeds(t *testing.T) {
	s := testServer(t)
	customTorznab := customIndexerDefinition{
		ID:         "custom-linux",
		Name:       "Custom Torznab",
		Kind:       "torznab",
		URL:        "https://feed.example.org/torznab/api",
		APIKey:     "secret-key",
		Categories: []int{4000},
		Enabled:    true,
	}
	customHTML := customIndexerDefinition{
		ID:         "custom-html",
		Name:       "Custom Magnet Site",
		Kind:       "html",
		URL:        "https://magnets.example.org/search?q={q}",
		Cookie:     "uid=42; pass=abc",
		Categories: []int{2000},
		Enabled:    true,
	}

	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "eztvx.to":
			return searchHTTPResponse(`{"torrents_count":1,"torrents":[{"title":"Severance S02E01 1080p WEB H264","hash":"1111111111111111111111111111111111111111","magnet_url":"magnet:?xt=urn:btih:1111111111111111111111111111111111111111&dn=Severance","torrent_url":"https://zoink.ch/torrent/Severance.torrent","seeds":240,"peers":18,"size_bytes":"2147483648","date_released_unix":1756987200}]}`), nil
		case "fitgirl-repacks.site":
			return searchHTTPResponse(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><item><title>Baldur's Gate 3 – v4.1.1</title><link>https://fitgirl-repacks.site/baldurs-gate-3/</link><pubDate>Mon, 01 Sep 2025 12:00:00 +0000</pubDate><category>Lossless Repack</category><content:encoded><![CDATA[<p>Original Size: 140 GB<br/>Repack Size: from 78.5 GB</p><a href="magnet:?xt=urn:btih:2222222222222222222222222222222222222222&amp;dn=BG3">Magnet</a>]]></content:encoded></item></channel></rss>`), nil
		case "opds.library.kiwix.org", "library.kiwix.org":
			return searchHTTPResponse(`<?xml version="1.0" encoding="UTF-8"?><feed xmlns="http://www.w3.org/2005/Atom"><totalResults>1</totalResults><entry><title>Wikipedia English All Maxi</title><updated>2025-09-01T00:00:00Z</updated><link rel="http://opds-spec.org/acquisition/open-access" type="application/x-zim" href="https://lb.download.kiwix.org/zim/wikipedia/wikipedia_en_all_maxi_2025-08.zim.meta4" length="107374182400"/></entry></feed>`), nil
		case "share.dmhy.org":
			return searchHTTPResponse(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><item><title>[SubGroup] Frieren 01 [1080p]</title><link>https://share.dmhy.org/topics/view/123_frieren.html</link><pubDate>Mon, 01 Sep 2025 12:00:00 +0800</pubDate><category domain="https://share.dmhy.org/topics/list/sort_id/2">動畫</category><enclosure url="magnet:?xt=urn:btih:3333333333333333333333333333333333333333&amp;dn=Frieren" length="1073741824" type="application/x-bittorrent"/></item></channel></rss>`), nil
		case "feed.example.org":
			if r.URL.Query().Get("apikey") != "secret-key" {
				t.Errorf("missing Torznab apikey: %s", r.URL)
			}
			return searchHTTPResponse(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel><item><title>Ubuntu 24.04 LTS Desktop</title><guid>https://linuxtracker.org/ubuntu</guid><pubDate>Mon, 01 Sep 2025 12:00:00 +0000</pubDate><size>5368709120</size><jackettindexer id="linuxtracker">LinuxTracker</jackettindexer><torznab:attr name="magneturl" value="magnet:?xt=urn:btih:4444444444444444444444444444444444444444&amp;dn=Ubuntu"/><torznab:attr name="seeders" value="95"/><torznab:attr name="peers" value="105"/><torznab:attr name="category" value="4000"/></item></channel></rss>`), nil
		case "magnets.example.org":
			if r.Header.Get("Cookie") != "uid=42; pass=abc" {
				t.Errorf("missing Cookie header: %q", r.Header.Get("Cookie"))
			}
			return searchHTTPResponse(`<html><body><table><tr><td><a href="/view/99">Dune Part Two 2024 2160p BluRay REMUX</a></td><td>24.5 GiB</td><td>312</td><td><a href="magnet:?xt=urn:btih:5555555555555555555555555555555555555555&amp;dn=Dune">Magnet</a></td></tr></table></body></html>`), nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Header: make(http.Header)}, nil
		}
	})}

	if res, _, err := s.searchEZTV(context.Background(), "tt11280740", 1); err != nil || len(res) != 1 || res[0].Provider != "EZTV" {
		t.Fatalf("EZTV failed: %v %+v", err, res)
	}
	if res, _, err := s.searchFitGirl(context.Background(), "baldur", 1); err != nil || len(res) != 1 || res[0].Size <= 0 {
		t.Fatalf("FitGirl failed: %v %+v", err, res)
	}
	if res, _, err := s.searchKiwix(context.Background(), "wikipedia", 1); err != nil || len(res) != 1 || !strings.HasSuffix(res[0].Torrent, ".zim.torrent") {
		t.Fatalf("Kiwix failed: %v %+v", err, res)
	}
	if res, _, err := s.searchDMHY(context.Background(), "frieren", 1); err != nil || len(res) != 1 || len(res[0].Categories) == 0 {
		t.Fatalf("DMHY failed: %v %+v", err, res)
	}
	if res, _, err := s.executeCustomIndexer(context.Background(), customTorznab, "ubuntu", 1); err != nil || len(res) != 1 || res[0].Indexer != "LinuxTracker" {
		t.Fatalf("Custom Torznab failed: %v %+v", err, res)
	}
	if res, _, err := s.executeCustomIndexer(context.Background(), customHTML, "dune", 1); err != nil || len(res) != 1 || res[0].Seeders == nil || *res[0].Seeders != 312 || res[0].Size <= 0 {
		t.Fatalf("Custom HTML Magnet scraper failed: %v %+v", err, res)
	}
}

func TestSearchProbeBypassesCacheAndUpdatesOptions(t *testing.T) {
	s := testServer(t)
	var hits atomic.Int32
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		if r.URL.Host == "archive.org" {
			return searchHTTPResponse(`{"response":{"numFound":1,"docs":[{"identifier":"item1","title":"Archive Probe Item","item_size":1024}]}}`), nil
		}
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody, Header: make(http.Header)}, nil
	})}

	req := httptest.NewRequest(http.MethodPost, "/api/search/probe", nil)
	rec := httptest.NewRecorder()
	s.serveSearchProbe(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("probe status = %d: %s", rec.Code, rec.Body.String())
	}

	var opts searchOptions
	if err := json.Unmarshal(rec.Body.Bytes(), &opts); err != nil {
		t.Fatalf("decode probe response: %v", err)
	}
	firstHits := hits.Load()
	if firstHits == 0 {
		t.Fatal("expected probe to issue live upstream requests")
	}

	var archiveOpt, nyaaOpt *searchProviderOption
	for i := range opts.Providers {
		switch opts.Providers[i].ID {
		case "archive":
			archiveOpt = &opts.Providers[i]
		case "nyaa":
			nyaaOpt = &opts.Providers[i]
		}
	}
	if archiveOpt == nil || archiveOpt.Status != "healthy" || archiveOpt.LatencyMs <= 0 {
		t.Fatalf("expected archive to be healthy with positive latency, got %+v", archiveOpt)
	}
	if nyaaOpt == nil || nyaaOpt.Status == "healthy" {
		t.Fatalf("expected failing nyaa not to be healthy, got %+v", nyaaOpt)
	}

	// Second probe must bypass search cache and hit upstream again.
	rec2 := httptest.NewRecorder()
	s.serveSearchProbe(rec2, httptest.NewRequest(http.MethodPost, "/api/search/probe", nil))
	if hits.Load() <= firstHits {
		t.Fatalf("expected second probe to bypass cache, hits remained %d", hits.Load())
	}
}

func TestProviderHealthIgnoresLocalSlotWaitTimeouts(t *testing.T) {
	s := testServer(t)
	s.recordProviderOutcome("nyaa", 110*time.Millisecond, 20, false, nil)

	// Saturate all 6 background catalog slots so acquireProviderRequest times out locally.
	catalogCtx := context.WithValue(context.Background(), catalogProviderRequest{}, true)
	releases := make([]func(), 0, maxCatalogProviderRequests)
	for range maxCatalogProviderRequests {
		rel, err := s.acquireProviderRequest(catalogCtx)
		if err != nil {
			t.Fatalf("acquire catalog slot: %v", err)
		}
		releases = append(releases, rel)
	}
	defer func() {
		for _, rel := range releases {
			rel()
		}
	}()

	waitCtx, cancel := context.WithTimeout(catalogCtx, 15*time.Millisecond)
	defer cancel()
	_, slotErr := s.acquireProviderRequest(waitCtx)
	if !errors.Is(slotErr, errProviderSlotWait) || !errors.Is(slotErr, context.DeadlineExceeded) {
		t.Fatalf("expected errProviderSlotWait + DeadlineExceeded, got %v", slotErr)
	}

	// Recording a local slot-wait timeout must NOT penalize nyaa's healthy status.
	s.recordProviderOutcome("nyaa", 15*time.Millisecond, 0, true, slotErr)
	status, _, _, _ := s.providerStatusAndWeight("nyaa", nil)
	if status != "healthy" {
		t.Fatalf("expected nyaa to remain healthy after local slot-wait timeout, got %q", status)
	}
}

func TestSearchProbeRecoversCooldownHostAndBackgroundSkipsChronicFailures(t *testing.T) {
	s := testServer(t)
	for range 6 {
		s.recordProviderHostFailure("archive.org")
		s.recordProviderOutcome("archive", 25*time.Millisecond, 0, true, errProviderTransport)
	}
	if !s.providerHostCoolingDown("archive.org") {
		t.Fatal("expected archive.org to enter cooldown")
	}
	beforeFailures := s.providerMetrics["archive"].ConsecutiveFailures
	s.recordProviderOutcome("archive", time.Millisecond, 0, true, errProviderCooldown)
	if s.providerMetrics["archive"].ConsecutiveFailures != beforeFailures {
		t.Fatal("cooldown fast-skip must not inflate consecutive failure count during background probe")
	}
	if !s.shouldSkipBackgroundProviderProbe("archive", time.Now().UTC()) {
		t.Fatal("expected chronic failing provider to back off during background probe")
	}

	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "archive.org" {
			return searchHTTPResponse(`{"response":{"numFound":1,"docs":[{"identifier":"item1","title":"Recovered Archive Item","item_size":2048}]}}`), nil
		}
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody, Header: make(http.Header)}, nil
	})}
	rec := httptest.NewRecorder()
	s.serveSearchProbe(rec, httptest.NewRequest(http.MethodPost, "/api/search/probe", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("manual probe status = %d", rec.Code)
	}
	if s.providerHostCoolingDown("archive.org") {
		t.Fatal("manual POST /api/search/probe must bypass cooldown and clear it upon recovery")
	}
}

func TestMirrorSoftFailuresClearDeadPreferredHostAndTrackerBackoff(t *testing.T) {
	s := testServer(t)
	s.ConfigPath = filepath.Join(t.TempDir(), "cloud-torrent.json")

	// 1. First mirror succeeds once, becoming preferredHost.
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "u5m2egbz.529076.xyz" {
			return searchHTTPResponse(`<html><body><a href="/detail/1">Movie 2024 1080p</a><a href="magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567">Magnet</a></body></html>`), nil
		}

		return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody, Header: make(http.Header)}, nil
	})}
	_, _, _ = s.fetchProviderMirrorHTML(context.Background(), func(host string) string {
		return "https://" + host + "/search-ubuntu-1.html"
	}, "ytxwhdnw.529075.xyz", "u5m2egbz.529076.xyz")
	s.recordProviderOutcome("52bt", 120*time.Millisecond, 1, false, nil)
	if got := s.providerPreferredHost("52bt"); got != "u5m2egbz.529076.xyz" {
		t.Fatalf("expected initial preferredHost u5m2egbz.529076.xyz, got %q", got)
	}

	// 2. Both mirrors return HTTP 403 soft failures across 4 attempts: preferredHost must clear!
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody, Header: make(http.Header)}, nil
	})}
	for range 4 {
		_, _, err := s.fetchProviderMirrorHTML(context.Background(), func(host string) string {
			return "https://" + host + "/search-ubuntu-1.html"
		}, "ytxwhdnw.529075.xyz", "u5m2egbz.529076.xyz")
		if err == nil {
			t.Fatal("expected soft failure when all mirrors return 403")
		}
		s.recordProviderOutcome("52bt", 80*time.Millisecond, 0, true, err)
	}
	if got := s.providerPreferredHost("52bt"); got != "" {
		t.Fatalf("expected dead preferredHost to be cleared after all mirrors fail, got %q", got)
	}

	// 3. Chronic host cooldown escalates to 6h, and chronic dead tracker probes back off for 6h.
	if got := providerCooldownForFailures(20); got != 6*time.Hour {
		t.Fatalf("providerCooldownForFailures(20) = %s, want 6h", got)
	}
	nowUTC := time.Now().UTC()
	s.trackerHealthMu.Lock()
	s.trackerMetrics = map[string]trackerHealthRecord{
		"https://dead.tracker.example:443/announce": {
			URL:                 "https://dead.tracker.example:443/announce",
			Reliability:         0.05,
			Samples:             20,
			ConsecutiveFailures: 12,
			LastCheckedAt:       nowUTC.Add(-45 * time.Minute).Format(time.RFC3339),
		},
	}
	s.trackerHealthMu.Unlock()
	if !s.shouldSkipBackgroundTrackerProbe("https://dead.tracker.example:443/announce", nowUTC) {
		t.Fatal("expected chronic failing tracker checked 45m ago to skip background probe")
	}
	if s.shouldSkipBackgroundTrackerProbe("https://dead.tracker.example:443/announce", nowUTC.Add(7*time.Hour)) {
		t.Fatal("expected chronic failing tracker to be re-probed after 6h window")
	}

	// 4. Host CooldownUntil survives saveProviderHealth -> loadProviderHealth across restarts!
	for range providerFailureThreshold + 1 {
		s.recordProviderHostFailure("blocked.example.org")
	}
	if !s.providerHostCoolingDown("blocked.example.org") {
		t.Fatal("expected blocked.example.org to enter cooldown")
	}
	s.saveProviderHealth()
	reloaded := testServer(t)
	reloaded.ConfigPath = s.ConfigPath
	reloaded.loadProviderHealth()
	if !reloaded.providerHostCoolingDown("blocked.example.org") {
		t.Fatal("expected host CooldownUntil to survive restart via provider-health.json")
	}
}

func TestProviderHealthSavesSerializeAndCaptureLatestState(t *testing.T) {
	s := &Server{ConfigPath: filepath.Join(t.TempDir(), "cloud-torrent.json")}
	s.recordProviderOutcome("test", time.Millisecond, 1, false, nil)
	s.providerHealthSaveMu.Lock()
	started, done := make(chan struct{}), make(chan struct{})
	go func() {
		close(started)
		s.saveProviderHealth()
		close(done)
	}()
	<-started
	for range providerFailureThreshold + 1 {
		s.recordProviderHostFailure("blocked.example.org")
	}
	s.providerHealthSaveMu.Unlock()
	<-done

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			s.saveProviderHealth()
		})
	}
	wg.Wait()
	reloaded := &Server{ConfigPath: s.ConfigPath}
	reloaded.loadProviderHealth()
	if !reloaded.providerHostCoolingDown("blocked.example.org") {
		t.Fatal("queued and concurrent saves overwrote the latest cooldown")
	}
}
