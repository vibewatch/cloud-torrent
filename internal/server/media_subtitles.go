package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strconv"
	"time"
)

const maxSubtitleBytes = 5 << 20

func browserSubtitleCodec(codec string) bool {
	switch codec {
	case "subrip", "ass", "ssa", "webvtt", "mov_text", "text":
		return true
	default:
		return false
	}
}

func subtitleArgs(source string, info mediaInfo, index int) ([]string, error) {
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
	return []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-threads", "1", "-max_alloc", "268435456",
		"-protocol_whitelist", "http,tcp,pipe", "-format_whitelist", inputFormats, "-i", source,
		"-map", "0:" + strconv.Itoa(index), "-vn", "-an", "-dn", "-c:s", "webvtt", "-f", "webvtt", "pipe:1"}, nil
}

type subtitleBuffer struct {
	data []byte
}

func (b *subtitleBuffer) Write(data []byte) (int, error) {
	if len(data) > maxSubtitleBytes-len(b.data) {
		return 0, errors.New("subtitles exceed the 5 MB limit")
	}
	b.data = append(b.data, data...)
	return len(data), nil
}

func (m *mediaManager) subtitles(ctx context.Context, source string, args []string) ([]byte, error) {
	select {
	case m.probes <- struct{}{}:
		defer func() { <-m.probes }()
	default:
		return nil, errors.New("subtitle extraction is busy; try again shortly")
	}
	if !m.hasSource(source) {
		return nil, errors.New("media was deleted or became unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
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
