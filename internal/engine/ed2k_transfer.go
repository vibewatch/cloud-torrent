package engine

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/jpillora/cloud-torrent/internal/ed2k"
	"golang.org/x/time/rate"
)

const (
	ed2kMaxPeerWorkers       = 8
	ed2kMaxWebSeedWorkers    = 4
	ed2kMaxKnownSources      = 512
	ed2kQueuedReaskCooldown  = 22 * time.Minute // Safely above eMule's 10m anti-hammer ban threshold
	ed2kQueuedCallbackTTL    = 35 * time.Minute
	ed2kNoFileCooldown       = 30 * time.Minute
	ed2kFirewalledCBCooldown = 10 * time.Minute
	ed2kServerQueryPeriod    = 5 * time.Minute
	ed2kKADQueryPeriod       = 90 * time.Second
)

type ed2kTransferHook struct {
	fileHash          [16]byte
	fileSize          int64
	onServerSources   func(srcs []ed2k.PeerSource)
	handleInboundPeer func(conn net.Conn, remoteHash [16]byte, alreadyAccepted bool) bool
}

func ed2kPeerFailureBackoff(fails int) time.Duration {
	if fails <= 1 {
		return 3 * time.Minute
	}
	if fails == 2 {
		return 6 * time.Minute
	}
	if fails == 3 {
		return 12 * time.Minute
	}
	return 20 * time.Minute
}

// ED2KUserHash returns the engine's persistent 16-byte eD2K user hash.
func (e *Engine) ED2KUserHash() [16]byte {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.ed2kUserHash == ([16]byte{}) {
		return ed2k.NewUserHash()
	}
	return e.ed2kUserHash
}

// ed2kPublicClientID returns our HighID client ID (little-endian IPv4 >= 16777216)
// derived from KAD's discovered external IP or a recent eD2K server HighID assignment.
func (e *Engine) ed2kPublicClientID() uint32 {
	if kad := e.KADNode(); kad != nil {
		if extIP := kad.Stats().ExternalIP; extIP != "" {
			if ip4 := net.ParseIP(extIP).To4(); ip4 != nil {
				id := binary.LittleEndian.Uint32(ip4)
				if id >= 16777216 {
					return id
				}
			}
		}
	}
	e.mut.Lock()
	id := e.ed2kClientID
	e.mut.Unlock()
	if id >= 16777216 {
		return id
	}
	return 0
}

