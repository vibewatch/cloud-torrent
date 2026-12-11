package server

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

type rateScheduleSettings struct {
	Enabled           bool   `json:"enabled,omitempty"`
	StartTime         string `json:"startTime,omitempty"`         // "HH:MM" 24-hour local time
	EndTime           string `json:"endTime,omitempty"`           // "HH:MM" 24-hour local time (supports overnight wrap)
	DaysOfWeek        []int  `json:"daysOfWeek,omitempty"`        // 0=Sun..6=Sat; empty means every day
	DownloadRateLimit int64  `json:"downloadRateLimit,omitempty"` // bytes/s (0 = unlimited)
	UploadRateLimit   int64  `json:"uploadRateLimit,omitempty"`   // bytes/s (0 = unlimited)
}

type rateLimitRuntimeState struct {
	Scheduled         bool   `json:"scheduled"`
	Active            bool   `json:"active"`
	Window            string `json:"window,omitempty"`
	DownloadRateLimit int64  `json:"downloadRateLimit"`
	UploadRateLimit   int64  `json:"uploadRateLimit"`
}

type networkStatusResponse struct {
	P2P              engine.P2PStats       `json:"p2p"`
	RateLimit        rateLimitRuntimeState `json:"rateLimit"`
	TrackersHealthy  int                   `json:"trackersHealthy"`
	TrackersTotal    int                   `json:"trackersTotal"`
	ProvidersHealthy int                   `json:"providersHealthy"`
	ProvidersTotal   int                   `json:"providersTotal"`
	GeneratedAt      string                `json:"generatedAt"`
}

