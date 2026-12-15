package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/anacrolix/generics"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"github.com/jpillora/cloud-torrent/internal/ed2k"
	"golang.org/x/time/rate"
)

// Engine serializes configuration, torrent operations and snapshot construction.
type Engine struct {
	mut             sync.Mutex
	workers         sync.WaitGroup
	maintenance     sync.WaitGroup
	cacheDir        string
	stateLock       *os.File
	client          *torrent.Client
	storage         *validatedStorage
	config          Config
	ts              map[string]*Torrent
	incomplete      map[string]bool
	cancel          chan struct{}
	closed          bool
	downloadLimiter        *rate.Limiter
	uploadLimiter          *rate.Limiter
	effectiveDownloadLimit int64
	effectiveUploadLimit   int64
	nextQueueOrder         uint64
	maintenanceErr         string
	extraTrackers          []string
	netMu                  sync.Mutex
	customDial             func(ctx context.Context, network, address string) (net.Conn, error)
	extHTTP                *http.Client
	ed2kServers            []ed2k.ServerEntry
	ed2kUserHash           [16]byte
	kadID                  ed2k.KadID
	kadNode                *ed2k.KadNode
	ed2kHighID             bool
	ed2kHighIDAt           int64
	ed2kClientID           uint32
	lastNodesDatSync       int64
	lastServerMetSync      int64
	p2pLastRefresh         time.Time
	btDHTCached        []btDHTNodeEntry
	btDHTDigest        [32]byte
	kadDigest          [32]byte
	ed2kSrvDigest      [32]byte
	lastNodeCacheFlush time.Time
	ed2kLn             net.Listener
	ed2kPort           int
	ed2kConnMu         sync.Mutex
	ed2kConns          map[net.Conn]struct{}
	ed2kWG             sync.WaitGroup
	ed2kCallbackMu     sync.Mutex
	ed2kActiveHooks    map[[16]byte]*ed2kTransferHook
	ed2kExpectedCB     map[[16]byte]map[[16]byte]time.Time
	ed2kExpectedIPCB   map[string]map[[16]byte]time.Time
	ed2kExpectedAnonCB map[[16]byte]time.Time
	ed2kSrvWake        chan struct{}
}

func New() *Engine {
	return &Engine{ts: make(map[string]*Torrent), incomplete: make(map[string]bool)}
}

func (e *Engine) Config() Config {
	e.mut.Lock()
	defer e.mut.Unlock()
	config := e.config
	config.MediaDirectories = slices.Clone(e.config.MediaDirectories)
	return config
}

func (e *Engine) Ready() bool {
	e.mut.Lock()
	defer e.mut.Unlock()
	return e.client != nil && !e.closed
}

