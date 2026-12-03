package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jpillora/cloud-torrent/internal/ed2k"
	"golang.org/x/time/rate"
)

const (
	ed2kMaxPeerWorkers    = 6
	ed2kMaxWebSeedWorkers = 4
	ed2kMaxKnownSources   = 512
)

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

	if info, err := f.Stat(); err == nil && info.Size() != fileSize {
		if err := f.Truncate(fileSize); err != nil {
			return fmt.Errorf("allocate destination file: %w", err)
		}
	}

	totalParts := ed2k.DataPartCount(fileSize)
	// partState: 0 = pending, 1 = claimed by worker, 2 = downloaded
	var coordMu sync.Mutex
	partState := make([]int, totalParts)
	partVerified := make([]bool, totalParts)
	partBytes := make([]int64, totalParts)
	partClaimID := make([]uint64, totalParts)
	partLastActive := make([]time.Time, totalParts)
	partCancel := make([]context.CancelFunc, totalParts)
	var nextClaimSeq uint64

	// Re-verify any previously completed parts on disk before starting network workers.
	t.ext.mu.Lock()
	knownHashes := append([][16]byte(nil), t.ext.partHashes...)
	prevCompleted := make(map[int]bool, len(t.ext.completedSegs))
	for k, v := range t.ext.completedSegs {
		prevCompleted[k] = v
	}
	t.ext.mu.Unlock()

	if len(knownHashes) == totalParts {
		var verifiedBytes int64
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
				verifiedBytes += partBytes[i]
			} else {
				t.ext.mu.Lock()
				delete(t.ext.completedSegs, i)
				t.ext.mu.Unlock()
			}
		}
		t.ext.mu.Lock()
		t.ext.downloaded = verifiedBytes
		t.ext.mu.Unlock()
		if verifiedBytes == fileSize {
			t.ext.mu.Lock()
			t.ext.verified = true
			t.ext.activePeers = 0
			t.ext.mu.Unlock()
			return nil
		}
	} else if len(prevCompleted) > 0 {
		t.ext.mu.Lock()
		clear(t.ext.completedSegs)
		t.ext.downloaded = 0
		t.ext.mu.Unlock()
	}

	userHash := ed2k.NewUserHash()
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
				partBytes[idx] = 0
				sum := recomputeDownloadedLocked()
				coordMu.Unlock()
				t.ext.mu.Lock()
				delete(t.ext.completedSegs, idx)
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
			partBytes[partIdx] = 0
			sum := recomputeDownloadedLocked()
			coordMu.Unlock()
			t.ext.mu.Lock()
			t.ext.downloaded = sum
			t.ext.mu.Unlock()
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
					partBytes[partIdx] = 0
					sum := recomputeDownloadedLocked()
					coordMu.Unlock()
					t.ext.mu.Lock()
					t.ext.downloaded = sum
					t.ext.mu.Unlock()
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
		s, end := ed2k.PartRange(fileSize, partIdx)
		partBytes[partIdx] = end - s
		sum := recomputeDownloadedLocked()
		doneAll := allPartsCompleteLocked()
		coordMu.Unlock()

		t.ext.mu.Lock()
		t.ext.downloaded = sum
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
						partBytes[i] = 0
					}
					coordMu.Unlock()
					t.ext.mu.Lock()
					t.ext.downloaded = 0
					clear(t.ext.completedSegs)
					t.ext.mu.Unlock()
					return
				}
				coordMu.Lock()
				for i := range totalParts {
					partVerified[i] = true
				}
				coordMu.Unlock()
				t.ext.mu.Lock()
				t.ext.partHashes = dataHashes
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

	buildPartBlocks := func(partIdx int) []ed2k.BlockRange {
		start, end := ed2k.PartRange(fileSize, partIdx)
		var blocks []ed2k.BlockRange
		for off := start; off < end; off += ed2k.BlockSize {
			blocks = append(blocks, ed2k.BlockRange{Start: off, End: min(off+ed2k.BlockSize, end)})
		}
		return blocks
	}

	claimPart := func(peerBitmap []bool, workerCancel context.CancelFunc) (int, uint64, []ed2k.BlockRange, bool) {
		coordMu.Lock()
		defer coordMu.Unlock()
		now := time.Now()
		for i := range totalParts {
			if partState[i] == 0 && (peerBitmap == nil || (i < len(peerBitmap) && peerBitmap[i])) {
				nextClaimSeq++
				partState[i] = 1
				partBytes[i] = 0
				partClaimID[i] = nextClaimSeq
				partLastActive[i] = now
				partCancel[i] = workerCancel
				return i, nextClaimSeq, buildPartBlocks(i), true
			}
		}
		for i := range totalParts {
			if partState[i] == 1 && (peerBitmap == nil || (i < len(peerBitmap) && peerBitmap[i])) &&
				!partLastActive[i].IsZero() && now.Sub(partLastActive[i]) > 8*time.Second {
				if prevCancel := partCancel[i]; prevCancel != nil {
					prevCancel()
				}
				nextClaimSeq++
				partBytes[i] = 0
				partClaimID[i] = nextClaimSeq
				partLastActive[i] = now
				partCancel[i] = workerCancel
				return i, nextClaimSeq, buildPartBlocks(i), true
			}
		}
		return 0, 0, nil, false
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
		partBytes[partIdx] += int64(len(data))
		partLastActive[partIdx] = time.Now()
		sum := recomputeDownloadedLocked()
		coordMu.Unlock()
		t.ext.mu.Lock()
		t.ext.downloaded = sum
		t.ext.sessionDown += int64(len(data))
		t.ext.mu.Unlock()
		return nil
	}

	// Peer queue & deduplication
	peerQueue := make(chan string, 256)
	var peerMu sync.Mutex
	inFlightPeers := make(map[string]bool)
	enqueuePeers := func(addrs []string) {
		if len(addrs) == 0 {
			return
		}
		t.ext.mu.Lock()
		t.ext.sources = mergeUniqueStrings(t.ext.sources, addrs)
		totalKnown := len(t.ext.sources) + len(t.ext.webSeeds)
		t.ext.totalPeers = totalKnown
		t.ext.mu.Unlock()

		peerMu.Lock()
		defer peerMu.Unlock()
		for _, addr := range addrs {
			if addr == "" || inFlightPeers[addr] {
				continue
			}
			select {
			case peerQueue <- addr:
				inFlightPeers[addr] = true
			default:
			}
		}
	}

	t.ext.mu.Lock()
	initialSources := append([]string(nil), t.ext.sources...)
	webSeeds := append([]string(nil), t.ext.webSeeds...)
	t.ext.mu.Unlock()
	enqueuePeers(initialSources)

	var wg sync.WaitGroup

	// 1. Background eD2K server TCP + UDP source lookup loop (every 45s while active).
	wg.Add(1)
	go func() {
		defer wg.Done()
		serverCursor := 0
		queryOnce := func() {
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
			queries := []ed2k.SourceQuery{{Hash: fileHash, Size: fileSize}}
			var qwg sync.WaitGroup
			sem := make(chan struct{}, 3)
			for _, srv := range servers {
				if swarmCtx.Err() != nil {
					break
				}
				qwg.Add(1)
				go func(addr string) {
					defer qwg.Done()
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-swarmCtx.Done():
						return
					}
					qCtx, qCancel := context.WithTimeout(swarmCtx, 4*time.Second)
					if res, err := ed2k.QueryServerSourcesUDP(qCtx, dial, addr, queries); err == nil {
						if peers := res[fileHash]; len(peers) > 0 {
							enqueuePeers(peers)
						}
					}
					qCancel()
					if swarmCtx.Err() != nil {
						return
					}
					tCtx, tCancel := context.WithTimeout(swarmCtx, 12*time.Second)
					if res, err := ed2k.QueryServerSourcesTCP(tCtx, dial, addr, userHash, incomingPort, queries); err == nil {
						if peers := res[fileHash]; len(peers) > 0 {
							enqueuePeers(peers)
						}
					}
					tCancel()
				}(srv.Addr)
			}
			qwg.Wait()
		}
		queryOnce()
		ticker := time.NewTicker(45 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-swarmCtx.Done():
				return
			case <-ticker.C:
				t.ext.mu.Lock()
				requeue := append([]string(nil), t.ext.sources...)
				t.ext.mu.Unlock()
				enqueuePeers(requeue)
				queryOnce()
			}
		}
	}()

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

	// 3. eD2K TCP Peer workers
	for range ed2kMaxPeerWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-swarmCtx.Done():
					return
				case peerAddr := <-peerQueue:
					t.ext.mu.Lock()
					t.ext.activePeers++
					t.ext.mu.Unlock()

					peerCtx, peerCancel := context.WithCancel(swarmCtx)
					activePart := -1
					var activeClaim uint64
					var peerBytes int64
					_ = ed2k.DownloadFromPeer(peerCtx, dial, peerAddr, userHash, incomingPort, ed2k.PeerCallbacks{
						FileHash: fileHash,
						FileSize: fileSize,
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
							t.ext.mu.Lock()
							t.ext.partHashes = verified
							t.ext.mu.Unlock()
							verifyCompletedUncheckedParts(verified)
							e.saveCheckpointIfActive(t, engineCancel)
							return nil
						},
						OnSources: enqueuePeers,
						ClaimPart: func(peerBitmap []bool) (int, []ed2k.BlockRange, bool) {
							idx, cid, blocks, ok := claimPart(peerBitmap, peerCancel)
							if ok {
								activePart = idx
								activeClaim = cid
							}
							return idx, blocks, ok
						},
						ReleasePart: func(partIndex int, completed bool) {
							cid := activeClaim
							activePart = -1
							activeClaim = 0
							finalizePart(partIndex, cid, completed)
						},
						OnBlockData: func(offset int64, data []byte) error {
							pIdx := activePart
							if pIdx < 0 {
								pIdx = int(offset / ed2k.PartSize)
							}
							peerBytes += int64(len(data))
							return writeBlock(pIdx, activeClaim, offset, data)
						},
					})
					peerCancel()
					if activePart >= 0 {
						finalizePart(activePart, activeClaim, false)
					}

					t.ext.mu.Lock()
					if t.ext.activePeers > 0 {
						t.ext.activePeers--
					}
					t.ext.mu.Unlock()

					peerMu.Lock()
					delete(inFlightPeers, peerAddr)
					peerMu.Unlock()

					// Re-enqueue productive peers after a short backoff while incomplete parts remain;
					// unreachable/idle peers wait for the periodic 45s source-refresh cycle.
					if swarmCtx.Err() == nil && peerBytes > 0 {
						wg.Add(1)
						go func(addr string) {
							defer wg.Done()
							select {
							case <-swarmCtx.Done():
							case <-time.After(2 * time.Second):
								if swarmCtx.Err() == nil {
									enqueuePeers([]string{addr})
								}
							}
						}(peerAddr)
					}
				}
			}
		}()
	}

	wg.Wait()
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
	defer e.mut.Unlock()
	if len(e.ed2kServers) == 0 {
		return append([]ed2k.ServerEntry(nil), ed2k.DefaultBootstrapServers...)
	}
	return append([]ed2k.ServerEntry(nil), e.ed2kServers...)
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
	if !e.config.EnableUpload {
		return
	}
	var ln net.Listener
	var err error
	if e.config.IncomingPort > 0 && e.config.IncomingPort < 65535 {
		ln, err = net.Listen("tcp", fmt.Sprintf(":%d", e.config.IncomingPort+1))
	}
	if ln == nil || err != nil {
		ln, err = net.Listen("tcp", ":0")
	}
	if err != nil || ln == nil {
		return
	}
	e.ed2kLn = ln
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
		e.ed2kPort = tcpAddr.Port
	}
	e.ed2kConnMu.Lock()
	e.ed2kConns = make(map[net.Conn]struct{})
	e.ed2kConnMu.Unlock()

	engineCancel := e.cancel
	listenPort := uint16(e.ed2kPort)
	serverHash := ed2k.NewUserHash()
	connSem := make(chan struct{}, 16)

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

				ed2k.ServePeerConn(c, serverHash, listenPort, lookup, onUpload)
			}(conn)
		}
	}()
}

func (e *Engine) stopED2KPeerListenerLocked() {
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
}
