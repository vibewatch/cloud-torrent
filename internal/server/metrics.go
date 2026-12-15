package server

import (
	"fmt"
	"math"
	"net/http"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Canonical Prometheus HTTP latency buckets in seconds (10ms to 30s).
var httpDurationBuckets = []float64{
	0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30,
}

const slowHTTPRequestThreshold = 2 * time.Second

type routeMetricKey struct {
	method string
	route  string
}

type routeMetricEntry struct {
	count2xx     int64
	count3xx     int64
	count4xx     int64
	count5xx     int64
	aborted      int64
	bytes        int64
	durationSumS float64
	buckets      [12]int64 // len(httpDurationBuckets) + 1 (+Inf)
}

type routeMetricSummary struct {
	Method  string  `json:"method"`
	Route   string  `json:"route"`
	Count   int64   `json:"count"`
	Count4x int64   `json:"errors4xx"`
	Count5x int64   `json:"errors5xx"`
	Aborted int64   `json:"aborted"`
	AvgMs   float64 `json:"avgMs"`
	P50Ms   float64 `json:"p50Ms"`
	P95Ms   float64 `json:"p95Ms"`
	P99Ms   float64 `json:"p99Ms"`
}

type metricsRegistry struct {
	mu     sync.RWMutex
	routes map[routeMetricKey]*routeMetricEntry
	events map[string]int64
}

func (m *metricsRegistry) observeHTTP(method, route string, status int, bytes int64, duration time.Duration, aborted bool) {
	secs := duration.Seconds()
	if secs < 0 {
		secs = 0
	}
	bucketIdx := len(httpDurationBuckets)
	for i, bound := range httpDurationBuckets {
		if secs <= bound {
			bucketIdx = i
			break
		}
	}
	m.mu.Lock()
	if m.routes == nil {
		m.routes = make(map[routeMetricKey]*routeMetricEntry)
	}
	key := routeMetricKey{method: method, route: route}
	entry := m.routes[key]
	if entry == nil {
		entry = &routeMetricEntry{}
		m.routes[key] = entry
	}
	switch {
	case status >= 500:
		entry.count5xx++
	case status >= 400:
		entry.count4xx++
	case status >= 300:
		entry.count3xx++
	default:
		entry.count2xx++
	}
	if aborted {
		entry.aborted++
	}
	entry.bytes += bytes
	entry.durationSumS += secs
	entry.buckets[bucketIdx]++
	m.mu.Unlock()
}

func (m *metricsRegistry) incEvent(name string, delta int64) {
	if name == "" || delta <= 0 {
		return
	}
	m.mu.Lock()
	if m.events == nil {
		m.events = make(map[string]int64)
	}
	m.events[name] += delta
	m.mu.Unlock()
}

func (m *metricsRegistry) snapshotEvents() map[string]int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]int64, len(m.events))
	for k, v := range m.events {
		out[k] = v
	}
	return out
}

func (m *metricsRegistry) topRoutes(limit int) []routeMetricSummary {
	m.mu.RLock()
	summaries := make([]routeMetricSummary, 0, len(m.routes))
	for key, e := range m.routes {
		total := e.count2xx + e.count3xx + e.count4xx + e.count5xx
		if total == 0 {
			continue
		}
		avgMs := round1((e.durationSumS / float64(total)) * 1000)
		summaries = append(summaries, routeMetricSummary{
			Method:  key.method,
			Route:   key.route,
			Count:   total,
			Count4x: e.count4xx,
			Count5x: e.count5xx,
			Aborted: e.aborted,
			AvgMs:   avgMs,
			P50Ms:   round1(histogramQuantileMs(e.buckets, 0.50)),
			P95Ms:   round1(histogramQuantileMs(e.buckets, 0.95)),
			P99Ms:   round1(histogramQuantileMs(e.buckets, 0.99)),
		})
	}
	m.mu.RUnlock()
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].Count5x != summaries[j].Count5x {
			return summaries[i].Count5x > summaries[j].Count5x
		}
		if summaries[i].P95Ms != summaries[j].P95Ms {
			return summaries[i].P95Ms > summaries[j].P95Ms
		}
		if summaries[i].Count != summaries[j].Count {
			return summaries[i].Count > summaries[j].Count
		}
		return summaries[i].Route < summaries[j].Route
	})
	if limit > 0 && len(summaries) > limit {
		summaries = summaries[:limit]
	}
	return summaries
}

