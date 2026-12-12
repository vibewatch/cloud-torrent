package engine

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jpillora/cloud-torrent/internal/ed2k"
	"github.com/jpillora/cloud-torrent/internal/netpolicy"
)

const (
	ProtocolBitTorrent = "bittorrent"
	ProtocolHTTP       = "http"
	ProtocolED2K       = "ed2k"
)

type savedTransfer struct {
	InfoHash      string          `json:"infoHash"`
	Protocol      string          `json:"protocol"`
	URI           string          `json:"uri"`
	FinalURL      string          `json:"finalUrl,omitempty"`
	Path          string          `json:"path"`
	Name          string          `json:"name"`
	Size          int64           `json:"size"`
	Downloaded    int64           `json:"downloaded,omitempty"`
	Verified      bool            `json:"verified,omitempty"`
	Loaded        bool            `json:"loaded"`
	ETag          string          `json:"etag,omitempty"`
	AcceptRanges  bool            `json:"acceptRanges,omitempty"`
	CompletedSegs []int           `json:"completedSegs,omitempty"`
	PartialBlocks map[int]uint64  `json:"partialBlocks,omitempty"`
	PartHashes    []string        `json:"partHashes,omitempty"`
	Sources       []string        `json:"sources,omitempty"`
	WebSeeds      []string        `json:"webSeeds,omitempty"`
	Started       bool            `json:"started"`
	Review        bool            `json:"review,omitempty"`
	AllFiles      bool            `json:"allFiles"`
	Files         map[string]bool `json:"files,omitempty"`
	QueueOrder    uint64          `json:"queueOrder,omitempty"`
	CompletedAt   int64           `json:"completedAt,omitempty"`
	Uploaded      int64           `json:"uploaded,omitempty"`
}

// externalTransfer holds runtime progress and worker coordination for non-BitTorrent
// protocols ("http" and "ed2k"). Lock order: Engine.mut -> externalTransfer.mu (never reverse).
type externalTransfer struct {
	mu            sync.Mutex
	protocol      string
	uri           string
	finalURL      string
	path          string
	name          string
	size          int64
	downloaded    int64
	sessionDown   int64
	sessionUp     int64
	verified      bool
	loaded        bool
	sizeKnown     bool
	etag          string
	acceptRanges  bool
	probedAt      time.Time
	completedSegs map[int]bool
	partialBlocks map[int]uint64
	ed2kHash      [16]byte
	partHashes    [][16]byte
	sources       []string
	webSeeds      []string
	activePeers   int
	totalPeers    int

	runCancel context.CancelFunc
	runDone   chan struct{}
	runProbe  bool
}

type externalSnapshot struct {
	protocol      string
	path          string
	name          string
	size          int64
	downloaded    int64
	sessionDown   int64
	sessionUp     int64
	verified      bool
	loaded        bool
	sizeKnown     bool
	acceptRanges  bool
	completedSegs int
	activePeers   int
	totalPeers    int
}

func (ext *externalTransfer) snapshot() externalSnapshot {
	ext.mu.Lock()
	defer ext.mu.Unlock()
	return externalSnapshot{
		protocol:      ext.protocol,
		path:          ext.path,
		name:          ext.name,
		size:          ext.size,
		downloaded:    ext.downloaded,
		sessionDown:   ext.sessionDown,
		sessionUp:     ext.sessionUp,
		verified:      ext.verified,
		loaded:        ext.loaded,
		sizeKnown:     ext.sizeKnown,
		acceptRanges:  ext.acceptRanges,
		completedSegs: len(ext.completedSegs),
		activePeers:   ext.activePeers,
		totalPeers:    ext.totalPeers,
	}
}

func (ext *externalTransfer) isLoaded() bool {
	ext.mu.Lock()
	defer ext.mu.Unlock()
	return ext.loaded
}

func (ext *externalTransfer) isVerified() bool {
	ext.mu.Lock()
	defer ext.mu.Unlock()
	return ext.verified
}

func (ext *externalTransfer) relPath() string {
	ext.mu.Lock()
	defer ext.mu.Unlock()
	return ext.path
}

func (ext *externalTransfer) sessionUploaded() int64 {
	ext.mu.Lock()
	defer ext.mu.Unlock()
	return ext.sessionUp
}

