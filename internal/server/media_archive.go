package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
)

type mediaArchive struct {
	Group            string            `json:"group,omitempty"`
	SourceDirectory  string            `json:"sourceDirectory"`
	SourcePath       string            `json:"sourcePath"`
	SourceModifiedAt time.Time         `json:"sourceModifiedAt"`
	Directory        string            `json:"directory"`
	Path             string            `json:"path"`
	Temporary        string            `json:"temporary"`
	SourceRemoved    bool              `json:"sourceRemoved,omitempty"`
	Subtitles        []archiveSubtitle `json:"subtitles,omitempty"`
}

type archiveSubtitle struct {
	SourcePath string    `json:"sourcePath"`
	Path       string    `json:"path"`
	Temporary  string    `json:"temporary"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modifiedAt"`
}

func (m *mediaLibraryManager) visibleInLibrary(item mediaLibraryItem) bool {
	if item.ContentState != "ready" && item.ContentState != "missing" {
		return false
	}
	config := m.server.engine.Config()
	return item.DownloadDirectory == config.DownloadDirectory ||
		slices.Contains(config.MediaRoots(), item.DownloadDirectory)
}

func (m *mediaLibraryManager) wakeArchive() {
	if m == nil || m.archiveWake == nil {
		return
	}
	select {
	case m.archiveWake <- struct{}{}:
	default:
	}
}

