package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const mediaDiscoveryInterval = time.Minute

func (m *mediaLibraryManager) discoveryWorker(ctx context.Context) {
	for {
		err := m.discoverExisting(ctx)
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		m.discoveryError = ""
		if err != nil {
			m.discoveryError = "Existing library videos could not all be scanned; discovery will retry."
			log.Printf("Discover existing media: %v", err)
		}
		m.mu.Unlock()
		m.wakeMetadata()
		timer := time.NewTimer(mediaDiscoveryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-m.discoveryWake:
			timer.Stop()
		}
	}
}

func (m *mediaLibraryManager) discoveryWarning() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return strings.TrimSpace(m.discoveryError + " " + m.archiveError)
}

func (m *mediaLibraryManager) reviewVersion() uint64 {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reviewRevision
}

// Enumerate in batches outside opMu; mutations only wait for one small batch.
func (m *mediaLibraryManager) discoverExisting(ctx context.Context) error {
	config := m.server.engine.Config()
	directories := append([]string{config.DownloadDirectory}, config.MediaRoots()...)
	var failures []error
	for _, directory := range directories {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := m.discoverDirectory(ctx, directory); err != nil {
			failures = append(failures, fmt.Errorf("scan media directory: %w", err))
		}
	}
	return errors.Join(failures...)
}

func (m *mediaLibraryManager) discoverDirectory(ctx context.Context, directory string) error {
	folders := []string{"."}
	seen := make(map[string]bool)
	var batch []libraryItem
	for len(folders) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := folders[len(folders)-1]
		folders = folders[:len(folders)-1]
		var root *os.Root
		var err error
		if name == "." {
			root, err = os.OpenRoot(directory)
		} else {
			root, err = openDownloadRoot(directory, name)
		}
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, errInvalidDownload) {
			if name == "." {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		folder, err := root.Open(name)
		root.Close()
		if err != nil {
			return err
		}
		err = func() error {
			defer folder.Close()
			for {
				if err := ctx.Err(); err != nil {
					return err
				}
				entries, readErr := folder.ReadDir(128)
				if readErr != nil && !errors.Is(readErr, io.EOF) {
					return readErr
				}
				for _, entry := range entries {
					relative := path.Join(name, entry.Name())
					if !validDownloadPath(relative) || entry.Type()&os.ModeSymlink != 0 {
						continue
					}
					if entry.IsDir() {
						folders = append(folders, relative)
						continue
					}
					if !entry.Type().IsRegular() || !isAudioVideoPath(relative) {
						continue
					}
					candidate, err := archiveCandidate(directory, relative)
					if errors.Is(err, os.ErrNotExist) {
						continue
					}
					if err != nil {
						return err
					}
					if !candidate {
						continue
					}
					seen[relative] = true
					batch = append(batch, libraryItem{Path: relative})
					if len(batch) == 128 {
						if err := m.importExisting(ctx, directory, batch); err != nil {
							return err
						}
						batch = batch[:0]
					}
				}
				if errors.Is(readErr, io.EOF) {
					return nil
				}
			}
		}()
		if err != nil {
			return err
		}
	}
	if err := m.importExisting(ctx, directory, batch); err != nil {
		return err
	}
	return m.removeMissingExisting(ctx, directory, seen)
}

func existingMediaID(directory, name string, info os.FileInfo) string {
	return stableMediaItemID("library:"+directory, name+"\x00"+strconv.FormatInt(info.Size(), 10)+"\x00"+strconv.FormatInt(info.ModTime().UnixNano(), 10))
}

func isEphemeralLibraryItem(item mediaLibraryItem) bool {
	return item.Origin == "library" &&
		item.AcquisitionID == "" &&
		item.InfoHash == "" &&
		item.Archive == nil &&
		item.Decision == "undecided" &&
		item.CompletedAt.IsZero()
}

