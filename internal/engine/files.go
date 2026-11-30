package engine

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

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
		if t.ext != nil {
			snap := t.ext.snapshot()
			if !snap.loaded || snap.path == "" || snap.verified {
				continue
			}
			for name := snap.path; name != "." && name != ""; name = path.Dir(name) {
				if ready, requested := result[name]; requested && ready {
					result[name] = false
					remaining--
					if remaining == 0 {
						return result
					}
				}
			}
			continue
		}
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

func hasPartialExtension(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".part") || strings.HasSuffix(lower, ".!qb")
}

// FilesIncomplete reports relative, slash-separated files or directories that
// contain unmanaged leftover partial data from cancelled or incomplete downloads.
// Active torrents own their paths while present and are reported via torrent state instead.
func (e *Engine) FilesIncomplete(names []string) map[string]bool {
	e.mut.Lock()
	defer e.mut.Unlock()
	result := make(map[string]bool, len(names))
	if len(names) == 0 {
		return result
	}
	requested := make(map[string]bool, len(names))
	for _, name := range names {
		requested[name] = true
	}
	managed := make(map[string]bool)
	verified := make(map[string]bool)
	if e.client != nil {
		for _, t := range e.ts {
			if t.ext != nil {
				snap := t.ext.snapshot()
				if !snap.loaded || snap.path == "" {
					continue
				}
				managed[snap.path] = true
				if snap.verified {
					verified[snap.path] = true
				}
				continue
			}
			if t.t == nil || t.t.Info() == nil {
				continue
			}
			allDone := t.metadataReady && t.t.Complete().Bool()
			for _, file := range t.t.Files() {
				rel := file.Path()
				managed[rel] = true
				if allDone || (t.metadataReady && fileReady(t.t, file)) {
					verified[rel] = true
				}
			}
		}
	}
	for _, name := range names {
		if !managed[name] && hasPartialExtension(name) {
			result[name] = true
		}
	}
	if len(e.incomplete) == 0 {
		return result
	}
	pruned := false
	for item := range e.incomplete {
		if !validStateRelativePath(item) || verified[item] {
			delete(e.incomplete, item)
			pruned = true
			continue
		}
		if e.config.DownloadDirectory != "" {
			full := filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(item))
			if _, err := os.Lstat(full); errors.Is(err, os.ErrNotExist) {
				delete(e.incomplete, item)
				pruned = true
				continue
			}
		}
		if managed[item] {
			continue
		}
		for cur := item; cur != "." && cur != ""; cur = path.Dir(cur) {
			if requested[cur] {
				result[cur] = true
			}
		}
	}
	if pruned && e.cacheDir != "" && !e.closed {
		_ = e.saveLocked()
	}
	return result
}

// PathClassifier snapshots readiness and incomplete-leftover state under one
// lock so directory listings can classify entries without repeated locking.
func (e *Engine) PathClassifier() func(string) (ready, incomplete bool) {
	e.mut.Lock()
	defer e.mut.Unlock()
	unready := make(map[string]bool)
	managed := make(map[string]bool)
	verified := make(map[string]bool)
	if e.client != nil {
		for _, t := range e.ts {
			if t.ext != nil {
				snap := t.ext.snapshot()
				if !snap.loaded || snap.path == "" {
					continue
				}
				managed[snap.path] = true
				if snap.verified {
					verified[snap.path] = true
					continue
				}
				for cur := snap.path; cur != "." && cur != ""; cur = path.Dir(cur) {
					unready[cur] = true
				}
				continue
			}
			if t.t == nil || t.t.Info() == nil {
				continue
			}
			allDone := t.metadataReady && t.t.Complete().Bool()
			for _, file := range t.t.Files() {
				rel := file.Path()
				managed[rel] = true
				done := allDone || (t.metadataReady && fileReady(t.t, file))
				if done {
					verified[rel] = true
					continue
				}
				for cur := rel; cur != "." && cur != ""; cur = path.Dir(cur) {
					unready[cur] = true
				}
			}
		}
	}
	incompletePaths := make(map[string]bool)
	pruned := false
	for item := range e.incomplete {
		if !validStateRelativePath(item) || verified[item] {
			delete(e.incomplete, item)
			pruned = true
			continue
		}
		if e.config.DownloadDirectory != "" {
			full := filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(item))
			if _, err := os.Lstat(full); errors.Is(err, os.ErrNotExist) {
				delete(e.incomplete, item)
				pruned = true
				continue
			}
		}
		if managed[item] {
			continue
		}
		for cur := item; cur != "." && cur != ""; cur = path.Dir(cur) {
			incompletePaths[cur] = true
		}
	}
	if pruned && e.cacheDir != "" && !e.closed {
		_ = e.saveLocked()
	}
	return func(relPath string) (bool, bool) {
		inc := incompletePaths[relPath] || (!managed[relPath] && hasPartialExtension(relPath))
		return !unready[relPath], inc
	}
}

