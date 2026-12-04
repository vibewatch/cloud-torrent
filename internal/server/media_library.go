package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

const (
	mediaLibraryVersion    = 1
	mediaLibraryFile       = "media-library.json"
	mediaPreviewDirectory  = "media-previews"
	mediaPreviewCount      = 12
	mediaReconcileInterval = 2 * time.Second
)

type mediaAcquisition struct {
	DownloadDirectory string       `json:"-"`
	ID                string       `json:"id"`
	InfoHash          string       `json:"infoHash"`
	Source            string       `json:"source"`
	Catalog           movieRelease `json:"catalog"`
	PosterURL         string       `json:"posterUrl,omitempty"`
	ItemID            string       `json:"itemId,omitempty"`
	CreatedAt         time.Time    `json:"createdAt"`
	LastSeenAt        time.Time    `json:"lastSeenAt,omitempty"`
	ContentState      string       `json:"contentState"`
}

type mediaLibraryItem struct {
	LibraryCategory   string             `json:"libraryCategory,omitempty"`
	LibraryTitle      string             `json:"libraryTitle,omitempty"`
	LibraryGroup      string             `json:"libraryGroup,omitempty"`
	Organization      *mediaOrganization `json:"organization,omitempty"`
	MediaType         string             `json:"mediaType,omitempty"`
	StorageState      string             `json:"storageState,omitempty"`
	StorageError      string             `json:"storageError,omitempty"`
	ImportGroupCount  int                `json:"importGroupCount,omitempty"`
	ImportBlocked     bool               `json:"importBlocked,omitempty"`
	GroupID           string             `json:"groupId,omitempty"`
	GroupName         string             `json:"groupName,omitempty"`
	GroupMemberName   string             `json:"groupMemberName,omitempty"`
	GroupFolder       bool               `json:"groupFolder,omitempty"`
	KeepImports       bool               `json:"keepImports"`
	ImportRequested   bool               `json:"-"`
	Location          string             `json:"location,omitempty"`
	LocationID        string             `json:"locationId,omitempty"`
	Archive           *mediaArchive      `json:"-"`
	Origin            string             `json:"origin,omitempty"`
	FileModifiedAt    time.Time          `json:"-"`
	DownloadDirectory string             `json:"-"` // Storage root; the legacy snapshot key also covers media locations.
	ID                string             `json:"id"`
	AcquisitionID     string             `json:"acquisitionId"`
	InfoHash          string             `json:"infoHash"`
	Catalog           movieRelease       `json:"catalog,omitzero"`
	PosterURL         string             `json:"-"`
	FileName          string             `json:"fileName"`
	Size              int64              `json:"size"`
	ContentState      string             `json:"contentState"`
	PreviewState      string             `json:"previewState"`
	PreviewError      string             `json:"previewError,omitempty"`
	Decision          string             `json:"decision"`
	DeleteState       string             `json:"deleteState"`
	CreatedAt         time.Time          `json:"createdAt"`
	CompletedAt       time.Time          `json:"completedAt,omitempty"`
	UpdatedAt         time.Time          `json:"updatedAt"`
	PreviewCount      int                `json:"previewCount"`
	PreviewThumbnail  string             `json:"previewThumbnail,omitempty"`
	Path              string             `json:"-"`
	DeletePath        string             `json:"-"`
}

type storedMediaLibraryItem struct {
	mediaLibraryItem
	ImportRequested   bool          `json:"importRequested,omitempty"`
	Archive           *mediaArchive `json:"archive,omitempty"`
	DownloadDirectory string        `json:"downloadDirectory,omitempty"`
	Path              string        `json:"path"`
	DeletePath        string        `json:"deletePath"`
	PosterURL         string        `json:"posterUrl,omitempty"`
	FileModifiedAt    time.Time     `json:"fileModifiedAt,omitempty"`
}

type storedMediaAcquisition struct {
	mediaAcquisition
	DownloadDirectory string `json:"downloadDirectory,omitempty"`
}

type mediaLibrarySnapshot struct {
	Version      int                               `json:"version"`
	Acquisitions map[string]storedMediaAcquisition `json:"acquisitions"`
	Items        map[string]storedMediaLibraryItem `json:"items"`
}

type previewJob struct {
	cancel context.CancelFunc
	done   chan struct{}
}

type mediaLibraryManager struct {
	server         *Server
	path           string
	previewRoot    string
	mu             sync.Mutex
	acquisitions   map[string]mediaAcquisition
	items          map[string]mediaLibraryItem
	queue          chan string
	queued         map[string]struct{}
	jobs           map[string]*previewJob
	archiveJobs    map[string]*previewJob
	discoveryWake      chan struct{}
	reconcileWake      chan struct{}
	metadataWake       chan struct{}
	metadataAttempts   map[string]metadataAttempt
	autoImportAttempts map[string]time.Time
	discoveryError     string
	archiveError       string
	reviewRevision     uint64
	reconcileDirty     bool
}

func newMediaLibraryManager(server *Server) (*mediaLibraryManager, error) {
	directory := filepath.Dir(server.releaseCatalogPath())
	manager := &mediaLibraryManager{
		server: server, path: filepath.Join(directory, mediaLibraryFile),
		previewRoot:  filepath.Join(directory, mediaPreviewDirectory),
		acquisitions: make(map[string]mediaAcquisition), items: make(map[string]mediaLibraryItem),
		queue: make(chan string, 128), queued: make(map[string]struct{}), jobs: make(map[string]*previewJob),
		archiveJobs:        make(map[string]*previewJob),
		discoveryWake:      make(chan struct{}, 1),
		reconcileWake:      make(chan struct{}, 1),
		metadataWake:       make(chan struct{}, 1),
		metadataAttempts:   make(map[string]metadataAttempt),
		autoImportAttempts: make(map[string]time.Time),
	}
	if err := os.MkdirAll(manager.previewRoot, 0o700); err != nil {
		return nil, fmt.Errorf("create media preview directory: %w", err)
	}
	if err := manager.load(); err != nil {
		return nil, err
	}
	return manager, nil
}

