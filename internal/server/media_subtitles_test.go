package server

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

func TestSubtitleArgumentsExtractOnlyTheSelectedTextStream(t *testing.T) {
	info := mediaInfo{Streams: []mediaStream{
		{Index: 0, Type: "video", Codec: "h264"},
		{Index: 2, Type: "audio", Codec: "aac"},
		{Index: 7, Type: "subtitle", Codec: "ass"},
		{Index: 8, Type: "subtitle", Codec: "hdmv_pgs_subtitle"},
	}}
	args, err := subtitleArgs("http://127.0.0.1/source", info, 7)
	if err != nil {
		t.Fatal(err)
	}
	command := strings.Join(args, " ")
	for _, required := range []string{"-map 0:7", "-vn", "-an", "-dn", "-c:s webvtt", "-f webvtt pipe:1"} {
		if !strings.Contains(command, required) {
			t.Fatalf("missing %q: %s", required, command)
		}
	}
	for _, forbidden := range []string{"-c:v", "-c:a", "-vf", "subtitles=", "libx264", "hls"} {
		if strings.Contains(command, forbidden) {
			t.Fatalf("subtitle extraction converts video/audio: %s", command)
		}
	}
	for _, index := range []int{0, 2, 8, -1, 100} {
		if _, err := subtitleArgs("source", info, index); err == nil {
			t.Fatalf("invalid/bitmap subtitle %d accepted", index)
		}
	}
}

func TestSubtitleBufferNeverSilentlyTruncatesOrBypassesTheLimit(t *testing.T) {
	var output subtitleBuffer
	if _, err := io.Copy(&output, io.LimitReader(strings.NewReader(strings.Repeat("a", maxSubtitleBytes+1)), maxSubtitleBytes+1)); err == nil {
		t.Fatal("oversized extraction accepted")
	}
	if len(output.data) > maxSubtitleBytes {
		t.Fatal("output exceeded the caption memory limit")
	}
	output.data = nil
	if n, err := output.Write(make([]byte, maxSubtitleBytes)); err != nil || n != maxSubtitleBytes {
		t.Fatal("exact limit rejected:", n, err)
	}
	if _, err := output.Write([]byte{1}); err == nil || len(output.data) != maxSubtitleBytes {
		t.Fatal("additional bytes silently accepted or truncated")
	}
}