func (e *Engine) verifiedByOtherTorrentLocked(excludeHash, relPath string) bool {
	for hash, other := range e.ts {
		if hash == excludeHash {
			continue
		}
		if other.ext != nil {
			snap := other.ext.snapshot()
			if snap.loaded && snap.verified && snap.path == relPath {
				return true
			}
			continue
		}
		if other.t == nil || other.t.Info() == nil || !other.metadataReady {
			continue
		}
		if other.t.Complete().Bool() {
			for _, file := range other.t.Files() {
				if file.Path() == relPath {
					return true
				}
			}
			continue
		}
		for _, file := range other.t.Files() {
			if file.Path() == relPath && fileReady(other.t, file) {
				return true
			}
		}
	}
	return false
}

func (e *Engine) pathUsedByOtherTorrentLocked(excludeHash, relRoot string) bool {
	if relRoot == "" {
		return false
	}
	for hash, other := range e.ts {
		if hash == excludeHash {
			continue
		}
		if other.ext != nil {
			snap := other.ext.snapshot()
			if snap.loaded && snap.path != "" {
				p := snap.path
				if p == relRoot || strings.HasPrefix(p, relRoot+"/") || strings.HasPrefix(relRoot, p+"/") {
					return true
				}
			}
			continue
		}
		if other.t == nil || other.t.Info() == nil {
			continue
		}
		for _, file := range other.t.Files() {
			p := file.Path()
			if p == relRoot || strings.HasPrefix(p, relRoot+"/") || strings.HasPrefix(relRoot, p+"/") {
				return true
			}
		}
	}
	return false
}

// reconcileRemovedTorrentFilesLocked updates e.incomplete before a torrent leaves e.ts,
// returning a previous snapshot when e.incomplete changed so callers can roll back on save failure.
func (e *Engine) reconcileRemovedTorrentFilesLocked(t *Torrent) (map[string]bool, bool) {
	if t == nil || e.config.DownloadDirectory == "" {
		return nil, false
	}
	if t.ext != nil {
		snap := t.ext.snapshot()
		if !snap.loaded || !validStateRelativePath(snap.path) {
			return nil, false
		}
		rel := snap.path
		if snap.verified {
			if e.incomplete[rel] {
				prev := make(map[string]bool, len(e.incomplete))
				for k, v := range e.incomplete {
					prev[k] = v
				}
				delete(e.incomplete, rel)
				return prev, true
			}
			return nil, false
		}
		if e.incomplete[rel] || e.verifiedByOtherTorrentLocked(t.InfoHash, rel) {
			return nil, false
		}
		full := filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(rel))
		if info, err := os.Lstat(full); err == nil && info.Mode().IsRegular() {
			prev := make(map[string]bool, len(e.incomplete))
			for k, v := range e.incomplete {
				prev[k] = v
			}
			if e.incomplete == nil {
				e.incomplete = make(map[string]bool)
			}
			e.incomplete[rel] = true
			return prev, true
		}
		return nil, false
	}
	if t.t == nil || t.t.Info() == nil {
		return nil, false
	}
	var snapshot map[string]bool
	changed := false
	ensureSnapshot := func() {
		if !changed {
			snapshot = make(map[string]bool, len(e.incomplete))
			for k, v := range e.incomplete {
				snapshot[k] = v
			}
			if e.incomplete == nil {
				e.incomplete = make(map[string]bool)
			}
			changed = true
		}
	}
	allDone := t.metadataReady && t.t.Complete().Bool()
	for _, file := range t.t.Files() {
		rel := file.Path()
		if !validStateRelativePath(rel) {
			continue
		}
		done := allDone || (t.metadataReady && fileReady(t.t, file))
		if done {
			if e.incomplete[rel] {
				ensureSnapshot()
				delete(e.incomplete, rel)
			}
			continue
		}
		if e.incomplete[rel] || e.verifiedByOtherTorrentLocked(t.InfoHash, rel) {
			continue
		}
		full := filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(rel))
		if info, err := os.Lstat(full); err == nil && info.Mode().IsRegular() {
			ensureSnapshot()
			e.incomplete[rel] = true
		}
	}
	return snapshot, changed
}

func (e *Engine) clearIncompletePathLocked(target string) (map[string]bool, bool) {
	if len(e.incomplete) == 0 || e.config.DownloadDirectory == "" {
		return nil, false
	}
	absTarget := target
	if !filepath.IsAbs(absTarget) {
		absTarget = filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(target))
	}
	absTarget = filepath.Clean(absTarget)
	var snapshot map[string]bool
	changed := false
	for item := range e.incomplete {
		full := filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(item))
		if containsPath(absTarget, full) {
			if !changed {
				snapshot = make(map[string]bool, len(e.incomplete))
				for k, v := range e.incomplete {
					snapshot[k] = v
				}
				changed = true
			}
			delete(e.incomplete, item)
		}
	}
	return snapshot, changed
}

func (e *Engine) ClearIncomplete(relPath string) error {
	e.mut.Lock()
	defer e.mut.Unlock()
	snapshot, changed := e.clearIncompletePathLocked(relPath)
	if !changed {
		return nil
	}
	if e.cacheDir == "" || e.closed {
		return nil
	}
	if err := e.saveLocked(); err != nil {
		e.incomplete = snapshot
		return err
	}
	return nil
}
