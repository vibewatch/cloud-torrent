package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRecentMoviesExcludeOldFilmsAndIncludeMetadata(t *testing.T) {
	s := testServer(t)
	now := time.Now().UTC()
	uploaded := now.Add(-2 * time.Hour).Format("2006-01-02 15:04:05")
	released := now.Format(time.RFC3339)
	var feedRequests, metadataRequests, posterRequests int
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "movies-api.accel.li":
			feedRequests++
			if r.URL.Query().Get("sort_by") != "year" || r.URL.Query().Get("order_by") != "desc" {
				t.Errorf("movie feed is not scanning the current year: %s", r.URL)
			}
			if r.URL.Query().Has("minimum_rating") {
				t.Errorf("movie feed still excludes ratings: %s", r.URL)
			}
			if r.URL.Query().Get("page") != "1" {
				return searchHTTPResponse(`{"status":"ok","data":{"movies":[]}}`), nil
			}
			return searchHTTPResponse(fmt.Sprintf(`{"status":"ok","data":{"movies":[
				{"imdb_code":"tt0000001","title":"Current Film","year":%d,"rating":7.4,"runtime":112,
			 "genres":["Drama"],"summary":"Fallback summary","url":"https://yts.gg/movies/current-film",
			 "medium_cover_image":"https://yts.gg/assets/current.jpg",
			 "torrents":[{"hash":"1111111111111111111111111111111111111111","quality":"1080p","type":"web",
			 "video_codec":"x265","size_bytes":"1234","seeds":42,"peers":3,"date_uploaded":"%s"}]},
				{"imdb_code":"tt0000002","title":"Old Film","year":%d,
			 "torrents":[{"hash":"2222222222222222222222222222222222222222","date_uploaded":"%s"}]}
			]}}`, now.Year(), uploaded, now.Year()-8, uploaded)), nil
		case "v3-cinemeta.strem.io":
			metadataRequests++
			if !strings.Contains(r.URL.Path, "tt0000001") {
				t.Errorf("old film was enriched: %s", r.URL)
			}
			return searchHTTPResponse(fmt.Sprintf(`{"meta":{"cast":["First Star","Second Star"],"director":["A Director"],
				"description":"Enriched introduction","released":"%s"}}`, released)), nil
		case "api.knaben.org":
			return searchHTTPResponse(`{"hits":[]}`), nil
		case "yts.gg":
			posterRequests++
			headers := make(http.Header)
			headers.Set("Content-Type", "image/jpeg")
			headers.Set("ETag", `"poster-v1"`)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     headers,
				Body:       io.NopCloser(strings.NewReader("jpeg fixture")),
			}, nil
		default:
			t.Fatalf("unexpected movie provider: %s", r.URL.Host)
			return nil, nil
		}
	})}

	w := request(s, http.MethodGet, "/api/movies", "")
	if w.Code != http.StatusOK {
		t.Fatalf("movie response: %d %s", w.Code, w.Body)
	}
	var response struct {
		Movies []movieRelease `json:"movies"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Movies) != 1 {
		t.Fatalf("expected only the current film, got %+v", response.Movies)
	}
	movie := response.Movies[0]
	if movie.Name != "Current Film" || !movie.Metadata || movie.Summary != "Enriched introduction" ||
		len(movie.Director) != 1 || len(movie.Stars) != 2 || movie.Variants != 1 ||
		movie.SearchQuery != "Current Film "+strconv.Itoa(now.Year()) || len(movie.Torrents) != 0 ||
		movie.Poster != "/api/movies/poster?id=tt0000001&kind=movie" ||
		strings.Contains(w.Body.String(), "magnet:?") {
		t.Fatalf("unexpected movie: %+v", movie)
	}
	if feedRequests != 1 || metadataRequests != 1 {
		t.Fatalf("unexpected requests: feed=%d metadata=%d", feedRequests, metadataRequests)
	}

	w = request(s, http.MethodGet, "/api/movies", "")
	if w.Code != http.StatusOK || feedRequests != 1 || metadataRequests != 1 {
		t.Fatalf("movie cache was not reused: status=%d feed=%d metadata=%d", w.Code, feedRequests, metadataRequests)
	}
	w = request(s, http.MethodGet, movie.Poster, "")
	if w.Code != http.StatusOK || w.Body.String() != "jpeg fixture" ||
		w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("Cache-Control") != "public, max-age=86400" ||
		w.Header().Get("ETag") != `"poster-v1"` || posterRequests != 1 {
		t.Fatalf("poster response: status=%d headers=%v body=%q requests=%d", w.Code, w.Header(), w.Body, posterRequests)
	}
	if w := request(s, http.MethodGet, "/api/movies/poster?id=unknown", ""); w.Code != http.StatusNotFound {
		t.Fatalf("unknown poster returned %d", w.Code)
	}
}

func TestMoviePosterFollowsMetahubImageRedirect(t *testing.T) {
	s := testServer(t)
	s.movies = []movieRelease{{
		ID:        "tt0000001",
		posterURL: "https://images.metahub.space/poster/small/tt0000001/img",
	}}
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "images.metahub.space" {
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": []string{"https://live.metahub.space/poster/small/tt0000001/img"}},
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		}
		if r.URL.Host == "live.metahub.space" {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
				Body:       io.NopCloser(strings.NewReader("redirected poster")),
			}, nil
		}
		return nil, fmt.Errorf("unexpected host %q", r.URL.Host)
	})}

	w := request(s, http.MethodGet, "/api/movies/poster?id=tt0000001", "")
	if w.Code != http.StatusOK || w.Body.String() != "redirected poster" {
		t.Fatalf("redirected poster response: status=%d body=%q", w.Code, w.Body)
	}
}

func TestMoviesMethodAndProviderFailure(t *testing.T) {
	s := testServer(t)
	if w := request(s, http.MethodPost, "/api/movies", ""); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/movies returned %d", w.Code)
	}
	s.remote = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("offline")
	})}
	if w := request(s, http.MethodGet, "/api/movies", ""); w.Code != http.StatusBadGateway {
		t.Fatalf("failed movie provider returned %d", w.Code)
	}
}

func TestMovieCalendarYearPolicy(t *testing.T) {
	now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		year     int
		released string
		want     bool
	}{
		{"January release", 2026, "2026-01-01", true},
		{"unknown date", 2026, "", true},
		{"last year within retention", 2025, "2025-12-31", true},
		{"older than retention", 2024, "2024-12-31", false},
		{"metadata contradicts title year", 2026, "2025-12-31", false},
		{"not yet released", 2026, "2026-12-01", false},
		{"next year", 2027, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, rating := range []float64{0, 3.5, 8} {
				movie := movieRelease{Year: tc.year, Released: tc.released, Rating: rating}
				if got := isCurrentYearMovie(movie, now); got != tc.want {
					t.Fatalf("rating %v: eligible=%v, want %v", rating, got, tc.want)
				}
			}
		})
	}
	if !isCurrentYearMovie(movieRelease{Year: 2026, Released: "2026-12-31"}, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("previous year's movie did not survive year rollover")
	}
	if isCurrentYearMovie(movieRelease{Year: 2025}, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("movie older than the previous year survived rollover")
	}
}

func TestMovieCatalogIncludesLowAndUnratedFilmsBeyondOldLimit(t *testing.T) {
	s := testServer(t)
	now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.knaben.org":
			return searchHTTPResponse(`{"hits":[]}`), nil
		case "movies-api.accel.li":
			if r.URL.Query().Has("minimum_rating") {
				t.Error("rating filter was sent to provider")
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			items := make([]string, 0, 50)
			for i := (page - 1) * 50; i < min(page*50, 180); i++ {
				items = append(items, fmt.Sprintf(`{"imdb_code":"tt%07d","title":"Film %d","year":2026,"rating":%d,
						"torrents":[{"hash":"%040x","date_uploaded":"2026-01-02 00:00:00"}]}`, i, i, i%3, i+1))
			}
			return searchHTTPResponse(`{"status":"ok","data":{"movies":[` + strings.Join(items, ",") + `]}}`), nil
		case "v3-cinemeta.strem.io":
			return searchHTTPResponse(`{"meta":{"released":"2026-01-01","genres":["Drama"],"director":["Director"]}}`), nil
		}
		return nil, fmt.Errorf("unexpected host %q", r.URL.Host)
	})}
	movies, err := s.loadRecentMovies(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(movies) != 180 {
		t.Fatalf("wanted all 180 low/unrated current-year films, got %d", len(movies))
	}
	for _, movie := range movies {
		if len(movie.Genres) != 1 || movie.Genres[0] != "Drama" {
			t.Fatalf("metadata genres missing for filtering: %+v", movie)
		}
	}
}

func TestMovieCatalogMergeAccumulatesRecentYearsAndPrunesOldYears(t *testing.T) {
	now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	previous := []movieRelease{
		{ID: "stale", Year: 2024},
		{ID: "old", Year: 2025},
		{ID: "january", Year: 2026, Rating: 0, Published: "2026-01-02T00:00:00Z"},
		{ID: "updated", Year: 2026, Sources: []string{"YTS"}, Torrents: []movieTorrent{{Magnet: "magnet:a"}}},
	}
	incoming := []movieRelease{
		{ID: "updated", Year: 2026, Rating: 3, Sources: []string{"Knaben"}, Torrents: []movieTorrent{{Magnet: "magnet:b"}}},
		{ID: "new", Year: 2026, Published: "2026-09-24T00:00:00Z"},
	}
	merged := mergeYearMovies(previous, incoming, now)
	if len(merged) != 4 || merged[0].ID != "new" {
		t.Fatalf("incorrect accumulated catalog: %+v", merged)
	}
	for _, movie := range merged {
		if movie.ID == "updated" && (movie.Rating != 3 || len(movie.Torrents) != 2 || len(movie.Sources) != 2) {
			t.Fatalf("merge lost discovery sources or download choices: %+v", movie)
		}
	}
	if len(previous[3].Sources) != 1 || len(incoming[0].Torrents) != 1 {
		t.Fatal("merge mutated its input snapshots")
	}
	rollover := mergeYearMovies(merged, nil, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	if len(rollover) != 3 {
		t.Fatalf("year rollover did not retain last year's films: %+v", rollover)
	}
	for _, movie := range rollover {
		if movie.Year != 2026 {
			t.Fatalf("year rollover retained a stale film: %+v", movie)
		}
	}
	if len(mergeYearMovies(merged, nil, time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC))) != 0 {
		t.Fatal("second year rollover retained old films")
	}
}

func TestMovieFeedFiltersStaleSnapshotAndCachesEmptyCatalog(t *testing.T) {
	s := testServer(t)
	s.moviesUpdated = time.Now()
	s.movies = []movieRelease{{ID: "old", Year: time.Now().UTC().Year() - 2}}
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("cached catalog unexpectedly fetched %s", r.URL)
		return nil, fmt.Errorf("offline")
	})}
	for _, movies := range [][]movieRelease{s.movies, {}} {
		s.movies = movies
		w := request(s, http.MethodGet, "/api/movies", "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"movies":[]`) {
			t.Fatalf("stale or empty catalog response: %d %s", w.Code, w.Body)
		}
	}
}