func (m *mediaLibraryManager) load() error {
	data, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var snapshot mediaLibrarySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("decode %s: %w", mediaLibraryFile, err)
	}
	if snapshot.Version != mediaLibraryVersion || snapshot.Acquisitions == nil || snapshot.Items == nil {
		return fmt.Errorf("unsupported or incomplete %s", mediaLibraryFile)
	}
	directory := m.server.engine.Config().DownloadDirectory
	torrents := m.server.engine.GetTorrents()
	for id, stored := range snapshot.Acquisitions {
		acquisition := stored.mediaAcquisition
		acquisition.DownloadDirectory = stored.DownloadDirectory
		if acquisition.DownloadDirectory == "" && torrents[acquisition.InfoHash] != nil {
			acquisition.DownloadDirectory = directory
		}
		m.acquisitions[id] = acquisition
	}
	for id, stored := range snapshot.Items {
		item := stored.mediaLibraryItem
		item.DownloadDirectory = stored.DownloadDirectory
		item.Path, item.DeletePath, item.PosterURL = stored.Path, stored.DeletePath, stored.PosterURL
		item.FileModifiedAt = stored.FileModifiedAt
		item.Archive = stored.Archive
		item.ImportRequested = stored.ImportRequested
		if item.DownloadDirectory == "" && torrents[item.InfoHash] != nil {
			files, err := m.server.engine.GetTorrentFiles(item.InfoHash)
			if err != nil {
				return fmt.Errorf("resolve legacy media ownership: %w", err)
			}
			for _, file := range files {
				if file.Path == item.Path {
					item.DownloadDirectory = directory
					break
				}
			}
		}
		if item.DeleteState == "" || item.DeleteState == "none" {
			item.DeleteState = "active"
		}
		if item.DeleteState == "deleting" {
			var err error
			if item.DownloadDirectory != "" {
				var root *os.Root
				root, err = openDownloadRoot(item.DownloadDirectory, item.Path)
				if root != nil {
					root.Close()
				}
			}
			switch {
			case errors.Is(err, os.ErrNotExist):
				item.DeleteState, item.ContentState, item.PreviewState = "deleted", "deleted", "deleted"
			case err != nil:
				return fmt.Errorf("recover interrupted media deletion: %w", err)
			default:
				item.DeleteState = "active"
			}
		}
		item.PreviewCount = m.availablePreviewCount(id)
		if item.DeleteState == "deleted" {
			if isEphemeralLibraryItem(item) {
				continue
			}
			item.PreviewState = "deleted"
		} else if item.PreviewCount == mediaPreviewCount {
			item.PreviewState, item.PreviewError = "ready", ""
		} else if item.PreviewState == "running" || item.PreviewState == "ready" {
			item.PreviewState = "pending"
		}
		m.items[id] = item
	}
	// Persist inferred legacy ownership before a later configuration change.
	return m.saveLocked()
}

func (m *mediaLibraryManager) saveLocked() error {
	snapshot := mediaLibrarySnapshot{
		Version: mediaLibraryVersion, Acquisitions: make(map[string]storedMediaAcquisition, len(m.acquisitions)),
		Items: make(map[string]storedMediaLibraryItem, len(m.items)),
	}
	for id, acquisition := range m.acquisitions {
		snapshot.Acquisitions[id] = storedMediaAcquisition{
			mediaAcquisition: acquisition, DownloadDirectory: acquisition.DownloadDirectory,
		}
	}
	for id, item := range m.items {
		stored := storedMediaLibraryItem{
			mediaLibraryItem: item, Path: item.Path, DeletePath: item.DeletePath, PosterURL: item.PosterURL,
			DownloadDirectory: item.DownloadDirectory,
			FileModifiedAt:    item.FileModifiedAt,
			Archive:           item.Archive,
			ImportRequested:   item.ImportRequested,
		}
		stored.mediaLibraryItem.Path = ""
		stored.mediaLibraryItem.DeletePath = ""
		stored.mediaLibraryItem.PosterURL = ""
		snapshot.Items[id] = stored
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	if err := writePrivateFileAtomic(m.path, data); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(m.path))
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

func writePrivateFileAtomic(target string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".*")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(name, target)
}

func (m *mediaLibraryManager) run(ctx context.Context) {
	archiveDone := make(chan struct{})
	go func() {
		defer close(archiveDone)
		m.archiveWorker(ctx)
	}()
	defer func() { <-archiveDone }()
	discoveryDone := make(chan struct{})
	go func() {
		defer close(discoveryDone)
		m.discoveryWorker(ctx)
	}()
	defer func() { <-discoveryDone }()
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		m.previewWorker(ctx)
	}()
	defer func() { <-workerDone }()
	metadataDone := make(chan struct{})
	go func() {
		defer close(metadataDone)
		m.metadataWorker(ctx)
	}()
	defer func() { <-metadataDone }()
	m.reconcile(ctx)
	ticker := time.NewTicker(mediaReconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			m.cancelAll()
			return
		case <-ticker.C:
			m.reconcile(ctx)
		case <-m.reconcileWake:
			m.reconcile(ctx)
		}
	}
}

func (m *mediaLibraryManager) recordAcquisition(acquisition mediaAcquisition, anotherVersion bool, add func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if key := catalogTitleKey(acquisition.Catalog); key != "" {
		statuses, err := m.titleStatusesLocked(key)
		if err != nil {
			return err
		}
		if len(statuses) != 0 && (!anotherVersion || statuses[0].State == "deleting") {
			return &titleExistsError{Existing: statuses[0]}
		}
	}
	acquisition.DownloadDirectory = m.server.engine.Config().DownloadDirectory
	previous, exists := m.acquisitions[acquisition.ID]
	deleted := make(map[string]mediaLibraryItem)
	for id, item := range m.items {
		if item.InfoHash != acquisition.InfoHash {
			continue
		}
		if item.DeleteState == "deleting" {
			return fmt.Errorf("%w: this title is being deleted", errDownloadBusy)
		}
		if item.DeleteState != "deleted" && item.DownloadDirectory != "" &&
			(item.ContentState == "ready" || !item.CompletedAt.IsZero()) {
			root, err := openDownloadRoot(item.DownloadDirectory, item.Path)
			if root != nil {
				root.Close()
			}
			if errors.Is(err, os.ErrNotExist) {
				deleted[id] = item
				continue
			}
			if err != nil {
				return fmt.Errorf("check previous acquisition file: %w", err)
			}
		}
		if item.DeleteState != "deleted" && item.DownloadDirectory != "" && item.DownloadDirectory != acquisition.DownloadDirectory &&
			!m.server.mediaDirectoryAvailable(item.DownloadDirectory) {
			return fmt.Errorf("%w: this title belongs to another download directory", errDownloadBusy)
		}
		if item.DeleteState == "deleted" || item.DownloadDirectory == "" {
			deleted[id] = item
		}
	}
	restore := func() {
		if exists {
			m.acquisitions[acquisition.ID] = previous
		} else {
			delete(m.acquisitions, acquisition.ID)
		}
		for id, item := range deleted {
			m.items[id] = item
		}
	}
	changed := !exists || previous.DownloadDirectory != acquisition.DownloadDirectory || len(deleted) != 0
	if changed {
		m.acquisitions[acquisition.ID] = acquisition
		for id := range deleted {
			delete(m.items, id)
		}
		if err := m.saveLocked(); err != nil {
			restore()
			return fmt.Errorf("save media acquisition: %w", err)
		}
	}
	if err := add(); err != nil {
		restore()
		if changed {
			if saveErr := m.saveLocked(); saveErr != nil {
				return errors.Join(err, fmt.Errorf("rollback media acquisition: %w", saveErr))
			}
		}
		return err
	}
	return nil
}

