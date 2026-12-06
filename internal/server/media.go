package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math"
	"math/bits"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxMediaJobs        = 2
	maxMediaBytes       = 8 << 30
	maxDirectMediaBytes = 48 << 30
	minMediaFreeBytes   = 512 << 20
	maxHLSAudioTracks   = 6
	mediaIdleLimit      = 30 * time.Minute
	inputFormats        = "mov,matroska,webm,avi,asf,ogg,mp3,flac,wav,aac,mpegts,mpeg,m4v,h264,hevc,flv,aiff,ac3,dts,amr,ape,rm"
)

type mediaStream struct {
	Index           int     `json:"index"`
	Type            string  `json:"type"`
	Codec           string  `json:"codec"`
	Language        string  `json:"language"`
	Title           string  `json:"title"`
	Width           int     `json:"width,omitempty"`
	Height          int     `json:"height,omitempty"`
	FrameRate       float64 `json:"frameRate,omitempty"`
	HDR             string  `json:"hdr,omitempty"`
	DoViProfile     int     `json:"doviProfile,omitempty"`
	BitRate         int64   `json:"bitRate,omitempty"`
	Channels        int     `json:"channels,omitempty"`
	ChannelLayout   string  `json:"channelLayout,omitempty"`
	Default         bool    `json:"default,omitempty"`
	Forced          bool    `json:"forced,omitempty"`
	PixelFormat     string  `json:"pixelFormat,omitempty"`
	ColorTransfer   string  `json:"-"`
	ColorSpace      string  `json:"-"`
	ColorPrimaries  string  `json:"-"`
	DoViCompatID    int     `json:"-"`
	BrowserCaptions *bool   `json:"browserCaptions,omitempty"`
}

func (s mediaStream) isProprietaryDoVi() bool {
	if s.DoViProfile == 5 {
		return true
	}
	if s.HDR == "Dolby Vision" && s.DoViProfile != 0 && s.DoViProfile != 7 && s.DoViProfile != 8 && s.DoViCompatID == 0 {
		tr := strings.ToLower(strings.TrimSpace(s.ColorTransfer))
		if tr != "smpte2084" && tr != "arib-std-b67" {
			return true
		}
	}
	return false
}

func (s mediaStream) needsHDRTonemap() bool {
	if s.isProprietaryDoVi() {
		return false
	}
	if s.HDR != "" {
		return true
	}
	tr := strings.ToLower(strings.TrimSpace(s.ColorTransfer))
	return tr == "smpte2084" || tr == "arib-std-b67"
}

func hdrTonemapFilter(video *mediaStream, scaleExpr string) string {
	isMissing := func(v string) bool {
		v = strings.ToLower(strings.TrimSpace(v))
		return v == "" || v == "unknown" || v == "unspecified" || v == "reserved"
	}
	var inOpts []string
	if isMissing(video.ColorPrimaries) {
		inOpts = append(inOpts, "pin=bt2020")
	}
	if isMissing(video.ColorSpace) {
		inOpts = append(inOpts, "min=bt2020nc")
	}
	if isMissing(video.ColorTransfer) {
		if strings.EqualFold(video.HDR, "HLG") {
			inOpts = append(inOpts, "tin=arib-std-b67")
		} else {
			inOpts = append(inOpts, "tin=smpte2084")
		}
	}
	inOpts = append(inOpts, "t=linear", "npl=100")
	return "zscale=" + strings.Join(inOpts, ":") + ",format=gbrpf32le,zscale=p=bt709,tonemap=tonemap=hable:desat=0,zscale=t=bt709:m=bt709:r=tv," + scaleExpr + ",format=yuv420p"
}

type mediaChapter struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Title string  `json:"title"`
	Kind  string  `json:"kind,omitempty"`
}

type mediaInfo struct {
	Tags            map[string]string `json:"-"`
	Duration        float64           `json:"duration"`
	Format          string            `json:"format"`
	BitRate         int64             `json:"bitRate,omitempty"`
	Streams         []mediaStream     `json:"streams"`
	Chapters        []mediaChapter    `json:"chapters,omitempty"`
	Sidecars        []sidecarSubtitle `json:"sidecars,omitempty"`
	Transcoding     bool              `json:"transcoding"`
	HardwareEncoder string            `json:"hardwareEncoder,omitempty"`
	Streaming       bool              `json:"streaming,omitempty"`
}

type mediaOptions struct {
	Path             string  `json:"path,omitempty"`
	ItemID           string  `json:"itemId,omitempty"`
	Audio            *int    `json:"audio,omitempty"`
	Subtitle         *int    `json:"subtitle,omitempty"`
	Mode             string  `json:"mode"`
	MaxHeight        int     `json:"maxHeight,omitempty"`
	Start            float64 `json:"start,omitempty"`
	AllowHEVC        bool    `json:"allowHevc,omitempty"`
	AllowHEVC10      *bool   `json:"allowHevc10,omitempty"`
	AllowDolbyVision bool    `json:"allowDolbyVision,omitempty"`
	AllowAV1         bool    `json:"allowAv1,omitempty"`
	MultiAudio       bool    `json:"multiAudio,omitempty"`
	Stream           bool    `json:"stream,omitempty"`
	hwEncoder        string
	tonemap          bool
}

type mediaJob struct {
	ID          string  `json:"id"`
	Status      string  `json:"status"`
	URL         string  `json:"url"`
	StartOffset float64 `json:"startOffset,omitempty"`
	DirectVideo bool    `json:"directVideo,omitempty"`
	HWAccel     string  `json:"hwAccel,omitempty"`
	MaxHeight   int     `json:"maxHeight,omitempty"`
	VideoCodec  string  `json:"videoCodec,omitempty"`
	AudioCodec  string  `json:"audioCodec,omitempty"`
	AudioTracks []int   `json:"audioTracks,omitempty"`
	Resolution  string  `json:"resolution,omitempty"`
	Error       string  `json:"error,omitempty"`
	name, dir   string
	touched     time.Time
	cancel      context.CancelFunc
	done        chan struct{}
	readMu      *sync.RWMutex
}

type mediaSource struct {
	mu         sync.RWMutex
	file       *os.File
	info       os.FileInfo
	openStream func(context.Context) (io.ReadSeekCloser, string, bool, error)
	name       string
	cacheKey   string
	internal   bool
}

type mediaManager struct {
	available       bool
	ffmpeg, ffprobe string
	hwOnce          sync.Once
	hwEncoder       string
	hasTonemap      bool
	baseURL, dir    string
	subDir          string
	tempSubDir      bool
	server          *http.Server
	mu              sync.Mutex
	jobs            map[string]*mediaJob
	sources         map[string]*mediaSource
	probeCache      map[string]mediaInfo
	bgSubs          map[string]*bgSubtitleJob
	probes          chan struct{}
	subSem          chan struct{}
	bgSubSem        chan struct{}
	stop            chan struct{}
	stopped         chan struct{}
	closeOnce       sync.Once
}

func randomID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(value[:])
}

func (s *Server) mediaCacheRoot() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "cloud-torrent-media")
	}
	if strings.TrimSpace(s.ConfigPath) != "" {
		if abs, err := filepath.Abs(s.ConfigPath); err == nil {
			return filepath.Join(filepath.Dir(abs), ".cache", "cloud-torrent-media")
		}
	}
	return ""
}

func prepareMediaCacheDir(cacheRoot string) (string, error) {
	if strings.TrimSpace(cacheRoot) != "" {
		if err := os.MkdirAll(cacheRoot, 0700); err == nil {
			if entries, readErr := os.ReadDir(cacheRoot); readErr == nil {
				for _, entry := range entries {
					if entry.IsDir() && strings.HasPrefix(entry.Name(), "session-") {
						_ = os.RemoveAll(filepath.Join(cacheRoot, entry.Name()))
					}
				}
			}
			if dir, mkErr := os.MkdirTemp(cacheRoot, "session-*"); mkErr == nil {
				return dir, nil
			}
		}
	}
	return os.MkdirTemp("", "cloud-torrent-media-*")
}

func newMediaManager() (*mediaManager, error) {
	return newMediaManagerWithCacheRoot("")
}

func newMediaManagerWithCacheRoot(cacheRoot string) (*mediaManager, error) {
	m := &mediaManager{
		jobs: make(map[string]*mediaJob), sources: make(map[string]*mediaSource),
		probeCache: make(map[string]mediaInfo), bgSubs: make(map[string]*bgSubtitleJob),
		probes: make(chan struct{}, maxMediaJobs), subSem: make(chan struct{}, 4), bgSubSem: make(chan struct{}, 1),
		stop: make(chan struct{}), stopped: make(chan struct{}),
	}
	var err error
	m.ffmpeg, err = exec.LookPath("ffmpeg")
	if err == nil {
		m.ffprobe, err = exec.LookPath("ffprobe")
	}
	m.available = err == nil
	if m.available {
		m.dir, err = prepareMediaCacheDir(cacheRoot)
		if err != nil {
			return nil, fmt.Errorf("media cache: %w", err)
		}
		if trimmedRoot := strings.TrimSpace(cacheRoot); trimmedRoot != "" {
			subDir := filepath.Join(trimmedRoot, "subtitles")
			if mkErr := os.MkdirAll(subDir, 0700); mkErr == nil {
				pruneSubtitleCacheDir(subDir, maxSubtitleCacheBytes, true)
				m.subDir = subDir
			}
		}
		if m.subDir == "" {
			if subDir, mkErr := os.MkdirTemp("", "cloud-torrent-subtitles-*"); mkErr == nil {
				m.subDir = subDir
				m.tempSubDir = true
			}
		}
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Remove(m.dir)
			if m.tempSubDir && m.subDir != "" {
				_ = os.RemoveAll(m.subDir)
			}
			return nil, fmt.Errorf("media source listener: %w", err)
		}
		m.baseURL = "http://" + listener.Addr().String()
		// FFmpeg reads a seekable, already-open file over a tokenized loopback URL.
		// This preserves rooted filesystem confinement without copying whole movies.
		m.server = &http.Server{Handler: http.HandlerFunc(m.serveSource), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
		go func() {
			if err := m.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("Media source server: %v", err)
			}
		}()
	}
	go m.expire()
	return m, nil
}