func (ext *externalTransfer) stop() <-chan struct{} {
	ext.mu.Lock()
	cancel := ext.runCancel
	done := ext.runDone
	ext.runCancel = nil
	ext.runDone = nil
	ext.runProbe = false
	ext.activePeers = 0
	ext.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return done
}

// SetNetworkDialer overrides the outbound TCP/UDP dialer used by HTTP and eD2K
// transfers (defaults to netpolicy.DialContext, which blocks private/reserved IPs).
func (e *Engine) SetNetworkDialer(dial func(ctx context.Context, network, address string) (net.Conn, error)) {
	e.netMu.Lock()
	defer e.netMu.Unlock()
	e.customDial = dial
	e.extHTTP = nil
}

func (e *Engine) dialContext() ed2k.DialFunc {
	e.netMu.Lock()
	custom := e.customDial
	e.netMu.Unlock()
	if custom != nil {
		return custom
	}
	return netpolicy.DialContext
}

func (e *Engine) externalHTTPClient() *http.Client {
	e.netMu.Lock()
	defer e.netMu.Unlock()
	if e.extHTTP != nil {
		return e.extHTTP
	}
	dial := e.customDial
	if dial == nil {
		dial = netpolicy.DialContext
	}
	transport := &http.Transport{
		DialContext:           dial,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 25 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
	}
	e.extHTTP = &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if (req.URL.Scheme != "http" && req.URL.Scheme != "https") || req.URL.Host == "" || req.URL.User != nil {
				return errors.New("redirected to unsupported or credentialed URL")
			}
			return nil
		},
	}
	return e.extHTTP
}

// lockIfActive acquires e.mut from a background external worker unless engineCancel
// has closed, preventing deadlocks when closeClientLocked waits for workers to exit.
func (e *Engine) lockIfActive(engineCancel chan struct{}) bool {
	for {
		select {
		case <-engineCancel:
			return false
		default:
		}
		if e.mut.TryLock() {
			if e.closed || e.cancel != engineCancel {
				e.mut.Unlock()
				return false
			}
			return true
		}
		select {
		case <-engineCancel:
			return false
		case <-time.After(time.Millisecond):
		}
	}
}

func (t *Torrent) isExternal() bool {
	return t != nil && t.ext != nil
}

func (t *Torrent) updateFromExternal() {
	snap := t.ext.snapshot()
	t.Protocol = snap.protocol
	t.Name = snap.name
	t.Loaded = snap.loaded
	t.metadataReady = snap.loaded
	t.sizeUnknown = snap.protocol == ProtocolHTTP && !snap.sizeKnown && !snap.verified
	t.Size = snap.size
	t.Downloaded = snap.downloaded
	t.verified = snap.loaded && snap.verified
	t.ActivePeers = snap.activePeers
	t.TotalPeers = snap.totalPeers
	t.Uploaded = addUploaded(t.uploadedBase, snap.sessionUp)
	t.sampleRates(time.Now(), snap.sessionDown, snap.sessionUp)

	if !t.Loaded || snap.path == "" {
		t.RootPath = ""
		t.FileCount = 0
		t.Files = nil
		return
	}
	t.RootPath = topPathSegment(snap.path)
	t.FileCount = 1
	chunks := 1
	completed := 0
	if snap.protocol == ProtocolED2K && snap.size > 0 {
		chunks = ed2k.DataPartCount(snap.size)
		if snap.verified {
			completed = chunks
		} else {
			completed = min(snap.completedSegs, chunks)
		}
	} else if snap.protocol == ProtocolHTTP && snap.acceptRanges && snap.size > httpSegmentSize {
		chunks = int((snap.size + httpSegmentSize - 1) / httpSegmentSize)
		if snap.verified {
			completed = chunks
		} else {
			completed = min(snap.completedSegs, chunks)
		}
	} else if snap.verified {
		completed = 1
	}
	selected := t.allFiles || t.selected[snap.path]
	pct := float32(0)
	if !t.sizeUnknown {
		pct = percent(snap.downloaded, snap.size)
	}
	file := &File{
		Path:       snap.path,
		Size:       snap.size,
		Chunks:     chunks,
		Completed:  completed,
		Downloaded: snap.downloaded,
		Selected:   selected,
		Started:    t.Started && selected,
		Percent:    pct,
		Ready:      t.verified,
	}
	if len(t.Files) != 1 {
		t.Files = []*File{file}
	} else {
		*t.Files[0] = *file
	}
	t.Percent = pct
}

