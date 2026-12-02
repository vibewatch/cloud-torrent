package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSeriesCollectsTwelveMonthsWithoutRatingOrEpisodeCap(t *testing.T) {
	s := testServer(t)
	now := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	cutoff := now.AddDate(0, -12, 0)
	var feedRequests int
	var active, peak atomic.Int32
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "v3-cinemeta.strem.io" {
			current := active.Add(1)
			defer active.Add(-1)
			for prior := peak.Load(); current > prior && !peak.CompareAndSwap(prior, current); prior = peak.Load() {
			}
			rating := `"1.2"`
			if strings.Contains(r.URL.Path, "tt0000002") {
				rating = `null`
			}
			return searchHTTPResponse(fmt.Sprintf(`{"meta":{"name":"Long Running Show","year":"1999","imdbRating":%s}}`, rating)), nil
		}
		feedRequests++
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		var torrents []eztvTorrent
		if page <= 5 {
			for i := range 12 {
				episode := (page-1)*12 + i + 1
				published := now.AddDate(0, -page*2, 0)
				if page == 5 {
					published = cutoff
					if i == 11 {
						published = cutoff.Add(-time.Second)
					}
				}
				torrents = append(torrents, eztvTorrent{
					Hash: fmt.Sprintf("%040x", episode), IMDB: strconv.Itoa(i%2 + 1),
					Title: "Long Running Show", Season: "1", Episode: strconv.Itoa(episode),
					ReleasedUnix: flexibleInt64(published.Unix()),
				})
			}
		} else if page == 6 {
			torrents = []eztvTorrent{{ReleasedUnix: flexibleInt64(cutoff.Add(-time.Second).Unix())}}
		} else {
			t.Errorf("scanned past the twelve-month boundary: page %d", page)
		}
		data, _ := json.Marshal(map[string]any{"torrents": torrents})
		return searchHTTPResponse(string(data)), nil
	})}
	items, err := s.loadRecentSeries(t.Context(), now)
	if err != nil || len(items) != 59 || feedRequests != 6 {
		t.Fatalf("expected all 59 episodes across five pages: count=%d requests=%d err=%v", len(items), feedRequests, err)
	}
	unrated, low := 0, 0
	for _, item := range items {
		if item.Rating == 0 {
			unrated++
		} else if item.Rating == 1.2 {
			low++
		}
		if item.Year != 1999 || len(item.Torrents) != 1 {
			t.Fatalf("old ongoing show or download excluded: %+v", item)
		}
	}
	if unrated == 0 || low == 0 || peak.Load() > 8 {
		t.Fatalf("rating inclusion or concurrency: unrated=%d low=%d concurrency=%d", unrated, low, peak.Load())
	}
}

func TestSeriesBackfillResumesAndPersistsCursor(t *testing.T) {
	s := testServer(t)
	now := time.Now().UTC().Truncate(time.Second)
	var pages []int
	failPage := 5
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "v3-cinemeta.strem.io" {
			return searchHTTPResponse(`{"meta":{"name":"Show","imdbRating":"2"}}`), nil
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		pages = append(pages, page)
		if page == failPage {
			return nil, fmt.Errorf("provider temporarily unavailable")
		}
		if page == 7 {
			return searchHTTPResponse(`{"torrents":[]}`), nil
		}
		return searchHTTPResponse(fmt.Sprintf(`{"torrents":[{"hash":"%040x","imdb_id":"903747",
			"season":"1","episode":"%d","title":"Show","date_released_unix":%d}]}`,
			page, page, now.AddDate(0, -page, 0).Unix())), nil
	})}
	first, err := s.loadRecentSeries(t.Context(), now)
	if err != nil || len(first) != 4 || s.seriesNextPage != 5 {
		t.Fatalf("partial scan lost results/progress: count=%d cursor=%d err=%v", len(first), s.seriesNextPage, err)
	}
	s.series, s.seriesUpdated = first, now
	if err := s.saveReleaseCatalog(); err != nil {
		t.Fatal(err)
	}
	s.seriesNextPage = 0
	if err := s.loadReleaseCatalog(); err != nil {
		t.Fatal(err)
	}
	if s.seriesNextPage != 5 {
		t.Fatal("backfill cursor did not survive restart")
	}
	pages, failPage = nil, 0
	second, err := s.loadRecentSeries(t.Context(), now)
	if err != nil || fmt.Sprint(pages) != "[1 2 3 5 6 7]" || s.seriesNextPage != 1 {
		t.Fatalf("expected new-page refresh followed by backfill resume: %v cursor=%d err=%v", pages, s.seriesNextPage, err)
	}
	merged := mergeRecentSeries(first, second, now)
	if len(merged) != 6 {
		t.Fatalf("refresh lost historical episodes: %d", len(merged))
	}
}