func (e *Engine) registerED2KTransferHook(h *ed2kTransferHook) {
	e.ed2kCallbackMu.Lock()
	if e.ed2kActiveHooks == nil {
		e.ed2kActiveHooks = make(map[[16]byte]*ed2kTransferHook)
	}
	e.ed2kActiveHooks[h.fileHash] = h
	wake := e.ed2kSrvWake
	e.ed2kCallbackMu.Unlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

func (e *Engine) unregisterED2KTransferHook(fileHash [16]byte, h *ed2kTransferHook) {
	e.ed2kCallbackMu.Lock()
	if e.ed2kActiveHooks[fileHash] == h {
		delete(e.ed2kActiveHooks, fileHash)
	}
	e.ed2kCallbackMu.Unlock()
}

func (e *Engine) expectED2KCallback(remoteUserHash, fileHash [16]byte) {
	e.expectED2KCallbackWithTTL(remoteUserHash, fileHash, 5*time.Minute)
}

func (e *Engine) expectED2KCallbackWithTTL(remoteUserHash, fileHash [16]byte, ttl time.Duration) {
	if remoteUserHash == ([16]byte{}) || fileHash == ([16]byte{}) || ttl <= 0 {
		return
	}
	now := time.Now()
	exp := now.Add(ttl)
	e.ed2kCallbackMu.Lock()
	if e.ed2kExpectedCB == nil {
		e.ed2kExpectedCB = make(map[[16]byte]map[[16]byte]time.Time)
	}
	if len(e.ed2kExpectedCB) > 512 {
		for k, files := range e.ed2kExpectedCB {
			for fh, ts := range files {
				if now.After(ts) {
					delete(files, fh)
				}
			}
			if len(files) == 0 {
				delete(e.ed2kExpectedCB, k)
			}
		}
	}
	files := e.ed2kExpectedCB[remoteUserHash]
	if files == nil {
		files = make(map[[16]byte]time.Time)
		e.ed2kExpectedCB[remoteUserHash] = files
	}
	if prev, ok := files[fileHash]; !ok || exp.After(prev) {
		files[fileHash] = exp
	}
	e.ed2kCallbackMu.Unlock()
}

func (e *Engine) expectED2KIPCallback(ip string, fileHash [16]byte, ttl time.Duration) {
	ip = net.ParseIP(ip).String()
	if ip == "" || ip == "<nil>" || fileHash == ([16]byte{}) || ttl <= 0 {
		return
	}
	now := time.Now()
	exp := now.Add(ttl)
	e.ed2kCallbackMu.Lock()
	if e.ed2kExpectedIPCB == nil {
		e.ed2kExpectedIPCB = make(map[string]map[[16]byte]time.Time)
	}
	if len(e.ed2kExpectedIPCB) > 512 {
		for k, files := range e.ed2kExpectedIPCB {
			for fh, ts := range files {
				if now.After(ts) {
					delete(files, fh)
				}
			}
			if len(files) == 0 {
				delete(e.ed2kExpectedIPCB, k)
			}
		}
	}
	files := e.ed2kExpectedIPCB[ip]
	if files == nil {
		files = make(map[[16]byte]time.Time)
		e.ed2kExpectedIPCB[ip] = files
	}
	if prev, ok := files[fileHash]; !ok || exp.After(prev) {
		files[fileHash] = exp
	}
	e.ed2kCallbackMu.Unlock()
}

// expectED2KAnonCallback records a file hash that has an in-flight anonymous LowID
// or firewalled callback (e.g. eD2K server OP_CALLBACKREQUEST without peer IP/UserHash)
// so inbound callbacks prioritize files that actually requested one.
func (e *Engine) expectED2KAnonCallback(fileHash [16]byte, ttl time.Duration) {
	if fileHash == ([16]byte{}) || ttl <= 0 {
		return
	}
	now := time.Now()
	exp := now.Add(ttl)
	e.ed2kCallbackMu.Lock()
	if e.ed2kExpectedAnonCB == nil {
		e.ed2kExpectedAnonCB = make(map[[16]byte]time.Time)
	}
	if prev, ok := e.ed2kExpectedAnonCB[fileHash]; !ok || exp.After(prev) {
		e.ed2kExpectedAnonCB[fileHash] = exp
	}
	e.ed2kCallbackMu.Unlock()
}

// isKnownED2KServerIP reports whether ip belongs to a known eD2K server so its
// HighID port-reachability probes are answered with OP_HELLOANSWER and never
// misrouted as file-transfer peer callbacks.
func (e *Engine) isKnownED2KServerIP(engineCancel chan struct{}, ip string) bool {
	if ip == "" || ip == "<nil>" {
		return false
	}
	for _, srv := range ed2k.DefaultBootstrapServers {
		if host, _, err := net.SplitHostPort(srv.Addr); err == nil && net.ParseIP(host).String() == ip {
			return true
		}
	}
	if !e.lockIfActive(engineCancel) {
		return false
	}
	matched := false
	for _, srv := range e.ed2kServers {
		if host, _, err := net.SplitHostPort(srv.Addr); err == nil && net.ParseIP(host).String() == ip {
			matched = true
			break
		}
	}
	e.mut.Unlock()
	return matched
}

// ImportED2KServerMet parses and saves binary server.met entries into the engine.
func (e *Engine) ImportED2KServerMet(data []byte) error {
	servers, err := ed2k.ParseServerMet(data)
	if err != nil {
		return err
	}
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil || e.closed {
		return errors.New("engine is not configured")
	}
	e.mergeED2KServersLocked(servers)
	return e.saveED2KServersLocked()
}

// NewED2K parses an ed2k:// link (file, server, or serverlist) and adds it to the engine.
func (e *Engine) NewED2K(rawURI string) (string, error) {
	return e.NewED2KWithOptions(rawURI, AddOptions{})
}

// NewED2KWithOptions adds an ed2k:// file download (with optional review mode),
// registers an ed2k://|server|...| endpoint, or imports an ed2k://|serverlist|...| server.met URL.
func (e *Engine) NewED2KWithOptions(rawURI string, opts AddOptions) (string, error) {
	link, err := ed2k.ParseLink(rawURI)
	if err != nil {
		return "", err
	}
	switch link.Kind {
	case ed2k.KindServer:
		e.mut.Lock()
		defer e.mut.Unlock()
		if e.client == nil || e.closed {
			return "", errors.New("engine is not configured")
		}
		e.mergeED2KServersLocked([]ed2k.ServerEntry{{Name: link.ServerAddr, Addr: link.ServerAddr}})
		if err := e.saveED2KServersLocked(); err != nil {
			return "", err
		}
		log.Printf("[transfer-ed2k] added server %s", link.ServerAddr)
		return "", nil

	case ed2k.KindServerList:
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link.ServerListURL, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", "CloudTorrent/1.0")
		resp, err := e.externalHTTPClient().Do(req)
		if err != nil {
			return "", fmt.Errorf("download server.met: %w", err)
		}
		const maxServerMetBytes = 8 << 20
		data, rErr := io.ReadAll(io.LimitReader(resp.Body, maxServerMetBytes+1))
		resp.Body.Close()
		if rErr != nil {
			return "", fmt.Errorf("read server.met: %w", rErr)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("download server.met: HTTP %d", resp.StatusCode)
		}
		if len(data) > maxServerMetBytes {
			return "", errors.New("server.met exceeds 8 MiB limit")
		}
		servers, err := ed2k.ParseServerMet(data)
		if err != nil {
			return "", err
		}
		e.mut.Lock()
		defer e.mut.Unlock()
		if e.client == nil || e.closed {
			return "", errors.New("engine is not configured")
		}
		e.mergeED2KServersLocked(servers)
		if err := e.saveED2KServersLocked(); err != nil {
			return "", err
		}
		log.Printf("[transfer-ed2k] imported %d servers from server.met", len(servers))
		return "", nil

	case ed2k.KindFile:
		// Handled below
	default:
		return "", fmt.Errorf("unsupported ed2k link kind %q", link.Kind)
	}

	id := link.TransferID()
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil || e.closed {
		return "", errors.New("engine is not configured")
	}

	// Merge sources/webseeds/part-hashes when adding the same ed2k file again.
	if existing, ok := e.ts[id]; ok {
		if existing.ext == nil || existing.ext.protocol != ProtocolED2K {
			return "", fmt.Errorf("transfer identity %s conflicts with an existing %s transfer", id, existing.Protocol)
		}
		existing.ext.mu.Lock()
		existing.ext.sources = mergeUniqueStrings(existing.ext.sources, link.Sources)
		existing.ext.webSeeds = mergeUniqueStrings(existing.ext.webSeeds, link.WebSeeds)
		if len(existing.ext.partHashes) == 0 && len(link.PartHashes) > 0 {
			existing.ext.partHashes = link.PartHashes
		}
		existing.ext.totalPeers = len(existing.ext.sources) + len(existing.ext.webSeeds)
		existing.ext.mu.Unlock()
		if existing.Review != opts.Review {
			if opts.Review {
				return "", errors.New("download already exists without file review")
			}
			return "", errors.New("download already exists and is awaiting file review")
		}
		if !opts.Review && existing.Error != "" {
			existing.Error = ""
			if e.config.AutoStart && !existing.Started {
				existing.queueOrder = e.allocateQueueOrderLocked()
				existing.setStarted(true)
			}
		}
		_ = e.saveLocked()
		e.scheduleLocked(true)
		return id, nil
	}
	if bt, err := e.lookupIdentityLocked(id); err != nil {
		return "", err
	} else if bt != nil {
		return "", fmt.Errorf("transfer identity %s conflicts with an existing torrent", id)
	}

	relPath := e.uniqueTransferPathLocked(link.Name, id)
	var partHashes [][16]byte
	if link.Size < ed2k.PartSize {
		partHashes = [][16]byte{link.Hash}
	} else if len(link.PartHashes) > 0 {
		partHashes = link.PartHashes
	}

	ext := &externalTransfer{
		protocol:      ProtocolED2K,
		uri:           link.String(),
		path:          relPath,
		name:          relPath,
		size:          link.Size,
		loaded:        true,
		completedSegs: make(map[int]bool),
		partialBlocks: make(map[int]uint64),
		ed2kHash:      link.Hash,
		partHashes:    partHashes,
		sources:       append([]string(nil), link.Sources...),
		webSeeds:      append([]string(nil), link.WebSeeds...),
		totalPeers:    len(link.Sources) + len(link.WebSeeds),
	}

	t := &Torrent{
		InfoHash:      id,
		Protocol:      ProtocolED2K,
		Started:       e.config.AutoStart && !opts.Review,
		Review:        opts.Review,
		allFiles:      true,
		selected:      make(map[string]bool),
		metadataReady: true,
		ext:           ext,
	}
	if t.Started {
		t.queueOrder = e.allocateQueueOrderLocked()
	}
	t.updateFromExternal()
	e.ts[t.InfoHash] = t
	if err := e.saveLocked(); err != nil {
		delete(e.ts, t.InfoHash)
		return "", err
	}
	e.scheduleLocked(true)
	log.Printf("[transfer-ed2k] added id=%s name=%q size=%d md4=%s sources=%d webseeds=%d",
		id[:12], relPath, link.Size, link.HashHex(), len(link.Sources), len(link.WebSeeds))
	return id, nil
}

func mergeUniqueStrings(existing, incoming []string) []string {
	seen := make(map[string]bool, len(existing))
	for _, s := range existing {
		seen[s] = true
	}
	for _, s := range incoming {
		if len(existing) >= ed2kMaxKnownSources {
			break
		}
		if s != "" && !seen[s] {
			seen[s] = true
			existing = append(existing, s)
		}
	}
	return existing
}

func (e *Engine) runED2KTransfer(ctx context.Context, t *Torrent, downloadDir string, limiter *rate.Limiter, incomingPort uint16, engineCancel chan struct{}) error {
	dial := e.dialContext()
	httpClient := e.externalHTTPClient()

	t.ext.mu.Lock()
	relPath := t.ext.path
	fileSize := t.ext.size
	fileHash := t.ext.ed2kHash
	t.ext.mu.Unlock()

	if relPath == "" || !validStateRelativePath(relPath) || fileSize <= 0 || fileSize > 256<<30 {
		return errors.New("invalid eD2K target file metadata")
	}
	fullPath := filepath.Join(downloadDir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0750); err != nil {
		return fmt.Errorf("prepare download directory: %w", err)
	}
	f, err := openSafeTransferFile(fullPath, os.O_CREATE|os.O_RDWR)
	if err != nil {
		return fmt.Errorf("open destination file: %w", err)
	}
	defer f.Close()

	var existingFileSize int64
	if info, statErr := f.Stat(); statErr == nil {
		existingFileSize = info.Size()
		if existingFileSize != fileSize {
			if err := f.Truncate(fileSize); err != nil {
				return fmt.Errorf("allocate destination file: %w", err)
			}
		}
	}

	totalParts := ed2k.DataPartCount(fileSize)
	// partState: 0 = pending, 1 = claimed by worker, 2 = downloaded
	var coordMu sync.Mutex
	partState := make([]int, totalParts)
	partVerified := make([]bool, totalParts)
	partBytes := make([]int64, totalParts)
	partBlockMask := make([]uint64, totalParts)
	partBlockCursor := make([][]int64, totalParts)
	partClaimID := make([]uint64, totalParts)
	partLastActive := make([]time.Time, totalParts)
	partCancel := make([]context.CancelFunc, totalParts)
	partAvail := make([]int, totalParts)
	peerBitmaps := make(map[string][]bool)
	var nextClaimSeq uint64

	partBlockCount := func(partIdx int) int {
		start, end := ed2k.PartRange(fileSize, partIdx)
		if end <= start {
			return 0
		}
		return int((end - start + ed2k.BlockSize - 1) / ed2k.BlockSize)
	}
	maskBytesForPart := func(partIdx int, mask uint64) int64 {
		if mask == 0 {
			return 0
		}
		start, end := ed2k.PartRange(fileSize, partIdx)
		var sum int64
		for b := 0; ; b++ {
			off := start + int64(b)*ed2k.BlockSize
			if off >= end || b >= 64 {
				break
			}
			if mask&(uint64(1)<<b) != 0 {
				sum += min(off+ed2k.BlockSize, end) - off
			}
		}
		return sum
	}
	resetPartCursorsLocked := func(partIdx int) {
		start, end := ed2k.PartRange(fileSize, partIdx)
		n := partBlockCount(partIdx)
		cur := partBlockCursor[partIdx]
		if len(cur) != n {
			cur = make([]int64, n)
			partBlockCursor[partIdx] = cur
		}
		mask := partBlockMask[partIdx]
		for b := range n {
			off := start + int64(b)*ed2k.BlockSize
			bEnd := min(off+ed2k.BlockSize, end)
			if b < 64 && mask&(uint64(1)<<b) != 0 {
				cur[b] = bEnd
			} else {
				cur[b] = off
			}
		}
	}

	// Re-verify any previously completed parts on disk before starting network workers.
	t.ext.mu.Lock()
	knownHashes := append([][16]byte(nil), t.ext.partHashes...)
	prevCompleted := make(map[int]bool, len(t.ext.completedSegs))
	for k, v := range t.ext.completedSegs {
		prevCompleted[k] = v
	}
	prevPartial := make(map[int]uint64, len(t.ext.partialBlocks))
	for k, v := range t.ext.partialBlocks {
		prevPartial[k] = v
	}
	if t.ext.partialBlocks == nil {
		t.ext.partialBlocks = make(map[int]uint64)
	}
	t.ext.mu.Unlock()

	var initialBytes int64
	if len(knownHashes) == totalParts {
		for i := range totalParts {
			if !prevCompleted[i] {
				continue
			}
			ok, vErr := ed2k.VerifyPartReader(f, fileSize, i, knownHashes[i])
			if vErr == nil && ok {
				partState[i] = 2
				partVerified[i] = true
				s, end := ed2k.PartRange(fileSize, i)
				partBytes[i] = end - s
				initialBytes += partBytes[i]
			} else {
				t.ext.mu.Lock()
				delete(t.ext.completedSegs, i)
				t.ext.mu.Unlock()
			}
		}
		if initialBytes == fileSize {
			t.ext.mu.Lock()
			t.ext.downloaded = initialBytes
			clear(t.ext.partialBlocks)
			t.ext.verified = true
			t.ext.activePeers = 0
			t.ext.mu.Unlock()
			return nil
		}
	} else if len(prevCompleted) > 0 {
		t.ext.mu.Lock()
		clear(t.ext.completedSegs)
		t.ext.mu.Unlock()
	}

	// Restore persisted 180 KiB sub-part block bitmaps when the pre-allocated file is intact on disk.
	if existingFileSize == fileSize && len(prevPartial) > 0 {
		for i, rawMask := range prevPartial {
			if i < 0 || i >= totalParts || partState[i] != 0 || rawMask == 0 {
				t.ext.mu.Lock()
				delete(t.ext.partialBlocks, i)
				t.ext.mu.Unlock()
				continue
			}
			n := partBlockCount(i)
			validBits := uint64(0)
			if n >= 64 {
				validBits = ^uint64(0)
			} else if n > 0 {
				validBits = (uint64(1) << n) - 1
			}
			mask := rawMask & validBits
			if mask == 0 {
				t.ext.mu.Lock()
				delete(t.ext.partialBlocks, i)
				t.ext.mu.Unlock()
				continue
			}
			partBlockMask[i] = mask
			partBytes[i] = maskBytesForPart(i, mask)
			initialBytes += partBytes[i]
			resetPartCursorsLocked(i)
		}
	} else if len(prevPartial) > 0 {
		t.ext.mu.Lock()
		clear(t.ext.partialBlocks)
		t.ext.mu.Unlock()
	}

	t.ext.mu.Lock()
	t.ext.downloaded = initialBytes
	t.ext.mu.Unlock()

	userHash := e.ED2KUserHash()
	swarmCtx, cancelSwarm := context.WithCancel(ctx)
	defer cancelSwarm()

	var fatalWriteErr error
	var fatalOnce sync.Once
	setFatalWrite := func(wErr error) {
		fatalOnce.Do(func() {
			fatalWriteErr = wErr
			cancelSwarm()
		})
	}

	allPartsCompleteLocked := func() bool {
		for _, st := range partState {
			if st != 2 {
				return false
			}
		}
		return true
	}

	recomputeDownloadedLocked := func() int64 {
		var sum int64
		for _, b := range partBytes {
			sum += b
		}
		return sum
	}

	var lastSaveMu sync.Mutex
	lastSave := time.Now()
	maybeCheckpoint := func() {
		lastSaveMu.Lock()
		ok := time.Since(lastSave) >= 2*time.Second
		if ok {
			lastSave = time.Now()
		}
		lastSaveMu.Unlock()
		if ok {
			e.saveCheckpointIfActive(t, engineCancel)
		}
	}

	verifyCompletedUncheckedParts := func(hashes [][16]byte) bool {
		if len(hashes) != totalParts {
			return false
		}
		coordMu.Lock()
		var toVerify []int
		for i := range totalParts {
			if partState[i] == 2 && !partVerified[i] {
				toVerify = append(toVerify, i)
			}
		}
		coordMu.Unlock()

		allValid := true
		for _, idx := range toVerify {
			ok, vErr := ed2k.VerifyPartReader(f, fileSize, idx, hashes[idx])
			coordMu.Lock()
			if partState[idx] == 2 && !partVerified[idx] {
				if vErr == nil && ok {
					partVerified[idx] = true
					coordMu.Unlock()
					t.ext.mu.Lock()
					t.ext.completedSegs[idx] = true
					t.ext.mu.Unlock()
					continue
				}
				allValid = false
				log.Printf("[transfer-ed2k] corrupt part %d/%d detected after hashset; re-queueing", idx+1, totalParts)
				partState[idx] = 0
				partBlockMask[idx] = 0
				partBytes[idx] = 0
				resetPartCursorsLocked(idx)
				sum := recomputeDownloadedLocked()
				coordMu.Unlock()
				t.ext.mu.Lock()
				delete(t.ext.completedSegs, idx)
				delete(t.ext.partialBlocks, idx)
				t.ext.downloaded = sum
				t.ext.mu.Unlock()
				continue
			}
			coordMu.Unlock()
		}
		return allValid
	}

	finalizePart := func(partIdx int, claimID uint64, downloadedOK bool) {
		coordMu.Lock()
		if partClaimID[partIdx] != claimID || partState[partIdx] != 1 {
			coordMu.Unlock()
			return
		}
		partCancel[partIdx] = nil
		if !downloadedOK {
			partState[partIdx] = 0
			mask := partBlockMask[partIdx]
			partBytes[partIdx] = maskBytesForPart(partIdx, mask)
			resetPartCursorsLocked(partIdx)
			sum := recomputeDownloadedLocked()
			coordMu.Unlock()
			t.ext.mu.Lock()
			t.ext.downloaded = sum
			if mask != 0 {
				t.ext.partialBlocks[partIdx] = mask
			} else {
				delete(t.ext.partialBlocks, partIdx)
			}
			t.ext.mu.Unlock()
			if mask != 0 {
				maybeCheckpoint()
			}
			return
		}
		coordMu.Unlock()

		t.ext.mu.Lock()
		known := append([][16]byte(nil), t.ext.partHashes...)
		t.ext.mu.Unlock()
		hasExpected := len(known) == totalParts

		if hasExpected {
			ok, vErr := ed2k.VerifyPartReader(f, fileSize, partIdx, known[partIdx])
			if vErr != nil || !ok {
				log.Printf("[transfer-ed2k] corrupt part %d/%d on id=%s; re-queueing", partIdx+1, totalParts, t.InfoHash[:12])
				coordMu.Lock()
				if partClaimID[partIdx] == claimID {
					partState[partIdx] = 0
					partBlockMask[partIdx] = 0
					partBytes[partIdx] = 0
					resetPartCursorsLocked(partIdx)
					sum := recomputeDownloadedLocked()
					coordMu.Unlock()
					t.ext.mu.Lock()
					delete(t.ext.partialBlocks, partIdx)
					t.ext.downloaded = sum
					t.ext.mu.Unlock()
					maybeCheckpoint()
				} else {
					coordMu.Unlock()
				}
				return
			}
		}

		coordMu.Lock()
		if partClaimID[partIdx] != claimID {
			coordMu.Unlock()
			return
		}
		partState[partIdx] = 2
		partVerified[partIdx] = hasExpected
		partBlockMask[partIdx] = 0
		s, end := ed2k.PartRange(fileSize, partIdx)
		partBytes[partIdx] = end - s
		sum := recomputeDownloadedLocked()
		doneAll := allPartsCompleteLocked()
		coordMu.Unlock()

		t.ext.mu.Lock()
		t.ext.downloaded = sum
		delete(t.ext.partialBlocks, partIdx)
		if hasExpected {
			t.ext.completedSegs[partIdx] = true
		}
		t.ext.mu.Unlock()

		if doneAll {
			t.ext.mu.Lock()
			latestHashes := append([][16]byte(nil), t.ext.partHashes...)
			t.ext.mu.Unlock()
			if len(latestHashes) == totalParts {
				if !verifyCompletedUncheckedParts(latestHashes) {
					return
				}
				coordMu.Lock()
				stillDone := allPartsCompleteLocked()
				coordMu.Unlock()
				if !stillDone {
					return
				}
			} else {
				computedRoot, dataHashes, _, hErr := ed2k.ComputeHashes(io.NewSectionReader(f, 0, fileSize), fileSize)
				if hErr != nil || computedRoot != fileHash {
					log.Printf("[transfer-ed2k] full root MD4 mismatch on id=%s; resetting parts", t.InfoHash[:12])
					coordMu.Lock()
					for i := range totalParts {
						partState[i] = 0
						partVerified[i] = false
						partBlockMask[i] = 0
						partBytes[i] = 0
						resetPartCursorsLocked(i)
					}
					coordMu.Unlock()
					t.ext.mu.Lock()
					t.ext.downloaded = 0
					clear(t.ext.completedSegs)
					clear(t.ext.partialBlocks)
					t.ext.mu.Unlock()
					return
				}
				coordMu.Lock()
				for i := range totalParts {
					partVerified[i] = true
					partBlockMask[i] = 0
				}
				coordMu.Unlock()
				t.ext.mu.Lock()
				t.ext.partHashes = dataHashes
				clear(t.ext.partialBlocks)
				for i := range totalParts {
					t.ext.completedSegs[i] = true
				}
				t.ext.mu.Unlock()
			}
			cancelSwarm()
			return
		}
		maybeCheckpoint()
	}

	buildPartBlocksLocked := func(partIdx int) []ed2k.BlockRange {
		start, end := ed2k.PartRange(fileSize, partIdx)
		resetPartCursorsLocked(partIdx)
		mask := partBlockMask[partIdx]
		var blocks []ed2k.BlockRange
		for b := 0; ; b++ {
			off := start + int64(b)*ed2k.BlockSize
			if off >= end {
				break
			}
			if b < 64 && mask&(uint64(1)<<b) != 0 {
				continue
			}
			blocks = append(blocks, ed2k.BlockRange{Start: off, End: min(off+ed2k.BlockSize, end)})
		}
		return blocks
	}

	recordPeerBitmap := func(peerKey string, bm []bool) {
		if peerKey == "" || len(bm) == 0 || totalParts <= 1 {
			return
		}
		coordMu.Lock()
		defer coordMu.Unlock()
		if prev, ok := peerBitmaps[peerKey]; ok {
			for i := 0; i < totalParts && i < len(prev); i++ {
				if prev[i] && partAvail[i] > 0 {
					partAvail[i]--
				}
			}
		} else if len(peerBitmaps) >= 128 {
			for evictKey, evictBM := range peerBitmaps {
				for i := 0; i < totalParts && i < len(evictBM); i++ {
					if evictBM[i] && partAvail[i] > 0 {
						partAvail[i]--
					}
				}
				delete(peerBitmaps, evictKey)
				break
			}
		}
		cp := make([]bool, totalParts)
		for i := 0; i < totalParts && i < len(bm); i++ {
			if bm[i] {
				cp[i] = true
				partAvail[i]++
			}
		}
		peerBitmaps[peerKey] = cp
	}

	claimPart := func(peerBitmap []bool, workerCancel context.CancelFunc) (int, uint64, []ed2k.BlockRange, bool) {
		coordMu.Lock()
		defer coordMu.Unlock()
		now := time.Now()
		// Prefer unclaimed parts that already have partial 180 KiB blocks so they
		// finish and verify quickly; otherwise pick rarest-first (tie-break sequentially).
		bestPartial := -1
		bestPartialAvail := int(^uint(0) >> 1)
		bestIdx := -1
		bestAvail := int(^uint(0) >> 1)
		for i := range totalParts {
			if partState[i] == 0 && (peerBitmap == nil || (i < len(peerBitmap) && peerBitmap[i])) {
				if partBlockMask[i] != 0 {
					if partAvail[i] < bestPartialAvail {
						bestPartialAvail = partAvail[i]
						bestPartial = i
					}
				} else if partAvail[i] < bestAvail {
					bestAvail = partAvail[i]
					bestIdx = i
				}
			}
		}
		chosen := bestPartial
		if chosen < 0 {
			chosen = bestIdx
		}
		if chosen >= 0 {
			nextClaimSeq++
			partState[chosen] = 1
			partBytes[chosen] = maskBytesForPart(chosen, partBlockMask[chosen])
			partClaimID[chosen] = nextClaimSeq
			partLastActive[chosen] = now
			partCancel[chosen] = workerCancel
			return chosen, nextClaimSeq, buildPartBlocksLocked(chosen), true
		}
		bestStalled := -1
		bestStalledAvail := int(^uint(0) >> 1)
		for i := range totalParts {
			if partState[i] == 1 && (peerBitmap == nil || (i < len(peerBitmap) && peerBitmap[i])) &&
				!partLastActive[i].IsZero() && now.Sub(partLastActive[i]) > 20*time.Second {
				if partAvail[i] < bestStalledAvail {
					bestStalledAvail = partAvail[i]
					bestStalled = i
				}
			}
		}
		if bestStalled >= 0 {
			if prevCancel := partCancel[bestStalled]; prevCancel != nil {
				prevCancel()
			}
			nextClaimSeq++
			partBytes[bestStalled] = maskBytesForPart(bestStalled, partBlockMask[bestStalled])
			partClaimID[bestStalled] = nextClaimSeq
			partLastActive[bestStalled] = now
			partCancel[bestStalled] = workerCancel
			return bestStalled, nextClaimSeq, buildPartBlocksLocked(bestStalled), true
		}
		return 0, 0, nil, false
	}

	hasNeededPart := func(peerBitmap []bool) bool {
		coordMu.Lock()
		defer coordMu.Unlock()
		now := time.Now()
		for i := range totalParts {
			if peerBitmap != nil && (i >= len(peerBitmap) || !peerBitmap[i]) {
				continue
			}
			if partState[i] == 0 {
				return true
			}
			if partState[i] == 1 && !partLastActive[i].IsZero() && now.Sub(partLastActive[i]) > 20*time.Second {
				return true
			}
		}
		return false
	}

	completedPartBitmap := func() []bool {
		coordMu.Lock()
		defer coordMu.Unlock()
		bm := make([]bool, totalParts)
		for i := range totalParts {
			if partState[i] == 2 && partVerified[i] {
				bm[i] = true
			}
		}
		return bm
	}

	touchPartActivity := func(partIdx int, claimID uint64) {
		if partIdx < 0 || partIdx >= totalParts {
			return
		}
		coordMu.Lock()
		if partClaimID[partIdx] == claimID && partState[partIdx] == 1 {
			partLastActive[partIdx] = time.Now()
		}
		coordMu.Unlock()
	}

	writeBlock := func(partIdx int, claimID uint64, offset int64, data []byte) error {
		if err := waitRateLimiter(swarmCtx, limiter, len(data)); err != nil {
			return err
		}
		coordMu.Lock()
		stale := partClaimID[partIdx] != claimID || partState[partIdx] != 1
		coordMu.Unlock()
		if stale {
			return errors.New("part claim superseded")
		}
		if _, err := f.WriteAt(data, offset); err != nil {
			wErr := fmt.Errorf("write downloaded data: %w", err)
			setFatalWrite(wErr)
			return wErr
		}
		coordMu.Lock()
		if partClaimID[partIdx] != claimID || partState[partIdx] != 1 {
			coordMu.Unlock()
			return errors.New("part claim superseded")
		}
		partLastActive[partIdx] = time.Now()
		blockCompleted := false
		var updatedMask uint64
		pStart, pEnd := ed2k.PartRange(fileSize, partIdx)
		remOff := offset
		remEnd := offset + int64(len(data))
		var newBytes int64
		if remOff < pStart {
			remOff = pStart
		}
		if remEnd > pEnd {
			remEnd = pEnd
		}
		for remOff < remEnd {
			b := int((remOff - pStart) / ed2k.BlockSize)
			bStart := pStart + int64(b)*ed2k.BlockSize
			bEnd := min(bStart+ed2k.BlockSize, pEnd)
			segEnd := min(remEnd, bEnd)
			if b >= 0 && b < 64 && b < len(partBlockCursor[partIdx]) {
				if partBlockMask[partIdx]&(uint64(1)<<b) == 0 {
					if remOff == partBlockCursor[partIdx][b] {
						partBlockCursor[partIdx][b] = segEnd
						newBytes += segEnd - remOff
						if segEnd >= bEnd {
							partBlockMask[partIdx] |= uint64(1) << b
							updatedMask = partBlockMask[partIdx]
							blockCompleted = true
						}
					} else if segEnd > partBlockCursor[partIdx][b] {
						newBytes += segEnd - max(remOff, partBlockCursor[partIdx][b])
					}
				}
			} else {
				newBytes += segEnd - remOff
			}
			remOff = segEnd
		}
		partBytes[partIdx] = min(partBytes[partIdx]+newBytes, pEnd-pStart)
		sum := recomputeDownloadedLocked()
		coordMu.Unlock()
		t.ext.mu.Lock()
		t.ext.downloaded = sum
		t.ext.sessionDown += int64(len(data))
		if blockCompleted {
			t.ext.partialBlocks[partIdx] = updatedMask
		}
		t.ext.mu.Unlock()
		if blockCompleted {
			maybeCheckpoint()
		}
		return nil
	}

	// Peer queue, deduplication & anti-ban re-ask cooldowns (preserving UserHash & CryptOptions for RC4 obfuscation).
	peerQueue := make(chan ed2k.PeerSource, 256)
	var peerMu sync.Mutex
	inFlightPeers := make(map[string]bool)
	knownRichPeers := make(map[string]ed2k.PeerSource)
	peerNextAskAt := make(map[string]time.Time)
	peerWasQueued := make(map[string]bool)
	peerFailCount := make(map[string]int)
	firewalledKnown := make(map[string]bool)
	firewalledLastCB := make(map[string]time.Time)

	updateTotalPeers := func() {
		peerMu.Lock()
		fwCount := len(firewalledKnown)
		peerMu.Unlock()
		t.ext.mu.Lock()
		total := len(t.ext.sources) + fwCount + len(t.ext.webSeeds)
		if total < t.ext.activePeers {
			total = t.ext.activePeers
		}
		t.ext.totalPeers = total
		t.ext.mu.Unlock()
	}

	kad := e.KADNode()
	var wg sync.WaitGroup
	enqueuePeerSources := func(srcs []ed2k.PeerSource) {
		if len(srcs) == 0 {
			return
		}
		var addrs []string
		for _, s := range srcs {
			if s.IsHighID() && s.Addr != "" {
				addrs = append(addrs, s.Addr)
			}
		}
		if len(addrs) > 0 {
			t.ext.mu.Lock()
			t.ext.sources = mergeUniqueStrings(t.ext.sources, addrs)
			t.ext.mu.Unlock()
		}

		now := time.Now()
		peerMu.Lock()
		for _, s := range srcs {
			if !s.IsHighID() || s.Addr == "" {
				if s.HasBuddy && s.BuddyAddr != "" {
					firewalledKnown["buddy:"+s.BuddyAddr+":"+hex.EncodeToString(s.UserHash[:])] = true
				} else if s.HasDirectUDP && s.UDPAddr != "" {
					firewalledKnown["dudp:"+s.UDPAddr+":"+hex.EncodeToString(s.UserHash[:])] = true
				} else if s.ClientID > 0 && s.ClientID < 16777216 {
					firewalledKnown[fmt.Sprintf("lowid:%d:%d", s.ClientID, s.Port)] = true
				}
				continue
			}
			if prev, ok := knownRichPeers[s.Addr]; ok {
				if !s.HasUserHash && prev.HasUserHash {
					s.UserHash = prev.UserHash
					s.HasUserHash = true
				}
				if s.CryptOptions == 0 && prev.CryptOptions != 0 {
					s.CryptOptions = prev.CryptOptions
				}
				if s.UDPAddr == "" && prev.UDPAddr != "" {
					s.UDPAddr = prev.UDPAddr
				}
			}
			knownRichPeers[s.Addr] = s
			if inFlightPeers[s.Addr] {
				continue
			}
			if nextAt, ok := peerNextAskAt[s.Addr]; ok && now.Before(nextAt) {
				continue
			}
			if kad != nil && peerWasQueued[s.Addr] && s.UDPAddr != "" {
				continue // The cooldown ticker probes queued peers over UDP first.
			}
			select {
			case peerQueue <- s:
				inFlightPeers[s.Addr] = true
			default:
			}
		}
		peerMu.Unlock()
		updateTotalPeers()
	}
	enqueuePeers := func(addrs []string) {
		if len(addrs) == 0 {
			return
		}
		srcs := make([]ed2k.PeerSource, 0, len(addrs))
		for _, a := range addrs {
			if a != "" {
				srcs = append(srcs, ed2k.PeerSource{Addr: a})
			}
		}
		enqueuePeerSources(srcs)
	}
	enqueueReadyKnownPeers := func() {
		now := time.Now()
		var udpReask []ed2k.PeerSource
		peerMu.Lock()
		for addr, src := range knownRichPeers {
			if inFlightPeers[addr] {
				continue
			}
			if nextAt, ok := peerNextAskAt[addr]; ok && now.Before(nextAt) {
				continue
			}
			if kad != nil && peerWasQueued[addr] && src.UDPAddr != "" {
				if len(udpReask) < ed2kMaxPeerWorkers {
					inFlightPeers[addr] = true
					udpReask = append(udpReask, src)
				}
				continue
			}
			select {
			case peerQueue <- src:
				inFlightPeers[addr] = true
			default:
			}
		}
		peerMu.Unlock()
		for _, src := range udpReask {
			wg.Add(1)
			go func(ps ed2k.PeerSource) {
				defer wg.Done()
				rCtx, rCancel := context.WithTimeout(swarmCtx, 2500*time.Millisecond)
				res, err := kad.SendReaskFilePing(rCtx, ps.UDPAddr, fileHash, ps.UserHash, ps.HasUserHash, ps.CryptOptions)
				rCancel()
				peerMu.Lock()
				if swarmCtx.Err() != nil {
					delete(inFlightPeers, ps.Addr)
					peerMu.Unlock()
					return
				}
				if err == nil && res.Responded {
					if res.NotFound {
						delete(inFlightPeers, ps.Addr)
						peerWasQueued[ps.Addr] = false
						peerNextAskAt[ps.Addr] = time.Now().Add(ed2kNoFileCooldown)
						peerMu.Unlock()
						return
					}
					if res.QueueFull {
						delete(inFlightPeers, ps.Addr)
						peerWasQueued[ps.Addr] = false
						peerNextAskAt[ps.Addr] = time.Now().Add(ed2kQueuedReaskCooldown)
						peerMu.Unlock()
						return
					}
					if res.QueueRank > 0 {
						delete(inFlightPeers, ps.Addr)
						peerNextAskAt[ps.Addr] = time.Now().Add(ed2kQueuedReaskCooldown)
						peerMu.Unlock()
						if ps.HasUserHash {
							e.expectED2KCallbackWithTTL(ps.UserHash, fileHash, ed2kQueuedCallbackTTL)
						}
						if host, _, hErr := net.SplitHostPort(ps.Addr); hErr == nil {
							e.expectED2KIPCallback(host, fileHash, ed2kQueuedCallbackTTL)
						}
						return
					}
				}
				// Keep the in-flight reservation until the TCP worker finishes.
				select {
				case peerQueue <- ps:
				default:
					delete(inFlightPeers, ps.Addr)
				}
				peerMu.Unlock()
			}(src)
		}
	}

	t.ext.mu.Lock()
	transferFileName := t.ext.name
	t.ext.mu.Unlock()

	buildPeerCallbacks := func(peerAddr string, alreadyAccepted bool, peerCancel context.CancelFunc, activePart *int, activeClaim *uint64, peerBytes *int64, peerQueued *bool, peerNoFile *bool, gotHashSet *bool) ed2k.PeerCallbacks {
		return ed2k.PeerCallbacks{
			FileHash:        fileHash,
			FileSize:        fileSize,
			FileName:        transferFileName,
			ClientID:        e.ed2kPublicClientID(),
			UDPPort:         uint16(kad.UDPPort()),
			AlreadyAccepted: alreadyAccepted,
			NeedHashSet: func() bool {
				t.ext.mu.Lock()
				defer t.ext.mu.Unlock()
				return len(t.ext.partHashes) != totalParts
			},
			OnHashSet: func(hashes [][16]byte) error {
				verified, vErr := ed2k.VerifyHashSet(fileSize, fileHash, hashes)
				if vErr != nil {
					return vErr
				}
				if gotHashSet != nil {
					*gotHashSet = true
				}
				t.ext.mu.Lock()
				t.ext.partHashes = verified
				t.ext.mu.Unlock()
				verifyCompletedUncheckedParts(verified)
				e.saveCheckpointIfActive(t, engineCancel)
				log.Printf("[transfer-ed2k] id=%s verified hashset (%d parts) from peer=%s", t.InfoHash[:12], len(verified), peerAddr)
				return nil
			},
			OnSources:     enqueuePeers,
			OnRichSources: enqueuePeerSources,
			OnQueued: func(remoteUserHash [16]byte, hasUserHash bool, queueRank uint16) {
				if peerQueued != nil && !*peerQueued {
					log.Printf("[transfer-ed2k] id=%s queued on peer=%s qr=%d (expecting callback on tcp=%d)", t.InfoHash[:12], peerAddr, queueRank, incomingPort)
				}
				if peerQueued != nil {
					*peerQueued = true
				}
				if hasUserHash {
					e.expectED2KCallbackWithTTL(remoteUserHash, fileHash, ed2kQueuedCallbackTTL)
				}
				if peerAddr != "" {
					if host, _, err := net.SplitHostPort(peerAddr); err == nil {
						e.expectED2KIPCallback(host, fileHash, ed2kQueuedCallbackTTL)
					}
				}
			},
			OnNoFile: func() {
				if peerNoFile != nil {
					*peerNoFile = true
				}
			},
			HasNeededPart: hasNeededPart,
			OnPeerBitmap: func(bm []bool) {
				recordPeerBitmap(peerAddr, bm)
			},
			CompletedBitmap: completedPartBitmap,
			OnProgress: func() {
				touchPartActivity(*activePart, *activeClaim)
			},
			ClaimPart: func(peerBitmap []bool) (int, []ed2k.BlockRange, bool) {
				idx, cid, blocks, ok := claimPart(peerBitmap, peerCancel)
				if ok {
					*activePart = idx
					*activeClaim = cid
				}
				return idx, blocks, ok
			},
			ReleasePart: func(partIndex int, completed bool) {
				cid := *activeClaim
				*activePart = -1
				*activeClaim = 0
				finalizePart(partIndex, cid, completed)
			},
			OnBlockData: func(offset int64, data []byte) error {
				pIdx := *activePart
				if pIdx < 0 {
					pIdx = int(offset / ed2k.PartSize)
				}
				*peerBytes += int64(len(data))
				return writeBlock(pIdx, *activeClaim, offset, data)
			},
		}
	}

	// Register inbound callback hook so queued HighID peers (granting our upload slot),
	// LowID peers (via OP_CALLBACKREQUEST), and firewalled KAD peers (via Buddy or Direct UDP)
	// feed directly into this transfer!
	var inboundMu sync.Mutex
	inboundClosed := false
	var inboundWG sync.WaitGroup
	hook := &ed2kTransferHook{
		fileHash:        fileHash,
		fileSize:        fileSize,
		onServerSources: enqueuePeerSources,
		handleInboundPeer: func(conn net.Conn, remoteHash [16]byte, alreadyAccepted bool) bool {
			inboundMu.Lock()
			if inboundClosed || swarmCtx.Err() != nil {
				inboundMu.Unlock()
				return false
			}
			inboundWG.Add(1)
			inboundMu.Unlock()
			defer inboundWG.Done()
			remoteAddr := ""
			if conn != nil && conn.RemoteAddr() != nil {
				remoteAddr = conn.RemoteAddr().String()
			}
			t.ext.mu.Lock()
			t.ext.activePeers++
			if t.ext.totalPeers < t.ext.activePeers {
				t.ext.totalPeers = t.ext.activePeers
			}
			t.ext.mu.Unlock()
			peerCtx, peerCancel := context.WithCancel(swarmCtx)
			activePart := -1
			var activeClaim uint64
			var peerBytes int64
			var peerQueued, peerNoFile, gotHashSet bool
			err := ed2k.DownloadFromPeerConn(peerCtx, conn, userHash, incomingPort, true,
				buildPeerCallbacks(remoteAddr, alreadyAccepted, peerCancel, &activePart, &activeClaim, &peerBytes, &peerQueued, &peerNoFile, &gotHashSet))
			peerCancel()
			hadActivePart := activePart >= 0
			if activePart >= 0 {
				finalizePart(activePart, activeClaim, false)
			}
			t.ext.mu.Lock()
			if t.ext.activePeers > 0 {
				t.ext.activePeers--
			}
			t.ext.mu.Unlock()
			if remoteHash != ([16]byte{}) && (peerQueued || gotHashSet || peerBytes > 0) {
				e.expectED2KCallbackWithTTL(remoteHash, fileHash, ed2kQueuedCallbackTTL)
			}
			if peerBytes > 0 {
				log.Printf("[transfer-ed2k] id=%s inbound peer=%s transferred %d bytes", t.InfoHash[:12], remoteAddr, peerBytes)
			} else if err != nil && (hadActivePart || alreadyAccepted) && swarmCtx.Err() == nil {
				log.Printf("[transfer-ed2k] id=%s inbound peer=%s transfer ended after 0 bytes: %v", t.InfoHash[:12], remoteAddr, err)
			}
			return peerBytes > 0 || peerQueued || gotHashSet
		},
	}
	e.registerED2KTransferHook(hook)
	closeInbound := func() {
		e.unregisterED2KTransferHook(fileHash, hook)
		inboundMu.Lock()
		inboundClosed = true
		inboundMu.Unlock()
		cancelSwarm()
		inboundWG.Wait()
	}
	defer closeInbound()

	t.ext.mu.Lock()
	initialSources := append([]string(nil), t.ext.sources...)
	webSeeds := append([]string(nil), t.ext.webSeeds...)
	t.ext.mu.Unlock()
	enqueuePeers(initialSources)

	// 1. Periodic known-peer cooldown wake ticker (server TCP/UDP source queries are batched
	//    across all active eD2K transfers by the engine-level server query coordinator so
	//    multiple downloads never race duplicate logins to the same eD2K server).
	wg.Add(1)
	go func() {
		defer wg.Done()
		wakeTicker := time.NewTicker(30 * time.Second)
		defer wakeTicker.Stop()
		for {
			select {
			case <-swarmCtx.Done():
				return
			case <-wakeTicker.C:
				enqueueReadyKnownPeers()
			}
		}
	}()

	// 1b. Background KAD v2 iterative source lookup loop (discovers HighID peers plus
	// firewalled peers reachable via KAD Buddy callbacks and Direct UDP callbacks!).
	if kad != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runKADLookup := func() {
				if kad.Stats().Contacts == 0 {
					return
				}
				kCtx, kCancel := context.WithTimeout(swarmCtx, 12*time.Second)
				srcs, err := kad.FindSources(kCtx, fileHash, fileSize)
				kCancel()
				if err != nil || len(srcs) == 0 {
					return
				}
				enqueuePeerSources(srcs)
				if incomingPort == 0 {
					return
				}
				now := time.Now()
				callbacksSent := 0
				ourCrypt := ed2k.PeerCryptSupports | ed2k.PeerCryptRequests
				for _, s := range srcs {
					if s.IsHighID() || callbacksSent >= 10 {
						continue
					}
					if s.HasBuddy && s.BuddyAddr != "" {
						cbKey := "buddy:" + s.BuddyAddr + ":" + hex.EncodeToString(s.UserHash[:])
						peerMu.Lock()
						cooling := now.Before(firewalledLastCB[cbKey])
						if !cooling {
							firewalledLastCB[cbKey] = now.Add(ed2kFirewalledCBCooldown)
						}
						peerMu.Unlock()
						if cooling {
							continue
						}
						if s.HasUserHash {
							e.expectED2KCallbackWithTTL(s.UserHash, fileHash, ed2kQueuedCallbackTTL)
						}
						e.expectED2KAnonCallback(fileHash, 2*time.Minute)
						_ = kad.RequestBuddyCallback(s.BuddyAddr, s.BuddyID, fileHash, incomingPort)
						callbacksSent++
					} else if s.HasDirectUDP && s.UDPAddr != "" {
						cbKey := "dudp:" + s.UDPAddr + ":" + hex.EncodeToString(s.UserHash[:])
						peerMu.Lock()
						cooling := now.Before(firewalledLastCB[cbKey])
						if !cooling {
							firewalledLastCB[cbKey] = now.Add(ed2kFirewalledCBCooldown)
						}
						peerMu.Unlock()
						if cooling {
							continue
						}
						if s.HasUserHash {
							e.expectED2KCallbackWithTTL(s.UserHash, fileHash, ed2kQueuedCallbackTTL)
						}
						if host, _, err := net.SplitHostPort(s.UDPAddr); err == nil {
							e.expectED2KIPCallback(host, fileHash, ed2kQueuedCallbackTTL)
						}
						e.expectED2KAnonCallback(fileHash, 2*time.Minute)
						_ = kad.RequestDirectCallbackWithOptions(s.UDPAddr, userHash, incomingPort, ourCrypt, s.UserHash, s.HasUserHash, s.CryptOptions)
						callbacksSent++
					}
				}
			}
			runKADLookup()
			ticker := time.NewTicker(ed2kKADQueryPeriod)
			defer ticker.Stop()
			for {
				select {
				case <-swarmCtx.Done():
					return
				case <-ticker.C:
					runKADLookup()
				}
			}
		}()
	}

	// 2. HTTP WebSeed workers (|s=http(s)://...|) downloading 9.28 MiB parts in parallel and verifying MD4!
	// Cap concurrent WebSeed workers and rotate across mirrors so dead mirrors fail over cleanly.
	var wsMu sync.Mutex
	wsCursor := 0
	nextWebSeed := func() string {
		wsMu.Lock()
		defer wsMu.Unlock()
		u := webSeeds[wsCursor%len(webSeeds)]
		wsCursor = (wsCursor + 1) % len(webSeeds)
		return u
	}
	wsWorkers := min(len(webSeeds), ed2kMaxWebSeedWorkers)
	for range wsWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 64*1024)
			for swarmCtx.Err() == nil {
				wsCtx, wsCancel := context.WithCancel(swarmCtx)
				partIdx, claimID, _, ok := claimPart(nil, wsCancel)
				if !ok {
					wsCancel()
					select {
					case <-swarmCtx.Done():
						return
					case <-time.After(500 * time.Millisecond):
						continue
					}
				}
				seedURL := nextWebSeed()
				t.ext.mu.Lock()
				t.ext.activePeers++
				t.ext.mu.Unlock()

				start, end := ed2k.PartRange(fileSize, partIdx)
				err := fetchED2KWebSeedPart(wsCtx, httpClient, seedURL, start, end, fileSize, buf, func(off int64, chunk []byte) error {
					return writeBlock(partIdx, claimID, off, chunk)
				})
				wsCancel()

				t.ext.mu.Lock()
				if t.ext.activePeers > 0 {
					t.ext.activePeers--
				}
				t.ext.mu.Unlock()

				finalizePart(partIdx, claimID, err == nil)
				if err != nil && swarmCtx.Err() == nil {
					backoff := 2 * time.Second
					if len(webSeeds) > 1 {
						backoff = 200 * time.Millisecond
					}
					select {
					case <-swarmCtx.Done():
						return
					case <-time.After(backoff):
					}
				}
			}
		}()
	}

	// 3. eD2K TCP Peer workers (with automatic RC4 protocol obfuscation + plaintext fallback)
	for range ed2kMaxPeerWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-swarmCtx.Done():
					return
				case peerSrc := <-peerQueue:
					t.ext.mu.Lock()
					t.ext.activePeers++
					t.ext.mu.Unlock()

					peerCtx, peerCancel := context.WithCancel(swarmCtx)
					activePart := -1
					var activeClaim uint64
					var peerBytes int64
					var peerQueued, peerNoFile, gotHashSet bool
					peerErr := ed2k.DownloadFromPeerSource(peerCtx, dial, peerSrc, userHash, incomingPort,
						buildPeerCallbacks(peerSrc.Addr, false, peerCancel, &activePart, &activeClaim, &peerBytes, &peerQueued, &peerNoFile, &gotHashSet))
					peerCancel()
					if activePart >= 0 {
						finalizePart(activePart, activeClaim, false)
					}

					t.ext.mu.Lock()
					if t.ext.activePeers > 0 {
						t.ext.activePeers--
					}
					t.ext.mu.Unlock()

					now := time.Now()
					var quickRetry time.Duration
					peerMu.Lock()
					delete(inFlightPeers, peerSrc.Addr)
					switch {
					case peerQueued:
						peerFailCount[peerSrc.Addr] = 0
						peerWasQueued[peerSrc.Addr] = true
						peerNextAskAt[peerSrc.Addr] = now.Add(ed2kQueuedReaskCooldown)
					case peerNoFile:
						peerFailCount[peerSrc.Addr] = 0
						peerWasQueued[peerSrc.Addr] = false
						peerNextAskAt[peerSrc.Addr] = now.Add(ed2kNoFileCooldown)
					case peerBytes > 0 || gotHashSet || peerErr == nil:
						peerFailCount[peerSrc.Addr] = 0
						peerWasQueued[peerSrc.Addr] = false
						quickRetry = 2 * time.Second
						if peerBytes == 0 && !gotHashSet {
							quickRetry = 5 * time.Second
						}
						peerNextAskAt[peerSrc.Addr] = now.Add(quickRetry)
					default:
						peerFailCount[peerSrc.Addr]++
						peerWasQueued[peerSrc.Addr] = false
						peerNextAskAt[peerSrc.Addr] = now.Add(ed2kPeerFailureBackoff(peerFailCount[peerSrc.Addr]))
					}
					peerMu.Unlock()

					// Re-enqueue productive peers after a short backoff while incomplete parts remain;
					// queued/no-file/unreachable peers respect their polite cooldown to avoid eMule bans.
					if swarmCtx.Err() == nil && quickRetry > 0 {
						wg.Add(1)
						go func(src ed2k.PeerSource, wait time.Duration) {
							defer wg.Done()
							select {
							case <-swarmCtx.Done():
							case <-time.After(wait):
								if swarmCtx.Err() == nil {
									enqueuePeerSources([]ed2k.PeerSource{src})
								}
							}
						}(peerSrc, quickRetry)
					}
				}
			}
		}()
	}

	wg.Wait()
	closeInbound()
	if fatalWriteErr != nil {
		return fatalWriteErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	coordMu.Lock()
	done := allPartsCompleteLocked()
	coordMu.Unlock()
	if !done {
		return errors.New("eD2K download interrupted before all parts verified")
	}
	if err := f.Sync(); err != nil {
		return err
	}
	t.ext.mu.Lock()
	t.ext.downloaded = fileSize
	t.ext.verified = true
	t.ext.activePeers = 0
	t.ext.mu.Unlock()
	log.Printf("[transfer-ed2k] completed id=%s path=%q size=%d", t.InfoHash[:12], relPath, fileSize)
	return nil
}