func (e *Engine) applyExternalLocked(t *Torrent) {
	t.updateFromExternal()
	snap := t.ext.snapshot()
	selected := t.allFiles || (snap.path != "" && t.selected[snap.path])
	wantDownload := t.Active && t.Started && !t.Review && t.Error == "" && !t.verified && ( !snap.loaded || selected )
	wantProbe := !wantDownload && t.Review && !snap.loaded && t.Error == "" && snap.protocol == ProtocolHTTP

	if !wantDownload && !wantProbe {
		_ = t.ext.stop()
		t.DownloadRate = 0
		t.updateDiagnostics(e.config)
		return
	}

	t.ext.mu.Lock()
	alreadyRunning := t.ext.runDone != nil && t.ext.runProbe == wantProbe
	t.ext.mu.Unlock()
	if alreadyRunning {
		t.updateDiagnostics(e.config)
		return
	}

	prevDone := t.ext.stop()
	runCtx, runCancel := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	t.ext.mu.Lock()
	t.ext.runCancel = runCancel
	t.ext.runDone = runDone
	t.ext.runProbe = wantProbe
	t.ext.mu.Unlock()

	engineCancel := e.cancel
	downloadDir := e.config.DownloadDirectory
	limiter := e.downloadLimiter
	incomingPort := uint16(e.ed2kPort)

	e.workers.Add(1)
	go func() {
		defer e.workers.Done()
		defer close(runDone)
		if prevDone != nil {
			select {
			case <-prevDone:
			case <-runCtx.Done():
				return
			}
		}
		// Tie worker lifetime to engineCancel as well.
		stopTie := make(chan struct{})
		go func() {
			select {
			case <-engineCancel:
				runCancel()
			case <-runCtx.Done():
			case <-stopTie:
			}
		}()
		defer close(stopTie)

		var runErr error
		switch t.ext.protocol {
		case ProtocolHTTP:
			runErr = e.runHTTPTransfer(runCtx, t, downloadDir, limiter, wantProbe, engineCancel)
		case ProtocolED2K:
			runErr = e.runED2KTransfer(runCtx, t, downloadDir, limiter, incomingPort, engineCancel)
		default:
			runErr = fmt.Errorf("unsupported transfer protocol %q", t.ext.protocol)
		}

		if runCtx.Err() != nil {
			return
		}

		if !e.lockIfActive(engineCancel) {
			return
		}
		defer e.mut.Unlock()
		if e.ts[t.InfoHash] != t {
			return
		}
		t.ext.mu.Lock()
		if t.ext.runDone == runDone {
			t.ext.runCancel = nil
			t.ext.runDone = nil
			t.ext.activePeers = 0
		}
		t.ext.mu.Unlock()

		t.updateFromExternal()
		if runErr != nil {
			t.Started = false
			t.CompletedAt = 0
			t.Error = runErr.Error()
		} else if t.verified && t.CompletedAt == 0 {
			t.CompletedAt = time.Now().Unix()
		}
		e.scheduleLocked(false)
		_ = e.saveLocked()
	}()
	t.updateDiagnostics(e.config)
}

func (e *Engine) saveCheckpointIfActive(t *Torrent, engineCancel chan struct{}) {
	if !e.lockIfActive(engineCancel) {
		return
	}
	defer e.mut.Unlock()
	if e.ts[t.InfoHash] != t {
		return
	}
	_ = e.saveLocked()
}