func (e *Engine) Configure(c Config) (err error) {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.closed {
		return errors.New("engine is closed")
	}
	if err := c.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(c.StateDirectory) == "" {
		return errors.New("torrent state directory must not be empty")
	}
	root, err := filepath.Abs(c.DownloadDirectory)
	if err != nil {
		return err
	}
	c.DownloadDirectory = filepath.Clean(root)
	c.StateDirectory, err = filepath.Abs(c.StateDirectory)
	if err != nil {
		return fmt.Errorf("torrent state directory: %w", err)
	}
	if containsPath(c.DownloadDirectory, c.StateDirectory) || containsPath(c.StateDirectory, c.DownloadDirectory) {
		return errors.New("torrent state and download directories must be separate")
	}
	c.MediaDirectories = slices.Clone(c.MediaDirectories)
	if e.client != nil && e.config.Equal(c) {
		return nil
	}
	withoutLimits := c
	withoutLimits.DownloadRateLimit, withoutLimits.UploadRateLimit = e.config.DownloadRateLimit, e.config.UploadRateLimit
	withoutLimits.MaxActiveDownloads = e.config.MaxActiveDownloads
	withoutLimits.CompletedRetentionHours = e.config.CompletedRetentionHours
	withoutLimits.MediaDirectories = e.config.MediaDirectories
	withoutLimits.DefaultMediaDirectory = e.config.DefaultMediaDirectory
	withoutLimits.AutoImportCompleted = e.config.AutoImportCompleted
	withoutLimits.AutoFetchSubtitles = e.config.AutoFetchSubtitles
	withoutLimits.AutoReplaceStalled = e.config.AutoReplaceStalled
	withoutLimits.DiskLowWarningGiB = e.config.DiskLowWarningGiB
	withoutLimits.DiskAutoPauseGiB = e.config.DiskAutoPauseGiB
	if e.client != nil && withoutLimits.Equal(e.config) {
		previous := e.config
		e.downloadLimiter.SetLimit(transferLimit(c.DownloadRateLimit))
		e.uploadLimiter.SetLimit(transferLimit(c.UploadRateLimit))
		e.effectiveDownloadLimit = c.DownloadRateLimit
		e.effectiveUploadLimit = c.UploadRateLimit
		e.config = c
		var policyErr error
		if c.CompletedRetentionHours != previous.CompletedRetentionHours {
			policyErr = e.maintainLocked(time.Now())
		} else if c.MaxActiveDownloads != previous.MaxActiveDownloads {
			e.scheduleLocked(false)
		}
		if policyErr != nil {
			e.config = previous
			e.downloadLimiter.SetLimit(transferLimit(previous.DownloadRateLimit))
			e.uploadLimiter.SetLimit(transferLimit(previous.UploadRateLimit))
			e.effectiveDownloadLimit = previous.DownloadRateLimit
			e.effectiveUploadLimit = previous.UploadRateLimit
			e.scheduleLocked(false)
			return policyErr
		}
		return nil
	}
	if len(e.ts) != 0 && c.DownloadDirectory != e.config.DownloadDirectory {
		return errors.New("remove torrents before changing the download directory")
	}
	if e.client != nil && c.StateDirectory != e.config.StateDirectory {
		return errors.New("restart before changing the torrent state directory")
	}
	if err := os.MkdirAll(c.DownloadDirectory, 0750); err != nil {
		return fmt.Errorf("create download directory: %w", err)
	}
	cacheDir, err := prepareStateDirectory(c.StateDirectory)
	if err != nil {
		return err
	}
	if e.stateLock == nil {
		e.stateLock, err = acquireStateLock(cacheDir)
		if err != nil {
			return err
		}
		defer func() {
			if err != nil {
				err = errors.Join(err, e.stateLock.Close())
				e.stateLock = nil
			}
		}()
	}
	var records, previousRecords []savedTorrent
	var transfers, previousTransfers []savedTransfer
	var loadedIncomplete map[string]bool
	previousIncomplete := maps.Clone(e.incomplete)
	if e.client == nil {
		records, transfers, loadedIncomplete, err = loadFullStateAll(cacheDir, c.DownloadDirectory)
	} else {
		if err := e.reconcileAliasesLocked(); err != nil {
			return err
		}
		previousRecords, err = e.recordsLocked()
		previousTransfers = e.transferRecordsLocked()
		if err == nil {
			err = e.saveLocked()
		}
		records = previousRecords
		transfers = previousTransfers
		if c.DownloadDirectory == e.config.DownloadDirectory {
			loadedIncomplete = maps.Clone(e.incomplete)
		}
	}
	if err != nil {
		return err
	}
	// Parse persisted metadata before closing a working client.
	seenShort, err := validateRecordsWithSet(records)
	if err != nil {
		return err
	}
	if err := validateSavedTransfers(transfers, seenShort); err != nil {
		return err
	}
	oldConfig, oldCache, hadClient := e.config, e.cacheDir, e.client != nil
	if err := e.closeClientLocked(); err != nil {
		if hadClient {
			e.incomplete = previousIncomplete
			return errors.Join(err, e.openLocked(oldConfig, oldCache, previousRecords, previousTransfers))
		}
		return err
	}
	if hadClient {
		if err := e.reconcileAliasesLocked(); err != nil {
			e.incomplete = previousIncomplete
			return errors.Join(err, e.openLocked(oldConfig, oldCache, previousRecords, previousTransfers))
		}
		// Include metadata and counters finalized while peer connections closed.
		latestRecords, err := e.recordsLocked()
		if err != nil {
			e.incomplete = previousIncomplete
			return errors.Join(err, e.openLocked(oldConfig, oldCache, previousRecords, previousTransfers))
		}
		latestTransfers := e.transferRecordsLocked()
		previousRecords = latestRecords
		previousTransfers = latestTransfers
		if c.DownloadDirectory == oldConfig.DownloadDirectory {
			records = previousRecords
			transfers = previousTransfers
		}
		if err := e.saveLocked(); err != nil {
			e.incomplete = previousIncomplete
			rollback := e.openLocked(oldConfig, oldCache, previousRecords, previousTransfers)
			return errors.Join(err, rollback)
		}
	}
	if loadedIncomplete == nil {
		loadedIncomplete = make(map[string]bool)
	}
	e.incomplete = loadedIncomplete
	if err := e.openLocked(c, cacheDir, records, transfers); err != nil {
		if hadClient {
			e.incomplete = previousIncomplete
			if rollback := e.openLocked(oldConfig, oldCache, previousRecords, previousTransfers); rollback != nil {
				return errors.Join(err, fmt.Errorf("restoring previous client: %w", rollback))
			}
		}
		return err
	}
	if !hadClient {
		if err := e.saveLocked(); err != nil {
			return errors.Join(err, e.closeClientLocked())
		}
	}
	return nil
}