func TestMovieFeedKeepsPreviousCalendarYearOnFirstRefreshOfJanuary(t *testing.T) {
	s := testServer(t)
	s.multiSourceCatalog = false
	now := time.Date(2027, 1, 1, 6, 0, 0, 0, time.UTC)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "movies-api.accel.li":
			if r.URL.Query().Get("page") != "1" {
				return searchHTTPResponse(`{"status":"ok","data":{"movies":[]}}`), nil
			}
			return searchHTTPResponse(`{"status":"ok","data":{"movies":[
				{"imdb_code":"tt0000001","title":"New Year","year":2027,"torrents":[{"hash":"1111111111111111111111111111111111111111","date_uploaded":"2027-01-01 00:00:00"}]},
				{"imdb_code":"tt0000002","title":"Previous Year","year":2026,"torrents":[{"hash":"2222222222222222222222222222222222222222","date_uploaded":"2026-12-31 00:00:00"}]},
				{"imdb_code":"tt0000003","title":"Expired","year":2025,"torrents":[{"hash":"3333333333333333333333333333333333333333","date_uploaded":"2025-12-31 00:00:00"}]}
			]}}`), nil
		case "api.knaben.org":
			return searchHTTPResponse(`{"hits":[]}`), nil
		case "v3-cinemeta.strem.io":
			if strings.Contains(r.URL.Path, "tt0000001") {
				return searchHTTPResponse(`{"meta":{"released":"2027-01-01"}}`), nil
			}
			if strings.Contains(r.URL.Path, "tt0000002") {
				return searchHTTPResponse(`{"meta":{"released":"2026-12-31"}}`), nil
			}
			t.Errorf("stale film was enriched: %s", r.URL)
		}
		return nil, fmt.Errorf("unexpected host %q", r.URL.Host)
	})}

	movies, err := s.loadRecentMovies(t.Context(), now)
	if err != nil || len(movies) != 2 {
		t.Fatalf("unexpected January movie catalog: %v %+v", err, movies)
	}
	if movies[0].ID != "tt0000001" || movies[1].ID != "tt0000002" {
		t.Fatalf("unexpected movie order: %+v", movies)
	}
}

