package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReleaseCatalogPersistsDownloadsBehindLazyAPI(t *testing.T) {
	s := testServer(t)
	updated := time.Now().UTC().Truncate(time.Second)
	s.movies = []movieRelease{{
		ID: "tt0000001", Kind: "movie", Name: "Stored Film", Year: 2026, Rating: 7.2,
		Published: updated.Format(time.RFC3339), SearchQuery: "Stored Film 2026",
		Poster: "/api/movies/poster?id=tt0000001&kind=movie", posterURL: "https://images.metahub.space/poster/small/tt0000001/img",
		Sources: []string{"Knaben"}, Variants: 2,
		Torrents: []movieTorrent{{Magnet: "magnet:?xt=urn:btih:1111111111111111111111111111111111111111"}},
	}}
	s.series = []movieRelease{}
	s.moviesUpdated, s.seriesUpdated = updated, updated
	if err := s.saveReleaseCatalog(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.releaseCatalogPath())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "magnet:") || strings.Contains(string(data), `"torrents"`) {
		t.Fatalf("local catalog did not isolate persisted downloads: %s", data)
	}

	loaded := &Server{ConfigPath: s.ConfigPath}
	if err := loaded.loadReleaseCatalog(); err != nil {
		t.Fatal(err)
	}
	if len(loaded.movies) != 1 || loaded.movies[0].Name != "Stored Film" ||
		loaded.movies[0].posterURL == "" || len(loaded.movies[0].Torrents) != 1 ||
		!loaded.moviesUpdated.Equal(updated) {
		t.Fatalf("unexpected restored catalog: %+v at %s", loaded.movies, loaded.moviesUpdated)
	}
	loaded.static = http.NotFoundHandler()
	if w := request(loaded, http.MethodGet, "/api/movies", ""); strings.Contains(w.Body.String(), "magnet:") {
		t.Fatalf("bulk movie response exposed downloads: %s", w.Body)
	}
	w := request(loaded, http.MethodGet, "/api/catalog/downloads?id=tt0000001&kind=movie", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "magnet:") {
		t.Fatalf("lazy downloads response: %d %s", w.Code, w.Body)
	}
}

func TestCatalogDownloadsWithoutSavedOptionsReturnsEmptyArray(t *testing.T) {
	s := testServer(t)
	s.movies = []movieRelease{{ID: "tt0000001", SearchQuery: "Film 2026"}}
	w := request(s, http.MethodGet, "/api/catalog/downloads?id=tt0000001&kind=movie", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"downloads":[]`) {
		t.Fatalf("empty options response: %d %s", w.Code, w.Body)
	}
}

func TestReleaseCatalogNeverFallsBackFromUnavailableConfigDirectory(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	s := &Server{ConfigPath: filepath.Join(blocked, "cloud-torrent.json")}
	expected := filepath.Join(filepath.Dir(s.ConfigPath), releaseCatalogFile)
	if path := s.releaseCatalogPath(); path != expected {
		t.Fatalf("catalog path = %q, want %q", path, expected)
	}
	s.movies, s.series = []movieRelease{}, []movieRelease{}
	if err := s.saveReleaseCatalog(); err == nil {
		t.Fatal("unavailable configuration storage silently succeeded")
	}
	if entries, err := os.ReadDir(cache); err != nil || len(entries) != 0 {
		t.Fatalf("catalog escaped to user cache: %v, %v", entries, err)
	}
	s.CatalogPath = filepath.Join(t.TempDir(), "custom.json")
	if path := s.releaseCatalogPath(); path != s.CatalogPath {
		t.Fatalf("explicit catalog path was ignored: %q", path)
	}
}

func TestRecentMoviesUsesKnabenWhenYTSIsUnavailable(t *testing.T) {
	s := testServer(t)
	now := time.Now().UTC()
	released := now.Format(time.RFC3339)
	published := now.Add(-time.Hour).Format(time.RFC3339)
	var knabenRequests, searchRequests, metadataRequests int
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "movies-api.accel.li":
			return nil, errors.New("offline")
		case "api.knaben.org":
			knabenRequests++
			var body struct {
				Query string `json:"query"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.Query != fmt.Sprint(now.Year()) {
				return searchHTTPResponse(`{"hits":[]}`), nil
			}
			return searchHTTPResponse(fmt.Sprintf(`{"hits":[
				{"title":"Independent.Film.%d.1080p.WEB-DL","date":"%s","hash":"1111111111111111111111111111111111111111"},
			 {"title":"Independent Film (%d) 2160p WEB-DL","date":"%s","hash":"2222222222222222222222222222222222222222"}
			]}`, now.Year(), published, now.Year(), published)), nil
		case "v3-cinemeta.strem.io":
			if strings.HasPrefix(r.URL.Path, "/catalog/") {
				searchRequests++
				return searchHTTPResponse(fmt.Sprintf(`{"metas":[
					{"id":"tt0000009","name":"Independent Film","releaseInfo":"%d"}
				]}`, now.Year())), nil
			}
			metadataRequests++
			return searchHTTPResponse(fmt.Sprintf(`{"meta":{
				"name":"Independent Film","imdbRating":"7.3","released":"%s",
				"description":"Verified metadata","poster":"https://images.metahub.space/poster/small/tt0000009/img"
			}}`, released)), nil
		default:
			return nil, fmt.Errorf("unexpected host %q", r.URL.Host)
		}
	})}

	movies, err := s.loadRecentMovies(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(movies) != 1 || movies[0].ID != "tt0000009" || movies[0].Rating != 7.3 ||
		movies[0].Variants != 2 || strings.Join(movies[0].Sources, ",") != "Knaben" ||
		movies[0].SearchQuery != "Independent Film "+fmt.Sprint(now.Year()) ||
		len(movies[0].Torrents) != 2 {
		t.Fatalf("unexpected Knaben movie: %+v", movies)
	}
	if knabenRequests != 1 || searchRequests != 1 || metadataRequests != 1 {
		t.Fatalf("unexpected provider requests: knaben=%d search=%d metadata=%d",
			knabenRequests, searchRequests, metadataRequests)
	}
}

func TestMoviePosterFollowsStoredCatalogAfterRestart(t *testing.T) {
	s := testServer(t)
	s.movies = []movieRelease{{
		ID: "tt0000001", posterURL: "https://images.metahub.space/poster/small/tt0000001/img",
	}}
	s.series = []movieRelease{}
	s.moviesUpdated = time.Now()
	if err := s.saveReleaseCatalog(); err != nil {
		t.Fatal(err)
	}
	loaded := &Server{ConfigPath: s.ConfigPath, remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
			Body:       io.NopCloser(strings.NewReader("poster")),
		}, nil
	})}}
	if err := loaded.loadReleaseCatalog(); err != nil {
		t.Fatal(err)
	}
	w := request(loaded, http.MethodGet, "/api/movies/poster?id=tt0000001", "")
	if w.Code != http.StatusOK || w.Body.String() != "poster" {
		t.Fatalf("stored poster response: %d %q", w.Code, w.Body)
	}
}
