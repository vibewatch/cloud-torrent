package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jpillora/cloud-torrent/internal/ed2k"
	"golang.org/x/time/rate"
)

const (
	ed2kMaxPeerWorkers = 6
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
		resp, err := e.externalHTTPClient().Do(req)
		if err != nil {
			return "", fmt.Errorf("download server.met: %w", err)
		}
		data, rErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if rErr != nil {
			return "", fmt.Errorf("read server.met: %w", rErr)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("download server.met: HTTP %d", resp.StatusCode)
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
	if existing, ok := e.ts[id]; ok && existing.ext != nil && existing.ext.protocol == ProtocolED2K {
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
		_ = e.saveLocked()
		return id, nil
	}
	if _, err := e.lookupIdentityLocked(id); err != nil {
		return "", err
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
		if s != "" && !seen[s] {
			seen[s] = true
			existing = append(existing, s)
		}
	}
	return existing
}

func (e *Engine) runED2KTransfer(ctx context.Context, t *Torrent, downloadDir string, limiter *rate.Limiter) error {
	dial := e.dialContext()
	httpClient := e.externalHTTPClient()
	engineCancel := e.cancel

	t.ext.mu.Lock()
	relPath := t.ext.path
	fileSize := t.ext.size
	fileHash := t.ext.ed2kHash
	t.ext.mu.Unlock()

	if relPath == "" || !validStateRelativePath(relPath) || fileSize <= 0 {
		return errors.New("invalid eD2K target file metadata")
	}
	fullPath := filepath.Join(downloadDir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0750); err != nil {
		return fmt.Errorf("prepare download directory: %w", err)
	}
	f, err := os.OpenFile(fullPath, os.O_CREATE|os.O_RDWR, 0640)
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
	// partState: 0 = pending, 1 = claimed by worker, 2 = verified complete
	var coordMu sync.Mutex
	partState := make([]int, totalParts)
	partBytes := make([]int64, totalParts)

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

	finalizePart := func(partIdx int, downloadedOK bool) {
		if !downloadedOK {
			coordMu.Lock()
			partState[partIdx] = 0
			partBytes[partIdx] = 0
			sum := recomputeDownloadedLocked()
			coordMu.Unlock()
			t.ext.mu.Lock()
			t.ext.downloaded = sum
			t.ext.mu.Unlock()
			return
		}

		// Verify MD4 of this part if partHashes are known!
		t.ext.mu.Lock()
		var expectedHash [16]byte
		hasExpected := len(t.ext.partHashes) == totalParts
		if hasExpected {
			expectedHash = t.ext.partHashes[partIdx]
		}
		t.ext.mu.Unlock()

		if hasExpected {
			ok, vErr := ed2k.VerifyPartReader(f, fileSize, partIdx, expectedHash)
			if vErr != nil || !ok {
				log.Printf("[transfer-ed2k] corrupt part %d/%d on id=%s; re-queueing", partIdx+1, totalParts, t.InfoHash[:12])
				coordMu.Lock()
				partState[partIdx] = 0
				partBytes[partIdx] = 0
				sum := recomputeDownloadedLocked()
				coordMu.Unlock()
				t.ext.mu.Lock()
				t.ext.downloaded = sum
				t.ext.mu.Unlock()
				return
			}
		}

		coordMu.Lock()
		partState[partIdx] = 2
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
			// If multi-part file finished purely via HTTP webseeds without receiving OP_HASHSETANSWER,
			// verify the full root eD2K MD4 digest across all parts before marking complete!
			if !hasExpected {
				if _, err := f.Seek(0, io.SeekStart); err != nil {
					setFatalWrite(err)
					return
				}
				computedRoot, dataHashes, _, hErr := ed2k.ComputeHashes(io.NewSectionReader(f, 0, fileSize), fileSize)
				if hErr != nil || computedRoot != fileHash {
					log.Printf("[transfer-ed2k] full root MD4 mismatch on id=%s; resetting parts", t.InfoHash[:12])
					coordMu.Lock()
					for i := range partState {
						partState[i] = 0
						partBytes[i] = 0
					}
					coordMu.Unlock()
					t.ext.mu.Lock()
					t.ext.downloaded = 0
					clear(t.ext.completedSegs)
					t.ext.mu.Unlock()
					return
				}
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

	claimPart := func(peerBitmap []bool) (int, []ed2k.BlockRange, bool) {
		coordMu.Lock()
		defer coordMu.Unlock()
		for i := range totalParts {
			if partState[i] == 0 && (peerBitmap == nil || (i < len(peerBitmap) && peerBitmap[i])) {
				partState[i] = 1
				partBytes[i] = 0
				start, end := ed2k.PartRange(fileSize, i)
				var blocks []ed2k.BlockRange
				for off := start; off < end; off += ed2k.BlockSize {
					blocks = append(blocks, ed2k.BlockRange{Start: off, End: min(off+ed2k.BlockSize, end)})
				}
				return i, blocks, true
			}
		}
		return 0, nil, false
	}

	writeBlock := func(partIdx int, offset int64, data []byte) error {
		if err := waitRateLimiter(swarmCtx, limiter, len(data)); err != nil {
			return err
		}
		if _, err := f.WriteAt(data, offset); err != nil {
			wErr := fmt.Errorf("write downloaded data: %w", err)
			setFatalWrite(wErr)
			return wErr
		}
		coordMu.Lock()
		partBytes[partIdx] += int64(len(data))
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
		queryOnce := func() {
			servers := e.ED2KServers()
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
					tCtx, tCancel := context.WithTimeout(swarmCtx, 5*time.Second)
					if res, err := ed2k.QueryServerSourcesTCP(tCtx, dial, addr, userHash, uint16(e.config.IncomingPort), queries); err == nil {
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
	for _, wsURL := range webSeeds {
		wg.Add(1)
		go func(seedURL string) {
			defer wg.Done()
			buf := make([]byte, 64*1024)
			for swarmCtx.Err() == nil {
				partIdx, _, ok := claimPart(nil)
				if !ok {
					select {
					case <-swarmCtx.Done():
						return
					case <-time.After(500 * time.Millisecond):
						continue
					}
				}
				t.ext.mu.Lock()
				t.ext.activePeers++
				t.ext.mu.Unlock()

				start, end := ed2k.PartRange(fileSize, partIdx)
				err := fetchED2KWebSeedPart(swarmCtx, httpClient, seedURL, start, end, buf, func(off int64, chunk []byte) error {
					return writeBlock(partIdx, off, chunk)
				})

				t.ext.mu.Lock()
				if t.ext.activePeers > 0 {
					t.ext.activePeers--
				}
				t.ext.mu.Unlock()

				finalizePart(partIdx, err == nil)
				if err != nil && swarmCtx.Err() == nil {
					select {
					case <-swarmCtx.Done():
						return
					case <-time.After(2 * time.Second):
					}
				}
			}
		}(wsURL)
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

					activePart := -1
					_ = ed2k.DownloadFromPeer(swarmCtx, dial, peerAddr, userHash, uint16(e.config.IncomingPort), ed2k.PeerCallbacks{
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
							e.saveCheckpointIfActive(t, engineCancel)
							return nil
						},
						OnSources: enqueuePeers,
						ClaimPart: func(peerBitmap []bool) (int, []ed2k.BlockRange, bool) {
							idx, blocks, ok := claimPart(peerBitmap)
							if ok {
								activePart = idx
							}
							return idx, blocks, ok
						},
						ReleasePart: func(partIndex int, completed bool) {
							activePart = -1
							finalizePart(partIndex, completed)
						},
						OnBlockData: func(offset int64, data []byte) error {
							pIdx := activePart
							if pIdx < 0 {
								pIdx = int(offset / ed2k.PartSize)
							}
							return writeBlock(pIdx, offset, data)
						},
					})
					if activePart >= 0 {
						finalizePart(activePart, false)
					}

					t.ext.mu.Lock()
					if t.ext.activePeers > 0 {
						t.ext.activePeers--
					}
					t.ext.mu.Unlock()

					peerMu.Lock()
					delete(inFlightPeers, peerAddr)
					peerMu.Unlock()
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

func fetchED2KWebSeedPart(ctx context.Context, client *http.Client, seedURL string, start, end int64, buf []byte, onChunk func(offset int64, data []byte) error) error {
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
	if resp.StatusCode != http.StatusPartialContent && !(start == 0 && resp.StatusCode == http.StatusOK) {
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