func histogramQuantileMs(buckets [12]int64, q float64) float64 {
	var total int64
	for _, n := range buckets {
		total += n
	}
	if total == 0 {
		return 0
	}
	rank := q * float64(total)
	var cum int64
	var lower float64
	for i, upper := range httpDurationBuckets {
		prev := cum
		cum += buckets[i]
		if float64(cum) >= rank {
			if buckets[i] == 0 {
				return upper * 1000
			}
			fraction := (rank - float64(prev)) / float64(buckets[i])
			if fraction < 0 {
				fraction = 0
			}
			if fraction > 1 {
				fraction = 1
			}
			return (lower + fraction*(upper-lower)) * 1000
		}
		lower = upper
	}
	// Overflow bucket (> 30s)
	return httpDurationBuckets[len(httpDurationBuckets)-1] * 1000
}

func round1(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10) / 10
}

func isStreamingOrLongRoute(route string) bool {
	switch route {
	case "/api/media/prepare", "/api/search/probe", "/api/media-library/batch-enrich",
		"/api/stream/{resource}", "/download/{resource}", "/media/{resource}",
		"/share/{resource}", "/api/share/{resource}", "/api/torrents/{resource}",
		"/api/media/offline-pack/{resource}":
		return true
	}
	return false
}

func (s *Server) recordMetricEvent(name string) {
	s.metrics.incEvent(name, 1)
}

func escapePromLabel(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	return strings.ReplaceAll(v, `"`, `\"`)
}