func (m *mediaLibraryManager) archiveWorker(ctx context.Context) {
	for {
		err := m.archiveCompleted(ctx)
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		m.archiveError = ""
		if err != nil {
			m.archiveError = "Some media could not be imported. Check the destination and free space; library import will retry."
			log.Printf("Archive completed media: %v", err)
		}
		m.mu.Unlock()
		delay := mediaReconcileInterval
		if err != nil {
			delay = time.Minute
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-m.archiveWake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (m *mediaLibraryManager) archiveCompleted(ctx context.Context) error {
	config := m.server.engine.Config()
	if len(config.MediaDirectories) == 0 {
		return nil
	}
	transfers := m.server.engine.GetTorrentSummaries()
	m.annotateArchiveState(transfers)
	for _, transfer := range transfers {
		if transfer.ArchiveState != "" {
			select {
			case m.discoveryWake <- struct{}{}:
			default:
			}
			break
		}
	}
	m.mu.Lock()
	var ids []string
	var aborted []string
	for id, item := range m.items {
		if item.DownloadDirectory == config.DownloadDirectory && item.DeleteState == "active" &&
			item.ContentState == "ready" && item.Size > 0 && item.ImportRequested {
			ids = append(ids, id)
		}
		if item.Archive != nil && !item.Archive.SourceRemoved && item.DeleteState == "deleted" &&
			item.DownloadDirectory == item.Archive.SourceDirectory && slices.Contains(config.MediaRoots(), item.Archive.Directory) {
			aborted = append(aborted, id)
		}
	}
	m.mu.Unlock()
	slices.Sort(ids)
	var failures []error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := m.archiveItem(ctx, id); err != nil {
			failures = append(failures, fmt.Errorf("item %s: %w", id, err))
			m.setImportError(id, err)
		} else {
			m.setImportError(id, nil)
			m.wakeMetadata()
		}
	}
	// Collect archived items after publishing so newly moved files reclaim their
	// download source link in the same pass instead of waiting for the next tick.
	m.mu.Lock()
	var archived []mediaLibraryItem
	for _, item := range m.items {
		if item.Archive != nil && !item.Archive.SourceRemoved && item.DownloadDirectory == item.Archive.Directory &&
			item.DeleteState == "active" && slices.Contains(config.MediaRoots(), item.DownloadDirectory) {
			archived = append(archived, item)
		}
	}
	m.mu.Unlock()
	for _, item := range archived {
		if err := ctx.Err(); err != nil {
			return err
		}
		m.server.opMu.Lock()
		err := m.cleanArchiveSource(item, false)
		m.server.opMu.Unlock()
		if err != nil {
			failures = append(failures, fmt.Errorf("clean archived source %s: %w", item.ID, err))
		}
		m.setImportError(item.ID, err)
	}
	for _, id := range aborted {
		if err := m.cleanAbortedArchive(id); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Only reservation and publication hold opMu; copying must not stall HTTP or downloads.
func (m *mediaLibraryManager) archiveItem(ctx context.Context, id string) error {
	m.server.opMu.Lock()
	m.mu.Lock()
	item, exists := m.items[id]
	config := m.server.engine.Config()
	if !exists || item.DeleteState != "active" || item.ContentState != "ready" ||
		!item.ImportRequested || item.DownloadDirectory != config.DownloadDirectory ||
		len(config.MediaDirectories) == 0 || m.sourceStillDownloading(item.Path) {
		m.mu.Unlock()
		m.server.opMu.Unlock()
		return nil
	}
	candidate, candidateErr := archiveCandidate(item.DownloadDirectory, item.Path)
	if candidateErr != nil || !candidate {
		m.mu.Unlock()
		m.server.opMu.Unlock()
		return candidateErr
	}
	file, info, err := openMediaFile(item.DownloadDirectory, item.Path)
	if err == nil && (info.Size() != item.Size || !m.server.downloadReady(item.Path) ||
		item.Origin == "library" && !info.ModTime().Equal(item.FileModifiedAt)) {
		err = errors.New("source changed or is not fully verified")
	}
	if err == nil && item.Archive == nil {
		err = errors.New("library import has no durable reservation")
	}
	if err == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		job := &previewJob{cancel: cancel, done: make(chan struct{})}
		m.archiveJobs[id] = job
		defer func() {
			cancel()
			m.mu.Lock()
			delete(m.archiveJobs, id)
			close(job.done)
			m.mu.Unlock()
		}()
	}
	m.mu.Unlock()
	m.server.opMu.Unlock()
	if file != nil {
		defer file.Close()
	}
	if err != nil {
		return err
	}
	plan := item.Archive
	if !info.ModTime().Equal(plan.SourceModifiedAt) {
		return errors.New("source changed since archive reservation")
	}
	if !slices.Contains(config.MediaRoots(), plan.Directory) {
		return errors.New("restore the media directory containing this pending archive")
	}
	ctx, finish := m.server.operation(ctx, "media.archive", slog.String("item_id", id))
	defer func() { finish(err) }()
	for _, subtitle := range plan.Subtitles {
		err = m.publishSubtitle(ctx, plan, subtitle)
		if err != nil {
			return err
		}
	}
	err = publishArchivedVideo(ctx, plan.SourceDirectory, plan.SourcePath, file, info, plan.Directory, plan.Path, plan.Temporary)
	if err != nil {
		return err
	}
	m.server.opMu.Lock()
	defer m.server.opMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	current, exists := m.items[id]
	if ctx.Err() != nil {
		err = ctx.Err()
		return err
	}
	if !exists || current.DeleteState != "active" || current.Archive != plan ||
		current.DownloadDirectory != item.DownloadDirectory || current.Path != item.Path ||
		!slices.Contains(m.server.engine.Config().MediaRoots(), plan.Directory) {
		err = errors.New("media ownership or configuration changed during archiving; retrying")
		return err
	}
	source, currentInfo, openErr := openMediaFile(item.DownloadDirectory, item.Path)
	if source != nil {
		source.Close()
	}
	if openErr != nil || !os.SameFile(info, currentInfo) || info.Size() != currentInfo.Size() ||
		!info.ModTime().Equal(currentInfo.ModTime()) || !m.server.mediaFileReady(item.DownloadDirectory, item.Path) {
		err = errors.New("source changed during archiving; the download was left intact")
		return err
	}
	archived, archivedInfo, openErr := openMediaFile(plan.Directory, plan.Path)
	if openErr != nil {
		err = openErr
		return err
	}
	archived.Close()
	previous := current
	current.DownloadDirectory, current.Path, current.DeletePath = plan.Directory, plan.Path, plan.Path
	current.FileName = path.Base(plan.Path)
	if current.LibraryCategory != "" {
		current.LibraryGroup = organizedMediaGroup(plan.Path)
	}
	current.FileModifiedAt = archivedInfo.ModTime()
	current.UpdatedAt = time.Now().UTC()
	m.items[id] = current
	if err = m.saveLocked(); err != nil {
		m.items[id] = previous
		return err
	}
	m.reviewRevision++
	title := strings.TrimSpace(current.LibraryTitle)
	if title == "" {
		title = strings.TrimSpace(current.Catalog.Name)
	}
	if title == "" {
		title = current.FileName
	}
	m.server.notifyImportComplete(id, title)
	return nil
}

func openMediaFile(directory, name string) (*os.File, os.FileInfo, error) {
	root, err := openDownloadRoot(directory, name)
	if err != nil {
		return nil, nil, err
	}
	file, err := root.Open(name)
	root.Close()
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, nil, errors.Join(errors.New("media is not a regular file"), err)
	}
	return file, info, nil
}

type archiveReader struct {
	ctx context.Context
	io.Reader
}

func (r archiveReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(buffer)
}

func copyArchivedVideo(ctx context.Context, source *os.File, before os.FileInfo, directory, name, temp string) (err error) {
	if !validDownloadPath(name) || path.Dir(temp) != path.Dir(name) ||
		(path.Dir(temp) != "." && !validDownloadPath(path.Dir(temp))) {
		return errors.New("invalid archive destination")
	}
	capacity, err := disk.UsageWithContext(ctx, directory)
	if err != nil {
		return fmt.Errorf("inspect archive capacity: %w", err)
	}
	if before.Size() < 0 || capacity.Free < uint64(before.Size())+32<<20 {
		return errors.New("insufficient archive space; original retained with room reserved for metadata")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return err
	}
	if path.Dir(name) != "." {
		checked, err := openDownloadRoot(directory, path.Dir(name))
		if err != nil {
			return err
		}
		checked.Close()
	}
	if err := root.Remove(temp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove interrupted archive temporary file: %w", err)
	}
	target, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		target.Close()
		if cleanup := root.Remove(temp); cleanup != nil && !errors.Is(cleanup, os.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove archive temporary file: %w", cleanup))
		}
	}()
	size, err := copyArchivedChunks(ctx, target, source)
	if err != nil {
		return err
	}
	after, err := source.Stat()
	if err != nil || size != before.Size() || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return errors.Join(errors.New("source changed while copying"), err)
	}
	if err := target.Sync(); err != nil {
		return err
	}
	if err := target.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Publish the complete private copy without ever replacing existing data.
	if err := publishArchiveCopy(root, temp, name); errors.Is(err, os.ErrExist) {
		existing, info, err := openMediaFile(directory, name)
		if err != nil {
			return err
		}
		defer existing.Close()
		if info.Size() != size {
			return errors.New("archive destination contains different data; it was not overwritten")
		}
		if _, err := source.Seek(0, io.SeekStart); err != nil {
			return err
		}
		same, err := equalFileContents(ctx, source, existing)
		if err != nil {
			return err
		}
		if !same {
			return errors.New("archive destination contains different data; it was not overwritten")
		}
	} else if err != nil {
		return fmt.Errorf("publish archive: %w", err)
	}
	folder, err := root.Open(path.Dir(name))
	if err != nil {
		return err
	}
	defer folder.Close()
	return folder.Sync()
}

