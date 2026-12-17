package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
)

const (
	providerHealthProbeInterval = 30 * time.Minute
	providerHealthStartupDelay  = 25 * time.Second
	providerProbeTimeout        = 12 * time.Second
	maxMergedMagnetTrackers     = 16
)

type providerProfile struct {
	domains     []string
	baseWeight  float64
	domainBoost map[string]float64
	probeQuery  string
	mirrors     []string
}

var providerProfiles = map[string]providerProfile{
	// General & multi-domain aggregators
	"knaben": {
		domains:     []string{"video", "games", "archive", "anime", "software"},
		baseWeight:  1.30,
		domainBoost: map[string]float64{"video": 1.35, "games": 1.40, "archive": 1.30, "anime": 1.25, "software": 1.30},
		probeQuery:  "ubuntu",
	},
	"therarbg": {
		domains:     []string{"video", "games", "archive", "software"},
		baseWeight:  1.32,
		domainBoost: map[string]float64{"video": 1.50, "games": 1.40, "archive": 1.30, "software": 1.20},
		probeQuery:  "2024",
		mirrors:     []string{"therarbg.com", "therarbg.to"},
	},
	"rutor": {
		domains:     []string{"video", "games", "archive", "software"},
		baseWeight:  1.24,
		domainBoost: map[string]float64{"video": 1.35, "games": 1.42, "archive": 1.32, "software": 1.25},
		probeQuery:  "2024",
		mirrors:     []string{"rutor.is", "rutor.info"},
	},
	"apibay": {
		domains:     []string{"video", "games", "software", "archive"},
		baseWeight:  1.18,
		domainBoost: map[string]float64{"video": 1.25, "games": 1.28, "software": 1.25, "archive": 1.10},
		probeQuery:  "ubuntu",
	},
	"bitsearch": {
		domains:     []string{"video", "games", "archive", "software"},
		baseWeight:  1.16,
		domainBoost: map[string]float64{"video": 1.20, "games": 1.20, "archive": 1.18, "software": 1.20},
		probeQuery:  "ubuntu",
	},
	"52bt": {
		domains:     []string{"video", "archive", "software"},
		baseWeight:  1.12,
		domainBoost: map[string]float64{"video": 1.22, "archive": 1.28, "software": 1.15},
		probeQuery:  "2024",
		mirrors:     []string{"ytxwhdnw.529075.xyz", "u5m2egbz.529076.xyz"},
	},
	"torrentgalaxy": {
		domains:     []string{"video", "games", "archive"},
		baseWeight:  1.18,
		domainBoost: map[string]float64{"video": 1.32, "games": 1.22, "archive": 1.15},
		probeQuery:  "2024",
		mirrors:     []string{"torrentgalaxy.info", "torrentgalaxy.online"},
	},
	"1337x": {
		domains:     []string{"video", "games", "software"},
		baseWeight:  1.16,
		domainBoost: map[string]float64{"video": 1.28, "games": 1.28, "software": 1.20},
		probeQuery:  "2024",
	},
	"torrentscsv": {
		domains:     []string{"video", "games", "archive", "software"},
		baseWeight:  1.08,
		domainBoost: map[string]float64{"video": 1.10, "games": 1.10, "archive": 1.15, "software": 1.15},
		probeQuery:  "ubuntu",
	},
	"torlock": {
		domains:     []string{"video", "archive", "anime", "games"},
		baseWeight:  1.05,
		domainBoost: map[string]float64{"video": 1.15, "archive": 1.18, "anime": 1.12, "games": 1.12},
		probeQuery:  "ubuntu",
	},
	"yourbittorrent": {
		domains:     []string{"video", "games", "archive", "software"},
		baseWeight:  1.02,
		domainBoost: map[string]float64{"video": 1.10, "games": 1.10, "archive": 1.10, "software": 1.10},
		probeQuery:  "ubuntu",
	},
	"torrentdownloads": {
		domains:     []string{"video", "games", "archive"},
		baseWeight:  1.00,
		domainBoost: map[string]float64{"video": 1.10, "games": 1.10, "archive": 1.10},
		probeQuery:  "ubuntu",
	},
	"limetorrents": {
		domains:     []string{"video", "games", "software"},
		baseWeight:  1.00,
		domainBoost: map[string]float64{"video": 1.10, "games": 1.10, "software": 1.10},
		probeQuery:  "2024",
	},

	// Movies & TV specialists (影视精选)
	"yts": {
		domains:     []string{"video"},
		baseWeight:  1.28,
		domainBoost: map[string]float64{"video": 1.55},
		probeQuery:  "2024",
	},
	"eztv": {
		domains:     []string{"video"},
		baseWeight:  1.26,
		domainBoost: map[string]float64{"video": 1.50},
		probeQuery:  "2024",
		mirrors:     []string{"eztvx.to", "eztv.wf"},
	},

	// Games specialists (游戏专区)
	"fitgirl": {
		domains:     []string{"games"},
		baseWeight:  1.30,
		domainBoost: map[string]float64{"games": 1.65},
		probeQuery:  "edition",
	},
	"byrutor": {
		domains:     []string{"games"},
		baseWeight:  1.28,
		domainBoost: map[string]float64{"games": 1.60},
		probeQuery:  "edition",
	},

	// Archives, Books, Datasets & Reference specialists (资料收集)
	"archive": {
		domains:     []string{"archive"},
		baseWeight:  1.15,
		domainBoost: map[string]float64{"archive": 1.60},
		probeQuery:  "collection",
	},
	"academic": {
		domains:     []string{"archive"},
		baseWeight:  1.20,
		domainBoost: map[string]float64{"archive": 1.60},
		probeQuery:  "dataset",
	},
	"kiwix": {
		domains:     []string{"archive"},
		baseWeight:  1.22,
		domainBoost: map[string]float64{"archive": 1.62},
		probeQuery:  "wikipedia",
	},
	"linuxtracker": {
		domains:     []string{"archive", "software"},
		baseWeight:  1.14,
		domainBoost: map[string]float64{"archive": 1.30, "software": 1.55},
		probeQuery:  "linux",
	},
	"foss": {
		domains:     []string{"archive", "software"},
		baseWeight:  1.12,
		domainBoost: map[string]float64{"archive": 1.25, "software": 1.50},
		probeQuery:  "linux",
	},
	"arch": {
		domains:     []string{"software"},
		baseWeight:  1.10,
		domainBoost: map[string]float64{"software": 1.45},
		probeQuery:  "202",
	},

	// Anime specialists (动漫番剧)
	"nyaa": {
		domains:     []string{"anime", "archive"},
		baseWeight:  1.32,
		domainBoost: map[string]float64{"anime": 1.65, "archive": 1.20},
		probeQuery:  "1080p",
	},
	"animetosho": {
		domains:     []string{"anime"},
		baseWeight:  1.26,
		domainBoost: map[string]float64{"anime": 1.55},
		probeQuery:  "1080p",
	},
	"subsplease": {
		domains:     []string{"anime"},
		baseWeight:  1.24,
		domainBoost: map[string]float64{"anime": 1.52},
		probeQuery:  "1080",
	},
	"mikan": {
		domains:     []string{"anime"},
		baseWeight:  1.26,
		domainBoost: map[string]float64{"anime": 1.58},
		probeQuery:  "1080",
		mirrors:     []string{"mikanani.me", "mikanime.tv"},
	},
	"dmhy": {
		domains:     []string{"anime", "games", "archive"},
		baseWeight:  1.25,
		domainBoost: map[string]float64{"anime": 1.58, "games": 1.20, "archive": 1.18},
		probeQuery:  "1080",
	},
	"tokyotosho": {
		domains:     []string{"anime", "archive"},
		baseWeight:  1.20,
		domainBoost: map[string]float64{"anime": 1.48, "archive": 1.18},
		probeQuery:  "1080p",
		mirrors:     []string{"www.tokyotosho.se", "www.tokyotosho.info"},
	},
	"bangumi": {
		domains:     []string{"anime"},
		baseWeight:  1.18,
		domainBoost: map[string]float64{"anime": 1.45},
		probeQuery:  "1080",
	},
	"acgrip": {
		domains:     []string{"anime"},
		baseWeight:  1.18,
		domainBoost: map[string]float64{"anime": 1.45},
		probeQuery:  "1080",
	},
	"anirena": {
		domains:     []string{"anime"},
		baseWeight:  1.10,
		domainBoost: map[string]float64{"anime": 1.32},
		probeQuery:  "1080",
	},
	"ed2k": {
		domains:     []string{"video", "archive", "software"},
		baseWeight:  1.06,
		domainBoost: map[string]float64{"video": 1.18, "archive": 1.25, "software": 1.12},
		probeQuery:  "1080p",
	},
	"kad": {
		domains:     []string{"video", "archive", "software"},
		baseWeight:  1.04,
		domainBoost: map[string]float64{"video": 1.18, "archive": 1.24, "software": 1.10},
		probeQuery:  "1080p",
	},
}