func sanitizeTransferFilename(raw, fallback string) string {
	raw = strings.TrimSpace(raw)
	if idx := strings.LastIndexAny(raw, "/\\"); idx >= 0 {
		raw = raw[idx+1:]
	}
	var b strings.Builder
	for _, r := range raw {
		if unicode.IsControl(r) || r == '/' || r == '\\' || r == ':' || r == 0 {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.Trim(b.String(), " .")
	clean = truncateUTF8WithExt(clean, 230)
	if clean == "" || clean == "." || clean == ".." || strings.EqualFold(clean, ".cloud-torrent") || !validStateRelativePath(clean) {
		return fallback
	}
	return clean
}

func truncateUTF8WithExt(name string, maxBytes int) string {
	if len(name) <= maxBytes {
		return name
	}
	ext := path.Ext(name)
	if len(ext) > 16 {
		ext = ""
	}
	stem := strings.TrimSuffix(name, ext)
	budget := maxBytes - len(ext)
	if budget < 1 {
		budget = maxBytes
		ext = ""
	}
	cut := 0
	for cut < len(stem) {
		_, size := utf8.DecodeRuneInString(stem[cut:])
		if cut+size > budget {
			break
		}
		cut += size
	}
	return strings.TrimSpace(stem[:cut]) + ext
}

func (e *Engine) uniqueTransferPathLocked(preferredName, ownHash string) string {
	baseName := sanitizeTransferFilename(preferredName, "download-"+ownHash[:8])
	ext := path.Ext(baseName)
	stem := strings.TrimSuffix(baseName, ext)
	if stem == "" {
		stem = "download-" + ownHash[:8]
	}
	candidate := baseName
	for n := 2; n < 1000; n++ {
		conflict := e.pathUsedByOtherTorrentLocked(ownHash, candidate)
		if !conflict && e.config.DownloadDirectory != "" {
			full := filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(candidate))
			if _, err := os.Lstat(full); err == nil {
				conflict = true
			}
		}
		if !conflict {
			return candidate
		}
		candidate = fmt.Sprintf("%s (%d)%s", stem, n, ext)
	}
	return fmt.Sprintf("%s-%s%s", stem, ownHash[:8], ext)
}

func validateSavedTransfers(records []savedTransfer, seenShort map[string]bool) error {
	for _, rec := range records {
		if rec.Uploaded < 0 || rec.CompletedAt < 0 || rec.Size < 0 || rec.Downloaded < 0 {
			return errors.New("negative counter in saved transfer state")
		}
		if rec.Review && rec.Started {
			return errors.New("review transfer cannot be started in state")
		}
		id, err := normalizeInfoHash(rec.InfoHash)
		if err != nil {
			return err
		}
		if seenShort[id[:40]] {
			return errors.New("duplicate or colliding transfer identity in state")
		}
		seenShort[id[:40]] = true
		switch rec.Protocol {
		case ProtocolHTTP:
			u, err := url.Parse(rec.URI)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
				return fmt.Errorf("invalid saved HTTP transfer URI for %s", rec.InfoHash)
			}
			if rec.Size > MaxHTTPFileSize {
				return fmt.Errorf("saved HTTP transfer size exceeds maximum limit for %s", rec.InfoHash)
			}
		case ProtocolED2K:
			link, err := ed2k.ParseLink(rec.URI)
			if err != nil || link.Kind != ed2k.KindFile {
				return fmt.Errorf("invalid saved eD2K transfer URI for %s", rec.InfoHash)
			}
		default:
			return fmt.Errorf("unsupported saved transfer protocol %q", rec.Protocol)
		}
		if rec.Path != "" && !validStateRelativePath(rec.Path) {
			return fmt.Errorf("invalid saved transfer path %q", rec.Path)
		}
	}
	return nil
}

func (e *Engine) transferRecordsLocked() []savedTransfer {
	var out []savedTransfer
	for _, t := range e.ts {
		if t.ext == nil {
			continue
		}
		t.ext.mu.Lock()
		var segs []int
		for s := range t.ext.completedSegs {
			segs = append(segs, s)
		}
		sort.Ints(segs)
		var partialBlocks map[int]uint64
		if len(t.ext.partialBlocks) > 0 && !t.ext.verified {
			partialBlocks = make(map[int]uint64, len(t.ext.partialBlocks))
			for idx, mask := range t.ext.partialBlocks {
				if idx >= 0 && mask != 0 && !t.ext.completedSegs[idx] {
					partialBlocks[idx] = mask
				}
			}
			if len(partialBlocks) == 0 {
				partialBlocks = nil
			}
		}
		var partHashes []string
		for _, ph := range t.ext.partHashes {
			partHashes = append(partHashes, fmt.Sprintf("%x", ph[:]))
		}
		rec := savedTransfer{
			InfoHash:      t.InfoHash,
			Protocol:      t.ext.protocol,
			URI:           t.ext.uri,
			FinalURL:      t.ext.finalURL,
			Path:          t.ext.path,
			Name:          t.ext.name,
			Size:          t.ext.size,
			Downloaded:    t.ext.downloaded,
			Verified:      t.ext.verified,
			Loaded:        t.ext.loaded,
			ETag:          t.ext.etag,
			AcceptRanges:  t.ext.acceptRanges,
			CompletedSegs: segs,
			PartialBlocks: partialBlocks,
			PartHashes:    partHashes,
			Sources:       append([]string(nil), t.ext.sources...),
			WebSeeds:      append([]string(nil), t.ext.webSeeds...),
			Started:       t.Started,
			Review:        t.Review,
			AllFiles:      t.allFiles,
			Files:         t.selected,
			QueueOrder:    t.queueOrder,
			CompletedAt:   t.CompletedAt,
			Uploaded:      addUploaded(t.uploadedBase, t.ext.sessionUp),
		}
		t.ext.mu.Unlock()
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].InfoHash < out[j].InfoHash })
	return out
}

