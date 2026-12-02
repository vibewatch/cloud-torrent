package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"
)

func importGroup(name string) string {
	if parent := path.Dir(name); parent != "." {
		return parent
	}
	return name
}

var errMediaImportBlocked = fmt.Errorf("%w: Another import or deletion is using this folder. Wait for it to finish, then choose Keep & import again.", errDownloadBusy)

// Caller holds m.mu. Published sources still belong to their import until cleanup.
func (m *mediaLibraryManager) importBlocked(item mediaLibraryItem) bool {
	return m.importBlockedFor(item, importGroup(item.Path))
}

func (m *mediaLibraryManager) importBlockedFor(item mediaLibraryItem, group string) bool {
	if item.ImportRequested || item.DownloadDirectory != m.server.engine.Config().DownloadDirectory {
		return false
	}
	for _, other := range m.items {
		if other.ID == item.ID {
			continue
		}
		if other.DownloadDirectory == item.DownloadDirectory && other.DeleteState == "deleting" &&
			(overlapsPath(other.Path, group) || overlapsPath(group, other.DeletePath)) {
			return true
		}
		plan := other.Archive
		if plan != nil && !plan.SourceRemoved && plan.SourceDirectory == item.DownloadDirectory &&
			(overlapsPath(plan.SourcePath, group) || overlapsPath(group, plan.Group)) {
			return true
		}
	}
	return false
}

func (m *mediaLibraryManager) requestImport(id string) error {
	return m.requestImportUnit(id, false)
}

func (m *mediaLibraryManager) canRequestImport(id string) error {
	item, exists := m.item(id)
	if !exists {
		return os.ErrNotExist
	}
	if item.ImportRequested {
		return nil
	}
	if isVideoPath(item.Path) && !identifiedVideo(item) {
		return errors.New("Movie or TV identity is unconfirmed; preview and confirm its title and year or episode before importing.")
	}
	plan := mediaImportPlan{Scope: "parent"}
	return m.prepareImportUnit(id, false, &plan, false, "")
}

func (m *mediaLibraryManager) requestImportUnit(id string, wholeUnit bool) error {
	item, exists := m.item(id)
	if !exists {
		return os.ErrNotExist
	}
	if item.ImportRequested {
		return m.prepareImportUnit(id, wholeUnit, nil, true, "")
	}
	if isVideoPath(item.Path) && !identifiedVideo(item) {
		return errors.New("Movie or TV identity is unconfirmed; preview and confirm its title and year or episode before importing.")
	}
	plan := mediaImportPlan{Scope: "parent"}
	if wholeUnit {
		plan.Scope = "folder"
	}
	if err := m.prepareImportUnit(id, wholeUnit, &plan, false, ""); err != nil {
		return err
	}
	return m.prepareImportUnit(id, wholeUnit, &plan, true, plan.Token)
}