type providerHealthRecord struct {
	Reliability         float64 `json:"reliability"`
	YieldRate           float64 `json:"yieldRate"`
	LatencyMs           float64 `json:"latencyMs,omitempty"`
	Samples             int     `json:"samples"`
	ConsecutiveFailures int     `json:"consecutiveFailures,omitempty"`
	LastSuccessAt       string  `json:"lastSuccessAt,omitempty"`
	LastFailureAt       string  `json:"lastFailureAt,omitempty"`
	LastCheckedAt       string  `json:"lastCheckedAt,omitempty"`
	PreferredHost       string  `json:"preferredHost,omitempty"`
}

type persistedHostHealth struct {
	Reliability         float64 `json:"reliability"`
	LatencyMs           float64 `json:"latencyMs,omitempty"`
	Samples             int     `json:"samples"`
	ConsecutiveFailures int     `json:"consecutiveFailures,omitempty"`
	CooldownUntil       string  `json:"cooldownUntil,omitempty"`
}

type providerHealthDiskSnapshot struct {
	UpdatedAt string                          `json:"updatedAt"`
	Providers map[string]providerHealthRecord `json:"providers"`
	Hosts     map[string]persistedHostHealth  `json:"hosts,omitempty"`
}

func (s *Server) providerHealthStatePath() string {
	if strings.TrimSpace(s.ConfigPath) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.ConfigPath), "state", "provider-health.json")
}