func TestSeriesRollingWindowExpiresCachedEpisodesAndMergesOptions(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	old := movieRelease{ID: "tt0903747", Kind: "series", Season: 1, Episode: 1, Rating: 0,
		Published: now.AddDate(0, -11, 0).Format(time.RFC3339), Torrents: []movieTorrent{{Magnet: "magnet:first"}}}
	expired := old
	expired.Episode, expired.Published = 2, now.AddDate(0, -12, -1).Format(time.RFC3339)
	invalid := old
	invalid.Episode, invalid.Published = 3, "invalid"
	future := old
	future.Episode, future.Published = 4, now.Add(48*time.Hour).Format(time.RFC3339)
	incoming := old
	incoming.Published, incoming.Torrents = now.Format(time.RFC3339), []movieTorrent{{Magnet: "magnet:second"}}
	items := mergeRecentSeries([]movieRelease{old, expired, invalid, future}, []movieRelease{incoming}, now)
	if len(items) != 1 || items[0].ID != "tt0903747:1:1" || len(items[0].Torrents) != 2 || items[0].Published != incoming.Published {
		t.Fatalf("invalid rolling merge: %+v", items)
	}
	s := testServer(t)
	s.series, s.seriesUpdated = []movieRelease{old, expired, invalid, future}, now
	s.remote = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("cached TV API should not contact providers")
		return nil, fmt.Errorf("offline")
	})}
	w := request(s, "GET", "/api/series", "")
	var response struct {
		Series []movieRelease `json:"series"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 || len(response.Series) != 1 {
		t.Fatalf("cached TV window not enforced: %d %s %v", w.Code, w.Body, err)
	}
}

func TestRecentSeriesCanonicalIMDbIDs(t *testing.T) {
	s := testServer(t)
	now := time.Now().UTC()
	var torrents []eztvTorrent
	for index, imdb := range []string{"0903747", "903747", " TT0903747 ", "12345678", "1", "0", "", "-1", "+1", "12a34", "1/2", "18446744073709551616"} {
		torrents = append(torrents, eztvTorrent{
			Hash: fmt.Sprintf("%040x", index+1), Title: "Show S01E01",
			IMDB: imdb, Season: "1", Episode: "1", ReleasedUnix: flexibleInt64(now.Unix()),
		})
	}
	data, err := json.Marshal(map[string]any{"torrents": torrents})
	if err != nil {
		t.Fatal(err)
	}
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "eztvx.to":
			if r.URL.Query().Get("page") == "1" {
				return searchHTTPResponse(string(data)), nil
			}
			return searchHTTPResponse(`{"torrents":[]}`), nil
		case "v3-cinemeta.strem.io":
			switch r.URL.Path {
			case "/meta/series/tt0903747.json", "/meta/series/tt12345678.json", "/meta/series/tt0000001.json":
				return searchHTTPResponse(`{"meta":{"name":"Show","description":"Verified series"}}`), nil
			default:
				t.Errorf("invalid IMDb metadata request: %s", r.URL.Path)
				return nil, fmt.Errorf("invalid ID")
			}
		default:
			return nil, fmt.Errorf("unexpected host %s", r.URL.Host)
		}
	})}
	items, err := s.loadRecentSeries(context.Background(), now)
	if err != nil || len(items) != 3 {
		t.Fatalf("expected three canonical series, got %+v: %v", items, err)
	}
	expected := map[string]int{"tt0903747:1:1": 3, "tt12345678:1:1": 1, "tt0000001:1:1": 1}
	for _, item := range items {
		if variants, ok := expected[item.ID]; !ok || item.Variants != variants {
			t.Fatalf("incorrect canonical episode/variants: %+v", item)
		}
		delete(expected, item.ID)
	}
	if len(expected) != 0 {
		t.Fatalf("missing canonical episodes: %v", expected)
	}
}

func TestRecentSeriesGroupsEpisodeQualitiesAndEnrichesMetadata(t *testing.T) {
	s := testServer(t)
	now := time.Now().UTC()
	released := now.Add(-2 * time.Hour).Unix()
	var feedRequests, metadataRequests int
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "eztvx.to":
			feedRequests++
			if r.URL.Query().Get("limit") != "100" {
				t.Errorf("unexpected series limit: %s", r.URL)
			}
			if r.URL.Query().Get("page") != "1" {
				return searchHTTPResponse(`{"torrents_count":2,"limit":100,"page":2,"torrents":[]}`), nil
			}
			return searchHTTPResponse(fmt.Sprintf(`{"torrents_count":2,"limit":100,"page":1,"torrents":[
				{"hash":"1111111111111111111111111111111111111111","magnet_url":"magnet:?xt=urn:btih:1111111111111111111111111111111111111111",
				"title":"Example Show S02E03 1080p WEB x265","imdb_id":"1234567","season":"2","episode":"3",
				"seeds":20,"peers":2,"date_released_unix":%d,"size_bytes":"2000"},
				{"hash":"2222222222222222222222222222222222222222","magnet_url":"magnet:?xt=urn:btih:2222222222222222222222222222222222222222",
				"title":"Example Show S02E03 720p WEB x264","imdb_id":"1234567","season":"2","episode":"3",
				"seeds":10,"peers":1,"date_released_unix":%d,"size_bytes":"1000"},
				{"title":"Unknown S01E01","imdb_id":"0","season":"1","episode":"1","date_released_unix":%d}
			]}`, released, released, released)), nil
		case "v3-cinemeta.strem.io":
			metadataRequests++
			if r.URL.Path != "/meta/series/tt1234567.json" {
				t.Errorf("unexpected metadata path: %s", r.URL.Path)
			}
			return searchHTTPResponse(`{"meta":{"name":"Example Show","cast":["Lead Actor"],"writer":["Series Creator"],
				"description":"A current television series.","poster":"https://images.metahub.space/poster/small/tt1234567/img",
				"imdbRating":"4.2","runtime":"52 min","year":"2025–","genres":["Drama"],"videos":[
					{"name":"Third Episode","season":2,"episode":3}
				]}}`), nil
		default:
			t.Fatalf("unexpected series provider: %s", r.URL.Host)
			return nil, nil
		}
	})}

	w := request(s, http.MethodGet, "/api/series", "")
	if w.Code != http.StatusOK {
		t.Fatalf("series response: %d %s", w.Code, w.Body)
	}
	var response struct {
		Series []movieRelease `json:"series"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Series) != 1 {
		t.Fatalf("unexpected series: %+v", response.Series)
	}
	series := response.Series[0]
	if series.Kind != "series" || series.Name != "Example Show" || series.Season != 2 || series.Episode != 3 ||
		series.ID != "tt1234567:2:3" || series.EpisodeName != "Third Episode" || series.Rating != 4.2 || series.Runtime != 52 ||
		series.Variants != 2 || series.SearchQuery != "Example Show S02E03" || len(series.Torrents) != 0 ||
		!strings.Contains(series.Poster, "kind=series") || len(series.Director) != 1 || len(series.Stars) != 1 {
		t.Fatalf("unexpected enriched series: %+v", series)
	}
	if feedRequests != 2 || metadataRequests != 1 {
		t.Fatalf("unexpected requests: feed=%d metadata=%d", feedRequests, metadataRequests)
	}
}

