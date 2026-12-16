package server

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	telemetryMaxBodyBytes     = 16 << 10
	telemetryMaxBatchEvents   = 32
	telemetryRateWindow       = time.Minute
	telemetryMaxBatchesPerMin = 60
	telemetryVitalSampleCap   = 200
	telemetryErrorRingCap     = 50
)

var (
	telemetryAllowedTypes = map[string]bool{
		"page_view":     true,
		"action":        true,
		"vital":         true,
		"api_error":     true,
		"api_slow":      true,
		"playback":      true,
		"js_error":      true,
		"promise_error": true,
	}
	telemetryAllowedViews = map[string]bool{
		"movies":   true,
		"discover": true,
		"library":  true,
		"media":    true,
		"settings": true,
		"login":    true,
		"share":    true,
		"unknown":  true,
	}
	telemetryAllowedVitals = map[string]bool{
		"ttfb": true,
		"fcp":  true,
		"lcp":  true,
		"dcl":  true,
		"ttff": true,
	}
	telemetryNameCleanRe = regexp.MustCompile(`[^a-zA-Z0-9_.:/-]+`)
	telemetryURLRedactor = regexp.MustCompile(`(?i)\b(?:https?|magnet|ed2k)://?\S+`)
	telemetryPathRedactor = regexp.MustCompile(`(?:^|\s)(?:/[^\s/]+){2,}`)
)

type clientTelemetryEvent struct {
	Type    string  `json:"type"`
	View    string  `json:"view,omitempty"`
	Name    string  `json:"name,omitempty"`
	Metric  string  `json:"metric,omitempty"`
	Route   string  `json:"route,omitempty"`
	Message string  `json:"message,omitempty"`
	ValueMs float64 `json:"valueMs,omitempty"`
	Status  int     `json:"status,omitempty"`
}

type clientTelemetryBatch struct {
	Events []clientTelemetryEvent `json:"events"`
}

type clientErrorRecord struct {
	LastSeen time.Time `json:"lastSeen"`
	Kind     string    `json:"kind"`
	View     string    `json:"view"`
	Name     string    `json:"name,omitempty"`
	Route    string    `json:"route,omitempty"`
	Status   int       `json:"status,omitempty"`
	Message  string    `json:"message"`
	Count    int64     `json:"count"`
}

type vitalSummary struct {
	Samples int     `json:"samples"`
	P50Ms   float64 `json:"p50Ms"`
	P95Ms   float64 `json:"p95Ms"`
}

type telemetrySummary struct {
	Generated     time.Time               `json:"generated"`
	TotalEvents   int64                   `json:"totalEvents"`
	TotalErrors   int64                   `json:"totalErrors"`
	Views         map[string]int64        `json:"views"`
	Actions       map[string]int64        `json:"actions"`
	ErrorsByKind  map[string]int64        `json:"errorsByKind"`
	Vitals        map[string]vitalSummary `json:"vitals"`
	RecentErrors  []clientErrorRecord     `json:"recentErrors"`
	TopRoutes     []routeMetricSummary    `json:"topRoutes,omitempty"`
}

type telemetryStore struct {
	mu           sync.RWMutex
	totalEvents  int64
	totalErrors  int64
	byTypeView   map[string]int64 // key: type + "|" + view
	views        map[string]int64
	actions      map[string]int64
	errorsByKind map[string]int64
	vitals       map[string][]float64
	recentErrors []clientErrorRecord
	rateByIP     map[string][]time.Time
}

func sanitizeTelemetryToken(raw string, maxLen int) string {
	s := strings.TrimSpace(raw)
	s = telemetryNameCleanRe.ReplaceAllString(s, "_")
	if len(s) > maxLen {
		s = s[:maxLen]
	}
	return strings.Trim(s, "_")
}

