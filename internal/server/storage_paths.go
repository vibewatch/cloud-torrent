package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

func (s *Server) initialConfiguration() (engine.Config, error) {
	if s.ConfigPath == "" {
		return engine.Config{}, errors.New("configuration file path must not be empty")
	}
	configPath, err := filepath.Abs(s.ConfigPath)
	if err != nil {
		return engine.Config{}, fmt.Errorf("configuration file path: %w", err)
	}
	s.ConfigPath = configPath
	if s.CatalogPath != "" {
		s.CatalogPath, err = filepath.Abs(s.CatalogPath)
		if err != nil {
			return engine.Config{}, fmt.Errorf("catalog file path: %w", err)
		}
	}
	data, err := os.ReadFile(s.ConfigPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return engine.Config{}, fmt.Errorf("read configuration: %w", err)
	}
	base := filepath.Dir(filepath.Dir(s.ConfigPath))
	if errors.Is(err, os.ErrNotExist) && s.ConfigPath == filepath.Join(base, "config", "cloud-torrent.json") {
		if _, legacyErr := os.Stat(filepath.Join(base, "cloud-torrent.json")); legacyErr == nil {
			return engine.Config{}, errors.New("legacy cloud-torrent.json found outside the configuration folder; move settings, catalogs, media-library.json and media-previews into config before starting, keeping media and downloads in separate sibling folders")
		} else if !errors.Is(legacyErr, os.ErrNotExist) {
			return engine.Config{}, fmt.Errorf("check legacy configuration: %w", legacyErr)
		}
	}
	download := s.DownloadDirectory
	if download == "" {
		download = filepath.Join(base, "downloads")
	}
	media := s.MediaDirectory
	if media == "" {
		media = filepath.Join(base, "media")
	}
	config := engine.Config{
		DownloadDirectory: download, MediaDirectories: []engine.MediaDirectory{{Name: "Media", Path: media}},
		EnableUpload: true, AutoStart: true, IncomingPort: 50007,
	}
	if len(data) != 0 {
		config.MediaDirectories = nil
		if err := decodeConfiguration(data, &config); err != nil {
			return engine.Config{}, fmt.Errorf("decode configuration: %w", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(s.ConfigPath), 0o700); err != nil {
		return engine.Config{}, fmt.Errorf("create configuration directory: %w", err)
	}
	return config, nil
}
