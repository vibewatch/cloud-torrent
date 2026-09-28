package server

import (
	"errors"
	"github.com/jpillora/cloud-torrent/internal/engine"
	"io"
	"path"
	"strings"
)

func (m *mediaLibraryManager) annotateArchiveState(torrents map[string]*engine.Torrent) {
	config := m.server.engine.Config()
	if len(config.MediaDirectories) == 0 {
		return
	}
	m.mu.Lock()
	archived := make(map[string]bool)
	for _, item := range m.items {
		if item.Archive != nil && item.Archive.SourceDirectory == config.DownloadDirectory &&
			(item.DownloadDirectory == item.Archive.Directory || item.DeleteState == "deleted") {
			archived[item.Archive.SourcePath] = true
		}
	}
	warning := m.archiveError
	m.mu.Unlock()
	for hash, current := range torrents {
		if !(current.Ready || current.SelectedReady) || current.Review {
			continue
		}
		files, err := m.server.engine.GetTorrentFiles(hash)
		if err != nil {
			current.ArchiveState, current.ArchiveError = "error", "Unable to inspect completed files for library import."
			continue
		}
		for _, file := range files {
			if !file.Selected || !isVideoPath(file.Path) || file.Size <= 0 || archived[file.Path] {
				continue
			}
			candidate, err := archiveCandidate(config.DownloadDirectory, file.Path)
			if err != nil {
				current.ArchiveState, current.ArchiveError = "error", "Unable to inspect completed files for library import."
				break
			}
			if !candidate {
				continue
			}
			current.ArchiveState = "pending"
			if warning != "" {
				current.ArchiveState, current.ArchiveError = "error", warning
			}
			break
		}
	}
}

func (m *mediaLibraryManager) sourceAwaitingArchive(name string) bool {
	torrents := m.server.engine.GetTorrentSummaries()
	m.annotateArchiveState(torrents)
	for hash, torrent := range torrents {
		if torrent.ArchiveState == "" {
			continue
		}

		files, err := m.server.engine.GetTorrentFiles(hash)
		if err != nil {
			return true
		}
		for _, file := range files {
			if file.Path == name {
				return true
			}
		}
	}
	return false
}

func (m *mediaLibraryManager) sourceStillDownloading(name string) bool {
	for hash, torrent := range m.server.engine.GetTorrentSummaries() {
		if torrent.Ready || torrent.SelectedReady || !torrent.Loaded {
			continue
		}
		files, err := m.server.engine.GetTorrentFiles(hash)
		if err != nil {
			return true
		}
		for _, file := range files {
			if file.Path == name {
				return true
			}
		}
	}
	return false
}

func archiveCandidate(directory, name string) (bool, error) {
	if !isVideoPath(name) {
		return false, nil
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".ts", ".mts", ".m2ts":
		// TypeScript shares these extensions. Never relocate source code as video.
		file, _, err := openMediaFile(directory, name)
		if err != nil {
			return false, err
		}
		defer file.Close()
		buffer := make([]byte, 1024)
		n, err := io.ReadFull(file, buffer)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return false, err
		}
		for _, stride := range []int{188, 192, 204} {
			for start := 0; start < stride && start+4*stride < n; start++ {
				if buffer[start] == 0x47 && buffer[start+stride] == 0x47 && buffer[start+2*stride] == 0x47 &&
					buffer[start+3*stride] == 0x47 && buffer[start+4*stride] == 0x47 {
					return true, nil
				}
			}
		}
		return false, nil
	default:
		return true, nil
	}
}
