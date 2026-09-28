package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type refreshProviders struct {
	moviesFailed, seriesFailed atomic.Bool
	movieRequests              atomic.Int64
	seriesRequests             atomic.Int64
	gate                       <-chan struct{}
}

func refreshTestServer(t *testing.T, providers *refreshProviders) *Server {
	t.Helper()
	s := &Server{CatalogPath: filepath.Join(t.TempDir(), "catalog.json")}
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "movies-api.accel.li":
			providers.movieRequests.Add(1)
			if providers.gate != nil {
				select {
				case <-providers.gate:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			}
			if providers.moviesFailed.Load() {
				return nil, errors.New("private provider failure")
			}
			return searchHTTPResponse(`{"status":"ok","data":{"movies":[]}}`), nil
		case "api.knaben.org":
			if providers.moviesFailed.Load() {
				return nil, errors.New("private provider failure")
			}
			return searchHTTPResponse(`{"hits":[]}`), nil
		case "eztvx.to":
			providers.seriesRequests.Add(1)
			if providers.seriesFailed.Load() {
				return nil, errors.New("private provider failure")
			}
			return searchHTTPResponse(`{"torrents":[]}`), nil
		default:
			return nil, errors.New("unexpected test provider")
		}
	})}
	return s
}

func waitCatalog(t *testing.T, s *Server, ready func(catalogRefreshState) bool) catalogRefreshState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state := s.catalogRefreshStatus()
		if ready(state) {
			return state
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("catalog state did not converge: %+v", s.catalogRefreshStatus())
	return catalogRefreshState{}
}

func startCatalogWorker(t *testing.T, s *Server, delay func(int) time.Duration) (context.CancelFunc, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runCatalogRefresh(ctx, delay)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("catalog worker did not stop")
		}
	})
	return cancel, done
}

func TestCatalogRefreshCoalescesAndRateLimits(t *testing.T) {
	gate := make(chan struct{})
	providers := &refreshProviders{gate: gate}
	s := refreshTestServer(t, providers)
	startCatalogWorker(t, s, releaseCatalogRetryDelay)
	waitCatalog(t, s, func(state catalogRefreshState) bool {
		return state.Running && providers.movieRequests.Load() == 1 && providers.seriesRequests.Load() == 1
	})
	var requests sync.WaitGroup
	for range 12 {
		requests.Go(func() {
			w := request(s, "POST", "/api/catalog/refresh", "")
			if w.Code != 202 || w.Header().Get("Content-Type") != "application/json" {
				t.Errorf("running requests should coalesce: %d %s", w.Code, w.Body)
			}
		})
	}
	requests.Wait()
	close(gate)
	finished := waitCatalog(t, s, func(state catalogRefreshState) bool { return !state.Running && state.Outcome == "ok" })
	if providers.movieRequests.Load() != 1 || finished.Queued || finished.NextAttemptAt.Sub(finished.FinishedAt) != 24*time.Hour {
		t.Fatalf("duplicate work or incorrect normal schedule: %+v", finished)
	}
	if w := request(s, "POST", "/api/catalog/refresh", ""); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("manual cooldown was not enforced")
	}
	s.catalogScheduleMu.Lock()
	s.catalogRefreshState.NextManualAt = time.Now().Add(-time.Second)
	s.catalogScheduleMu.Unlock()
	r := httptest.NewRequest("POST", "/api/catalog/refresh", nil)
	ctx, cancel := context.WithCancel(r.Context())
	r = r.WithContext(ctx)
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	cancel()
	if w.Code != 202 {
		t.Fatalf("manual refresh was not queued: %d %s", w.Code, w.Body)
	}
	waitCatalog(t, s, func(state catalogRefreshState) bool {
		return !state.Running && state.FinishedAt.After(finished.FinishedAt)
	})
	if providers.movieRequests.Load() != 2 {
		t.Fatal("manual refresh did not survive its request's cancellation")
	}
}

func TestCatalogRefreshFailureRetainsSnapshotsAndSchedulesRetry(t *testing.T) {
	for _, failure := range []string{"both", "movies", "series", "persistence"} {
		t.Run(failure, func(t *testing.T) {
			providers := &refreshProviders{}
			providers.moviesFailed.Store(failure == "both" || failure == "movies")
			providers.seriesFailed.Store(failure == "both" || failure == "series")
			s := refreshTestServer(t, providers)
			if failure == "persistence" {
				s.CatalogPath = t.TempDir()
			}
			old := time.Now().UTC().Add(-48 * time.Hour)
			s.moviesUpdated, s.seriesUpdated = old, old
			s.movies = []movieRelease{{ID: "stored-movie", Name: "Stored movie", Year: time.Now().UTC().Year()}}
			s.series = []movieRelease{{ID: "stored-series", Name: "Stored series", Published: time.Now().UTC().Format(time.RFC3339)}}
			startCatalogWorker(t, s, releaseCatalogRetryDelay)
			state := waitCatalog(t, s, func(state catalogRefreshState) bool { return !state.FinishedAt.IsZero() })
			expected := "partial"
			if failure == "both" || failure == "persistence" {
				expected = "error"
			}
			if state.Outcome != expected || state.Message == "" || state.NextAttemptAt.Sub(state.FinishedAt) != 15*time.Minute {
				t.Fatalf("missing failure recovery: %+v", state)
			}
			s.moviesMu.Lock()
			defer s.moviesMu.Unlock()
			if providers.moviesFailed.Load() && (len(s.movies) != 1 || !s.moviesUpdated.Equal(old)) ||
				providers.seriesFailed.Load() && (len(s.series) != 1 || !s.seriesUpdated.Equal(old)) {
				t.Fatal("provider outage discarded a last-known-good catalog")
			}
		})
	}
}