func (e *Engine) restoreTransferLocked(rec savedTransfer) (*Torrent, error) {
	ext := &externalTransfer{
		protocol:      rec.Protocol,
		uri:           rec.URI,
		finalURL:      rec.FinalURL,
		path:          rec.Path,
		name:          rec.Name,
		size:          rec.Size,
		downloaded:    rec.Downloaded,
		verified:      rec.Verified,
		loaded:        rec.Loaded,
		sizeKnown:     rec.Protocol == ProtocolED2K || rec.Verified || rec.AcceptRanges || (rec.Size > 0 && rec.Size > rec.Downloaded),
		etag:          rec.ETag,
		acceptRanges:  rec.AcceptRanges,
		completedSegs: make(map[int]bool, len(rec.CompletedSegs)),
		partialBlocks: make(map[int]uint64, len(rec.PartialBlocks)),
		sources:       append([]string(nil), rec.Sources...),
		webSeeds:      append([]string(nil), rec.WebSeeds...),
	}
	for _, s := range rec.CompletedSegs {
		if s >= 0 {
			ext.completedSegs[s] = true
		}
	}
	for idx, mask := range rec.PartialBlocks {
		if idx >= 0 && mask != 0 && !ext.completedSegs[idx] {
			ext.partialBlocks[idx] = mask
		}
	}
	if rec.Protocol == ProtocolED2K {
		link, err := ed2k.ParseLink(rec.URI)
		if err != nil || link.Kind != ed2k.KindFile {
			return nil, errors.New("invalid persisted ed2k link")
		}
		ext.ed2kHash = link.Hash
		ext.size = link.Size
		ext.loaded = true
		if ext.name == "" {
			ext.name = link.Name
		}
		if ext.path == "" {
			ext.path = sanitizeTransferFilename(link.Name, "ed2k-"+rec.InfoHash[:8])
		}
		ext.sources = mergeUniqueStrings(ext.sources, link.Sources)
		ext.webSeeds = mergeUniqueStrings(ext.webSeeds, link.WebSeeds)
		if ext.size < ed2k.PartSize {
			ext.partHashes = [][16]byte{link.Hash}
		} else if len(rec.PartHashes) > 0 {
			parsed := make([][16]byte, 0, len(rec.PartHashes))
			ok := true
			for _, hexStr := range rec.PartHashes {
				b, hErr := hex.DecodeString(strings.TrimSpace(hexStr))
				if hErr != nil || len(b) != 16 {
					ok = false
					break
				}
				var ph [16]byte
				copy(ph[:], b)
				parsed = append(parsed, ph)
			}
			if ok {
				if verified, vErr := ed2k.VerifyHashSet(ext.size, ext.ed2kHash, parsed); vErr == nil {
					ext.partHashes = verified
				}
			}
		} else if len(link.PartHashes) > 0 {
			ext.partHashes = link.PartHashes
		}
		ext.totalPeers = len(ext.sources) + len(ext.webSeeds)
	} else {
		ext.totalPeers = 1
	}
	// Verify backing file on disk; if missing, truncated, or altered while offline, reset invalid progress.
	if ext.path != "" && e.config.DownloadDirectory != "" {
		full := filepath.Join(e.config.DownloadDirectory, filepath.FromSlash(ext.path))
		info, err := os.Stat(full)
		if err != nil || !info.Mode().IsRegular() {
			ext.verified = false
			ext.downloaded = 0
			clear(ext.completedSegs)
			clear(ext.partialBlocks)
		} else if (ext.verified || len(ext.completedSegs) > 0 || len(ext.partialBlocks) > 0) && ext.size > 0 && info.Size() != ext.size {
			ext.verified = false
			ext.downloaded = 0
			clear(ext.completedSegs)
			clear(ext.partialBlocks)
		} else if !ext.verified && len(ext.completedSegs) == 0 && len(ext.partialBlocks) == 0 && ext.downloaded > info.Size() {
			ext.downloaded = info.Size()
		}
	}

	selected := rec.Files
	if selected == nil {
		selected = make(map[string]bool)
	}
	entry := &Torrent{
		InfoHash:      rec.InfoHash,
		Protocol:      rec.Protocol,
		Started:       rec.Started && !rec.Review,
		Review:        rec.Review,
		CompletedAt:   rec.CompletedAt,
		queueOrder:    rec.QueueOrder,
		allFiles:      rec.AllFiles,
		selected:      selected,
		uploadedBase:  rec.Uploaded,
		metadataReady: ext.loaded,
		ext:           ext,
	}
	if !ext.verified {
		entry.CompletedAt = 0
	}
	entry.updateFromExternal()
	return entry, nil
}