func (m *mediaManager) detectCapabilities() {
	if m == nil || !m.available || m.ffmpeg == "" {
		return
	}
	m.hwOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, m.ffmpeg, "-hide_banner", "-encoders").Output(); err == nil {
			text := string(out)
			if strings.Contains(text, "h264_nvenc") {
				if _, statErr := os.Stat("/dev/nvidiactl"); statErr == nil {
					m.hwEncoder = "h264_nvenc"
				}
			}
			if m.hwEncoder == "" && strings.Contains(text, "h264_qsv") {
				if _, statErr := os.Stat("/dev/dri/renderD128"); statErr == nil {
					m.hwEncoder = "h264_qsv"
				}
			}
			if m.hwEncoder == "" && strings.Contains(text, "h264_vaapi") {
				if _, statErr := os.Stat("/dev/dri/renderD128"); statErr == nil {
					m.hwEncoder = "h264_vaapi"
				}
			}
		}
		ctxF, cancelF := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancelF()
		if out, err := exec.CommandContext(ctxF, m.ffmpeg, "-hide_banner", "-filters").Output(); err == nil {
			text := string(out)
			m.hasTonemap = strings.Contains(text, " zscale ") && strings.Contains(text, " tonemap ")
		}
	})
}

func (m *mediaManager) detectedHardwareEncoder() string {
	m.detectCapabilities()
	return m.hwEncoder
}

func (m *mediaManager) serveSource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	m.mu.Lock()
	source := m.sources[strings.TrimPrefix(r.URL.Path, "/")]
	if source != nil {
		source.mu.RLock()
	}
	m.mu.Unlock()
	if source == nil {
		http.NotFound(w, r)
		return
	}
	defer source.mu.RUnlock()
	w.Header().Set("Content-Type", "application/octet-stream")
	if source.openStream != nil {
		streamReader, fileName, sizeKnown, err := source.openStream(r.Context())
		if err != nil {
			http.Error(w, "Media stream unavailable", http.StatusServiceUnavailable)
			return
		}
		defer streamReader.Close()
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		if !sizeKnown {
			w.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead {
				_, _ = io.Copy(w, streamReader)
			}
			return
		}
		http.ServeContent(w, r, fileName, time.Time{}, streamReader)
		return
	}
	http.ServeContent(w, r, source.info.Name(), source.info.ModTime(), io.NewSectionReader(source.file, 0, source.info.Size()))
}

func (m *mediaManager) addSource(file *os.File, name string) (string, error) {
	return m.registerSource(file, name, false)
}

func (m *mediaManager) addInternalSource(file *os.File, name string) (string, error) {
	return m.registerSource(file, name, true)
}

func (m *mediaManager) registerSource(file *os.File, name string, internal bool) (string, error) {
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	id := randomID()
	cacheKey := subtitleFileCacheKey(name, info)
	m.mu.Lock()
	m.sources[id] = &mediaSource{file: file, info: info, name: name, cacheKey: cacheKey, internal: internal}
	m.mu.Unlock()
	return id, nil
}

func (m *mediaManager) addStreamSource(openFn func(context.Context) (io.ReadSeekCloser, string, bool, error), name string) string {
	id := randomID()
	m.mu.Lock()
	m.sources[id] = &mediaSource{openStream: openFn, name: name}
	m.mu.Unlock()
	return id
}

func (m *mediaManager) hasSource(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sources[id] != nil
}

func (m *mediaManager) removeSource(id string) {
	m.mu.Lock()
	source := m.sources[id]
	delete(m.sources, id)
	m.mu.Unlock()
	if source != nil {
		source.mu.Lock()
		if source.file != nil {
			source.file.Close()
		}
		source.mu.Unlock()
	}
}

type limitedBuffer struct {
	data  []byte
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > b.limit {
		p = p[len(p)-b.limit:]
	}
	if extra := len(b.data) + len(p) - b.limit; extra > 0 {
		b.data = b.data[extra:]
	}
	b.data = append(b.data, p...)
	return n, nil
}

func parseProbeFrameRate(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0/0" {
		return 0
	}
	if numStr, denStr, ok := strings.Cut(raw, "/"); ok {
		num, err1 := strconv.ParseFloat(numStr, 64)
		den, err2 := strconv.ParseFloat(denStr, 64)
		if err1 == nil && err2 == nil && den > 0 && num > 0 {
			fps := math.Round((num/den)*1000) / 1000
			if fps > 0 && fps <= 240 {
				return fps
			}
		}
		return 0
	}
	fps, err := strconv.ParseFloat(raw, 64)
	if err == nil && fps > 0 && fps <= 240 {
		return math.Round(fps*1000) / 1000
	}
	return 0
}

func detectProbeHDR(colorTransfer, colorSpace, codecTag string, sideData []probeSideData) (hdr string, doviProfile, doviCompat int) {
	for _, sd := range sideData {
		lower := strings.ToLower(sd.Type)
		if strings.Contains(lower, "dovi") || strings.Contains(lower, "dolby vision") || sd.DvProfile > 0 {
			return "Dolby Vision", sd.DvProfile, sd.DvCompatID
		}
		if strings.Contains(lower, "hdr10+") || strings.Contains(lower, "dynamic hdr") {
			return "HDR10+", 0, 0
		}
	}
	tagLower := strings.ToLower(strings.TrimSpace(codecTag))
	if strings.HasPrefix(tagLower, "dvh1") || strings.HasPrefix(tagLower, "dvhe") {
		return "Dolby Vision", 0, 0
	}
	switch strings.ToLower(strings.TrimSpace(colorTransfer)) {
	case "smpte2084":
		return "HDR10", 0, 0
	case "arib-std-b67":
		return "HLG", 0, 0
	}
	if strings.Contains(strings.ToLower(colorSpace), "bt2020") && strings.TrimSpace(colorTransfer) != "" &&
		!strings.EqualFold(colorTransfer, "bt709") {
		return "HDR", 0, 0
	}
	return "", 0, 0
}

type probeSideData struct {
	Type       string `json:"side_data_type"`
	DvProfile  int    `json:"dv_profile"`
	DvCompatID int    `json:"dv_bl_signal_compatibility_id"`
}

func classifyChapterKind(title string) string {
	lower := strings.ToLower(strings.TrimSpace(title))
	switch {
	case lower == "op" || strings.Contains(lower, "intro") || strings.Contains(lower, "opening") || strings.Contains(lower, "prologue"):
		return "intro"
	case strings.Contains(lower, "recap") || strings.Contains(lower, "previously"):
		return "recap"
	case lower == "ed" || strings.Contains(lower, "ending") || strings.Contains(lower, "credits") || strings.Contains(lower, "outro"):
		return "credits"
	default:
		return ""
	}
}

func cloneMediaInfo(info mediaInfo) mediaInfo {
	out := info
	if info.Streams != nil {
		out.Streams = make([]mediaStream, len(info.Streams))
		for i, st := range info.Streams {
			if st.BrowserCaptions != nil {
				val := *st.BrowserCaptions
				st.BrowserCaptions = &val
			}
			out.Streams[i] = st
		}
	}
	if info.Chapters != nil {
		out.Chapters = append([]mediaChapter(nil), info.Chapters...)
	}
	if info.Tags != nil {
		out.Tags = make(map[string]string, len(info.Tags))
		for k, v := range info.Tags {
			out.Tags[k] = v
		}
	}
	out.Sidecars = nil
	return out
}