func TestSubtitlePacketHexDumpAndFormatConversion(t *testing.T) {
	// Hex dump with partial second line and hex-looking ASCII column ("abcdef").
	subripDump := "\n00000000: e982 a3e6 98af e698 8ee5 aa9a e79a 84e4  abcdef..........\n00000010: b880 e5a4 a9                             abc..\n"
	assPayload := []byte("12,0,Default,,0,0,0,,{\\fad(150,150)}第一行\\N第二行")
	assDump := "\n00000000: "
	for i, b := range assPayload {
		if i > 0 && i%2 == 0 {
			assDump += " "
		}
		assDump += strings.ToLower(string("0123456789abcdef"[b>>4])) + strings.ToLower(string("0123456789abcdef"[b&0x0f]))
	}
	assDump += "  payload\n"

	// mov_text: 2-byte big-endian length (5 -> "Hello") followed by trailing styl box bytes that must be ignored.
	movDump := "\n00000000: 0005 4865 6c6c 6f00 0000 1073 7479 6c00  ..Hello....styl.\n"
	drawingDump := "\n00000000: 312c 302c 442c 2c30 2c30 2c30 2c2c 7b5c  1,0,D,,0,0,0,,{\\\n00000010: 7031 7d6d 2030 2030                      p1}m 0 0\n"

	vttSRT, err := buildWebVTTFromPackets("subrip", []ffprobeSubtitlePacket{
		{PtsTime: "69.361000", DurationTime: "2.127000", Data: subripDump},
	})
	if err != nil || !strings.Contains(string(vttSRT), "00:01:09.361 --> 00:01:11.488\n那是明媚的一天\n") {
		t.Fatalf("unexpected subrip WebVTT output: %v\n%s", err, vttSRT)
	}

	vttASS, err := buildWebVTTFromPackets("ass", []ffprobeSubtitlePacket{
		{PtsTime: "5.0", DurationTime: "3.0", Data: assDump},
		{PtsTime: "9.0", DurationTime: "2.0", Data: drawingDump},
	})
	if err != nil || !strings.Contains(string(vttASS), "00:00:05.000 --> 00:00:08.000\n第一行\n第二行\n") || strings.Contains(string(vttASS), "m 0 0") {
		t.Fatalf("unexpected ASS WebVTT output: %v\n%s", err, vttASS)
	}

	vttMov, err := buildWebVTTFromPackets("mov_text", []ffprobeSubtitlePacket{
		{PtsTime: "1.25", DurationTime: "1.75", Data: movDump},
	})
	if err != nil || !strings.Contains(string(vttMov), "00:00:01.250 --> 00:00:03.000\nHello\n") || strings.Contains(string(vttMov), "styl") {
		t.Fatalf("unexpected mov_text WebVTT output: %v\n%s", err, vttMov)
	}

	// {\an8} top-aligned cues must consistently emit line:8% across SRT, ASS, and packet converters.
	topSRT, err := convertSRTToWebVTT("1\n00:00:01,000 --> 00:00:03,000\n{\\an8}Chapter One\n")
	if err != nil || !strings.Contains(string(topSRT), "00:00:01.000 --> 00:00:03.000 line:8%\nChapter One\n") {
		t.Fatalf("expected top-aligned SRT to emit line:8%%, got: %v\n%s", err, topSRT)
	}
	topASS, err := convertASSToWebVTT("[V4+ Styles]\nFormat: Name, Fontname, Fontsize, Alignment\nStyle: Default,Noto Sans SC,48,2\nStyle: TopNote,Noto Sans SC,44,8\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,{\\an8}Title Card\nDialogue: 0,0:00:04.00,0:00:06.00,TopNote,,0,0,0,,Style Header\nDialogue: 0,0:00:07.00,0:00:09.00,TopNote,,0,0,0,,{\\an2}Bottom Override\n")
	if err != nil ||
		!strings.Contains(string(topASS), "00:00:01.000 --> 00:00:03.000 line:8%\nTitle Card\n") ||
		!strings.Contains(string(topASS), "00:00:04.000 --> 00:00:06.000 line:8%\nStyle Header\n") ||
		!strings.Contains(string(topASS), "00:00:07.000 --> 00:00:09.000\nBottom Override\n") {
		t.Fatalf("expected inline + style-level ASS alignment handling, got: %v\n%s", err, topASS)
	}
	topAssPayload := []byte("12,0,Default,,0,0,0,,{\\an8}Opening Sign")
	topAssDump := "\n00000000: "
	for i, b := range topAssPayload {
		if i > 0 && i%2 == 0 {
			topAssDump += " "
		}
		topAssDump += strings.ToLower(string("0123456789abcdef"[b>>4])) + strings.ToLower(string("0123456789abcdef"[b&0x0f]))
	}
	topAssDump += "  payload\n"
	vttTopPkt, err := buildWebVTTFromPackets("ass", []ffprobeSubtitlePacket{
		{PtsTime: "2.0", DurationTime: "2.5", Data: topAssDump},
	})
	if err != nil || !strings.Contains(string(vttTopPkt), "00:00:02.000 --> 00:00:04.500 line:8%\nOpening Sign\n") {
		t.Fatalf("expected top-aligned packet cue to emit line:8%%, got: %v\n%s", err, vttTopPkt)
	}
}