func TestEpisodeDownloadIdentitySurvivesCatalogRestore(t *testing.T) {
	s := testServer(t)
	s.movies, s.series = []movieRelease{}, []movieRelease{
		{ID: "tt1234567", Kind: "series", Season: 1, Episode: 1, Poster: "/api/movies/poster?id=tt1234567&kind=series",
			Torrents: []movieTorrent{{Name: "Episode one", Magnet: "magnet:first"}}},
		{ID: "tt1234567", Kind: "series", Season: 1, Episode: 2,
			Torrents: []movieTorrent{{Name: "Episode two", Magnet: "magnet:second"}}},
	}
	if err := s.saveReleaseCatalog(); err != nil {
		t.Fatal(err)
	}
	if err := s.loadReleaseCatalog(); err != nil {
		t.Fatal(err)
	}
	for i, series := range s.series {
		if series.ID != fmt.Sprintf("tt1234567:1:%d", i+1) {
			t.Fatalf("episode identity was not migrated: %+v", series)
		}
		w := request(s, http.MethodGet, "/api/catalog/downloads?kind=series&id="+series.ID, "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), series.Torrents[0].Magnet) ||
			strings.Contains(w.Body.String(), s.series[1-i].Torrents[0].Magnet) {
			t.Fatalf("wrong episode options: %d %s", w.Code, w.Body)
		}
	}
	if !strings.Contains(s.series[0].Poster, "tt1234567%3A1%3A1") {
		t.Fatalf("poster did not follow episode identity: %s", s.series[0].Poster)
	}
}
func TestSeriesMethodAndProviderFailure(t *testing.T) {
	s := testServer(t)
	if w := request(s, http.MethodPost, "/api/series", ""); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/series returned %d", w.Code)
	}
	s.catalogRefreshMu.Lock()
	if _, _, err := s.recentSeries(t.Context()); err == nil {
		t.Error("cold API must report ongoing collection without blocking on the backfill")
	}
	s.catalogRefreshMu.Unlock()
	s.remote = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("offline")
	})}
	if w := request(s, http.MethodGet, "/api/series", ""); w.Code != http.StatusBadGateway {
		t.Fatalf("failed series provider returned %d", w.Code)
	}
}

