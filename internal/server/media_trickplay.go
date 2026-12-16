package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	trickplayTileWidth  = 160
	trickplayTileHeight = 90
	trickplayCols       = 8
	trickplayMaxTiles   = 80
)

type trickplayFlight struct {
	done chan struct{}
	err  error
}

func (s *Server) trickplayDir(itemID string) string {
	return filepath.Join(filepath.Dir(s.ConfigPath), "state", "trickplay", itemID)
}

func formatVTTTimestamp(seconds float64) string {
	if seconds < 0 {
		seconds = 0
	}
	totalMs := int64(math.Round(seconds * 1000))
	ms := totalMs % 1000
	totalSec := totalMs / 1000
	sec := totalSec % 60
	totalMin := totalSec / 60
	min := totalMin % 60
	hour := totalMin / 60
	return fmt.Sprintf("%02d:%02d:%02d.%03d", hour, min, sec, ms)
}

func buildTrickplayVTT(spriteURL string, count, cols, tileW, tileH int, intervalSec float64) string {
	if count <= 0 || cols <= 0 || intervalSec <= 0 {
		return "WEBVTT\n\n"
	}
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for i := 0; i < count; i++ {
		start := float64(i) * intervalSec
		end := float64(i+1) * intervalSec
		x := (i % cols) * tileW
		y := (i / cols) * tileH
		fmt.Fprintf(&b, "%s --> %s\n%s#xywh=%d,%d,%d,%d\n\n",
			formatVTTTimestamp(start),
			formatVTTTimestamp(end),
			spriteURL, x, y, tileW, tileH)
	}
	return b.String()
}

func computeTrickplayInterval(durationSec float64) (intervalSec float64, tileCount int) {
	if durationSec <= 0 {
		return 10, 1
	}
	interval := math.Ceil(durationSec / float64(trickplayMaxTiles))
	if interval < 5 {
		interval = 5
	}
	count := int(math.Ceil(durationSec / interval))
	if count < 1 {
		count = 1
	}
	if count > trickplayMaxTiles {
		count = trickplayMaxTiles
	}
	return interval, count
}