func (e *Engine) openLocked(c Config, cacheDir string, records []savedTorrent, transfers []savedTransfer) error {
	pieceDirectory, err := preparePieceStateDirectory(cacheDir, c.DownloadDirectory)
	if err != nil {
		return fmt.Errorf("prepare piece verification state: %w", err)
	}
	for _, name := range pieceVerificationFiles {
		path := filepath.Join(pieceDirectory, name)
		if info, err := os.Lstat(path); err == nil {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("piece verification state must be a regular file: %s", path)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	completion, err := storage.NewDefaultPieceCompletionForDir(pieceDirectory)
	if err != nil {
		return fmt.Errorf("open persistent piece verification state: %w", err)
	}
	// Keep stable paths for partial downloads, file ownership and media access.
	data := &validatedStorage{ClientImplCloser: storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir:         c.DownloadDirectory,
		UsePartFiles:          generics.Some(false),
		PieceCompletion:       completion,
		ReleaseCompletedFiles: true,
	})}
	cachedBTDHT := loadBTDHTNodeCache(cacheDir)
	startingNodes := buildDHTStartingNodesGetter(cachedBTDHT)
	clientConfig := c.clientConfig()
	clientConfig.DefaultStorage = data
	clientConfig.DhtStartingNodes = startingNodes
	client, err := torrent.NewClient(clientConfig)
	// A just-closed UDP transport can briefly retain the listener while its
	// last connection is being released.
	for attempt := 0; errors.Is(err, syscall.EADDRINUSE) && attempt < 5; attempt++ {
		time.Sleep(20 * time.Millisecond)
		clientConfig = c.clientConfig()
		clientConfig.DefaultStorage = data
		clientConfig.DhtStartingNodes = startingNodes
		client, err = torrent.NewClient(clientConfig)
	}
	if err != nil {
		return errors.Join(err, data.Close())
	}
	e.client, e.storage, e.config, e.cacheDir = client, data, c, cacheDir
	e.downloadLimiter, e.uploadLimiter = clientConfig.DownloadRateLimiter, clientConfig.UploadRateLimiter
	e.effectiveDownloadLimit, e.effectiveUploadLimit = c.DownloadRateLimit, c.UploadRateLimit
	e.btDHTCached = cachedBTDHT
	e.btDHTDigest = digestBTDHTNodes(cachedBTDHT)
	e.lastNodeCacheFlush = time.Now()
	e.loadOrCreateP2PIdentityLocked(cacheDir)
	e.loadED2KServersLocked(cacheDir)
	e.ed2kSrvDigest = digestED2KServers(e.ed2kServers)
	e.ts = make(map[string]*Torrent)
	e.nextQueueOrder = 0
	e.maintenanceErr = ""
	e.cancel = make(chan struct{})
	e.startED2KPeerListenerLocked()
	sort.Slice(records, func(i, j int) bool { return records[i].InfoHash < records[j].InfoHash })
	for _, record := range records {
		spec, err := record.spec()
		if err != nil {
			return errors.Join(err, e.closeClientLocked())
		}
		t, fresh, err := addTorrentPaused(client, e.withExtraTrackersLocked(spec))
		if err != nil {
			return errors.Join(fmt.Errorf("restoring torrent %s: %w", record.InfoHash, err), e.closeClientLocked())
		}
		if !fresh {
			return errors.Join(fmt.Errorf("duplicate torrent identity in state: %s", record.InfoHash), e.closeClientLocked())
		}
		selected := record.Files
		if selected == nil {
			selected = make(map[string]bool)
		}
		entry := &Torrent{InfoHash: record.InfoHash, Protocol: ProtocolBitTorrent, Started: record.Started, Review: record.Review,
			CompletedAt: record.CompletedAt, queueOrder: record.QueueOrder,
			allFiles: record.AllFiles, selected: selected, magnet: record.Magnet, t: t,
			uploadedBase: record.Uploaded, metadataReady: len(spec.InfoBytes) != 0}
		if entry.Review {
			entry.Started = false
		}
		if entry.Started && entry.queueOrder == 0 {
			entry.queueOrder = e.allocateQueueOrderLocked()
		} else if entry.queueOrder > e.nextQueueOrder {
			e.nextQueueOrder = entry.queueOrder
		}
		e.ts[entry.InfoHash] = entry
		e.watchWriteErrorsLocked(entry)
		e.watchLocked(entry)
	}
	sort.Slice(transfers, func(i, j int) bool { return transfers[i].InfoHash < transfers[j].InfoHash })
	for _, rec := range transfers {
		entry, err := e.restoreTransferLocked(rec)
		if err != nil {
			return errors.Join(fmt.Errorf("restoring transfer %s: %w", rec.InfoHash, err), e.closeClientLocked())
		}
		if entry.Started && entry.queueOrder == 0 {
			entry.queueOrder = e.allocateQueueOrderLocked()
		} else if entry.queueOrder > e.nextQueueOrder {
			e.nextQueueOrder = entry.queueOrder
		}
		e.ts[entry.InfoHash] = entry
	}
	e.scheduleLocked(true)
	e.startMaintenanceLocked()
	return nil
}

func (e *Engine) closeClientLocked() error {
	var err error
	e.persistNodeCachesLocked()
	if e.cancel != nil {
		close(e.cancel)
		e.cancel = nil
	}
	e.stopED2KPeerListenerLocked()
	var dones []<-chan struct{}
	for _, t := range e.ts {
		if t.ext != nil {
			if done := t.ext.stop(); done != nil {
				dones = append(dones, done)
			}
		}
	}
	for _, done := range dones {
		<-done
	}
	e.ed2kWG.Wait()
	e.netMu.Lock()
	extHTTP := e.extHTTP
	e.netMu.Unlock()
	if extHTTP != nil {
		extHTTP.CloseIdleConnections()
	}
	if e.client != nil {
		err = errors.Join(e.client.Close()...)
		e.client = nil
	}
	if e.storage != nil {
		err = errors.Join(err, e.storage.Close())
		e.storage = nil
	}
	e.nextQueueOrder = 0
	e.maintenanceErr = ""
	return err
}

// Close persists selections and waits for all metadata workers to exit.
func (e *Engine) Close() error {
	e.mut.Lock()
	if e.closed {
		e.mut.Unlock()
		e.workers.Wait()
		e.maintenance.Wait()
		return nil
	}
	e.closed = true
	hadClient := e.client != nil
	err := e.closeClientLocked()
	if hadClient {
		if reconcileErr := e.reconcileAliasesLocked(); reconcileErr != nil {
			err = errors.Join(err, reconcileErr)
		} else {
			err = errors.Join(err, e.saveLocked())
		}
	}
	e.mut.Unlock()
	e.workers.Wait()
	e.maintenance.Wait()
	if e.stateLock != nil {
		err = errors.Join(err, e.stateLock.Close())
		e.stateLock = nil
	}
	return err
}

