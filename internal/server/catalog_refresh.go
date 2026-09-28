package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"
)

const catalogManualInterval = 5 * time.Minute

type catalogRefreshState struct {
	Available     bool      `json:"available"`
	Running       bool      `json:"running"`
	Queued        bool      `json:"queued"`
	StartedAt     time.Time `json:"startedAt,omitzero"`
	FinishedAt    time.Time `json:"finishedAt,omitzero"`
	NextAttemptAt time.Time `json:"nextAttemptAt,omitzero"`
	NextManualAt  time.Time `json:"nextManualAt,omitzero"`
	Outcome       string    `json:"outcome"`
	Message       string    `json:"message,omitempty"`
}

type catalogRefreshResult struct {
	movies, series, persistence error
}

func (result catalogRefreshResult) err() error {
	return errors.Join(result.movies, result.series, result.persistence)
}

func (result catalogRefreshResult) summary() (string, string) {
	switch {
	case result.persistence != nil:
		return "error", "The updated catalog could not be saved. Automatic retry is scheduled."
	case result.movies != nil && result.series != nil:
		return "error", "Catalog sources are unavailable. Existing releases are retained; automatic retry is scheduled."
	case result.movies != nil || result.series != nil:
		return "partial", "Some catalog sources are unavailable. Available updates were saved; automatic retry is scheduled."
	default:
		return "ok", ""
	}
}

func releaseCatalogRetryDelay(failures int) time.Duration {
	if failures == 0 {
		return releaseCatalogRefresh
	}
	return 15 * time.Minute * time.Duration(1<<min(failures-1, 2))
}

func (s *Server) catalogRefreshStatus() catalogRefreshState {
	s.catalogScheduleMu.Lock()
	defer s.catalogScheduleMu.Unlock()
	state := s.catalogRefreshState
	if s.catalogWorkerDone != nil {
		select {
		case <-s.catalogWorkerDone:
			state.Available = false
		default:
		}
	}
	return state
}

func (s *Server) runReleaseCatalog(ctx context.Context) {
	s.runCatalogRefresh(ctx, releaseCatalogRetryDelay)
}

func (s *Server) runCatalogRefresh(ctx context.Context, nextDelay func(int) time.Duration) {
	wake := make(chan traceContext, 1)
	s.catalogScheduleMu.Lock()
	s.catalogWake, s.catalogWorkerDone = wake, ctx.Done()
	s.catalogRefreshState.Available = true
	s.catalogRefreshState.NextAttemptAt = time.Now().UTC()
	s.catalogScheduleMu.Unlock()
	defer func() {
		s.catalogScheduleMu.Lock()
		s.catalogWake = nil
		s.catalogRefreshState.Available = false
		s.catalogRefreshState.Running, s.catalogRefreshState.Queued = false, false
		s.catalogRefreshState.NextAttemptAt = time.Time{}
		s.catalogScheduleMu.Unlock()
	}()
	timer := time.NewTimer(0)
	defer timer.Stop()
	failures := 0
	for {
		var trace traceContext
		select {
		case <-ctx.Done():
			return
		case trace = <-wake:
		case <-timer.C:
		}
		s.catalogScheduleMu.Lock()
		// A manual request and the timer can become ready together; consume both as one refresh.
		select {
		case trace = <-wake:
		default:
		}
		if ctx.Err() != nil {
			s.catalogScheduleMu.Unlock()
			return
		}
		now := time.Now().UTC()
		s.catalogRefreshState.Running, s.catalogRefreshState.Queued = true, false
		s.catalogRefreshState.StartedAt = now
		s.catalogRefreshState.NextManualAt = now.Add(catalogManualInterval)
		s.catalogRefreshState.NextAttemptAt = time.Time{}
		s.catalogScheduleMu.Unlock()

		result := s.refreshReleaseCatalog(context.WithValue(ctx, traceKey{}, trace))
		if result.err() != nil {
			failures = min(failures+1, 3)
		} else {
			failures = 0
		}
		delay := nextDelay(failures)
		s.catalogScheduleMu.Lock()
		s.catalogRefreshState.Running = false
		s.catalogRefreshState.FinishedAt = time.Now().UTC()
		s.catalogRefreshState.Outcome, s.catalogRefreshState.Message = result.summary()
		s.catalogRefreshState.NextAttemptAt = s.catalogRefreshState.FinishedAt.Add(delay)
		if ctx.Err() != nil {
			s.catalogRefreshState.Outcome, s.catalogRefreshState.Message = "canceled", ""
		}
		s.catalogScheduleMu.Unlock()
		if ctx.Err() != nil {
			return
		}
		timer.Reset(delay)
	}
}

func (s *Server) serveCatalogRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, s.catalogRefreshStatus())
		return
	}
	if r.Method != http.MethodPost {
		methodError(w, "GET, POST")
		return
	}
	s.catalogScheduleMu.Lock()
	state := s.catalogRefreshState
	available := state.Available && s.catalogWake != nil
	if s.catalogWorkerDone != nil {
		select {
		case <-s.catalogWorkerDone:
			available = false
		default:
		}
	}
	if !available {
		s.catalogScheduleMu.Unlock()
		http.Error(w, "Catalog refresh is unavailable. Try again shortly.", http.StatusServiceUnavailable)
		return
	}
	if !state.Running && !state.Queued {
		now := time.Now().UTC()
		if now.Before(state.NextManualAt) {
			s.catalogScheduleMu.Unlock()
			seconds := max(1, int((state.NextManualAt.Sub(now)+time.Second-1)/time.Second))
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			http.Error(w, "The catalog was checked recently. Please wait before checking again.", http.StatusTooManyRequests)
			return
		}
		s.catalogRefreshState.Queued = true
		s.catalogRefreshState.NextAttemptAt = now
		trace, _ := r.Context().Value(traceKey{}).(traceContext)
		s.catalogWake <- trace
		state = s.catalogRefreshState
	}
	s.catalogScheduleMu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, state)
}