// ED2KServers returns the currently configured + bootstrap eD2K servers.
func (e *Engine) ED2KServers() []ed2k.ServerEntry {
	e.mut.Lock()
	defer e.mut.Unlock()
	if len(e.ed2kServers) == 0 {
		return append([]ed2k.ServerEntry(nil), ed2k.DefaultBootstrapServers...)
	}
	return append([]ed2k.ServerEntry(nil), e.ed2kServers...)
}

func (e *Engine) loadED2KServersLocked(cacheDir string) {
	e.ed2kServers = append([]ed2k.ServerEntry(nil), ed2k.DefaultBootstrapServers...)
	data, err := readStateFile(filepath.Join(cacheDir, "ed2k-servers.json"))
	if err != nil {
		return
	}
	var saved []ed2k.ServerEntry
	if json.Unmarshal(data, &saved) != nil || len(saved) == 0 {
		return
	}
	e.mergeED2KServersLocked(saved)
}

func (e *Engine) mergeED2KServersLocked(entries []ed2k.ServerEntry) {
	seen := make(map[string]int, len(e.ed2kServers))
	for i, s := range e.ed2kServers {
		seen[s.Addr] = i
	}
	var freshPlain, freshObfuscated []ed2k.ServerEntry
	for _, entry := range entries {
		if entry.Addr == "" {
			continue
		}
		if idx, ok := seen[entry.Addr]; ok {
			if entry.Name != "" {
				e.ed2kServers[idx].Name = entry.Name
			}
			if entry.Description != "" {
				e.ed2kServers[idx].Description = entry.Description
			}
			if entry.TCPFlags != 0 {
				e.ed2kServers[idx].TCPFlags = entry.TCPFlags
			}
			if entry.LastGood > e.ed2kServers[idx].LastGood {
				e.ed2kServers[idx].LastGood = entry.LastGood
			}
			if entry.LastTried > e.ed2kServers[idx].LastTried {
				e.ed2kServers[idx].LastTried = entry.LastTried
			}
			if entry.RTTMs > 0 && (e.ed2kServers[idx].RTTMs == 0 || entry.RTTMs < e.ed2kServers[idx].RTTMs) {
				e.ed2kServers[idx].RTTMs = entry.RTTMs
			}
			if entry.SuccessCount > e.ed2kServers[idx].SuccessCount {
				e.ed2kServers[idx].SuccessCount = entry.SuccessCount
			}
			if entry.FailCount > e.ed2kServers[idx].FailCount && e.ed2kServers[idx].SuccessCount == 0 {
				e.ed2kServers[idx].FailCount = entry.FailCount
			}
			continue
		}
		seen[entry.Addr] = -1
		// Servers advertising TCP flag 0x1000 require RC4 obfuscation on their TCP port;
		// keep them after plain-TCP compatible servers.
		if entry.TCPFlags&0x1000 != 0 {
			freshObfuscated = append(freshObfuscated, entry)
		} else {
			freshPlain = append(freshPlain, entry)
		}
	}
	if len(freshPlain) > 0 {
		if len(entries) == 1 {
			e.ed2kServers = append(freshPlain, e.ed2kServers...)
		} else {
			e.ed2kServers = append(e.ed2kServers, freshPlain...)
		}
	}
	if len(freshObfuscated) > 0 {
		e.ed2kServers = append(e.ed2kServers, freshObfuscated...)
	}
	if len(e.ed2kServers) > 512 {
		e.ed2kServers = e.ed2kServers[:512]
	}
	e.sortED2KServersLocked()
}