func (s *Server) loadProviderHealth() {
	path := s.providerHealthStatePath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var snapshot providerHealthDiskSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return
	}
	s.providerHealthMu.Lock()
	if s.providerMetrics == nil {
		s.providerMetrics = make(map[string]providerHealthRecord, len(snapshot.Providers))
	}
	for id, record := range snapshot.Providers {
		if record.Samples > 0 {
			record.Reliability = clampFloat(record.Reliability, 0.05, 1.0)
			record.YieldRate = clampFloat(record.YieldRate, 0.20, 1.0)
			s.providerMetrics[id] = record
		}
	}
	if s.providerHealth == nil {
		s.providerHealth = make(map[string]providerHostHealth, len(snapshot.Hosts))
	}
	now := time.Now()
	maxUntil := now.Add(providerCooldownMax)
	for host, record := range snapshot.Hosts {
		if record.Samples > 0 {
			current := s.providerHealth[host]
			current.reliability = clampFloat(record.Reliability, 0.05, 1.0)
			current.latencyMs = max(record.LatencyMs, 0)
			current.samples = record.Samples
			current.consecutiveFailures = max(record.ConsecutiveFailures, 0)
			if record.CooldownUntil != "" {
				if until, err := time.Parse(time.RFC3339, record.CooldownUntil); err == nil && until.After(now) {
					if until.After(maxUntil) {
						until = maxUntil
					}
					current.cooldownUntil = until
				}
			}
			s.providerHealth[host] = current
		}
	}
	for id, record := range s.providerMetrics {
		if record.PreferredHost != "" && record.ConsecutiveFailures >= providerFailureThreshold {
			if state, exists := s.providerHealth[strings.ToLower(record.PreferredHost)]; !exists || state.consecutiveFailures >= providerFailureThreshold || state.reliability < 0.35 {
				record.PreferredHost = ""
				s.providerMetrics[id] = record
			}
		}
	}
	s.providerHealthMu.Unlock()
}

func (s *Server) saveProviderHealth() {
	s.providerHealthSaveMu.Lock()
	defer s.providerHealthSaveMu.Unlock()
	path := s.providerHealthStatePath()
	if path == "" {
		return
	}
	s.providerHealthMu.Lock()
	now := time.Now()
	snapshot := providerHealthDiskSnapshot{
		UpdatedAt: now.UTC().Format(time.RFC3339),
		Providers: make(map[string]providerHealthRecord, len(s.providerMetrics)),
		Hosts:     make(map[string]persistedHostHealth, len(s.providerHealth)),
	}
	for id, record := range s.providerMetrics {
		if record.Samples > 0 {
			snapshot.Providers[id] = record
		}
	}
	for host, state := range s.providerHealth {
		if state.samples > 0 {
			cooldownUntil := ""
			if state.cooldownUntil.After(now) {
				cooldownUntil = state.cooldownUntil.UTC().Format(time.RFC3339)
			}
			snapshot.Hosts[host] = persistedHostHealth{
				Reliability:         state.reliability,
				LatencyMs:           state.latencyMs,
				Samples:             state.samples,
				ConsecutiveFailures: state.consecutiveFailures,
				CooldownUntil:       cooldownUntil,
			}
		}
	}
	s.providerHealthSavedAt = time.Now()
	s.providerHealthMu.Unlock()

	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return
	}
	if err := writeAtomicStateFile(path, data); err != nil {
		log.Printf("Save provider health state: %v", err)
	}
}

func writeAtomicStateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *Server) stateFilePath(name string) string {
	dir := stateDirectory(s.ConfigPath)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

func writeAtomicStateJSON(path string, value any) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicStateFile(path, data)
}

func clampFloat(value, low, high float64) float64 {
	return min(max(value, low), high)
}