func fetchED2KWebSeedPart(ctx context.Context, client *http.Client, seedURL string, start, end, totalSize int64, buf []byte, onChunk func(offset int64, data []byte) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, seedURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end-1))
	req.Header.Set("User-Agent", "CloudTorrent/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// Accept 206 Partial Content, or 200 OK when the entire file fits in part 0!
	if resp.StatusCode == http.StatusPartialContent {
		if cr := resp.Header.Get("Content-Range"); cr != "" {
			crStart, crEnd, crTotal, ok := parseContentRangeBounds(cr)
			if !ok || crStart != start || crEnd < end-1 || (crTotal > 0 && totalSize > 0 && crTotal != totalSize) {
				return fmt.Errorf("unexpected webseed Content-Range %q", cr)
			}
		}
	} else if !(start == 0 && totalSize <= ed2k.PartSize && resp.StatusCode == http.StatusOK) {
		return fmt.Errorf("webseed HTTP %d", resp.StatusCode)
	}
	offset := start
	expected := end - start
	var received int64
	for received < expected {
		toRead := min(int64(len(buf)), expected-received)
		n, rErr := resp.Body.Read(buf[:toRead])
		if n > 0 {
			if err := onChunk(offset, buf[:n]); err != nil {
				return err
			}
			offset += int64(n)
			received += int64(n)
		}
		if rErr != nil {
			if rErr == io.EOF && received == expected {
				break
			}
			if rErr == io.EOF {
				return io.ErrUnexpectedEOF
			}
			return rErr
		}
	}
	return nil
}