func (e *Engine) NewMagnet(uri string) error {
	return e.NewMagnetWithOptions(uri, AddOptions{})
}

type AddOptions struct {
	Review bool
}

func (e *Engine) NewMagnetWithOptions(uri string, options AddOptions) error {
	spec, err := torrent.TorrentSpecFromMagnetUri(uri)
	if err != nil {
		return err
	}
	return e.NewTorrentWithOptions(spec, options)
}

func addTorrentPaused(client *torrent.Client, spec *torrent.TorrentSpec) (*torrent.Torrent, bool, error) {
	// Establish transfer policy before metadata initializes storage, piece
	// completion and v2 request state. Sources and peers are merged afterward.
	opts := spec.AddTorrentOpts
	opts.InfoBytes, opts.PieceLayers = nil, nil
	opts.DisallowDataDownload, opts.DisallowDataUpload = true, true
	t, fresh := client.AddTorrentOpt(opts)
	metadata := *spec
	metadata.ChunkSize = 0
	if err := t.MergeSpec(&metadata); err != nil {
		if fresh {
			t.Drop()
		}
		return nil, false, err
	}
	return t, fresh, nil
}

func (e *Engine) NewTorrent(spec *torrent.TorrentSpec) error {
	return e.NewTorrentWithOptions(spec, AddOptions{})
}

func (e *Engine) NewTorrentWithOptions(spec *torrent.TorrentSpec, options AddOptions) error {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil || e.closed {
		return errors.New("engine is not configured")
	}
	if spec == nil {
		return errors.New("missing torrent specification")
	}
	if err := validateTorrentIdentity(spec); err != nil {
		return err
	}
	if len(spec.InfoBytes) != 0 {
		if err := validateInfo(spec.InfoBytes); err != nil {
			return err
		}
		actual, err := torrent.TorrentSpecFromMetaInfoErr(&metainfo.MetaInfo{InfoBytes: spec.InfoBytes})
		if err != nil {
			return err
		}
		if err := validateInfoHashes(spec, actual); err != nil {
			return err
		}
	}
	for _, hash := range specInfoHashes(spec) {
		if _, exists := e.ts[hash]; exists && e.ts[hash].ext != nil {
			return fmt.Errorf("torrent infohash %s conflicts with an existing transfer", hash)
		}
		if _, err := e.lookupIdentityLocked(hash); err != nil {
			return err
		}
	}
	tt, fresh, err := addTorrentPaused(e.client, e.withExtraTrackersLocked(spec))
	if err != nil {
		return err
	}
	if !fresh {
		for _, entry := range e.ts {
			if entry.t == tt {
				if err := e.mergeAliasesLocked(entry); err != nil {
					return err
				}
				if entry.Review != options.Review {
					e.scheduleLocked(true)
					if options.Review {
						return errors.New("torrent already exists without file review")
					}
					return errors.New("torrent already exists and is awaiting file review")
				}
				e.scheduleLocked(true)
				return nil
			}
		}
		return errors.New("torrent engine returned an unmanaged torrent")
	}
	t := &Torrent{InfoHash: specInfoHashes(spec)[0], Protocol: ProtocolBitTorrent, Started: e.config.AutoStart && !options.Review,
		Review:   options.Review,
		allFiles: true, selected: make(map[string]bool), magnet: specMagnet(spec), t: tt,
		metadataReady: len(spec.InfoBytes) != 0}
	if t.Started {
		t.queueOrder = e.allocateQueueOrderLocked()
	}
	e.ts[t.InfoHash] = t
	if t.metadataReady {
		if err := e.mergeAliasesLocked(t); err != nil {
			delete(e.ts, t.InfoHash)
			tt.Drop()
			return err
		}
	}
	if err := e.saveLocked(); err != nil {
		delete(e.ts, t.InfoHash)
		tt.Drop()
		return err
	}
	e.watchWriteErrorsLocked(t)
	e.scheduleLocked(true)
	e.watchLocked(t)
	return nil
}

func (e *Engine) watchLocked(t *Torrent) {
	if t.metadataReady {
		return
	}
	cancel := e.cancel
	underlying := t.t
	storage := e.storage
	hash := underlying.InfoHash()
	rejected := storage.rejection(hash)
	e.workers.Add(1)
	go func() {
		defer e.workers.Done()
		defer storage.forgetRejection(hash, rejected)
		var metadataErr error
		select {
		case <-cancel:
			return
		case <-underlying.Closed():
			return
		case <-underlying.GotInfo():
		case metadataErr = <-rejected:
		}
		e.mut.Lock()
		defer e.mut.Unlock()
		if e.closed || e.cancel != cancel || e.ts[t.InfoHash] != t {
			return
		}
		if metadataErr == nil {
			metadataErr = validateInfo(t.t.Metainfo().InfoBytes)
		}
		if metadataErr != nil {
			t.metadataErr = metadataErr
			t.Error = metadataErr.Error()
			t.Started = false
			e.scheduleLocked(true)
			return
		}
		if err := e.mergeAliasesLocked(t); err != nil {
			t.Error = fmt.Sprintf("merging torrent identities: %v", err)
			t.Started = false
			e.scheduleLocked(true)
			return
		}
		if err := e.saveLocked(); err != nil {
			t.Error = fmt.Sprintf("saving metadata: %v", err)
			e.scheduleLocked(true)
			return
		}
		e.scheduleLocked(true)
	}()
}

