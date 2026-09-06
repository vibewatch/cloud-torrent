package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

func TestV2MagnetAPIAndTorrentControls(t *testing.T) {
	s := testServer(t)
	hash := strings.Repeat("abcd", 16)
	magnet := "magnet:?xt=urn:btmh:1220" + hash
	for range 2 {
		w := request(s, "POST", "/api/magnet", magnet)
		if w.Code != 200 {
			t.Fatalf("adding v2-only magnet: %d %s", w.Code, w.Body)
		}
	}
	w := request(s, "GET", "/api/state?files=0&torrentFiles=0", "")
	var state struct{ Torrents map[string]engine.Torrent }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &state) != nil ||
		len(state.Torrents) != 1 || state.Torrents[hash].InfoHash != hash {
		t.Fatalf("full v2 identity missing from state: %d %s", w.Code, w.Body)
	}
	for _, command := range []string{"start", "stop"} {
		w = request(s, "POST", "/api/torrent", command+":"+strings.ToUpper(hash))
		if w.Code != 200 {
			t.Fatalf("v2 control %s: %d %s", command, w.Code, w.Body)
		}
		if s.engine.GetTorrentSummaries()[hash].Started != (command == "start") {
			t.Fatalf("v2 control %s did not change transfer state", command)
		}
	}
	w = request(s, "GET", "/api/torrent/files?hash="+hash, "")
	if w.Code != 200 {
		t.Fatalf("v2 file listing: %d %s", w.Code, w.Body)
	}
	w = request(s, "POST", "/api/torrent", "delete:"+hash)
	if w.Code != 200 || len(s.engine.GetTorrentSummaries()) != 0 {
		t.Fatalf("v2 removal failed: %d %s", w.Code, w.Body)
	}
}
