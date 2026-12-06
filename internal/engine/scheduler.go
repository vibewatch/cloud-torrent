package engine

import (
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"time"

	"github.com/anacrolix/torrent"
)

const maintenanceInterval = time.Second

func (e *Engine) watchWriteErrorsLocked(t *Torrent) {
	cancel := e.cancel
	underlying := t.t
	t.writeGeneration++
	generation := t.writeGeneration
	underlying.SetOnWriteChunkError(func(writeErr error) {
		e.handleWriteError(cancel, t, underlying, generation, writeErr)
	})
}

func (e *Engine) handleWriteError(cancel chan struct{}, t *Torrent, underlying *torrent.Torrent, generation uint64, writeErr error) {
	e.mut.Lock()
	defer e.mut.Unlock()
	if writeErr == nil || e.closed || e.cancel != cancel || e.ts[t.InfoHash] != t ||
		t.t != underlying || t.writeGeneration != generation {
		return
	}
	t.writeGeneration++
	t.Started = false
	t.CompletedAt = 0
	t.Error = "Write downloaded data: " + writeErr.Error()
	e.scheduleLocked(true)
	if err := e.saveLocked(); err != nil {
		t.Error += "; save paused state: " + err.Error()
	}
}

func (e *Engine) allocateQueueOrderLocked() uint64 {
	if e.nextQueueOrder == math.MaxUint64 {
		entries := make([]*Torrent, 0, len(e.ts))
		for _, t := range e.ts {
			if t.queueOrder != 0 {
				entries = append(entries, t)
			}
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].queueOrder == entries[j].queueOrder {
				return entries[i].InfoHash < entries[j].InfoHash
			}
			return entries[i].queueOrder < entries[j].queueOrder
		})
		for i, t := range entries {
			t.queueOrder = uint64(i + 1)
		}
		e.nextQueueOrder = uint64(len(entries))
	}
	e.nextQueueOrder++
	return e.nextQueueOrder
}

func (e *Engine) startMaintenanceLocked() {
	cancel := e.cancel
	e.maintenance.Add(1)
	go func() {
		defer e.maintenance.Done()
		ticker := time.NewTicker(maintenanceInterval)
		defer ticker.Stop()
		for {
			select {
			case <-cancel:
				return
			case now := <-ticker.C:
				e.mut.Lock()
				if e.cancel != cancel || e.client == nil {
					e.mut.Unlock()
					return
				}
				err := e.maintainLocked(now)
				message := ""
				if err != nil {
					message = err.Error()
				}
				if message != e.maintenanceErr {
					if err != nil {
						log.Printf("Maintain torrent queue: %v", err)
					}
					e.maintenanceErr = message
				}
				if now.Sub(e.lastNodeCacheFlush) >= nodeCacheFlushPeriod {
					e.persistNodeCachesLocked()
					e.lastNodeCacheFlush = now
				}
				e.mut.Unlock()
			}
		}
	}()
}

func (e *Engine) scheduleLocked(force bool) {
	entries := make([]*Torrent, 0, len(e.ts))
	previous := make(map[*Torrent][2]bool, len(e.ts))
	for _, t := range e.ts {
		previous[t] = [2]bool{t.Active, t.Queued}
		t.updateSummary(t.t)
		t.updateDiagnostics(e.config)
		t.Active = false
		t.Queued = false
		entries = append(entries, t)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].queueOrder == entries[j].queueOrder {
			return entries[i].InfoHash < entries[j].InfoHash
		}
		if entries[i].queueOrder == 0 {
			return false
		}
		if entries[j].queueOrder == 0 {
			return true
		}
		return entries[i].queueOrder < entries[j].queueOrder
	})
	active := 0
	for _, t := range entries {
		eligible := t.Started && !t.Review && t.Error == "" && ((t.isExternal() && !t.SelectedReady) || (t.Loaded && t.metadataReady && !t.SelectedReady))
		if !eligible {
			continue
		}
		if e.config.MaxActiveDownloads == 0 || active < e.config.MaxActiveDownloads {
			t.Active = true
			active++
		} else {
			t.Queued = true
		}
	}
	for _, t := range entries {
		before := previous[t]
		if force || before[0] != t.Active || before[1] != t.Queued {
			e.applyLocked(t)
		} else {
			t.updateDiagnostics(e.config)
		}
	}
}