func TestUnnumberedSeriesSpecialsOmitZeroEpisodeCodeFromSearchQuery(t *testing.T) {
	s := testServer(t)
	now := time.Now().UTC().Truncate(time.Second)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "v3-cinemeta.strem.io" {
			return searchHTTPResponse(`{"meta":{"name":"Match of the Day","year":"1964"}}`), nil
		}
		if r.URL.Query().Get("page") != "1" {
			return searchHTTPResponse(`{"torrents":[]}`), nil
		}
		return searchHTTPResponse(fmt.Sprintf(`{"torrents":[{"hash":"%040x","imdb_id":"0057765",
			"season":"0","episode":"0","title":"Match of the Day 2026 04 11 1080p","date_released_unix":%d}]}`,
			1, now.Unix())), nil
	})}
	items, err := s.loadRecentSeries(t.Context(), now)
	if err != nil || len(items) != 1 || items[0].SearchQuery != "Match of the Day" {
		t.Fatalf("expected clean special searchQuery without S00E00, got %+v err=%v", items, err)
	}
	legacy := mergeRecentSeries([]movieRelease{{
		ID: "tt0057765:0:0", Kind: "series", Name: "Match of the Day",
		SearchQuery: "Match of the Day S00E00", Published: now.Format(time.RFC3339),
	}}, nil, now)
	if len(legacy) != 1 || legacy[0].SearchQuery != "Match of the Day" {
		t.Fatalf("persisted S00E00 searchQuery was not cleaned: %+v", legacy)
	}
}

