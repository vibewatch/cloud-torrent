package engine

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jpillora/cloud-torrent/internal/ed2k"
	"golang.org/x/time/rate"
)

const (
	httpSegmentSize     int64 = 4 << 20   // 4 MiB segments for parallel Range downloads
	httpMaxRangeWorkers       = 4
	MaxHTTPFileSize     int64 = 512 << 30 // 512 GiB upper bound (<= 131,072 segments) to prevent sparse/OOM bombs
)

var (
	errHTTPRangeReset   = errors.New("remote file changed or server rejected byte ranges")
	errHTTPExpiredFinal = errors.New("redirected download URL expired")
)

// HTTPAddOptions extends AddOptions with optional pre-probed HTTP response metadata
// (used when POST /api/url sniffs headers before deciding between .torrent and direct HTTP).
type HTTPAddOptions struct {
	AddOptions
	FinalURL      string
	Filename      string
	ContentType   string
	Size          int64
	ETag          string
	AcceptRanges  bool
	MetadataKnown bool
}

// NormalizeHTTPURL validates and canonicalizes an HTTP(S) download URL.
func NormalizeHTTPURL(raw string) (id string, canonical string, parsed *url.URL, err error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", nil, errors.New("invalid HTTP(S) download URL")
	}
	if u.User != nil {
		return "", "", nil, errors.New("URLs with embedded credentials are not supported")
	}
	u.Fragment = ""
	canonical = u.String()
	sum := sha1.Sum([]byte("http-file\x00" + canonical))
	return hex.EncodeToString(sum[:]), canonical, u, nil
}

// NewHTTP adds a direct HTTP/HTTPS file download to the engine.
func (e *Engine) NewHTTP(rawURL string) (string, error) {
	return e.NewHTTPWithOptions(rawURL, HTTPAddOptions{})
}

// NewHTTPWithOptions adds a direct HTTP/HTTPS file download with optional review or pre-probed metadata.
func (e *Engine) NewHTTPWithOptions(rawURL string, opts HTTPAddOptions) (string, error) {
	if opts.Size > MaxHTTPFileSize {
		return "", fmt.Errorf("HTTP download size %d exceeds maximum supported limit (%d GiB)", opts.Size, MaxHTTPFileSize>>30)
	}
	id, canonical, u, err := NormalizeHTTPURL(rawURL)
	if err != nil {
		return "", err
	}
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil || e.closed {
		return "", errors.New("engine is not configured")
	}
	if existing, ok := e.ts[id]; ok {
		if existing.ext == nil || existing.ext.protocol != ProtocolHTTP {
			return "", fmt.Errorf("transfer identity %s conflicts with an existing %s transfer", id, existing.Protocol)
		}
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
			_ = e.saveLocked()
			e.scheduleLocked(true)
		}
		return id, nil
	}
	if bt, err := e.lookupIdentityLocked(id); err != nil {
		return "", err
	} else if bt != nil {
		return "", fmt.Errorf("transfer identity %s conflicts with an existing torrent", id)
	}

	guessedName := deriveHTTPFilename(opts.Filename, opts.ContentType, opts.FinalURL, u, id)
	loaded := opts.MetadataKnown
	var relPath string
	if loaded {
		relPath = e.uniqueTransferPathLocked(guessedName, id)
	}

	ext := &externalTransfer{
		protocol:      ProtocolHTTP,
		uri:           canonical,
		finalURL:      opts.FinalURL,
		path:          relPath,
		name:          guessedName,
		size:          max(opts.Size, 0),
		loaded:        loaded,
		sizeKnown:     loaded && opts.Size > 0,
		etag:          strongETag(opts.ETag),
		acceptRanges:  opts.AcceptRanges,
		probedAt:      timeNowIf(loaded),
		completedSegs: make(map[int]bool),
		totalPeers:    1,
	}
	if relPath != "" {
		ext.name = relPath
	}

	t := &Torrent{
		InfoHash:      id,
		Protocol:      ProtocolHTTP,
		Started:       e.config.AutoStart && !opts.Review,
		Review:        opts.Review,
		allFiles:      true,
		selected:      make(map[string]bool),
		metadataReady: loaded,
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
	log.Printf("[transfer-http] added id=%s name=%q size=%d review=%v", id[:12], ext.name, ext.size, opts.Review)
	return id, nil
}