func (s *Server) recordProviderOutcome(providerID string, rtt time.Duration, resultCount int, isProbe bool, err error) {
	if providerID == "" {
		return
	}
	if err != nil && (errors.Is(err, context.Canceled) || errors.Is(err, errProviderSlotWait) || (isProbe && errors.Is(err, errProviderCooldown))) {
		return
	}
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339)

	s.providerHealthMu.Lock()
	if s.providerMetrics == nil {
		s.providerMetrics = make(map[string]providerHealthRecord)
	}
	record := s.providerMetrics[providerID]
	record.LastCheckedAt = stamp
	if err != nil {
		if record.Samples == 0 {
			record.Reliability = 0.38
			record.YieldRate = 0.50
		} else {
			record.Reliability = clampFloat(0.70*record.Reliability, 0.05, 1.0)
		}
		record.Samples++
		record.ConsecutiveFailures++
		record.LastFailureAt = stamp
	} else {
		ms := float64(max(rtt.Milliseconds(), 1))
		if record.Samples == 0 {
			record.Reliability = 0.94
			record.LatencyMs = ms
			if resultCount > 0 {
				record.YieldRate = 0.95
			} else if isProbe {
				record.YieldRate = 0.45
			} else {
				record.YieldRate = 0.75
			}
		} else {
			if record.Samples <= 2 && record.Reliability < 0.70 {
				record.Reliability = clampFloat(0.45*record.Reliability+0.55, 0.05, 1.0)
			} else {
				record.Reliability = clampFloat(0.68*record.Reliability+0.32, 0.05, 1.0)
			}
			if record.LatencyMs <= 0 {
				record.LatencyMs = ms
			} else {
				record.LatencyMs = 0.70*record.LatencyMs + 0.30*ms
			}
			targetYield := 0.72
			if resultCount > 0 {
				targetYield = 1.0
			} else if isProbe {
				targetYield = 0.35
			}
			record.YieldRate = clampFloat(0.80*record.YieldRate+0.20*targetYield, 0.20, 1.0)
		}
		record.Samples++
		record.ConsecutiveFailures = 0
		record.LastSuccessAt = stamp
	}
	if profile, ok := providerProfiles[providerID]; ok && len(profile.mirrors) > 1 {
		bestHost, bestScore := "", -1.0
		for _, host := range profile.mirrors {
			if state, exists := s.providerHealth[strings.ToLower(host)]; exists && state.samples > 0 {
				if state.consecutiveFailures >= providerFailureThreshold || state.reliability < 0.35 {
					continue
				}
				score := hostHealthScore(state, now)
				if score > bestScore {
					bestScore = score
					bestHost = host
				}
			}
		}
		if bestHost != "" {
			record.PreferredHost = bestHost
		} else if record.ConsecutiveFailures >= providerFailureThreshold {
			record.PreferredHost = ""
		}
	}
	s.providerMetrics[providerID] = record
	shouldSave := s.ConfigPath != "" && !isProbe && now.Sub(s.providerHealthSavedAt) >= 45*time.Second
	s.providerHealthMu.Unlock()

	if shouldSave {
		go s.saveProviderHealth()
	}
}

func hostHealthScore(state providerHostHealth, now time.Time) float64 {
	if state.samples == 0 {
		return 0.75
	}
	score := clampFloat(state.reliability, 0.05, 1.0)
	if !state.cooldownUntil.IsZero() && now.Before(state.cooldownUntil) {
		score *= 0.15
	} else if state.consecutiveFailures > 0 {
		score *= math.Pow(0.6, float64(min(state.consecutiveFailures, 4)))
	}
	if state.latencyMs > 0 {
		switch {
		case state.latencyMs <= 450:
			score *= 1.15
		case state.latencyMs <= 1200:
			score *= 1.05
		case state.latencyMs > 4000:
			score *= 0.80
		}
	}
	return score
}

func (s *Server) orderedProviderMirrors(hosts ...string) []string {
	if len(hosts) <= 1 {
		return hosts
	}
	type candidate struct {
		host  string
		index int
		score float64
	}
	now := time.Now()
	s.providerHealthMu.Lock()
	items := make([]candidate, len(hosts))
	anyTested := false
	for index, host := range hosts {
		state := s.providerHealth[strings.ToLower(host)]
		if state.samples > 0 || state.consecutiveFailures > 0 {
			anyTested = true
		}
		items[index] = candidate{host: host, index: index, score: hostHealthScore(state, now)}
	}
	s.providerHealthMu.Unlock()
	if !anyTested {
		return slices.Clone(hosts)
	}
	slices.SortStableFunc(items, func(a, b candidate) int {
		if math.Abs(a.score-b.score) < 0.04 {
			return cmp.Compare(a.index, b.index)
		}
		return cmp.Compare(b.score, a.score)
	})
	ordered := make([]string, len(items))
	for index, item := range items {
		ordered[index] = item.host
	}
	return ordered
}

func (s *Server) recordMirrorSoftFailure(host string) {
	if host == "" {
		return
	}
	s.providerHealthMu.Lock()
	if s.providerHealth == nil {
		s.providerHealth = make(map[string]providerHostHealth)
	}
	state := s.providerHealth[host]
	if state.samples == 0 {
		state.reliability = 0.20
	} else {
		state.reliability = clampFloat(0.55*state.reliability, 0.05, 1.0)
	}
	state.samples++
	state.consecutiveFailures++
	s.providerHealth[host] = state
	s.providerHealthMu.Unlock()
}

