package server

import (
	"bytes"
	"context"
	"image/jpeg"
	"os"
	"testing"
	"time"
)

func TestLiveMoviePosterFallbacks(t *testing.T) {
	if os.Getenv("CLOUD_TORRENT_LIVE_POSTERS") != "1" {
		t.Skip("set CLOUD_TORRENT_LIVE_POSTERS=1 to test public cover providers")
	}
	for _, item := range []struct{ kind, imdb string }{
		{"movie", "tt31170389"}, {"series", "tt17001504"},
	} {
		t.Run(item.kind, func(t *testing.T) {
			s := &Server{remote: remoteClient()}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			source, err := s.lookupPosterFallback(ctx, item.imdb, item.kind)
			if err != nil {
				t.Fatal(err)
			}
			data, headers, err := s.fetchPosterImage(ctx, source.url)
			if err != nil {
				t.Fatal(err)
			}
			config, err := jpeg.DecodeConfig(bytes.NewReader(data))
			if err != nil || config.Width <= 0 || config.Height <= 0 {
				t.Fatalf("provider did not return a decodable cover: %v", err)
			}
			t.Logf("%s: %s, %d bytes, %dx%d", source.name, headers.Get("Content-Type"), len(data), config.Width, config.Height)
		})
	}
}
