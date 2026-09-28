package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"
)

// Old automatic imports are reversed once, before discovery or Keep imports run.
// The archive remains journaled until the restored snapshot and cleanup are durable.
func (m *mediaLibraryManager) restoreLegacyArchives(ctx context.Context) error {
	m.server.opMu.Lock()
	defer m.server.opMu.Unlock()
	m.mu.Lock()
	var ids []string
	for id, item := range m.items {
		if item.Archive != nil && item.Archive.Layout != "original" && item.DeleteState != "deleted" {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	if err := m.backupBeforeRestore(); err != nil {
		return err
	}
	slices.Sort(ids)
	var failures []error
	restored := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := m.restoreLegacyItem(ctx, id); err != nil {
			failures = append(failures, fmt.Errorf("restore media item %s: %w", id, err))
		} else {
			restored++
		}
	}
	log.Printf("Restored previous automatic media imports: %d/%d", restored, len(ids))
	return errors.Join(failures...)
}

func (m *mediaLibraryManager) backupBeforeRestore() error {
	data, err := os.ReadFile(m.path)
	if err != nil {
		return err
	}
	backup := filepath.Join(filepath.Dir(m.path), "media-library.before-keep-import.json")
	if existing, err := os.ReadFile(backup); err == nil {
		var snapshot mediaLibrarySnapshot
		if json.Unmarshal(existing, &snapshot) != nil || snapshot.Items == nil {
			return errors.New("existing media restoration backup is invalid; preserve and repair it before retrying")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(backup), ".media-restore-backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := os.Link(file.Name(), backup); err != nil {
		return err
	}
	folder, err := os.Open(filepath.Dir(backup))
	if err != nil {
		return err
	}
	defer folder.Close()
	return folder.Sync()
}

func (m *mediaLibraryManager) restoreLegacyItem(ctx context.Context, id string) error {
	m.mu.Lock()
	item := m.items[id]
	plan := *item.Archive
	if plan.SourceDirectory != m.server.engine.Config().DownloadDirectory ||
		!m.server.mediaDirectoryAvailable(plan.Directory) || !validDownloadPath(plan.SourcePath) ||
		plan.Path != path.Join("Cloud Torrent", item.ID, item.FileName) {
		m.mu.Unlock()
		return errors.New("restore requires the recorded download and media directories; no files were changed")
	}
	for _, subtitle := range plan.Subtitles {
		if !validDownloadPath(subtitle.SourcePath) || !validDownloadPath(subtitle.Path) ||
			path.Dir(subtitle.Path) != path.Dir(plan.Path) ||
			path.Dir(subtitle.SourcePath) != path.Dir(plan.SourcePath) {
			m.mu.Unlock()
			return errors.New("invalid recorded subtitle ownership; no files were changed")
		}
	}
	previous := item
	plan.Restoring = true
	if plan.RestoreModifiedAt.IsZero() && item.DownloadDirectory == plan.Directory {
		plan.RestoreModifiedAt = item.FileModifiedAt
	}
	item.Archive = &plan
	m.items[id] = item
	if err := m.saveLocked(); err != nil {
		m.items[id] = previous
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()
	restoredInfo, err := restoreArchivedFile(ctx, plan.Directory, plan.Path, plan.SourceDirectory, plan.SourcePath,
		item.Size, plan.RestoreModifiedAt, plan.SourceModifiedAt, item.DownloadDirectory == plan.SourceDirectory)
	if err != nil {
		return err
	}
	for _, subtitle := range plan.Subtitles {
		if _, err := restoreArchivedFile(ctx, plan.Directory, subtitle.Path, plan.SourceDirectory, subtitle.SourcePath,
			subtitle.Size, time.Time{}, subtitle.ModifiedAt, item.DownloadDirectory == plan.SourceDirectory); err != nil {
			return err
		}
	}
	m.mu.Lock()
	item.DownloadDirectory, item.Path, item.DeletePath = plan.SourceDirectory, plan.SourcePath, plan.SourcePath
	item.FileModifiedAt = restoredInfo.ModTime()
	item.Decision, item.ImportRequested, item.StorageError = "undecided", false, ""
	item.ContentState, item.UpdatedAt = "ready", time.Now().UTC()
	m.items[id] = item
	err = m.saveLocked()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	for _, name := range append([]string{plan.Path}, restoredSubtitlePaths(plan.Subtitles)...) {
		root, err := openDownloadRoot(plan.Directory, name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		err = root.Remove(name)
		root.Close()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := pruneEmptyMediaParents(plan.Directory, plan.Path); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	item.Archive = nil
	m.items[id] = item
	if err := m.saveLocked(); err != nil {
		item.Archive = &plan
		m.items[id] = item
		return err
	}
	m.reviewRevision++
	return nil
}

func restoredSubtitlePaths(subtitles []archiveSubtitle) []string {
	names := make([]string, 0, len(subtitles))
	for _, subtitle := range subtitles {
		names = append(names, subtitle.Path)
	}
	return names
}

func restoreArchivedFile(ctx context.Context, archiveRoot, archiveName, sourceRoot, sourceName string,
	size int64, archiveTime, sourceTime time.Time, checkpointed bool) (os.FileInfo, error) {
	source, err := os.OpenRoot(sourceRoot)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	archived, info, err := openMediaFile(archiveRoot, archiveName)
	if errors.Is(err, os.ErrNotExist) && checkpointed {
		file, info, err := openMediaFile(sourceRoot, sourceName)
		if file != nil {
			file.Close()
		}
		if err != nil || info.Size() != size || !sourceTime.IsZero() && !info.ModTime().Equal(sourceTime) {
			return nil, errors.New("restored media is missing or changed")
		}
		return info, nil
	}
	if err != nil {
		return nil, err
	}
	defer archived.Close()
	if info.Size() != size || !archiveTime.IsZero() && !info.ModTime().Equal(archiveTime) && !info.ModTime().Equal(sourceTime) {
		return nil, errors.New("archived media changed; refusing to overwrite original content")
	}
	_, sourceErr := source.Lstat(sourceName)
	if sourceErr != nil && !errors.Is(sourceErr, os.ErrNotExist) {
		return nil, sourceErr
	}
	temporary := path.Join(path.Dir(sourceName), ".restore-"+stableMediaItemID(archiveRoot, archiveName))
	if err := publishArchivedVideo(ctx, archived, info, sourceRoot, sourceName, temporary); err != nil {
		return nil, err
	}
	if !sourceTime.IsZero() {
		if err := source.Chtimes(sourceName, sourceTime, sourceTime); err != nil {
			return nil, err
		}
	}
	file, restored, err := openMediaFile(sourceRoot, sourceName)
	if file != nil {
		err = errors.Join(err, file.Sync(), file.Close())
	}
	if err != nil {
		return nil, err
	}
	folder, err := source.Open(path.Dir(sourceName))
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	err = folder.Sync()
	return restored, err
}