func (e *Engine) maintainLocked(now time.Time) error {
	previous := make(map[*Torrent]int64, len(e.ts))
	due := make(map[string]*Torrent)
	changed := false
	var cutoff int64
	if e.config.CompletedRetentionHours > 0 {
		cutoff = now.Add(-time.Duration(e.config.CompletedRetentionHours) * time.Hour).Unix()
	}
	for hash, t := range e.ts {
		t.updateSummary(t.t)
		t.updateDiagnostics(e.config)
		previous[t] = t.CompletedAt
		complete := !t.Review && t.Loaded && t.metadataReady && t.SelectedReady
		if complete && t.CompletedAt == 0 {
			t.CompletedAt = now.Unix()
			changed = true
		} else if !complete && t.CompletedAt != 0 &&
			(t.SelectedSize <= 0 || t.SelectedDownloaded < t.SelectedSize) {
			t.CompletedAt = 0
			changed = true
		}
		if complete && cutoff != 0 && t.CompletedAt <= cutoff {
			due[hash] = t
		}
	}
	var prevIncomplete map[string]bool
	changedIncomplete := false
	for hash, t := range due {
		if snap, ok := e.reconcileRemovedTorrentFilesLocked(t); ok && !changedIncomplete {
			prevIncomplete = snap
			changedIncomplete = true
		}
		delete(e.ts, hash)
		changed = true
	}
	if changed {
		if err := e.saveLocked(); err != nil {
			for t, completedAt := range previous {
				t.CompletedAt = completedAt
			}
			for hash, t := range due {
				e.ts[hash] = t
			}
			if changedIncomplete {
				e.incomplete = prevIncomplete
			}
			e.scheduleLocked(false)
			return err
		}
	}
	for _, t := range due {
		if t.ext != nil {
			_ = t.ext.stop()
		} else {
			t.t.Drop()
		}
	}
	e.scheduleLocked(false)
	return nil
}

func (e *Engine) Maintain() error {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil || e.closed {
		return nil
	}
	return e.maintainLocked(time.Now())
}

// CompleteTorrent finishes and removes a verified download task while keeping
// its downloaded files on disk when seeding and explicit record retention are disabled.
func (e *Engine) CompleteTorrent(hash string) (bool, error) {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil || e.closed || e.config.CompletedRetentionHours > 0 {
		return false, nil
	}
	t, err := e.getTorrentLocked(hash)
	if err != nil {
		return false, nil
	}
	t.Update(t.t)
	t.updateDiagnostics(e.config)
	if e.config.EnableUpload && e.config.EnableSeeding && t.Protocol != ProtocolHTTP {
		return false, nil
	}
	if t.Review || t.Error != "" || !t.Loaded || !t.metadataReady || !t.SelectedReady || t.CompletedAt == 0 {
		return false, nil
	}
	prevIncomplete, changedIncomplete := e.reconcileRemovedTorrentFilesLocked(t)
	delete(e.ts, t.InfoHash)
	if err := e.saveLocked(); err != nil {
		e.ts[t.InfoHash] = t
		if changedIncomplete {
			e.incomplete = prevIncomplete
		}
		return false, err
	}
	var done <-chan struct{}
	if t.ext != nil {
		done = t.ext.stop()
	} else {
		t.t.Drop()
	}
	e.scheduleLocked(false)
	if done != nil {
		e.mut.Unlock()
		<-done
		e.mut.Lock()
	}
	return true, nil
}

type Selection struct {
	All            bool
	Files          []string
	FileIndices    []int
	ExcludeIndices []int
}