const archiveCopyChunkSize = 32 << 20

func copyArchivedChunks(ctx context.Context, target, source *os.File) (int64, error) {
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		// Passing *io.LimitedReader directly to target.ReadFrom preserves Linux copy_file_range(2).
		n, err := io.CopyN(target, source, archiveCopyChunkSize)
		total += n
		if errors.Is(err, io.EOF) {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}

func equalFileContents(ctx context.Context, leftFile, rightFile *os.File) (bool, error) {
	left, right := sha256.New(), sha256.New()
	if _, err := io.CopyBuffer(left, archiveReader{ctx, leftFile}, make([]byte, 1<<20)); err != nil {
		return false, err
	}
	if _, err := io.CopyBuffer(right, archiveReader{ctx, rightFile}, make([]byte, 1<<20)); err != nil {
		return false, err
	}
	return slices.Equal(left.Sum(nil), right.Sum(nil)), nil
}

func (s *Server) deleteLibraryFile(directory, name string) (bool, error) {
	root, err := openDownloadRoot(directory, name)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer root.Close()
	if s.media != nil {
		s.media.releaseReferences(s.mediaReference(directory, name))
	}
	stateDirectory := path.Dir(deletingDirectory)
	if err := root.Mkdir(stateDirectory, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return false, err
	}
	info, err := root.Lstat(stateDirectory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, errors.New("media cleanup storage is not a real directory")
	}
	quarantine, err := quarantineDownload(root, name)
	if err != nil {
		return false, err
	}
	if err := root.RemoveAll(quarantine); err != nil {
		s.scheduleQuarantineCleanup(directory)
		return true, nil
	}
	return false, nil
}

// The caller holds opMu. Only verified copies of the exact source may reclaim it.
func (m *mediaLibraryManager) cleanArchiveSource(item mediaLibraryItem, deleting bool) error {
	plan := item.Archive
	if plan == nil || plan.SourceRemoved {
		return nil
	}
	config := m.server.engine.Config()
	if plan.SourceDirectory != config.DownloadDirectory {
		if deleting {
			return fmt.Errorf("%w: restore the original download directory to remove its seeding copy", errDownloadBusy)
		}
		return nil
	}
	if !deleting && (!m.groupPublished(plan) || m.server.media != nil && m.server.media.references(plan.SourcePath)) {
		return nil
	}
	source, info, err := openMediaFile(plan.SourceDirectory, plan.SourcePath)
	if source != nil {
		source.Close()
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if info.Size() != item.Size || !info.ModTime().Equal(plan.SourceModifiedAt) {
			return fmt.Errorf("%w: the original file changed; it was not removed", errDownloadBusy)
		}
		if !deleting {
			copy, copyInfo, err := openMediaFile(item.DownloadDirectory, item.Path)
			if copy != nil {
				copy.Close()
			}
			if err != nil || copyInfo.Size() != item.Size || !copyInfo.ModTime().Equal(item.FileModifiedAt) {
				return errors.New("archive is unavailable or changed; original retained")
			}
			blocked, err := m.server.engine.ReleaseCompletedFiles(plan.SourcePath)
			if err != nil || blocked {
				return err
			}
		}
		pending, err := m.server.deleteDownload(plan.SourcePath, true)
		if err != nil {
			return err
		}
		if pending {
			log.Printf("Archived source disk cleanup is pending for item %s", item.ID)
		}
	}
	for _, subtitle := range plan.Subtitles {
		source, sourceInfo, err := openMediaFile(plan.SourceDirectory, subtitle.SourcePath)
		if source != nil {
			source.Close()
		}
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if sourceInfo.Size() != subtitle.Size || !sourceInfo.ModTime().Equal(subtitle.ModifiedAt) {
			return errors.New("subtitle source changed; it was not removed")
		}
		shared, err := sourceSubtitleShared(plan.SourceDirectory, subtitle.SourcePath)
		if err != nil {
			return err
		}
		if shared {
			continue
		}
		if !deleting {
			archived, archivedInfo, err := openMediaFile(plan.Directory, subtitle.Path)
			if archived != nil {
				archived.Close()
			}
			if err != nil || archivedInfo.Size() != subtitle.Size {
				return errors.New("archived subtitle is unavailable; original retained")
			}
		}
		if _, err := m.server.deleteDownload(subtitle.SourcePath, true); err != nil {
			return err
		}
	}
	if err := pruneEmptyMediaParents(plan.SourceDirectory, plan.SourcePath); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current, exists := m.items[item.ID]
	if !exists || current.Archive != plan {
		return nil
	}
	updated := *plan
	updated.SourceRemoved = true
	current.Archive = &updated
	current.StorageError = ""
	m.items[item.ID] = current
	if err := m.saveLocked(); err != nil {
		current.Archive = plan
		m.items[item.ID] = current
		return err
	}
	m.reviewRevision++
	return nil
}

func sourceSubtitleShared(directory, name string) (bool, error) {
	root, err := openDownloadRoot(directory, name)
	if err != nil {
		return false, err
	}
	defer root.Close()
	folder, err := root.Open(path.Dir(name))
	if err != nil {
		return false, err
	}
	defer folder.Close()
	for {
		entries, readErr := folder.ReadDir(128)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return false, readErr
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !isAudioVideoPath(entry.Name()) {
				continue
			}
			stem := strings.TrimSuffix(entry.Name(), path.Ext(entry.Name()))
			if strings.HasPrefix(path.Base(name), stem+".") {
				return true, nil
			}
		}
		if errors.Is(readErr, io.EOF) {
			return false, nil
		}
	}
}