func TestSeriesIncrementalRefreshStopsEarlyAndHandlesPaginationCeiling(t *testing.T) {
	s := testServer(t)
	now := time.Now().UTC().Truncate(time.Second)

	// 1. EZTV pagination ceiling (clamped response.Page < requested page or repeated page) ends backfill cleanly with seriesNextPage = 1.
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "v3-cinemeta.strem.io" {
			return searchHTTPResponse(`{"meta":{"name":"Ceiling Show","year":"2025"}}`), nil
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		clamped := min(page, 4)
		return searchHTTPResponse(fmt.Sprintf(`{"page":%d,"torrents":[{"hash":"%040x","imdb_id":"11280740",
			"season":"2","episode":"%d","title":"Ceiling Show","date_released_unix":%d}]}`,
			clamped, clamped, clamped, now.Add(-time.Duration(clamped)*time.Hour).Unix())), nil
	})}
	items, err := s.loadRecentSeries(t.Context(), now)
	if err != nil || len(items) != 4 || s.seriesNextPage != 1 {
		t.Fatalf("expected pagination ceiling to collect 4 episodes and reset cursor to 1, got count=%d cursor=%d err=%v",
			len(items), s.seriesNextPage, err)
	}

	// 2. Warm incremental refresh (seriesNextPage == 1, len(s.series) > 0, !s.seriesUpdated.IsZero()) stops at page 3 once reachedRefresh.
	s.series = items
	s.seriesUpdated = now
	var warmPages []int
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "v3-cinemeta.strem.io" {
			return searchHTTPResponse(`{"meta":{"name":"Ceiling Show","year":"2025"}}`), nil
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		warmPages = append(warmPages, page)
		if page > 3 {
			t.Errorf("warm incremental refresh crawled past page 3: page %d", page)
		}
		released := now.Add(10 * time.Minute).Unix()
		if page >= 2 {
			released = now.Add(-time.Duration(page) * time.Hour).Unix()
		}
		return searchHTTPResponse(fmt.Sprintf(`{"page":%d,"torrents":[{"hash":"%040x","imdb_id":"11280740",
			"season":"2","episode":"%d","title":"Ceiling Show","date_released_unix":%d}]}`,
			page, 100+page, 10+page, released)), nil
	})}
	warmItems, err := s.loadRecentSeries(t.Context(), now.Add(15*time.Minute))
	if err != nil || fmt.Sprint(warmPages) != "[1 2 3]" || s.seriesNextPage != 1 || len(warmItems) != 3 {
		t.Fatalf("expected warm incremental refresh to stop at [1 2 3], got pages=%v cursor=%d count=%d err=%v",
			warmPages, s.seriesNextPage, len(warmItems), err)
	}

	// 3. Stalled deep cursor (e.g. seriesNextPage: 255 from pre-ceiling snapshot) self-heals to 1 on loadReleaseCatalog
	// and scanRecentSeries never crawls past maxEZTVSeriesPages (100).
	s.seriesNextPage = 255
	if err := s.saveReleaseCatalog(); err != nil {
		t.Fatal(err)
	}
	if err := s.loadReleaseCatalog(); err != nil {
		t.Fatal(err)
	}
	if s.seriesNextPage != 1 {
		t.Fatalf("expected out-of-range seriesNextPage=255 to normalize to 1 on loadReleaseCatalog, got %d", s.seriesNextPage)
	}

	var maxSeenPage int
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "v3-cinemeta.strem.io" {
			return searchHTTPResponse(`{"meta":{"name":"Ceiling Show","year":"2025"}}`), nil
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page > maxSeenPage {
			maxSeenPage = page
		}
		if page > maxEZTVSeriesPages {
			t.Fatalf("scanRecentSeries exceeded maxEZTVSeriesPages (%d): requested page %d", maxEZTVSeriesPages, page)
		}
		return searchHTTPResponse(fmt.Sprintf(`{"page":%d,"torrents":[{"hash":"%040x","imdb_id":"11280740",
			"season":"3","episode":"%d","title":"Ceiling Show","date_released_unix":%d}]}`,
			page, 500+page, page, now.Add(-time.Duration(page)*time.Minute).Unix())), nil
	})}
	collected, nextCursor, err := s.scanRecentSeries(t.Context(), now, 99, now.Add(-time.Hour))
	if err != nil || maxSeenPage != maxEZTVSeriesPages || nextCursor != 1 || len(collected) == 0 {
		t.Fatalf("expected scanRecentSeries to cap at page %d and reset cursor to 1, got maxPage=%d next=%d items=%d err=%v",
			maxEZTVSeriesPages, maxSeenPage, nextCursor, len(collected), err)
	}
}