// servePrometheusMetrics renders zero-dependency Prometheus 0.0.4 exposition text.
func (s *Server) servePrometheusMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}

	var b strings.Builder
	b.Grow(8192)
	uptime := 0.0
	if !s.started.IsZero() {
		uptime = max(0, time.Since(s.started).Seconds())
	}

	fmt.Fprintf(&b, "# HELP cloud_torrent_info Build and runtime version information.\n# TYPE cloud_torrent_info gauge\ncloud_torrent_info{version=%q,go_version=%q} 1\n",
		escapePromLabel(s.version), escapePromLabel(runtime.Version()))
	fmt.Fprintf(&b, "# HELP cloud_torrent_uptime_seconds Process uptime in seconds.\n# TYPE cloud_torrent_uptime_seconds gauge\ncloud_torrent_uptime_seconds %.3f\n", uptime)

	fmt.Fprintf(&b, "# HELP cloud_torrent_http_requests_in_flight Current in-flight HTTP requests.\n# TYPE cloud_torrent_http_requests_in_flight gauge\ncloud_torrent_http_requests_in_flight %d\n", s.requests.active.Load())
	fmt.Fprintf(&b, "# HELP cloud_torrent_http_panics_total Recovered HTTP handler panics.\n# TYPE cloud_torrent_http_panics_total counter\ncloud_torrent_http_panics_total %d\n", s.requests.panics.Load())
	fmt.Fprintf(&b, "# HELP cloud_torrent_http_slow_requests_total Non-streaming HTTP requests exceeding %dms.\n# TYPE cloud_torrent_http_slow_requests_total counter\ncloud_torrent_http_slow_requests_total %d\n", slowHTTPRequestThreshold.Milliseconds(), s.requests.slow.Load())

	// Snapshot HTTP routes in deterministic order.
	type routeSnap struct {
		key   routeMetricKey
		entry routeMetricEntry
	}
	s.metrics.mu.RLock()
	routeSnaps := make([]routeSnap, 0, len(s.metrics.routes))
	for k, e := range s.metrics.routes {
		routeSnaps = append(routeSnaps, routeSnap{key: k, entry: *e})
	}
	eventsSnap := make(map[string]int64, len(s.metrics.events))
	for k, v := range s.metrics.events {
		eventsSnap[k] = v
	}
	s.metrics.mu.RUnlock()

	sort.Slice(routeSnaps, func(i, j int) bool {
		if routeSnaps[i].key.route != routeSnaps[j].key.route {
			return routeSnaps[i].key.route < routeSnaps[j].key.route
		}
		return routeSnaps[i].key.method < routeSnaps[j].key.method
	})

	b.WriteString("# HELP cloud_torrent_http_requests_total Total HTTP requests by method, route template, and status class.\n# TYPE cloud_torrent_http_requests_total counter\n")
	for _, rs := range routeSnaps {
		mLabel := escapePromLabel(rs.key.method)
		rLabel := escapePromLabel(rs.key.route)
		for _, sc := range []struct {
			cls string
			n   int64
		}{
			{"2xx", rs.entry.count2xx},
			{"3xx", rs.entry.count3xx},
			{"4xx", rs.entry.count4xx},
			{"5xx", rs.entry.count5xx},
		} {
			if sc.n > 0 {
				fmt.Fprintf(&b, "cloud_torrent_http_requests_total{method=\"%s\",route=\"%s\",status_class=\"%s\"} %d\n", mLabel, rLabel, sc.cls, sc.n)
			}
		}
	}

	// Aggregate latency histogram by route template (combining methods for concise cardinality).
	type histAgg struct {
		buckets [12]int64
		sum     float64
		count   int64
	}
	byRoute := make(map[string]*histAgg)
	for _, rs := range routeSnaps {
		agg := byRoute[rs.key.route]
		if agg == nil {
			agg = &histAgg{}
			byRoute[rs.key.route] = agg
		}
		for i := range agg.buckets {
			agg.buckets[i] += rs.entry.buckets[i]
		}
		agg.sum += rs.entry.durationSumS
		agg.count += rs.entry.count2xx + rs.entry.count3xx + rs.entry.count4xx + rs.entry.count5xx
	}
	routeNames := make([]string, 0, len(byRoute))
	for name := range byRoute {
		routeNames = append(routeNames, name)
	}
	slices.Sort(routeNames)

	b.WriteString("# HELP cloud_torrent_http_request_duration_seconds HTTP request latency histogram by route template.\n# TYPE cloud_torrent_http_request_duration_seconds histogram\n")
	for _, name := range routeNames {
		agg := byRoute[name]
		rLabel := escapePromLabel(name)
		var cum int64
		for i, upper := range httpDurationBuckets {
			cum += agg.buckets[i]
			fmt.Fprintf(&b, "cloud_torrent_http_request_duration_seconds_bucket{route=\"%s\",le=\"%g\"} %d\n", rLabel, upper, cum)
		}
		cum += agg.buckets[len(httpDurationBuckets)]
		fmt.Fprintf(&b, "cloud_torrent_http_request_duration_seconds_bucket{route=\"%s\",le=\"+Inf\"} %d\n", rLabel, cum)
		fmt.Fprintf(&b, "cloud_torrent_http_request_duration_seconds_sum{route=\"%s\"} %.6f\n", rLabel, agg.sum)
		fmt.Fprintf(&b, "cloud_torrent_http_request_duration_seconds_count{route=\"%s\"} %d\n", rLabel, agg.count)
	}

	// Engine transfer gauges.
	if s.engine != nil {
		torrents := s.engine.GetTorrentSummaries()
		var active, queued, paused, seeding, completed int
		var dlRate, ulRate float64
		for _, t := range torrents {
			dlRate += float64(t.DownloadRate)
			ulRate += float64(t.UploadRate)
			switch t.Status {
			case "seeding":
				seeding++
			case "complete", "selected-complete":
				completed++
			case "queued":
				queued++
			case "paused":
				paused++
			default:
				if t.Active {
					active++
				} else if !t.Started {
					paused++
				} else if t.Percent >= 100 {
					completed++
				} else {
					queued++
				}
			}
		}
		b.WriteString("# HELP cloud_torrent_torrents Current torrent count by state.\n# TYPE cloud_torrent_torrents gauge\n")
		fmt.Fprintf(&b, "cloud_torrent_torrents{state=\"active\"} %d\n", active)
		fmt.Fprintf(&b, "cloud_torrent_torrents{state=\"queued\"} %d\n", queued)
		fmt.Fprintf(&b, "cloud_torrent_torrents{state=\"paused\"} %d\n", paused)
		fmt.Fprintf(&b, "cloud_torrent_torrents{state=\"seeding\"} %d\n", seeding)
		fmt.Fprintf(&b, "cloud_torrent_torrents{state=\"completed\"} %d\n", completed)
		fmt.Fprintf(&b, "cloud_torrent_torrents{state=\"total\"} %d\n", len(torrents))

		b.WriteString("# HELP cloud_torrent_transfer_rate_bytes Current aggregate transfer rate in bytes per second.\n# TYPE cloud_torrent_transfer_rate_bytes gauge\n")
		fmt.Fprintf(&b, "cloud_torrent_transfer_rate_bytes{direction=\"download\"} %.1f\n", dlRate)
		fmt.Fprintf(&b, "cloud_torrent_transfer_rate_bytes{direction=\"upload\"} %.1f\n", ulRate)

		cfg := s.engine.Config()
		if cfg.DownloadDirectory != "" {
			if freeB, totalB, ok := diskSpaceBytes(cfg.DownloadDirectory); ok {
				fmt.Fprintf(&b, "# HELP cloud_torrent_disk_free_bytes Free bytes on the download volume.\n# TYPE cloud_torrent_disk_free_bytes gauge\ncloud_torrent_disk_free_bytes %d\n", freeB)
				fmt.Fprintf(&b, "# HELP cloud_torrent_disk_total_bytes Total bytes on the download volume.\n# TYPE cloud_torrent_disk_total_bytes gauge\ncloud_torrent_disk_total_bytes %d\n", totalB)
			}
		}
	}

	// Media library & playback gauges.
	if m := s.mediaLibrary; m != nil {
		m.mu.Lock()
		var ready, pending, running, failed int
		for _, item := range m.items {
			if item.DeleteState != "" && item.DeleteState != "active" {
				continue
			}
			switch item.PreviewState {
			case "ready":
				ready++
			case "running":
				running++
			case "error":
				failed++
			default:
				pending++
			}
		}
		m.mu.Unlock()
		b.WriteString("# HELP cloud_torrent_media_items Media library items by preview state.\n# TYPE cloud_torrent_media_items gauge\n")
		fmt.Fprintf(&b, "cloud_torrent_media_items{state=\"ready\"} %d\n", ready)
		fmt.Fprintf(&b, "cloud_torrent_media_items{state=\"pending\"} %d\n", pending)
		fmt.Fprintf(&b, "cloud_torrent_media_items{state=\"running\"} %d\n", running)
		fmt.Fprintf(&b, "cloud_torrent_media_items{state=\"error\"} %d\n", failed)
	}
	if m := s.media; m != nil {
		m.mu.Lock()
		jobs := len(m.jobs)
		m.mu.Unlock()
		fmt.Fprintf(&b, "# HELP cloud_torrent_playback_jobs_active Active media transcode/remux playback jobs.\n# TYPE cloud_torrent_playback_jobs_active gauge\ncloud_torrent_playback_jobs_active %d\n", jobs)
	}

	// Domain events.
	if len(eventsSnap) > 0 {
		keys := make([]string, 0, len(eventsSnap))
		for k := range eventsSnap {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		b.WriteString("# HELP cloud_torrent_events_total Domain lifecycle event counters.\n# TYPE cloud_torrent_events_total counter\n")
		for _, k := range keys {
			fmt.Fprintf(&b, "cloud_torrent_events_total{event=\"%s\"} %d\n", escapePromLabel(k), eventsSnap[k])
		}
	}

	// Client telemetry counters.
	s.telemetry.writePrometheus(&b)

	// Go runtime gauges.
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Fprintf(&b, "# HELP cloud_torrent_go_goroutines Current Go goroutine count.\n# TYPE cloud_torrent_go_goroutines gauge\ncloud_torrent_go_goroutines %d\n", runtime.NumGoroutine())
	fmt.Fprintf(&b, "# HELP cloud_torrent_go_heap_alloc_bytes Current Go heap allocated bytes.\n# TYPE cloud_torrent_go_heap_alloc_bytes gauge\ncloud_torrent_go_heap_alloc_bytes %d\n", ms.HeapAlloc)
	fmt.Fprintf(&b, "# HELP cloud_torrent_go_heap_inuse_bytes Current Go heap in-use bytes.\n# TYPE cloud_torrent_go_heap_inuse_bytes gauge\ncloud_torrent_go_heap_inuse_bytes %d\n", ms.HeapInuse)
	fmt.Fprintf(&b, "# HELP cloud_torrent_go_gc_cycles_total Total completed Go GC cycles.\n# TYPE cloud_torrent_go_gc_cycles_total counter\ncloud_torrent_go_gc_cycles_total %d\n", ms.NumGC)

	_, _ = w.Write([]byte(b.String()))
}
