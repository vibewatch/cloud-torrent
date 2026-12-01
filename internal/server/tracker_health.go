package server

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

const (
	trackerHealthProbeInterval = 45 * time.Minute
	trackerHealthInitialDelay  = 5 * time.Second
)

type trackerHealthRecord struct {
	URL                 string  `json:"url"`
	Reliability         float64 `json:"reliability"`
	LatencyMs           float64 `json:"latencyMs,omitempty"`
	Samples             int     `json:"samples"`
	ConsecutiveFailures int     `json:"consecutiveFailures,omitempty"`
	LastSuccessAt       string  `json:"lastSuccessAt,omitempty"`
	LastCheckedAt       string  `json:"lastCheckedAt,omitempty"`
}

type trackerHealthDiskSnapshot struct {
	UpdatedAt string                         `json:"updatedAt"`
	Trackers  map[string]trackerHealthRecord `json:"trackers"`
}

func (s *Server) trackerHealthStatePath() string {
	if strings.TrimSpace(s.ConfigPath) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.ConfigPath), "state", "tracker-health.json")
}

func (s *Server) loadTrackerHealth() {
	path := s.trackerHealthStatePath()
	if path == "" {
		return
	}
	s.trackerHealthMu.Lock()
	alreadyLoaded := s.trackerMetrics != nil
	s.trackerHealthMu.Unlock()
	if alreadyLoaded {
		return
	}
	data, err := os.ReadFile(path)
	var disk trackerHealthDiskSnapshot
	if err == nil {
		_ = json.Unmarshal(data, &disk)
	}
	s.trackerHealthMu.Lock()
	if s.trackerMetrics == nil {
		s.trackerMetrics = make(map[string]trackerHealthRecord, len(engine.CuratedPublicTrackers))
		for urlKey, rec := range disk.Trackers {
			if rec.Samples > 0 {
				rec.URL = urlKey
				rec.Reliability = clampFloat(rec.Reliability, 0.05, 1.0)
				s.trackerMetrics[urlKey] = rec
			}
		}
	}
	s.trackerHealthMu.Unlock()
	s.applyRankedTrackers()
}

func (s *Server) saveTrackerHealth() {
	path := s.trackerHealthStatePath()
	if path == "" {
		return
	}
	s.trackerHealthMu.Lock()
	if len(s.trackerMetrics) == 0 {
		s.trackerHealthMu.Unlock()
		return
	}
	snapshot := trackerHealthDiskSnapshot{
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Trackers:  make(map[string]trackerHealthRecord, len(s.trackerMetrics)),
	}
	for k, v := range s.trackerMetrics {
		if v.Samples > 0 {
			snapshot.Trackers[k] = v
		}
	}
	s.trackerHealthMu.Unlock()

	encoded, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return
	}
	_ = writeAtomicStateFile(path, encoded)
}

func trackerScore(rec trackerHealthRecord) float64 {
	if rec.Samples == 0 || rec.ConsecutiveFailures >= 3 || rec.Reliability < 0.35 {
		return 0
	}
	latencyBoost := 1.0
	switch {
	case rec.LatencyMs > 0 && rec.LatencyMs <= 120:
		latencyBoost = 1.35
	case rec.LatencyMs > 0 && rec.LatencyMs <= 350:
		latencyBoost = 1.18
	case rec.LatencyMs > 1500:
		latencyBoost = 0.72
	}
	failurePenalty := math.Pow(0.65, float64(min(rec.ConsecutiveFailures, 3)))
	return clampFloat(rec.Reliability, 0.05, 1.0) * latencyBoost * failurePenalty
}

func (s *Server) rankedHealthyTrackers() []string {
	type candidate struct {
		url   string
		score float64
		index int
	}
	s.trackerHealthMu.Lock()
	var candidates []candidate
	for idx, trURL := range engine.CuratedPublicTrackers {
		rec, ok := s.trackerMetrics[trURL]
		if !ok {
			continue
		}
		if score := trackerScore(rec); score > 0 {
			candidates = append(candidates, candidate{url: trURL, score: score, index: idx})
		}
	}
	s.trackerHealthMu.Unlock()

	slices.SortStableFunc(candidates, func(a, b candidate) int {
		if math.Abs(a.score-b.score) < 0.02 {
			return cmp.Compare(a.index, b.index)
		}
		return cmp.Compare(b.score, a.score)
	})
	limit := min(len(candidates), 12)
	ranked := make([]string, limit)
	for i := range limit {
		ranked[i] = candidates[i].url
	}
	return ranked
}

func (s *Server) applyRankedTrackers() {
	if s.engine == nil {
		return
	}
	s.engine.SetExtraTrackers(s.rankedHealthyTrackers())
}

func (s *Server) shouldSkipBackgroundTrackerProbe(trURL string, now time.Time) bool {
	s.trackerHealthMu.Lock()
	rec := s.trackerMetrics[trURL]
	s.trackerHealthMu.Unlock()
	if rec.ConsecutiveFailures < 6 || rec.LastCheckedAt == "" {
		return false
	}
	lastChecked, err := time.Parse(time.RFC3339, rec.LastCheckedAt)
	if err != nil {
		return false
	}
	return now.Sub(lastChecked) < 6*time.Hour
}

func (s *Server) probeCuratedTrackers(ctx context.Context, dial engine.DialFunc) []string {
	s.loadTrackerHealth()
	bypassCooldown, _ := ctx.Value(bypassProviderCooldownKey{}).(bool)
	nowUTC := time.Now().UTC()
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, trURL := range engine.CuratedPublicTrackers {
		if ctx.Err() != nil {
			break
		}
		if !bypassCooldown && dial == nil && s.shouldSkipBackgroundTrackerProbe(trURL, nowUTC) {
			continue
		}
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()

			rtt, err := engine.ProbeTracker(ctx, target, dial)
			now := time.Now().UTC().Format(time.RFC3339)

			s.trackerHealthMu.Lock()
			if s.trackerMetrics == nil {
				s.trackerMetrics = make(map[string]trackerHealthRecord, len(engine.CuratedPublicTrackers))
			}
			rec := s.trackerMetrics[target]
			rec.URL = target
			rec.LastCheckedAt = now
			if err != nil {
				if rec.Samples == 0 {
					rec.Reliability = 0.15
				} else {
					rec.Reliability = clampFloat(rec.Reliability*0.62, 0.05, 1.0)
				}
				rec.Samples++
				rec.ConsecutiveFailures++
			} else {
				ms := float64(max(rtt.Milliseconds(), 1))
				if rec.Samples == 0 {
					rec.Reliability = 0.96
					rec.LatencyMs = ms
				} else {
					rec.Reliability = clampFloat(rec.Reliability*0.70+0.30, 0.05, 1.0)
					if rec.LatencyMs <= 0 {
						rec.LatencyMs = ms
					} else {
						rec.LatencyMs = rec.LatencyMs*0.65 + ms*0.35
					}
				}
				rec.Samples++
				rec.ConsecutiveFailures = 0
				rec.LastSuccessAt = now
			}
			s.trackerMetrics[target] = rec
			s.trackerHealthMu.Unlock()
		}(trURL)
	}
	wg.Wait()
	s.saveTrackerHealth()
	s.applyRankedTrackers()
	return s.rankedHealthyTrackers()
}

func (s *Server) runTrackerHealthProber(ctx context.Context) {
	s.loadTrackerHealth()
	timer := time.NewTimer(trackerHealthInitialDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			probeCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			s.probeCuratedTrackers(probeCtx, nil)
			cancel()
			timer.Reset(trackerHealthProbeInterval)
		}
	}
}
