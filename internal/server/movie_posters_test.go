package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMoviePosterFallbackAndReuse(t *testing.T) {
	for _, kind := range []string{"movie", "series"} {
		t.Run(kind, func(t *testing.T) {
			s := testServer(t)
			id := "tt0000001"
			release := movieRelease{ID: id, posterURL: "https://images.metahub.space/poster/small/" + id + "/img"}
			s.movies = []movieRelease{release}
			if kind == "series" {
				release.ID += ":4:2"
				s.series = []movieRelease{release}
			}
			primary, lookups, images := 0, 0, 0
			response := func(status int, body, contentType string) *http.Response {
				return &http.Response{StatusCode: status,
					Header: http.Header{"Content-Type": []string{contentType}},
					Body:   io.NopCloser(strings.NewReader(body))}
			}
			s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host {
				case "images.metahub.space":
					primary++
					return response(http.StatusBadGateway, "offline", "text/plain"), nil
				case "movies-api.accel.li":
					lookups++
					if r.URL.Query().Get("query_term") != id {
						t.Fatalf("incorrect movie lookup: %s", r.URL)
					}
					return response(200, `{"status":"ok","data":{"movies":[{"imdb_code":"tt0000001","medium_cover_image":"https://yts.gg/cover.jpg"}]}}`, "application/json"), nil
				case "yts.gg":
					result := response(http.StatusMovedPermanently, "", "text/plain")
					result.Header.Set("Location", "https://img.yts.gg/cover.jpg")
					return result, nil
				case "api.tvmaze.com":
					if r.URL.Path == "/lookup/shows" {
						lookups++
						if r.URL.Query().Get("imdb") != id {
							t.Fatalf("episode identity was not reduced to its show: %s", r.URL)
						}
						result := response(http.StatusMovedPermanently, "", "text/plain")
						result.Header.Set("Location", "https://api.tvmaze.com/shows/1")
						return result, nil
					}
					return response(200, `{"externals":{"imdb":"tt0000001"},"image":{"medium":"https://static.tvmaze.com/cover.jpg"}}`, "application/json"), nil
				case "img.yts.gg", "static.tvmaze.com":
					images++
					return response(200, "cover fixture", "image/jpeg"), nil
				default:
					return nil, fmt.Errorf("unexpected poster host %q", r.URL.Host)
				}
			})}
			for range 2 {
				w := request(s, http.MethodGet, "/api/movies/poster?id="+release.ID+"&kind="+kind, "")
				source := "YTS"
				if kind == "series" {
					source = "TVmaze"
				}
				if w.Code != 200 || w.Body.String() != "cover fixture" || w.Header().Get("Content-Type") != "image/jpeg" ||
					w.Header().Get("X-Poster-Source") != source || w.Header().Get("Cache-Control") != "public, max-age=86400" {
					t.Fatalf("fallback failed: status=%d headers=%v body=%q", w.Code, w.Header(), w.Body)
				}
			}
			if primary != 1 || lookups != 1 || images != 1 {
				t.Fatalf("working cover was not cached and reused: primary=%d lookups=%d images=%d", primary, lookups, images)
			}
			restarted := &Server{
				ConfigPath: s.ConfigPath,
				movies:     s.movies,
				series:     s.series,
				static:     http.NotFoundHandler(),
				remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					t.Fatalf("disk-cached poster contacted upstream after restart: %s", r.URL)
					return nil, fmt.Errorf("offline")
				})},
			}
			w := request(restarted, http.MethodGet, "/api/movies/poster?id="+release.ID+"&kind="+kind, "")
			if w.Code != 200 || w.Body.String() != "cover fixture" {
				t.Fatalf("disk-cached poster did not survive restart: %d %q", w.Code, w.Body.String())
			}
		})
	}
}