func (m *mediaLibraryManager) reconcile(ctx context.Context) {
	m.server.opMu.Lock()
	opLocked := true
	defer func() {
		if opLocked {
			m.server.opMu.Unlock()
		}
	}()
	directory := m.server.engine.Config().DownloadDirectory
	torrents := m.server.engine.GetTorrentSummaries()
	m.mu.Lock()
	acquisitions := make([]mediaAcquisition, 0, len(m.acquisitions))
	for _, acquisition := range m.acquisitions {
		acquisitions = append(acquisitions, acquisition)
	}
	m.mu.Unlock()
	changed := false
acquisitionsLoop:
	for _, acquisition := range acquisitions {
		if ctx.Err() != nil {
			break
		}
		if acquisition.DownloadDirectory == "" || acquisition.DownloadDirectory != directory {
			continue
		}
		current := torrents[acquisition.InfoHash]
		if current == nil {
			continue
		}
		previousAcquisition := acquisition
		acquisition.LastSeenAt = time.Now().UTC()
		acquisition.ContentState = "acquiring"
		if !current.Loaded {
			changed = m.updateAcquisition(acquisition) || changed
			continue
		}
		files, err := m.server.engine.GetTorrentFiles(acquisition.InfoHash)
		if err != nil {
			continue
		}
		primary := primaryMediaFile(files)
		if primary == nil {
			changed = m.updateAcquisition(acquisition) || changed
			continue
		}
		if primary.Ready || previousAcquisition.ContentState == "missing" {
			file, _, err := openMediaFile(directory, primary.Path)
			if file != nil {
				file.Close()
			}
			if err != nil {
				if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errInvalidDownload) {
					log.Printf("Check acquired media: %v", err)
				}
				continue
			}
		}
		itemID := stableMediaItemID(acquisition.InfoHash, primary.Path)
		now := time.Now().UTC()
		m.mu.Lock()
		if acquisition.ItemID != "" {
			previous, ok := m.items[acquisition.ItemID]
			if ok && (previous.Path == primary.Path && previous.DownloadDirectory == acquisition.DownloadDirectory ||
				previous.Archive != nil && previous.Archive.SourcePath == primary.Path &&
					previous.Archive.SourceDirectory == acquisition.DownloadDirectory) {
				itemID = acquisition.ItemID
			}
		}
		item, exists := m.items[itemID]
		if !exists && m.jobs[itemID] != nil {
			m.mu.Unlock()
			continue
		}
		adopted := false
		if !exists {
			for _, candidate := range m.items {
				if candidate.Origin == "library" && candidate.DeleteState == "active" &&
					candidate.Path == primary.Path && candidate.DownloadDirectory == acquisition.DownloadDirectory {
					root, err := openDownloadRoot(candidate.DownloadDirectory, candidate.Path)
					var info os.FileInfo
					if err == nil {
						info, err = root.Stat(candidate.Path)
						root.Close()
					}
					if err != nil || !primary.Ready || info.Size() != candidate.Size ||
						!info.ModTime().Equal(candidate.FileModifiedAt) {
						if err != nil && !errors.Is(err, os.ErrNotExist) {
							log.Printf("Resolve discovered media acquisition: %v", err)
						}
						m.mu.Unlock()
						continue acquisitionsLoop
					}
					itemID, item, exists = candidate.ID, candidate, true
					item.AcquisitionID, item.InfoHash = acquisition.ID, acquisition.InfoHash
					item.Catalog, item.PosterURL = acquisition.Catalog, acquisition.PosterURL
					adopted = true
					break
				}
			}
		}
		if exists && item.DeleteState != "active" {
			m.mu.Unlock()
			continue
		}
		if exists && item.DownloadDirectory != "" && item.DownloadDirectory != acquisition.DownloadDirectory {
			m.mu.Unlock()
			continue
		}
		previousItem := item
		if !exists {
			item = mediaLibraryItem{
				DownloadDirectory: acquisition.DownloadDirectory,
				ID:                itemID, AcquisitionID: acquisition.ID, InfoHash: acquisition.InfoHash,
				Catalog: acquisition.Catalog, PosterURL: acquisition.PosterURL,
				FileName: path.Base(primary.Path), Path: primary.Path,
				DeletePath:   torrentDeletePath(current.Name, primary.Path),
				ContentState: "acquiring", PreviewState: "pending", Decision: "undecided",
				DeleteState: "active", CreatedAt: now, UpdatedAt: now,
			}
		}
		item.DownloadDirectory = acquisition.DownloadDirectory
		item.Size = primary.Size
		if primary.Ready {
			item.ContentState = "ready"
			if item.CompletedAt.IsZero() {
				item.CompletedAt = now
			}
		} else {
			item.ContentState = "acquiring"
		}
		item.PreviewCount = m.availablePreviewCount(item.ID)
		if item.PreviewCount == mediaPreviewCount {
			item.PreviewState, item.PreviewError = "ready", ""
		}
		itemChanged := !exists || adopted || previousItem.DownloadDirectory != item.DownloadDirectory ||
			previousItem.Size != item.Size || previousItem.ContentState != item.ContentState ||
			previousItem.PreviewState != item.PreviewState || previousItem.PreviewError != item.PreviewError ||
			previousItem.PreviewCount != item.PreviewCount || !previousItem.CompletedAt.Equal(item.CompletedAt)
		if itemChanged {
			item.UpdatedAt = now
			m.reviewRevision++
		}
		m.items[itemID] = item
		acquisition.ItemID = itemID
		acquisition.ContentState = item.ContentState
		m.acquisitions[acquisition.ID] = acquisition
		m.mu.Unlock()
		changed = changed || itemChanged || previousAcquisition.ItemID != acquisition.ItemID ||
			previousAcquisition.ContentState != acquisition.ContentState || previousAcquisition.LastSeenAt.IsZero()
	}
	m.mu.Lock()
	if changed || m.reconcileDirty {
		if err := m.saveLocked(); err != nil {
			m.reconcileDirty = true
			log.Printf("Save media library: %v", err)
		} else {
			m.reconcileDirty = false
		}
	}
	dirty := m.reconcileDirty
	m.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if !dirty {
		opLocked = false
		m.server.opMu.Unlock()
		m.autoImportVerifiedCatalogItems(ctx)
		m.server.opMu.Lock()
		opLocked = true
		m.completeFinishedTorrents(m.server.engine.Config().DownloadDirectory, m.server.engine.GetTorrentSummaries())
	}
	// Completed downloads can outlive the engine's retained torrent records.
	m.mu.Lock()
	var pending []string
	for id, item := range m.items {
		if previewPending(item) && m.visibleInLibrary(item) && m.server.mediaDirectoryAvailable(item.DownloadDirectory) {
			pending = append(pending, id)
		}
	}
	m.mu.Unlock()
	for _, id := range pending {
		m.enqueue(id)
	}
	if changed {
		m.wakeMetadata()
	}
}

func (m *mediaLibraryManager) completeFinishedTorrents(directory string, torrents map[string]*engine.Torrent) {
	config := m.server.engine.Config()
	if config.CompletedRetentionHours > 0 {
		return
	}
	seedingActive := config.EnableUpload && config.EnableSeeding
	m.annotateArchiveState(torrents)
	completedAny := false
	for hash, current := range torrents {
		if current == nil || current.Review || current.Error != "" || !current.Loaded ||
			!current.SelectedReady || current.CompletedAt == 0 || current.ArchiveState != "" {
			continue
		}
		if seedingActive && current.Protocol != engine.ProtocolHTTP {
			continue
		}
		if !m.acquisitionsReadyForCompletion(directory, hash) {
			continue
		}
		completed, err := m.server.engine.CompleteTorrent(hash)
		if err != nil {
			log.Printf("Complete download task %s: %v", hash, err)
			continue
		}
		completedAny = completedAny || completed
	}
	if completedAny {
		select {
		case m.discoveryWake <- struct{}{}:
		default:
		}
	}
}