func deriveHTTPFilename(headerName, contentType, finalURL string, origURL *url.URL, id string) string {
	candidates := []string{headerName}
	if finalURL != "" {
		if fu, err := url.Parse(finalURL); err == nil {
			if unescaped, uErr := url.PathUnescape(path.Base(fu.Path)); uErr == nil {
				candidates = append(candidates, unescaped)
			}
			candidates = append(candidates, path.Base(fu.Path))
		}
	}
	if origURL != nil {
		if unescaped, uErr := url.PathUnescape(path.Base(origURL.Path)); uErr == nil {
			candidates = append(candidates, unescaped)
		}
		candidates = append(candidates, path.Base(origURL.Path))
	}
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		if c == "" || c == "/" || c == "." {
			continue
		}
		clean := sanitizeTransferFilename(c, "")
		if clean != "" {
			if path.Ext(clean) == "" && contentType != "" {
				if ext := extensionForContentType(contentType); ext != "" {
					clean += ext
				}
			}
			return clean
		}
	}
	fallback := "download-" + id[:8]
	if ext := extensionForContentType(contentType); ext != "" {
		fallback += ext
	}
	return fallback
}

func parseContentDispositionFilename(cd string) string {
	if strings.TrimSpace(cd) == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(cd)
	if err != nil {
		return ""
	}
	if fn := strings.TrimSpace(params["filename*"]); fn != "" {
		if q1 := strings.IndexByte(fn, '\''); q1 >= 0 {
			if q2 := strings.IndexByte(fn[q1+1:], '\''); q2 >= 0 {
				fn = fn[q1+1+q2+1:]
			}
		}
		if decoded, dErr := url.PathUnescape(fn); dErr == nil && decoded != "" {
			return decoded
		}
		return fn
	}
	return strings.TrimSpace(params["filename"])
}

func extensionForContentType(ct string) string {
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mediaType = strings.TrimSpace(strings.Split(ct, ";")[0])
	}
	switch strings.ToLower(mediaType) {
	case "video/mp4":
		return ".mp4"
	case "video/x-matroska":
		return ".mkv"
	case "video/webm":
		return ".webm"
	case "audio/mpeg":
		return ".mp3"
	case "audio/flac":
		return ".flac"
	case "application/zip":
		return ".zip"
	case "application/pdf":
		return ".pdf"
	default:
		return ""
	}
}

func (ext *externalTransfer) contiguousEndFrom(pos int64) int64 {
	ext.mu.Lock()
	defer ext.mu.Unlock()
	if ext.verified {
		return ext.size
	}
	if ext.protocol == ProtocolHTTP {
		if !ext.acceptRanges || ext.size <= httpSegmentSize {
			return ext.downloaded
		}
		seg := int(pos / httpSegmentSize)
		totalSegs := int((ext.size + httpSegmentSize - 1) / httpSegmentSize)
		for seg < totalSegs && ext.completedSegs[seg] {
			seg++
		}
		end := int64(seg) * httpSegmentSize
		if end > ext.size {
			end = ext.size
		}
		return end
	}
	if ext.protocol == ProtocolED2K {
		part := int(pos / ed2k.PartSize)
		totalParts := int((ext.size + ed2k.PartSize - 1) / ed2k.PartSize)
		for part < totalParts && ext.completedSegs[part] {
			part++
		}
		end := int64(part) * ed2k.PartSize
		if end > ext.size {
			end = ext.size
		}
		return end
	}
	return ext.downloaded
}

func timeNowIf(cond bool) time.Time {
	if cond {
		return time.Now()
	}
	return time.Time{}
}