func (m *mediaManager) probe(ctx context.Context, sourceID string) (mediaInfo, error) {
	var probeKey string
	m.mu.Lock()
	if src := m.sources[sourceID]; src != nil && !src.internal && src.openStream == nil && src.cacheKey != "" && m.ffprobe != "" {
		probeKey = m.ffprobe + "|" + src.cacheKey
		if cached, ok := m.probeCache[probeKey]; ok {
			m.mu.Unlock()
			return cloneMediaInfo(cached), nil
		}
	}
	m.mu.Unlock()

	select {
	case m.probes <- struct{}{}:
		defer func() { <-m.probes }()
	default:
		return mediaInfo{}, errors.New("media probing is busy; try again shortly")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.ffprobe, "-v", "error", "-max_alloc", "268435456", "-protocol_whitelist", "http,tcp",
		"-format_whitelist", inputFormats, "-show_format", "-show_streams", "-show_chapters", "-of", "json", m.baseURL+"/"+sourceID)
	cmd.WaitDelay = 3 * time.Second
	output := &limitedBuffer{limit: 2 << 20}
	stderr := &limitedBuffer{limit: 16 << 10}
	cmd.Stdout, cmd.Stderr = output, stderr
	if err := cmd.Run(); err != nil {
		log.Printf("Probe media: %v: %s", err, stderr.data)
		return mediaInfo{}, errors.New("unable to inspect this media file; it may be incomplete, damaged, or unsupported")
	}
	var raw struct {
		Streams []struct {
			Index          int             `json:"index"`
			CodecType      string          `json:"codec_type"`
			CodecName      string          `json:"codec_name"`
			CodecTagString string          `json:"codec_tag_string"`
			PixelFormat    string          `json:"pix_fmt"`
			Width          int             `json:"width"`
			Height         int             `json:"height"`
			AvgFrameRate   string          `json:"avg_frame_rate"`
			RFrameRate     string          `json:"r_frame_rate"`
			ColorTransfer  string          `json:"color_transfer"`
			ColorSpace     string          `json:"color_space"`
			ColorPrimaries string          `json:"color_primaries"`
			BitRate        string          `json:"bit_rate"`
			Channels       int             `json:"channels"`
			ChannelLayout  string          `json:"channel_layout"`
			SideDataList   []probeSideData `json:"side_data_list"`
			Tags           struct {
				Language string `json:"language"`
				Title    string `json:"title"`
			} `json:"tags"`
			Disposition struct {
				AttachedPic int `json:"attached_pic"`
				Default     int `json:"default"`
				Forced      int `json:"forced"`
			} `json:"disposition"`
		} `json:"streams"`
		Chapters []struct {
			StartTime string `json:"start_time"`
			EndTime   string `json:"end_time"`
			Tags      struct {
				Title string `json:"title"`
			} `json:"tags"`
		} `json:"chapters"`
		Format struct {
			Duration string            `json:"duration"`
			BitRate  string            `json:"bit_rate"`
			Name     string            `json:"format_name"`
			Tags     map[string]string `json:"tags"`
		} `json:"format"`
	}
	if err := json.Unmarshal(output.data, &raw); err != nil {
		return mediaInfo{}, errors.New("invalid media inspection response")
	}
	info := mediaInfo{Format: raw.Format.Name, Transcoding: true, Streams: []mediaStream{}}
	info.Tags = make(map[string]string, len(raw.Format.Tags))
	for key, value := range raw.Format.Tags {
		info.Tags[strings.ToLower(key)] = value
	}
	if raw.Format.Duration != "" {
		duration, err := strconv.ParseFloat(raw.Format.Duration, 64)
		if err != nil || math.IsNaN(duration) || math.IsInf(duration, 0) || duration < 0 {
			return mediaInfo{}, errors.New("invalid media duration")
		}
		info.Duration = duration
	}
	if br, err := strconv.ParseInt(strings.TrimSpace(raw.Format.BitRate), 10, 64); err == nil && br > 0 {
		info.BitRate = br
	}
	for _, stream := range raw.Streams {
		if stream.Disposition.AttachedPic != 0 {
			continue
		}
		if stream.CodecType == "audio" || stream.CodecType == "video" || stream.CodecType == "subtitle" {
			var streamBitRate int64
			if br, err := strconv.ParseInt(strings.TrimSpace(stream.BitRate), 10, 64); err == nil && br > 0 {
				streamBitRate = br
			}
			fps := parseProbeFrameRate(stream.AvgFrameRate)
			if fps == 0 {
				fps = parseProbeFrameRate(stream.RFrameRate)
			}
			item := mediaStream{
				Index:          stream.Index,
				Type:           stream.CodecType,
				Codec:          stream.CodecName,
				Language:       stream.Tags.Language,
				Title:          stream.Tags.Title,
				Width:          max(stream.Width, 0),
				Height:         max(stream.Height, 0),
				FrameRate:      fps,
				BitRate:        streamBitRate,
				Channels:       max(stream.Channels, 0),
				ChannelLayout:  boundedSearchValue(stream.ChannelLayout, 32),
				Default:        stream.Disposition.Default != 0,
				Forced:         stream.Disposition.Forced != 0,
				PixelFormat:    stream.PixelFormat,
				ColorTransfer:  stream.ColorTransfer,
				ColorSpace:     stream.ColorSpace,
				ColorPrimaries: stream.ColorPrimaries,
			}
			if stream.CodecType == "video" {
				item.HDR, item.DoViProfile, item.DoViCompatID = detectProbeHDR(stream.ColorTransfer, stream.ColorSpace, stream.CodecTagString, stream.SideDataList)
			}
			if stream.CodecType == "subtitle" {
				supported := browserSubtitleCodec(stream.CodecName)
				item.BrowserCaptions = &supported
			}
			info.Streams = append(info.Streams, item)
		}
	}
	for i, ch := range raw.Chapters {
		if len(info.Chapters) >= 80 {
			break
		}
		startSec, err1 := strconv.ParseFloat(ch.StartTime, 64)
		endSec, err2 := strconv.ParseFloat(ch.EndTime, 64)
		if err1 != nil || err2 != nil || math.IsNaN(startSec) || math.IsNaN(endSec) || endSec <= startSec || startSec < 0 {
			continue
		}
		title := boundedSearchValue(strings.TrimSpace(ch.Tags.Title), 120)
		if title == "" {
			title = fmt.Sprintf("Chapter %d", i+1)
		}
		info.Chapters = append(info.Chapters, mediaChapter{
			Start: math.Round(startSec*10) / 10,
			End:   math.Round(endSec*10) / 10,
			Title: title,
			Kind:  classifyChapterKind(title),
		})
	}
	if probeKey != "" {
		m.mu.Lock()
		if m.probeCache == nil {
			m.probeCache = make(map[string]mediaInfo)
		}
		if len(m.probeCache) >= 256 {
			for k := range m.probeCache {
				delete(m.probeCache, k)
				break
			}
		}
		m.probeCache[probeKey] = cloneMediaInfo(info)
		m.mu.Unlock()
	}
	return info, nil
}

func mediaArgs(source, directory string, info mediaInfo, options mediaOptions) ([]string, error) {
	var video, audio, subtitle *mediaStream
	subtitleOrdinal, subtitleCount := -1, 0
	for i := range info.Streams {
		stream := &info.Streams[i]
		switch stream.Type {
		case "video":
			if video == nil {
				video = stream
			}
		case "audio":
			if options.Audio != nil && stream.Index == *options.Audio || options.Audio == nil && audio == nil {
				audio = stream
			}
		case "subtitle":
			if options.Subtitle != nil && stream.Index == *options.Subtitle {
				subtitle, subtitleOrdinal = stream, subtitleCount
			}
			subtitleCount++
		}
	}
	if options.Audio != nil && audio == nil {
		return nil, errors.New("selected audio track does not exist")
	}
	if options.Subtitle != nil && subtitle == nil {
		return nil, errors.New("selected subtitle track does not exist")
	}
	if video == nil && audio == nil {
		return nil, errors.New("no playable audio or video stream")
	}
	args := []string{"-hide_banner", "-loglevel", "warning", "-nostdin", "-y", "-threads", "2", "-max_alloc", "268435456",
		"-protocol_whitelist", "http,tcp", "-format_whitelist", inputFormats}
	if options.hwEncoder == "h264_vaapi" {
		args = append(args, "-vaapi_device", "/dev/dri/renderD128")
	}
	if options.Start > 0 && !math.IsNaN(options.Start) && !math.IsInf(options.Start, 0) {
		args = append(args, "-ss", fmt.Sprintf("%.3f", options.Start))
	}
	args = append(args, "-i", source, "-map_metadata", "-1", "-map_chapters", "-1")

	useFMP4 := false
	maxHeight := 0
	switch options.MaxHeight {
	case 480, 720, 1080, 2160:
		maxHeight = options.MaxHeight
	}
	needsDownscale := video != nil && maxHeight > 0 && (video.Height == 0 || video.Height > maxHeight)
	multiAudios := selectMultiAudioStreams(info, audio, video != nil && subtitle == nil && options.MultiAudio)

	if video != nil {
		args = append(args, "-map", "0:"+strconv.Itoa(video.Index))
		is10Bit := isHighBitDepthPixelFormat(video.PixelFormat)
		hevcBitDepthOK := !is10Bit || options.AllowHEVC10 == nil || *options.AllowHEVC10
		proprietaryDoVi := video.isProprietaryDoVi()
		hevcColorOK := !proprietaryDoVi || options.AllowDolbyVision
		isH264Direct := options.Mode != "transcode" && !needsDownscale && subtitle == nil && video.Codec == "h264" &&
			(video.PixelFormat == "" || video.PixelFormat == "yuv420p" || video.PixelFormat == "yuvj420p")
		isHEVCDirect := options.Mode != "transcode" && !needsDownscale && subtitle == nil && options.AllowHEVC && hevcBitDepthOK && hevcColorOK && video.Codec == "hevc"
		isAV1Direct := options.Mode != "transcode" && !needsDownscale && subtitle == nil && options.AllowAV1 && video.Codec == "av1"
		copyBitRate := strconv.FormatInt(nominalVideoCopyBitRate(info, video), 10)
		if isH264Direct {
			args = append(args, "-c:v", "copy", "-b:v:0", copyBitRate)
		} else if isHEVCDirect {
			useFMP4 = true
			if proprietaryDoVi && options.AllowDolbyVision {
				args = append(args, "-c:v", "copy", "-b:v:0", copyBitRate, "-tag:v", "dvh1", "-strict", "unofficial")
			} else {
				args = append(args, "-c:v", "copy", "-b:v:0", copyBitRate, "-tag:v", "hvc1")
			}
		} else if isAV1Direct {
			useFMP4 = true
			args = append(args, "-c:v", "copy", "-b:v:0", copyBitRate)
		} else {
			scaleExpr := "scale=trunc(iw/2)*2:trunc(ih/2)*2"
			if maxHeight > 0 {
				scaleExpr = fmt.Sprintf("scale=-2:'min(ih,%d)'", maxHeight)
			}
			filters := scaleExpr + ",format=yuv420p"
			if video.needsHDRTonemap() && options.tonemap {
				filters = hdrTonemapFilter(video, scaleExpr)
			}
			if subtitle != nil {
				if !textSubtitleCodec(subtitle.Codec) {
					return nil, errors.New("bitmap subtitles are not supported by compatible playback; upload an SRT/VTT subtitle or use an external player")
				}
				filters = "subtitles=filename='" + strings.ReplaceAll(source, ":", `\:`) + "':si=" + strconv.Itoa(subtitleOrdinal) + "," + filters
			}
			var rateLimit []string
			switch maxHeight {
			case 480:
				rateLimit = []string{"-maxrate", "2000k", "-bufsize", "4000k"}
			case 720:
				rateLimit = []string{"-maxrate", "4500k", "-bufsize", "9000k"}
			case 1080:
				rateLimit = []string{"-maxrate", "9000k", "-bufsize", "18000k"}
			case 2160:
				rateLimit = []string{"-maxrate", "20000k", "-bufsize", "40000k"}
			}
			// FFmpeg's HLS master playlist muxer needs a non-zero video rate when CRF/CQ transcoding
			// into multi-audio fMP4 master.m3u8; otherwise hlsenc refuses to write master.m3u8.
			if len(rateLimit) == 0 && len(multiAudios) >= 2 {
				if video.Height > 1080 {
					rateLimit = []string{"-maxrate", "20000k", "-bufsize", "40000k"}
				} else {
					rateLimit = []string{"-maxrate", "12000k", "-bufsize", "24000k"}
				}
			}
			switch options.hwEncoder {
			case "h264_nvenc":
				args = append(args, "-vf", filters, "-filter_threads", "1", "-c:v", "h264_nvenc",
					"-preset", "p3", "-cq", "23", "-force_key_frames", "expr:gte(t,n_forced*4)")
			case "h264_qsv":
				args = append(args, "-vf", filters, "-filter_threads", "1", "-c:v", "h264_qsv",
					"-preset", "veryfast", "-global_quality", "23", "-force_key_frames", "expr:gte(t,n_forced*4)")
			case "h264_vaapi":
				vaFilters := filters + ",hwupload"
				args = append(args, "-vf", vaFilters, "-filter_threads", "1", "-c:v", "h264_vaapi",
					"-qp", "23", "-force_key_frames", "expr:gte(t,n_forced*4)")
			default:
				args = append(args, "-vf", filters, "-filter_threads", "1", "-c:v", "libx264", "-threads", "2",
					"-preset", "veryfast", "-crf", "22", "-force_key_frames", "expr:gte(t,n_forced*4)")
			}
			args = append(args, rateLimit...)
		}
	} else if subtitle != nil {
		return nil, errors.New("subtitles require a video stream")
	}
	if len(multiAudios) >= 2 {
		useFMP4 = true
		allAACSameChannels := true
		firstChannels := multiAudios[0].Channels
		for _, a := range multiAudios {
			if a.Codec != "aac" || a.Channels != firstChannels {
				allAACSameChannels = false
				break
			}
		}
		for k, a := range multiAudios {
			idxStr := strconv.Itoa(k)
			args = append(args, "-map", "0:"+strconv.Itoa(a.Index))
			if a.Codec == "aac" && (a.Channels == 0 || a.Channels <= 2 || allAACSameChannels) && options.Mode != "transcode" {
				args = append(args, "-c:a:"+idxStr, "copy", "-b:a:"+idxStr, strconv.FormatInt(nominalAudioCopyBitRate(a), 10))
			} else if a.Channels >= 6 {
				args = append(args, "-filter:a:"+idxStr, "aresample=ocl=stereo:clev=1.0:slev=0.707", "-c:a:"+idxStr, "aac", "-b:a:"+idxStr, "256k", "-ac:a:"+idxStr, "2")
			} else {
				args = append(args, "-c:a:"+idxStr, "aac", "-b:a:"+idxStr, "192k", "-ac:a:"+idxStr, "2")
			}
		}
	} else if audio != nil {
		args = append(args, "-map", "0:"+strconv.Itoa(audio.Index))
		if audio.Codec == "aac" && options.Mode != "transcode" {
			if useFMP4 {
				args = append(args, "-c:a", "copy", "-b:a", strconv.FormatInt(nominalAudioCopyBitRate(audio), 10))
			} else {
				args = append(args, "-c:a", "copy")
			}
		} else if audio.Channels >= 6 {
			args = append(args, "-af", "aresample=ocl=stereo:clev=1.0:slev=0.707", "-c:a", "aac", "-b:a", "256k", "-ac", "2")
		} else {
			args = append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
		}
	}
	args = append(args, "-sn", "-dn", "-max_muxing_queue_size", "2048", "-f", "hls", "-hls_time", "4",
		"-hls_playlist_type", "event", "-hls_list_size", "0", "-hls_flags", "independent_segments+temp_file")
	if len(multiAudios) >= 2 {
		var varMap []string
		varMap = append(varMap, "v:0,name:v0,agroup:aud")
		defaultPicked := false
		for k, a := range multiAudios {
			isDefault := !defaultPicked && (audio != nil && a.Index == audio.Index || audio == nil && k == 0)
			defStr := "no"
			if isDefault {
				defStr = "yes"
				defaultPicked = true
			}
			entry := fmt.Sprintf("a:%d,name:a%d,agroup:aud,default:%s", k, k, defStr)
			if lang := sanitizeHLSAttrToken(a.Language); lang != "" {
				entry += ",language:" + lang
			}
			varMap = append(varMap, entry)
		}
		args = append(args, "-hls_segment_type", "fmp4", "-hls_fmp4_init_filename", "init_%v.mp4",
			"-master_pl_name", "master.m3u8", "-var_stream_map", strings.Join(varMap, " "),
			"-hls_segment_filename", filepath.Join(directory, "%v_%06d.m4s"), filepath.Join(directory, "%v.m3u8"))
	} else if useFMP4 {
		args = append(args, "-hls_segment_type", "fmp4", "-hls_fmp4_init_filename", "init.mp4",
			"-master_pl_name", "master.m3u8",
			"-hls_segment_filename", filepath.Join(directory, "%06d.m4s"), filepath.Join(directory, "index.m3u8"))
	} else {
		args = append(args, "-hls_segment_filename", filepath.Join(directory, "%06d.ts"), filepath.Join(directory, "index.m3u8"))
	}
	return args, nil
}

