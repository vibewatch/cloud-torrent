package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestMediaArguments(t *testing.T) {
	info := mediaInfo{Streams: []mediaStream{
		{Index: 0, Type: "video", Codec: "h264", PixelFormat: "yuv420p"},
		{Index: 1, Type: "audio", Codec: "aac"},
		{Index: 2, Type: "audio", Codec: "ac3"},
		{Index: 3, Type: "subtitle", Codec: "subrip"},
		{Index: 4, Type: "subtitle", Codec: "hdmv_pgs_subtitle"},
	}}
	audio, subtitle := 2, 3
	args, err := mediaArgs("http://127.0.0.1:1234/token", t.TempDir(), info, mediaOptions{Mode: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(args, " "), "-c:v copy") || !strings.Contains(strings.Join(args, " "), "-c:a copy") {
		t.Fatalf("compatible codecs not copied: %v", args)
	}
	args, err = mediaArgs("http://127.0.0.1:1234/token", t.TempDir(), info, mediaOptions{Mode: "auto", Audio: &audio, Subtitle: &subtitle})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, required := range []string{"-map 0:2", "-c:a aac", "-c:v libx264", "subtitles=", ":si=0"} {
		if !strings.Contains(joined, required) {
			t.Errorf("missing %s in %s", required, joined)
		}
	}
	subtitle = 4
	if _, err := mediaArgs("source", t.TempDir(), info, mediaOptions{Subtitle: &subtitle}); err == nil {
		t.Fatal("bitmap subtitles silently accepted")
	}
	audio = 99
	if _, err := mediaArgs("source", t.TempDir(), info, mediaOptions{Audio: &audio}); err == nil {
		t.Fatal("unknown audio track accepted")
	}
}

func TestMediaReleaseReferencesRemovesInflightSources(t *testing.T) {
	manager := &mediaManager{jobs: make(map[string]*mediaJob), sources: make(map[string]*mediaSource)}
	name := filepath.Join(t.TempDir(), "movie.mp4")
	if err := os.WriteFile(name, []byte("media"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	source, err := manager.addSource(file, "folder/movie.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if !manager.hasSource(source) {
		t.Fatal("media source was not registered")
	}
	if !manager.references("folder") {
		t.Fatal("in-flight media source did not protect its download")
	}
	manager.releaseReferences("folder")
	if manager.hasSource(source) {
		t.Fatal("in-flight media source survived path release")
	}
	if manager.references("folder") {
		t.Fatal("released media source still protects its download")
	}
	if _, err := file.Stat(); err == nil {
		t.Fatal("released media source file remains open")
	}
}

func TestMediaCacheBudget(t *testing.T) {
	directory := t.TempDir()
	file, err := os.Create(filepath.Join(directory, "000000.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(maxMediaBytes + 1); err != nil {
		file.Close()
		t.Skipf("sparse files are unavailable: %v", err)
	}
	file.Close()
	if err := mediaCacheBudget(directory); err == nil {
		t.Fatal("oversized cache accepted")
	}
}

func TestMediaCacheBudgetAcrossBatches(t *testing.T) {
	directory := t.TempDir()
	for i := range 260 {
		if err := os.WriteFile(filepath.Join(directory, fmt.Sprintf("%06d.ts", i)), []byte{0}, 0600); err != nil {
			t.Fatal(err)
		}
	}
	file, err := os.Create(filepath.Join(directory, "large.ts"))
	if err != nil {
		t.Fatal(err)
	}
	err = file.Truncate(maxMediaBytes - 260)
	file.Close()
	if err != nil {
		t.Skipf("sparse files are unavailable: %v", err)
	}
	if err := mediaCacheBudget(directory); err != nil {
		t.Fatalf("exact budget rejected: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "extra.ts"), []byte{0}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := mediaCacheBudget(directory); err == nil {
		t.Fatal("oversized cache spanning batches accepted")
	}
	if err := mediaCacheBudget(filepath.Join(directory, "missing")); err == nil {
		t.Fatal("missing cache accepted")
	}
}

func TestMediaMissingTools(t *testing.T) {
	s := testServer(t)
	s.media = &mediaManager{available: false}
	w := request(s, "GET", "/api/media/info?path=movie.mp4", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"transcoding":false`) {
		t.Fatalf("native-only info: %d %s", w.Code, w.Body)
	}
	w = request(s, "POST", "/api/media/prepare", `{"path":"movie.mkv","mode":"auto"}`)
	if w.Code != 501 || !strings.Contains(w.Body.String(), "ffmpeg") {
		t.Fatalf("missing FFmpeg: %d %s", w.Code, w.Body)
	}
	w = request(s, "GET", "/api/media/subtitles?path=movie.mkv&stream=3", "")
	if w.Code != 501 || !strings.Contains(w.Body.String(), "SRT/VTT") {
		t.Fatalf("missing subtitle extraction tools: %d %s", w.Code, w.Body)
	}
}

func runFFmpeg(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-y", "-threads", "1"}, args...)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, output)
	}
}

func TestMediaIntegration(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("install ffmpeg and ffprobe to run media integration")
	}
	s := testServer(t)
	manager, err := newMediaManager()
	if err != nil {
		t.Fatal(err)
	}
	if !manager.available {
		manager.close()
		t.Skip("ffprobe is unavailable")
	}
	s.media = manager
	t.Cleanup(manager.close)
	dir := s.engine.Config().DownloadDirectory
	subtitles := filepath.Join(t.TempDir(), "captions.srt")
	if err := os.WriteFile(subtitles, []byte("1\n00:00:00,000 --> 00:00:02,000\nCloud Torrent playback\n"), 0600); err != nil {
		t.Fatal(err)
	}
	filename := "sample # [test].mkv"
	runFFmpeg(t, "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=12",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-f", "lavfi", "-i", "sine=frequency=880:sample_rate=48000",
		"-i", subtitles, "-t", "9", "-map", "0:v", "-map", "1:a", "-map", "2:a", "-map", "3:s",
		"-c:v", "mpeg4", "-c:a", "pcm_s16le", "-c:s", "srt", filepath.Join(dir, filename))
	httpServer := httptest.NewServer(s.handler())
	defer httpServer.Close()
	w := request(s, "GET", "/api/media/info?path=sample%20%23%20%5Btest%5D.mkv", "")
	if w.Code != 200 {
		t.Fatalf("probe: %d %s", w.Code, w.Body)
	}
	var info mediaInfo
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if !info.Transcoding || info.Duration < 8 || len(info.Streams) != 4 {
		t.Fatalf("unexpected media info: %+v", info)
	}
	if info.Streams[3].BrowserCaptions == nil || !*info.Streams[3].BrowserCaptions {
		t.Fatal("text subtitle browser capability was not reported")
	}
	subtitleURL := "/api/media/subtitles?path=sample%20%23%20%5Btest%5D.mkv&stream=3"
	w = request(s, "GET", subtitleURL, "")
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "WEBVTT") ||
		!strings.Contains(w.Body.String(), "Cloud Torrent playback") || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/vtt") {
		t.Fatalf("text-only subtitles: %d %s", w.Code, w.Body)
	}
	manager.mu.Lock()
	active := len(manager.jobs) + len(manager.sources)
	manager.mu.Unlock()
	if active != 0 {
		t.Fatal("subtitle extraction created a conversion job or retained its source")
	}
	s.CatalogPath = filepath.Join(t.TempDir(), "catalog.json")
	library, err := newMediaLibraryManager(s)
	if err != nil {
		t.Fatal(err)
	}
	s.mediaLibrary = library
	stat, err := os.Stat(filepath.Join(dir, filename))
	if err != nil {
		t.Fatal(err)
	}
	item := mediaLibraryItem{ID: "caption-item", Path: filename, DownloadDirectory: dir,
		Size: stat.Size(), FileModifiedAt: stat.ModTime(), ContentState: "ready", DeleteState: "active"}
	library.items[item.ID] = item
	itemResponse := request(s, "GET", "/api/media/subtitles?itemId=caption-item&stream=3", "")
	if itemResponse.Code != 200 || itemResponse.Body.String() != w.Body.String() {
		t.Fatal("item-ID subtitle extraction changed the content or source")
	}
	item.FileModifiedAt = stat.ModTime().Add(time.Second)
	library.items[item.ID] = item
	if response := request(s, "GET", "/api/media/subtitles?itemId=caption-item&stream=3", ""); response.Code != 409 {
		t.Fatal("item-ID subtitle extraction accepted replacement content")
	}
	item.FileModifiedAt, item.ContentState = stat.ModTime(), "acquiring"
	library.items[item.ID] = item
	if response := request(s, "GET", "/api/media/subtitles?itemId=caption-item&stream=3", ""); response.Code != 404 {
		t.Fatal("unfinished media exposed subtitles")
	}
	if response := request(s, "GET", subtitleURL+"&itemId=caption-item", ""); response.Code != 400 {
		t.Fatal("subtitle extraction accepted mixed ownership inputs")
	}
	for _, query := range []string{"stream=0", "stream=-1", "stream=missing", "stream=99"} {
		if response := request(s, "GET", "/api/media/subtitles?path=sample%20%23%20%5Btest%5D.mkv&"+query, ""); response.Code != 400 {
			t.Fatalf("invalid subtitle %s accepted: %d", query, response.Code)
		}
	}
	if response := request(s, "POST", subtitleURL, ""); response.Code != 405 {
		t.Fatal("subtitle extraction accepted a mutation method")
	}
	audio, subtitle := 2, 3
	body, _ := json.Marshal(mediaOptions{Path: filename, Audio: &audio, Subtitle: &subtitle, Mode: "transcode"})
	w = request(s, "POST", "/api/media/prepare", string(body))
	if w.Code != 200 {
		t.Fatalf("prepare: %d %s", w.Code, w.Body)
	}
	var job mediaJob
	if err := json.Unmarshal(w.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		w = request(s, "GET", "/api/media/jobs/"+job.ID, "")
		if err := json.Unmarshal(w.Body.Bytes(), &job); err != nil {
			t.Fatal(err)
		}
		if job.Status == "failed" {
			t.Fatalf("conversion: %s", job.Error)
		}
		if job.Status == "complete" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if job.Status != "complete" {
		t.Fatalf("conversion timed out: %+v", job)
	}
	w = request(s, "GET", job.URL, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "#EXT-X-ENDLIST") {
		t.Fatalf("playlist: %d %s", w.Code, w.Body)
	}
	for _, line := range strings.Split(w.Body.String(), "\n") {
		if strings.HasSuffix(line, ".ts") {
			segment := request(s, "GET", "/media/"+job.ID+"/"+line, "")
			if segment.Code != 200 || segment.Body.Len() == 0 {
				t.Fatalf("segment missing: %s", line)
			}
		}
	}
	probe := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name", "-of", "json", httpServer.URL+job.URL)
	output, err := probe.CombinedOutput()
	if err != nil || !bytes.Contains(output, []byte("h264")) || !bytes.Contains(output, []byte("aac")) {
		t.Fatalf("converted playback: %v %s", err, output)
	}
	w = request(s, "DELETE", "/download/sample%20%23%20%5Btest%5D.mkv", "")
	if w.Code != 409 {
		t.Fatal("active media source was deletable")
	}
	w = request(s, "GET", "/media/"+job.ID+"/../index.m3u8", "")
	if w.Code != 404 {
		t.Fatal("media traversal accepted")
	}
	w = request(s, "DELETE", "/api/media/jobs/"+job.ID, "")
	if w.Code != 204 {
		t.Fatal("could not release media job")
	}
	if _, ok := manager.snapshot(job.ID); ok {
		t.Fatal("released job remains")
	}
	entries, err := os.ReadDir(manager.dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("media cache not cleaned: %v %v", entries, err)
	}
}

func TestMediaSourceIsolationAndLimits(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("install ffmpeg and ffprobe to run media integration")
	}
	s := testServer(t)
	manager, err := newMediaManager()
	if err != nil {
		t.Fatal(err)
	}
	if !manager.available {
		manager.close()
		t.Skip("ffprobe is unavailable")
	}
	s.media = manager
	t.Cleanup(manager.close)
	dir := s.engine.Config().DownloadDirectory
	runFFmpeg(t, "-f", "lavfi", "-i", "sine=frequency=440", "-t", "1", filepath.Join(dir, "tone.wav"))
	var jobs []string
	for i := 0; i < maxMediaJobs; i++ {
		w := request(s, "POST", "/api/media/prepare", `{"path":"tone.wav","mode":"auto"}`)
		var job mediaJob
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &job) != nil {
			t.Fatalf("prepare slot %d: %d %s", i, w.Code, w.Body)
		}
		jobs = append(jobs, job.ID)
	}
	w := request(s, "POST", "/api/media/prepare", `{"path":"tone.wav","mode":"auto"}`)
	if w.Code < 400 || !strings.Contains(w.Body.String(), "busy") {
		t.Fatalf("unbounded jobs: %d %s", w.Code, w.Body)
	}
	for _, id := range jobs {
		manager.release(id)
	}
	manager.mu.Lock()
	if len(manager.jobs) != 0 || len(manager.sources) != 0 {
		t.Errorf("leaked jobs/sources: %d / %d", len(manager.jobs), len(manager.sources))
	}
	manager.mu.Unlock()
	response, err := http.Get(manager.baseURL + "/unknown")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 404 {
		t.Fatal("loopback source server exposed unknown source")
	}
	if err := os.WriteFile(filepath.Join(dir, "fake.mkv"), []byte("#EXTM3U\nhttp://127.0.0.1:1/private\n"), 0600); err != nil {
		t.Fatal(err)
	}
	w = request(s, "GET", "/api/media/info?path=fake.mkv", "")
	if w.Code != 422 {
		t.Fatalf("disguised external playlist accepted: %d %s", w.Code, w.Body)
	}
}

func TestAudioCompatibilityIntegration(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("install ffmpeg and ffprobe to run media integration")
	}
	s := testServer(t)
	manager, err := newMediaManager()
	if err != nil {
		t.Fatal(err)
	}
	if !manager.available {
		manager.close()
		t.Skip("ffprobe is unavailable")
	}
	s.media = manager
	t.Cleanup(manager.close)
	dir := s.engine.Config().DownloadDirectory
	for _, format := range []struct{ name, codec string }{
		{"tone.flac", "flac"}, {"tone.mp3", "libmp3lame"}, {"tone.opus", "libopus"}, {"tone.wav", "pcm_s16le"},
	} {
		t.Run(format.name, func(t *testing.T) {
			runFFmpeg(t, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "1", "-c:a", format.codec, filepath.Join(dir, format.name))
			w := request(s, "GET", "/api/media/info?path="+format.name, "")
			var info mediaInfo
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &info) != nil || len(info.Streams) != 1 || info.Streams[0].Type != "audio" {
				t.Fatalf("audio probe: %d %s", w.Code, w.Body)
			}
			body, _ := json.Marshal(mediaOptions{Path: format.name, Mode: "auto"})
			w = request(s, "POST", "/api/media/prepare", string(body))
			var job mediaJob
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &job) != nil {
				t.Fatalf("audio preparation: %d %s", w.Code, w.Body)
			}
			defer manager.release(job.ID)
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				job, _ = manager.snapshot(job.ID)
				if job.Status == "complete" || job.Status == "failed" {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if job.Status != "complete" {
				t.Fatalf("audio conversion: %+v", job)
			}
			w = request(s, "GET", job.URL, "")
			if w.Code != 200 || !strings.Contains(w.Body.String(), "#EXTINF") {
				t.Fatalf("audio playlist: %d %s", w.Code, w.Body)
			}
		})
	}
}

func TestMultiAudioMasterPlaylistAndCodecSynthesis(t *testing.T) {
	info := mediaInfo{Streams: []mediaStream{
		{Index: 0, Type: "video", Codec: "hevc", PixelFormat: "yuv420p10le"},
		{Index: 1, Type: "audio", Codec: "aac", Channels: 2, Language: "eng", Default: true},
		{Index: 2, Type: "audio", Codec: "eac3", Channels: 6, Language: "zho"},
		{Index: 3, Type: "audio", Codec: "truehd", Channels: 8, Language: "jpn"},
	}}
	selected := selectMultiAudioStreams(info, nil, true)
	if len(selected) != 3 || selected[0].Index != 1 || selected[1].Index != 2 || selected[2].Index != 3 {
		t.Fatalf("unexpected multi-audio selection: %+v", selected)
	}

	dir := t.TempDir()
	// Synthesize minimal fMP4 init segment with an hvcC box (Main 10, Tier 0, Level 150 -> hvc1.2.4.L150.90)
	hvccPayload := make([]byte, 23)
	hvccPayload[0] = 1
	hvccPayload[1] = 0x02 // general_profile_space=0, tier=0, general_profile_idc=2 (Main 10)
	hvccPayload[2] = 0x20 // profile compatibility reverse bits -> 4
	hvccPayload[6] = 0x90 // constraint indicator flags
	hvccPayload[12] = 150 // general_level_idc
	boxLen := uint32(8 + len(hvccPayload))
	initMP4 := []byte{
		byte(boxLen >> 24), byte(boxLen >> 16), byte(boxLen >> 8), byte(boxLen),
		'h', 'v', 'c', 'C',
	}
	initMP4 = append(initMP4, hvccPayload...)
	if err := os.WriteFile(filepath.Join(dir, "init_v0.mp4"), initMP4, 0o600); err != nil {
		t.Fatal(err)
	}
	audioBox := []byte{0, 0, 0, 12, 'm', 'p', '4', 'a', 0, 0, 0, 0}
	if err := os.WriteFile(filepath.Join(dir, "init_a0.mp4"), audioBox, 0o600); err != nil {
		t.Fatal(err)
	}
	codec := inferFMP4VideoCodec(initMP4)
	if !strings.HasPrefix(codec, "hvc1.2.") || !strings.Contains(codec, ".L150.") {
		t.Fatalf("unexpected synthesized HEVC RFC-6381 codec string: %q", codec)
	}

	rawMaster := []byte("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aud\",NAME=\"English\",DEFAULT=YES,URI=\"a0.m3u8\"\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aud\",NAME=\"Chinese\",DEFAULT=NO,URI=\"a1.m3u8\"\n#EXT-X-STREAM-INF:BANDWIDTH=8500000,RESOLUTION=3840x2160,AUDIO=\"aud\"\nv0.m3u8\n")
	patched := ensureMasterPlaylistCodecs(dir, rawMaster)
	if !strings.Contains(string(patched), `CODECS="`+codec+`,mp4a.40.2"`) {
		t.Fatalf("master.m3u8 missing synthesized CODECS attribute:\n%s", string(patched))
	}

	// FFmpeg 4.4 hlsenc emits malformed 3-hex-digit HEVC constraint bytes like hvc1.2.4.L120.B01,
	// which Chrome MSE rejects; ensureMasterPlaylistCodecs must replace it with the canonical init box codec.
	brokenFFmpeg4Master := []byte("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-STREAM-INF:BANDWIDTH=7650292,RESOLUTION=1920x804,CODECS=\"hvc1.2.4.L120.B01,mp4a.40.2\"\nindex.m3u8\n")
	fixed := ensureMasterPlaylistCodecs(dir, brokenFFmpeg4Master)
	if !strings.Contains(string(fixed), `CODECS="`+codec+`,mp4a.40.2"`) || strings.Contains(string(fixed), "B01") {
		t.Fatalf("expected malformed FFmpeg 4.4 HEVC CODECS to be replaced with %q, got:\n%s", codec, string(fixed))
	}
}

func TestMultiAudioMultichannelAACAndYuvj420pZeroCopyArgs(t *testing.T) {
	info := mediaInfo{
		Format: "matroska,webm",
		Streams: []mediaStream{
			{Index: 0, Type: "video", Codec: "h264", PixelFormat: "yuvj420p", Width: 1920, Height: 1080},
			{Index: 1, Type: "audio", Codec: "aac", Channels: 6, Language: "yue", Default: true},
			{Index: 2, Type: "audio", Codec: "aac", Channels: 6, Language: "cmn"},
		},
	}
	dir := t.TempDir()
	args, err := mediaArgs("http://127.0.0.1/source", dir, info, mediaOptions{
		Mode:       "auto",
		MultiAudio: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := strings.Join(args, " ")
	for _, want := range []string{"-c:v copy", "-b:v:0", "-c:a:0 copy", "-b:a:0", "-c:a:1 copy", "-b:a:1", "master.m3u8"} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("expected %q in zero-copy multichannel AAC remux args: %s", want, cmd)
		}
	}
	if strings.Contains(cmd, "-c:a:0 aac") || strings.Contains(cmd, "-c:a:1 aac") || strings.Contains(cmd, "aresample") || strings.Contains(cmd, "libx264") {
		t.Fatalf("unexpected audio/video re-encoding in zero-copy remux args: %s", cmd)
	}
}

func TestZeroBitrateMKVStreamCopyProducesPlayableMasterPlaylist(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}

	mgr, err := newMediaManagerWithCacheRoot(t.TempDir())
	if err != nil {
		t.Fatalf("newMediaManagerWithCacheRoot: %v", err)
	}
	t.Cleanup(mgr.close)

	srcDir := t.TempDir()
	mkvPath := filepath.Join(srcDir, "dual-hevc-like.mkv")
	// Matroska muxing omits per-stream bit_rate tags (0), reproducing FFmpeg hlsenc's
	// "Bandwidth info not available" failure when stream-copying into fMP4 master.m3u8.
	genCmd := exec.Command(ffmpegPath,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=320x180:rate=24",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-f", "lavfi", "-i", "sine=frequency=880:sample_rate=48000",
		"-t", "5",
		"-map", "0:v", "-map", "1:a", "-map", "2:a",
		"-c:v", "libx264", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-ac", "6",
		"-metadata:s:a:0", "language=chi", "-metadata:s:a:0", "title=Cantonese AAC 5.1",
		"-metadata:s:a:1", "language=chi", "-metadata:s:a:1", "title=Mandarin AAC 5.1",
		"-disposition:a:0", "default", "-disposition:a:1", "0",
		mkvPath,
	)
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("generate dual-audio mkv: %v: %s", err, out)
	}

	f, err := os.Open(mkvPath)
	if err != nil {
		t.Fatal(err)
	}
	srcID, err := mgr.addSource(f, mkvPath)
	if err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	info, err := mgr.probe(t.Context(), srcID)
	if err != nil {
		t.Fatalf("probe generated mkv: %v", err)
	}
	for i := range info.Streams {
		info.Streams[i].BitRate = 0
	}

	audioTwo := 2
	job, err := mgr.start(t.Context(), srcID, info, mediaOptions{
		Mode:       "auto",
		Audio:      &audioTwo,
		MultiAudio: true,
	})
	if err != nil {
		t.Fatalf("mgr.start multi-audio: %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		snap, ok := mgr.snapshot(job.ID)
		if !ok {
			t.Fatal("job disappeared")
		}
		if snap.Status == "error" {
			t.Fatalf("expected playable multi-audio job, got error: %s", snap.Error)
		}
		if snap.Status == "complete" || snap.Status == "ready" {
			if !playlistHasPlayableSegment(filepath.Join(mgr.dir, job.ID)) {
				t.Fatalf("job status=%s but playlistHasPlayableSegment=false", snap.Status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for job, last status=%s", snap.Status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestMediaMultiAudioTranscodeAndFMP4CopyAudioBitrates(t *testing.T) {
	info := mediaInfo{
		Format:   "matroska,webm",
		Duration: 120,
		Streams: []mediaStream{
			{Index: 0, Type: "video", Codec: "hevc", Width: 1920, Height: 804, PixelFormat: "yuv420p10le"},
			{Index: 1, Type: "audio", Codec: "aac", Channels: 6, Language: "chi", Default: true},
			{Index: 2, Type: "audio", Codec: "aac", Channels: 6, Language: "chi"},
		},
	}
	allowHEVC10 := false
	args, err := mediaArgs("http://127.0.0.1/src", "/tmp/out", info, mediaOptions{
		Mode:        "auto",
		MultiAudio:  true,
		AllowHEVC:   true,
		AllowHEVC10: &allowHEVC10,
	})
	if err != nil {
		t.Fatalf("mediaArgs multi-audio transcode: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"-c:v libx264", "-maxrate 12000k", "-bufsize 24000k", "-c:a:0 copy -b:a:0 384000", "-c:a:1 copy -b:a:1 384000", "-master_pl_name master.m3u8"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in args: %s", want, joined)
		}
	}

	// Single-audio HEVC direct copy into fMP4 master.m3u8 must also set -b:a on copied AAC.
	singleInfo := mediaInfo{
		Format:   "matroska,webm",
		Duration: 120,
		Streams: []mediaStream{
			{Index: 0, Type: "video", Codec: "hevc", Width: 1920, Height: 1080, PixelFormat: "yuv420p"},
			{Index: 1, Type: "audio", Codec: "aac", Channels: 2},
		},
	}
	singleArgs, err := mediaArgs("http://127.0.0.1/src", "/tmp/out", singleInfo, mediaOptions{
		Mode:      "auto",
		AllowHEVC: true,
	})
	if err != nil {
		t.Fatalf("mediaArgs single-audio hevc copy: %v", err)
	}
	singleJoined := strings.Join(singleArgs, " ")
	if !strings.Contains(singleJoined, "-c:a copy -b:a 192000") {
		t.Fatalf("expected -c:a copy -b:a 192000 for fMP4 direct copy, got: %s", singleJoined)
	}
}

func TestMediaMultiAudioMKVVideoTranscodeProducesMasterPlaylist(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}

	mgr, err := newMediaManagerWithCacheRoot(t.TempDir())
	if err != nil {
		t.Fatalf("newMediaManagerWithCacheRoot: %v", err)
	}
	t.Cleanup(mgr.close)

	srcDir := t.TempDir()
	mkvPath := filepath.Join(srcDir, "dual-aac-transcode-video.mkv")
	// Use mpeg4 video so Mode:"auto" forces libx264 CRF transcoding while both AAC 5.1
	// tracks are stream-copied with zero MKV bit_rate metadata (matching HEVC x265 MKVs).
	genCmd := exec.Command(ffmpegPath,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=320x180:rate=24",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-f", "lavfi", "-i", "sine=frequency=880:sample_rate=48000",
		"-t", "5",
		"-map", "0:v", "-map", "1:a", "-map", "2:a",
		"-c:v", "mpeg4", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-ac", "6",
		"-metadata:s:a:0", "language=chi", "-metadata:s:a:0", "title=Cantonese AAC 5.1",
		"-metadata:s:a:1", "language=chi", "-metadata:s:a:1", "title=Mandarin AAC 5.1",
		"-disposition:a:0", "default", "-disposition:a:1", "0",
		mkvPath,
	)
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("generate dual-audio mkv: %v: %s", err, out)
	}

	f, err := os.Open(mkvPath)
	if err != nil {
		t.Fatal(err)
	}
	srcID, err := mgr.addSource(f, mkvPath)
	if err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	info, err := mgr.probe(t.Context(), srcID)
	if err != nil {
		t.Fatalf("probe generated mkv: %v", err)
	}
	for i := range info.Streams {
		info.Streams[i].BitRate = 0
	}

	job, err := mgr.start(t.Context(), srcID, info, mediaOptions{
		Mode:       "auto",
		MultiAudio: true,
	})
	if err != nil {
		t.Fatalf("mgr.start multi-audio transcode: %v", err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		snap, ok := mgr.snapshot(job.ID)
		if !ok {
			t.Fatal("job disappeared")
		}
		if snap.Status == "error" {
			t.Fatalf("expected playable multi-audio transcoded job, got error: %s", snap.Error)
		}
		if snap.Status == "complete" || snap.Status == "ready" {
			master, err := os.ReadFile(filepath.Join(mgr.dir, job.ID, "master.m3u8"))
			if err != nil || !strings.Contains(string(master), "BANDWIDTH=") {
				t.Fatalf("expected master.m3u8 with BANDWIDTH, err=%v content=%q", err, string(master))
			}
			if !playlistHasPlayableSegment(filepath.Join(mgr.dir, job.ID)) {
				t.Fatalf("job status=%s but playlistHasPlayableSegment=false", snap.Status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for transcoded multi-audio master.m3u8, last status=%s", snap.Status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestVirtualContainerAudioTrackSelectionServesSelectedTrackAndRanges(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	ffprobePath, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not installed")
	}

	s := testServer(t)
	dlDir := s.engine.Config().DownloadDirectory

	mkvPath := filepath.Join(dlDir, "dual_audio.mkv")
	if out, err := exec.Command(ffmpegPath,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=160x90:rate=24",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-f", "lavfi", "-i", "sine=frequency=880:sample_rate=48000",
		"-t", "2",
		"-map", "0:v", "-map", "1:a", "-map", "2:a",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac",
		"-metadata:s:a:0", "title=Cantonese", "-disposition:a:0", "default",
		"-metadata:s:a:1", "title=Mandarin", "-disposition:a:1", "0",
		mkvPath,
	).CombinedOutput(); err != nil {
		t.Fatalf("create mkv: %v: %s", err, out)
	}

	mp4Path := filepath.Join(dlDir, "dual_audio.mp4")
	if out, err := exec.Command(ffmpegPath,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=160x90:rate=24",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-f", "lavfi", "-i", "sine=frequency=880:sample_rate=48000",
		"-t", "2",
		"-map", "0:v", "-map", "1:a", "-map", "2:a",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac",
		"-metadata:s:a:0", "handler_name=Cantonese", "-disposition:a:0", "default",
		"-metadata:s:a:1", "handler_name=Mandarin", "-disposition:a:1", "0",
		"-movflags", "+faststart",
		mp4Path,
	).CombinedOutput(); err != nil {
		t.Fatalf("create mp4: %v: %s", err, out)
	}

	probeFirstDefaultAudio := func(data []byte, ext string) (firstTitle string, defaultIdx int) {
		tmp := filepath.Join(t.TempDir(), "sample"+ext)
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(ffprobePath,
			"-v", "error", "-select_streams", "a",
			"-show_entries", "stream_disposition=default:stream_tags=title,handler_name",
			"-of", "json", tmp,
		).CombinedOutput()
		if err != nil {
			t.Fatalf("ffprobe %s: %v: %s", ext, err, out)
		}
		var parsed struct {
			Streams []struct {
				Disposition struct {
					Default int `json:"default"`
				} `json:"disposition"`
				Tags map[string]string `json:"tags"`
			} `json:"streams"`
		}
		if err := json.Unmarshal(out, &parsed); err != nil {
			t.Fatal(err)
		}
		if len(parsed.Streams) < 2 {
			t.Fatalf("expected 2 audio streams, got %d", len(parsed.Streams))
		}
		firstTitle = parsed.Streams[0].Tags["title"]
		if firstTitle == "" {
			firstTitle = parsed.Streams[0].Tags["handler_name"]
		}
		defaultIdx = -1
		for i, st := range parsed.Streams {
			if st.Disposition.Default == 1 {
				defaultIdx = i
				break
			}
		}
		return firstTitle, defaultIdx
	}

	for _, tc := range []struct {
		name string
		orig string
		ext  string
	}{
		{"dual_audio.mkv", mkvPath, ".mkv"},
		{"dual_audio.mp4", mp4Path, ".mp4"},
	} {
		origBytes, err := os.ReadFile(tc.orig)
		if err != nil {
			t.Fatal(err)
		}
		// Full GET with ?audio=2 reorders Mandarin to primary default audio without changing byte length.
		resp2 := request(s, http.MethodGet, "/download/"+tc.name+"?audio=2", "")
		if resp2.Code != http.StatusOK {
			t.Fatalf("%s ?audio=2 status=%d", tc.name, resp2.Code)
		}
		if resp2.Body.Len() != len(origBytes) {
			t.Fatalf("%s ?audio=2 length=%d, want %d", tc.name, resp2.Body.Len(), len(origBytes))
		}
		title2, def2 := probeFirstDefaultAudio(resp2.Body.Bytes(), tc.ext)
		if !strings.Contains(title2, "Mandarin") || def2 != 0 {
			t.Fatalf("%s ?audio=2 first audio=%q defaultIdx=%d, want Mandarin at 0", tc.name, title2, def2)
		}

		// Chunked HTTP Range requests stitch identically to full ?audio=2 stream.
		var stitched bytes.Buffer
		for start := 0; start < len(origBytes); start += 517 {
			end := min(start+516, len(origBytes)-1)
			req := httptest.NewRequest(http.MethodGet, "/download/"+tc.name+"?audio=2", nil)
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
			rec := httptest.NewRecorder()
			s.handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusPartialContent {
				t.Fatalf("%s range %d-%d status=%d", tc.name, start, end, rec.Code)
			}
			stitched.Write(rec.Body.Bytes())
		}
		if !bytes.Equal(stitched.Bytes(), resp2.Body.Bytes()) {
			t.Fatalf("%s stitched HTTP Range bytes differed from full ?audio=2 response", tc.name)
		}

		// Explicit ?save=1 attachment download always preserves exact original bytes.
		saved := request(s, http.MethodGet, "/download/"+tc.name+"?audio=2&save=1", "")
		if !bytes.Equal(saved.Body.Bytes(), origBytes) {
			t.Fatalf("%s ?save=1 did not return unmodified original file", tc.name)
		}
	}
}

func TestMediaStreamPixelFormatJSONAndBitDepthDetection(t *testing.T) {
	raw, err := json.Marshal(mediaStream{
		Index:       0,
		Type:        "video",
		Codec:       "hevc",
		PixelFormat: "yuv420p10le",
	})
	if err != nil {
		t.Fatalf("marshal mediaStream: %v", err)
	}
	if !strings.Contains(string(raw), `"pixelFormat":"yuv420p10le"`) {
		t.Fatalf("expected pixelFormat in JSON, got %s", raw)
	}
	rawEmpty, err := json.Marshal(mediaStream{Index: 0, Type: "video", Codec: "h264"})
	if err != nil {
		t.Fatalf("marshal empty pixelFormat: %v", err)
	}
	if strings.Contains(string(rawEmpty), `"pixelFormat"`) {
		t.Fatalf("expected empty pixelFormat to be omitted, got %s", rawEmpty)
	}

	for _, high := range []string{"yuv420p10le", "yuv420p10be", "yuv422p10le", "p010le", "yuv420p12le", "p012le"} {
		if !isHighBitDepthPixelFormat(high) {
			t.Fatalf("expected %q to be detected as high bit depth", high)
		}
	}
	for _, eightBit := range []string{"", "yuv420p", "yuvj420p", "nv12", "nv21", "yuv410p", "yuv411p"} {
		if isHighBitDepthPixelFormat(eightBit) {
			t.Fatalf("expected 8-bit format %q not to be detected as high bit depth", eightBit)
		}
	}
}

func TestJobPlaylistReadyRequiresMasterWhenExpected(t *testing.T) {
	dir := t.TempDir()
	playlist := "#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:4.0,\n000000.m4s\n"
	if err := os.WriteFile(filepath.Join(dir, "index.m3u8"), []byte(playlist), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "init.mp4"), []byte("ftyp"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "000000.m4s"), []byte("moof"), 0o600); err != nil {
		t.Fatal(err)
	}

	if !jobPlaylistReady(dir, false) {
		t.Fatal("expected index.m3u8 job to be ready when master is not required")
	}
	if jobPlaylistReady(dir, true) {
		t.Fatal("expected master.m3u8 job not to be ready when master.m3u8 is missing")
	}
	if err := os.WriteFile(filepath.Join(dir, "master.m3u8"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if jobPlaylistReady(dir, true) {
		t.Fatal("expected master.m3u8 job not to be ready when master.m3u8 is empty")
	}
	if err := os.WriteFile(filepath.Join(dir, "master.m3u8"), []byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000000\nindex.m3u8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !jobPlaylistReady(dir, true) {
		t.Fatal("expected master.m3u8 job to be ready once master.m3u8 is populated")
	}
}

func TestMediaStartMixedMultiAudioCodecLabel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub test")
	}
	stubFFmpeg := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(stubFFmpeg, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	mgr := &mediaManager{
		available: true,
		ffmpeg:    stubFFmpeg,
		dir:       t.TempDir(),
		baseURL:   "http://127.0.0.1:0",
		jobs:      make(map[string]*mediaJob),
		sources:   make(map[string]*mediaSource),
		stop:      make(chan struct{}),
	}
	defer mgr.close()

	sampleFile := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(sampleFile, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}

	startJob := func(streams []mediaStream) mediaJob {
		f, err := os.Open(sampleFile)
		if err != nil {
			t.Fatal(err)
		}
		srcID, err := mgr.addSource(f, "movie.mkv")
		if err != nil {
			f.Close()
			t.Fatal(err)
		}
		job, err := mgr.start(t.Context(), srcID, mediaInfo{
			Format:   "matroska",
			Duration: 60,
			Streams:  streams,
		}, mediaOptions{
			Mode:       "auto",
			MultiAudio: true,
		})
		if err != nil {
			t.Fatalf("mgr.start: %v", err)
		}
		mgr.release(job.ID)
		return job
	}

	mixed := startJob([]mediaStream{
		{Index: 0, Type: "video", Codec: "h264", PixelFormat: "yuv420p", Width: 1920, Height: 1080},
		{Index: 1, Type: "audio", Codec: "aac", Channels: 6, Language: "zho"},
		{Index: 2, Type: "audio", Codec: "ac3", Channels: 6, Language: "eng"},
	})
	if mixed.AudioCodec != "AAC Cinema Stereo" {
		t.Fatalf("mixed multi-audio AudioCodec = %q, want %q", mixed.AudioCodec, "AAC Cinema Stereo")
	}

	uniform := startJob([]mediaStream{
		{Index: 0, Type: "video", Codec: "h264", PixelFormat: "yuv420p", Width: 1920, Height: 1080},
		{Index: 1, Type: "audio", Codec: "aac", Channels: 6, Language: "zho"},
		{Index: 2, Type: "audio", Codec: "aac", Channels: 6, Language: "eng"},
	})
	if uniform.AudioCodec != "AAC Copy" {
		t.Fatalf("uniform AAC multi-audio AudioCodec = %q, want %q", uniform.AudioCodec, "AAC Copy")
	}
}
