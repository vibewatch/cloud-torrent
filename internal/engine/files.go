package engine

import (
	"path"

	"github.com/anacrolix/torrent"
)

func fileReady(t *torrent.Torrent, file *torrent.File) bool {
	if file.Length() == 0 || t.Complete().Bool() {
		return true
	}
	if file.BytesCompleted() < file.Length() {
		return false
	}
	for piece := file.BeginPieceIndex(); piece < file.EndPieceIndex(); piece++ {
		if !t.PieceState(piece).Complete {
			return false
		}
	}
	return true
}

// FilesReady checks verified completion for relative, slash-separated
// files or directories without building transfer or per-piece snapshots.
// Unmanaged files are ready; a path shared by torrents must be complete in all.
func (e *Engine) FilesReady(names []string) map[string]bool {
	e.mut.Lock()
	defer e.mut.Unlock()
	result := make(map[string]bool, len(names))
	for _, name := range names {
		result[name] = true
	}
	remaining := len(result)
	if e.client == nil || remaining == 0 {
		return result
	}
	for _, t := range e.ts {
		if t.t.Info() == nil || t.metadataReady && t.t.Complete().Bool() {
			continue
		}
		for _, file := range t.t.Files() {
			checked, incomplete := false, false
			for name := file.Path(); name != "." && name != ""; name = path.Dir(name) {
				if ready, requested := result[name]; !requested || !ready {
					continue
				}
				if !checked {
					incomplete = !t.metadataReady || !fileReady(t.t, file)
					checked = true
				}
				if incomplete {
					result[name] = false
					remaining--
					if remaining == 0 {
						return result
					}
				}
			}
		}
	}
	return result
}