func (s *Server) fetchProviderMirrorBytes(
	ctx context.Context,
	limit int64,
	buildAddress func(host string) string,
	hosts ...string,
) ([]byte, string, error) {
	var lastErr error = errProviderTransport
	for _, host := range s.orderedProviderMirrors(hosts...) {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		data, headers, status, err := s.fetchProviderData(ctx, buildAddress(host), limit, host)
		if err != nil {
			lastErr = err
			continue
		}
		response := &http.Response{StatusCode: status, Header: headers}
		if status != http.StatusOK || isChallengeResponse(response, data) {
			if !isProviderHostFailureStatus(response, data) {
				s.recordMirrorSoftFailure(strings.ToLower(host))
			}
			lastErr = errors.New("provider request failed")
			continue
		}
		return data, host, nil
	}
	return nil, "", lastErr
}

func (s *Server) fetchProviderMirrorHTML(
	ctx context.Context,
	buildAddress func(host string) string,
	hosts ...string,
) (*html.Node, string, error) {
	var lastErr error = errProviderTransport
	for _, host := range s.orderedProviderMirrors(hosts...) {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		data, headers, status, err := s.fetchProviderData(ctx, buildAddress(host), maxSearchHTMLBytes, host)
		if err != nil {
			lastErr = err
			continue
		}
		response := &http.Response{StatusCode: status, Header: headers}
		if status != http.StatusOK || isChallengeResponse(response, data) {
			if !isProviderHostFailureStatus(response, data) {
				s.recordMirrorSoftFailure(strings.ToLower(host))
			}
			lastErr = errors.New("provider is unavailable or requires an interactive challenge")
			continue
		}
		document, err := html.Parse(bytes.NewReader(data))
		if err != nil {
			lastErr = errors.New("invalid provider HTML")
			continue
		}
		return document, host, nil
	}
	return nil, "", lastErr
}

func inferSearchDomains(categories []int) []string {
	if len(categories) == 0 {
		return nil
	}
	var domains []string
	add := func(domain string) {
		if !slices.Contains(domains, domain) {
			domains = append(domains, domain)
		}
	}
	for _, id := range categories {
		switch {
		case categoryIncludes(5070, id):
			add("anime")
		case categoryIncludes(1000, id) || id == 4_004_001 || id == 17_000_401 || id == 20_000_010 || id == 25_000_017:
			add("games")
		case categoryIncludes(2000, id) || categoryIncludes(5000, id) || categoryIncludes(9000, id):
			add("video")
		case categoryIncludes(7000, id) || categoryIncludes(10000, id) || categoryIncludes(11000, id) || categoryIncludes(12000, id):
			add("archive")
		case categoryIncludes(4000, id):
			add("software")
		}
	}
	return domains
}

func (s *Server) providerPreferredHost(providerID string) string {
	s.providerHealthMu.Lock()
	defer s.providerHealthMu.Unlock()
	return s.providerMetrics[providerID].PreferredHost
}

func (s *Server) providerStatusAndWeight(providerID string, categories []int) (status string, weight int, latencyMs int, effective float64) {
	profile, ok := providerProfiles[providerID]
	if !ok {
		profile = providerProfile{baseWeight: 1.0}
	}
	base := profile.baseWeight
	if base <= 0 {
		base = 1.0
	}
	domainMultiplier := 1.0
	if domains := inferSearchDomains(categories); len(domains) > 0 {
		best := 0.88
		for _, domain := range domains {
			if boost, exists := profile.domainBoost[domain]; exists && boost > best {
				best = boost
			} else if slices.Contains(profile.domains, domain) && 1.15 > best {
				best = 1.15
			}
		}
		domainMultiplier = best
	}

	s.providerHealthMu.Lock()
	record := s.providerMetrics[providerID]
	s.providerHealthMu.Unlock()

	healthMultiplier := 1.0
	if record.Samples == 0 {
		status = "untested"
	} else {
		latencyMs = int(math.Round(record.LatencyMs))
		latencyFactor := 1.0
		switch {
		case record.LatencyMs > 0 && record.LatencyMs <= 450:
			latencyFactor = 1.16
		case record.LatencyMs > 0 && record.LatencyMs <= 1100:
			latencyFactor = 1.08
		case record.LatencyMs > 4500:
			latencyFactor = 0.72
		case record.LatencyMs > 2500:
			latencyFactor = 0.86
		}
		yield := record.YieldRate
		if yield <= 0 {
			yield = 0.75
		}
		healthMultiplier = clampFloat(record.Reliability, 0.08, 1.0) * (0.78 + 0.22*yield) * latencyFactor
		switch {
		case record.ConsecutiveFailures >= 3 || record.Reliability < 0.35:
			status = "unavailable"
			healthMultiplier *= 0.22
		case record.ConsecutiveFailures >= 1 || record.Reliability < 0.68 || record.LatencyMs > 4500:
			status = "degraded"
		default:
			status = "healthy"
		}
	}

	effective = base * domainMultiplier * healthMultiplier
	if ov, hasOv := s.getIntegrations().IndexerOverrides[providerID]; hasOv {
		if ov.WeightBoost >= 0.25 && ov.WeightBoost <= 3.0 {
			effective *= ov.WeightBoost
		}
	} else if strings.HasPrefix(providerID, "custom-") {
		effective *= 1.35
	}
	// Map effective weight (~0.10 .. ~2.20) to an intuitive 10..100 score.
	normalized := int(math.Round(clampFloat(effective/1.65*85, 10, 100)))
	if status == "unavailable" && normalized > 32 {
		normalized = 32
	}
	return status, normalized, latencyMs, effective
}

