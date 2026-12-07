package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	maxSubtitleBytes             = 5 << 20
	maxBitmapSubtitleBytes       = 32 << 20
	windowedSubtitleThreshold    = 64 << 20
	subtitleWindowLookbehind     = 15.0
	subtitleWindowDuration       = 210.0
	maxWarmTextSubtitleStreams   = 24
	maxWarmBitmapSubtitleStreams = 2
)

type bgSubtitleJob struct {
	name   string
	cancel context.CancelFunc
	done   chan struct{}
}

func textSubtitleCodec(codec string) bool {
	switch codec {
	case "subrip", "ass", "ssa", "webvtt", "mov_text", "text":
		return true
	default:
		return false
	}
}

func bitmapSubtitleCodec(codec string) bool {
	return codec == "hdmv_pgs_subtitle"
}

func browserSubtitleCodec(codec string) bool {
	return textSubtitleCodec(codec) || bitmapSubtitleCodec(codec)
}

func validPGSPayload(data []byte) bool {
	return len(data) >= 13 && data[0] == 'P' && data[1] == 'G'
}

func selectedSubtitleStream(info mediaInfo, index int) (*mediaStream, error) {
	var selected *mediaStream
	for i := range info.Streams {
		if info.Streams[i].Type == "subtitle" && info.Streams[i].Index == index {
			selected = &info.Streams[i]
			break
		}
	}
	if selected == nil {
		return nil, errors.New("selected subtitle track does not exist")
	}
	if !browserSubtitleCodec(selected.Codec) {
		return nil, errors.New("this subtitle format cannot be displayed in the browser; add an SRT/VTT file or use an external player")
	}
	return selected, nil
}

func subtitleArgs(source string, info mediaInfo, index int) ([]string, error) {
	selected, err := selectedSubtitleStream(info, index)
	if err != nil {
		return nil, err
	}
	if !textSubtitleCodec(selected.Codec) {
		return nil, errors.New("this subtitle format is not a text subtitle track")
	}
	return []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-threads", "1", "-max_alloc", "268435456",
		"-protocol_whitelist", "http,tcp,pipe", "-format_whitelist", inputFormats, "-i", source,
		"-map", "0:" + strconv.Itoa(index), "-vn", "-an", "-dn", "-c:s", "webvtt", "-f", "webvtt", "pipe:1"}, nil
}

func pgsSubtitleArgs(source string, info mediaInfo, index int) ([]string, error) {
	selected, err := selectedSubtitleStream(info, index)
	if err != nil {
		return nil, err
	}
	if !bitmapSubtitleCodec(selected.Codec) {
		return nil, errors.New("this subtitle format is not a Blu-ray PGS bitmap track")
	}
	return []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-threads", "1", "-max_alloc", "268435456",
		"-protocol_whitelist", "http,tcp,pipe", "-format_whitelist", inputFormats, "-i", source,
		"-map", "0:" + strconv.Itoa(index), "-vn", "-an", "-dn", "-c:s", "copy", "-f", "sup", "pipe:1"}, nil
}

type subtitleBuffer struct {
	data  []byte
	limit int
}

func (b *subtitleBuffer) maxLimit() int {
	if b.limit > 0 {
		return b.limit
	}
	return maxSubtitleBytes
}

func (b *subtitleBuffer) Write(data []byte) (int, error) {
	lim := b.maxLimit()
	if len(data) > lim-len(b.data) {
		return 0, fmt.Errorf("subtitles exceed the %d MB limit", lim>>20)
	}
	b.data = append(b.data, data...)
	return len(data), nil
}

func subtitleFileCacheKey(refName string, stat os.FileInfo) string {
	if refName == "" || stat == nil {
		return ""
	}
	return fmt.Sprintf("%s|%d|%d", refName, stat.Size(), stat.ModTime().UnixNano())
}

func (m *mediaManager) subtitleCachePath(fileCacheKey string, index int) string {
	return m.subtitleCachePathForFormat(fileCacheKey, index, false)
}