func (m *mediaLibraryManager) acquisitionsReadyForCompletion(directory, hash string) bool {
	m.mu.Lock()
	var matching []mediaAcquisition
	for _, acquisition := range m.acquisitions {
		if acquisition.DownloadDirectory == directory && acquisition.InfoHash == hash {
			matching = append(matching, acquisition)
		}
	}
	m.mu.Unlock()
	if len(matching) == 0 {
		return true
	}
	files, err := m.server.engine.GetTorrentFiles(hash)
	if err != nil {
		return false
	}
	primary := primaryMediaFile(files)
	if primary == nil {
		return true
	}
	file, _, err := openMediaFile(directory, primary.Path)
	if file != nil {
		file.Close()
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errInvalidDownload) {
		return true
	}
	if err != nil {
		return false
	}
	for _, acquisition := range matching {
		if acquisition.ContentState != "ready" || acquisition.ItemID == "" {
			return false
		}
	}
	return true
}

func (m *mediaLibraryManager) updateAcquisition(acquisition mediaAcquisition) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	previous, exists := m.acquisitions[acquisition.ID]
	m.acquisitions[acquisition.ID] = acquisition
	return !exists || previous.ContentState != acquisition.ContentState || previous.ItemID != acquisition.ItemID ||
		previous.LastSeenAt.IsZero()
}

func primaryMediaFile(files []*engine.File) *engine.File {
	var eligible, fallback []*engine.File
	for _, file := range files {
		if file == nil || !file.Selected || !isVideoPath(file.Path) || file.Size <= 0 {
			continue
		}
		fallback = append(fallback, file)
		lower := strings.ToLower(path.Base(file.Path))
		if strings.Contains(lower, "sample") || strings.Contains(lower, "trailer") ||
			strings.Contains(lower, "featurette") || strings.Contains(lower, "extras") {
			continue
		}
		eligible = append(eligible, file)
	}
	if len(eligible) == 0 {
		eligible = fallback
	}
	if len(eligible) == 0 {
		return nil
	}
	sort.SliceStable(eligible, func(i, j int) bool { return eligible[i].Size > eligible[j].Size })
	copy := *eligible[0]
	return &copy
}

func isVideoPath(name string) bool {
	return strings.HasPrefix(mediaTypes[strings.ToLower(path.Ext(name))], "video/")
}

func isAudioVideoPath(name string) bool {
	return mediaTypes[strings.ToLower(path.Ext(name))] != ""
}

func torrentDeletePath(torrentName, mediaPath string) string {
	if slash := strings.IndexByte(mediaPath, '/'); slash > 0 {
		return mediaPath[:slash]
	}
	if validDownloadPath(torrentName) {
		return torrentName
	}
	return mediaPath
}

func stableMediaItemID(infoHash, mediaPath string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(infoHash) + "\x00" + mediaPath))
	return hex.EncodeToString(sum[:16])
}

func previewPending(item mediaLibraryItem) bool {
	return isVideoPath(item.Path) && item.DeleteState == "active" && item.ContentState == "ready" && item.PreviewState == "pending"
}

func (m *mediaLibraryManager) enqueue(id string) {
	m.mu.Lock()
	if !previewPending(m.items[id]) {
		m.mu.Unlock()
		return
	}
	if _, queued := m.queued[id]; queued {
		m.mu.Unlock()
		return
	}
	if _, running := m.jobs[id]; running {
		m.mu.Unlock()
		return
	}
	m.queued[id] = struct{}{}
	m.mu.Unlock()
	select {
	case m.queue <- id:
	default:
		m.mu.Lock()
		delete(m.queued, id)
		m.mu.Unlock()
	}
}

func (m *mediaLibraryManager) previewWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-m.queue:
			m.mu.Lock()
			delete(m.queued, id)
			if ctx.Err() != nil || !previewPending(m.items[id]) {
				m.mu.Unlock()
				continue
			}
			jobCtx, cancel := context.WithCancel(ctx)
			job := &previewJob{cancel: cancel, done: make(chan struct{})}
			m.jobs[id] = job
			m.mu.Unlock()
			m.generatePreviews(jobCtx, id)
			cancel()
			m.mu.Lock()
			delete(m.jobs, id)
			if _, exists := m.items[id]; !exists {
				m.removePreviewCacheLocked(id)
			}
			close(job.done)
			m.mu.Unlock()
		}
	}
}

func (m *mediaLibraryManager) generatePreviews(ctx context.Context, id string) {
	m.mu.Lock()
	item, exists := m.items[id]
	if !exists || !previewPending(item) || ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	item.PreviewState, item.PreviewError = "running", ""
	m.reviewRevision++
	item.UpdatedAt = time.Now().UTC()
	m.items[id] = item
	if err := m.saveLocked(); err != nil {
		log.Printf("Save running preview status: %v", err)
	}
	m.mu.Unlock()
	ctx, finish := m.server.operation(ctx, "preview.generate", slog.String("item_id", id))
	err := m.extractPreviews(ctx, item)
	defer func() { finish(err) }()
	m.mu.Lock()
	defer m.mu.Unlock()
	item, exists = m.items[id]
	if !exists || item.DeleteState != "active" {
		return
	}
	item.PreviewCount = m.availablePreviewCount(id)
	if err == nil && item.PreviewCount == mediaPreviewCount {
		item.PreviewState, item.PreviewError = "ready", ""
	} else if ctx.Err() == nil {
		item.PreviewState, item.PreviewError = "error", previewErrorMessage(err)
		if err == nil {
			err = errors.New("preview generation produced incomplete output")
		}
	} else {
		item.PreviewState, item.PreviewError = "pending", ""
	}
	item.UpdatedAt = time.Now().UTC()
	m.items[id] = item
	m.reviewRevision++
	if saveErr := m.saveLocked(); saveErr != nil {
		err = errors.Join(err, saveErr)
		log.Printf("Save preview status: %v", saveErr)
	}
}

func previewErrorMessage(err error) string {
	if err == nil {
		return "preview generation produced incomplete output"
	}
	return err.Error()
}

