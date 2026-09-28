package server

import (
	"errors"
	"io"
	"path"
	"strings"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

func (m *mediaLibraryManager) annotateArchiveState(torrents map[string]*engine.Torrent) {
	m.mu.Lock()
	pending := make(map[string]string)
	for _, item := range m.items {
		if item.ImportRequested && item.Archive != nil && !item.Archive.SourceRemoved && item.DeleteState == "active" {
			pending[item.Archive.SourcePath] = item.StorageError
		}
	}
	m.mu.Unlock()
	if len(pending) == 0 {
		return
	}
	for hash, current := range torrents {
		if !(current.Ready || current.SelectedReady) || current.Review {
			continue
		}
		files, err := m.server.engine.GetTorrentFiles(hash)
		if err != nil {
			continue
		}
		for _, file := range files {
			if message, waiting := pending[file.Path]; waiting {
				current.ArchiveState = "pending"
				if message != "" {
					current.ArchiveState, current.ArchiveError = "error", message
					break
				}
			}
		}
	}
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
	if !isAudioVideoPath(name) {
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