func (e *Engine) applyLocked(t *Torrent) {
	if t.ext != nil {
		e.applyExternalLocked(t)
		return
	}
	t.Update(t.t)
	if t.Active && t.Loaded && t.metadataReady && t.Error == "" {
		t.t.AllowDataDownload()
	}
	for _, f := range t.Files {
		f.Selected = t.allFiles || t.selected[f.Path]
		f.Started = t.Started && f.Selected
		priority := torrent.PiecePriorityNone
		if t.Active && f.Selected && t.metadataReady && t.Error == "" {
			priority = torrent.PiecePriorityNormal
		}
		f.f.SetPriority(priority)
	}
	// Clear file priorities before disabling data to keep the pending-piece
	// index consistent with paused selections.
	seeding := e.config.EnableUpload && e.config.EnableSeeding && t.Started && t.SelectedReady && t.Error == ""
	if !t.Active || !t.Loaded || !t.metadataReady || t.Error != "" {
		t.t.DisallowDataDownload()
		t.DownloadRate = 0
		if seeding {
			t.t.AllowDataUpload()
			t.t.SetMaxEstablishedConns(defaultEstablishedConnsPerTorrent)
		} else {
			t.t.DisallowDataUpload()
			// Release live peer connections only for queued transfers waiting behind
			// MaxActiveDownloads so large queues (100-300+ items) stay lean without
			// disrupting paused metadata resolution or loopback peer tests.
			if t.Queued && t.Loaded && t.metadataReady {
				t.t.SetMaxEstablishedConns(0)
			} else {
				t.t.SetMaxEstablishedConns(defaultEstablishedConnsPerTorrent)
			}
		}
	} else {
		t.t.SetMaxEstablishedConns(defaultEstablishedConnsPerTorrent)
		if e.config.EnableUpload {
			t.t.AllowDataUpload()
		} else {
			t.t.DisallowDataUpload()
		}
	}
	t.updateDiagnostics(e.config)
}

// PauseActiveDownloads pauses all started unfinished transfers (used by the
// low-disk circuit breaker) and returns how many transfers were paused.
func (e *Engine) PauseActiveDownloads() int {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil || e.closed {
		return 0
	}
	paused := 0
	for _, t := range e.ts {
		if t.Started && !t.SelectedReady && !t.Review {
			t.PausedReason = "disk"
			t.setStarted(false)
			paused++
		}
	}
	if paused > 0 {
		e.scheduleLocked(true)
		_ = e.saveLocked()
	}
	return paused
}

func snapshotTorrent(t *Torrent, includeFiles bool) *Torrent {
	snapshot := *t
	snapshot.QueueOrder = t.queueOrder
	snapshot.t, snapshot.ext, snapshot.selected = nil, nil, nil
	snapshot.Files = nil
	if includeFiles {
		snapshot.Files = make([]*File, len(t.Files))
		files := make([]File, len(t.Files))
		for i, f := range t.Files {
			files[i] = *f
			files[i].f = nil
			snapshot.Files[i] = &files[i]
		}
	}
	return &snapshot
}

func (e *Engine) torrentSnapshots(includeFiles bool) map[string]*Torrent {
	e.mut.Lock()
	defer e.mut.Unlock()
	result := make(map[string]*Torrent, len(e.ts))
	if e.client == nil {
		return result
	}
	for hash, t := range e.ts {
		if includeFiles {
			t.Update(t.t)
		} else {
			t.updateSummary(t.t)
		}
		t.updateDiagnostics(e.config)
		result[hash] = snapshotTorrent(t, includeFiles)
	}
	return result
}

// GetTorrents returns independent snapshots, never engine-owned pointers.
func (e *Engine) GetTorrents() map[string]*Torrent {
	return e.torrentSnapshots(true)
}

// GetTorrentSummaries omits per-file details for inexpensive polling.
func (e *Engine) GetTorrentSummaries() map[string]*Torrent {
	return e.torrentSnapshots(false)
}

// GetTorrentFiles returns a detached, current file snapshot for one torrent.
func (e *Engine) GetTorrentFiles(hash string) ([]*File, error) {
	e.mut.Lock()
	defer e.mut.Unlock()
	t, err := e.getTorrentLocked(hash)
	if err != nil {
		return nil, err
	}
	t.Update(t.t)
	snapshot := snapshotTorrent(t, true)
	return snapshot.Files, nil
}

func (e *Engine) getTorrentLocked(hash string) (*Torrent, error) {
	if e.client == nil || e.closed {
		return nil, errors.New("engine is not configured")
	}
	id, err := normalizeInfoHash(hash)
	if err != nil {
		return nil, err
	}
	t, ok := e.ts[id]
	if !ok {
		var err error
		t, err = e.lookupIdentityLocked(id)
		if err != nil {
			return nil, err
		}
		if t == nil {
			return nil, fmt.Errorf("missing torrent %s", hash)
		}
	}
	return t, nil
}

