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

const (
	maintenanceInterval      = time.Second
	stallGracePeriod         = 60 * time.Second
	stallAlmostDoneGrace     = 3 * time.Minute
	stallSlowGracePeriod     = 2 * time.Minute
	stallMinRateBytesPerSec  = 1024
	stallSlowRateBytesPerSec = 50 << 10 // 50 KiB/s slow-leech floor
	almostDoneProtectPct     = 85.0
	metadataTimeoutPeriod    = 10 * time.Minute
	stallResetProgressBytes  = 64 << 10
	stallBaseCooldown        = 2 * time.Minute
	stallMaxCooldown         = 16 * time.Minute
)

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
	e.scheduleAtLocked(time.Now(), force)
}

func (e *Engine) scheduleAtLocked(now time.Time, force bool) {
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
	inCooldown := func(t *Torrent) bool {
		return !t.cooldownUntil.IsZero() && now.Before(t.cooldownUntil)
	}
	sort.Slice(entries, func(i, j int) bool {
		ci, cj := inCooldown(entries[i]), inCooldown(entries[j])
		if ci != cj {
			return !ci
		}
		if ci && cj {
			if entries[i].StallCount != entries[j].StallCount {
				return entries[i].StallCount < entries[j].StallCount
			}
			if !entries[i].cooldownUntil.Equal(entries[j].cooldownUntil) {
				return entries[i].cooldownUntil.Before(entries[j].cooldownUntil)
			}
		}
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
			t.activeSince = time.Time{}
			continue
		}
		if e.config.MaxActiveDownloads == 0 || active < e.config.MaxActiveDownloads {
			t.Active = true
			active++
			if t.activeSince.IsZero() {
				curBytes := t.SelectedDownloaded
				if curBytes == 0 {
					curBytes = t.Downloaded
				}
				t.activeSince = now
				t.lastProgressAt = now
				t.lastProgressBytes = curBytes
			}
		} else {
			t.Queued = true
			t.activeSince = time.Time{}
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

func stallCooldownFor(stalls int) time.Duration {
	if stalls <= 1 {
		return stallBaseCooldown
	}
	shift := stalls - 1
	if shift > 4 {
		shift = 4
	}
	d := stallBaseCooldown << shift
	if d > stallMaxCooldown {
		return stallMaxCooldown
	}
	return d
}

// heuristicRotateStalledLocked yields active download slots held by zero-speed
// or chronically slow (<50 KiB/s) transfers whenever queued candidates are
// waiting, protects almost-done (>=85%) transfers, and pauses magnets stuck in
// metadata resolution beyond metadataTimeoutPeriod.
func (e *Engine) heuristicRotateStalledLocked(now time.Time) {
	// 1. Timeout magnets stuck resolving metadata with no reachable peers.
	for _, t := range e.ts {
		if t.isExternal() || !t.Started || t.Review || t.Error != "" || t.metadataReady {
			t.metadataStartedAt = time.Time{}
			continue
		}
		if t.metadataStartedAt.IsZero() {
			t.metadataStartedAt = now
			continue
		}
		if now.Sub(t.metadataStartedAt) >= metadataTimeoutPeriod {
			t.Started = false
			t.Error = "Metadata timeout (no active peers found)"
			t.StallCount++
			t.metadataStartedAt = time.Time{}
			log.Printf("[scheduler] paused metadata-stuck magnet %q after %s", t.Name, metadataTimeoutPeriod)
		}
	}

	if e.config.MaxActiveDownloads <= 0 {
		return
	}
	queuedReady := 0
	queuedTotal := 0
	for _, t := range e.ts {
		if !t.Queued || !t.Started || t.Review || t.Error != "" || t.SelectedReady {
			continue
		}
		queuedTotal++
		if t.cooldownUntil.IsZero() || !now.Before(t.cooldownUntil) {
			queuedReady++
		}
	}
	if queuedTotal == 0 {
		return
	}
	for _, t := range e.ts {
		if !t.Active || !t.Started || t.Review || t.Error != "" || t.SelectedReady {
			continue
		}
		curBytes := t.SelectedDownloaded
		if curBytes == 0 {
			curBytes = t.Downloaded
		}
		if t.activeSince.IsZero() {
			t.activeSince = now
			t.lastProgressAt = now
			t.lastProgressBytes = curBytes
			t.slowSince = time.Time{}
			continue
		}
		almostDone := t.Percent >= almostDoneProtectPct
		rate := float64(t.DownloadRate)

		// Track healthy throughput (>= 50 KiB/s): reset slow/stall markers.
		if rate >= stallSlowRateBytesPerSec {
			t.slowSince = time.Time{}
			t.lastProgressAt = now
			if curBytes > t.lastProgressBytes {
				if curBytes-t.lastProgressBytes >= stallResetProgressBytes {
					t.StallCount = 0
					t.cooldownUntil = time.Time{}
				}
				t.lastProgressBytes = curBytes
			}
			continue
		}

		// Track slow-leech (< 50 KiB/s) for non-almost-done transfers.
		if !almostDone {
			if t.slowSince.IsZero() {
				t.slowSince = now
			}
		} else {
			t.slowSince = time.Time{}
		}

		if curBytes > t.lastProgressBytes {
			delta := curBytes - t.lastProgressBytes
			t.lastProgressBytes = curBytes
			t.lastProgressAt = now
			if delta >= stallResetProgressBytes && rate >= stallSlowRateBytesPerSec {
				t.StallCount = 0
				t.cooldownUntil = time.Time{}
			}
		} else if rate >= stallMinRateBytesPerSec {
			t.lastProgressAt = now
		}

		zeroGrace := stallGracePeriod
		if almostDone {
			zeroGrace = stallAlmostDoneGrace
		}
		zeroStalled := now.Sub(t.lastProgressAt) >= zeroGrace
		slowStalled := !almostDone && !t.slowSince.IsZero() && now.Sub(t.slowSince) >= stallSlowGracePeriod
		if !zeroStalled && !slowStalled {
			continue
		}
		if queuedReady == 0 && queuedTotal == 0 {
			continue
		}
		reason := "0 B/s"
		stalledFor := now.Sub(t.lastProgressAt).Round(time.Second)
		if !zeroStalled && slowStalled {
			reason = fmt.Sprintf("%.1f KiB/s slow", rate/1024.0)
			stalledFor = now.Sub(t.slowSince).Round(time.Second)
		}
		t.StallCount++
		cooldown := stallCooldownFor(t.StallCount)
		t.cooldownUntil = now.Add(cooldown)
		t.queueOrder = e.allocateQueueOrderLocked()
		t.activeSince = time.Time{}
		t.slowSince = time.Time{}
		if queuedReady > 0 {
			queuedReady--
		}
		queuedTotal--
		log.Printf("[scheduler] rotated stalled transfer %q (%s for %s, stalls=%d, cooldown=%s)",
			t.Name, reason, stalledFor, t.StallCount, cooldown)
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
	e.heuristicRotateStalledLocked(now)
	e.scheduleAtLocked(now, false)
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