func TestProviderHostCooldownSkipsRepeatedTransportTimeouts(t *testing.T) {
	s := testServer(t)
	var deadCalls atomic.Int32
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "images.metahub.space" {
			deadCalls.Add(1)
			return nil, fmt.Errorf("dns timeout")
		}
		if r.URL.Host == "movies-api.accel.li" {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"status":"ok","data":{"movies":[{"imdb_code":"tt0000009","medium_cover_image":"https://img.yts.gg/9.jpg"}]}}`))}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"image/jpeg"}},
			Body: io.NopCloser(strings.NewReader("jpeg-bytes"))}, nil
	})}
	for i := 1; i <= 5; i++ {
		id := fmt.Sprintf("tt%07d", i)
		s.movies = append(s.movies, movieRelease{ID: id, posterURL: "https://images.metahub.space/poster/small/" + id + "/img"})
		_, _, _ = s.fetchMoviePoster(context.Background(), id, "movie", "https://images.metahub.space/poster/small/"+id+"/img")
	}
	if deadCalls.Load() != providerFailureThreshold {
		t.Fatalf("expected dead host skipped after %d transport failures, got %d calls", providerFailureThreshold, deadCalls.Load())
	}
}

func TestPosterFallbackRejectsWrongIdentityAndUntrustedImageURLs(t *testing.T) {
	for _, kind := range []string{"movie", "series"} {
		for _, invalid := range []string{"identity", "url"} {
			t.Run(kind+"/"+invalid, func(t *testing.T) {
				s := testServer(t)
				id, image := "tt0000001", "https://static.tvmaze.com/cover.jpg"
				if kind == "movie" {
					image = "https://img.yts.gg/cover.jpg"
				}
				if invalid == "identity" {
					id = "tt0000002"
				} else {
					image = "https://127.0.0.1/cover.jpg"
				}
				s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if r.URL.Host != "api.tvmaze.com" && r.URL.Host != "movies-api.accel.li" && r.URL.Host != "v3.sg.media-imdb.com" {
						t.Fatalf("lookup escaped the provider allowlist: %s", r.URL)
					}
					var value any
					switch r.URL.Host {
					case "v3.sg.media-imdb.com":
						imdbImg := "https://m.media-amazon.com/images/M/test._V1_.jpg"
						if invalid == "url" {
							imdbImg = "https://127.0.0.1/cover.jpg"
						}
						value = map[string]any{"d": []map[string]any{{
							"id": id, "i": map[string]string{"imageUrl": imdbImg},
						}}}
					case "api.tvmaze.com":
						value = map[string]any{"externals": map[string]string{"imdb": id}, "image": map[string]string{"medium": image}}
					default:
						value = map[string]any{"status": "ok", "data": map[string]any{"movies": []map[string]string{{
							"imdb_code": id, "medium_cover_image": image,
						}}}}
					}
					data, err := json.Marshal(value)
					if err != nil {
						t.Fatal(err)
					}
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}},
						Body: io.NopCloser(strings.NewReader(string(data)))}, nil
				})}
				if _, err := s.lookupPosterFallback(context.Background(), "tt0000001", kind); err == nil {
					t.Fatal("accepted an unrelated title or an untrusted image URL")
				}
			})
		}
	}
}

func TestCanceledPosterDoesNotStartFallbackLookup(t *testing.T) {
	s := testServer(t)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("canceled poster requested %s", r.URL)
		return nil, context.Canceled
	})}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := s.fetchMoviePoster(ctx, "tt0000001", "movie", "https://images.metahub.space/cover.jpg")
	if err != context.Canceled {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if len(s.posterFallbacks) != 0 || len(s.providerSlots) != 0 {
		t.Fatal("canceled request retained fallback state or provider capacity")
	}
}

func TestCatalogCollectionLeavesCapacityForInteractivePosters(t *testing.T) {
	s := testServer(t)
	started := make(chan struct{}, maxProviderRequests)
	finish := make(chan struct{})
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), catalogProviderRequest{}, true))
	var workers sync.WaitGroup
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "catalog.example" {
			started <- struct{}{}
			select {
			case <-finish:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"image/jpeg"}},
			Body: io.NopCloser(strings.NewReader("cover fixture"))}, nil
	})}
	defer func() {
		cancel()
		close(finish)
		workers.Wait()
		if len(s.providerSlots) != 0 || len(s.catalogProviderSlots) != 0 {
			t.Error("provider capacity leaked after collection cancellation")
		}
	}()
	for range maxProviderRequests {
		workers.Go(func() {
			_, _, _, _ = s.fetchProviderData(ctx, "https://catalog.example/feed", 1024, "catalog.example")
		})
	}
	for range maxCatalogProviderRequests {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("catalog requests did not reach their budget")
		}
	}
	foreground, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	data, _, err := s.fetchMoviePoster(foreground, "tt0000001", "movie", "https://images.metahub.space/cover.jpg")
	if err != nil || string(data) != "cover fixture" {
		t.Fatalf("background collection starved an interactive cover: %q %v", data, err)
	}
	if len(s.providerSlots) != maxCatalogProviderRequests || len(s.catalogProviderSlots) != maxCatalogProviderRequests {
		t.Fatal("catalog requests exceeded the reserved background budget")
	}
}

func TestConcurrentMoviePostersCoalesceAndReferenceCountCancellation(t *testing.T) {
	s := testServer(t)
	var upstream atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if upstream.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"image/jpeg"}},
				Body: io.NopCloser(strings.NewReader("shared-cover"))}, nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})}

	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()

	type posterResult struct {
		data []byte
		err  error
	}
	res1 := make(chan posterResult, 1)
	res2 := make(chan posterResult, 1)
	go func() {
		data, _, err := s.fetchMoviePoster(ctx1, "tt0057765:0:1", "series", "https://images.metahub.space/cover.jpg")
		res1 <- posterResult{data, err}
	}()
	<-started
	go func() {
		data, _, err := s.fetchMoviePoster(ctx2, "tt0057765:0:2", "series", "https://images.metahub.space/cover.jpg")
		res2 <- posterResult{data, err}
	}()
	// Wait until the second caller joins the shared flight, then cancel the first caller.
	deadline := time.Now().Add(time.Second)
	for {
		s.posterMu.Lock()
		waiters := 0
		for _, flight := range s.posterFlights {
			waiters = flight.waiters
		}
		s.posterMu.Unlock()
		if waiters == 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel1()
	if r := <-res1; r.err != context.Canceled {
		t.Fatalf("first canceled caller returned %v", r.err)
	}
	close(release)
	if r := <-res2; r.err != nil || string(r.data) != "shared-cover" {
		t.Fatalf("second caller lost coalesced poster: %q %v", r.data, r.err)
	}
	if upstream.Load() != 1 {
		t.Fatalf("expected 1 upstream fetch for concurrent callers, got %d", upstream.Load())
	}
}

func TestStoredMediaLibraryMoviePosterWithoutKindParam(t *testing.T) {
	s := testServer(t)
	s.mediaLibrary = &mediaLibraryManager{
		items: map[string]mediaLibraryItem{
			"movie-item": {
				ID:        "movie-item",
				Catalog:   movieRelease{ID: "tt9876543", Kind: "movie"},
				PosterURL: "https://images.metahub.space/poster/small/tt9876543/img",
			},
		},
	}

	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "images.metahub.space" {
			return nil, fmt.Errorf("unexpected host %q", r.URL.Host)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
			Body:       io.NopCloser(strings.NewReader("stored-movie-cover")),
		}, nil
	})}

	w := request(s, http.MethodGet, "/api/movies/poster?id=tt9876543", "")
	if w.Code != http.StatusOK || w.Body.String() != "stored-movie-cover" {
		t.Fatalf("stored movie poster without kind param failed: status=%d body=%q", w.Code, w.Body.String())
	}
}

func TestCanceledPosterFlightDoesNotEvictReplacementFlight(t *testing.T) {
	s := testServer(t)
	var upstream atomic.Int32
	flight1Started := make(chan struct{})
	flight1Release := make(chan struct{})
	flight2Started := make(chan struct{})
	flight2Release := make(chan struct{})

	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		n := upstream.Add(1)
		switch n {
		case 1:
			close(flight1Started)
			<-flight1Release
			return nil, context.Canceled
		case 2:
			close(flight2Started)
			<-flight2Release
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
				Body:       io.NopCloser(strings.NewReader("replacement-cover")),
			}, nil
		default:
			t.Errorf("unexpected duplicate upstream poster fetch #%d", n)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
				Body:       io.NopCloser(strings.NewReader("duplicate-cover")),
			}, nil
		}
	})}

	ctx1, cancel1 := context.WithCancel(context.Background())
	res1 := make(chan error, 1)
	go func() {
		_, _, err := s.fetchMoviePoster(ctx1, "tt1234567", "movie", "https://images.metahub.space/race.jpg")
		res1 <- err
	}()
	<-flight1Started
	cancel1()
	if err := <-res1; !errors.Is(err, context.Canceled) {
		t.Fatalf("flight 1 err = %v, want context.Canceled", err)
	}

	// Start replacement flight 2 while flight 1's goroutine is still blocked in transport.
	res2 := make(chan []byte, 1)
	go func() {
		data, _, err := s.fetchMoviePoster(context.Background(), "tt1234567", "movie", "https://images.metahub.space/race.jpg")
		if err != nil {
			t.Errorf("flight 2 err = %v", err)
		}
		res2 <- data
	}()
	<-flight2Started

	// Let flight 1 finish and run its cleanup; it must NOT delete flight 2 from s.posterFlights.
	close(flight1Release)
	time.Sleep(30 * time.Millisecond)

	// A third caller must coalesce onto flight 2 instead of launching upstream fetch #3.
	res3 := make(chan []byte, 1)
	go func() {
		data, _, err := s.fetchMoviePoster(context.Background(), "tt1234567", "movie", "https://images.metahub.space/race.jpg")
		if err != nil {
			t.Errorf("flight 3 err = %v", err)
		}
		res3 <- data
	}()
	time.Sleep(30 * time.Millisecond)
	close(flight2Release)

	if got := string(<-res2); got != "replacement-cover" {
		t.Fatalf("flight 2 data = %q, want replacement-cover", got)
	}
	if got := string(<-res3); got != "replacement-cover" {
		t.Fatalf("flight 3 data = %q, want replacement-cover", got)
	}
	if got := upstream.Load(); got != 2 {
		t.Fatalf("expected exactly 2 upstream fetches, got %d", got)
	}
}


func TestMoviePosterIMDbFallbackAndResize(t *testing.T) {
	s := testServer(t)
	s.movies = []movieRelease{{
		ID:        "tt31050594",
		Kind:      "movie",
		posterURL: "https://images.metahub.space/poster/small/tt31050594/img",
	}}
	var gotImagePath string
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "images.metahub.space":
			return nil, fmt.Errorf("connect timeout")
		case "v3.sg.media-imdb.com":
			if r.URL.Path != "/suggestion/t/tt31050594.json" {
				t.Fatalf("unexpected IMDb suggestion path: %s", r.URL.Path)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"d":[{"id":"tt31050594","i":{"imageUrl":"https://m.media-amazon.com/images/M/MV5BTEST._V1_.jpg"}}]}`,
				)),
			}, nil
		case "m.media-amazon.com":
			gotImagePath = r.URL.Path
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
				Body:       io.NopCloser(strings.NewReader("imdb-jpeg")),
			}, nil
		default:
			return nil, fmt.Errorf("unexpected host %q", r.URL.Host)
		}
	})}
	w := request(s, http.MethodGet, "/api/movies/poster?id=tt31050594&kind=movie", "")
	if w.Code != http.StatusOK || w.Body.String() != "imdb-jpeg" || w.Header().Get("X-Poster-Source") != "IMDb" {
		t.Fatalf("IMDb fallback failed: status=%d source=%q body=%q", w.Code, w.Header().Get("X-Poster-Source"), w.Body.String())
	}
	if gotImagePath != "/images/M/MV5BTEST._V1_SX500.jpg" {
		t.Fatalf("expected resized IMDb thumbnail path, got %q", gotImagePath)
	}
}