func (m *mediaLibraryManager) importExisting(ctx context.Context, directory string, files []libraryItem) error {
	m.server.opMu.Lock()
	defer m.server.opMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !m.server.mediaDirectoryAvailable(directory) {
		return errors.New("download directory changed during media discovery")
	}
	names := make([]string, len(files))
	for index, file := range files {
		names[index] = file.Path
	}
	ready := map[string]bool{}
	incomplete := map[string]bool{}
	if directory == m.server.engine.Config().DownloadDirectory {
		ready = m.server.engine.FilesReady(names)
		incomplete = m.server.engine.FilesIncomplete(names)
	} else {
		for _, name := range names {
			ready[name] = true
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	known := make(map[string]mediaLibraryItem)
	register := func(name string, item mediaLibraryItem) {
		priority := func(item mediaLibraryItem) int {
			if item.DeleteState == "deleted" {
				return 0
			}
			if item.DownloadDirectory == directory && item.Path == name {
				return 2
			}
			return 1
		}
		previous, exists := known[name]
		if !exists || priority(item) > priority(previous) ||
			priority(item) == priority(previous) && item.CreatedAt.After(previous.CreatedAt) {
			known[name] = item
		}
	}
	for _, item := range m.items {
		if item.Archive != nil {
			if item.Archive.SourceDirectory == directory {
				register(item.Archive.SourcePath, item)
			}
			if item.Archive.Directory == directory {
				register(item.Archive.Path, item)
			}
		}
		if item.DownloadDirectory == directory {
			register(item.Path, item)
		}
	}
	previous := make(map[string]mediaLibraryItem)
	var created, retired []string
	committed := false
	defer func() {
		if !committed {
			for _, id := range created {
				delete(m.items, id)
			}
			for id, item := range previous {
				m.items[id] = item
			}
		}
	}()
	now := time.Now().UTC()
	for _, file := range files {
		if incomplete[file.Path] {
			continue
		}
		old, exists := known[file.Path]
		replacedArchive := false
		if exists && old.Archive != nil && old.Archive.Directory == directory && old.Archive.Path == file.Path {
			if old.DownloadDirectory != directory || old.DeleteState != "active" {
				continue
			}
			current, info, err := openMediaFile(directory, file.Path)
			if current != nil {
				current.Close()
			}
			if err != nil {
				return err
			}
			if info.Size() == old.Size && info.ModTime().Equal(old.FileModifiedAt) {
				if old.ContentState == "missing" {
					previous[old.ID] = old
					old.ContentState, old.UpdatedAt = "ready", now
					m.items[old.ID] = old
				}
				continue
			}
			replacedArchive = true
		}
		if exists && old.Archive != nil && old.Archive.SourceDirectory == directory {
			root, err := openDownloadRoot(directory, file.Path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			info, err := root.Stat(file.Path)
			root.Close()
			if err != nil {
				return err
			}
			if info.Size() == old.Size && info.ModTime().Equal(old.Archive.SourceModifiedAt) {
				continue
			}
			exists = false
		}
		if exists && (old.DeleteState == "deleting" || !replacedArchive && (old.Origin != "library" || old.AcquisitionID != "")) {
			continue
		}
		root, err := openDownloadRoot(directory, file.Path)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, errInvalidDownload) {
			continue
		}
		if err != nil {
			return err
		}
		info, err := root.Stat(file.Path)
		root.Close()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		id := existingMediaID(directory, file.Path, info)
		if exists && (old.Size == info.Size() && old.FileModifiedAt.Equal(info.ModTime()) ||
			!ready[file.Path] && old.DeleteState == "active" && isEphemeralLibraryItem(old)) {
			id = old.ID
		}
		item, same := m.items[id]
		if !same && m.jobs[id] != nil {
			continue
		}
		if same && item.DeleteState != "active" {
			continue
		}
		if !same {
			if exists && old.DeleteState == "active" {
				if job := m.jobs[old.ID]; job != nil {
					job.cancel()
					previous[old.ID] = old
					old.ContentState, old.UpdatedAt = "checking", now
					m.items[old.ID] = old
					continue
				}
				previous[old.ID] = old
				if isEphemeralLibraryItem(old) {
					delete(m.items, old.ID)
				} else {
					old.DeleteState, old.ContentState, old.PreviewState = "deleted", "deleted", "deleted"
					m.items[old.ID] = old
				}
				retired = append(retired, old.ID)
			}
			item = mediaLibraryItem{
				ID: id, Origin: "library", DownloadDirectory: directory,
				Path: file.Path, DeletePath: file.Path, FileName: path.Base(file.Path), Size: info.Size(),
				FileModifiedAt: info.ModTime(), ContentState: "checking", PreviewState: "pending",
				Decision: "undecided", DeleteState: "active", CreatedAt: now, UpdatedAt: now,
			}
			created = append(created, id)
		}
		if !isVideoPath(item.Path) {
			item.PreviewState = "not-applicable"
		}
		if directory != m.server.engine.Config().DownloadDirectory && item.LibraryGroup == "" {
			if group := organizedMediaGroup(item.Path); group != "" {
				if same {
					if _, recorded := previous[id]; !recorded {
						previous[id] = item
					}
				}
				item.LibraryGroup = group
			}
		}
		state := "checking"
		if !ready[file.Path] {
			state = "acquiring"
		} else if same && info.Size() > 0 {
			state = "ready"
		}
		if item.ContentState != state {
			if same {
				if _, recorded := previous[id]; !recorded {
					previous[id] = item
				}
			}
			item.ContentState, item.UpdatedAt = state, now
			if state != "ready" {
				if job := m.jobs[id]; job != nil {
					job.cancel()
				}
			}
			if state == "ready" && item.CompletedAt.IsZero() {
				item.CompletedAt = now
			}
		}
		m.items[id] = item
	}
	if len(previous)+len(created) == 0 {
		return nil
	}
	if err := m.saveLocked(); err != nil {
		return fmt.Errorf("save discovered media: %w", err)
	}
	committed = true
	m.reviewRevision++
	for _, id := range retired {
		delete(m.queued, id)
		m.removePreviewCacheLocked(id)
	}
	return nil
}

func (m *mediaLibraryManager) removeMissingExisting(ctx context.Context, directory string, seen map[string]bool) error {
	m.server.opMu.Lock()
	defer m.server.opMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !m.server.mediaDirectoryAvailable(directory) {
		return errors.New("download directory changed during media discovery")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return fmt.Errorf("open media directory for cleanup: %w", err)
	}
	defer root.Close()
	folder, err := root.Open(".")
	if err != nil {
		return fmt.Errorf("open media directory for cleanup: %w", err)
	}
	_, readErr := folder.ReadDir(1)
	closeErr := folder.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) || closeErr != nil {
		return fmt.Errorf("read media directory for cleanup: %w", errors.Join(readErr, closeErr))
	}
	engineReady := directory == m.server.engine.Config().DownloadDirectory && m.server.engine.Ready()
	var activeHashes map[string]bool
	if engineReady {
		summaries := m.server.engine.GetTorrentSummaries()
		activeHashes = make(map[string]bool, len(summaries))
		for hash := range summaries {
			activeHashes[hash] = true
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	previous := make(map[string]mediaLibraryItem)
	for id, item := range m.items {
		if err := ctx.Err(); err != nil {
			return err
		}
		uncompletedAbandoned := isEphemeralLibraryItem(item) ||
			(engineReady && item.InfoHash != "" && item.Archive == nil && item.CompletedAt.IsZero() && !activeHashes[item.InfoHash])
		if item.DownloadDirectory != directory || item.DeleteState != "active" || seen[item.Path] ||
			(item.ContentState != "ready" && item.ContentState != "missing" && item.CompletedAt.IsZero() && !uncompletedAbandoned) ||
			m.archiveJobs[id] != nil {
			continue
		}
		file, _, err := openMediaFile(directory, item.Path)
		if file != nil {
			file.Close()
		}
		if err == nil {
			continue // A move or new file can be published after directory enumeration.
		}
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errInvalidDownload) {
			return fmt.Errorf("check missing media: %w", err)
		}
		previous[id] = item
	}
	if len(previous) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	originalRoot, err := root.Stat(".")
	if err != nil {
		return fmt.Errorf("check scanned media directory: %w", err)
	}
	currentRoot, err := os.Stat(directory)
	if err != nil {
		return fmt.Errorf("check current media directory: %w", err)
	}
	if !os.SameFile(originalRoot, currentRoot) {
		return errors.New("media directory changed during cleanup; discovery will retry")
	}
	previousAcquisitions := make(map[string]mediaAcquisition)
	for id := range previous {
		delete(m.items, id)
	}
	for id, acquisition := range m.acquisitions {
		if _, removed := previous[acquisition.ItemID]; removed {
			previousAcquisitions[id] = acquisition
			acquisition.ItemID, acquisition.ContentState = "", "missing"
			m.acquisitions[id] = acquisition
		}
	}
	if err := m.saveLocked(); err != nil {
		for id, item := range previous {
			m.items[id] = item
		}
		for id, acquisition := range previousAcquisitions {
			m.acquisitions[id] = acquisition
		}
		return fmt.Errorf("save missing media cleanup: %w", err)
	}
	for id := range previous {
		delete(m.queued, id)
		if job := m.jobs[id]; job != nil {
			job.cancel()
		} else {
			m.removePreviewCacheLocked(id)
		}
	}
	m.reviewRevision++
	return nil
}

func (m *mediaLibraryManager) removePreviewCacheLocked(id string) {
	if err := os.RemoveAll(filepath.Join(m.previewRoot, id)); err != nil {
		log.Printf("Remove media previews: %v", err)
	}
}
