package server

import (
	"net/http"
	"runtime"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

type catalogDiagnostics struct {
	Count   int       `json:"count"`
	Updated time.Time `json:"updated,omitzero"`
	Stale   bool      `json:"stale"`
}

type diagnosticsReport struct {
	Version       string       `json:"version"`
	Runtime       string       `json:"runtime"`
	Goroutines    int          `json:"goroutines"`
	Generated     time.Time    `json:"generated"`
	UptimeSeconds int64        `json:"uptimeSeconds"`
	Health        healthReport `json:"health"`
	Memory        struct {
		HeapAllocBytes uint64 `json:"heapAllocBytes"`
		HeapInuseBytes uint64 `json:"heapInuseBytes"`
		SysBytes       uint64 `json:"sysBytes"`
		GCCycles       uint32 `json:"gcCycles"`
	} `json:"memory"`
	HTTP struct {
		Total, Active, Failed, Panics, Slow int64
		Routes                              []routeMetricSummary `json:"routes,omitempty"`
	} `json:"http"`
	Events    map[string]int64 `json:"events,omitempty"`
	Telemetry telemetrySummary `json:"telemetry"`
	Catalog   struct {
		Movies, Series catalogDiagnostics
		Refresh        catalogRefreshState
	} `json:"catalog"`
	Library struct {
		Items, Acquisitions, Pending, Running, Ready, Failed, Deleting, Deleted int
		DiscoveryFailed                                                         bool
	} `json:"library"`
	Playback struct {
		Available bool
		Jobs      int
	} `json:"playback"`
	P2P            engine.P2PStats `json:"p2p"`
	CleanupPending int             `json:"cleanupPending"`
}

func (s *Server) diagnostics() diagnosticsReport {
	now := time.Now().UTC()
	report := diagnosticsReport{Version: s.version, Runtime: runtime.Version(), Goroutines: runtime.NumGoroutine(), Generated: now, Health: s.health()}
	if !s.started.IsZero() {
		report.UptimeSeconds = max(0, int64(now.Sub(s.started).Seconds()))
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	report.Memory.HeapAllocBytes = ms.HeapAlloc
	report.Memory.HeapInuseBytes = ms.HeapInuse
	report.Memory.SysBytes = ms.Sys
	report.Memory.GCCycles = ms.NumGC
	report.HTTP.Total, report.HTTP.Active = s.requests.total.Load(), s.requests.active.Load()
	report.HTTP.Failed, report.HTTP.Panics = s.requests.failed.Load(), s.requests.panics.Load()
	report.HTTP.Slow = s.requests.slow.Load()
	topRoutes := s.metrics.topRoutes(12)
	report.HTTP.Routes = topRoutes
	report.Events = s.metrics.snapshotEvents()
	report.Telemetry = s.telemetry.summary(nil)
	s.moviesMu.Lock()
	report.Catalog.Movies = catalogDiagnostics{len(s.movies), s.moviesUpdated, now.Sub(s.moviesUpdated) > releaseCatalogRefresh}
	report.Catalog.Series = catalogDiagnostics{len(s.series), s.seriesUpdated, now.Sub(s.seriesUpdated) > releaseCatalogRefresh}
	s.moviesMu.Unlock()
	report.Catalog.Refresh = s.catalogRefreshStatus()
	if m := s.mediaLibrary; m != nil {
		m.mu.Lock()
		report.Library.Items, report.Library.Acquisitions = len(m.items), len(m.acquisitions)
		report.Library.DiscoveryFailed = m.discoveryError != ""
		for _, item := range m.items {
			if item.DeleteState == "deleted" {
				report.Library.Deleted++
				continue
			}
			if item.DeleteState == "deleting" {
				report.Library.Deleting++
				continue
			}
			switch item.PreviewState {
			case "pending":
				if item.ContentState == "" || item.ContentState == "ready" {
					report.Library.Pending++
				}
			case "running":
				report.Library.Running++
			case "ready":
				report.Library.Ready++
			case "error":
				report.Library.Failed++
			}
		}
		m.mu.Unlock()
	}
	if m := s.media; m != nil {
		m.mu.Lock()
		report.Playback.Available, report.Playback.Jobs = m.available, len(m.jobs)
		m.mu.Unlock()
	}
	if s.engine != nil {
		report.P2P = s.engine.P2PStats()
	}
	s.cleanupMu.Lock()
	report.CleanupPending = len(s.cleanupRetries)
	s.cleanupMu.Unlock()
	return report
}

func (s *Server) serveDiagnostics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	if !s.enforceCapability(w, r, capSystemAdmin) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="cloud-torrent-diagnostics.json"`)
	if r.Method == http.MethodGet {
		writeJSON(w, s.diagnostics())
	}
}
