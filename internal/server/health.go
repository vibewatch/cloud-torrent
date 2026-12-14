package server

import (
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type healthReport struct {
	Status   string
	Ready    bool
	Warnings []string
	DiskFree uint64
	Checks   map[string]bool
}

func probeWritableDirectory(directory string) error {
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	_, readErr := dir.ReadDir(1)
	closeErr := dir.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return readErr
	}
	if closeErr != nil {
		return closeErr
	}
	file, err := os.CreateTemp(directory, ".cloud-torrent-health-*")
	if err != nil {
		return err
	}
	_, writeErr := file.Write([]byte("ok"))
	syncErr := file.Sync()
	closeErr = file.Close()
	removeErr := os.Remove(file.Name())
	return errors.Join(writeErr, syncErr, closeErr, removeErr)
}

func (s *Server) health() healthReport {
	if s.engine == nil {
		return healthReport{Status: "degraded", Warnings: []string{"The torrent engine is not running."}, Checks: map[string]bool{"engine": false}}
	}
	config := s.engine.Config()
	engineReady := s.engine.Ready()
	s.statsMu.RLock()
	system := s.system
	s.statsMu.RUnlock()
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	catalogKey := s.CatalogPath + "\x00" + strings.Join(config.MediaRoots(), "\x00") + "\x00" + config.DefaultMediaDirectory
	if s.mediaLibrary != nil {
		catalogKey += "\x00" + s.mediaLibrary.path + "\x00" + s.mediaLibrary.previewRoot
	}
	if time.Since(s.healthAt) >= 15*time.Second || s.healthRoot != config.DownloadDirectory ||
		s.healthConfig != s.ConfigPath || s.healthCatalog != catalogKey || s.healthCache.Checks["engine"] != engineReady {
		report := healthReport{Ready: engineReady, Warnings: []string{}, Checks: map[string]bool{"engine": engineReady}}
		if !engineReady {
			report.Warnings = append(report.Warnings, "The torrent engine is not running.")
		} else {
			type storageCheck struct{ name, directory, message string }
			checks := []storageCheck{
				{"downloads", config.DownloadDirectory, "The download directory is missing or not accessible for reading and writing."},
				{"state", config.StateDirectory, "Torrent state cannot be saved. Check the configuration volume's permissions and free space."},
				{"configuration", filepath.Dir(s.ConfigPath), "Server settings cannot be saved. Check the configuration volume's permissions and free space."},
			}
			if s.CatalogPath != "" {
				checks = append(checks, storageCheck{"catalog", filepath.Dir(s.CatalogPath), "The catalog storage directory is not accessible for reading and writing."})
			}
			if s.mediaLibrary != nil {
				checks = append(checks,
					storageCheck{"media-library", filepath.Dir(s.mediaLibrary.path), "Review decisions cannot be saved. Check the media library volume."},
					storageCheck{"previews", s.mediaLibrary.previewRoot, "Preview storage is not accessible for reading and writing."})
			}
			probed := make(map[string]error)
			for _, check := range checks {
				err, exists := probed[check.directory]
				if !exists {
					err = probeWritableDirectory(check.directory)
					probed[check.directory] = err
				}
				ok := err == nil
				report.Checks[check.name] = ok
				if !ok {
					log.Printf("Readiness check %s: %v", check.name, err)
					report.Ready = false
					report.Warnings = append(report.Warnings, check.message)
				}
			}
			for index, directory := range config.MediaDirectories {
				var err error
				if directory.Path == config.DefaultMediaDirectory {
					err = probeWritableDirectory(directory.Path)
				} else {
					var file *os.File
					file, err = os.Open(directory.Path)
					if err == nil {
						_, err = file.Readdirnames(1)
						file.Close()
						if errors.Is(err, io.EOF) {
							err = nil
						}
					}
				}
				key := fmt.Sprintf("media-location-%d", index+1)
				report.Checks[key] = err == nil
				if err != nil {
					report.Ready = false
					report.Warnings = append(report.Warnings, fmt.Sprintf("Media location %q is unavailable. Downloads are retained until library import succeeds.", directory.Name))
					log.Printf("Readiness check %s: %v", key, err)
				}
			}
		}
		s.healthCache, s.healthAt = report, time.Now()
		s.healthRoot, s.healthConfig = config.DownloadDirectory, s.ConfigPath
		s.healthCatalog = catalogKey
	}
	report := s.healthCache
	report.Warnings = append([]string{}, report.Warnings...)
	report.Checks = maps.Clone(report.Checks)
	report.DiskFree = system.DiskFree
	if system.Set && system.DiskTotal > 0 && (system.DiskFree < 1<<30 || float64(system.DiskFree)/float64(system.DiskTotal) < 0.05) {
		report.Warnings = append(report.Warnings, "Low disk space: less than 1 GiB or 5% is available. Free space before adding large downloads.")
	}
	if warn := s.diskAutoPauseWarning(); warn != "" {
		report.Warnings = append(report.Warnings, warn)
	}
	report.Status = "ok"
	if len(report.Warnings) > 0 {
		report.Status = "degraded"
	}
	return report
}

func (s *Server) invalidateHealth() {
	s.healthMu.Lock()
	s.healthAt = time.Time{}
	s.healthMu.Unlock()
}

func (s *Server) serveHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/healthz" {
		if r.Method == http.MethodGet {
			writeJSON(w, map[string]string{"status": "ok"})
		}
		return
	}
	report := s.health()
	if r.URL.Path == "/api/health" {
		if !report.Ready {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		if r.Method == http.MethodGet {
			writeJSON(w, report)
		}
		return
	}
	status := "ready"
	if !report.Ready {
		status = "unavailable"
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	if r.Method == http.MethodGet {
		writeJSON(w, map[string]string{"status": status})
	}
}