func TestSubtitlePersistentCacheWindowExtractionAndBackgroundLifecycle(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	s := testServer(t)
	manager, err := newMediaManagerWithCacheRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.close()
	s.media = manager

	// Generate a tiny MKV with an embedded SRT subtitle track.
	dir := s.engine.Config().DownloadDirectory
	srtPath := dir + "/sample.srt"
	mkvPath := dir + "/sample.mkv"
	if err := os.WriteFile(srtPath, []byte("1\n00:00:00,200 --> 00:00:01,500\n你好世界\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=black:s=64x64:d=2:r=10",
		"-i", srtPath,
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:s", "srt",
		"-y", mkvPath,
	).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg fixture: %v: %s", err, out)
	}

	// Before extraction, ?cached=1 returns 204 No Content without blocking.
	if w := request(s, "GET", "/api/media/subtitles?path=sample.mkv&stream=1&cached=1", ""); w.Code != 204 {
		t.Fatalf("expected 204 on cold cache poll, got %d", w.Code)
	}

	// Direct windowed extraction via subtitlesWindow extracts the UTF-8 cue cleanly.
	f, err := os.Open(mkvPath)
	if err != nil {
		t.Fatal(err)
	}
	srcID, err := manager.addSource(f, "sample.mkv")
	if err != nil {
		f.Close()
		t.Fatal(err)
	}
	winVTT, winStart, winEnd, err := manager.subtitlesWindow(t.Context(), srcID, "subrip", 1, 0)
	manager.removeSource(srcID)
	if err != nil || winStart != 0 || winEnd <= 0 || !strings.Contains(string(winVTT), "你好世界") {
		t.Fatalf("windowed subtitle extraction failed: start=%v end=%v err=%v vtt=%q", winStart, winEnd, err, winVTT)
	}

	// Full extraction populates persistent disk cache; subsequent ?cached=1 returns 200 OK.
	w := request(s, "GET", "/api/media/subtitles?path=sample.mkv&stream=1", "")
	if w.Code != 200 || w.Header().Get("X-Subtitle-Complete") != "1" || !strings.Contains(w.Body.String(), "你好世界") {
		t.Fatalf("full subtitle extraction failed: %d %q", w.Code, w.Body.String())
	}
	wCached := request(s, "GET", "/api/media/subtitles?path=sample.mkv&stream=1&cached=1", "")
	if wCached.Code != 200 || wCached.Header().Get("X-Subtitle-Complete") != "1" || !strings.Contains(wCached.Body.String(), "你好世界") {
		t.Fatalf("expected 200 from persistent disk cache, got %d %q", wCached.Code, wCached.Body.String())
	}

	// Internal warmer sources never report busy in references(), and releaseReferences cancels bgSubs cleanly.
	fInternal, err := os.Open(mkvPath)
	if err != nil {
		t.Fatal(err)
	}
	internalID, err := manager.addInternalSource(fInternal, mkvPath)
	if err != nil {
		fInternal.Close()
		t.Fatal(err)
	}
	if manager.references(mkvPath) {
		t.Fatal("internal subtitle warmer source must not block references() / deletion")
	}
	canceled := false
	doneCh := make(chan struct{})
	manager.mu.Lock()
	manager.bgSubs["key"] = &bgSubtitleJob{
		name:   mkvPath,
		cancel: func() { canceled = true; close(doneCh) },
		done:   doneCh,
	}
	manager.mu.Unlock()
	manager.releaseReferences(mkvPath)
	if !canceled || manager.hasSource(internalID) {
		t.Fatalf("releaseReferences did not cancel bgSub (%v) or close internal source", canceled)
	}
}