func (s *Server) prioritizeSearchProviders(providers []searchProvider, categories []int) []searchProvider {
	if len(providers) <= 1 {
		return providers
	}
	type weighted struct {
		provider searchProvider
		index    int
		status   string
		weight   float64
	}
	s.providerHealthMu.Lock()
	anyHistory := len(s.providerMetrics) > 0
	s.providerHealthMu.Unlock()
	if !anyHistory && len(categories) == 0 {
		return providers
	}
	items := make([]weighted, len(providers))
	for index, provider := range providers {
		status, _, _, effective := s.providerStatusAndWeight(provider.id, categories)
		items[index] = weighted{provider: provider, index: index, status: status, weight: effective}
	}
	slices.SortStableFunc(items, func(a, b weighted) int {
		if math.Abs(a.weight-b.weight) < 0.02 {
			return cmp.Compare(a.index, b.index)
		}
		return cmp.Compare(b.weight, a.weight)
	})
	sorted := make([]searchProvider, len(items))
	for index, item := range items {
		sorted[index] = item.provider
	}
	return sorted
}

func mergeMagnetTrackers(primary, secondary string) string {
	if primary == "" || secondary == "" {
		if primary != "" {
			return primary
		}
		return secondary
	}
	pURL, err1 := url.Parse(primary)
	sURL, err2 := url.Parse(secondary)
	if err1 != nil || err2 != nil || !strings.EqualFold(pURL.Scheme, "magnet") || !strings.EqualFold(sURL.Scheme, "magnet") {
		return primary
	}
	sQuery := sURL.Query()
	extra := sQuery["tr"]
	if len(extra) == 0 {
		return primary
	}
	pQuery := pURL.Query()
	seen := make(map[string]struct{}, len(pQuery["tr"])+len(extra))
	for _, tr := range pQuery["tr"] {
		seen[strings.TrimSpace(tr)] = struct{}{}
	}
	added := 0
	updated := primary
	for _, tr := range extra {
		if len(seen) >= maxMergedMagnetTrackers {
			break
		}
		tr = strings.TrimSpace(tr)
		if !validAnnounceURL(tr) {
			continue
		}
		if _, exists := seen[tr]; exists {
			continue
		}
		seen[tr] = struct{}{}
		added++
		if strings.HasSuffix(updated, "?") || strings.HasSuffix(updated, "&") {
			updated += "tr=" + url.QueryEscape(tr)
		} else {
			updated += "&tr=" + url.QueryEscape(tr)
		}
	}
	if added == 0 || len(updated) > maxSearchURLLength {
		return primary
	}
	return updated
}