func (e *Engine) runHTTPTransfer(ctx context.Context, t *Torrent, downloadDir string, limiter *rate.Limiter, probeOnly bool, engineCancel chan struct{}) error {
	client := e.externalHTTPClient()
	disableRanges := false

	for attempt := range 2 {
		t.ext.mu.Lock()
		origURI := t.ext.uri
		loaded := t.ext.loaded
		staleRedirect := loaded && t.ext.finalURL != "" && t.ext.finalURL != origURI &&
			(t.ext.probedAt.IsZero() || time.Since(t.ext.probedAt) >= 30*time.Second)
		t.ext.mu.Unlock()

		if !loaded || probeOnly || staleRedirect {
			if err := e.probeHTTPMetadata(ctx, client, t, engineCancel); err != nil {
				log.Printf("[transfer-http] probe error id=%s: %v", t.InfoHash[:12], err)
				return fmt.Errorf("probe HTTP download: %w", err)
			}
			e.saveCheckpointIfActive(t, engineCancel)
			if probeOnly {
				return nil
			}
		}

		t.ext.mu.Lock()
		relPath := t.ext.path
		size := t.ext.size
		acceptRanges := t.ext.acceptRanges
		etag := t.ext.etag
		targetURL := origURI
		if t.ext.finalURL != "" {
			targetURL = t.ext.finalURL
		}
		t.ext.mu.Unlock()

		if relPath == "" || !validStateRelativePath(relPath) {
			return errors.New("invalid HTTP download target path")
		}
		fullPath := filepath.Join(downloadDir, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(fullPath), 0750); err != nil {
			return fmt.Errorf("prepare download directory: %w", err)
		}

		var err error
		if acceptRanges && !disableRanges && size > httpSegmentSize {
			err = e.downloadHTTPMultiSegment(ctx, client, t, origURI, targetURL, fullPath, size, etag, limiter, engineCancel)
			if err == nil {
				log.Printf("[transfer-http] completed multi-range id=%s path=%q size=%d", t.InfoHash[:12], relPath, size)
				return nil
			}
		} else {
			err = e.downloadHTTPSingleStream(ctx, client, t, origURI, targetURL, fullPath, size, etag, acceptRanges && !disableRanges, limiter, engineCancel)
			if err == nil {
				log.Printf("[transfer-http] completed stream id=%s path=%q", t.InfoHash[:12], relPath)
				return nil
			}
		}

		if attempt == 0 && (errors.Is(err, errHTTPRangeReset) || errors.Is(err, errHTTPExpiredFinal)) {
			t.ext.mu.Lock()
			if errors.Is(err, errHTTPRangeReset) {
				disableRanges = true
				clear(t.ext.completedSegs)
				t.ext.downloaded = 0
				t.ext.acceptRanges = false
				t.ext.etag = ""
			}
			t.ext.finalURL = ""
			t.ext.probedAt = time.Time{}
			t.ext.loaded = false
			t.ext.mu.Unlock()
			log.Printf("[transfer-http] refreshing metadata and retrying id=%s after %v", t.InfoHash[:12], err)
			continue
		}
		return err
	}
	return errors.New("HTTP transfer retry limit exceeded")
}