func TestPGSSubtitleArgsSidecarsInlineASSTagsAndDiagnosticEndpoint(t *testing.T) {
	info := mediaInfo{Streams: []mediaStream{
		{Index: 0, Type: "video", Codec: "hevc"},
		{Index: 1, Type: "audio", Codec: "eac3"},
		{Index: 2, Type: "subtitle", Codec: "subrip"},
		{Index: 3, Type: "subtitle", Codec: "hdmv_pgs_subtitle"},
		{Index: 4, Type: "subtitle", Codec: "dvd_subtitle"},
	}}
	if !browserSubtitleCodec("hdmv_pgs_subtitle") || bitmapSubtitleCodec("subrip") || browserSubtitleCodec("dvd_subtitle") {
		t.Fatal("unexpected browser/bitmap subtitle codec classification")
	}
	args, err := pgsSubtitleArgs("http://127.0.0.1/source", info, 3)
	if err != nil {
		t.Fatalf("pgsSubtitleArgs failed: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, req := range []string{"-map 0:3", "-vn", "-an", "-dn", "-c:s copy", "-f sup pipe:1"} {
		if !strings.Contains(joined, req) {
			t.Fatalf("missing %q in PGS args: %s", req, joined)
		}
	}
	for _, reject := range []int{0, 1, 2, 4, 99} {
		if _, err := pgsSubtitleArgs("http://127.0.0.1/source", info, reject); err == nil {
			t.Fatalf("pgsSubtitleArgs unexpectedly accepted stream %d", reject)
		}
	}

	// ASS inline {\i1}/{\b1}/{\u1} converts to balanced WebVTT tags while escaping raw < > &
	formatted := cleanASSText(`{\an8\i1}Hello <world> & {\b1}friends{\i0} forever`)
	if formatted != "<i>Hello &lt;world&gt; &amp; <b>friends</b></i><b> forever</b>" {
		t.Fatalf("unexpected ASS inline formatting: %q", formatted)
	}

	// Verify SUP sidecar discovery + serving + /api/media/diagnostic logging endpoint
	s := testServer(t)
	dir := s.engine.Config().DownloadDirectory
	if err := os.WriteFile(dir+"/cinema.mp4", []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Minimal valid PGS END segment: "PG" + PTS(4) + DTS(4) + segType(0x80) + segLen(0x0000)
	supBytes := []byte{'P', 'G', 0, 0, 0x23, 0x28, 0, 0, 0, 0, 0x80, 0x00, 0x00}
	if err := os.WriteFile(dir+"/cinema.chs.sup", supBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	sidecars := discoverSidecarSubtitles(dir, "cinema.mp4")
	if len(sidecars) != 1 || sidecars[0].Format != "sup" || sidecars[0].Language != "zh-CN" {
		t.Fatalf("expected discovered zh-CN .sup sidecar, got %+v", sidecars)
	}
	wSidecar := request(s, "GET", "/api/media/sidecar?path=cinema.mp4&file=cinema.chs.sup", "")
	if wSidecar.Code != 200 || wSidecar.Header().Get("X-Subtitle-Format") != "pgs" || wSidecar.Header().Get("Content-Type") != "application/x-pgs-sup" || wSidecar.Body.Len() != len(supBytes) {
		t.Fatalf("unexpected .sup sidecar response: code=%d type=%q fmt=%q len=%d",
			wSidecar.Code, wSidecar.Header().Get("Content-Type"), wSidecar.Header().Get("X-Subtitle-Format"), wSidecar.Body.Len())
	}

	wDiag := request(s, "POST", "/api/media/diagnostic", `{"event":"playback-start","path":"cinema.mp4","mode":"direct","gpu":"webgpu","video":"hevc","audio":"aac","subtitle":"pgs"}`)
	if wDiag.Code != 204 {
		t.Fatalf("expected 204 from /api/media/diagnostic, got %d: %s", wDiag.Code, wDiag.Body.String())
	}
	if wBad := request(s, "POST", "/api/media/diagnostic", `{}`); wBad.Code != 400 {
		t.Fatalf("expected 400 on empty diagnostic event, got %d", wBad.Code)
	}

	// Leading whitespace before WEBVTT and mislabeled .vtt files with SRT comma timestamps normalize cleanly
	vttLeading, err := convertSubtitleToWebVTT([]byte("\n  WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHi\n"), "vtt")
	if err != nil || !strings.HasPrefix(string(vttLeading), "WEBVTT\n") {
		t.Fatalf("expected WEBVTT at byte 0, got %q (%v)", string(vttLeading), err)
	}
	vttMislabeled, err := convertSubtitleToWebVTT([]byte("1\n00:00:01,250 --> 00:00:03,500\nMislabeled SRT as VTT\n"), "vtt")
	if err != nil || !strings.Contains(string(vttMislabeled), "00:00:01.250 --> 00:00:03.500") {
		t.Fatalf("expected mislabeled .vtt SRT timestamps to normalize, got %q (%v)", string(vttMislabeled), err)
	}

	// Legacy GB18030, Big5 Traditional Chinese, and Windows-1252 subtitles decode without mojibake!
	gbRaw, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("1\n00:00:01,000 --> 00:00:03,000\n你好，世界！这是简体中文字幕测试\n"))
	if err != nil {
		t.Fatal(err)
	}
	gbVTT, err := convertSubtitleToWebVTT(gbRaw, "srt")
	if err != nil || !strings.Contains(string(gbVTT), "这是简体中文字幕测试") {
		t.Fatalf("GB18030 SRT decode failed: err=%v vtt=%q", err, gbVTT)
	}

	big5Raw, err := traditionalchinese.Big5.NewEncoder().Bytes([]byte("1\n00:00:01,000 --> 00:00:03,000\n繁體中文字幕測試，香港電影雙語校對\n"))
	if err != nil {
		t.Fatal(err)
	}
	big5VTT, err := convertSubtitleToWebVTT(big5Raw, "srt")
	if err != nil || !strings.Contains(string(big5VTT), "繁體中文字幕測試，香港電影雙語校對") {
		t.Fatalf("Big5 SRT decode failed: err=%v vtt=%q", err, big5VTT)
	}

	winRaw, err := charmap.Windows1252.NewEncoder().Bytes([]byte("1\n00:00:01,000 --> 00:00:03,000\nDon’t worry, Señor! Café “au lait”\n"))
	if err != nil {
		t.Fatal(err)
	}
	winVTT, err := convertSubtitleToWebVTT(winRaw, "srt")
	if err != nil || !strings.Contains(string(winVTT), "Don’t worry, Señor! Café “au lait”") {
		t.Fatalf("Windows-1252 SRT decode failed: err=%v vtt=%q", err, winVTT)
	}
}

func TestMediaSubtitleClockedWindowSparseTrack(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}

	if got := subtitleClockMap(mediaInfo{Streams: []mediaStream{{Type: "video"}, {Type: "audio"}}}); got != "0:a:0" {
		t.Fatalf("expected 0:a:0 when audio present, got %q", got)
	}
	if got := subtitleClockMap(mediaInfo{Streams: []mediaStream{{Type: "video"}}}); got != "0:v:0" {
		t.Fatalf("expected 0:v:0 when only video present, got %q", got)
	}
	if got := subtitleClockMap(mediaInfo{Streams: []mediaStream{{Type: "subtitle"}}}); got != "" {
		t.Fatalf("expected empty clock map with no audio/video, got %q", got)
	}

	s := testServer(t)
	manager, err := newMediaManagerWithCacheRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.close()
	s.media = manager
	dir := s.engine.Config().DownloadDirectory
	srtPath := dir + "/sparse.srt"
	mkvPath := dir + "/sparse.mkv"
	// Sparse forced-like subtitle track: one cue near start, long empty gap afterward.
	if err := os.WriteFile(srtPath, []byte("1\n00:00:00,400 --> 00:00:01,200\nForced Sign\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=black:s=64x64:d=8:r=10",
		"-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo:d=8",
		"-i", srtPath,
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-c:s", "srt",
		"-y", mkvPath,
	).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg sparse fixture: %v: %s", err, out)
	}

	// Windowed request at t=0 returns the early cue via the clocked extractor.
	w0 := request(s, "GET", "/api/media/subtitles?path=sparse.mkv&stream=2&at=0", "")
	if w0.Code != 200 || !strings.Contains(w0.Body.String(), "Forced Sign") {
		t.Fatalf("expected sparse cue at t=0, got %d %q", w0.Code, w0.Body.String())
	}

	// Windowed request inside the empty gap (at=5s) returns valid empty WEBVTT cleanly without stalling.
	wGap := request(s, "GET", "/api/media/subtitles?path=sparse.mkv&stream=2&at=5", "")
	if wGap.Code != 200 || !strings.HasPrefix(wGap.Body.String(), "WEBVTT") {
		t.Fatalf("expected clean empty WEBVTT in sparse gap, got %d %q", wGap.Code, wGap.Body.String())
	}
}

func TestMediaSubtitleClockedWindowMidMovieTimestampAccuracy(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	manager, err := newMediaManagerWithCacheRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.close()

	dir := t.TempDir()
	srtPath := dir + "/mid.srt"
	mkvPath := dir + "/mid.mkv"
	srtBody := "1\n00:00:01,000 --> 00:00:02,000\nEarly Cue\n\n2\n00:00:18,500 --> 00:00:21,000\n中文字幕测试\n\n"
	if err := os.WriteFile(srtPath, []byte(srtBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=black:s=64x64:d=28:r=5",
		"-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo:d=28",
		"-i", srtPath,
		"-c:v", "libx264", "-g", "10", "-pix_fmt", "yuv420p", "-c:a", "flac", "-c:s", "srt",
		"-y", mkvPath,
	).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg mid fixture: %v: %s", err, out)
	}

	f, err := os.Open(mkvPath)
	if err != nil {
		t.Fatal(err)
	}
	srcID, err := manager.addSource(f, "mid.mkv")
	if err != nil {
		f.Close()
		t.Fatal(err)
	}
	defer manager.removeSource(srcID)

	// at=25s seeks to winStart=10s; -output_ts_offset must preserve the exact 00:18.500 cue time.
	vtt, winStart, winEnd, err := manager.subtitlesWindowWithClock(t.Context(), srcID, "0:a:0", "subrip", 2, 25)
	if err != nil {
		t.Fatalf("mid-movie clocked window failed: %v", err)
	}
	if winStart != 10 || winEnd <= 25 {
		t.Fatalf("unexpected window bounds: start=%v end=%v", winStart, winEnd)
	}
	text := string(vtt)
	if !strings.Contains(text, "00:18.500 --> 00:21.000") || !strings.Contains(text, "中文字幕测试") {
		t.Fatalf("expected exact absolute timestamp for mid-movie cue, got:\n%s", text)
	}
	if strings.Contains(text, "Early Cue") {
		t.Fatalf("early cue before winStart leaked into mid-movie window:\n%s", text)
	}
}

func TestSelectWarmSubtitleTargetsPrioritizesAllTextAndCapsPGS(t *testing.T) {
	info := mediaInfo{Streams: []mediaStream{
		{Index: 0, Type: "video", Codec: "hevc"},
		{Index: 1, Type: "audio", Codec: "eac3"},
		{Index: 2, Type: "subtitle", Codec: "hdmv_pgs_subtitle"},
		{Index: 3, Type: "subtitle", Codec: "hdmv_pgs_subtitle"},
		{Index: 4, Type: "subtitle", Codec: "hdmv_pgs_subtitle"},
		{Index: 5, Type: "subtitle", Codec: "subrip"},
		{Index: 6, Type: "subtitle", Codec: "subrip"},
		{Index: 7, Type: "subtitle", Codec: "subrip"},
		{Index: 8, Type: "subtitle", Codec: "subrip"},
		{Index: 9, Type: "subtitle", Codec: "subrip"},
		{Index: 10, Type: "subtitle", Codec: "subrip"},
		{Index: 11, Type: "subtitle", Codec: "subrip"}, // e.g. Chinese SRT
		{Index: 12, Type: "subtitle", Codec: "ass"},
	}}
	targets := selectWarmSubtitleTargets(info, 11, func(idx int, _ bool) bool {
		return idx == 5 // already cached
	})
	if len(targets) == 0 || targets[0].idx != 11 || targets[0].isPGS {
		t.Fatalf("expected priority text stream 11 first, got %+v", targets)
	}
	textCount, pgsCount := 0, 0
	for _, tgt := range targets {
		if tgt.idx == 5 {
			t.Fatalf("already-cached stream 5 should be skipped: %+v", targets)
		}
		if tgt.isPGS {
			pgsCount++
		} else {
			textCount++
		}
	}
	if textCount != 7 {
		t.Fatalf("expected all 7 uncached text tracks warmed, got %d (%+v)", textCount, targets)
	}
	if pgsCount != maxWarmBitmapSubtitleStreams {
		t.Fatalf("expected PGS tracks capped at %d, got %d (%+v)", maxWarmBitmapSubtitleStreams, pgsCount, targets)
	}
}

func TestPruneSubtitleCacheDirEvictsBitmapBeforeText(t *testing.T) {
	dir := t.TempDir()
	oldTime := time.Now().Add(-2 * time.Hour)
	midTime := time.Now().Add(-1 * time.Hour)
	newTime := time.Now()

	writeFile := func(name string, size int, mt time.Time) string {
		p := dir + "/" + name
		if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
		return p
	}
	vttOld := writeFile("a-1.vtt", 100, oldTime)
	supOld := writeFile("b-2.sup", 600, midTime)
	supNew := writeFile("c-3.sup", 600, newTime)

	// Total = 1300; cap = 750 -> must evict oldest .sup (600) leaving 700, keeping older .vtt intact.
	pruneSubtitleCacheDir(dir, 750, false)

	if _, err := os.Stat(vttOld); err != nil {
		t.Fatalf("expected older text .vtt cache to survive bitmap eviction: %v", err)
	}
	if _, err := os.Stat(supOld); !os.IsNotExist(err) {
		t.Fatalf("expected oldest .sup bitmap cache to be evicted, err=%v", err)
	}
	if _, err := os.Stat(supNew); err != nil {
		t.Fatalf("expected newer .sup bitmap cache to remain under cap: %v", err)
	}
}

func TestSubtitleDiskCacheAndSidecarWebVTTValidation(t *testing.T) {
	manager, err := newMediaManagerWithCacheRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.close()

	// 1. Text WebVTT disk cache round-trip and validation of invalid inputs.
	if got := manager.subtitleCachePath("", 0); got != "" {
		t.Fatalf("empty cache key should produce empty path, got %q", got)
	}
	if got := manager.subtitleCachePath("key", -1); got != "" {
		t.Fatalf("negative index should produce empty path, got %q", got)
	}
	vtt := []byte("WEBVTT\n\n00:00:01.000 --> 00:00:03.000\nCached subtitle\n")
	manager.writeCachedSubtitle("movie|100|200", 2, vtt)
	gotVTT, ok := manager.readCachedSubtitle("movie|100|200", 2)
	if !ok || string(gotVTT) != string(vtt) {
		t.Fatalf("expected cached VTT roundtrip, ok=%v got=%q", ok, gotVTT)
	}
	// Non-WEBVTT payload must be rejected on write and read.
	manager.writeCachedSubtitle("movie|100|200", 3, []byte("not-webvtt"))
	if _, ok := manager.readCachedSubtitle("movie|100|200", 3); ok {
		t.Fatal("invalid non-WEBVTT payload should not be cached")
	}

	// 2. PGS .sup binary disk cache round-trip and invalid magic rejection.
	validSUP := []byte{'P', 'G', 0, 0, 0, 1, 0, 0, 0, 0, 0x80, 0, 0}
	manager.writeCachedSubtitleFormat("movie|100|200", 4, true, validSUP)
	gotSUP, ok := manager.readCachedSubtitleFormat("movie|100|200", 4, true)
	if !ok || string(gotSUP) != string(validSUP) {
		t.Fatalf("expected cached PGS .sup roundtrip, ok=%v len=%d", ok, len(gotSUP))
	}
	manager.writeCachedSubtitleFormat("movie|100|200", 5, true, []byte("bad-pgs"))
	if _, ok := manager.readCachedSubtitleFormat("movie|100|200", 5, true); ok {
		t.Fatal("invalid PGS payload should not be cached")
	}

	// 3. readSidecarSubtitleWebVTT converts UTF-8/GB18030 SRT and ASS sidecars and rejects bitmap .sup sidecars.
	dir := t.TempDir()
	mediaFile := dir + "/Film.2026.mkv"
	if err := os.WriteFile(mediaFile, []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	gbBytes, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("1\n00:00:00,500 --> 00:00:02,500\n国标中文字幕\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/Film.2026.zh.srt", gbBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/Film.2026.en.sup", validSUP, 0o600); err != nil {
		t.Fatal(err)
	}
	converted, err := readSidecarSubtitleWebVTT(dir, "Film.2026.mkv", "Film.2026.zh.srt")
	if err != nil || !strings.Contains(string(converted), "WEBVTT") || !strings.Contains(string(converted), "国标中文字幕") {
		t.Fatalf("GB18030 sidecar WebVTT conversion failed: err=%v out=%q", err, converted)
	}
	if _, err := readSidecarSubtitleWebVTT(dir, "Film.2026.mkv", "Film.2026.en.sup"); err == nil {
		t.Fatal("expected bitmap .sup sidecar to be rejected by readSidecarSubtitleWebVTT")
	}
}