func (e *Engine) ed2kServersForWorker(engineCancel chan struct{}) []ed2k.ServerEntry {
	if !e.lockIfActive(engineCancel) {
		return nil
	}
	var list []ed2k.ServerEntry
	if len(e.ed2kServers) == 0 {
		list = append([]ed2k.ServerEntry(nil), ed2k.DefaultBootstrapServers...)
	} else {
		e.sortED2KServersLocked()
		list = append([]ed2k.ServerEntry(nil), e.ed2kServers...)
	}
	e.mut.Unlock()
	return selectActiveED2KServers(list, time.Now())
}

// ED2KListenPort returns the TCP port currently bound for inbound eD2K peer seeding,
// or 0 when upload is disabled or the engine is closed.
func (e *Engine) ED2KListenPort() int {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.closed || e.client == nil {
		return 0
	}
	return e.ed2kPort
}

type rateLimitedReaderAt struct {
	ctx      context.Context
	fullPath string
	limiter  *rate.Limiter
}

func (r *rateLimitedReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if err := waitRateLimiter(r.ctx, r.limiter, len(p)); err != nil {
		return 0, err
	}
	linfo, lErr := os.Lstat(r.fullPath)
	if lErr != nil || !linfo.Mode().IsRegular() {
		return 0, errors.New("shared file unavailable")
	}
	f, err := os.Open(r.fullPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if info, sErr := f.Stat(); sErr != nil || !info.Mode().IsRegular() || !os.SameFile(linfo, info) {
		return 0, errors.New("shared file unavailable")
	}
	return f.ReadAt(p, off)
}

func (e *Engine) startED2KPeerListenerLocked() {
	e.ed2kPort = 0
	var ln net.Listener
	var err error
	preferredPort := 0
	if e.config.IncomingPort > 0 && e.config.IncomingPort < 65535 {
		preferredPort = e.config.IncomingPort + 1
		ln, err = net.Listen("tcp", fmt.Sprintf(":%d", preferredPort))
	}
	if ln == nil || err != nil {
		ln, err = net.Listen("tcp", ":0")
	}
	if err == nil && ln != nil {
		e.ed2kLn = ln
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
			e.ed2kPort = tcpAddr.Port
		}
	}

	// Start the persistent Kademlia v2 UDP node on the exact same port (TCP+UDP unified firewall rule).
	kadListen := ":0"
	if e.ed2kPort > 0 {
		kadListen = fmt.Sprintf(":%d", e.ed2kPort)
	} else if preferredPort > 0 {
		kadListen = fmt.Sprintf(":%d", preferredPort)
	}
	if kad, kErr := ed2k.StartKadNode(ed2k.KadNodeConfig{
		ID:         e.kadID,
		UserHash:   e.ed2kUserHash,
		ListenAddr: kadListen,
		TCPPort:    uint16(e.ed2kPort),
	}); kErr == nil {
		e.kadNode = kad
		cachedKad := loadKADNodeCache(e.cacheDir)
		if len(cachedKad) > 0 {
			kad.AddContacts(cachedKad)
			e.kadDigest = digestKADContacts(kad.ExportContacts(maxCachedKADContacts))
		}
	}

	e.ed2kCallbackMu.Lock()
	wakeCh := make(chan struct{}, 1)
	e.ed2kSrvWake = wakeCh
	e.ed2kCallbackMu.Unlock()

	engineCancel := e.cancel
	listenPort := uint16(e.ed2kPort)
	udpPort := uint16(e.kadNode.UDPPort())
	serverHash := e.ed2kUserHash

	e.ed2kWG.Add(1)
	go e.runED2KServerQueryCoordinator(engineCancel, serverHash, listenPort, wakeCh)

	if ln == nil {
		return
	}
	e.ed2kConnMu.Lock()
	e.ed2kConns = make(map[net.Conn]struct{})
	e.ed2kConnMu.Unlock()

	connSem := make(chan struct{}, 24)

	e.ed2kWG.Add(1)
	go func() {
		defer e.ed2kWG.Done()
		for {
			conn, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			select {
			case connSem <- struct{}{}:
			default:
				_ = conn.Close()
				continue
			}
			e.ed2kConnMu.Lock()
			if e.ed2kConns == nil {
				e.ed2kConnMu.Unlock()
				<-connSem
				_ = conn.Close()
				return
			}
			e.ed2kConns[conn] = struct{}{}
			e.ed2kConnMu.Unlock()

			e.ed2kWG.Add(1)
			go func(c net.Conn) {
				defer e.ed2kWG.Done()
				defer func() {
					<-connSem
					e.ed2kConnMu.Lock()
					delete(e.ed2kConns, c)
					e.ed2kConnMu.Unlock()
					_ = c.Close()
				}()

				connCtx, cancelConn := context.WithCancel(context.Background())
				defer cancelConn()
				go func() {
					select {
					case <-engineCancel:
						cancelConn()
						_ = c.Close()
					case <-connCtx.Done():
					}
				}()

				lookup := func(hash [16]byte) *ed2k.SharedFile {
					if !e.lockIfActive(engineCancel) {
						return nil
					}
					var matched *Torrent
					downloadDir := e.config.DownloadDirectory
					upLimiter := e.uploadLimiter
					canSeed := e.config.EnableUpload && e.config.EnableSeeding
					for _, t := range e.ts {
						if t.ext == nil || t.ext.protocol != ProtocolED2K {
							continue
						}
						if !t.Started || t.Review || t.Error != "" || !canSeed {
							continue
						}
						t.ext.mu.Lock()
						ok := t.ext.verified && t.ext.loaded && t.ext.ed2kHash == hash && t.ext.path != "" && t.ext.size > 0
						t.ext.mu.Unlock()
						if ok {
							matched = t
							break
						}
					}
					e.mut.Unlock()
					if matched == nil {
						return nil
					}
					matched.ext.mu.Lock()
					rel := matched.ext.path
					name := matched.ext.name
					size := matched.ext.size
					partHashes := append([][16]byte(nil), matched.ext.partHashes...)
					sources := append([]string(nil), matched.ext.sources...)
					matched.ext.mu.Unlock()

					if !validStateRelativePath(rel) {
						return nil
					}
					fullPath := filepath.Join(downloadDir, filepath.FromSlash(rel))
					if info, sErr := os.Stat(fullPath); sErr != nil || !info.Mode().IsRegular() || info.Size() != size {
						return nil
					}
					return &ed2k.SharedFile{
						Name:       name,
						Size:       size,
						Hash:       hash,
						PartHashes: partHashes,
						Sources:    sources,
						Reader: &rateLimitedReaderAt{
							ctx:      connCtx,
							fullPath: fullPath,
							limiter:  upLimiter,
						},
					}
				}

				onUpload := func(hash [16]byte, n int64) {
					if n <= 0 || !e.lockIfActive(engineCancel) {
						return
					}
					for _, t := range e.ts {
						if t.ext != nil && t.ext.protocol == ProtocolED2K {
							t.ext.mu.Lock()
							same := t.ext.ed2kHash == hash
							if same {
								t.ext.sessionUp += n
							}
							t.ext.mu.Unlock()
							if same {
								break
							}
						}
					}
					e.mut.Unlock()
				}

				matchInboundHooks := func(wrapped net.Conn, remoteHash [16]byte) (remoteIP string, targetHooks []*ed2kTransferHook, anonHooks []*ed2kTransferHook, fallbackHooks []*ed2kTransferHook) {
					if wrapped != nil && wrapped.RemoteAddr() != nil {
						if host, _, err := net.SplitHostPort(wrapped.RemoteAddr().String()); err == nil {
							remoteIP = net.ParseIP(host).String()
						}
					}
					now := time.Now()
					type timedHook struct {
						hook *ed2kTransferHook
						exp  time.Time
					}
					seen := make(map[[16]byte]bool)
					collectExpected := func(m map[[16]byte]time.Time) []timedHook {
						var list []timedHook
						for fh, exp := range m {
							if !now.Before(exp) {
								delete(m, fh)
								continue
							}
							if seen[fh] {
								continue
							}
							if h := e.ed2kActiveHooks[fh]; h != nil {
								list = append(list, timedHook{hook: h, exp: exp})
								seen[fh] = true
							}
						}
						sort.Slice(list, func(i, j int) bool {
							return list[i].exp.After(list[j].exp)
						})
						return list
					}

					e.ed2kCallbackMu.Lock()
					if files, ok := e.ed2kExpectedCB[remoteHash]; ok {
						for _, p := range collectExpected(files) {
							targetHooks = append(targetHooks, p.hook)
						}
						if len(files) == 0 {
							delete(e.ed2kExpectedCB, remoteHash)
						}
					}
					if remoteIP != "" && remoteIP != "<nil>" {
						if files, ok := e.ed2kExpectedIPCB[remoteIP]; ok {
							for _, p := range collectExpected(files) {
								targetHooks = append(targetHooks, p.hook)
							}
							if len(files) == 0 {
								delete(e.ed2kExpectedIPCB, remoteIP)
							}
						}
					}
					if len(e.ed2kActiveHooks) > 0 {
						for _, p := range collectExpected(e.ed2kExpectedAnonCB) {
							anonHooks = append(anonHooks, p.hook)
						}
						for fh, h := range e.ed2kActiveHooks {
							if !seen[fh] {
								fallbackHooks = append(fallbackHooks, h)
							}
						}
					}
					e.ed2kCallbackMu.Unlock()
					return remoteIP, targetHooks, anonHooks, fallbackHooks
				}

				onCallbackPeer := func(wrapped net.Conn, remoteHash [16]byte) bool {
					if kad := e.KADNode(); kad != nil && wrapped != nil {
						if ra, ok := wrapped.RemoteAddr().(*net.TCPAddr); ok && ra != nil {
							if _, _, pub := isPublicUDPEndpoint(ra.IP.String(), max(ra.Port, 1)); pub {
								kad.MarkTCPReachable()
							}
						}
					}
					remoteIP, targetHooks, anonHooks, fallbackHooks := matchInboundHooks(wrapped, remoteHash)
					if e.isKnownED2KServerIP(engineCancel, remoteIP) {
						// Known eD2K servers connect back after OP_LOGINREQUEST solely to verify
						// our HighID TCP port; ServePeerConnWithOptions already replied OP_HELLOANSWER.
						return false
					}
					if len(targetHooks) > 0 {
						log.Printf("[transfer-ed2k] inbound callback matched peer=%v (%d candidate file(s))", wrapped.RemoteAddr(), len(targetHooks))
						for _, h := range targetHooks {
							if h.handleInboundPeer(wrapped, remoteHash, false) {
								return true
							}
						}
					}
					if len(anonHooks) > 0 {
						log.Printf("[transfer-ed2k] inbound anonymous callback peer=%v routed to %d pending file(s)", wrapped.RemoteAddr(), len(anonHooks))
						for _, h := range anonHooks {
							if h.handleInboundPeer(wrapped, remoteHash, false) {
								return true
							}
						}
					}
					// If we are not seeding, any remaining inbound peer can be tried against
					// active eD2K downloads.
					if len(fallbackHooks) > 0 && e.lockIfActive(engineCancel) {
						canSeed := e.config.EnableUpload && e.config.EnableSeeding
						e.mut.Unlock()
						if !canSeed {
							log.Printf("[transfer-ed2k] inbound peer=%v routed to active download", wrapped.RemoteAddr())
							for _, h := range fallbackHooks {
								if h.handleInboundPeer(wrapped, remoteHash, false) {
									break
								}
							}
							return true
						}
					}
					return len(targetHooks) > 0 || len(anonHooks) > 0
				}

				onUploadAccepted := func(wrapped net.Conn, remoteHash [16]byte) bool {
					remoteIP, targetHooks, anonHooks, fallbackHooks := matchInboundHooks(wrapped, remoteHash)
					if e.isKnownED2KServerIP(engineCancel, remoteIP) {
						return false
					}
					for _, h := range targetHooks {
						if h.handleInboundPeer(wrapped, remoteHash, true) {
							return true
						}
					}
					for _, h := range anonHooks {
						if h.handleInboundPeer(wrapped, remoteHash, true) {
							return true
						}
					}
					for _, h := range fallbackHooks {
						if h.handleInboundPeer(wrapped, remoteHash, true) {
							return true
						}
					}
					return false
				}

				ed2k.ServePeerConnWithOptions(c, serverHash, listenPort, ed2k.PeerServerOptions{
					ClientID:         e.ed2kPublicClientID(),
					UDPPort:          udpPort,
					Lookup:           lookup,
					OnUpload:         onUpload,
					OnCallbackPeer:   onCallbackPeer,
					OnUploadAccepted: onUploadAccepted,
					OnKadFWTCPCheckAck: func() {
						if kad := e.KADNode(); kad != nil {
							kad.MarkTCPReachable()
						}
					},
				})
			}(conn)
		}
	}()
}