func TestSeriesPosterFallsThroughTVmazeToIMDb(t *testing.T) {
	s := testServer(t)
	s.series = []movieRelease{{
		ID:        "tt39443176:1:1",
		Kind:      "series",
		posterURL: "https://images.metahub.space/poster/small/tt39443176/img",
	}}
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "images.metahub.space":
			return nil, fmt.Errorf("connect timeout")
		case "api.tvmaze.com":
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{}`)),
			}, nil
		case "v3.sg.media-imdb.com":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"d":[{"id":"tt39443176","i":{"imageUrl":"https://m.media-amazon.com/images/M/SERIES._V1_.jpg"}}]}`,
				)),
			}, nil
		case "m.media-amazon.com":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
				Body:       io.NopCloser(strings.NewReader("series-imdb-jpeg")),
			}, nil
		default:
			return nil, fmt.Errorf("unexpected host %q", r.URL.Host)
		}
	})}
	w := request(s, http.MethodGet, "/api/movies/poster?id=tt39443176:1:1&kind=series", "")
	if w.Code != http.StatusOK || w.Body.String() != "series-imdb-jpeg" || w.Header().Get("X-Poster-Source") != "IMDb" {
		t.Fatalf("series IMDb fallthrough failed: status=%d source=%q body=%q", w.Code, w.Header().Get("X-Poster-Source"), w.Body.String())
	}
}

