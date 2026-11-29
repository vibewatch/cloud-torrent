package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxMediaJobs   = 2
	maxMediaBytes  = 8 << 30
	mediaIdleLimit = 30 * time.Minute
	inputFormats   = "mov,matroska,webm,avi,asf,ogg,mp3,flac,wav,aac,mpegts,mpeg,m4v,h264,hevc,flv,aiff,ac3,dts,amr,ape"
)

type mediaStream struct {
	Index           int    `json:"index"`
	Type            string `json:"type"`
	Codec           string `json:"codec"`
	Language        string `json:"language"`
	Title           string `json:"title"`
	Channels        int    `json:"channels,omitempty"`
	ChannelLayout   string `json:"channelLayout,omitempty"`
	Default         bool   `json:"default,omitempty"`
	Forced          bool   `json:"forced,omitempty"`
	PixelFormat     string `json:"-"`
	BrowserCaptions *bool  `json:"browserCaptions,omitempty"`
}

type mediaInfo struct {
	Tags        map[string]string `json:"-"`
	Duration    float64           `json:"duration"`
	Format      string            `json:"format"`
	Streams     []mediaStream     `json:"streams"`
	Sidecars    []sidecarSubtitle `json:"sidecars,omitempty"`
	Transcoding bool              `json:"transcoding"`
}

type mediaOptions struct {
	Path     string `json:"path,omitempty"`
	ItemID   string `json:"itemId,omitempty"`
	Audio    *int   `json:"audio,omitempty"`
	Subtitle *int   `json:"subtitle,omitempty"`
	Mode     string `json:"mode"`
}

type mediaJob struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	URL       string `json:"url"`
	Error     string `json:"error,omitempty"`
	name, dir string
	touched   time.Time
	cancel    context.CancelFunc
	done      chan struct{}
	readMu    *sync.RWMutex
}

type mediaSource struct {
	mu   sync.RWMutex
	file *os.File
	info os.FileInfo
	name string
}

type mediaManager struct {
	available       bool
	ffmpeg, ffprobe string
	baseURL, dir    string
	server          *http.Server
	mu              sync.Mutex
	jobs            map[string]*mediaJob
	sources         map[string]*mediaSource
	probes          chan struct{}
	stop            chan struct{}
	stopped         chan struct{}
}

func randomID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(value[:])
}

