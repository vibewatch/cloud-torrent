package server

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

func TestTorrentFileDecoderLimitsAndRecovery(t *testing.T) {
	valid, hash := torrentFileFixture(t)
	meta, err := metainfo.Load(bytes.NewReader(valid))
	if err != nil {
		t.Fatal(err)
	}
	nestedList := func(depth int) string {
		return strings.Repeat("l", depth) + "i0e" + strings.Repeat("e", depth)
	}
	withExtension := func(depth int) string {
		return "d4:info" + string(meta.InfoBytes) + "1:x" + nestedList(depth) + "e"
	}
	for _, tc := range []struct {
		name, data, wantError string
	}{
		{"extension-at-limit", withExtension(bencode.DefaultMaxDepth - 1), ""},
		{"extension-over-limit", withExtension(bencode.DefaultMaxDepth), "nesting depth"},
		{"deep-extension", withExtension(10_000), "nesting depth"},
		{"deep-raw-info", "d4:info" + nestedList(10_000) + "e", "nesting depth"},
		{"oversized-raw-string", fmt.Sprintf("d4:info%d:e", bencode.DefaultDecodeMaxStrLen+1), "exceeds limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testServer(t)
			response := request(s, http.MethodPost, "/api/torrentfile", tc.data)
			if tc.wantError == "" {
				if response.Code != http.StatusOK {
					t.Fatalf("valid torrent rejected: %d %s", response.Code, response.Body.String())
				}
			} else {
				if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), tc.wantError) {
					t.Fatalf("expected decoding error %q, got %d %s", tc.wantError, response.Code, response.Body.String())
				}
				if len(s.engine.GetTorrents()) != 0 {
					t.Fatal("rejected torrent changed engine state")
				}
				response = request(s, http.MethodPost, "/api/torrentfile", string(valid))
				if response.Code != http.StatusOK {
					t.Fatalf("valid upload after rejection failed: %d %s", response.Code, response.Body.String())
				}
			}
			torrents := s.engine.GetTorrents()
			if len(torrents) != 1 || torrents[hash] == nil || !torrents[hash].Loaded {
				t.Fatal("valid v1 torrent was not registered with its expected identity")
			}
		})
	}
}