func TestMoviePosterYTSDomainMigrationAndEmptyPrimaryFallback(t *testing.T) {
	s := testServer(t)
	s.movies = []movieRelease{{
		ID:   "tt50307351",
		Kind: "movie",
		// Empty posterURL simulates a catalog entry whose primary source had no cover.
	}}
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "v3.sg.media-imdb.com":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"d":[]}`)),
			}, nil
		case "movies-api.accel.li":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"status":"ok","data":{"movies":[{"imdb_code":"tt50307351","medium_cover_image":"https://yts.pw/cover.jpg"}]}}`,
				)),
			}, nil
		case "yts.pw":
			return &http.Response{
				StatusCode: http.StatusMovedPermanently,
				Header:     http.Header{"Location": []string{"https://img.yts.pw/cover.jpg"}},
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		case "img.yts.pw":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
				Body:       io.NopCloser(strings.NewReader("yts-pw-jpeg")),
			}, nil
		default:
			return nil, fmt.Errorf("unexpected host %q", r.URL.Host)
		}
	})}
	w := request(s, http.MethodGet, "/api/movies/poster?id=tt50307351&kind=movie", "")
	if w.Code != http.StatusOK || w.Body.String() != "yts-pw-jpeg" || w.Header().Get("X-Poster-Source") != "YTS" {
		t.Fatalf("yts.pw empty-primary fallback failed: status=%d source=%q body=%q", w.Code, w.Header().Get("X-Poster-Source"), w.Body.String())
	}
	// Unknown IDs not in catalog must still return 404.
	w = request(s, http.MethodGet, "/api/movies/poster?id=tt99999999&kind=movie", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown IMDb ID returned %d, want 404", w.Code)
	}
}