func (s *Server) ensureTrickplay(ctx context.Context, item mediaLibraryItem) (vttPath, spritePath string, err error) {
	dir := s.trickplayDir(item.ID)
	vttPath = filepath.Join(dir, "thumbs.vtt")
	spritePath = filepath.Join(dir, "sprite.jpg")
	if _, err1 := os.Stat(vttPath); err1 == nil {
		if _, err2 := os.Stat(spritePath); err2 == nil {
			return vttPath, spritePath, nil
		}
	}
	if s.media == nil || !s.media.available || s.media.ffmpeg == "" {
		return "", "", errors.New("ffmpeg is unavailable for trickplay generation")
	}

	s.trickplayMu.Lock()
	if s.trickplayFlights == nil {
		s.trickplayFlights = make(map[string]*trickplayFlight)
	}
	if flight, ok := s.trickplayFlights[item.ID]; ok {
		s.trickplayMu.Unlock()
		select {
		case <-flight.done:
			return vttPath, spritePath, flight.err
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
	}
	flight := &trickplayFlight{done: make(chan struct{})}
	s.trickplayFlights[item.ID] = flight
	s.trickplayMu.Unlock()

	defer func() {
		flight.err = err
		close(flight.done)
		s.trickplayMu.Lock()
		delete(s.trickplayFlights, item.ID)
		s.trickplayMu.Unlock()
	}()

	s.trickplaySemOnce.Do(func() {
		s.trickplaySem = make(chan struct{}, 2)
	})
	select {
	case s.trickplaySem <- struct{}{}:
		defer func() { <-s.trickplaySem }()
	case <-ctx.Done():
		return "", "", ctx.Err()
	}

	s.opMu.Lock()
	root, openErr := openDownloadRoot(item.DownloadDirectory, item.Path)
	if openErr != nil {
		s.opMu.Unlock()
		return "", "", openErr
	}
	file, openErr := root.Open(item.Path)
	root.Close()
	if openErr != nil {
		s.opMu.Unlock()
		return "", "", openErr
	}
	fileInfo, statErr := file.Stat()
	if statErr != nil || !fileInfo.Mode().IsRegular() {
		file.Close()
		s.opMu.Unlock()
		return "", "", errors.New("media source is not a regular file")
	}
	sourceID, srcErr := s.media.addSource(file, s.mediaReference(item.DownloadDirectory, item.Path))
	s.opMu.Unlock()
	if srcErr != nil {
		file.Close()
		return "", "", srcErr
	}
	defer s.media.removeSource(sourceID)

	var duration float64
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	info, probeErr := s.media.probe(probeCtx, sourceID)
	cancel()
	if probeErr == nil && info.Duration > 0 {
		duration = info.Duration
	}
	if duration <= 0 {
		duration = 600
	}
	interval, tileCount := computeTrickplayInterval(duration)
	rows := (tileCount + trickplayCols - 1) / trickplayCols
	if rows < 1 {
		rows = 1
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	tmpSprite := spritePath + ".tmp.jpg"
	vf := fmt.Sprintf("fps=1/%.2f,scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:color=black,tile=%dx%d",
		interval, trickplayTileWidth, trickplayTileHeight, trickplayTileWidth, trickplayTileHeight, trickplayCols, rows)
	genCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(genCtx, s.media.ffmpeg,
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-max_alloc", "268435456",
		"-protocol_whitelist", "http,tcp",
		"-format_whitelist", inputFormats,
		"-skip_frame", "nokey",
		"-i", s.media.baseURL+"/"+sourceID,
		"-frames:v", "1",
		"-vf", vf,
		"-q:v", "6",
		"-y", tmpSprite,
	)
	cmd.WaitDelay = 3 * time.Second
	stderr := &limitedBuffer{limit: 16 << 10}
	cmd.Stderr = stderr
	if runErr := cmd.Run(); runErr != nil {
		_ = os.Remove(tmpSprite)
		return "", "", fmt.Errorf("ffmpeg trickplay: %w (%s)", runErr, strings.TrimSpace(string(stderr.data)))
	}
	if err = os.Rename(tmpSprite, spritePath); err != nil {
		_ = os.Remove(tmpSprite)
		return "", "", err
	}
	spriteURL := fmt.Sprintf("/api/media/trickplay/%s/sprite.jpg", item.ID)
	vtt := buildTrickplayVTT(spriteURL, tileCount, trickplayCols, trickplayTileWidth, trickplayTileHeight, interval)
	tmpVTT := vttPath + ".tmp"
	if err = os.WriteFile(tmpVTT, []byte(vtt), 0o600); err != nil {
		return "", "", err
	}
	if err = os.Rename(tmpVTT, vttPath); err != nil {
		return "", "", err
	}
	return vttPath, spritePath, nil
}

func (s *Server) serveMediaTrickplay(w http.ResponseWriter, r *http.Request, rest string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	itemID, asset, ok := strings.Cut(strings.Trim(rest, "/"), "/")
	if !ok || itemID == "" || strings.ContainsAny(itemID, `/\.`) {
		http.NotFound(w, r)
		return
	}
	if asset != "vtt" && asset != "sprite.jpg" {
		http.NotFound(w, r)
		return
	}
	if s.mediaLibrary == nil {
		http.NotFound(w, r)
		return
	}
	item, found := s.mediaLibrary.playbackItem(itemID)
	if !found {
		http.NotFound(w, r)
		return
	}
	vttPath, spritePath, err := s.ensureTrickplay(r.Context(), item)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	target := vttPath
	contentType := "text/vtt; charset=utf-8"
	if asset == "sprite.jpg" {
		target = spritePath
		contentType = "image/jpeg"
	}
	file, err := os.Open(target)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("ETag", fmt.Sprintf(`"tp-%x-%x"`, stat.ModTime().UnixNano(), stat.Size()))
	http.ServeContent(w, r, stat.Name(), stat.ModTime(), file)
}