func (m *mediaManager) subtitleCachePathForFormat(fileCacheKey string, index int, isPGS bool) string {
	if m == nil || m.subDir == "" || fileCacheKey == "" || index < 0 {
		return ""
	}
	if isPGS {
		sum := sha256.Sum256([]byte(fmt.Sprintf("v1|pgs|%s|%d", fileCacheKey, index)))
		return filepath.Join(m.subDir, hex.EncodeToString(sum[:])+".sup")
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("v1|%s|%d", fileCacheKey, index)))
	return filepath.Join(m.subDir, hex.EncodeToString(sum[:])+".vtt")
}

func (m *mediaManager) readCachedSubtitle(fileCacheKey string, index int) ([]byte, bool) {
	return m.readCachedSubtitleFormat(fileCacheKey, index, false)
}

func (m *mediaManager) readCachedSubtitleFormat(fileCacheKey string, index int, isPGS bool) ([]byte, bool) {
	target := m.subtitleCachePathForFormat(fileCacheKey, index, isPGS)
	if target == "" {
		return nil, false
	}
	lim := int64(maxSubtitleBytes)
	if isPGS {
		lim = maxBitmapSubtitleBytes
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > lim {
		return nil, false
	}
	data, err := os.ReadFile(target)
	if err != nil || len(data) == 0 || int64(len(data)) > lim {
		return nil, false
	}
	if isPGS {
		if !validPGSPayload(data) {
			return nil, false
		}
	} else if !bytes.HasPrefix(data, []byte("WEBVTT")) {
		return nil, false
	}
	return data, true
}

func (m *mediaManager) writeCachedSubtitle(fileCacheKey string, index int, data []byte) {
	m.writeCachedSubtitleFormat(fileCacheKey, index, false, data)
}

func (m *mediaManager) writeCachedSubtitleFormat(fileCacheKey string, index int, isPGS bool, data []byte) {
	target := m.subtitleCachePathForFormat(fileCacheKey, index, isPGS)
	lim := maxSubtitleBytes
	if isPGS {
		lim = maxBitmapSubtitleBytes
	}
	if target == "" || len(data) == 0 || len(data) > lim {
		return
	}
	if isPGS {
		if !validPGSPayload(data) {
			return
		}
	} else if !bytes.HasPrefix(data, []byte("WEBVTT")) {
		return
	}
	if err := os.MkdirAll(m.subDir, 0700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(m.subDir, "sub-*.tmp")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	pruneSubtitleCacheDir(m.subDir, maxSubtitleCacheBytes, false)
}

const (
	maxSubtitleCacheBytes = 512 << 20
	staleSubtitleTempAge  = 30 * time.Minute
)

func pruneSubtitleCacheDir(subDir string, maxBytes int64, startup bool) {
	if strings.TrimSpace(subDir) == "" || maxBytes <= 0 {
		return
	}
	entries, err := os.ReadDir(subDir)
	if err != nil {
		return
	}
	type cachedFile struct {
		path    string
		size    int64
		modTime time.Time
	}
	now := time.Now()
	var files []cachedFile
	var total int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		fullPath := filepath.Join(subDir, name)
		isTemp := strings.HasPrefix(name, "warm-") || strings.HasPrefix(name, "sub-") && strings.HasSuffix(name, ".tmp")
		if isTemp {
			if startup {
				_ = os.Remove(fullPath)
				continue
			}
			if info, statErr := entry.Info(); statErr == nil && now.Sub(info.ModTime()) > staleSubtitleTempAge {
				_ = os.Remove(fullPath)
			}
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		total += info.Size()
		files = append(files, cachedFile{path: fullPath, size: info.Size(), modTime: info.ModTime()})
	}
	if total <= maxBytes {
		return
	}
	// Evict large bitmap (.sup) caches oldest-first before evicting tiny text (.vtt) caches.
	slices.SortFunc(files, func(a, b cachedFile) int {
		aBitmap := strings.HasSuffix(a.path, ".sup")
		bBitmap := strings.HasSuffix(b.path, ".sup")
		if aBitmap != bBitmap {
			if aBitmap {
				return -1
			}
			return 1
		}
		return a.modTime.Compare(b.modTime)
	})
	for _, f := range files {
		if total <= maxBytes {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

func (m *mediaManager) acquireSubtitleSlot(ctx context.Context) (func(), error) {
	sem := m.subSem
	if sem == nil {
		sem = m.probes
	}
	if sem == nil {
		return func() {}, nil
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("subtitle extraction interrupted: %w", ctx.Err())
	case <-timer.C:
		return nil, errors.New("subtitle extraction is busy; try again shortly")
	}
}

func (m *mediaManager) subtitles(ctx context.Context, source string, args []string) ([]byte, error) {
	release, err := m.acquireSubtitleSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if !m.hasSource(source) {
		return nil, errors.New("media was deleted or became unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.ffmpeg, args...)
	cmd.WaitDelay = 3 * time.Second
	output := &subtitleBuffer{}
	stderr := &limitedBuffer{limit: 16 << 10}
	cmd.Stdout, cmd.Stderr = output, stderr
	if err := cmd.Run(); err != nil {
		log.Printf("Extract media subtitles: %v: %s", err, stderr.data)
		if ctx.Err() != nil {
			return nil, fmt.Errorf("subtitle extraction interrupted: %w", ctx.Err())
		}
		return nil, errors.New("unable to extract subtitles; the track may be damaged, unsupported, or larger than 5 MB")
	}
	if !bytes.HasPrefix(output.data, []byte("WEBVTT")) {
		return nil, errors.New("subtitle extraction returned invalid WebVTT")
	}
	return output.data, nil
}

func (m *mediaManager) pgsSubtitles(ctx context.Context, source string, args []string) ([]byte, error) {
	release, err := m.acquireSubtitleSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if !m.hasSource(source) {
		return nil, errors.New("media was deleted or became unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.ffmpeg, args...)
	cmd.WaitDelay = 3 * time.Second
	output := &subtitleBuffer{limit: maxBitmapSubtitleBytes}
	stderr := &limitedBuffer{limit: 16 << 10}
	cmd.Stdout, cmd.Stderr = output, stderr
	if err := cmd.Run(); err != nil {
		log.Printf("Extract PGS media subtitles: %v: %s", err, stderr.data)
		if ctx.Err() != nil {
			return nil, fmt.Errorf("subtitle extraction interrupted: %w", ctx.Err())
		}
		return nil, errors.New("unable to extract Blu-ray PGS subtitles; the track may be damaged or exceed 32 MB")
	}
	if !validPGSPayload(output.data) {
		return nil, errors.New("subtitle extraction returned invalid Blu-ray PGS bitstream")
	}
	return output.data, nil
}

func subtitleClockMap(info mediaInfo) string {
	for _, s := range info.Streams {
		if s.Type == "audio" {
			return "0:a:0"
		}
	}
	for _, s := range info.Streams {
		if s.Type == "video" {
			return "0:v:0"
		}
	}
	return ""
}

// extractSubtitleWindowClocked extracts a [winStart, winEnd] subtitle slice using a continuous
// audio/video clock stream copied to null. Sparse/forced tracks with long empty gaps otherwise cause
// ffmpeg -to / ffprobe -read_intervals to scan gigabytes waiting for a subtitle packet past winEnd.
func (m *mediaManager) extractSubtitleWindowClocked(ctx context.Context, source, clockMap string, streamIndex int, atSec float64, isPGS bool) ([]byte, float64, float64, error) {
	release, err := m.acquireSubtitleSlot(ctx)
	if err != nil {
		return nil, 0, 0, err
	}
	defer release()
	if !m.hasSource(source) {
		return nil, 0, 0, errors.New("media was deleted or became unavailable")
	}
	winStart := max(0.0, math.Floor(atSec-subtitleWindowLookbehind))
	winDur := subtitleWindowDuration + subtitleWindowLookbehind
	winEnd := winStart + winDur
	subCodec, subFormat, maxBytes := "webvtt", "webvtt", maxSubtitleBytes
	if isPGS {
		subCodec, subFormat, maxBytes = "copy", "sup", maxBitmapSubtitleBytes
	}

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-threads", "1", "-max_alloc", "268435456",
		"-protocol_whitelist", "http,tcp,pipe", "-format_whitelist", inputFormats,
		"-ss", fmt.Sprintf("%.3f", winStart),
	}
	if clockMap == "" {
		args = append(args, "-to", fmt.Sprintf("%.3f", winEnd), "-i", m.baseURL+"/"+source, "-copyts")
	} else {
		// Omit -copyts so -progress out_time_us counts cleanly from 0..winDur instead of shifting
		// negative/relative to winStart; -output_ts_offset restores exact absolute cue timestamps.
		args = append(args, "-i", m.baseURL+"/"+source)
		args = append(args, "-map", clockMap, "-c", "copy", "-f", "null", "-")
	}
	args = append(args,
		"-map", "0:"+strconv.Itoa(streamIndex),
		"-c:s", subCodec,
	)
	if clockMap != "" {
		args = append(args, "-t", fmt.Sprintf("%.3f", winDur), "-output_ts_offset", fmt.Sprintf("%.3f", winStart))
	}
	args = append(args,
		"-flush_packets", "1",
		"-f", subFormat, "pipe:1",
	)
	if clockMap != "" {
		args = append(args, "-progress", "pipe:2")
	}

	cmd := exec.CommandContext(ctx, m.ffmpeg, args...)
	cmd.WaitDelay = 3 * time.Second
	output := &subtitleBuffer{limit: maxBytes}
	cmd.Stdout = output
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, 0, 0, err
	}
	if err := cmd.Start(); err != nil {
		return nil, 0, 0, err
	}

	var stoppedByClock atomic.Bool
	var errLines limitedBuffer
	errLines.limit = 8 << 10
	// Relative to winStart (0..winDur); +2s cushion lets output 1 flush its -t winDur cues cleanly.
	stopUS := int64((winDur + 2.0) * 1_000_000)
	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		scanner := bufio.NewScanner(stderrPipe)
		scanner.Buffer(make([]byte, 4096), 64*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "out_time_us=") {
				if us, parseErr := strconv.ParseInt(strings.TrimSpace(line[len("out_time_us="):]), 10, 64); parseErr == nil && us >= stopUS {
					if stoppedByClock.CompareAndSwap(false, true) && cmd.Process != nil {
						if sigErr := cmd.Process.Signal(syscall.SIGTERM); sigErr != nil {
							_ = cmd.Process.Kill()
						}
					}
				}
				continue
			}
			if strings.Contains(line, "=") && !strings.Contains(line, " ") {
				continue
			}
			_, _ = errLines.Write([]byte(line + "\n"))
		}
	}()

	<-scanDone
	waitErr := cmd.Wait()
	if waitErr != nil && !stoppedByClock.Load() {
		kind := "windowed subtitle"
		if isPGS {
			kind = "windowed PGS subtitle"
		}
		return nil, 0, 0, fmt.Errorf("%s extraction failed: %w (%s)", kind, waitErr, bytes.TrimSpace(errLines.data))
	}
	if isPGS {
		if len(output.data) > 0 && !validPGSPayload(output.data) {
			return nil, 0, 0, errors.New("windowed PGS extraction returned invalid SUP payload")
		}
		return output.data, winStart, winEnd, nil
	}
	if len(output.data) == 0 {
		return []byte("WEBVTT\n\n"), winStart, winEnd, nil
	}
	if !bytes.HasPrefix(output.data, []byte("WEBVTT")) {
		return nil, 0, 0, errors.New("windowed subtitle extraction returned invalid WebVTT")
	}
	return output.data, winStart, winEnd, nil
}

func (m *mediaManager) pgsSubtitlesWindow(ctx context.Context, source string, streamIndex int, atSec float64) ([]byte, float64, float64, error) {
	return m.pgsSubtitlesWindowWithClock(ctx, source, "", streamIndex, atSec)
}

func (m *mediaManager) pgsSubtitlesWindowWithClock(ctx context.Context, source, clockMap string, streamIndex int, atSec float64) ([]byte, float64, float64, error) {
	return m.extractSubtitleWindowClocked(ctx, source, clockMap, streamIndex, atSec, true)
}

func parseFFprobeDataDump(dump string) []byte {
	var out []byte
	for _, line := range strings.Split(dump, "\n") {
		colon := strings.IndexByte(line, ':')
		if colon < 0 || colon+1 >= len(line) {
			continue
		}
		rest := strings.TrimLeft(line[colon+1:], " ")
		if cut := strings.Index(rest, "  "); cut >= 0 {
			rest = rest[:cut]
		}
		hexClean := strings.ReplaceAll(strings.TrimSpace(rest), " ", "")
		if len(hexClean)%2 != 0 {
			hexClean = hexClean[:len(hexClean)-1]
		}
		if len(hexClean) == 0 {
			continue
		}
		if decoded, err := hex.DecodeString(hexClean); err == nil {
			out = append(out, decoded...)
		}
	}
	return out
}

func stripSubtitleOverrideTags(text string, allBraces bool) string {
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if text[i] == '{' && (allBraces || (i+1 < len(text) && text[i+1] == '\\')) {
			if end := strings.IndexByte(text[i+1:], '}'); end >= 0 {
				i += end + 1
				continue
			}
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

func decodeSubtitlePacketText(codec string, raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	if codec == "mov_text" {
		if len(raw) < 2 {
			return ""
		}
		n := int(binary.BigEndian.Uint16(raw[:2]))
		if n == 0 {
			return ""
		}
		if 2+n <= len(raw) {
			raw = raw[2 : 2+n]
		} else {
			raw = raw[2:]
		}
	}
	raw = bytes.TrimRight(raw, "\x00")
	decoded := strings.TrimPrefix(decodeSubtitleBytes(raw), "\uFEFF")
	text := strings.ReplaceAll(strings.ReplaceAll(decoded, "\r\n", "\n"), "\r", "\n")
	isASS := codec == "ass" || codec == "ssa"
	if isASS {
		trimmed := strings.TrimSpace(text)
		if strings.HasPrefix(trimmed, "Dialogue:") {
			if parts := strings.SplitN(trimmed, ",", 10); len(parts) == 10 {
				text = parts[9]
			}
		} else if parts := strings.SplitN(text, ",", 9); len(parts) == 9 {
			text = parts[8]
		}
		return cleanASSText(text)
	}
	text = strings.ReplaceAll(text, `\N`, "\n")
	text = strings.ReplaceAll(text, `\n`, "\n")
	text = strings.ReplaceAll(text, `\h`, " ")
	text = stripSubtitleOverrideTags(text, false)
	lines := strings.Split(text, "\n")
	var cleaned []string
	for _, line := range lines {
		line = strings.TrimSpace(strings.ReplaceAll(line, "-->", "-- >"))
		if line != "" {
			cleaned = append(cleaned, line)
		}
	}
	return strings.Join(cleaned, "\n")
}

func formatWebVTTTimestamp(seconds float64) string {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
		seconds = 0
	}
	totalMS := int64(math.Round(seconds * 1000))
	hours := totalMS / 3_600_000
	minutes := (totalMS % 3_600_000) / 60_000
	secs := (totalMS % 60_000) / 1000
	ms := totalMS % 1000
	return fmt.Sprintf("%02d:%02d:%02d.%03d", hours, minutes, secs, ms)
}

type ffprobeSubtitlePacket struct {
	PtsTime      string `json:"pts_time"`
	DtsTime      string `json:"dts_time"`
	DurationTime string `json:"duration_time"`
	Data         string `json:"data"`
}

func buildWebVTTFromPackets(codec string, packets []ffprobeSubtitlePacket) ([]byte, error) {
	var out subtitleBuffer
	if _, err := out.Write([]byte("WEBVTT\n\n")); err != nil {
		return nil, err
	}
	for _, pkt := range packets {
		tsRaw := strings.TrimSpace(pkt.PtsTime)
		if tsRaw == "" || tsRaw == "N/A" {
			tsRaw = strings.TrimSpace(pkt.DtsTime)
		}
		startSec, err := strconv.ParseFloat(tsRaw, 64)
		if err != nil || math.IsNaN(startSec) || math.IsInf(startSec, 0) || startSec < 0 {
			continue
		}
		durSec, err := strconv.ParseFloat(strings.TrimSpace(pkt.DurationTime), 64)
		if err != nil || math.IsNaN(durSec) || math.IsInf(durSec, 0) || durSec <= 0 {
			durSec = 2.5
		}
		raw := parseFFprobeDataDump(pkt.Data)
		text := decodeSubtitlePacketText(codec, raw)
		if text == "" {
			continue
		}
		cueSettings := ""
		if assTopAlignPattern.Match(raw) {
			cueSettings = " line:8%"
		}
		cue := fmt.Sprintf("%s --> %s%s\n%s\n\n", formatWebVTTTimestamp(startSec), formatWebVTTTimestamp(startSec+durSec), cueSettings, text)
		if _, err := out.Write([]byte(cue)); err != nil {
			return nil, err
		}
	}
	return out.data, nil
}

func (m *mediaManager) subtitlesWindowWithClock(ctx context.Context, source, clockMap, codec string, streamIndex int, atSec float64) ([]byte, float64, float64, error) {
	if clockMap != "" {
		return m.extractSubtitleWindowClocked(ctx, source, clockMap, streamIndex, atSec, false)
	}
	return m.subtitlesWindow(ctx, source, codec, streamIndex, atSec)
}

func (m *mediaManager) subtitlesWindow(ctx context.Context, source string, codec string, streamIndex int, atSec float64) ([]byte, float64, float64, error) {
	release, err := m.acquireSubtitleSlot(ctx)
	if err != nil {
		return nil, 0, 0, err
	}
	defer release()
	if !m.hasSource(source) {
		return nil, 0, 0, errors.New("media was deleted or became unavailable")
	}
	winStart := max(0.0, math.Floor(atSec-subtitleWindowLookbehind))
	winDur := subtitleWindowDuration + subtitleWindowLookbehind
	winEnd := winStart + winDur
	interval := fmt.Sprintf("%.0f%%+%.0f", winStart, winDur)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.ffprobe,
		"-v", "error",
		"-max_alloc", "268435456",
		"-protocol_whitelist", "http,tcp",
		"-format_whitelist", inputFormats,
		"-read_intervals", interval,
		"-select_streams", strconv.Itoa(streamIndex),
		"-show_packets",
		"-show_data",
		"-of", "json",
		m.baseURL+"/"+source,
	)
	cmd.WaitDelay = 3 * time.Second
	output := &limitedBuffer{limit: 12 << 20}
	stderr := &limitedBuffer{limit: 16 << 10}
	cmd.Stdout, cmd.Stderr = output, stderr
	if err := cmd.Run(); err != nil {
		return nil, 0, 0, fmt.Errorf("windowed subtitle probe failed: %w (%s)", err, bytes.TrimSpace(stderr.data))
	}
	if len(output.data) >= output.limit {
		return nil, 0, 0, errors.New("windowed subtitle packet dump exceeded buffer")
	}
	var parsed struct {
		Packets []ffprobeSubtitlePacket `json:"packets"`
	}
	if err := json.Unmarshal(output.data, &parsed); err != nil {
		return nil, 0, 0, err
	}
	vtt, err := buildWebVTTFromPackets(codec, parsed.Packets)
	if err != nil {
		return nil, 0, 0, err
	}
	return vtt, winStart, winEnd, nil
}

type warmSubtitleTarget struct {
	idx   int
	isPGS bool
}

func selectWarmSubtitleTargets(info mediaInfo, priorityStream int, isCached func(idx int, isPGS bool) bool) []warmSubtitleTarget {
	var targets []warmSubtitleTarget
	seen := make(map[int]bool)
	textCount, bitmapCount := 0, 0
	tryAdd := func(idx int, enforceBudget bool) {
		if seen[idx] {
			return
		}
		sel, err := selectedSubtitleStream(info, idx)
		if err != nil {
			return
		}
		isPGS := bitmapSubtitleCodec(sel.Codec)
		if isCached != nil && isCached(idx, isPGS) {
			return
		}
		if enforceBudget {
			if isPGS && bitmapCount >= maxWarmBitmapSubtitleStreams {
				return
			}
			if !isPGS && textCount >= maxWarmTextSubtitleStreams {
				return
			}
		}
		seen[idx] = true
		if isPGS {
			bitmapCount++
		} else {
			textCount++
		}
		targets = append(targets, warmSubtitleTarget{idx: idx, isPGS: isPGS})
	}
	// Always warm the user's selected track first.
	tryAdd(priorityStream, false)
	// Warm all remaining text tracks in the same demux pass (~70 KB each, zero extra disk I/O).
	for _, stream := range info.Streams {
		if stream.Type == "subtitle" && textSubtitleCodec(stream.Codec) {
			tryAdd(stream.Index, true)
		}
	}
	// Cap additional bitmap PGS tracks so large .sup files do not bloat disk cache.
	for _, stream := range info.Streams {
		if stream.Type == "subtitle" && bitmapSubtitleCodec(stream.Codec) {
			tryAdd(stream.Index, true)
		}
	}
	return targets
}

func (s *Server) startSubtitleWarmer(directory, relPath, refName, fileCacheKey string, expectedStat os.FileInfo, info mediaInfo, priorityStream int) {
	m := s.media
	if m == nil || !m.available || m.subDir == "" || fileCacheKey == "" || expectedStat == nil {
		return
	}
	targets := selectWarmSubtitleTargets(info, priorityStream, func(idx int, isPGS bool) bool {
		_, ok := m.readCachedSubtitleFormat(fileCacheKey, idx, isPGS)
		return ok
	})
	if len(targets) == 0 {
		return
	}

	m.mu.Lock()
	if m.bgSubs == nil {
		m.bgSubs = make(map[string]*bgSubtitleJob)
	}
	if _, exists := m.bgSubs[fileCacheKey]; exists {
		m.mu.Unlock()
		return
	}
	select {
	case <-m.stop:
		m.mu.Unlock()
		return
	default:
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &bgSubtitleJob{name: refName, cancel: cancel, done: make(chan struct{})}
	m.bgSubs[fileCacheKey] = job
	m.mu.Unlock()

	go func() {
		defer cancel()
		defer func() {
			m.mu.Lock()
			if m.bgSubs[fileCacheKey] == job {
				delete(m.bgSubs, fileCacheKey)
			}
			m.mu.Unlock()
			close(job.done)
		}()

		if m.bgSubSem != nil {
			select {
			case m.bgSubSem <- struct{}{}:
				defer func() { <-m.bgSubSem }()
			case <-ctx.Done():
				return
			case <-m.stop:
				return
			}
		}

		root, err := openDownloadRoot(directory, relPath)
		if err != nil {
			return
		}
		file, err := root.Open(relPath)
		root.Close()
		if err != nil {
			return
		}
		stat, err := file.Stat()
		if err != nil || !stat.Mode().IsRegular() || stat.Size() != expectedStat.Size() || !stat.ModTime().Equal(expectedStat.ModTime()) {
			file.Close()
			return
		}
		sourceID, err := m.addInternalSource(file, refName)
		if err != nil {
			file.Close()
			return
		}
		defer m.removeSource(sourceID)

		if err := os.MkdirAll(m.subDir, 0700); err != nil {
			return
		}
		extractTracks := func(items []warmSubtitleTarget) bool {
			var pending []warmSubtitleTarget
			for _, item := range items {
				if _, ok := m.readCachedSubtitleFormat(fileCacheKey, item.idx, item.isPGS); !ok {
					pending = append(pending, item)
				}
			}
			if len(pending) == 0 {
				return true
			}
			type tmpOut struct {
				idx   int
				isPGS bool
				path  string
			}
			var outs []tmpOut
			cleanupTmp := func() {
				for _, o := range outs {
					_ = os.Remove(o.path)
				}
			}
			args := []string{
				"-hide_banner", "-loglevel", "error", "-nostdin", "-threads", "1", "-max_alloc", "268435456",
				"-protocol_whitelist", "http,tcp,pipe", "-format_whitelist", inputFormats,
				"-i", m.baseURL + "/" + sourceID,
				"-vn", "-an", "-dn",
			}
			for _, item := range pending {
				pattern := "warm-*.vtt"
				if item.isPGS {
					pattern = "warm-*.sup"
				}
				tmp, err := os.CreateTemp(m.subDir, pattern)
				if err != nil {
					cleanupTmp()
					return false
				}
				tmpPath := tmp.Name()
				tmp.Close()
				outs = append(outs, tmpOut{idx: item.idx, isPGS: item.isPGS, path: tmpPath})
				if item.isPGS {
					args = append(args, "-map", "0:"+strconv.Itoa(item.idx), "-c:s", "copy", "-f", "sup", "-y", tmpPath)
				} else {
					args = append(args, "-map", "0:"+strconv.Itoa(item.idx), "-c:s", "webvtt", "-f", "webvtt", "-y", tmpPath)
				}
			}
			runCtx, runCancel := context.WithTimeout(ctx, 6*time.Minute)
			cmd := exec.CommandContext(runCtx, m.ffmpeg, args...)
			cmd.WaitDelay = 3 * time.Second
			stderr := &limitedBuffer{limit: 16 << 10}
			cmd.Stderr = stderr
			runErr := cmd.Run()
			runCancel()
			if runErr != nil {
				cleanupTmp()
				return false
			}
			renamed := 0
			for _, o := range outs {
				lim := int64(maxSubtitleBytes)
				if o.isPGS {
					lim = maxBitmapSubtitleBytes
				}
				st, err := os.Stat(o.path)
				if err != nil || st.Size() == 0 || st.Size() > lim {
					_ = os.Remove(o.path)
					continue
				}
				head := make([]byte, 13)
				f, err := os.Open(o.path)
				if err != nil {
					_ = os.Remove(o.path)
					continue
				}
				n, _ := f.Read(head)
				f.Close()
				if o.isPGS {
					if !validPGSPayload(head[:n]) {
						_ = os.Remove(o.path)
						continue
					}
				} else if n < 6 || string(head[:6]) != "WEBVTT" {
					_ = os.Remove(o.path)
					continue
				}
				finalPath := m.subtitleCachePathForFormat(fileCacheKey, o.idx, o.isPGS)
				if finalPath == "" || os.Rename(o.path, finalPath) != nil {
					_ = os.Remove(o.path)
				} else {
					renamed++
				}
			}
			if renamed > 0 {
				pruneSubtitleCacheDir(m.subDir, maxSubtitleCacheBytes, false)
			}
			return true
		}

		if !extractTracks(targets) && len(targets) > 1 && ctx.Err() == nil {
			extractTracks([]warmSubtitleTarget{targets[0]})
		}
	}()
}