func newMediaManager() (*mediaManager, error) {
	m := &mediaManager{
		jobs: make(map[string]*mediaJob), sources: make(map[string]*mediaSource),
		probes: make(chan struct{}, maxMediaJobs), stop: make(chan struct{}), stopped: make(chan struct{}),
	}
	var err error
	m.ffmpeg, err = exec.LookPath("ffmpeg")
	if err == nil {
		m.ffprobe, err = exec.LookPath("ffprobe")
	}
	m.available = err == nil
	if m.available {
		m.dir, err = os.MkdirTemp("", "cloud-torrent-media-*")
		if err != nil {
			return nil, fmt.Errorf("media cache: %w", err)
		}
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Remove(m.dir)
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
	http.ServeContent(w, r, source.info.Name(), source.info.ModTime(), io.NewSectionReader(source.file, 0, source.info.Size()))
}

func (m *mediaManager) addSource(file *os.File, name string) (string, error) {
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	id := randomID()
	m.mu.Lock()
	m.sources[id] = &mediaSource{file: file, info: info, name: name}
	m.mu.Unlock()
	return id, nil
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
		source.file.Close()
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

func (m *mediaManager) probe(ctx context.Context, sourceID string) (mediaInfo, error) {
	select {
	case m.probes <- struct{}{}:
		defer func() { <-m.probes }()
	default:
		return mediaInfo{}, errors.New("media probing is busy; try again shortly")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.ffprobe, "-v", "error", "-max_alloc", "268435456", "-protocol_whitelist", "http,tcp",
		"-format_whitelist", inputFormats, "-show_format", "-show_streams", "-of", "json", m.baseURL+"/"+sourceID)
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
			Index         int    `json:"index"`
			CodecType     string `json:"codec_type"`
			CodecName     string `json:"codec_name"`
			PixelFormat   string `json:"pix_fmt"`
			Channels      int    `json:"channels"`
			ChannelLayout string `json:"channel_layout"`
			Tags          struct {
				Language string `json:"language"`
				Title    string `json:"title"`
			} `json:"tags"`
			Disposition struct {
				AttachedPic int `json:"attached_pic"`
				Default     int `json:"default"`
				Forced      int `json:"forced"`
			} `json:"disposition"`
		} `json:"streams"`
		Format struct {
			Duration string            `json:"duration"`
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
	for _, stream := range raw.Streams {
		if stream.Disposition.AttachedPic != 0 {
			continue
		}
		if stream.CodecType == "audio" || stream.CodecType == "video" || stream.CodecType == "subtitle" {
			item := mediaStream{
				Index:         stream.Index,
				Type:          stream.CodecType,
				Codec:         stream.CodecName,
				Language:      stream.Tags.Language,
				Title:         stream.Tags.Title,
				Channels:      max(stream.Channels, 0),
				ChannelLayout: boundedSearchValue(stream.ChannelLayout, 32),
				Default:       stream.Disposition.Default != 0,
				Forced:        stream.Disposition.Forced != 0,
				PixelFormat:   stream.PixelFormat,
			}
			if stream.CodecType == "subtitle" {
				supported := browserSubtitleCodec(stream.CodecName)
				item.BrowserCaptions = &supported
			}
			info.Streams = append(info.Streams, item)
		}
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
		"-protocol_whitelist", "http,tcp", "-format_whitelist", inputFormats, "-i", source,
		"-map_metadata", "-1", "-map_chapters", "-1"}
	if video != nil {
		args = append(args, "-map", "0:"+strconv.Itoa(video.Index))
		if options.Mode != "transcode" && subtitle == nil && video.Codec == "h264" && video.PixelFormat == "yuv420p" {
			args = append(args, "-c:v", "copy")
		} else {
			filters := "scale=trunc(iw/2)*2:trunc(ih/2)*2,format=yuv420p"
			if subtitle != nil {
				if !browserSubtitleCodec(subtitle.Codec) {
					return nil, errors.New("bitmap subtitles are not supported by compatible playback; upload an SRT/VTT subtitle or use an external player")
				}
				filters = "subtitles=filename='" + strings.ReplaceAll(source, ":", `\:`) + "':si=" + strconv.Itoa(subtitleOrdinal) + "," + filters
			}
			args = append(args, "-vf", filters, "-filter_threads", "1", "-c:v", "libx264", "-threads", "2",
				"-preset", "veryfast", "-crf", "22", "-force_key_frames", "expr:gte(t,n_forced*4)")
		}
	} else if subtitle != nil {
		return nil, errors.New("subtitles require a video stream")
	}
	if audio != nil {
		args = append(args, "-map", "0:"+strconv.Itoa(audio.Index))
		if audio.Codec == "aac" && options.Mode != "transcode" {
			args = append(args, "-c:a", "copy")
		} else {
			args = append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
		}
	}
	args = append(args, "-sn", "-dn", "-max_muxing_queue_size", "2048", "-f", "hls", "-hls_time", "4",
		"-hls_playlist_type", "event", "-hls_list_size", "0", "-hls_flags", "independent_segments+temp_file",
		"-hls_segment_filename", filepath.Join(directory, "%06d.ts"), filepath.Join(directory, "index.m3u8"))
	return args, nil
}

func (m *mediaManager) start(parent context.Context, source string, info mediaInfo, options mediaOptions) (mediaJob, error) {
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
	args, err := mediaArgs(m.baseURL+"/"+source, directory, info, options)
	if err != nil {
		os.Remove(directory)
		return mediaJob{}, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 6*time.Hour)
	job := &mediaJob{ID: id, Status: "starting", URL: "/media/" + id + "/index.m3u8",
		name: input.name, dir: directory, touched: time.Now(), cancel: cancel, done: make(chan struct{}), readMu: &sync.RWMutex{}}
	m.jobs[id] = job
	go m.run(ctx, job, source, args)
	return *job, nil
}

func (m *mediaManager) run(ctx context.Context, job *mediaJob, source string, args []string) {
	defer close(job.done)
	defer job.cancel()
	defer m.removeSource(source)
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
	cmd := exec.CommandContext(ctx, m.ffmpeg, args...)
	cmd.WaitDelay = 3 * time.Second
	stderr := &limitedBuffer{limit: 32 << 10}
	cmd.Stderr = stderr
	err := cmd.Start()
	if err != nil {
		m.fail(job, "Unable to start FFmpeg")
		return
	}
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	playlistReady := false
	for {
		select {
		case err := <-finished:
			if err != nil {
				log.Printf("Compatible playback: %v: %s", err, stderr.data)
				m.fail(job, "Media conversion failed. Try another track, or download the original for an external player.")
			} else {
				if err := mediaCacheBudget(job.dir); err != nil {
					m.fail(job, err.Error())
					return
				}
				playlist, readErr := os.ReadFile(filepath.Join(job.dir, "index.m3u8"))
				if readErr != nil || !strings.Contains(string(playlist), "#EXTINF") {
					m.fail(job, "Conversion produced no playable media")
				} else {
					m.mu.Lock()
					job.Status = "complete"
					m.mu.Unlock()
				}
			}
			return
		case <-ticker.C:
			if !playlistReady {
				playlist, err := os.ReadFile(filepath.Join(job.dir, "index.m3u8"))
				if err == nil && strings.Contains(string(playlist), "#EXTINF") {
					playlistReady = true
					m.mu.Lock()
					if job.Status == "starting" {
						job.Status = "ready"
					}
					m.mu.Unlock()
				}
			}
			if err := mediaCacheBudget(job.dir); err != nil {
				m.fail(job, err.Error())
				job.cancel()
			}
		}
	}
}

func mediaCacheBudget(directory string) error {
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
			if size > maxMediaBytes {
				return errors.New("compatible playback exceeded the 8 GiB cache budget; use the original download")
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
		if overlapsPath(source.name, name) {
			return true
		}
	}
	return false
}

func (m *mediaManager) releaseReferences(name string) {
	m.mu.Lock()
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
	close(m.stop)
	<-m.stopped
	m.cancelAll()
	if m.server != nil {
		m.server.Close()
	}
	if m.dir != "" {
		if err := os.Remove(m.dir); err != nil {
			log.Printf("Remove media cache directory: %v", err)
		}
	}
}

func (s *Server) mediaAPI(w http.ResponseWriter, r *http.Request, action string) {
	if s.media == nil {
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
	if !s.media.available && action != "sidecar" {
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
	if !s.mediaFileReady(directory, options.Path) {
		s.opMu.Unlock()
		http.Error(w, "Wait for the download to complete before playing", http.StatusConflict)
		return
	}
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
	if action == "sidecar" {
		file.Close()
		s.opMu.Unlock()
		vtt, err := readSidecarSubtitleWebVTT(directory, options.Path, sidecarFile)
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Write(vtt)
		return
	}
	source, err := s.media.addSource(file, s.mediaReference(directory, options.Path))
	s.opMu.Unlock()
	if err != nil {
		file.Close()
		http.Error(w, "Unable to open media", http.StatusInternalServerError)
		return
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
		info.Sidecars = discoverSidecarSubtitles(directory, options.Path)
		writeJSON(w, info)
		return
	}
	if action == "subtitles" {
		args, err := subtitleArgs(s.media.baseURL+"/"+source, info, *options.Subtitle)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		content, err := s.media.subtitles(r.Context(), source, args)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Write(content)
		return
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
	if name != "index.m3u8" && (len(name) != 9 || path.Ext(name) != ".ts" || strings.Trim(name[:6], "0123456789") != "") {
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
	if name == "index.m3u8" {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Content-Type", "video/mp2t")
		w.Header().Set("Cache-Control", "private, max-age=3600")
	}
	http.ServeFile(w, r, filepath.Join(directory, name))
}