func nominalVideoCopyBitRate(info mediaInfo, video *mediaStream) int64 {
	if video != nil && video.BitRate > 0 {
		return video.BitRate
	}
	if info.BitRate > 0 {
		var audioSum int64
		for i := range info.Streams {
			if info.Streams[i].Type == "audio" && info.Streams[i].BitRate > 0 {
				audioSum += info.Streams[i].BitRate
			}
		}
		if rem := info.BitRate - audioSum; rem >= 256_000 {
			return rem
		}
		if info.BitRate >= 256_000 {
			return info.BitRate
		}
	}
	height := 0
	if video != nil {
		height = video.Height
	}
	switch {
	case height >= 2160:
		return 12_000_000
	case height >= 1440:
		return 8_000_000
	case height >= 1080:
		return 4_500_000
	case height >= 720:
		return 2_500_000
	default:
		return 1_500_000
	}
}

func nominalAudioCopyBitRate(audio *mediaStream) int64 {
	if audio != nil && audio.BitRate > 0 {
		return audio.BitRate
	}
	if audio != nil && audio.Channels >= 6 {
		return 384_000
	}
	return 192_000
}

func selectMultiAudioStreams(info mediaInfo, primary *mediaStream, enabled bool) []*mediaStream {
	if !enabled {
		return nil
	}
	var all []*mediaStream
	for i := range info.Streams {
		if info.Streams[i].Type == "audio" {
			all = append(all, &info.Streams[i])
		}
	}
	if len(all) < 2 {
		return nil
	}
	if len(all) <= maxHLSAudioTracks {
		return all
	}
	selected := make([]*mediaStream, 0, maxHLSAudioTracks)
	hasPrimary := false
	for _, st := range all {
		if len(selected) == maxHLSAudioTracks-1 && primary != nil && !hasPrimary && st.Index != primary.Index {
			continue
		}
		selected = append(selected, st)
		if primary != nil && st.Index == primary.Index {
			hasPrimary = true
		}
		if len(selected) == maxHLSAudioTracks {
			break
		}
	}
	return selected
}

func sanitizeHLSAttrToken(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(raw) && b.Len() < 12; i++ {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			b.WriteByte(ch)
		}
	}
	return b.String()
}

func (m *mediaManager) start(parent context.Context, source string, info mediaInfo, options mediaOptions) (mediaJob, error) {
	m.detectCapabilities()
	m.mu.Lock()
	defer m.mu.Unlock()
	input := m.sources[source]
	if input == nil {
		return mediaJob{}, errors.New("media source is no longer available")
	}
	if len(m.jobs) >= maxMediaJobs {
		return mediaJob{}, errors.New("compatible playback is busy; close another compatible player and try again")
	}
	id := randomID()
	directory := filepath.Join(m.dir, id)
	if err := os.Mkdir(directory, 0700); err != nil {
		return mediaJob{}, err
	}
	options.tonemap = m.hasTonemap
	args, err := mediaArgs(m.baseURL+"/"+source, directory, info, options)
	if err != nil {
		os.Remove(directory)
		return mediaJob{}, err
	}
	var fallbackArgs []string
	usesTonemap := false
	for _, arg := range args {
		if strings.Contains(arg, "tonemap=") {
			usesTonemap = true
			break
		}
	}
	if options.hwEncoder != "" || usesTonemap {
		swOpts := options
		swOpts.hwEncoder = ""
		swOpts.tonemap = false
		fallbackArgs, _ = mediaArgs(m.baseURL+"/"+source, directory, info, swOpts)
	}
	directVideo := slices.Contains(args, "copy") && slices.Contains(args, "-c:v")
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-c:v" {
			directVideo = args[i+1] == "copy"
			break
		}
	}
	var startOffset float64
	if options.Start > 0 && !math.IsNaN(options.Start) && !math.IsInf(options.Start, 0) {
		startOffset = options.Start
	}
	hwUsed := ""
	if !directVideo {
		hwUsed = options.hwEncoder
	}
	var videoStreamPtr, primaryAudioPtr, subtitlePtr *mediaStream
	for i := range info.Streams {
		st := &info.Streams[i]
		switch st.Type {
		case "video":
			if videoStreamPtr == nil {
				videoStreamPtr = st
			}
		case "audio":
			if options.Audio != nil && st.Index == *options.Audio || options.Audio == nil && primaryAudioPtr == nil {
				primaryAudioPtr = st
			}
		case "subtitle":
			if options.Subtitle != nil && st.Index == *options.Subtitle {
				subtitlePtr = st
			}
		}
	}
	multi := selectMultiAudioStreams(info, primaryAudioPtr, videoStreamPtr != nil && subtitlePtr == nil && options.MultiAudio)
	var audioTracks []int
	if len(multi) >= 2 {
		audioTracks = make([]int, 0, len(multi))
		for _, a := range multi {
			audioTracks = append(audioTracks, a.Index)
		}
	}
	primaryAudioCopyFlag := "-c:a"
	if len(multi) >= 2 {
		primaryOrdinal := 0
		if primaryAudioPtr != nil {
			for k, a := range multi {
				if a.Index == primaryAudioPtr.Index {
					primaryOrdinal = k
					break
				}
			}
		}
		primaryAudioCopyFlag = "-c:a:" + strconv.Itoa(primaryOrdinal)
	}
	directAudio := false
	for i := 0; i+1 < len(args); i++ {
		if args[i] == primaryAudioCopyFlag {
			directAudio = args[i+1] == "copy"
			break
		}
	}
	var videoCodec, audioCodec, resolution string
	if videoStreamPtr != nil {
		if directVideo {
			videoCodec = strings.ToUpper(videoStreamPtr.Codec)
		} else {
			videoCodec = "H.264"
		}
		if options.MaxHeight > 0 && (videoStreamPtr.Height == 0 || videoStreamPtr.Height > options.MaxHeight) {
			resolution = fmt.Sprintf("%dp", options.MaxHeight)
		} else if videoStreamPtr.Height > 0 && videoStreamPtr.Width > 0 {
			resolution = fmt.Sprintf("%dx%d", videoStreamPtr.Width, videoStreamPtr.Height)
		}
	}
	if primaryAudioPtr != nil {
		if directAudio {
			audioCodec = "AAC Copy"
		} else if primaryAudioPtr.Channels >= 6 {
			audioCodec = "AAC Cinema Stereo"
		} else {
			audioCodec = "AAC Stereo"
		}
	}
	playlistEntry := "index.m3u8"
	if slices.Contains(args, "master.m3u8") {
		playlistEntry = "master.m3u8"
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 6*time.Hour)
	job := &mediaJob{
		ID: id, Status: "starting", URL: "/media/" + id + "/" + playlistEntry,
		StartOffset: startOffset, DirectVideo: directVideo, HWAccel: hwUsed,
		MaxHeight: options.MaxHeight, VideoCodec: videoCodec, AudioCodec: audioCodec, AudioTracks: audioTracks, Resolution: resolution,
		name: input.name, dir: directory, touched: time.Now(), cancel: cancel, done: make(chan struct{}), readMu: &sync.RWMutex{},
	}
	decision := "transcode"
	if directVideo {
		decision = "lossless-video-remux"
	}
	log.Printf("[playback] prepare job=%s source=%q mode=%s decision=%s video=%s audio=%s res=%s start=%.1fs hw=%q multiAudio=%d",
		id, input.name, options.Mode, decision, videoCodec, audioCodec, resolution, startOffset, hwUsed, len(audioTracks))
	m.jobs[id] = job
	go m.run(ctx, job, source, args, fallbackArgs)
	return *job, nil
}

