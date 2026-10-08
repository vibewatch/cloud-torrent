package server

import (
	"io"
	"strings"
	"testing"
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