func (m *mediaLibraryManager) extractPreviews(ctx context.Context, item mediaLibraryItem) error {
	if m.server.media == nil || !m.server.media.available {
		return errors.New("FFmpeg and ffprobe are required to generate previews")
	}
	m.server.opMu.Lock()
	if err := m.checkDirectory(item); err != nil {
		m.server.opMu.Unlock()
		return err
	}
	if !m.server.mediaFileReady(item.DownloadDirectory, item.Path) {
		m.server.opMu.Unlock()
		return errors.New("download is still being verified")
	}
	root, err := openDownloadRoot(item.DownloadDirectory, item.Path)
	if err != nil {
		m.server.opMu.Unlock()
		return errors.New("download is no longer available")
	}
	file, err := root.Open(item.Path)
	root.Close()
	if err != nil {
		m.server.opMu.Unlock()
		return errors.New("download is no longer available")
	}
	info, statErr := file.Stat()
	if statErr != nil || !info.Mode().IsRegular() {
		file.Close()
		m.server.opMu.Unlock()
		return errors.New("download is not a regular media file")
	}
	if item.Origin == "library" && !item.FileModifiedAt.IsZero() &&
		(info.Size() != item.Size || !info.ModTime().Equal(item.FileModifiedAt)) {
		file.Close()
		m.server.opMu.Unlock()
		return errors.New("file changed; waiting for library discovery")
	}
	sourceID, err := m.server.media.addSource(file, m.server.mediaReference(item.DownloadDirectory, item.Path))
	m.server.opMu.Unlock()
	if err != nil {
		file.Close()
		return errors.New("unable to open media for preview generation")
	}
	defer m.server.media.removeSource(sourceID)
	probe, err := m.server.media.probe(ctx, sourceID)
	if err != nil {
		return err
	}
	if probe.Duration <= 0 {
		return errors.New("media duration is unavailable")
	}
	directory := filepath.Join(m.previewRoot, item.ID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	for index := 1; index <= mediaPreviewCount; index++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := filepath.Join(directory, fmt.Sprintf("%02d.webp", index))
		if info, err := os.Stat(target); err == nil && info.Mode().IsRegular() {
			continue
		}
		temporary := filepath.Join(directory, fmt.Sprintf(".%02d-%s.webp", index, randomID()))
		timestamp := probe.Duration * float64(index) / float64(mediaPreviewCount+1)
		frameCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		command := exec.CommandContext(frameCtx, m.server.media.ffmpeg,
			"-hide_banner", "-loglevel", "error", "-nostdin", "-ss", fmt.Sprintf("%.3f", timestamp),
			"-protocol_whitelist", "http,tcp", "-format_whitelist", inputFormats,
			"-i", m.server.media.baseURL+"/"+sourceID, "-frames:v", "1",
			"-vf", "scale=960:-2:force_original_aspect_ratio=decrease",
			"-c:v", "libwebp", "-quality", "72", "-compression_level", "2", "-y", temporary)
		command.WaitDelay = 3 * time.Second
		output := &limitedBuffer{limit: 16 << 10}
		command.Stderr = output
		err := command.Run()
		cancel()
		if err != nil {
			os.Remove(temporary)
			log.Printf("Generate media preview: %v: %s", err, output.data)
			return errors.New("unable to generate media previews")
		}
		if err := os.Rename(temporary, target); err != nil {
			os.Remove(temporary)
			return err
		}
	}
	if item.Origin == "library" {
		current, err := file.Stat()
		if err != nil || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
			cleanupErr := os.RemoveAll(directory)
			return errors.Join(errors.New("file changed while generating previews"), cleanupErr)
		}
	}
	return nil
}

func (m *mediaLibraryManager) availablePreviewCount(id string) int {
	return len(m.availablePreviewIndices(id))
}

func (m *mediaLibraryManager) availablePreviewIndices(id string) []int {
	directory := filepath.Join(m.previewRoot, id)
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		// Known files may remain readable even when directory enumeration is denied.
		return m.statPreviewIndices(id)
	}
	var present [mediaPreviewCount]bool
	for _, entry := range entries {
		name := entry.Name()
		if len(name) != 7 || !strings.EqualFold(name[2:], ".webp") || name[0] < '0' || name[0] > '9' || name[1] < '0' || name[1] > '9' {
			continue
		}
		index := int(name[0]-'0')*10 + int(name[1]-'0')
		if index < 1 || index > mediaPreviewCount {
			continue
		}
		regular := entry.Type().IsRegular()
		if entry.Type()&os.ModeSymlink != 0 || name[2:] != ".webp" {
			info, statErr := os.Stat(filepath.Join(directory, fmt.Sprintf("%02d.webp", index)))
			regular = statErr == nil && info.Mode().IsRegular()
		}
		present[index-1] = regular
	}
	var available []int
	for index, exists := range present {
		if exists {
			available = append(available, index+1)
		}
	}
	return available
}

func (m *mediaLibraryManager) statPreviewIndices(id string) []int {
	var available []int
	for index := 1; index <= mediaPreviewCount; index++ {
		info, err := os.Stat(filepath.Join(m.previewRoot, id, fmt.Sprintf("%02d.webp", index)))
		if err == nil && info.Mode().IsRegular() {
			available = append(available, index)
		}
	}
	return available
}

func (m *mediaLibraryManager) cancelAll() {
	m.mu.Lock()
	jobs := make([]*previewJob, 0, len(m.jobs))
	for _, job := range m.jobs {
		job.cancel()
		jobs = append(jobs, job)
	}
	m.mu.Unlock()
	for _, job := range jobs {
		select {
		case <-job.done:
		case <-time.After(5 * time.Second):
		}
	}
}

func (m *mediaLibraryManager) item(id string) (mediaLibraryItem, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, exists := m.items[id]
	return m.describeStorage(item), exists && item.DeleteState != "deleted"
}

func (m *mediaLibraryManager) playbackPath(id string) (string, bool) {
	item, ok := m.playbackItem(id)
	return item.Path, ok
}

func (m *mediaLibraryManager) playbackItem(id string) (mediaLibraryItem, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, exists := m.items[id]
	return item, exists && item.ContentState == "ready" && item.DeleteState == "active" && m.checkDirectory(item) == nil
}

func (m *mediaLibraryManager) checkDirectory(item mediaLibraryItem) error {
	if item.DownloadDirectory == "" {
		return fmt.Errorf("%w: media ownership is unknown; acquire this catalog title again to establish its download directory", errDownloadBusy)
	}
	if !m.server.mediaDirectoryAvailable(item.DownloadDirectory) {
		return fmt.Errorf("%w: restore this title's original download directory first", errDownloadBusy)
	}
	return nil
}

func (m *mediaLibraryManager) delete(id string) (bool, error) {
	return m.deletePath("", true, id)
}

func (m *mediaLibraryManager) deletePath(deletePath string, removeTorrents bool, id string) (bool, error) {
	return m.deletePathScoped(deletePath, removeTorrents, id, "")
}