func (e *Engine) changeSelection(hash string, change func(*Torrent) error) error {
	e.mut.Lock()
	defer e.mut.Unlock()
	t, err := e.getTorrentLocked(hash)
	if err != nil {
		return err
	}
	t.Update(t.t)
	if t.metadataErr != nil {
		return t.metadataErr
	}
	if t.Loaded && t.t != nil {
		if err := validateInfo(t.t.Metainfo().InfoBytes); err != nil {
			return err
		}
		if err := e.mergeAliasesLocked(t); err != nil {
			return err
		}
	}
	started, allFiles, selected := t.Started, t.allFiles, t.selected
	queueOrder, completedAt := t.queueOrder, t.CompletedAt
	hadError := t.Error != ""
	t.selected = make(map[string]bool, len(selected))
	for path, enabled := range selected {
		t.selected[path] = enabled
	}
	if err := change(t); err != nil {
		t.Started, t.allFiles, t.selected = started, allFiles, selected
		t.queueOrder, t.CompletedAt = queueOrder, completedAt
		return err
	}
	if !sameSelectedTarget(t, allFiles, selected) {
		t.CompletedAt = 0
	}
	if err := e.saveLocked(); err != nil {
		t.Started, t.allFiles, t.selected = started, allFiles, selected
		t.queueOrder, t.CompletedAt = queueOrder, completedAt
		return err
	}
	if hadError && t.t != nil {
		e.watchWriteErrorsLocked(t)
	}
	t.Error = ""
	e.scheduleLocked(true)
	return nil
}

func sameSelectedTarget(t *Torrent, allFiles bool, selected map[string]bool) bool {
	if !t.Loaded {
		return allFiles == t.allFiles && maps.Equal(selected, t.selected)
	}
	for _, file := range t.Files {
		if (allFiles || selected[file.Path]) != (t.allFiles || t.selected[file.Path]) {
			return false
		}
	}
	return true
}

func (e *Engine) StartTorrent(hash string) error {
	return e.changeSelection(hash, func(t *Torrent) error {
		if t.Review {
			return errors.New("choose files before starting this torrent")
		}
		if !t.Started {
			t.queueOrder = e.allocateQueueOrderLocked()
		}
		t.resetStallState()
		t.PausedReason = ""
		t.setStarted(true)
		return nil
	})
}

// PrioritizeTorrent moves an unfinished transfer to the head of the queue,
// clears any stall cooldown or pause reason, starts it, and immediately
// reschedules active download slots.
func (e *Engine) PrioritizeTorrent(hash string) error {
	e.mut.Lock()
	defer e.mut.Unlock()
	t, err := e.getTorrentLocked(hash)
	if err != nil {
		return err
	}
	t.Update(t.t)
	t.updateDiagnostics(e.config)
	if t.metadataErr != nil {
		return t.metadataErr
	}
	if t.Review {
		return errors.New("choose files before prioritizing this torrent")
	}
	if t.Ready || t.SelectedReady {
		return errors.New("download is already complete")
	}
	if t.Loaded && t.t != nil {
		if err := validateInfo(t.t.Metainfo().InfoBytes); err != nil {
			return err
		}
		if err := e.mergeAliasesLocked(t); err != nil {
			return err
		}
	}

	type orderBackup struct {
		t          *Torrent
		queueOrder uint64
	}
	backups := make([]orderBackup, 0, len(e.ts))
	others := make([]*Torrent, 0, len(e.ts))
	for _, entry := range e.ts {
		backups = append(backups, orderBackup{t: entry, queueOrder: entry.queueOrder})
		if entry != t && entry.queueOrder != 0 {
			others = append(others, entry)
		}
	}
	prevNext := e.nextQueueOrder
	prevStarted, prevAllFiles := t.Started, t.allFiles
	prevPausedReason, prevErr := t.PausedReason, t.Error
	prevStall, prevCooldown := t.StallCount, t.cooldownUntil

	sort.Slice(others, func(i, j int) bool {
		if others[i].queueOrder == others[j].queueOrder {
			return others[i].InfoHash < others[j].InfoHash
		}
		return others[i].queueOrder < others[j].queueOrder
	})
	t.queueOrder = 1
	maxOrder := uint64(1)
	for idx, entry := range others {
		order := uint64(idx + 2)
		entry.queueOrder = order
		if order > maxOrder {
			maxOrder = order
		}
	}
	e.nextQueueOrder = maxOrder
	t.resetStallState()
	t.PausedReason = ""
	t.setStarted(true)

	if err := e.saveLocked(); err != nil {
		for _, b := range backups {
			b.t.queueOrder = b.queueOrder
		}
		e.nextQueueOrder = prevNext
		t.Started, t.allFiles = prevStarted, prevAllFiles
		t.PausedReason, t.Error = prevPausedReason, prevErr
		t.StallCount, t.cooldownUntil = prevStall, prevCooldown
		return err
	}
	if prevErr != "" && t.t != nil {
		e.watchWriteErrorsLocked(t)
	}
	t.Error = ""
	e.scheduleLocked(true)
	return nil
}

func (e *Engine) StopTorrent(hash string) error {
	return e.StopTorrentWithReason(hash, "manual")
}

func (e *Engine) StopTorrentWithReason(hash, reason string) error {
	return e.changeSelection(hash, func(t *Torrent) error {
		t.PausedReason = reason
		t.setStarted(false)
		return nil
	})
}

func (t *Torrent) setStarted(start bool) {
	t.Started = start
	// Resuming preserves a partial selection; an empty selection means all.
	if start && !t.allFiles && len(t.selected) == 0 {
		t.allFiles = true
	}
}

