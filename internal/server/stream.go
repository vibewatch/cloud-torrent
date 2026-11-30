package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

// serveStreamDownload streams media files via HTTP Range requests either directly
// from verified disk storage or through responsive sequential BitTorrent piece
// prioritization while a torrent is actively downloading ("Play while downloading").
// Note: /download/{path} intentionally remains restricted to 100% verified files.
func (s *Server) serveStreamDownload(w http.ResponseWriter, r *http.Request, rawPath string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	rel := strings.TrimPrefix(path.Clean("/"+rawPath), "/")
	if !validDownloadPath(rel) {
		http.NotFound(w, r)
		return
	}
	ext := strings.ToLower(path.Ext(rel))
	mimeType := mediaTypes[ext]
	if mimeType == "" {
		http.Error(w, "Sequential streaming is only available for audio and video files", http.StatusBadRequest)
		return
	}

	s.opMu.Lock()
	directory := s.engine.Config().DownloadDirectory
	ready := s.mediaFileReady(directory, rel)
	if ready {
		root, err := openDownloadRoot(directory, rel)
		if err == nil {
			file, openErr := root.Open(rel)
			root.Close()
			if openErr == nil {
				stat, statErr := file.Stat()
				s.opMu.Unlock()
				if statErr == nil && stat.Mode().IsRegular() {
					defer file.Close()
					w.Header().Set("Content-Type", mimeType)
					w.Header().Set("Cache-Control", "private, no-store")
					var content io.ReadSeeker = file
					if audioIdx, ok := parseAudioTrackQuery(r); ok {
						if wrapped, patched := wrapAudioSelectedContent(file, stat.Size(), stat.Name(), audioIdx); patched {
							content = wrapped
							w.Header().Set("ETag", fmt.Sprintf(`"%x-%x-a%d"`, stat.ModTime().UnixNano(), stat.Size(), audioIdx))
						}
					}
					http.ServeContent(w, r, stat.Name(), stat.ModTime(), content)
					return
				}
				file.Close()
			} else {
				s.opMu.Unlock()
			}
		} else {
			s.opMu.Unlock()
		}
	} else {
		s.opMu.Unlock()
	}

	reader, meta, err := s.engine.OpenStreamReader(r.Context(), rel)
	if err != nil {
		if errors.Is(err, engine.ErrStreamUnavailable) || errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	defer reader.Close()

	// Disable rigid write deadlines because piece reads may legitimately wait a
	// few seconds while peers deliver pieces on demand.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "private, no-store")
	var streamContent io.ReadSeeker = reader
	if audioIdx, ok := parseAudioTrackQuery(r); ok && meta.Size > 0 {
		if wrapped, patched := wrapAudioSelectedContent(reader, meta.Size, path.Base(rel), audioIdx); patched {
			streamContent = wrapped
			w.Header().Set("ETag", fmt.Sprintf(`"stream-%x-a%d"`, meta.Size, audioIdx))
		}
	}
	http.ServeContent(w, r, path.Base(rel), time.Time{}, streamContent)
}