func publishArchivedVideo(ctx context.Context, sourceDirectory, sourceName string, source *os.File, info os.FileInfo, directory, name, temporary string) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return err
	}
	if path.Dir(name) != "." {
		checked, err := openDownloadRoot(directory, path.Dir(name))
		if err != nil {
			return err
		}
		checked.Close()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	existing, existingInfo, existingErr := openMediaFile(directory, name)
	if existingErr == nil {
		defer existing.Close()
		if !os.SameFile(info, existingInfo) {
			if info.Size() != existingInfo.Size() {
				return errors.New("archive destination contains different data; it was not overwritten")
			}
			same, err := equalFileContents(ctx, source, existing)
			if err != nil {
				return err
			}
			if !same {
				return errors.New("archive destination contains different data; it was not overwritten")
			}
		}
		if err := root.Remove(temporary); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if !errors.Is(existingErr, os.ErrNotExist) {
		return existingErr
	}
	linked, err := linkArchivedVideo(sourceDirectory, sourceName, info, root, name)
	if err != nil {
		return err
	}
	if linked {
		folder, err := root.Open(path.Dir(name))
		if err != nil {
			return err
		}
		defer folder.Close()
		return folder.Sync()
	}
	return copyArchivedVideo(ctx, source, info, directory, name, temporary)
}

func (m *mediaLibraryManager) archiveSubtitles(ctx context.Context, plan *mediaArchive) ([]archiveSubtitle, error) {
	root, err := os.OpenRoot(plan.SourceDirectory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	folder, err := root.Open(path.Dir(plan.SourcePath))
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	stem := strings.TrimSuffix(path.Base(plan.SourcePath), path.Ext(plan.SourcePath))
	var subtitles []archiveSubtitle
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, readErr := folder.ReadDir(128)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, readErr
		}
		for _, entry := range entries {
			extension := strings.ToLower(path.Ext(entry.Name()))
			if !slices.Contains([]string{".srt", ".ass", ".ssa", ".vtt", ".sub", ".idx"}, extension) ||
				!strings.HasPrefix(entry.Name(), stem+".") || !entry.Type().IsRegular() {
				continue
			}
			name := path.Join(path.Dir(plan.SourcePath), entry.Name())
			if !m.server.downloadReady(name) {
				return nil, errors.New("matching subtitles are still downloading")
			}
			info, err := entry.Info()
			if err != nil {
				return nil, err
			}
			subtitles = append(subtitles, archiveSubtitle{
				SourcePath: name, Path: path.Join(path.Dir(plan.Path),
					strings.TrimSuffix(path.Base(plan.Path), path.Ext(plan.Path))+strings.TrimPrefix(entry.Name(), stem)),
				Temporary: path.Join(path.Dir(plan.Path), ".archive-"+randomID()), Size: info.Size(), ModifiedAt: info.ModTime(),
			})
		}
		if errors.Is(readErr, io.EOF) {
			return subtitles, nil
		}
	}
}

