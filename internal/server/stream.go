package server

import (
	"crypto/sha256"
	"encoding/hex"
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
					_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
					w.Header().Set("Content-Type", mimeType)
					w.Header().Set("Cache-Control", "private, no-store")
					var content io.ReadSeeker = file
					etag := fmt.Sprintf(`"%x-%x"`, stat.ModTime().UnixNano(), stat.Size())
					if audioIdx, ok := parseAudioTrackQuery(r); ok {
						if wrapped, patched := wrapAudioSelectedContent(file, stat.Size(), stat.Name(), audioIdx); patched {
							content = wrapped
							etag = fmt.Sprintf(`"%x-%x-a%d"`, stat.ModTime().UnixNano(), stat.Size(), audioIdx)
						}
					}
					w.Header().Set("ETag", etag)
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
	if !meta.SizeKnown {
		// Unknown-length chunked HTTP transfers grow progressively until upstream EOF;
		// http.ServeContent would lock Content-Length/Content-Range to partial bytes on disk.
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, reader)
		}
		return
	}
	var streamContent io.ReadSeeker = reader
	relSum := sha256.Sum256([]byte(rel))
	relTag := hex.EncodeToString(relSum[:6])
	if meta.Size > 0 {
		etag := fmt.Sprintf(`"stream-%s-%x"`, relTag, meta.Size)
		if audioIdx, ok := parseAudioTrackQuery(r); ok {
			if wrapped, patched := wrapAudioSelectedContent(reader, meta.Size, path.Base(rel), audioIdx); patched {
				streamContent = wrapped
				etag = fmt.Sprintf(`"stream-%s-%x-a%d"`, relTag, meta.Size, audioIdx)
			}
		}
		w.Header().Set("ETag", etag)
	}
	http.ServeContent(w, r, path.Base(rel), time.Time{}, streamContent)
}

// serveTorrentStream resolves an active torrent by infohash and streams either
// the explicitly requested file (?file=<relPath>) or the largest playable
// video/audio file in that torrent sequentially while downloading.
func (s *Server) serveTorrentStream(w http.ResponseWriter, r *http.Request, hash string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	hash = strings.TrimSpace(hash)
	if hash == "" {
		http.NotFound(w, r)
		return
	}
	files, err := s.engine.GetTorrentFiles(hash)
	if err != nil || len(files) == 0 {
		http.NotFound(w, r)
		return
	}
	wantFile := strings.TrimSpace(r.URL.Query().Get("file"))
	target := ""
	if wantFile != "" {
		cleanWant := strings.TrimPrefix(path.Clean("/"+wantFile), "/")
		for _, f := range files {
			if f.Path == cleanWant {
				target = f.Path
				break
			}
		}
		if target == "" {
			http.NotFound(w, r)
			return
		}
	} else {
		var bestSize int64 = -1
		for _, f := range files {
			ext := strings.ToLower(path.Ext(f.Path))
			mime := mediaTypes[ext]
			if strings.HasPrefix(mime, "video/") && f.Size > bestSize {
				bestSize = f.Size
				target = f.Path
			}
		}
		if target == "" {
			for _, f := range files {
				ext := strings.ToLower(path.Ext(f.Path))
				if mediaTypes[ext] != "" && f.Size > bestSize {
					bestSize = f.Size
					target = f.Path
				}
			}
		}
		if target == "" {
			http.Error(w, "No playable audio or video files in this torrent", http.StatusBadRequest)
			return
		}
	}
	s.serveStreamDownload(w, r, target)
}