func parseClockMinutes(raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	hStr, mStr, ok := strings.Cut(raw, ":")
	if !ok || len(hStr) == 0 || len(mStr) != 2 {
		return 0, false
	}
	h, errH := strconv.Atoi(hStr)
	m, errM := strconv.Atoi(mStr)
	if errH != nil || errM != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func validateRateSchedule(in rateScheduleSettings) (rateScheduleSettings, error) {
	out := in
	out.StartTime = strings.TrimSpace(out.StartTime)
	out.EndTime = strings.TrimSpace(out.EndTime)
	if out.StartTime == "" {
		out.StartTime = "00:00"
	}
	if out.EndTime == "" {
		out.EndTime = "07:00"
	}
	if _, ok := parseClockMinutes(out.StartTime); !ok {
		return rateScheduleSettings{}, fmt.Errorf("invalid schedule start time %q (use HH:MM)", out.StartTime)
	}
	if _, ok := parseClockMinutes(out.EndTime); !ok {
		return rateScheduleSettings{}, fmt.Errorf("invalid schedule end time %q (use HH:MM)", out.EndTime)
	}
	if out.DownloadRateLimit < 0 || out.DownloadRateLimit > 1<<40 {
		return rateScheduleSettings{}, fmt.Errorf("invalid scheduled download rate limit %d", out.DownloadRateLimit)
	}
	if out.UploadRateLimit < 0 || out.UploadRateLimit > 1<<40 {
		return rateScheduleSettings{}, fmt.Errorf("invalid scheduled upload rate limit %d", out.UploadRateLimit)
	}
	if len(out.DaysOfWeek) > 0 {
		seen := make(map[int]struct{}, 7)
		cleaned := make([]int, 0, len(out.DaysOfWeek))
		for _, d := range out.DaysOfWeek {
			if d < 0 || d > 6 {
				return rateScheduleSettings{}, fmt.Errorf("invalid day of week %d (must be 0-6)", d)
			}
			if _, dup := seen[d]; !dup {
				seen[d] = struct{}{}
				cleaned = append(cleaned, d)
			}
		}
		slices.Sort(cleaned)
		out.DaysOfWeek = cleaned
	}
	return out, nil
}

// isRateScheduleActive reports whether now falls inside the configured local
// time window, properly handling overnight windows (e.g. 23:00 -> 07:00).
func isRateScheduleActive(sched rateScheduleSettings, now time.Time) bool {
	if !sched.Enabled {
		return false
	}
	startMin, okStart := parseClockMinutes(sched.StartTime)
	endMin, okEnd := parseClockMinutes(sched.EndTime)
	if !okStart || !okEnd || startMin == endMin {
		return false
	}
	curMin := now.Hour()*60 + now.Minute()
	dayAllowed := func(wd time.Weekday) bool {
		if len(sched.DaysOfWeek) == 0 {
			return true
		}
		return slices.Contains(sched.DaysOfWeek, int(wd))
	}
	if startMin < endMin {
		return curMin >= startMin && curMin < endMin && dayAllowed(now.Weekday())
	}
	// Overnight window: [startMin..24:00) on day D OR [00:00..endMin) on day D+1 (anchor day is D).
	if curMin >= startMin {
		return dayAllowed(now.Weekday())
	}
	if curMin < endMin {
		prevDay := (now.Weekday() + 6) % 7
		return dayAllowed(prevDay)
	}
	return false
}

func (s *Server) activeRateLimitStateAt(now time.Time) rateLimitRuntimeState {
	baseCfg := engine.Config{}
	if s.engine != nil {
		baseCfg = s.engine.Config()
	}
	sched := s.getIntegrations().RateSchedule
	active := isRateScheduleActive(sched, now)
	st := rateLimitRuntimeState{
		Scheduled:         sched.Enabled,
		Active:            active,
		DownloadRateLimit: baseCfg.DownloadRateLimit,
		UploadRateLimit:   baseCfg.UploadRateLimit,
	}
	if sched.Enabled && sched.StartTime != "" && sched.EndTime != "" {
		st.Window = sched.StartTime + "–" + sched.EndTime
	}
	if active {
		st.DownloadRateLimit = sched.DownloadRateLimit
		st.UploadRateLimit = sched.UploadRateLimit
	}
	return st
}

func (s *Server) activeRateLimitState() rateLimitRuntimeState {
	return s.activeRateLimitStateAt(time.Now())
}

// applyEffectiveRateLimits updates the running engine limiters based on whether
// the scheduled rate-limit window is currently active.
func (s *Server) applyEffectiveRateLimits() {
	if s.engine == nil {
		return
	}
	st := s.activeRateLimitState()
	curDL, curUL := s.engine.EffectiveRateLimits()
	if curDL != st.DownloadRateLimit || curUL != st.UploadRateLimit {
		s.engine.SetEffectiveRateLimits(st.DownloadRateLimit, st.UploadRateLimit)
	}
}

func (s *Server) runRateScheduleWorker(ctx context.Context) {
	s.applyEffectiveRateLimits()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.applyEffectiveRateLimits()
		}
	}
}

func (s *Server) networkStatusSnapshot() networkStatusResponse {
	resp := networkStatusResponse{
		RateLimit:   s.activeRateLimitState(),
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if s.engine != nil {
		resp.P2P = s.engine.P2PStats()
	}
	s.trackerHealthMu.Lock()
	resp.TrackersTotal = len(s.trackerMetrics)
	for _, rec := range s.trackerMetrics {
		if rec.Samples > 0 && rec.ConsecutiveFailures == 0 && rec.Reliability >= 0.4 {
			resp.TrackersHealthy++
		}
	}
	s.trackerHealthMu.Unlock()

	s.providerHealthMu.Lock()
	resp.ProvidersTotal = len(s.providerMetrics)
	for _, rec := range s.providerMetrics {
		if rec.Samples > 0 && rec.ConsecutiveFailures == 0 && rec.Reliability >= 0.4 {
			resp.ProvidersHealthy++
		}
	}
	s.providerHealthMu.Unlock()
	return resp
}

func (s *Server) serveNetworkStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	writeJSONResponse(w, http.StatusOK, s.networkStatusSnapshot())
}

func (s *Server) serveNetworkRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	started := false
	if s.engine != nil {
		started = s.engine.RefreshP2P()
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"started": started,
		"network": s.networkStatusSnapshot(),
	})
}