func resolveSelection(t *Torrent, selection Selection) (bool, map[string]bool, error) {
	selected := make(map[string]bool)
	indexMode := selection.FileIndices != nil || selection.ExcludeIndices != nil
	if indexMode {
		if len(selection.Files) != 0 {
			return false, nil, errors.New("select files by path or index, not both")
		}
		if selection.All {
			if selection.FileIndices != nil {
				return false, nil, errors.New("all-files selection cannot include file indices")
			}
			excluded := make(map[int]bool, len(selection.ExcludeIndices))
			for _, index := range selection.ExcludeIndices {
				if index < 0 || index >= len(t.Files) {
					return false, nil, fmt.Errorf("excluded file index %d is out of range", index)
				}
				if excluded[index] {
					return false, nil, fmt.Errorf("excluded file index %d appears more than once", index)
				}
				excluded[index] = true
			}
			if len(excluded) == 0 {
				return true, selected, nil
			}
			for index, file := range t.Files {
				if !excluded[index] {
					selected[file.Path] = true
				}
			}
			if len(selected) == 0 {
				return false, nil, errors.New("select at least one file")
			}
			return false, selected, nil
		}
		if selection.ExcludeIndices != nil {
			return false, nil, errors.New("partial selection cannot include excluded indices")
		}
		if len(selection.FileIndices) == 0 {
			return false, nil, errors.New("select at least one file")
		}
		seen := make(map[int]bool, len(selection.FileIndices))
		for _, index := range selection.FileIndices {
			if index < 0 || index >= len(t.Files) {
				return false, nil, fmt.Errorf("selected file index %d is out of range", index)
			}
			if seen[index] {
				return false, nil, fmt.Errorf("selected file index %d appears more than once", index)
			}
			seen[index] = true
			selected[t.Files[index].Path] = true
		}
		return false, selected, nil
	}
	if selection.All {
		if len(selection.Files) != 0 {
			return false, nil, errors.New("all-files selection cannot include file paths")
		}
		return true, selected, nil
	}
	if len(selection.Files) == 0 {
		return false, nil, errors.New("select at least one file")
	}
	available := make(map[string]bool, len(t.Files))
	for _, file := range t.Files {
		available[file.Path] = true
	}
	for _, path := range selection.Files {
		if path == "" {
			return false, nil, errors.New("selected file path cannot be empty")
		}
		if selected[path] {
			return false, nil, fmt.Errorf("selected file %q appears more than once", path)
		}
		if !available[path] {
			return false, nil, fmt.Errorf("file %q is not in the torrent", path)
		}
		selected[path] = true
	}
	return false, selected, nil
}

func (e *Engine) ConfirmSelection(infoHash string, selection Selection) error {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil || e.closed {
		return errors.New("engine is not configured")
	}
	t, err := e.getTorrentLocked(infoHash)
	if err != nil {
		return err
	}
	t.Update(t.t)
	if !t.Review {
		return errors.New("torrent is not awaiting file review")
	}
	if !t.Loaded || !t.metadataReady {
		return errors.New("torrent metadata is not ready")
	}
	if len(t.Files) == 0 {
		return errors.New("torrent does not contain any files")
	}
	all, selected, err := resolveSelection(t, selection)
	if err != nil {
		return err
	}
	previousStarted, previousReview := t.Started, t.Review
	previousAll, previousSelected := t.allFiles, t.selected
	previousOrder, previousCompleted := t.queueOrder, t.CompletedAt
	previousError := t.Error
	t.Started = true
	t.Review = false
	t.allFiles = all
	t.selected = selected
	t.queueOrder = e.allocateQueueOrderLocked()
	t.CompletedAt = 0
	t.Error = ""
	if err := e.saveLocked(); err != nil {
		t.Started, t.Review = previousStarted, previousReview
		t.allFiles, t.selected = previousAll, previousSelected
		t.queueOrder, t.CompletedAt = previousOrder, previousCompleted
		t.Error = previousError
		return err
	}
	e.scheduleLocked(true)
	return nil
}
