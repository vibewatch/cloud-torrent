package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiagnosticsAuthenticationRedactionAndCounts(t *testing.T) {
	s, library := testMediaLibrary(t)
	s.Auth = "private-user:private-password"
	s.version, s.started = "test-version", time.Now().Add(-time.Minute)
	s.movies = []movieRelease{{Name: "private-title"}}
	s.moviesUpdated = time.Now()
	s.seriesUpdated = time.Now().Add(-48 * time.Hour)
	library.items["private-item"] = mediaLibraryItem{
		Path: "private-path", FileName: "private-filename", PreviewState: "error",
		PreviewError: "private-ffmpeg-error", DeleteState: "active",
	}
	library.items["private-deleted"] = mediaLibraryItem{DeleteState: "deleted"}
	library.items["private-deleting"] = mediaLibraryItem{DeleteState: "deleting"}
	library.acquisitions["private-acquisition"] = mediaAcquisition{Source: "magnet:?xt=private-magnet"}
	library.discoveryError = "private-directory-error"
	if w := request(s, "GET", "/api/diagnostics", ""); w.Code != 401 || w.Header().Get("X-Request-ID") == "" {
		t.Fatal("diagnostics or unauthorized request reference missing protection")
	}
	handler := s.handler()
	for _, method := range []string{"GET", "HEAD", "POST"} {
		r := httptest.NewRequest(method, "/api/diagnostics", nil)
		r.SetBasicAuth("private-user", "private-password")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if method == "POST" {
			if w.Code != http.StatusMethodNotAllowed {
				t.Fatal("diagnostics accepted mutation")
			}
			continue
		}
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" ||
			w.Header().Get("Content-Disposition") != `attachment; filename="cloud-torrent-diagnostics.json"` {
			t.Fatalf("invalid download response: %d %v", w.Code, w.Header())
		}
		if method == "HEAD" {
			if w.Body.Len() != 0 {
				t.Fatal("HEAD returned a report body")
			}
			continue
		}
		for _, secret := range []string{"private-", "magnet:", s.ConfigPath, s.CatalogPath, library.previewRoot, s.engine.Config().DownloadDirectory} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatalf("diagnostics leaked %q", secret)
			}
		}
		var report diagnosticsReport
		if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
			t.Fatal(err)
		}
		if report.Version != "test-version" || report.UptimeSeconds < 60 || !report.Health.Ready ||
			!report.Health.Checks["catalog"] || !report.Health.Checks["media-library"] || !report.Health.Checks["previews"] ||
			report.Catalog.Movies.Count != 1 || report.Catalog.Movies.Stale || !report.Catalog.Series.Stale ||
			report.Library.Items != 3 || report.Library.Failed != 1 || report.Library.Acquisitions != 1 ||
			report.Library.Deleting != 1 || report.Library.Deleted != 1 || !report.Library.DiscoveryFailed ||
			report.HTTP.Total != 2 || report.HTTP.Active != 1 {
			t.Fatalf("inaccurate diagnostics: %+v", report)
		}
	}
}

func TestReadinessIncludesCatalogReviewAndPreviewStorage(t *testing.T) {
	s, library := testMediaLibrary(t)
	if !s.health().Ready {
		t.Fatal("initial storage is not healthy")
	}
	original := s.CatalogPath
	s.CatalogPath = filepath.Join(t.TempDir(), "missing", "catalog.json")
	if report := s.health(); report.Ready || report.Checks["catalog"] {
		t.Fatal("catalog path change did not invalidate readiness")
	}
	s.CatalogPath = original
	original = library.path
	library.path = filepath.Join(t.TempDir(), "missing", "library.json")
	if report := s.health(); report.Ready || report.Checks["media-library"] {
		t.Fatal("review metadata path change did not invalidate readiness")
	}
	library.path = original
	if err := os.Remove(library.previewRoot); err != nil {
		t.Fatal(err)
	}
	s.invalidateHealth()
	if report := s.health(); report.Ready || report.Checks["previews"] {
		t.Fatal("lost preview storage reported ready")
	}
	if w := request(s, "GET", "/readyz", ""); w.Code != 503 || strings.Contains(w.Body.String(), library.previewRoot) {
		t.Fatal("public readiness leaked details or ignored storage loss")
	}
	if err := os.Mkdir(library.previewRoot, 0700); err != nil {
		t.Fatal(err)
	}
	s.invalidateHealth()
	if !s.health().Ready {
		t.Fatal("storage recovery did not restore readiness")
	}
}