func (m *mediaLibraryManager) prepareImportUnit(id string, wholeUnit bool, organized *mediaImportPlan, commit bool, token string) error {
	m.server.opMu.Lock()
	defer m.server.opMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	item, exists := m.items[id]
	if !exists || item.DeleteState != "active" {
		return os.ErrNotExist
	}
	for _, previous := range m.items {
		if previous.Archive != nil && previous.Archive.Layout != "original" && previous.DeleteState != "deleted" {
			return errors.New("wait for previous automatic imports to be restored before keeping media")
		}
	}
	if item.ImportRequested {
		if organized != nil {
			return errMediaImportBlocked
		}
		if wholeUnit && item.Archive != nil && item.Archive.Group != mediaUnitPath(item) {
			return errMediaImportBlocked
		}
		return nil
	}
	if organized == nil {
		return errors.New("Preview destination names and confirm the import before moving media.")
	}
	if isVideoPath(item.Path) && nonFeatureVideo(item) {
		return errors.New("Clips, samples, trailers and featurettes stay in downloads.")
	}
	config := m.server.engine.Config()
	if item.DownloadDirectory != config.DownloadDirectory || item.ContentState != "ready" {
		return errors.New("wait for the media download to complete before keeping it")
	}
	if !slices.Contains(config.MediaRoots(), config.DefaultMediaDirectory) {
		return errors.New("choose a default media location in Settings before keeping media")
	}
	group := importGroup(item.Path)
	if wholeUnit {
		group = mediaUnitPath(item)
	}
	if organized.Scope == "file" {
		group = item.Path
	}
	if !validDownloadPath(group) {
		return errors.New("invalid media folder")
	}
	category := suggestMediaOrganization(item).Category
	if organized.Naming.Category != "" {
		category = organized.Naming.Category
	}
	if wholeUnit {
		for _, member := range m.items {
			if mediaUnitID(member) == mediaUnitID(item) && member.DeleteState != "deleted" &&
				(member.ID == id || importSiblingReason(member, category) == "") && member.ContentState != "ready" {
				return errors.New("wait for all audio and video in this folder to finish downloading and verifying")
			}
		}
	}
	if m.importBlockedFor(item, group) {
		return errMediaImportBlocked
	}
	root, err := openDownloadRoot(config.DownloadDirectory, item.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	destination, err := os.OpenRoot(config.DefaultMediaDirectory)
	if err != nil {
		return err
	}
	defer destination.Close()
	byPath := make(map[string]mediaLibraryItem)
	for _, existing := range m.items {
		if existing.DownloadDirectory == config.DownloadDirectory && existing.DeleteState != "deleted" {
			byPath[existing.Path] = existing
		}
	}
	reserved := make(map[string]mediaLibraryItem)
	targets := make(map[string]string)
	subtitleTargets := make(map[string]bool)
	organized.Destination = config.DefaultMediaDirectory
	organized.Files = []mediaImportFile{}
	organized.Subtitles = nil
	organized.Skipped = nil
	if organized.Naming.Category == "" {
		organized.Naming = suggestMediaOrganization(item)
	}
	organized.Naming, err = validateMediaOrganization(organized.Naming)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	var skippedIdentities []string
	err = fs.WalkDir(root.FS(), group, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !validDownloadPath(name) || entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		candidate, err := archiveCandidate(config.DownloadDirectory, name)
		if err != nil || !candidate {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		current, known := byPath[name]
		if !known {
			current = mediaLibraryItem{
				ID: existingMediaID(config.DownloadDirectory, name, info), Origin: "library",
				DownloadDirectory: config.DownloadDirectory, Path: name, DeletePath: name, FileName: path.Base(name),
				Size: info.Size(), FileModifiedAt: info.ModTime(), CreatedAt: now, CompletedAt: now,
				DeleteState: "active", ContentState: "ready", PreviewState: "pending",
			}
		}
		if current.ID != id {
			if reason := importSiblingReason(current, category); reason != "" {
				organized.Skipped = append(organized.Skipped, mediaImportSkip{Source: name, Reason: reason})
				skippedIdentities = append(skippedIdentities, fmt.Sprintf("%s:%d:%d", name, info.Size(), info.ModTime().UnixNano()))
				return nil
			}
		}
		if known && (current.DeleteState != "active" || current.ImportRequested) {
			return errMediaImportBlocked
		}
		if known && current.ContentState != "ready" {
			return errors.New("wait for all selected media to finish downloading and verifying")
		}
		if known && (current.Size != info.Size() || !current.FileModifiedAt.IsZero() && !current.FileModifiedAt.Equal(info.ModTime())) {
			return errors.New("media changed; refresh the library before keeping it")
		}
		if info.Size() <= 0 || !m.server.downloadReady(name) || m.sourceStillDownloading(name) {
			return errors.New("wait for all audio and video in this folder to finish downloading and verifying")
		}
		if !isVideoPath(name) {
			current.PreviewState = "not-applicable"
		}
		naming := suggestMediaOrganization(current)
		if current.ID == id {
			naming = organized.Naming
		}
		if naming.Category == "series" && organized.Naming.Category == "series" &&
			strings.EqualFold(naming.Title, suggestMediaOrganization(item).Title) {
			naming.Title, naming.Year = organized.Naming.Title, organized.Naming.Year
		}
		if naming.Category == "music" && organized.Naming.Category == "music" &&
			path.Dir(current.Path) == path.Dir(item.Path) {
			naming.Artist, naming.Album, naming.Disc = organized.Naming.Artist, organized.Naming.Album, organized.Naming.Disc
		}
		target, err := organizedMediaPath(current, naming)
		if err != nil {
			return fmt.Errorf("organize %s: %w; import this file separately to confirm its metadata", current.FileName, err)
		}
		current.LibraryCategory, current.LibraryTitle = naming.Category, naming.Title
		current.Organization = &naming
		organized.Files = append(organized.Files, mediaImportFile{
			ID: current.ID, Source: name, Target: target, Category: naming.Category,
		})
		plan := &mediaArchive{
			Layout: "original", Group: group, SourceDirectory: config.DownloadDirectory, SourcePath: name,
			SourceModifiedAt: info.ModTime(), Directory: config.DefaultMediaDirectory, Path: target,
			Temporary: path.Join(path.Dir(target), ".archive-"+randomID()),
		}
		plan.Subtitles, err = m.archiveSubtitles(context.Background(), plan)
		if err != nil {
			return err
		}
		if organized != nil {
			for _, subtitle := range plan.Subtitles {
				if !subtitleTargets[subtitle.Path] {
					organized.Subtitles = append(organized.Subtitles, mediaImportFile{ID: current.ID,
						Source: subtitle.SourcePath, Target: subtitle.Path, Category: current.LibraryCategory})
					subtitleTargets[subtitle.Path] = true
				}
			}
			names := append([]string{target}, archiveSubtitlePaths(plan.Subtitles)...)
			for index, target := range names {
				if _, err := checkedOrganizedPath(target); err != nil {
					return err
				}
				source := name
				if index > 0 {
					source = plan.Subtitles[index-1].SourcePath
				}
				if previous, exists := targets[target]; exists {
					if index > 0 && previous == source {
						continue
					}
					return errors.New("two files would have the same organized name; import them separately with distinct titles")
				}
				targets[target] = source
				if _, err := destination.Lstat(target); err == nil {
					return errors.New("the organized destination already exists; choose a distinct title or resolve the conflict first")
				} else if !errors.Is(err, os.ErrNotExist) {
					return err
				}
				for _, other := range m.items {
					if other.Archive == nil || other.Archive.Directory != config.DefaultMediaDirectory || other.DeleteState == "deleted" {
						continue
					}
					if other.Archive.Path == target || slices.ContainsFunc(other.Archive.Subtitles, func(sub archiveSubtitle) bool { return sub.Path == target }) {
						return fmt.Errorf("%w: an import already owns this organized destination", errDownloadBusy)
					}
				}
			}
		}
		current.Archive, current.ImportRequested, current.Decision = plan, true, "kept"
		current.StorageError, current.UpdatedAt = "", now
		reserved[current.ID] = current
		return nil
	})
	if err != nil {
		return err
	}
	if _, exists := reserved[id]; !exists {
		return errors.New("selected file is not eligible audio or video")
	}
	if organized != nil {
		identities := make([]string, 0, len(organized.Files))
		for _, file := range organized.Files {
			current := reserved[file.ID]
			identities = append(identities, fmt.Sprintf("%s:%d:%d", file.Source, current.Size, current.Archive.SourceModifiedAt.UnixNano()))
			for _, subtitle := range current.Archive.Subtitles {
				identities = append(identities, fmt.Sprintf("%s:%d:%d", subtitle.SourcePath, subtitle.Size, subtitle.ModifiedAt.UnixNano()))
			}
		}
		identities = append(identities, skippedIdentities...)
		data, err := json.Marshal(struct {
			Naming      mediaOrganization
			Scope       string
			Destination string
			Files       []mediaImportFile
			Subtitles   []mediaImportFile
			Skipped     []mediaImportSkip
			Identities  []string
		}{organized.Naming, organized.Scope, organized.Destination, organized.Files, organized.Subtitles, organized.Skipped, identities})
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		organized.Token = hex.EncodeToString(sum[:])
		if !commit {
			return nil
		}
		if token == "" || token != organized.Token {
			return errors.New("the import plan changed; preview the names again before importing")
		}
	}
	previous := make(map[string]mediaLibraryItem)
	for key, current := range reserved {
		if old, exists := m.items[key]; exists {
			previous[key] = old
		}
		m.items[key] = current
	}
	if err := m.saveLocked(); err != nil {
		for key := range reserved {
			if old, exists := previous[key]; exists {
				m.items[key] = old
			} else {
				delete(m.items, key)
			}
		}
		return err
	}
	m.reviewRevision++
	return nil
}

func (m *mediaLibraryManager) setImportError(id string, failure error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, exists := m.items[id]
	if !exists {
		return
	}
	message := ""
	if failure != nil {
		message = "Unable to move kept media. Check the destination, conflicts and free space; import will retry."
	}
	if item.StorageError == message {
		return
	}
	item.StorageError = message
	m.items[id] = item
	m.reconcileDirty = true
	m.reviewRevision++
}

func (m *mediaLibraryManager) groupPublished(plan *mediaArchive) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, item := range m.items {
		other := item.Archive
		if other != nil && other.SourceDirectory == plan.SourceDirectory && other.Group == plan.Group &&
			other.Directory == plan.Directory && item.DeleteState != "deleted" &&
			(item.DownloadDirectory != other.Directory || item.Path != other.Path) {
			return false
		}
	}
	return true
}