func (m *mediaLibraryManager) deletePathScoped(deletePath string, removeTorrents bool, id, scope string) (bool, error) {
	m.server.opMu.Lock()
	m.mu.Lock()
	unlock := func() {
		m.mu.Unlock()
		m.server.opMu.Unlock()
	}
	directory := m.server.engine.Config().DownloadDirectory
	if id != "" {
		item, exists := m.items[id]
		if !exists || item.DeleteState == "deleted" {
			unlock()
			return false, os.ErrNotExist
		}
		if err := m.checkDirectory(item); err != nil {
			unlock()
			return false, err
		}
		if item.ImportRequested && item.Archive != nil && !item.Archive.SourceRemoved {
			unlock()
			return false, fmt.Errorf("%w: wait for library import to finish before deleting", errDownloadBusy)
		}
		if item.Archive != nil && item.Archive.Layout != "original" {
			unlock()
			return false, fmt.Errorf("%w: wait for previous imports to be restored before deleting", errDownloadBusy)
		}
		deletePath = item.DeletePath
		if scope == "file" {
			deletePath = item.Path
		} else if scope == "group" {
			deletePath = mediaUnitPath(item)
		}
		if !validDownloadPath(deletePath) {
			unlock()
			return false, errInvalidDownload
		}
		directory = item.DownloadDirectory
	}
	for itemID, candidate := range m.items {
		ownedPath := candidate.DeletePath
		if scope != "" {
			ownedPath = candidate.Path
		}
		if candidate.DownloadDirectory != directory || candidate.DeleteState == "deleted" ||
			(!overlapsPath(ownedPath, deletePath) && !overlapsPath(deletePath, ownedPath)) {
			continue
		}
		if candidate.DeleteState == "deleting" || scope != "group" && id != "" && itemID != id && candidate.Decision == "kept" {
			unlock()
			return false, fmt.Errorf("%w: another title in this download is kept or being deleted", errDownloadBusy)
		}
		if candidate.ImportRequested && candidate.Archive != nil && !candidate.Archive.SourceRemoved {
			unlock()
			return false, fmt.Errorf("%w: wait for library import to finish before deleting", errDownloadBusy)
		}
		if candidate.Archive != nil && candidate.Archive.Layout != "original" {
			unlock()
			return false, fmt.Errorf("%w: wait for previous imports to be restored before deleting", errDownloadBusy)
		}
	}
	var ids []string
	var waits []<-chan struct{}
	for itemID, candidate := range m.items {
		if candidate.DownloadDirectory != directory || !overlapsPath(candidate.Path, deletePath) || candidate.DeleteState == "deleted" {
			continue
		}
		ids = append(ids, itemID)
		candidate.DeleteState = "deleting"
		candidate.UpdatedAt = time.Now().UTC()
		m.items[itemID] = candidate
		delete(m.queued, itemID)
		if job := m.jobs[itemID]; job != nil {
			job.cancel()
			waits = append(waits, job.done)
		}
		if job := m.archiveJobs[itemID]; job != nil {
			job.cancel()
			waits = append(waits, job.done)
		}
	}
	var saveErr error
	if len(ids) != 0 {
		m.reviewRevision++
		saveErr = m.saveLocked()
	}
	if saveErr != nil {
		for _, itemID := range ids {
			candidate := m.items[itemID]
			candidate.DeleteState = "active"
			m.items[itemID] = candidate
		}
		unlock()
		return false, saveErr
	}
	unlock()
	for _, done := range waits {
		<-done
	}

	m.server.opMu.Lock()
	defer m.server.opMu.Unlock()
	var pending bool
	var err error
	if !m.server.mediaDirectoryAvailable(directory) {
		err = fmt.Errorf("%w: download directory changed during deletion; retry in the original directory", errDownloadBusy)
	} else if directory != m.server.engine.Config().DownloadDirectory {
		m.mu.Lock()
		copies := make([]mediaLibraryItem, 0, len(ids))
		for _, itemID := range ids {
			copies = append(copies, m.items[itemID])
		}
		m.mu.Unlock()
		for _, copy := range copies {
			if err = m.cleanArchiveSource(copy, true); err != nil {
				break
			}
		}
		if err == nil {
			pending, err = m.server.deleteLibraryFile(directory, deletePath)
			if err == nil {
				for _, copy := range copies {
					if copy.Archive == nil || copy.Archive.Layout != "original" {
						continue
					}
					for _, subtitle := range copy.Archive.Subtitles {
						if m.subtitleShared(directory, subtitle.Path) {
							continue
						}
						if _, cleanupErr := m.server.deleteLibraryFile(directory, subtitle.Path); cleanupErr != nil {
							err = errors.Join(err, cleanupErr)
						}
					}
				}
			}
		}
	} else {
		pending, err = m.server.deleteDownload(deletePath, removeTorrents)
		if errors.Is(err, os.ErrNotExist) && len(ids) != 0 {
			if removeTorrents {
				blocked, removeErr := m.server.engine.DeleteTorrentsUsing(deletePath)
				err = removeErr
				if err == nil && blocked {
					err = errTorrentPending
				}

				if err == nil && m.server.media != nil {
					m.server.media.releaseReferences(deletePath)
				}
			} else {
				err = nil
			}
		}
	}

	if err == nil {
		m.mu.Lock()
		var reservations []*mediaArchive
		for _, itemID := range ids {
			item := m.items[itemID]
			if item.Archive != nil && item.DownloadDirectory == item.Archive.SourceDirectory {
				reservations = append(reservations, item.Archive)
			}
		}
		m.mu.Unlock()
		for _, archive := range reservations {
			var cleanupPending bool
			cleanupPending, err = m.server.deleteArchivedFiles(archive)
			pending = pending || cleanupPending
			if err != nil {
				break
			}
		}
	}
	m.mu.Lock()
	now := time.Now().UTC()
	var deletedPaths []string
	for _, itemID := range ids {
		candidate := m.items[itemID]
		if err == nil {
			candidate.DeleteState = "deleted"
			candidate.ContentState = "deleted"
			candidate.PreviewState = "deleted"
			if candidate.DownloadDirectory == m.server.engine.Config().DownloadDirectory && candidate.Path != "" {
				deletedPaths = append(deletedPaths, candidate.Path)
			}
			if cleanupErr := os.RemoveAll(filepath.Join(m.previewRoot, itemID)); cleanupErr != nil {
				log.Printf("Delete media previews for %s: %v", itemID, cleanupErr)
			}
		} else {
			candidate.DeleteState = "active"
			if candidate.PreviewState == "running" {
				candidate.PreviewState = "pending"
			}
		}
		candidate.UpdatedAt = now
		m.items[itemID] = candidate
	}
	if len(ids) != 0 {
		m.reviewRevision++
		if saveErr := m.saveLocked(); saveErr != nil {
			err = errors.Join(err, saveErr)
		}
	}
	m.mu.Unlock()
	if err == nil && len(ids) != 0 {
		m.server.removeWatchHistoryDeleted(ids, deletedPaths)
	}
	return pending, err
}

func (m *mediaLibraryManager) list(decision, query string) []mediaLibraryItem {
	m.mu.Lock()
	query = strings.ToLower(strings.TrimSpace(query))
	items := make([]mediaLibraryItem, 0, len(m.items))
	groupCounts := make(map[string]int)
	download := m.server.engine.Config().DownloadDirectory
	for _, item := range m.items {
		if item.DownloadDirectory == download && item.DeleteState == "active" {
			groupCounts[item.Path]++
			for parent := path.Dir(item.Path); validDownloadPath(parent); parent = path.Dir(parent) {
				groupCounts[parent]++
			}
		}
	}
	for _, item := range m.items {
		if !m.visibleInLibrary(item) || item.DeleteState == "deleted" || decision == "pending" && item.Decision != "undecided" ||
			decision == "kept" && item.Decision != "kept" {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(item.Catalog.Name+" "+item.FileName), query) {
			continue
		}
		item = m.describeStorage(item)
		item.ImportBlocked = item.KeepImports && m.importBlocked(item)
		if item.DownloadDirectory == download {
			item.ImportGroupCount = groupCounts[importGroup(item.Path)]
		}
		items = append(items, item)
	}
	m.mu.Unlock()
	locations := m.server.engine.Config().MediaDirectories
	for index := range items {
		item := &items[index]
		for _, location := range locations {
			if location.Path == item.DownloadDirectory {
				item.Location, item.LocationID = location.Name, stableMediaItemID("location", location.Path)
				break
			}
		}
		available := m.availablePreviewIndices(item.ID)
		item.PreviewCount = len(available)
		item.PreviewThumbnail = ""
		if len(available) > 0 {
			item.PreviewThumbnail = "/api/media-library/" + item.ID + "/previews/" + strconv.Itoa(available[0])
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].CreatedAt.After(items[j].CreatedAt)
		}
		left, right := strings.ToLower(items[i].FileName), strings.ToLower(items[j].FileName)
		if left != right {
			return left < right
		}
		return items[i].ID < items[j].ID
	})
	return items
}