// SetAllStarted commits one selection checkpoint before changing any transfers.
func (e *Engine) SetAllStarted(start bool) error {
	return e.setAllStarted(start, false)
}

// SetUnfinishedStarted leaves completed torrents and their seeding state alone.
func (e *Engine) SetUnfinishedStarted(start bool) error {
	return e.setAllStarted(start, true)
}

func (e *Engine) setAllStarted(start, unfinishedOnly bool) error {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil || e.closed {
		return errors.New("engine is not configured")
	}
	if err := e.reconcileAliasesLocked(); err != nil {
		return err
	}
	type previousSelection struct {
		t                 *Torrent
		started, allFiles bool
		queueOrder        uint64
		completedAt       int64
	}
	previous := make([]previousSelection, 0, len(e.ts))
	entries := make([]*Torrent, 0, len(e.ts))
	for _, t := range e.ts {
		if unfinishedOnly {
			t.Update(t.t)
			t.updateDiagnostics(e.config)
			if !t.Review && t.Error == "" && (t.Ready || t.SelectedReady) {
				continue
			}
		}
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
	for _, t := range entries {
		if start && t.Review {
			continue
		}
		if start && t.metadataErr != nil {
			return t.metadataErr
		}
		if start && t.t != nil && t.t.Info() != nil {
			if _, err := entryMetadataSpec(t); err != nil {
				return err
			}
		}
		previous = append(previous, previousSelection{
			t: t, started: t.Started, allFiles: t.allFiles,
			queueOrder: t.queueOrder, completedAt: t.CompletedAt,
		})
	}
	changed := false
	for _, p := range previous {
		if start && !p.t.Started {
			p.t.queueOrder = e.allocateQueueOrderLocked()
		}
		p.t.setStarted(start)
		if p.allFiles != p.t.allFiles {
			p.t.CompletedAt = 0
		}
		canClearErr := p.t.ext != nil || (p.t.t != nil && p.t.t.Info() != nil)
		changed = changed || p.started != p.t.Started || p.allFiles != p.t.allFiles ||
			(start && p.t.Error != "" && canClearErr)
	}
	if !changed {
		return nil
	}
	if err := e.saveLocked(); err != nil {
		for _, p := range previous {
			p.t.Started, p.t.allFiles = p.started, p.allFiles
			p.t.queueOrder, p.t.CompletedAt = p.queueOrder, p.completedAt
		}
		return err
	}
	for _, p := range previous {
		// A successful metadata checkpoint can recover a previous save error,
		// but pausing must never erase an invalid-metadata error.
		if start && (p.t.ext != nil || (p.t.t != nil && p.t.t.Info() != nil)) {
			if p.t.Error != "" && p.t.t != nil {
				e.watchWriteErrorsLocked(p.t)
			}
			p.t.Error = ""
		}
	}
	e.scheduleLocked(true)
	return nil
}

func (e *Engine) DeleteTorrent(hash string) error {
	e.mut.Lock()
	t, err := e.getTorrentLocked(hash)
	if err != nil {
		e.mut.Unlock()
		return err
	}
	prevIncomplete, changedIncomplete := e.reconcileRemovedTorrentFilesLocked(t)
	delete(e.ts, t.InfoHash)
	if err := e.saveLocked(); err != nil {
		e.ts[t.InfoHash] = t
		if changedIncomplete {
			e.incomplete = prevIncomplete
		}
		e.mut.Unlock()
		return err
	}
	var done <-chan struct{}
	if t.ext != nil {
		done = t.ext.stop()
	} else {
		t.t.Drop()
	}
	e.scheduleLocked(false)
	e.mut.Unlock()
	if done != nil {
		<-done
	}
	return nil
}

// PurgeTorrent removes a torrent without recording its partial files as kept
// leftovers, returning its unshared relative file paths for surgical disk cleanup.
func (e *Engine) PurgeTorrent(hash string) ([]string, error) {
	e.mut.Lock()
	t, err := e.getTorrentLocked(hash)
	if err != nil {
		e.mut.Unlock()
		return nil, err
	}
	var purgePaths []string
	var prevIncomplete map[string]bool
	changedIncomplete := false
	addPurgeRel := func(rel string) {
		if !validStateRelativePath(rel) || e.pathUsedByOtherTorrentLocked(t.InfoHash, rel) {
			return
		}
		purgePaths = append(purgePaths, rel)
		if e.incomplete[rel] {
			if !changedIncomplete {
				prevIncomplete = make(map[string]bool, len(e.incomplete))
				for k, v := range e.incomplete {
					prevIncomplete[k] = v
				}
				changedIncomplete = true
			}
			delete(e.incomplete, rel)
		}
	}
	if t.ext != nil {
		if snap := t.ext.snapshot(); snap.loaded && snap.path != "" {
			addPurgeRel(snap.path)
		}
	} else if t.t != nil && t.t.Info() != nil {
		for _, file := range t.t.Files() {
			addPurgeRel(file.Path())
		}
	}
	delete(e.ts, t.InfoHash)
	if err := e.saveLocked(); err != nil {
		e.ts[t.InfoHash] = t
		if changedIncomplete {
			e.incomplete = prevIncomplete
		}
		e.mut.Unlock()
		return nil, err
	}
	var done <-chan struct{}
	if t.ext != nil {
		done = t.ext.stop()
	} else {
		t.t.Drop()
	}
	e.scheduleLocked(false)
	e.mut.Unlock()
	if done != nil {
		<-done
	}
	return purgePaths, nil
}

// DeleteTorrentsUsing removes loaded torrents whose files overlap path.
// Pending magnets have not opened storage and do not block unrelated paths.
func (e *Engine) DeleteTorrentsUsing(path string) (bool, error) {
	return e.deleteTorrentsUsing(path, false)
}

func (e *Engine) ReleaseCompletedFiles(path string) (bool, error) {
	return e.deleteTorrentsUsing(path, true)
}

func (e *Engine) deleteTorrentsUsing(path string, completedOnly bool) (bool, error) {
	e.mut.Lock()
	if e.client == nil {
		e.mut.Unlock()
		return false, nil
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(e.config.DownloadDirectory, path)
	}
	path = filepath.Clean(path)
	internalDir := filepath.Join(e.config.DownloadDirectory, ".cloud-torrent")
	if containsPath(path, e.config.DownloadDirectory) || containsPath(path, e.cacheDir) || containsPath(e.cacheDir, path) || containsPath(path, internalDir) || containsPath(internalDir, path) {
		e.mut.Unlock()
		return true, nil
	}
	overlaps := func(t *Torrent) bool {
		if t.ext != nil {
			snap := t.ext.snapshot()
			return snap.loaded && snap.path != "" && containsPath(path, filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(snap.path)))
		}
		if t.t == nil || t.t.Info() == nil {
			return false
		}
		for _, file := range t.t.Files() {
			if containsPath(path, filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(file.Path()))) {
				return true
			}
		}
		return false
	}
	var removed []*Torrent
	if completedOnly {
		for _, t := range e.ts {
			if overlaps(t) {
				t.Update(t.t)
				t.updateDiagnostics(e.config)
				if t.Review || t.Error != "" || !(t.Ready || t.SelectedReady) {
					e.mut.Unlock()
					return true, nil
				}
			}
		}
	}
	for _, t := range e.ts {
		if overlaps(t) {
			removed = append(removed, t)
			delete(e.ts, t.InfoHash)
		}
	}
	prevIncomplete, changedIncomplete := e.clearIncompletePathLocked(path)
	if len(removed) == 0 && !changedIncomplete {
		e.mut.Unlock()
		return false, nil
	}
	if err := e.saveLocked(); err != nil {
		for _, t := range removed {
			e.ts[t.InfoHash] = t
		}
		if changedIncomplete {
			e.incomplete = prevIncomplete
		}
		e.mut.Unlock()
		return false, err
	}
	var dones []<-chan struct{}
	for _, t := range removed {
		if t.ext != nil {
			if done := t.ext.stop(); done != nil {
				dones = append(dones, done)
			}
		} else {
			t.t.Drop()
		}
	}
	e.scheduleLocked(false)
	e.mut.Unlock()
	for _, done := range dones {
		<-done
	}
	return false, nil
}