func (e *Engine) stopED2KPeerListenerLocked() {
	if e.kadNode != nil {
		_ = e.kadNode.Close()
		e.kadNode = nil
	}
	if e.ed2kLn != nil {
		_ = e.ed2kLn.Close()
		e.ed2kLn = nil
	}
	e.ed2kPort = 0
	e.ed2kConnMu.Lock()
	for c := range e.ed2kConns {
		_ = c.Close()
	}
	e.ed2kConns = nil
	e.ed2kConnMu.Unlock()
	e.ed2kCallbackMu.Lock()
	clear(e.ed2kActiveHooks)
	clear(e.ed2kExpectedCB)
	clear(e.ed2kExpectedIPCB)
	clear(e.ed2kExpectedAnonCB)
	e.ed2kSrvWake = nil
	e.ed2kCallbackMu.Unlock()
}

// runED2KServerQueryCoordinator batches eD2K server TCP + UDP source lookups across all
// active eD2K transfers so concurrent downloads share a single login session per server
// (preventing HighID->LowID downgrades or server throttling on multi-file queues).
func (e *Engine) runED2KServerQueryCoordinator(engineCancel chan struct{}, userHash [16]byte, incomingPort uint16, wakeCh <-chan struct{}) {
	defer e.ed2kWG.Done()
	coordCtx, coordCancel := context.WithCancel(context.Background())
	defer coordCancel()
	go func() {
		select {
		case <-engineCancel:
			coordCancel()
		case <-coordCtx.Done():
		}
	}()

	serverCursor := 0
	queryAllActive := func() {
		if coordCtx.Err() != nil {
			return
		}
		e.ed2kCallbackMu.Lock()
		if len(e.ed2kActiveHooks) == 0 {
			e.ed2kCallbackMu.Unlock()
			return
		}
		queries := make([]ed2k.SourceQuery, 0, len(e.ed2kActiveHooks))
		callbacks := make(map[[16]byte]func([]ed2k.PeerSource), len(e.ed2kActiveHooks))
		for fh, h := range e.ed2kActiveHooks {
			if h == nil || h.fileSize <= 0 {
				continue
			}
			queries = append(queries, ed2k.SourceQuery{Hash: fh, Size: h.fileSize})
			if h.onServerSources != nil {
				callbacks[fh] = h.onServerSources
			}
		}
		e.ed2kCallbackMu.Unlock()
		if len(queries) == 0 {
			return
		}

		allServers := e.ed2kServersForWorker(engineCancel)
		if len(allServers) == 0 {
			return
		}
		const maxServersPerPass = 12
		servers := allServers
		if len(allServers) > maxServersPerPass {
			batch := make([]ed2k.ServerEntry, 0, maxServersPerPass)
			for i := range maxServersPerPass {
				batch = append(batch, allServers[(serverCursor+i)%len(allServers)])
			}
			serverCursor = (serverCursor + maxServersPerPass) % len(allServers)
			servers = batch
		}
		dial := e.dialContext()
		var qwg sync.WaitGroup
		sem := make(chan struct{}, 3)
		for _, srv := range servers {
			if coordCtx.Err() != nil {
				break
			}
			qwg.Add(1)
			go func(addr string) {
				defer qwg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-coordCtx.Done():
					return
				}
				qCtx, qCancel := context.WithTimeout(coordCtx, 4*time.Second)
				if res, err := ed2k.QueryServerSourcesUDP(qCtx, dial, addr, queries); err == nil {
					for fh, peers := range res {
						if len(peers) == 0 {
							continue
						}
						if cb := callbacks[fh]; cb != nil {
							srcs := make([]ed2k.PeerSource, 0, len(peers))
							for _, a := range peers {
								if a != "" {
									srcs = append(srcs, ed2k.PeerSource{Addr: a})
								}
							}
							cb(srcs)
						}
					}
				}
				qCancel()
				if coordCtx.Err() != nil {
					return
				}
				tCtx, tCancel := context.WithTimeout(coordCtx, 15*time.Second)
				res, err := ed2k.QueryServerSourcesRichTCP(tCtx, dial, addr, userHash, incomingPort, queries, func(fh [16]byte, src ed2k.PeerSource) {
					if src.HasUserHash {
						e.expectED2KCallbackWithTTL(src.UserHash, fh, 10*time.Minute)
					}
					e.expectED2KAnonCallback(fh, 2*time.Minute)
				})
				tCancel()
				if err == nil && res != nil {
					e.recordED2KServerOutcome(engineCancel, addr, true, res.RTT, res.HighID)
					if res.HighID {
						e.recordED2KClientID(engineCancel, res.ClientID)
					} else if res.ReportedIP != nil {
						if kad := e.KADNode(); kad != nil {
							kad.SetExternalIP(res.ReportedIP)
						}
					}
					for fh, peers := range res.Sources {
						if len(peers) == 0 {
							continue
						}
						if cb := callbacks[fh]; cb != nil {
							cb(peers)
						}
					}
				} else if coordCtx.Err() == nil {
					e.recordED2KServerOutcome(engineCancel, addr, false, 0, false)
				}
			}(srv.Addr)
		}
		qwg.Wait()
	}

	ticker := time.NewTicker(ed2kServerQueryPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-coordCtx.Done():
			return
		case <-wakeCh:
			// Coalesce bursts (e.g. startup restore or batch enqueue) into one batched server pass.
			timer := time.NewTimer(150 * time.Millisecond)
			select {
			case <-coordCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			// Drain any extra wake signals received during the debounce window.
			select {
			case <-wakeCh:
			default:
			}
			queryAllActive()
		case <-ticker.C:
			queryAllActive()
		}
	}
}