func openSafeTransferFile(fullPath string, flags int) (*os.File, error) {
	if info, err := os.Lstat(fullPath); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("refusing to write non-regular file or symlink")
	}
	f, err := os.OpenFile(fullPath, flags, 0640)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("refusing to write non-regular file or symlink")
	}
	return f, nil
}

func (e *Engine) saveED2KServersLocked() error {
	if e.cacheDir == "" {
		return nil
	}
	data, err := json.Marshal(e.ed2kServers)
	if err != nil {
		return err
	}
	return writeStateFile(e.cacheDir, "ed2k-servers.json", append(data, '\n'), true)
}

// externalStreamReader implements a responsive ReadSeekCloser over an active
// HTTP or eD2K file on disk so users can preview progressive downloads.
type externalStreamReader struct {
	ctx      context.Context
	e        *Engine
	t        *Torrent
	fullPath string
	file     *os.File
	pos      int64
	size     int64
}

func (e *Engine) externalStreamErr(t *Torrent) error {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.closed || e.client == nil || e.ts[t.InfoHash] != t {
		return ErrStreamUnavailable
	}
	if t.Error != "" {
		return errors.New(t.Error)
	}
	if !t.Started || t.Review {
		return ErrStreamUnavailable
	}
	return nil
}

func (ext *externalTransfer) hasFixedSize() bool {
	ext.mu.Lock()
	defer ext.mu.Unlock()
	return ext.protocol == ProtocolED2K || ext.acceptRanges || ext.sizeKnown || ext.verified
}

func (r *externalStreamReader) ensureFile() error {
	if r.file != nil {
		return nil
	}
	linfo, err := os.Lstat(r.fullPath)
	if err != nil {
		return err
	}
	if !linfo.Mode().IsRegular() {
		return errors.New("refusing to stream non-regular file")
	}
	f, err := os.Open(r.fullPath)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(linfo, info) {
		_ = f.Close()
		return errors.New("refusing to stream non-regular file")
	}
	r.file = f
	return nil
}

func (r *externalStreamReader) Read(p []byte) (int, error) {
	for {
		snap := r.t.ext.snapshot()
		if snap.size > r.size {
			r.size = snap.size
		}
		if snap.verified {
			if snap.size > 0 {
				r.size = snap.size
			}
			if err := r.ensureFile(); err != nil {
				return 0, err
			}
			n, err := r.file.ReadAt(p, r.pos)
			r.pos += int64(n)
			return n, err
		}
		// Check how many contiguous bytes are ready at r.pos
		contig := r.t.ext.contiguousEndFrom(r.pos)
		if contig > r.pos {
			if err := r.ensureFile(); err == nil {
				toRead := min(int64(len(p)), contig-r.pos)
				n, rErr := r.file.ReadAt(p[:toRead], r.pos)
				r.pos += int64(n)
				if rErr == io.EOF && (r.size == 0 || r.pos < r.size || !r.t.ext.hasFixedSize()) {
					rErr = nil
				}
				return n, rErr
			} else if !errors.Is(err, os.ErrNotExist) {
				return 0, err
			}
		}
		if r.size > 0 && r.pos >= r.size && r.t.ext.hasFixedSize() {
			return 0, io.EOF
		}
		if err := r.e.externalStreamErr(r.t); err != nil {
			return 0, err
		}
		select {
		case <-r.ctx.Done():
			return 0, r.ctx.Err()
		case <-time.After(120 * time.Millisecond):
		}
	}
}

func (r *externalStreamReader) Seek(offset int64, whence int) (int64, error) {
	if snap := r.t.ext.snapshot(); snap.size > r.size {
		r.size = snap.size
	}
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = r.pos + offset
	case io.SeekEnd:
		next = r.size + offset
	default:
		return r.pos, errors.New("invalid seek whence")
	}
	if next < 0 {
		return r.pos, errors.New("negative seek offset")
	}
	r.pos = next
	return r.pos, nil
}

func (r *externalStreamReader) Close() error {
	if r.file != nil {
		err := r.file.Close()
		r.file = nil
		return err
	}
	return nil
}