func (m *mediaManager) run(ctx context.Context, job *mediaJob, source string, args []string, fallbackArgs []string) {
	defer close(job.done)
	defer job.cancel()
	defer m.removeSource(source)
	startedAt := time.Now()
	ctx, finish := startOperation(ctx, "media.convert", slog.String("job_id", job.ID))
	defer func() {
		m.mu.Lock()
		failed := job.Status == "failed"
		m.mu.Unlock()
		var err error
		if failed {
			err = errors.New("media conversion failed")
		}
		finish(err)
	}()

	runAttempt := func(currentArgs []string) (bool, error, []byte) {
		cmd := exec.CommandContext(ctx, m.ffmpeg, currentArgs...)
		cmd.WaitDelay = 3 * time.Second
		stderr := &limitedBuffer{limit: 32 << 10}
		cmd.Stderr = stderr
		if err := cmd.Start(); err != nil {
			return false, err, stderr.data
		}
		finished := make(chan error, 1)
		go func() { finished <- cmd.Wait() }()
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		budgetLimit := int64(maxMediaBytes)
		if job.DirectVideo {
			budgetLimit = maxDirectMediaBytes
		}
		needsMaster := strings.HasSuffix(job.URL, "/master.m3u8")
		playlistReady := false
		for {
			select {
			case err := <-finished:
				return playlistReady, err, stderr.data
			case <-ticker.C:
				if !playlistReady && jobPlaylistReady(job.dir, needsMaster) {
					playlistReady = true
					m.mu.Lock()
					if job.Status == "starting" {
						job.Status = "ready"
					}
					m.mu.Unlock()
					log.Printf("[playback] job-ready job=%s source=%q first_segment=%s", job.ID, job.name, time.Since(startedAt).Round(time.Millisecond))
				}
				if err := mediaCacheBudgetWithLimit(job.dir, budgetLimit); err != nil {
					m.fail(job, err.Error())
					job.cancel()
				} else if freeBytes, ok := availableDiskBytes(job.dir); ok && freeBytes < minMediaFreeBytes {
					m.fail(job, "compatible playback paused because cache disk free space fell below 512 MiB")
					job.cancel()
				}
			}
		}
	}

	budgetLimit := int64(maxMediaBytes)
	if job.DirectVideo {
		budgetLimit = maxDirectMediaBytes
	}
	ready, err, stderrData := runAttempt(args)
	if err != nil && !ready && len(fallbackArgs) > 0 && ctx.Err() == nil {
		log.Printf("[playback] transcode-fallback job=%s encoder=%s err=%v -> retrying safe software libx264", job.ID, job.HWAccel, err)
		job.readMu.Lock()
		cleanMediaJobDir(job.dir)
		job.readMu.Unlock()
		m.mu.Lock()
		job.HWAccel = ""
		m.mu.Unlock()
		ready, err, stderrData = runAttempt(fallbackArgs)
	}
	if err != nil {
		if ctx.Err() != nil {
			log.Printf("[playback] job-canceled job=%s source=%q elapsed=%s", job.ID, job.name, time.Since(startedAt).Round(time.Millisecond))
			return
		}
		log.Printf("[playback] job-failed job=%s source=%q elapsed=%s err=%v stderr=%s", job.ID, job.name, time.Since(startedAt).Round(time.Millisecond), err, bytes.TrimSpace(stderrData))
		m.fail(job, "Media conversion failed. Try another track, or download the original for an external player.")
		return
	}
	if err := mediaCacheBudgetWithLimit(job.dir, budgetLimit); err != nil {
		log.Printf("[playback] job-budget-exceeded job=%s source=%q err=%v", job.ID, job.name, err)
		m.fail(job, err.Error())
		return
	}
	if !jobPlaylistReady(job.dir, strings.HasSuffix(job.URL, "/master.m3u8")) {
		log.Printf("[playback] job-empty job=%s source=%q elapsed=%s stderr=%s", job.ID, job.name, time.Since(startedAt).Round(time.Millisecond), bytes.TrimSpace(stderrData))
		m.fail(job, "Conversion produced no playable media")
		return
	}
	m.mu.Lock()
	job.Status = "complete"
	m.mu.Unlock()
	log.Printf("[playback] job-complete job=%s source=%q directVideo=%v hw=%q elapsed=%s", job.ID, job.name, job.DirectVideo, job.HWAccel, time.Since(startedAt).Round(time.Millisecond))
	_ = ready
}

func isHighBitDepthPixelFormat(pixFmt string) bool {
	lower := strings.ToLower(strings.TrimSpace(pixFmt))
	for _, token := range []string{"p10", "p12", "10le", "10be", "12le", "12be", "p010", "p012"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func jobPlaylistReady(directory string, needsMaster bool) bool {
	if needsMaster {
		st, err := os.Stat(filepath.Join(directory, "master.m3u8"))
		if err != nil || st.Size() <= 0 {
			return false
		}
	}
	return playlistHasPlayableSegment(directory)
}

func cleanMediaJobDir(directory string) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return
	}
	for _, entry := range entries {
		_ = os.RemoveAll(filepath.Join(directory, entry.Name()))
	}
}

func mediaPlaylistReady(directory, filename string) bool {
	playlist, err := os.ReadFile(filepath.Join(directory, filename))
	if err != nil {
		return false
	}
	content := string(playlist)
	if !strings.Contains(content, "#EXTINF") {
		return false
	}
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "#EXT-X-MAP:") {
			continue
		}
		initFile := "init.mp4"
		if idx := strings.Index(line, `URI="`); idx >= 0 {
			rest := line[idx+len(`URI="`):]
			if end := strings.IndexByte(rest, '"'); end > 0 {
				initFile = rest[:end]
			}
		}
		st, err := os.Stat(filepath.Join(directory, filepath.Base(initFile)))
		if err != nil || st.Size() <= 0 {
			return false
		}
	}
	return true
}

func playlistHasPlayableSegment(directory string) bool {
	if _, err := os.Stat(filepath.Join(directory, "index.m3u8")); err == nil {
		return mediaPlaylistReady(directory, "index.m3u8")
	}
	masterBytes, err := os.ReadFile(filepath.Join(directory, "master.m3u8"))
	if err != nil {
		return false
	}
	masterText := string(masterBytes)
	if !strings.Contains(masterText, "#EXT-X-STREAM-INF") {
		return false
	}
	checked := 0
	for _, rawLine := range strings.Split(masterText, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			if strings.HasPrefix(line, "#EXT-X-MEDIA:") && strings.Contains(line, `URI="`) {
				idx := strings.Index(line, `URI="`)
				rest := line[idx+len(`URI="`):]
				if end := strings.IndexByte(rest, '"'); end > 0 {
					uri := filepath.Base(rest[:end])
					if !mediaPlaylistReady(directory, uri) {
						return false
					}
					checked++
				}
			}
			continue
		}
		if strings.HasSuffix(line, ".m3u8") {
			if !mediaPlaylistReady(directory, filepath.Base(line)) {
				return false
			}
			checked++
		}
	}
	return checked > 0
}

func mediaCacheBudget(directory string) error {
	return mediaCacheBudgetWithLimit(directory, maxMediaBytes)
}