func (m *mediaLibraryManager) subtitleShared(directory, name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, item := range m.items {
		if item.DownloadDirectory != directory || item.DeleteState != "active" || item.Archive == nil {
			continue
		}
		for _, subtitle := range item.Archive.Subtitles {
			if subtitle.Path == name {
				return true
			}
		}
	}
	return false
}

func pruneEmptyMediaParents(directory, name string) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	for parent := path.Dir(name); validDownloadPath(parent); parent = path.Dir(parent) {
		info, err := root.Lstat(parent)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("media parent is no longer a regular directory")
		}
		if err := root.Remove(parent); err != nil {
			if errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.ENOTEMPTY) {
				return nil
			}
			return err
		}
	}
	return nil
}

func (m *mediaLibraryManager) describeStorage(item mediaLibraryItem) mediaLibraryItem {
	config := m.server.engine.Config()
	item.LibraryCategory = storedMediaCategory(item)
	item.KeepImports = item.DownloadDirectory == config.DownloadDirectory && config.MediaDirectories != nil
	item.MediaType = "video"
	if isAudioVideoPath(item.Path) && !isVideoPath(item.Path) {
		item.MediaType, item.PreviewState = "audio", "not-applicable"
	}
	if item.DownloadDirectory == config.DownloadDirectory {
		naming := suggestMediaOrganization(item)
		item.Organization = &naming
		item.StorageState = "staged"
		item.Location, item.LocationID = "Downloads", "downloads"
		if item.ImportRequested {
			item.StorageState = "importing"
		}
	} else {
		item.StorageState = "stored"
		if item.ImportRequested && item.Archive != nil && !item.Archive.SourceRemoved {
			item.StorageState = "importing"
		}
	}
	if item.StorageError != "" {
		item.StorageState = "error"
	}
	return item
}