func (e *Engine) StartFile(hash, path string) error {
	return e.setFile(hash, path, true)
}

func (e *Engine) StopFile(hash, path string) error {
	return e.setFile(hash, path, false)
}

func (e *Engine) setFile(hash, path string, start bool) error {
	return e.changeSelection(hash, func(t *Torrent) error {
		if t.Review {
			return errors.New("confirm the file selection before starting files")
		}
		var found bool
		for _, f := range t.Files {
			if f.Path == path {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("missing file %s", path)
		}
		if t.allFiles && (t.Started || !start) {
			for _, f := range t.Files {
				t.selected[f.Path] = true
			}
		}
		t.allFiles = false
		if start {
			t.selected[path] = true
			if !t.Started {
				t.queueOrder = e.allocateQueueOrderLocked()
			}
			t.Started = true
		} else {
			delete(t.selected, path)
			if len(t.selected) == 0 {
				t.Started = false
			}
		}
		return nil
	})
}

// FileBusy protects files owned by any loaded torrent, including paused ones.
// Directories containing those files are protected too. Pending magnets protect
// the download root itself without blocking unrelated child files or folders.
// Dropping a torrent releases its files. Paths may be absolute or relative.
func (e *Engine) FileBusy(path string) bool {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(e.config.DownloadDirectory, path)
	}
	path = filepath.Clean(path)
	internalDir := filepath.Join(e.config.DownloadDirectory, ".cloud-torrent")
	if containsPath(path, e.cacheDir) || containsPath(e.cacheDir, path) || containsPath(path, internalDir) || containsPath(internalDir, path) {
		return true
	}
	if len(e.ts) > 0 && containsPath(path, e.config.DownloadDirectory) {
		return true
	}
	for _, t := range e.ts {
		if t.ext != nil {
			snap := t.ext.snapshot()
			if snap.loaded && snap.path != "" && containsPath(path, filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(snap.path))) {
				return true
			}
			continue
		}
		if t.t == nil || t.t.Info() == nil {
			continue
		}
		for _, f := range t.t.Files() {
			if containsPath(path, filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(f.Path()))) {
				return true
			}
		}
	}
	return false
}

func containsPath(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func metainfoBytes(t *torrent.Torrent) ([]byte, error) {
	if t.Info() == nil {
		return nil, nil
	}
	var buf bytes.Buffer
	mi := t.Metainfo()
	err := mi.Write(&buf)
	return buf.Bytes(), err
}