func (e *Engine) probeHTTPMetadata(ctx context.Context, client *http.Client, t *Torrent, engineCancel chan struct{}) error {
	t.ext.mu.Lock()
	rawURL := t.ext.uri
	prevPath := t.ext.path
	prevETag := t.ext.etag
	prevSize := t.ext.size
	t.ext.mu.Unlock()

	origParsed, _ := url.Parse(rawURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Range", "bytes=0-0")
	req.Header.Set("User-Agent", "CloudTorrent/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable ||
		resp.StatusCode == http.StatusBadRequest ||
		resp.StatusCode == http.StatusMethodNotAllowed ||
		resp.StatusCode == http.StatusNotImplemented {
		_ = resp.Body.Close()
		plainReq, pErr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if pErr != nil {
			return pErr
		}
		plainReq.Header.Set("User-Agent", "CloudTorrent/1.0")
		resp, err = client.Do(plainReq)
		if err != nil {
			return err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}

	var totalSize int64
	sizeKnown := false
	acceptRanges := false
	if resp.StatusCode == http.StatusPartialContent {
		if start, _, sz, ok := parseContentRangeBounds(resp.Header.Get("Content-Range")); ok && start == 0 && sz > 0 {
			totalSize = sz
			sizeKnown = true
			acceptRanges = true
		}
	} else if resp.ContentLength >= 0 {
		totalSize = resp.ContentLength
		sizeKnown = totalSize > 0
	}
	if totalSize > MaxHTTPFileSize {
		return fmt.Errorf("HTTP download size %d exceeds maximum supported limit (%d GiB)", totalSize, MaxHTTPFileSize>>30)
	}
	cdName := parseContentDispositionFilename(resp.Header.Get("Content-Disposition"))
	ct := resp.Header.Get("Content-Type")
	finalURL := ""
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	etag := strongETag(resp.Header.Get("ETag"))
	// Drain at most 1 byte if 206, otherwise abort body immediately so we don't download twice.
	if resp.StatusCode == http.StatusPartialContent {
		_, _ = io.CopyN(io.Discard, resp.Body, 1)
	}

	derived := deriveHTTPFilename(cdName, ct, finalURL, origParsed, t.InfoHash)

	if !e.lockIfActive(engineCancel) {
		return context.Canceled
	}
	relPath := prevPath
	if relPath == "" {
		relPath = e.uniqueTransferPathLocked(derived, t.InfoHash)
	}
	e.mut.Unlock()

	t.ext.mu.Lock()
	hasProgress := len(t.ext.completedSegs) > 0 || t.ext.downloaded > 0
	// If remote size or strong ETag changed since an earlier checkpoint, invalidate partial progress.
	if hasProgress && ((prevETag != "" && etag != prevETag) || (prevSize > 0 && totalSize != prevSize)) {
		clear(t.ext.completedSegs)
		t.ext.downloaded = 0
		t.ext.verified = false
	}
	t.ext.path = relPath
	t.ext.name = relPath
	t.ext.size = max(totalSize, 0)
	t.ext.sizeKnown = sizeKnown
	t.ext.acceptRanges = acceptRanges
	t.ext.etag = etag
	t.ext.probedAt = time.Now()
	if finalURL != "" {
		t.ext.finalURL = finalURL
	}
	t.ext.loaded = true
	t.ext.totalPeers = 1
	t.ext.mu.Unlock()
	return nil
}

func parseContentRangeBounds(cr string) (start, end, total int64, ok bool) {
	// Format: bytes 0-0/123456 or bytes 100-199/*
	cr = strings.TrimSpace(cr)
	if len(cr) < 7 || !strings.EqualFold(cr[:6], "bytes ") {
		return 0, 0, 0, false
	}
	spec := strings.TrimSpace(cr[6:])
	slash := strings.LastIndexByte(spec, '/')
	if slash <= 0 {
		return 0, 0, 0, false
	}
	rangePart := strings.TrimSpace(spec[:slash])
	totalStr := strings.TrimSpace(spec[slash+1:])
	dash := strings.IndexByte(rangePart, '-')
	if dash <= 0 || dash+1 >= len(rangePart) {
		return 0, 0, 0, false
	}
	sVal, err := strconv.ParseInt(strings.TrimSpace(rangePart[:dash]), 10, 64)
	if err != nil || sVal < 0 {
		return 0, 0, 0, false
	}
	eVal, err := strconv.ParseInt(strings.TrimSpace(rangePart[dash+1:]), 10, 64)
	if err != nil || eVal < sVal {
		return 0, 0, 0, false
	}
	if totalStr != "" && totalStr != "*" {
		sz, tErr := strconv.ParseInt(totalStr, 10, 64)
		if tErr != nil || sz <= 0 || sz > MaxHTTPFileSize || eVal >= sz {
			return 0, 0, 0, false
		}
		total = sz
	}
	return sVal, eVal, total, true
}

func strongETag(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "W/") || strings.HasPrefix(raw, "w/") {
		return ""
	}
	return raw
}

func (e *Engine) downloadHTTPMultiSegment(ctx context.Context, client *http.Client, t *Torrent, origURI, targetURL, fullPath string, totalSize int64, etag string, limiter *rate.Limiter, engineCancel chan struct{}) error {
	if totalSize <= 0 || totalSize > MaxHTTPFileSize {
		return fmt.Errorf("invalid HTTP multi-segment size %d", totalSize)
	}
	f, err := openSafeTransferFile(fullPath, os.O_CREATE|os.O_RDWR)
	if err != nil {
		return fmt.Errorf("open destination file: %w", err)
	}
	defer f.Close()

	if info, err := f.Stat(); err != nil {
		return fmt.Errorf("stat destination file: %w", err)
	} else if info.Size() != totalSize {
		// Backing file was newly created or externally resized; prior segment checkpoints are invalid on disk.
		t.ext.mu.Lock()
		clear(t.ext.completedSegs)
		t.ext.downloaded = 0
		t.ext.mu.Unlock()
		if err := f.Truncate(totalSize); err != nil {
			return fmt.Errorf("allocate destination file: %w", err)
		}
	}

	totalSegs := int((totalSize + httpSegmentSize - 1) / httpSegmentSize)
	segProgress := make([]int64, totalSegs)
	queue := make(chan int, totalSegs)

	t.ext.mu.Lock()
	for seg := range t.ext.completedSegs {
		if seg < 0 || seg >= totalSegs {
			delete(t.ext.completedSegs, seg)
		}
	}
	var initialDone int64
	for seg := range totalSegs {
		segStart := int64(seg) * httpSegmentSize
		segEnd := min(segStart+httpSegmentSize, totalSize)
		if t.ext.completedSegs[seg] {
			segProgress[seg] = segEnd - segStart
			initialDone += segProgress[seg]
		} else {
			queue <- seg
		}
	}
	t.ext.downloaded = initialDone
	t.ext.mu.Unlock()
	close(queue)

	if initialDone >= totalSize {
		if err := f.Sync(); err != nil {
			return err
		}
		t.ext.mu.Lock()
		t.ext.downloaded = totalSize
		t.ext.verified = true
		t.ext.activePeers = 0
		t.ext.mu.Unlock()
		return nil
	}

	workers := min(httpMaxRangeWorkers, totalSegs)
	t.ext.mu.Lock()
	t.ext.activePeers = workers
	t.ext.totalPeers = workers
	t.ext.mu.Unlock()

	subCtx, cancelSub := context.WithCancel(ctx)
	defer cancelSub()

	var wg sync.WaitGroup
	var firstErr error
	var errOnce sync.Once
	var lastSaveMu sync.Mutex
	lastSave := time.Now()

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 64*1024)
			for seg := range queue {
				if subCtx.Err() != nil {
					return
				}
				segStart := int64(seg) * httpSegmentSize
				segEnd := min(segStart+httpSegmentSize, totalSize)
				if err := fetchHTTPSegment(subCtx, client, origURI, targetURL, etag, f, segStart, segEnd, buf, limiter, func(delta int64) {
					t.ext.mu.Lock()
					segProgress[seg] += delta
					var sum int64
					for _, p := range segProgress {
						sum += p
					}
					t.ext.downloaded = sum
					t.ext.sessionDown += delta
					t.ext.mu.Unlock()
				}); err != nil {
					// Reset partial segment counter on failure
					t.ext.mu.Lock()
					segProgress[seg] = 0
					var sum int64
					for _, p := range segProgress {
						sum += p
					}
					t.ext.downloaded = sum
					t.ext.mu.Unlock()
					errOnce.Do(func() {
						firstErr = err
						cancelSub()
					})
					return
				}
				t.ext.mu.Lock()
				t.ext.completedSegs[seg] = true
				t.ext.mu.Unlock()

				lastSaveMu.Lock()
				shouldSave := time.Since(lastSave) >= 2*time.Second
				if shouldSave {
					lastSave = time.Now()
				}
				lastSaveMu.Unlock()
				if shouldSave {
					e.saveCheckpointIfActive(t, engineCancel)
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := f.Sync(); err != nil {
		return err
	}
	t.ext.mu.Lock()
	t.ext.downloaded = totalSize
	t.ext.verified = true
	t.ext.activePeers = 0
	t.ext.mu.Unlock()
	return nil
}

func fetchHTTPSegment(ctx context.Context, client *http.Client, origURI, targetURL, etag string, f *os.File, start, end int64, buf []byte, limiter *rate.Limiter, onBytes func(int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end-1))
	if etag != "" {
		req.Header.Set("If-Range", etag)
	}
	req.Header.Set("User-Agent", "CloudTorrent/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		return errHTTPRangeReset
	}
	if targetURL != origURI && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone) {
		return errHTTPExpiredFinal
	}
	if resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("expected HTTP 206 Partial Content for range %d-%d, got %d", start, end-1, resp.StatusCode)
	}
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		crStart, crEnd, _, ok := parseContentRangeBounds(cr)
		if !ok || crStart != start || crEnd < end-1 {
			return errHTTPRangeReset
		}
	}
	offset := start
	expected := end - start
	var received int64
	for received < expected {
		toRead := min(int64(len(buf)), expected-received)
		n, rErr := resp.Body.Read(buf[:toRead])
		if n > 0 {
			if err := waitRateLimiter(ctx, limiter, n); err != nil {
				return err
			}
			if _, wErr := f.WriteAt(buf[:n], offset); wErr != nil {
				return fmt.Errorf("write downloaded data: %w", wErr)
			}
			offset += int64(n)
			received += int64(n)
			onBytes(int64(n))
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

func (e *Engine) downloadHTTPSingleStream(ctx context.Context, client *http.Client, t *Torrent, origURI, targetURL, fullPath string, knownSize int64, etag string, acceptRanges bool, limiter *rate.Limiter, engineCancel chan struct{}) error {
	t.ext.mu.Lock()
	alreadyVerified := t.ext.verified
	persistedDown := t.ext.downloaded
	t.ext.mu.Unlock()

	var resumeOffset int64
	if info, err := os.Stat(fullPath); err == nil && info.Mode().IsRegular() {
		if alreadyVerified && knownSize > 0 && info.Size() == knownSize {
			return nil
		}
		if acceptRanges && persistedDown > 0 && info.Size() > 0 {
			candidate := min(persistedDown, info.Size())
			if knownSize == 0 || candidate < knownSize {
				resumeOffset = candidate
			}
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "CloudTorrent/1.0")
	if resumeOffset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", resumeOffset))
		if etag != "" {
			req.Header.Set("If-Range", etag)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if targetURL != origURI && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone) {
		return errHTTPExpiredFinal
	}
	if resumeOffset > 0 && resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		return errHTTPRangeReset
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	if resp.StatusCode != http.StatusPartialContent {
		resumeOffset = 0
		if resp.ContentLength >= 0 {
			knownSize = resp.ContentLength
		}
	} else if resumeOffset > 0 {
		crStart, _, crTotal, ok := parseContentRangeBounds(resp.Header.Get("Content-Range"))
		if !ok || crStart != resumeOffset || (knownSize > 0 && crTotal > 0 && crTotal != knownSize) {
			return errHTTPRangeReset
		}
		if knownSize <= 0 && crTotal > 0 {
			knownSize = crTotal
		}
	}
	if knownSize > MaxHTTPFileSize {
		return fmt.Errorf("HTTP download size %d exceeds maximum supported limit (%d GiB)", knownSize, MaxHTTPFileSize>>30)
	}

	flags := os.O_CREATE | os.O_WRONLY
	if resumeOffset == 0 {
		flags |= os.O_TRUNC
	}
	f, err := openSafeTransferFile(fullPath, flags)
	if err != nil {
		return fmt.Errorf("open destination file: %w", err)
	}
	defer f.Close()
	if resumeOffset > 0 {
		if _, err := f.Seek(resumeOffset, io.SeekStart); err != nil {
			return err
		}
	}

	t.ext.mu.Lock()
	t.ext.downloaded = resumeOffset
	if knownSize > 0 {
		t.ext.size = knownSize
		t.ext.sizeKnown = true
	}
	t.ext.activePeers = 1
	t.ext.totalPeers = 1
	t.ext.mu.Unlock()

	buf := make([]byte, 64*1024)
	written := resumeOffset
	lastSave := time.Now()
	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if err := waitRateLimiter(ctx, limiter, n); err != nil {
				return err
			}
			if written+int64(n) > MaxHTTPFileSize {
				return fmt.Errorf("HTTP download stream exceeds maximum supported limit (%d GiB)", MaxHTTPFileSize>>30)
			}
			if knownSize > 0 && written+int64(n) > knownSize {
				return fmt.Errorf("HTTP response exceeded declared Content-Length (%d bytes)", knownSize)
			}
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				return fmt.Errorf("write downloaded data: %w", wErr)
			}
			written += int64(n)
			t.ext.mu.Lock()
			t.ext.downloaded = written
			t.ext.sessionDown += int64(n)
			if knownSize <= 0 && written > t.ext.size {
				t.ext.size = written
			}
			t.ext.mu.Unlock()

			if time.Since(lastSave) >= 2*time.Second {
				lastSave = time.Now()
				e.saveCheckpointIfActive(t, engineCancel)
			}
		}
		if rErr != nil {
			if rErr == io.EOF {
				break
			}
			return rErr
		}
	}
	if knownSize > 0 && written != knownSize {
		return fmt.Errorf("incomplete HTTP response: got %d of %d bytes", written, knownSize)
	}
	if err := f.Sync(); err != nil {
		return err
	}
	t.ext.mu.Lock()
	t.ext.size = written
	t.ext.sizeKnown = true
	t.ext.downloaded = written
	t.ext.verified = true
	t.ext.activePeers = 0
	t.ext.mu.Unlock()
	return nil
}

func waitRateLimiter(ctx context.Context, limiter *rate.Limiter, n int) error {
	if limiter == nil || limiter.Limit() == rate.Inf || n <= 0 {
		return nil
	}
	burst := max(limiter.Burst(), 1)
	for n > 0 {
		step := min(n, burst)
		if err := limiter.WaitN(ctx, step); err != nil {
			return err
		}
		n -= step
	}
	return nil
}