func (m *mediaLibraryManager) publishSubtitle(ctx context.Context, plan *mediaArchive, subtitle archiveSubtitle) error {
	file, info, err := openMediaFile(plan.SourceDirectory, subtitle.SourcePath)
	if err != nil {
		return err
	}
	defer file.Close()
	if info.Size() != subtitle.Size || !info.ModTime().Equal(subtitle.ModifiedAt) {
		return errors.New("subtitle changed during archiving")
	}
	return publishArchivedVideo(ctx, plan.SourceDirectory, subtitle.SourcePath, file, info, plan.Directory, subtitle.Path, subtitle.Temporary)
}

func (m *mediaLibraryManager) cleanAbortedArchive(id string) error {
	m.server.opMu.Lock()
	defer m.server.opMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	item, exists := m.items[id]
	if !exists || item.DeleteState != "deleted" || item.Archive == nil || item.Archive.SourceRemoved ||
		item.DownloadDirectory != item.Archive.SourceDirectory || !m.server.mediaDirectoryAvailable(item.Archive.Directory) {
		return nil
	}
	if _, err := m.server.deleteArchivedFiles(item.Archive); err != nil {
		return err
	}
	previous := item
	archive := *item.Archive
	archive.SourceRemoved = true
	item.Archive = &archive
	m.items[id] = item
	if err := m.saveLocked(); err != nil {
		m.items[id] = previous
		return err
	}
	return nil
}

func archiveSubtitlePaths(subtitles []archiveSubtitle) []string {
	names := make([]string, 0, len(subtitles))
	for _, subtitle := range subtitles {
		names = append(names, subtitle.Path)
	}
	return names
}

func (s *Server) deleteArchivedFiles(plan *mediaArchive) (bool, error) {
	var pending bool
	for _, name := range append([]string{plan.Path}, archiveSubtitlePaths(plan.Subtitles)...) {
		cleanup, err := s.deleteLibraryFile(plan.Directory, name)
		pending = pending || cleanup
		if err != nil {
			return pending, err
		}
	}
	return pending, pruneEmptyMediaParents(plan.Directory, plan.Path)
}