func sanitizeTelemetryMessage(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = telemetryURLRedactor.ReplaceAllString(s, "[redacted-url]")
	s = telemetryPathRedactor.ReplaceAllString(s, " [redacted-path]")
	if idx := strings.IndexByte(s, '?'); idx >= 0 {
		s = s[:idx]
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

func (ts *telemetryStore) allowIP(ip string, now time.Time) bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.rateByIP == nil {
		ts.rateByIP = make(map[string][]time.Time)
	}
	cutoff := now.Add(-telemetryRateWindow)
	prev := ts.rateByIP[ip]
	kept := prev[:0]
	for _, stamp := range prev {
		if stamp.After(cutoff) {
			kept = append(kept, stamp)
		}
	}
	if len(kept) >= telemetryMaxBatchesPerMin {
		ts.rateByIP[ip] = kept
		return false
	}
	ts.rateByIP[ip] = append(kept, now)
	// Periodically prune stale IP keys if map grows large.
	if len(ts.rateByIP) > 512 {
		for k, list := range ts.rateByIP {
			if len(list) == 0 || !list[len(list)-1].After(cutoff) {
				delete(ts.rateByIP, k)
			}
		}
	}
	return true
}

func (ts *telemetryStore) record(ev clientTelemetryEvent, now time.Time) (loggedError bool, clean clientTelemetryEvent) {
	if !telemetryAllowedTypes[ev.Type] {
		return false, clientTelemetryEvent{}
	}
	view := ev.View
	if !telemetryAllowedViews[view] {
		view = "unknown"
	}
	clean = clientTelemetryEvent{
		Type:    ev.Type,
		View:    view,
		Name:    sanitizeTelemetryToken(ev.Name, 48),
		Metric:  strings.ToLower(strings.TrimSpace(ev.Metric)),
		Message: sanitizeTelemetryMessage(ev.Message),
		ValueMs: ev.ValueMs,
		Status:  ev.Status,
	}
	if ev.Route != "" {
		clean.Route = requestRoute(strings.SplitN(ev.Route, "?", 2)[0])
	}
	if clean.ValueMs < 0 || clean.ValueMs > 600000 {
		clean.ValueMs = 0
	}
	if clean.Status < 0 || clean.Status > 599 {
		clean.Status = 0
	}

	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.byTypeView == nil {
		ts.byTypeView = make(map[string]int64)
		ts.views = make(map[string]int64)
		ts.actions = make(map[string]int64)
		ts.errorsByKind = make(map[string]int64)
		ts.vitals = make(map[string][]float64)
	}
	ts.totalEvents++
	ts.byTypeView[clean.Type+"|"+clean.View]++

	switch clean.Type {
	case "page_view":
		ts.views[clean.View]++
	case "action":
		if clean.Name != "" {
			if len(ts.actions) < 64 || ts.actions[clean.Name] > 0 {
				ts.actions[clean.Name]++
			}
		}
	case "vital":
		if telemetryAllowedVitals[clean.Metric] && clean.ValueMs > 0 {
			samples := ts.vitals[clean.Metric]
			if len(samples) >= telemetryVitalSampleCap {
				copy(samples, samples[1:])
				samples[len(samples)-1] = clean.ValueMs
			} else {
				samples = append(samples, clean.ValueMs)
			}
			ts.vitals[clean.Metric] = samples
		}
	case "playback":
		if clean.Name == "start" && clean.ValueMs > 0 {
			samples := ts.vitals["ttff"]
			if len(samples) >= telemetryVitalSampleCap {
				copy(samples, samples[1:])
				samples[len(samples)-1] = clean.ValueMs
			} else {
				samples = append(samples, clean.ValueMs)
			}
			ts.vitals["ttff"] = samples
		} else if clean.Name == "error" {
			ts.recordErrorLocked(clean, now)
			loggedError = true
		}
	case "js_error", "promise_error", "api_error":
		ts.recordErrorLocked(clean, now)
		loggedError = true
	case "api_slow":
		if len(ts.actions) < 64 || ts.actions["api_slow"] > 0 {
			ts.actions["api_slow"]++
		}
	}
	return loggedError, clean
}

func (ts *telemetryStore) recordErrorLocked(ev clientTelemetryEvent, now time.Time) {
	ts.totalErrors++
	ts.errorsByKind[ev.Type]++
	msg := ev.Message
	if msg == "" {
		msg = ev.Name
	}
	if msg == "" {
		msg = ev.Type
	}
	// Deduplicate against recent matching errors so error bursts increment count cleanly.
	for i := range ts.recentErrors {
		rec := &ts.recentErrors[i]
		if rec.Kind == ev.Type && rec.View == ev.View && rec.Route == ev.Route && rec.Status == ev.Status && rec.Message == msg {
			rec.Count++
			rec.LastSeen = now
			// Bubble updated entry to the front.
			updated := *rec
			copy(ts.recentErrors[1:i+1], ts.recentErrors[0:i])
			ts.recentErrors[0] = updated
			return
		}
	}
	entry := clientErrorRecord{
		LastSeen: now,
		Kind:     ev.Type,
		View:     ev.View,
		Name:     ev.Name,
		Route:    ev.Route,
		Status:   ev.Status,
		Message:  msg,
		Count:    1,
	}
	ts.recentErrors = append([]clientErrorRecord{entry}, ts.recentErrors...)
	if len(ts.recentErrors) > telemetryErrorRingCap {
		ts.recentErrors = ts.recentErrors[:telemetryErrorRingCap]
	}
}

func samplePercentile(samples []float64, p float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	cp := append([]float64(nil), samples...)
	slices.Sort(cp)
	idx := int(float64(len(cp)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return round1(cp[idx])
}

func (ts *telemetryStore) summary(routes []routeMetricSummary) telemetrySummary {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	out := telemetrySummary{
		Generated:    time.Now().UTC(),
		TotalEvents:  ts.totalEvents,
		TotalErrors:  ts.totalErrors,
		Views:        make(map[string]int64, len(ts.views)),
		Actions:      make(map[string]int64, len(ts.actions)),
		ErrorsByKind: make(map[string]int64, len(ts.errorsByKind)),
		Vitals:       make(map[string]vitalSummary, len(ts.vitals)),
		RecentErrors: append([]clientErrorRecord(nil), ts.recentErrors...),
		TopRoutes:    routes,
	}
	for k, v := range ts.views {
		out.Views[k] = v
	}
	for k, v := range ts.actions {
		out.Actions[k] = v
	}
	for k, v := range ts.errorsByKind {
		out.ErrorsByKind[k] = v
	}
	for metric, samples := range ts.vitals {
		if len(samples) > 0 {
			out.Vitals[metric] = vitalSummary{
				Samples: len(samples),
				P50Ms:   samplePercentile(samples, 0.50),
				P95Ms:   samplePercentile(samples, 0.95),
			}
		}
	}
	return out
}

func (ts *telemetryStore) writePrometheus(b *strings.Builder) {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	if len(ts.byTypeView) > 0 {
		keys := make([]string, 0, len(ts.byTypeView))
		for k := range ts.byTypeView {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteString("# HELP cloud_torrent_client_events_total Sanitized client telemetry events by type and view.\n# TYPE cloud_torrent_client_events_total counter\n")
		for _, k := range keys {
			typ, view, _ := strings.Cut(k, "|")
			fmt.Fprintf(b, "cloud_torrent_client_events_total{type=\"%s\",view=\"%s\"} %d\n", escapePromLabel(typ), escapePromLabel(view), ts.byTypeView[k])
		}
	}
	if len(ts.errorsByKind) > 0 {
		kinds := make([]string, 0, len(ts.errorsByKind))
		for k := range ts.errorsByKind {
			kinds = append(kinds, k)
		}
		sort.Strings(kinds)
		b.WriteString("# HELP cloud_torrent_client_errors_total Sanitized client error reports by kind.\n# TYPE cloud_torrent_client_errors_total counter\n")
		for _, k := range kinds {
			fmt.Fprintf(b, "cloud_torrent_client_errors_total{kind=\"%s\"} %d\n", escapePromLabel(k), ts.errorsByKind[k])
		}
	}
}

func (s *Server) serveTelemetry(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	now := time.Now().UTC()
	if !s.telemetry.allowIP(s.clientIP(r), now) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "Too many telemetry reports", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, telemetryMaxBodyBytes)
	var batch clientTelemetryBatch
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&batch); err != nil {
		http.Error(w, "Invalid telemetry payload", http.StatusBadRequest)
		return
	}
	if len(batch.Events) > telemetryMaxBatchEvents {
		batch.Events = batch.Events[:telemetryMaxBatchEvents]
	}
	accepted := 0
	trace, _ := r.Context().Value(traceKey{}).(traceContext)
	logger := s.eventLog
	if logger == nil {
		logger = slog.Default()
	}
	for _, ev := range batch.Events {
		if !telemetryAllowedTypes[ev.Type] {
			continue
		}
		loggedErr, clean := s.telemetry.record(ev, now)
		accepted++
		if loggedErr {
			attrs := append(trace.attributes(),
				slog.String("kind", clean.Type),
				slog.String("view", clean.View),
				slog.String("name", clean.Name),
				slog.String("route", clean.Route),
				slog.Int("status", clean.Status),
				slog.String("message", clean.Message),
			)
			logger.LogAttrs(r.Context(), slog.LevelWarn, "client_error", attrs...)
		}
	}
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, map[string]int{"accepted": accepted})
}

func (s *Server) serveTelemetrySummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	if !s.enforceCapability(w, r, capSystemAdmin) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json")
		return
	}
	writeJSON(w, s.telemetry.summary(s.metrics.topRoutes(12)))
}
