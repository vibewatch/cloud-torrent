package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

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
	s.remote = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("offline")
	})}
	if w := request(s, http.MethodGet, "/api/series", ""); w.Code != http.StatusBadGateway {
		t.Fatalf("failed series provider returned %d", w.Code)
	}
}
