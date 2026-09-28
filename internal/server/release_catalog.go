package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/user"
	"path/filepath"
	"time"
)

const (
	releaseCatalogVersion = 2
	releaseCatalogFile    = "media-catalog.json"
	releaseCatalogRefresh = 24 * time.Hour
	releaseRefreshTimeout = 10 * time.Minute
)

type storedRelease struct {
	Release   movieRelease   `json:"release"`
	PosterURL string         `json:"posterUrl,omitempty"`
	Downloads []movieTorrent `json:"downloads,omitempty"`
}

type releaseCatalogSnapshot struct {
	Version        int             `json:"version"`
	MoviesUpdated  time.Time       `json:"moviesUpdated"`
	SeriesUpdated  time.Time       `json:"seriesUpdated"`
	SeriesNextPage int             `json:"seriesNextPage,omitempty"`
	Movies         []storedRelease `json:"movies"`
	Series         []storedRelease `json:"series"`
}

func (s *Server) releaseCatalogPath() string {
	if s.CatalogPath != "" {
		return s.CatalogPath
	}
	path := s.ConfigPath
	if path == "" {
		path = "cloud-torrent.json"
	}
	directory := filepath.Dir(path)
	if directoryWritable(directory) {
		return filepath.Join(directory, releaseCatalogFile)
	}
	if cache, err := os.UserCacheDir(); err == nil {
		directory = filepath.Join(cache, "cloud-torrent")
		if ensureDirectoryWritable(directory) {
			return filepath.Join(directory, releaseCatalogFile)
		}
	}
	if current, err := user.Current(); err == nil && current.HomeDir != "" {
		directory = filepath.Join(current.HomeDir, ".cache", "cloud-torrent")
		if ensureDirectoryWritable(directory) {
			return filepath.Join(directory, releaseCatalogFile)
		}
	}
	return filepath.Join(".", releaseCatalogFile)
}

func ensureDirectoryWritable(directory string) bool {
	return os.MkdirAll(directory, 0o755) == nil && directoryWritable(directory)
}

func directoryWritable(directory string) bool {
	probe, err := os.CreateTemp(directory, ".cloud-torrent-catalog-write-test-*")
	if err != nil {
		return false
	}
	name := probe.Name()
	closeErr := probe.Close()
	removeErr := os.Remove(name)
	return closeErr == nil && removeErr == nil
}

func (s *Server) loadReleaseCatalog() error {
	data, err := os.ReadFile(s.releaseCatalogPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var snapshot releaseCatalogSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("decode %s: %w", releaseCatalogFile, err)
	}
	if (snapshot.Version != 1 && snapshot.Version != releaseCatalogVersion) ||
		snapshot.Movies == nil || snapshot.Series == nil {
		return fmt.Errorf("unsupported or incomplete %s", releaseCatalogFile)
	}
	movies := restoreStoredReleases(snapshot.Movies)
	series := restoreStoredReleases(snapshot.Series)
	for i := range series {
		setEpisodeID(&series[i])
	}
	s.moviesMu.Lock()
	s.movies, s.series = movies, series
	s.moviesUpdated, s.seriesUpdated = snapshot.MoviesUpdated, snapshot.SeriesUpdated
	s.seriesNextPage = max(snapshot.SeriesNextPage, 1)
	s.moviesMu.Unlock()
	return nil
}

func restoreStoredReleases(stored []storedRelease) []movieRelease {
	releases := make([]movieRelease, 0, len(stored))
	for _, item := range stored {
		item.Release.posterURL = item.PosterURL
		item.Release.Torrents = append([]movieTorrent(nil), item.Downloads...)
		releases = append(releases, item.Release)
	}
	return releases
}

func storeReleases(releases []movieRelease) []storedRelease {
	stored := make([]storedRelease, 0, len(releases))
	for _, release := range releases {
		downloads := append([]movieTorrent(nil), release.Torrents...)
		release.Torrents = nil
		stored = append(stored, storedRelease{
			Release: release, PosterURL: release.posterURL, Downloads: downloads,
		})
	}
	return stored
}

func (s *Server) saveReleaseCatalog() error {
	s.moviesMu.Lock()
	snapshot := releaseCatalogSnapshot{
		Version: releaseCatalogVersion, MoviesUpdated: s.moviesUpdated, SeriesUpdated: s.seriesUpdated,
		SeriesNextPage: s.seriesNextPage,
		Movies:         storeReleases(s.movies), Series: storeReleases(s.series),
	}
	s.moviesMu.Unlock()
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	path := s.releaseCatalogPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), "."+releaseCatalogFile+".*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}

func (s *Server) runReleaseCatalog(ctx context.Context) {
	s.refreshReleaseCatalog(ctx)
	timer := time.NewTicker(releaseCatalogRefresh)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			s.refreshReleaseCatalog(ctx)
		}
	}
}

func (s *Server) refreshReleaseCatalog(parent context.Context) {
	s.catalogRefreshMu.Lock()
	defer s.catalogRefreshMu.Unlock()
	parent, finish := s.operation(parent, "catalog.refresh")
	var outcome error
	defer func() { finish(outcome) }()
	ctx, cancel := context.WithTimeout(parent, releaseRefreshTimeout)
	defer cancel()
	now := time.Now()
	movies, movieErr := s.loadRecentMovies(ctx, now)
	seriesCtx, seriesCancel := context.WithTimeout(parent, releaseRefreshTimeout)
	defer seriesCancel()
	series, seriesErr := s.loadRecentSeries(seriesCtx, now)
	outcome = errors.Join(movieErr, seriesErr)
	if movieErr != nil {
		log.Printf("Refresh local movie catalog: %v", movieErr)
	} else {
		s.moviesMu.Lock()
		s.movies = mergeYearMovies(s.movies, movies, now)
		s.moviesUpdated = time.Now()
		s.moviesMu.Unlock()
	}
	if seriesErr != nil {
		log.Printf("Refresh local TV catalog: %v", seriesErr)
	} else {
		s.moviesMu.Lock()
		s.series = mergeRecentSeries(s.series, series, now)
		s.seriesUpdated = time.Now()
		s.moviesMu.Unlock()
	}
	if movieErr != nil && seriesErr != nil {
		return
	}
	if err := s.saveReleaseCatalog(); err != nil {
		outcome = errors.Join(outcome, err)
		log.Printf("Save local media catalog: %v", err)
	}
}