func TestMovieFeedRetainsPreviousYearWhenRefreshFindsNoNewMovies(t *testing.T) {
	s := testServer(t)
	s.movies = []movieRelease{{ID: "previous", Year: 2026, Published: "2026-12-31T00:00:00Z"}}
	s.moviesUpdated = time.Now()
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "movies-api.accel.li":
			return searchHTTPResponse(`{"status":"ok","data":{"movies":[]}}`), nil
		case "api.knaben.org":
			return searchHTTPResponse(`{"hits":[]}`), nil
		}
		return nil, fmt.Errorf("unexpected host %q", r.URL.Host)
	})}
	if got := mergeYearMovies(s.movies, nil, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)); len(got) != 1 || got[0].ID != "previous" {
		t.Fatalf("empty refresh pruned previous year: %+v", got)
	}
}

func TestKnabenMovieDiscoveryIncludesPreviousCalendarYear(t *testing.T) {
	s := testServer(t)
	now := time.Date(2027, 1, 1, 6, 0, 0, 0, time.UTC)
	var years []string
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.knaben.org":
			var body struct {
				Query string `json:"query"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			years = append(years, body.Query)
			if body.Query != "2026" {
				return searchHTTPResponse(`{"hits":[]}`), nil
			}
			return searchHTTPResponse(`{"hits":[{"title":"Previous Film.2026.1080p.WEB-DL","date":"2026-12-31T00:00:00Z","hash":"1111111111111111111111111111111111111111"}]}`), nil
		case "v3-cinemeta.strem.io":
			return searchHTTPResponse(`{"metas":[{"id":"tt0000001","name":"Previous Film","releaseInfo":"2026"}]}`), nil
		}
		return nil, fmt.Errorf("unexpected host %q", r.URL.Host)
	})}

	movies, err := s.loadRecentKnabenMovies(t.Context(), now)
	if err != nil || len(movies) != 1 || movies[0].Year != 2026 || movies[0].ID != "tt0000001" {
		t.Fatalf("previous-year Knaben discovery failed: %v %+v", err, movies)
	}
	if strings.Join(years, ",") != "2027,2026" {
		t.Fatalf("unexpected Knaben years: %v", years)
	}
}