func TestProviderHostExponentialCooldownAndExplicitTestBypass(t *testing.T) {
	if got := providerCooldownForFailures(providerFailureThreshold); got != 2*time.Minute {
		t.Fatalf("first cooldown = %s, want 2m", got)
	}
	if got := providerCooldownForFailures(providerFailureThreshold + 2); got != 8*time.Minute {
		t.Fatalf("third backoff cooldown = %s, want 8m", got)
	}
	if got := providerCooldownForFailures(87); got != providerCooldownMax {
		t.Fatalf("capped cooldown = %s, want %s", got, providerCooldownMax)
	}

	s := testServer(t)
	var healthy atomic.Bool
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if !healthy.Load() {
			return nil, fmt.Errorf("connection reset by firewall")
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"Response":"True","Title":"The Matrix"}`)),
		}, nil
	})}

	for range providerFailureThreshold {
		_, err := s.fetchProviderBytes(context.Background(), "https://www.omdbapi.com/?apikey=test&i=tt0133093", 64<<10, "www.omdbapi.com")
		if err == nil {
			t.Fatal("expected failure while host is blocked")
		}
	}
	if !s.providerHostCoolingDown("www.omdbapi.com") {
		t.Fatal("expected www.omdbapi.com to enter cooldown after threshold failures")
	}

	// Host recovers while still in cooldown: normal background fetch stays gated,
	// whereas explicit /api/integrations/test bypasses cooldown and clears it on success!
	healthy.Store(true)
	if _, err := s.fetchProviderBytes(context.Background(), "https://www.omdbapi.com/?apikey=test&i=tt0133093", 64<<10, "www.omdbapi.com"); err == nil {
		t.Fatal("expected normal fetch to stay gated during active cooldown")
	}
	w := request(s, http.MethodPost, "/api/integrations/test", `{"provider":"omdb","apiKey":"test"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected explicit integrations test to bypass cooldown and succeed, got %d: %s", w.Code, w.Body.String())
	}
	if s.providerHostCoolingDown("www.omdbapi.com") {
		t.Fatal("expected successful explicit test to clear host cooldown")
	}
}

func TestMediaLibraryPosterFallbackWithoutPrimaryURL(t *testing.T) {
	s := testServer(t)
	s.mediaLibrary = &mediaLibraryManager{
		items: map[string]mediaLibraryItem{
			"media-lib-no-poster": {
				ID:        "media-lib-no-poster",
				Catalog:   movieRelease{ID: "tt60405060", Kind: "movie", Name: "Stored Without Poster"},
				PosterURL: "",
			},
		},
	}

	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "v3.sg.media-imdb.com":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"d":[{"id":"tt60405060","i":{"imageUrl":"https://m.media-amazon.com/images/M/LIBCOVER._V1_.jpg"}}]}`,
				)),
			}, nil
		case "m.media-amazon.com":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
				Body:       io.NopCloser(strings.NewReader("media-library-imdb-jpeg")),
			}, nil
		default:
			return nil, fmt.Errorf("unexpected host %q", r.URL.Host)
		}
	})}

	w := request(s, http.MethodGet, "/api/movies/poster?id=tt60405060&kind=movie", "")
	if w.Code != http.StatusOK || w.Body.String() != "media-library-imdb-jpeg" || w.Header().Get("X-Poster-Source") != "IMDb" {
		t.Fatalf("media library empty-poster IMDb fallback failed: status=%d source=%q body=%q", w.Code, w.Header().Get("X-Poster-Source"), w.Body.String())
	}
}