func (m *mediaLibraryManager) setDecision(id, decision string) error {
	if decision == "kept" {
		if item, exists := m.item(id); exists && item.DownloadDirectory == m.server.engine.Config().DownloadDirectory &&
			m.server.engine.Config().MediaDirectories != nil {
			return m.requestImport(id)
		}
	}
	m.server.opMu.Lock()
	defer m.server.opMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	item, exists := m.items[id]
	if !exists || item.DeleteState != "active" {
		return os.ErrNotExist
	}
	if item.Archive != nil && item.Archive.Layout != "original" {
		return fmt.Errorf("%w: wait for previous imports to be restored", errDownloadBusy)
	}
	if item.ImportRequested && (item.Archive == nil || !item.Archive.SourceRemoved) {
		return fmt.Errorf("%w: wait for library import to finish", errDownloadBusy)
	}
	previous := item
	item.Decision, item.UpdatedAt = decision, time.Now().UTC()
	m.items[id] = item
	if err := m.saveLocked(); err != nil {
		m.items[id] = previous
		return err
	}
	m.reviewRevision++
	return nil
}

func (m *mediaLibraryManager) previewStatus(id string) (mediaLibraryItem, []int, bool) {
	item, exists := m.item(id)
	if !exists {
		return mediaLibraryItem{}, nil, false
	}
	available := m.availablePreviewIndices(id)
	item.PreviewCount = len(available)
	return item, available, true
}

func (m *mediaLibraryManager) retryPreview(id string) error {
	m.mu.Lock()
	item, exists := m.items[id]
	if !exists || item.DeleteState != "active" {
		m.mu.Unlock()
		return os.ErrNotExist
	}
	if isAudioVideoPath(item.Path) && !isVideoPath(item.Path) {
		m.mu.Unlock()
		return errors.New("audio does not have video previews")
	}
	if err := m.checkDirectory(item); err != nil {
		m.mu.Unlock()
		return err
	}
	if item.ContentState != "ready" {
		m.mu.Unlock()
		return errors.New("media is not ready")
	}
	if _, running := m.jobs[id]; running {
		m.mu.Unlock()
		return errors.New("preview generation is already running")
	}
	previous := item
	item.PreviewState, item.PreviewError = "pending", ""
	m.items[id] = item
	err := m.saveLocked()
	if err != nil {
		m.items[id] = previous
	} else {
		m.reviewRevision++
	}
	m.mu.Unlock()
	if err == nil {
		m.enqueue(id)
	}
	return err
}

func (m *mediaLibraryManager) previewFile(id string, index int) (*os.File, error) {
	if _, exists := m.item(id); !exists || index < 1 || index > mediaPreviewCount {
		return nil, os.ErrNotExist
	}
	file, err := os.Open(filepath.Join(m.previewRoot, id, fmt.Sprintf("%02d.webp", index)))
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, os.ErrNotExist
	}
	return file, nil
}