func mediaCacheBudgetWithLimit(directory string, limit int64) error {
	folder, err := os.Open(directory)
	if err != nil {
		return errors.New("unable to read media cache")
	}
	defer folder.Close()
	var size int64
	for {
		entries, err := folder.ReadDir(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return errors.New("unable to read media cache")
		}
		for _, entry := range entries {
			info, err := entry.Info()
			if errors.Is(err, os.ErrNotExist) {
				continue // FFmpeg atomically renames completed segments.
			}
			if err != nil {
				return errors.New("unable to inspect media cache")
			}
			size += info.Size()
			if size > limit {
				gib := limit >> 30
				return fmt.Errorf("compatible playback exceeded the %d GiB cache budget; use the original download", gib)
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
	}
}

func (m *mediaManager) fail(job *mediaJob, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if job.Status != "failed" {
		job.Status, job.Error = "failed", message
	}
}

func (m *mediaManager) snapshot(id string) (mediaJob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job := m.jobs[id]
	if job == nil {
		return mediaJob{}, false
	}
	job.touched = time.Now()
	return *job, true
}

func (m *mediaManager) release(id string) {
	m.mu.Lock()
	job := m.jobs[id]
	delete(m.jobs, id)
	m.mu.Unlock()
	if job == nil {
		return
	}
	job.cancel()
	<-job.done
	job.readMu.Lock()
	defer job.readMu.Unlock()
	if err := os.RemoveAll(job.dir); err != nil {
		log.Printf("Remove media cache: %v", err)
	}
}

func (m *mediaManager) references(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, job := range m.jobs {
		if overlapsPath(job.name, name) {
			return true
		}
	}
	for _, source := range m.sources {
		if !source.internal && overlapsPath(source.name, name) {
			return true
		}
	}
	return false
}

func (m *mediaManager) releaseReferences(name string) {
	m.mu.Lock()
	var bgWait []*bgSubtitleJob
	for key, bg := range m.bgSubs {
		if overlapsPath(bg.name, name) {
			bg.cancel()
			bgWait = append(bgWait, bg)
			delete(m.bgSubs, key)
		}
	}
	for key := range m.probeCache {
		if firstSep := strings.IndexByte(key, '|'); firstSep >= 0 {
			rest := key[firstSep+1:]
			if secondSep := strings.IndexByte(rest, '|'); secondSep >= 0 && overlapsPath(rest[:secondSep], name) {
				delete(m.probeCache, key)
			}
		}
	}
	var ids []string
	for id, job := range m.jobs {
		if overlapsPath(job.name, name) {
			ids = append(ids, id)
		}
	}
	var sources []string
	for id, source := range m.sources {
		if overlapsPath(source.name, name) {
			sources = append(sources, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.release(id)
	}
	for _, id := range sources {
		m.removeSource(id)
	}
	for _, bg := range bgWait {
		<-bg.done
	}
}

func (m *mediaManager) cancelBackgroundSubtitles() {
	m.mu.Lock()
	var bgWait []*bgSubtitleJob
	for key, bg := range m.bgSubs {
		bg.cancel()
		bgWait = append(bgWait, bg)
		delete(m.bgSubs, key)
	}
	m.mu.Unlock()
	for _, bg := range bgWait {
		<-bg.done
	}
}

func (m *mediaManager) clearProbeCache() {
	m.mu.Lock()
	clear(m.probeCache)
	m.mu.Unlock()
}

func (m *mediaManager) closeAllSources() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.sources))
	for id := range m.sources {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.removeSource(id)
	}
}

func (m *mediaManager) cancelAll() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.jobs))
	for id := range m.jobs {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.release(id)
	}
}

func (m *mediaManager) expire() {
	defer close(m.stopped)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case now := <-ticker.C:
			m.mu.Lock()
			var expired []string
			for id, job := range m.jobs {
				if now.Sub(job.touched) > mediaIdleLimit {
					expired = append(expired, id)
				}
			}
			m.mu.Unlock()
			for _, id := range expired {
				m.release(id)
			}
		}
	}
}

func (m *mediaManager) close() {
	if m == nil {
		return
	}
	m.closeOnce.Do(func() {
		if m.stop != nil {
			close(m.stop)
		}
		if m.stopped != nil {
			<-m.stopped
		}
		m.cancelBackgroundSubtitles()
		m.cancelAll()
		if m.server != nil {
			m.server.Close()
		}
		m.closeAllSources()
		m.clearProbeCache()
		if m.dir != "" {
			if err := os.RemoveAll(m.dir); err != nil {
				log.Printf("Remove media cache directory: %v", err)
			}
		}
		if m.tempSubDir && m.subDir != "" {
			_ = os.RemoveAll(m.subDir)
		}
	})
}