func validAnnounceURL(raw string) bool {
	if len(raw) == 0 || len(raw) > 512 {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User != nil || parsed.Hostname() == "" {
		return false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "udp", "http", "https", "ws", "wss":
		return true
	default:
		return false
	}
}

func mergeED2KFileLinks(primaryRaw, secondaryRaw string) string {
	if primaryRaw == "" {
		return secondaryRaw
	}
	if secondaryRaw == "" {
		return primaryRaw
	}
	pLink, pErr := parseED2KFileLink(primaryRaw)
	sLink, sErr := parseED2KFileLink(secondaryRaw)
	if pErr != nil || sErr != nil || pLink.Hash != sLink.Hash {
		return primaryRaw
	}
	for _, src := range sLink.Sources {
		if len(pLink.Sources) >= 256 {
			break
		}
		if !slices.Contains(pLink.Sources, src) {
			pLink.Sources = append(pLink.Sources, src)
		}
	}
	for _, ws := range sLink.WebSeeds {
		if len(pLink.WebSeeds) >= 32 {
			break
		}
		if !slices.Contains(pLink.WebSeeds, ws) {
			pLink.WebSeeds = append(pLink.WebSeeds, ws)
		}
	}
	if len(pLink.PartHashes) == 0 && len(sLink.PartHashes) > 0 {
		pLink.PartHashes = append([][16]byte(nil), sLink.PartHashes...)
	}
	if pLink.AICHHash == "" && sLink.AICHHash != "" {
		pLink.AICHHash = sLink.AICHHash
	}
	return pLink.String()
}

func mergeDuplicateSearchResult(dst *searchResult, src searchResult) {
	hadBitTorrent := dst.Magnet != "" || dst.Torrent != ""
	if dst.Magnet != "" && src.Magnet != "" {
		dst.Magnet = mergeMagnetTrackers(dst.Magnet, src.Magnet)
	} else if !hadBitTorrent && src.Magnet != "" {
		dst.Magnet = src.Magnet
		if dst.infoHash == "" {
			dst.infoHash = src.infoHash
		}
	}
	if dst.ED2K != "" || src.ED2K != "" {
		dst.ED2K = mergeED2KFileLinks(dst.ED2K, src.ED2K)
		if dst.ed2kHash == "" {
			dst.ed2kHash = src.ed2kHash
		}
	}
	if dst.Torrent == "" && src.Torrent != "" {
		dst.Torrent = src.Torrent
	}
	if dst.URL == "" && src.URL != "" {
		dst.URL = src.URL
	}
	if dst.Size <= 0 && src.Size > 0 {
		dst.Size = src.Size
	}
	dstProto := inferSearchResultProtocol(*dst)
	srcProto := inferSearchResultProtocol(src)
	if len(dst.Protocols) == 0 && dstProto != "" {
		dst.Protocols = []string{dstProto}
	}
	if len(src.Protocols) > 0 {
		for _, p := range src.Protocols {
			if p != "" && !slices.Contains(dst.Protocols, p) {
				dst.Protocols = append(dst.Protocols, p)
			}
		}
	} else if srcProto != "" && !slices.Contains(dst.Protocols, srcProto) {
		dst.Protocols = append(dst.Protocols, srcProto)
	}
	if dst.Protocol == "" {
		dst.Protocol = dstProto
	}
	if src.Sources != nil && (dst.Sources == nil || *src.Sources > *dst.Sources) {
		v := *src.Sources
		dst.Sources = &v
	}
	if src.CompleteSources != nil && (dst.CompleteSources == nil || *src.CompleteSources > *dst.CompleteSources) {
		v := *src.CompleteSources
		dst.CompleteSources = &v
	}
	if src.Seeders != nil && (dst.Seeders == nil || *src.Seeders > *dst.Seeders) {
		seeders := *src.Seeders
		dst.Seeders = &seeders
		if src.Leechers != nil {
			leechers := *src.Leechers
			dst.Leechers = &leechers
		}
	} else if dst.Leechers == nil && src.Leechers != nil {
		leechers := *src.Leechers
		dst.Leechers = &leechers
	}
	if dst.Published == "" && src.Published != "" {
		dst.Published = src.Published
	}
	for _, cat := range src.Categories {
		dst.Categories = addSearchCategory(dst.Categories, cat)
	}
}

func searchQueryTokens(query string) []string {
	fields := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	tokens := make([]string, 0, len(fields))
	for _, field := range fields {
		if len(field) >= 2 && !slices.Contains(tokens, field) {
			tokens = append(tokens, field)
		}
	}
	return tokens
}

func (s *Server) rankMultiProviderSearchResults(
	results []searchResult,
	query string,
	categories []int,
	providerIDByName map[string]string,
) []searchResult {
	if len(results) <= 1 {
		return results
	}

	tokens := searchQueryTokens(query)
	normalizedQuery := strings.Join(tokens, " ")
	providerWeights := make(map[string]float64, len(providerIDByName))
	for name, id := range providerIDByName {
		_, _, _, effective := s.providerStatusAndWeight(id, categories)
		providerWeights[name] = effective
	}

	type scoredResult struct {
		result searchResult
		index  int
		score  float64
	}
	providerRank := make(map[string]int, len(providerIDByName))
	now := time.Now()
	scored := make([]scoredResult, len(results))
	for index, item := range results {
		rankInProvider := providerRank[item.Provider]
		providerRank[item.Provider] = rankInProvider + 1

		weight := providerWeights[item.Provider]
		if weight <= 0 {
			weight = 1.0
		}
		score := weight * 32.0

		if len(tokens) > 0 {
			titleTokens := searchQueryTokens(item.Name)
			matched := 0
			for _, token := range tokens {
				if slices.ContainsFunc(titleTokens, func(candidate string) bool {
					return candidate == token || strings.HasPrefix(candidate, token)
				}) {
					matched++
				}
			}
			score += (float64(matched) / float64(len(tokens))) * 24.0
			if normalizedQuery != "" && strings.Contains(strings.Join(titleTokens, " "), normalizedQuery) {
				score += 8.0
			}
		}

		if item.Seeders != nil && *item.Seeders > 0 {
			score += min(22.0, math.Log1p(float64(*item.Seeders))*3.8)
		}
		if item.Magnet != "" || item.ED2K != "" {
			score += 2.0
		}
		if item.Published != "" {
			if published, err := time.Parse(time.RFC3339, item.Published); err == nil {
				days := now.Sub(published).Hours() / 24
				switch {
				case days >= 0 && days <= 30:
					score += 5.0
				case days >= 0 && days <= 180:
					score += 2.5
				}
			}
		}
		// Gently decay deeper rows from the same provider so top results across top servers interleave cleanly.
		score -= min(18.0, float64(rankInProvider)*0.65)
		scored[index] = scoredResult{result: item, index: index, score: score}
	}

	slices.SortStableFunc(scored, func(a, b scoredResult) int {
		if math.Abs(a.score-b.score) < 0.05 {
			return cmp.Compare(a.index, b.index)
		}
		return cmp.Compare(b.score, a.score)
	})
	ranked := make([]searchResult, len(scored))
	for index, entry := range scored {
		ranked[index] = entry.result
	}
	return ranked
}

func (s *Server) shouldSkipBackgroundProviderProbe(providerID string, now time.Time) bool {
	s.providerHealthMu.Lock()
	record := s.providerMetrics[providerID]
	s.providerHealthMu.Unlock()
	if record.ConsecutiveFailures < 6 || record.LastFailureAt == "" {
		return false
	}
	lastFailure, err := time.Parse(time.RFC3339, record.LastFailureAt)
	if err != nil {
		return false
	}
	return now.Sub(lastFailure) < 6*time.Hour
}

func (s *Server) runProviderHealthProber(ctx context.Context) {
	s.loadProviderHealth()
	timer := time.NewTimer(providerHealthStartupDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if s.catalogRefreshStatus().Running {
				timer.Reset(20 * time.Second)
				continue
			}
			bgCtx := context.WithValue(ctx, catalogProviderRequest{}, true)
			probeCtx, cancel := context.WithTimeout(bgCtx, 2*time.Minute)
			_ = s.probeSearchProviders(probeCtx, 2, true)
			cancel()
			timer.Reset(providerHealthProbeInterval)
		}
	}
}