func TestCatalogRefreshAutomaticallyRecovers(t *testing.T) {
	providers := &refreshProviders{}
	providers.moviesFailed.Store(true)
	providers.seriesFailed.Store(true)
	s := refreshTestServer(t, providers)
	startCatalogWorker(t, s, func(failures int) time.Duration {
		if failures > 0 {
			return 50 * time.Millisecond
		}
		return 24 * time.Hour
	})
	waitCatalog(t, s, func(state catalogRefreshState) bool { return state.Outcome == "error" })
	providers.moviesFailed.Store(false)
	providers.seriesFailed.Store(false)
	state := waitCatalog(t, s, func(state catalogRefreshState) bool { return state.Outcome == "ok" })
	if providers.movieRequests.Load() < 2 || state.NextAttemptAt.Sub(state.FinishedAt) != 24*time.Hour {
		t.Fatal("automatic retry did not recover and restore daily cadence")
	}
	for failures, want := range []time.Duration{24 * time.Hour, 15 * time.Minute, 30 * time.Minute, time.Hour, time.Hour} {
		if got := releaseCatalogRetryDelay(failures); got != want {
			t.Fatalf("backoff %d = %s, want %s", failures, got, want)
		}
	}
}

func TestCatalogRefreshShutdownAndColdReadDeduplication(t *testing.T) {
	providers := &refreshProviders{gate: make(chan struct{})}
	s := refreshTestServer(t, providers)
	cancel, done := startCatalogWorker(t, s, releaseCatalogRetryDelay)
	waitCatalog(t, s, func(state catalogRefreshState) bool { return state.Running && providers.movieRequests.Load() == 1 })
	for _, endpoint := range []string{"/api/movies", "/api/series"} {
		if w := request(s, "GET", endpoint, ""); w.Code != 502 {
			t.Fatalf("cold read should not start another collector: %s %d", endpoint, w.Code)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not cancel collection")
	}
	if s.catalogRefreshStatus().Available || s.catalogRefreshStatus().Outcome != "canceled" {
		t.Fatal("stopped collector still reports available")
	}
	if w := request(s, "POST", "/api/catalog/refresh", ""); w.Code != 503 {
		t.Fatal("stopped worker accepted a new refresh")
	}
}

func TestCatalogRefreshRetriesPendingSaveDuringProviderOutage(t *testing.T) {
	providers := &refreshProviders{}
	providers.moviesFailed.Store(true)
	providers.seriesFailed.Store(true)
	s := refreshTestServer(t, providers)
	target := s.CatalogPath
	s.movies = []movieRelease{{ID: "retained", Name: "Retained update", Year: time.Now().UTC().Year()}}
	s.series = []movieRelease{}
	s.CatalogPath = t.TempDir()
	if err := s.saveReleaseCatalog(); err == nil || !s.catalogSavePending {
		t.Fatal("failed catalog save was not tracked")
	}
	s.CatalogPath = target
	result := s.refreshReleaseCatalog(t.Context())
	if result.movies == nil || result.series == nil || result.persistence != nil || s.catalogSavePending {
		t.Fatalf("storage recovery depended on provider recovery: %+v", result)
	}
	restarted := &Server{CatalogPath: target}
	if err := restarted.loadReleaseCatalog(); err != nil || len(restarted.movies) != 1 || restarted.movies[0].ID != "retained" {
		t.Fatalf("pending update was not recovered on disk: %v", err)
	}
}

func TestCatalogRefreshAuthenticationAndMethods(t *testing.T) {
	s := refreshTestServer(t, &refreshProviders{})
	s.Auth = "user:password"
	if w := request(s, "GET", "/api/catalog/refresh", ""); w.Code != 401 {
		t.Fatal("refresh diagnostics leaked without auth")
	}
	for _, method := range []string{"GET", "POST", "DELETE"} {
		r := httptest.NewRequest(method, "/api/catalog/refresh", nil)
		r.SetBasicAuth("user", "password")
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		switch method {
		case "GET":
			var state catalogRefreshState
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &state) != nil || state.Available {
				t.Fatal("invalid inactive status")
			}
		case "POST":
			if w.Code != 503 {
				t.Fatal("inactive collector accepted work")
			}
		case "DELETE":
			if w.Code != 405 {
				t.Fatal("unsupported method accepted")
			}
		}
	}
	r := httptest.NewRequest("POST", "/api/catalog/refresh", nil)
	r.SetBasicAuth("user", "password")
	r.Header.Set("Origin", "https://untrusted.invalid")
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("cross-origin refresh accepted")
	}
}