type mediaDiagnosticEvent struct {
	Event    string `json:"event"`
	ItemID   string `json:"itemId,omitempty"`
	Path     string `json:"path,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Video    string `json:"video,omitempty"`
	Audio    string `json:"audio,omitempty"`
	Subtitle string `json:"subtitle,omitempty"`
	GPU      string `json:"gpu,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

func summarizeProbedStreams(info mediaInfo) (videoSummary, audioSummary, subSummary string) {
	var vParts, aParts, sParts []string
	for _, st := range info.Streams {
		switch st.Type {
		case "video":
			tag := st.Codec
			if st.Width > 0 && st.Height > 0 {
				tag += fmt.Sprintf("(%dx%d)", st.Width, st.Height)
			}
			if st.HDR != "" {
				tag += "[" + st.HDR + "]"
			}
			vParts = append(vParts, tag)
		case "audio":
			tag := st.Codec
			if st.Channels > 0 {
				tag += fmt.Sprintf("(%dch)", st.Channels)
			}
			if st.Language != "" {
				tag += ":" + st.Language
			}
			aParts = append(aParts, tag)
		case "subtitle":
			tag := st.Codec
			if st.Language != "" {
				tag += ":" + st.Language
			}
			sParts = append(sParts, tag)
		}
	}
	return strings.Join(vParts, ","), strings.Join(aParts, ","), strings.Join(sParts, ",")
}

func (s *Server) mediaAPI(w http.ResponseWriter, r *http.Request, action string) {
	if action == "diagnostic" {
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2048)
		defer r.Body.Close()
		var ev mediaDiagnosticEvent
		dec := json.NewDecoder(r.Body)
		if err := dec.Decode(&ev); err != nil {
			http.Error(w, "Invalid diagnostic payload", http.StatusBadRequest)
			return
		}
		evName := boundedSearchValue(strings.TrimSpace(ev.Event), 48)
		if evName == "" {
			http.Error(w, "Missing diagnostic event", http.StatusBadRequest)
			return
		}
		target := boundedSearchValue(strings.TrimSpace(ev.Path), 160)
		if target == "" {
			target = boundedSearchValue(strings.TrimSpace(ev.ItemID), 80)
		}
		log.Printf("[playback-client] event=%s target=%q mode=%q gpu=%q video=%q audio=%q sub=%q detail=%q",
			evName,
			target,
			boundedSearchValue(ev.Mode, 48),
			boundedSearchValue(ev.GPU, 48),
			boundedSearchValue(ev.Video, 80),
			boundedSearchValue(ev.Audio, 80),
			boundedSearchValue(ev.Subtitle, 80),
			boundedSearchValue(ev.Detail, 240),
		)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if s.media == nil && action != "sidecar" {
		http.Error(w, "Media service unavailable", http.StatusServiceUnavailable)
		return
	}
	if strings.HasPrefix(action, "jobs/") {
		id := strings.TrimPrefix(action, "jobs/")
		if r.Method == http.MethodDelete {
			s.media.release(id)
			w.WriteHeader(http.StatusNoContent)
		} else if r.Method == http.MethodGet {
			job, ok := s.media.snapshot(id)
			if !ok {
				http.NotFound(w, r)
				return
			}
			writeJSON(w, job)
		} else {
			methodError(w, "GET, DELETE")
		}
		return
	}
	options := mediaOptions{Mode: "auto"}
	sidecarFile := ""
	if action == "info" || action == "subtitles" || action == "sidecar" {
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		options.Path = r.URL.Query().Get("path")
		options.ItemID = r.URL.Query().Get("itemId")
		options.Stream = r.URL.Query().Get("streamMode") == "1" || r.URL.Query().Get("live") == "1"
		if action == "subtitles" {
			index, err := strconv.Atoi(r.URL.Query().Get("stream"))
			if err != nil || index < 0 {
				http.Error(w, "Specify a valid subtitle stream index", http.StatusBadRequest)
				return
			}
			options.Subtitle = &index
		} else if action == "sidecar" {
			sidecarFile = strings.TrimSpace(r.URL.Query().Get("file"))
			if !validDownloadPath(sidecarFile) || supportedSidecarExt(sidecarFile) == "" {
				http.Error(w, "Specify a valid sidecar subtitle file", http.StatusBadRequest)
				return
			}
		}
	} else if action == "prepare" {
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		defer r.Body.Close()
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&options); err != nil {
			http.Error(w, "Invalid media request", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			http.Error(w, "Expected one media request", http.StatusBadRequest)
			return
		}
	} else {
		http.NotFound(w, r)
		return
	}
	if options.ItemID != "" {
		if options.Path != "" || s.mediaLibrary == nil {
			http.Error(w, "Specify either itemId or path", http.StatusBadRequest)
			return
		}
		var ok bool
		options.Path, ok = s.mediaLibrary.playbackPath(options.ItemID)
		if !ok {
			http.NotFound(w, r)
			return
		}
	}
	if options.Mode != "auto" && options.Mode != "transcode" ||
		!validDownloadPath(options.Path) || mediaTypes[strings.ToLower(path.Ext(options.Path))] == "" {
		http.Error(w, "Invalid media path or playback mode", http.StatusBadRequest)
		return
	}
	if (s.media == nil || !s.media.available) && action != "sidecar" {
		if action == "info" {
			var sidecars []sidecarSubtitle
			s.opMu.Lock()
			dir := s.engine.Config().DownloadDirectory
			mediaRel := options.Path
			if options.ItemID != "" {
				if item, ok := s.mediaLibrary.playbackItem(options.ItemID); ok {
					mediaRel, dir = item.Path, item.DownloadDirectory
				}
			}
			if s.mediaFileReady(dir, mediaRel) {
				sidecars = discoverSidecarSubtitles(dir, mediaRel)
			}
			s.opMu.Unlock()
			writeJSON(w, mediaInfo{Streams: []mediaStream{}, Sidecars: sidecars, Transcoding: false})
		} else if action == "subtitles" {
			http.Error(w, "Install ffmpeg and ffprobe to extract embedded subtitles, or add an SRT/VTT file", http.StatusNotImplemented)
		} else {
			http.Error(w, "Install ffmpeg and ffprobe on the server for compatible playback, or download the original to open in VLC", http.StatusNotImplemented)
		}
		return
	}
	s.opMu.Lock()
	directory := s.engine.Config().DownloadDirectory
	var expected *mediaLibraryItem
	if options.ItemID != "" {
		item, ok := s.mediaLibrary.playbackItem(options.ItemID)
		if !ok {
			s.opMu.Unlock()
			http.Error(w, "Media is unavailable or belongs to another download directory", http.StatusConflict)
			return
		}
		options.Path, directory = item.Path, item.DownloadDirectory
		expected = &item
	}
	var source string
	var regularStat os.FileInfo
	var refName string
	streamingActive := false
	if action == "sidecar" {
		if !s.mediaFileReady(directory, options.Path) {
			if !options.Stream || options.ItemID != "" {
				s.opMu.Unlock()
				http.Error(w, "Wait for the download to complete before playing", http.StatusConflict)
				return
			}
			if _, ok := s.engine.StreamFileInfo(options.Path); !ok {
				s.opMu.Unlock()
				http.Error(w, "Wait for torrent metadata before streaming", http.StatusConflict)
				return
			}
		} else {
			root, err := openDownloadRoot(directory, options.Path)
			if err != nil {
				s.opMu.Unlock()
				http.NotFound(w, r)
				return
			}
			file, err := root.Open(options.Path)
			root.Close()
			if err != nil {
				s.opMu.Unlock()
				http.NotFound(w, r)
				return
			}
			stat, err := file.Stat()
			file.Close()
			if err != nil || !stat.Mode().IsRegular() {
				s.opMu.Unlock()
				http.Error(w, "Not a regular media file", http.StatusBadRequest)
				return
			}
			if expected != nil && !expected.FileModifiedAt.IsZero() &&
				(stat.Size() != expected.Size || !stat.ModTime().Equal(expected.FileModifiedAt)) {
				s.opMu.Unlock()
				http.Error(w, "Media file changed; waiting for library discovery", http.StatusConflict)
				return
			}
		}
		if !s.mediaFileReady(directory, sidecarFile) {
			s.opMu.Unlock()
			http.Error(w, "Wait for the subtitle file to complete before loading", http.StatusConflict)
			return
		}
		s.opMu.Unlock()
		subStart := time.Now()
		payload, contentType, subFormat, err := readSidecarSubtitle(directory, options.Path, sidecarFile)
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			log.Printf("[playback] sidecar-error path=%q file=%q err=%v", options.Path, sidecarFile, err)
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		log.Printf("[playback] subtitles path=%q sidecar=%q format=%s bytes=%d elapsed=%s",
			options.Path, sidecarFile, subFormat, len(payload), time.Since(subStart).Round(time.Millisecond))
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Subtitle-Format", subFormat)
		w.Write(payload)
		return
	}
	if !s.mediaFileReady(directory, options.Path) {
		if !options.Stream || options.ItemID != "" {
			s.opMu.Unlock()
			http.Error(w, "Wait for the download to complete before playing", http.StatusConflict)
			return
		}
		if _, ok := s.engine.StreamFileInfo(options.Path); !ok {
			s.opMu.Unlock()
			http.Error(w, "Wait for torrent metadata before streaming", http.StatusConflict)
			return
		}
		relPath := options.Path
		refName = s.mediaReference(directory, relPath)
		source = s.media.addStreamSource(func(reqCtx context.Context) (io.ReadSeekCloser, string, bool, error) {
			reader, meta, err := s.engine.OpenStreamReader(reqCtx, relPath)
			if err != nil {
				return nil, "", false, err
			}
			return reader, path.Base(relPath), meta.SizeKnown, nil
		}, refName)
		streamingActive = true
		s.opMu.Unlock()
	} else {
		root, err := openDownloadRoot(directory, options.Path)
		if err != nil {
			s.opMu.Unlock()
			http.NotFound(w, r)
			return
		}
		file, err := root.Open(options.Path)
		root.Close()
		if err != nil {
			s.opMu.Unlock()
			http.NotFound(w, r)
			return
		}
		stat, err := file.Stat()
		if err != nil || !stat.Mode().IsRegular() {
			file.Close()
			s.opMu.Unlock()
			http.Error(w, "Not a regular media file", http.StatusBadRequest)
			return
		}
		if expected != nil && !expected.FileModifiedAt.IsZero() &&
			(stat.Size() != expected.Size || !stat.ModTime().Equal(expected.FileModifiedAt)) {
			file.Close()
			s.opMu.Unlock()
			http.Error(w, "Media file changed; waiting for library discovery", http.StatusConflict)
			return
		}
		regularStat = stat
		refName = s.mediaReference(directory, options.Path)
		var addErr error
		source, addErr = s.media.addSource(file, refName)
		s.opMu.Unlock()
		if addErr != nil {
			file.Close()
			http.Error(w, "Unable to open media", http.StatusInternalServerError)
			return
		}
	}
	owned := true
	defer func() {
		if owned {
			s.media.removeSource(source)
		}
	}()
	info, err := s.media.probe(r.Context(), source)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if action == "info" {
		if !streamingActive {
			info.Sidecars = discoverSidecarSubtitles(directory, options.Path)
		} else {
			s.opMu.Lock()
			if s.mediaDirectoryAvailable(directory) {
				for _, sc := range discoverSidecarSubtitles(directory, options.Path) {
					if s.mediaFileReady(directory, sc.ID) {
						info.Sidecars = append(info.Sidecars, sc)
					}
				}
			}
			s.opMu.Unlock()
		}
		info.Streaming = streamingActive
		info.HardwareEncoder = s.media.detectedHardwareEncoder()
		vSum, aSum, sSum := summarizeProbedStreams(info)
		log.Printf("[playback] probe path=%q duration=%.1fs video=[%s] audio=[%s] subs=[%s] sidecars=%d hw=%q streaming=%v",
			options.Path, info.Duration, vSum, aSum, sSum, len(info.Sidecars), info.HardwareEncoder, streamingActive)
		writeJSON(w, info)
		return
	}
	if action == "subtitles" {
		subStart := time.Now()
		selected, err := selectedSubtitleStream(info, *options.Subtitle)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		isPGS := bitmapSubtitleCodec(selected.Codec)
		contentType := "text/vtt; charset=utf-8"
		subFormat := "vtt"
		if isPGS {
			contentType = "application/x-pgs-sup"
			subFormat = "pgs"
		}
		var fileCacheKey string
		if !streamingActive && regularStat != nil {
			fileCacheKey = subtitleFileCacheKey(refName, regularStat)
		}
		if fileCacheKey != "" {
			if cached, ok := s.media.readCachedSubtitleFormat(fileCacheKey, *options.Subtitle, isPGS); ok {
				log.Printf("[playback] subtitles path=%q stream=%d codec=%s format=%s delivery=cache bytes=%d elapsed=%s",
					options.Path, *options.Subtitle, selected.Codec, subFormat, len(cached), time.Since(subStart).Round(time.Millisecond))
				w.Header().Set("Content-Type", contentType)
				w.Header().Set("Cache-Control", "private, no-store")
				w.Header().Set("X-Subtitle-Format", subFormat)
				w.Header().Set("X-Subtitle-Complete", "1")
				w.Write(cached)
				return
			}
		}
		if r.URL.Query().Get("cached") == "1" {
			if fileCacheKey != "" {
				s.startSubtitleWarmer(directory, options.Path, refName, fileCacheKey, regularStat, info, *options.Subtitle)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !streamingActive && regularStat != nil && regularStat.Size() > windowedSubtitleThreshold {
			if atRaw := strings.TrimSpace(r.URL.Query().Get("at")); atRaw != "" {
				if atSec, atErr := strconv.ParseFloat(atRaw, 64); atErr == nil && !math.IsNaN(atSec) && !math.IsInf(atSec, 0) && atSec >= 0 {
					var windowData []byte
					var winStart, winEnd float64
					var winErr error
					clockMap := subtitleClockMap(info)
					if isPGS {
						windowData, winStart, winEnd, winErr = s.media.pgsSubtitlesWindowWithClock(r.Context(), source, clockMap, *options.Subtitle, atSec)
					} else {
						windowData, winStart, winEnd, winErr = s.media.subtitlesWindowWithClock(r.Context(), source, clockMap, selected.Codec, *options.Subtitle, atSec)
					}
					if winErr == nil {
						// Start background full-track warming after the foreground window finishes so
						// a full-file disk scan never contends with interactive subtitle switching.
						s.startSubtitleWarmer(directory, options.Path, refName, fileCacheKey, regularStat, info, *options.Subtitle)
						log.Printf("[playback] subtitles path=%q stream=%d codec=%s format=%s delivery=window(%.0f-%.0fs) bytes=%d elapsed=%s",
							options.Path, *options.Subtitle, selected.Codec, subFormat, winStart, winEnd, len(windowData), time.Since(subStart).Round(time.Millisecond))
						w.Header().Set("Content-Type", contentType)
						w.Header().Set("Cache-Control", "private, no-store")
						w.Header().Set("X-Subtitle-Format", subFormat)
						complete := winStart == 0 && info.Duration > 0 && winEnd >= info.Duration+1
						if complete {
							w.Header().Set("X-Subtitle-Complete", "1")
						} else {
							w.Header().Set("X-Subtitle-Complete", "0")
							w.Header().Set("X-Subtitle-Window", fmt.Sprintf("%d-%d", int(math.Floor(winStart)), int(math.Ceil(winEnd))))
						}
						w.Write(windowData)
						return
					}
				}
			}
		}
		var content []byte
		if isPGS {
			args, err := pgsSubtitleArgs(s.media.baseURL+"/"+source, info, *options.Subtitle)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			content, err = s.media.pgsSubtitles(r.Context(), source, args)
			if err != nil {
				log.Printf("[playback] subtitles-error path=%q stream=%d codec=%s err=%v", options.Path, *options.Subtitle, selected.Codec, err)
				http.Error(w, err.Error(), http.StatusUnprocessableEntity)
				return
			}
		} else {
			args, err := subtitleArgs(s.media.baseURL+"/"+source, info, *options.Subtitle)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			content, err = s.media.subtitles(r.Context(), source, args)
			if err != nil {
				log.Printf("[playback] subtitles-error path=%q stream=%d codec=%s err=%v", options.Path, *options.Subtitle, selected.Codec, err)
				http.Error(w, err.Error(), http.StatusUnprocessableEntity)
				return
			}
		}
		if fileCacheKey != "" {
			s.media.writeCachedSubtitleFormat(fileCacheKey, *options.Subtitle, isPGS, content)
		}
		log.Printf("[playback] subtitles path=%q stream=%d codec=%s format=%s delivery=full bytes=%d elapsed=%s",
			options.Path, *options.Subtitle, selected.Codec, subFormat, len(content), time.Since(subStart).Round(time.Millisecond))
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Subtitle-Format", subFormat)
		w.Header().Set("X-Subtitle-Complete", "1")
		w.Write(content)
		return
	}
	if s.preferHardwareAccel() {
		options.hwEncoder = s.media.detectedHardwareEncoder()
	}
	if !s.preferDirectStream() {
		options.AllowHEVC = false
		options.AllowHEVC10 = nil
		options.AllowAV1 = false
		options.AllowDolbyVision = false
	}
	s.opMu.Lock()
	if !s.mediaDirectoryAvailable(directory) || r.Context().Err() != nil || !s.media.hasSource(source) {
		s.opMu.Unlock()
		http.Error(w, "The media request was cancelled, deleted, or its download directory changed", http.StatusConflict)
		return
	}
	job, err := s.media.start(r.Context(), source, info, options)
	s.opMu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	owned = false
	writeJSON(w, job)
}

func validMediaArtifactName(name string) (kind string, ok bool) {
	if name == "index.m3u8" || name == "master.m3u8" || name == "v0.m3u8" {
		return "m3u8", true
	}
	if len(name) == 7 && strings.HasPrefix(name, "a") && strings.HasSuffix(name, ".m3u8") && name[1] >= '0' && name[1] <= '9' {
		return "m3u8", true
	}
	if name == "init.mp4" || name == "init_v0.mp4" {
		return "mp4", true
	}
	if len(name) == 11 && strings.HasPrefix(name, "init_a") && strings.HasSuffix(name, ".mp4") && name[6] >= '0' && name[6] <= '9' {
		return "mp4", true
	}
	if len(name) == 9 && path.Ext(name) == ".ts" && strings.Trim(name[:6], "0123456789") == "" {
		return "ts", true
	}
	if len(name) == 10 && path.Ext(name) == ".m4s" && strings.Trim(name[:6], "0123456789") == "" {
		return "m4s", true
	}
	if len(name) == 13 && path.Ext(name) == ".m4s" && (strings.HasPrefix(name, "v0_") || (name[0] == 'a' && name[1] >= '0' && name[1] <= '9' && name[2] == '_')) && strings.Trim(name[3:9], "0123456789") == "" {
		return "m4s", true
	}
	return "", false
}

func findMP4BoxPayload(data []byte, fourcc string) []byte {
	tag := []byte(fourcc)
	for offset := 0; offset+8 <= len(data); {
		idx := bytes.Index(data[offset+4:], tag)
		if idx < 0 {
			return nil
		}
		boxStart := offset + idx
		boxSize := uint64(binary.BigEndian.Uint32(data[boxStart : boxStart+4]))
		if boxSize >= 8 && boxSize <= uint64(len(data)-boxStart) {
			return data[boxStart+8 : boxStart+int(boxSize)]
		}
		offset = boxStart + 5
	}
	return nil
}

func inferFMP4VideoCodec(initData []byte) string {
	if len(initData) == 0 {
		return ""
	}
	if bytes.Contains(initData, []byte("dvh1")) || bytes.Contains(initData, []byte("dvhe")) {
		for _, tag := range []string{"dvcC", "dvvC"} {
			if p := findMP4BoxPayload(initData, tag); len(p) >= 4 {
				u16 := binary.BigEndian.Uint16(p[2:4])
				dvProfile := (u16 >> 9) & 0x7f
				dvLevel := (u16 >> 3) & 0x3f
				prefix := "dvh1"
				if bytes.Contains(initData, []byte("dvhe")) && !bytes.Contains(initData, []byte("dvh1")) {
					prefix = "dvhe"
				}
				return fmt.Sprintf("%s.%02d.%02d", prefix, dvProfile, dvLevel)
			}
		}
	}
	if p := findMP4BoxPayload(initData, "hvcC"); len(p) >= 13 {
		space := []string{"", "A", "B", "C"}[(p[1]>>6)&0x3]
		tier := 'L'
		if (p[1] & 0x20) != 0 {
			tier = 'H'
		}
		profileIdc := p[1] & 0x1f
		compat := bits.Reverse32(binary.BigEndian.Uint32(p[2:6]))
		constraints := p[6:12]
		lastNonZero := -1
		for i := len(constraints) - 1; i >= 0; i-- {
			if constraints[i] != 0 {
				lastNonZero = i
				break
			}
		}
		var suffix strings.Builder
		for i := 0; i <= lastNonZero; i++ {
			fmt.Fprintf(&suffix, ".%X", constraints[i])
		}
		prefix := "hvc1"
		if bytes.Contains(initData, []byte("hev1")) && !bytes.Contains(initData, []byte("hvc1")) {
			prefix = "hev1"
		}
		return fmt.Sprintf("%s.%s%d.%X.%c%d%s", prefix, space, profileIdc, compat, tier, p[12], suffix.String())
	}
	if p := findMP4BoxPayload(initData, "av1C"); len(p) >= 4 {
		seqProfile := (p[1] >> 5) & 0x7
		seqLevel := p[1] & 0x1f
		tier := 'M'
		if (p[2] & 0x80) != 0 {
			tier = 'H'
		}
		bitDepth := 8
		if (p[2] & 0x40) != 0 {
			if (p[2] & 0x20) != 0 {
				bitDepth = 12
			} else {
				bitDepth = 10
			}
		}
		return fmt.Sprintf("av01.%d.%02d%c.%02d", seqProfile, seqLevel, tier, bitDepth)
	}
	if p := findMP4BoxPayload(initData, "avcC"); len(p) >= 4 {
		return fmt.Sprintf("avc1.%02x%02x%02x", p[1], p[2], p[3])
	}
	return ""
}

func isRFC6381VideoCodec(token string) bool {
	lower := strings.ToLower(strings.TrimSpace(token))
	for _, prefix := range []string{"hvc1.", "hev1.", "dvh1.", "dvhe.", "av01.", "avc1.", "avc3."} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func replaceStreamInfVideoCodec(line, videoCodec string) string {
	if videoCodec == "" {
		return line
	}
	const key = `CODECS="`
	start := strings.Index(line, key)
	if start < 0 {
		return line
	}
	valStart := start + len(key)
	relEnd := strings.IndexByte(line[valStart:], '"')
	if relEnd < 0 {
		return line
	}
	valEnd := valStart + relEnd
	parts := strings.Split(line[valStart:valEnd], ",")
	replaced := false
	for i, part := range parts {
		trimmed := strings.TrimSpace(part)
		if isRFC6381VideoCodec(trimmed) {
			parts[i] = videoCodec
			replaced = true
		}
	}
	if !replaced {
		return line
	}
	return line[:valStart] + strings.Join(parts, ",") + line[valEnd:]
}

func ensureMasterPlaylistCodecs(directory string, master []byte) []byte {
	text := string(master)
	if !strings.Contains(text, "#EXT-X-STREAM-INF:") {
		return master
	}
	videoInit, err := os.ReadFile(filepath.Join(directory, "init_v0.mp4"))
	if err != nil {
		videoInit, _ = os.ReadFile(filepath.Join(directory, "init.mp4"))
	}
	audioInit, err := os.ReadFile(filepath.Join(directory, "init_a0.mp4"))
	if err != nil {
		audioInit = videoInit
	}
	videoCodec := inferFMP4VideoCodec(videoInit)
	var codecs []string
	if videoCodec != "" {
		codecs = append(codecs, videoCodec)
	}
	if len(audioInit) > 0 && bytes.Contains(audioInit, []byte("mp4a")) {
		codecs = append(codecs, "mp4a.40.2")
	}
	if len(codecs) == 0 {
		return master
	}
	attr := fmt.Sprintf(`,CODECS="%s"`, strings.Join(codecs, ","))
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		trimmed := strings.TrimRight(line, "\r")
		if !strings.HasPrefix(trimmed, "#EXT-X-STREAM-INF:") {
			continue
		}
		if strings.Contains(trimmed, `CODECS="`) {
			lines[i] = replaceStreamInfVideoCodec(trimmed, videoCodec)
		} else if !strings.Contains(trimmed, "CODECS=") {
			lines[i] = trimmed + attr
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

func (s *Server) serveMedia(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/media/"), "/")
	if s.media == nil || len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	name := parts[1]
	kind, ok := validMediaArtifactName(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.media.mu.Lock()
	job := s.media.jobs[parts[0]]
	if job == nil || job.Status == "failed" {
		s.media.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	job.touched = time.Now()
	job.readMu.RLock()
	directory := job.dir
	s.media.mu.Unlock()
	defer job.readMu.RUnlock()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
	defer http.NewResponseController(w).SetWriteDeadline(time.Time{})
	switch kind {
	case "m3u8":
		raw, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		payload := raw
		if name == "master.m3u8" {
			payload = ensureMasterPlaylistCodecs(directory, raw)
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write(payload)
		return
	case "mp4":
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Cache-Control", "private, max-age=3600")
	case "m4s":
		w.Header().Set("Content-Type", "video/iso.segment")
		w.Header().Set("Cache-Control", "private, max-age=3600")
	default:
		w.Header().Set("Content-Type", "video/mp2t")
		w.Header().Set("Cache-Control", "private, max-age=3600")
	}
	http.ServeFile(w, r, filepath.Join(directory, name))
}