func (s *Server) probeAllSearchProviders(ctx context.Context, concurrency int) error {
	return s.probeSearchProviders(ctx, concurrency, false)
}

func (s *Server) probeSearchProviders(ctx context.Context, concurrency int, background bool) error {
	s.providerProbeMu.Lock()
	if s.providerProbeRunning {
		done := s.providerProbeDone
		s.providerProbeMu.Unlock()
		select {
		case <-done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	done := make(chan struct{})
	s.providerProbeRunning = true
	s.providerProbeDone = done
	s.providerProbeMu.Unlock()
	defer func() {
		s.saveProviderHealth()
		s.providerProbeMu.Lock()
		s.providerProbeRunning = false
		close(done)
		s.providerProbeMu.Unlock()
	}()

	now := time.Now().UTC()
	allProviders := s.searchProviders()
	providers := make([]searchProvider, 0, len(allProviders))
	for _, provider := range allProviders {
		if background && s.shouldSkipBackgroundProviderProbe(provider.id, now) {
			continue
		}
		providers = append(providers, provider)
	}
	if len(providers) == 0 {
		return nil
	}
	workers := max(min(concurrency, len(providers)), 1)
	jobs := make(chan searchProvider, len(providers))
	for _, provider := range providers {
		jobs <- provider
	}
	close(jobs)

	finished := make(chan struct{}, workers)
	for range workers {
		go func() {
			defer func() { finished <- struct{}{} }()
			for provider := range jobs {
				if ctx.Err() != nil {
					return
				}
				query := "2024"
				if profile, ok := providerProfiles[provider.id]; ok && profile.probeQuery != "" {
					query = profile.probeQuery
				}
				probeCtx, cancel := context.WithTimeout(context.WithValue(ctx, bypassSearchCacheContextKey{}, true), providerProbeTimeout)
				started := time.Now()
				results, _, err := provider.search(probeCtx, query, 1)
				rtt := time.Since(started)
				cancel()
				if err != nil && ctx.Err() != nil {
					return
				}
				s.recordProviderOutcome(provider.id, rtt, len(results), true, err)
			}
		}()
	}
	for range workers {
		<-finished
	}
	return ctx.Err()
}

func (s *Server) serveSearchProbe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	probeCtx, cancel := context.WithTimeout(withBypassProviderCooldown(r.Context()), 90*time.Second)
	defer cancel()
	var trackerDone chan struct{}
	if s.engine != nil {
		trackerDone = make(chan struct{})
		go func() {
			defer close(trackerDone)
			s.probeCuratedTrackers(probeCtx, nil)
		}()
	}
	_ = s.probeAllSearchProviders(probeCtx, 4)
	if trackerDone != nil {
		<-trackerDone
	}
	writeJSON(w, s.currentSearchOptions())
}
