package engine

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/anacrolix/torrent"
)

const (
	// streamReadaheadBytes keeps a sliding 16 MiB priority window ahead of the
	// active playback position so sequential streaming stays smooth without
	// flooding memory or starving peer slots.
	streamReadaheadBytes = 16 << 20
)

// ErrStreamUnavailable indicates that no active torrent with loaded metadata
// manages the requested relative path.
var ErrStreamUnavailable = errors.New("file is not available in an active torrent")

// StreamFileMeta describes an active torrent file eligible for sequential piece streaming.
type StreamFileMeta struct {
	Path      string
	Size      int64
	SizeKnown bool
	Completed int64
	Ready     bool
}

type torrentStreamReader struct {
	torrent.Reader
	cancel context.CancelFunc
}

func (r *torrentStreamReader) Close() error {
	r.cancel()
	return r.Reader.Close()
}

// StreamFileInfo checks whether an active torrent manages relPath and returns
// its byte progress and piece completion status.
func (e *Engine) StreamFileInfo(relPath string) (StreamFileMeta, bool) {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil || relPath == "" {
		return StreamFileMeta{}, false
	}
	for _, t := range e.ts {
		if t.ext != nil {
			snap := t.ext.snapshot()
			sizeKnown := snap.protocol != ProtocolHTTP || snap.sizeKnown || snap.verified
			if snap.loaded && snap.path == relPath && (snap.size > 0 || !sizeKnown) {
				return StreamFileMeta{
					Path:      relPath,
					Size:      snap.size,
					SizeKnown: sizeKnown,
					Completed: snap.downloaded,
					Ready:     snap.verified,
				}, true
			}
			continue
		}
		if t.t == nil || !t.metadataReady || t.t.Info() == nil {
			continue
		}
		for _, f := range t.t.Files() {
			if f.Path() == relPath {
				return StreamFileMeta{
					Path:      relPath,
					Size:      f.Length(),
					SizeKnown: true,
					Completed: f.BytesCompleted(),
					Ready:     fileReady(t.t, f),
				}, true
			}
		}
	}
	return StreamFileMeta{}, false
}

// OpenStreamReader opens a responsive, seekable BitTorrent piece reader for an
// active torrent file, boosting header and tail container index pieces
// (MP4 moov / MKV Cues) so playback and ffprobe start rapidly while downloading.
func (e *Engine) OpenStreamReader(ctx context.Context, relPath string) (io.ReadSeekCloser, StreamFileMeta, error) {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil || e.closed {
		return nil, StreamFileMeta{}, ErrStreamUnavailable
	}
	for _, t := range e.ts {
		if t.ext != nil {
			snap := t.ext.snapshot()
			sizeKnown := snap.protocol != ProtocolHTTP || snap.sizeKnown || snap.verified
			if !snap.loaded || snap.path != relPath || (sizeKnown && snap.size <= 0) {
				continue
			}
			if !snap.verified && (!t.Started || t.Review || t.Error != "") {
				continue
			}
			full := filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(relPath))
			reader := &externalStreamReader{
				ctx:      ctx,
				e:        e,
				t:        t,
				fullPath: full,
				size:     snap.size,
			}
			if err := reader.ensureFile(); err != nil && (snap.verified || !errors.Is(err, os.ErrNotExist)) {
				return nil, StreamFileMeta{}, err
			}
			meta := StreamFileMeta{
				Path:      relPath,
				Size:      snap.size,
				SizeKnown: sizeKnown,
				Completed: snap.downloaded,
				Ready:     snap.verified,
			}
			return reader, meta, nil
		}
		if t.t == nil || !t.metadataReady || t.t.Info() == nil {
			continue
		}
		for _, f := range t.t.Files() {
			if f.Path() != relPath {
				continue
			}
			length := f.Length()
			if length <= 0 {
				return nil, StreamFileMeta{}, errors.New("cannot stream an empty file")
			}
			ready := fileReady(t.t, f)
			if !ready && (!t.Started || t.Review || t.Error != "") {
				continue
			}
			// Boost container header + tail index pieces on active downloads.
			if !ready {
				f.Download()
				begin := f.BeginPieceIndex()
				end := f.EndPieceIndex()
				for p := begin; p < min(begin+3, end); p++ {
					if !t.t.PieceState(p).Complete {
						t.t.Piece(p).SetPriority(torrent.PiecePriorityHigh)
					}
				}
				for p := max(begin, end-2); p < end; p++ {
					if !t.t.PieceState(p).Complete {
						t.t.Piece(p).SetPriority(torrent.PiecePriorityHigh)
					}
				}
			}
			readerCtx, cancel := context.WithCancel(ctx)
			r := f.NewReader()
			r.SetContext(readerCtx)
			r.SetResponsive()
			r.SetReadahead(streamReadaheadBytes)
			meta := StreamFileMeta{
				Path:      relPath,
				Size:      length,
				SizeKnown: true,
				Completed: f.BytesCompleted(),
				Ready:     ready,
			}
			return &torrentStreamReader{Reader: r, cancel: cancel}, meta, nil
		}
	}
	return nil, StreamFileMeta{}, ErrStreamUnavailable
}