func (s *Server) serveAcquisitions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		methodError(w, "GET, POST")
		return
	}
	if s.mediaLibrary == nil {
		http.Error(w, "Media library is unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Method == http.MethodGet {
		s.serveAcquisitionStatuses(w)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	defer r.Body.Close()
	var request struct {
		Source         string          `json:"source"`
		CatalogID      string          `json:"catalogId"`
		Kind           string          `json:"kind"`
		Review         bool            `json:"review"`
		AnotherVersion json.RawMessage `json:"anotherVersion"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "Invalid acquisition request", http.StatusBadRequest)
		return
	}
	anotherVersion := false
	if request.AnotherVersion != nil {
		switch string(request.AnotherVersion) {
		case "true":
			anotherVersion = true
		case "false":
		default:
			http.Error(w, "anotherVersion must be a boolean", http.StatusBadRequest)
			return
		}
	}
	release, ok := s.catalogRelease(request.CatalogID, request.Kind)
	if !ok {
		http.Error(w, "Catalog item not found", http.StatusNotFound)
		return
	}
	source := strings.TrimSpace(request.Source)
	infoHash, protocol, prepareAdd, prepErr := s.prepareAcquisitionSource(r.Context(), source, request.Review)
	if prepErr != nil {
		http.Error(w, prepErr.Error(), http.StatusBadRequest)
		return
	}
	acquisition := mediaAcquisition{
		ID:       stableMediaItemID(infoHash, request.Kind+"\x00"+request.CatalogID),
		InfoHash: strings.ToLower(infoHash), Source: source, Catalog: release,
		PosterURL: release.posterURL, CreatedAt: time.Now().UTC(), ContentState: "acquiring",
	}
	acquisition.Catalog.Torrents = nil
	s.opMu.Lock()
	defer s.opMu.Unlock()
	var addErr error
	err := s.mediaLibrary.recordAcquisition(acquisition, anotherVersion, func() error {
		addErr = prepareAdd()
		return addErr
	})
	if err != nil {
		var duplicate *titleExistsError
		if errors.As(err, &duplicate) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			writeJSON(w, struct {
				Code     string                 `json:"code"`
				Message  string                 `json:"message"`
				Existing acquisitionTitleStatus `json:"existing"`
			}{"title_exists", duplicate.Error(), duplicate.Existing})
			return
		}
		status := http.StatusInternalServerError
		if errors.Is(err, errDownloadBusy) {
			status = http.StatusConflict
		} else if err == addErr {
			status = http.StatusBadRequest
		}
		http.Error(w, err.Error(), status)
		return
	}
	if protocol == "" {
		protocol = engine.ProtocolBitTorrent
	}
	w.Header().Set("X-Transfer-Protocol", protocol)
	writeJSON(w, acquisition)
}

func (s *Server) catalogRelease(id, kind string) (movieRelease, bool) {
	s.moviesMu.Lock()
	defer s.moviesMu.Unlock()
	releases := s.movies
	if kind == "series" {
		releases = s.series
	} else if kind != "movie" {
		return movieRelease{}, false
	}
	for _, release := range releases {
		if release.ID == id {
			return release, true
		}
	}
	return movieRelease{}, false
}

func (s *Server) serveMediaLibrary(w http.ResponseWriter, r *http.Request, action string) {
	if s.mediaLibrary == nil {
		http.Error(w, "Media library is unavailable", http.StatusServiceUnavailable)
		return
	}
	if action == "" {
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		decision := r.URL.Query().Get("decision")
		if decision == "" {
			decision = "all"
		}
		if decision != "all" && decision != "pending" && decision != "kept" {
			http.Error(w, "Invalid media library decision filter", http.StatusBadRequest)
			return
		}
		var items []mediaLibraryItem
		if r.URL.Query().Get("grouped") == "1" {
			items = s.mediaLibrary.listGrouped(decision, r.URL.Query().Get("q"))
		} else {
			items = s.mediaLibrary.list(decision, r.URL.Query().Get("q"))
		}
		if location := r.URL.Query().Get("location"); location != "" {
			filtered := make([]mediaLibraryItem, 0, len(items))
			for _, item := range items {
				if item.LocationID == location {
					filtered = append(filtered, item)
				}
			}
			items = filtered
		}
		storage := r.URL.Query().Get("storage")
		if storage != "" && storage != "all" && storage != "stored" && storage != "staged" {
			http.Error(w, "Invalid media storage filter", http.StatusBadRequest)
			return
		}
		if storage == "stored" || storage == "staged" {
			filtered := make([]mediaLibraryItem, 0, len(items))
			directory := s.engine.Config().DownloadDirectory
			for _, item := range items {
				if (item.DownloadDirectory == directory) == (storage == "staged") {
					filtered = append(filtered, item)
				}
			}
			items = filtered
		}
		type locationInfo struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		locations := []locationInfo{{ID: "downloads", Name: "Downloads"}}
		if storage == "stored" {
			locations = []locationInfo{}
		}
		for _, location := range s.engine.Config().MediaDirectories {
			locations = append(locations, locationInfo{stableMediaItemID("location", location.Path), location.Name})
		}
		writeJSON(w, struct {
			Items     []mediaLibraryItem `json:"items"`
			Warning   string             `json:"warning,omitempty"`
			Locations []locationInfo     `json:"locations"`
		}{items, s.mediaLibrary.discoveryWarning(), locations})
		return
	}
	parts := strings.Split(action, "/")
	if len(parts) > 2 && (len(parts) != 3 || parts[1] != "previews") {
		http.NotFound(w, r)
		return
	}
	id := parts[0]
	if len(parts) == 2 && parts[1] == "empty-parent" {
		s.serveMediaEmptyParent(w, r, id)
		return
	}
	item, exists := s.mediaLibrary.item(id)
	if !exists {
		http.NotFound(w, r)
		return
	}
	if len(parts) == 1 {
		if r.Method == http.MethodGet {
			writeJSON(w, item)
		} else {
			methodError(w, "GET")
		}
		return
	}
	switch parts[1] {
	case "playlist.m3u":
		s.serveMediaPlaylistM3U(w, r, item)
	case "metadata":
		s.serveMediaMetadata(w, r, id)
	case "import":
		s.serveMediaImport(w, r, id)
	case "decision":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		var request struct {
			Decision string `json:"decision"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		defer r.Body.Close()
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF ||
			(request.Decision != "kept" && request.Decision != "undecided") {
			http.Error(w, "Decision must be kept or undecided", http.StatusBadRequest)
			return
		}
		var decisionErr error
		if r.URL.Query().Get("scope") == "group" {
			decisionErr = s.mediaLibrary.setGroupDecision(id, request.Decision)
		} else if r.URL.Query().Get("scope") == "" {
			decisionErr = s.mediaLibrary.setDecision(id, request.Decision)
		} else {
			http.Error(w, "Invalid media decision scope", http.StatusBadRequest)
			return
		}
		if err := decisionErr; err != nil {
			log.Printf("Save media decision: %v", err)
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, struct {
			Decision string `json:"decision"`
		}{request.Decision})
	case "delete":
		if r.Method != http.MethodDelete {
			methodError(w, "DELETE")
			return
		}
		scope := r.URL.Query().Get("scope")
		if scope != "" && scope != "file" && scope != "group" {
			http.Error(w, "Invalid media deletion scope", http.StatusBadRequest)
			return
		}
		pending, err := s.mediaLibrary.deletePathScoped("", true, id, scope)
		if err == nil {
			deletedPath := item.DeletePath
			if scope == "file" {
				deletedPath = item.Path
			} else if scope == "group" {
				deletedPath = mediaUnitPath(item)
			}
			s.emptyParentHeader(w, deletedPath, item.DownloadDirectory, id)
		}
		switch {
		case errors.Is(err, os.ErrNotExist):
			http.NotFound(w, r)
		case errors.Is(err, errTorrentPending), errors.Is(err, errDownloadBusy):
			http.Error(w, err.Error(), http.StatusConflict)
		case err != nil:
			http.Error(w, "Unable to delete media: "+err.Error(), http.StatusInternalServerError)
		case pending:
			w.Header().Set("X-Cloud-Torrent-Cleanup", "pending")
			w.WriteHeader(http.StatusAccepted)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	case "previews":
		if len(parts) == 2 {
			if r.Method == http.MethodPost {
				if err := s.mediaLibrary.retryPreview(id); err != nil {
					http.Error(w, err.Error(), http.StatusConflict)
					return
				}
			} else if r.Method != http.MethodGet {
				methodError(w, "GET, POST")
				return
			}
			item, available, _ := s.mediaLibrary.previewStatus(id)
			images := make([]struct {
				Index int    `json:"index"`
				URL   string `json:"url"`
			}, 0, len(available))
			for _, index := range available {
				images = append(images, struct {
					Index int    `json:"index"`
					URL   string `json:"url"`
				}{index, "/api/media-library/" + id + "/previews/" + strconv.Itoa(index)})
			}
			writeJSON(w, struct {
				Status string `json:"status"`
				Error  string `json:"error,omitempty"`
				Images any    `json:"images"`
			}{item.PreviewState, item.PreviewError, images})
			return
		}
		if len(parts) == 3 && r.Method == http.MethodGet {
			index, _ := strconv.Atoi(parts[2])
			file, err := s.mediaLibrary.previewFile(id, index)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer file.Close()
			info, _ := file.Stat()
			w.Header().Set("Content-Type", "image/webp")
			w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
			http.ServeContent(w, r, info.Name(), info.ModTime(), file)
			return
		}
		http.NotFound(w, r)
	case "content":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodError(w, "GET, HEAD")
			return
		}
		s.serveDownload(w, r, "", id)
	default:
		http.NotFound(w, r)
	}
}

func (m *mediaLibraryManager) posterURL(catalogID, kind string) string {
	if kind != "series" {
		kind = "movie"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	baseID, _, _ := strings.Cut(catalogID, ":")
	fallback := ""
	for _, item := range m.items {
		if item.Catalog.Kind != kind || item.PosterURL == "" || item.DeleteState == "deleted" {
			continue
		}
		if item.Catalog.ID == catalogID {
			return item.PosterURL
		}
		if fallback == "" && baseID != "" {
			if itemBase, _, _ := strings.Cut(item.Catalog.ID, ":"); itemBase == baseID {
				fallback = item.PosterURL
			}
		}
	}
	return fallback
}

func (m *mediaLibraryManager) hasCatalogID(catalogID, kind string) bool {
	if kind != "series" {
		kind = "movie"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	baseID, _, _ := strings.Cut(catalogID, ":")
	for _, item := range m.items {
		if item.Catalog.Kind != kind || item.Catalog.ID == "" || item.DeleteState == "deleted" {
			continue
		}
		if item.Catalog.ID == catalogID {
			return true
		}
		if baseID != "" {
			if itemBase, _, _ := strings.Cut(item.Catalog.ID, ":"); itemBase == baseID {
				return true
			}
		}
	}
	return false
}
