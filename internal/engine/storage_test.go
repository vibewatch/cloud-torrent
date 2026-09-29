package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

func TestAsyncMetadataCannotInitializeReservedStorage(t *testing.T) {
	config := testConfig(t)
	engine := testEngine(t, config)
	info := metainfo.Info{
		Name: ".cloud-torrent", PieceLength: 16384, Pieces: make([]byte, 20),
		Files: []metainfo.FileInfo{
			{Path: []string{"state.json"}, Length: 0},
			{Path: []string{"payload"}, Length: 1},
		},
	}
	data, err := bencode.Marshal(info)
	requireOK(t, err)
	hash := metainfo.HashBytes(data)
	requireOK(t, engine.NewMagnet("magnet:?xt=urn:btih:"+hash.HexString()))
	statePath := filepath.Join(config.DownloadDirectory, ".cloud-torrent", "state.json")
	before, err := os.ReadFile(statePath)
	requireOK(t, err)
	engine.mut.Lock()
	source := engine.ts[hash.HexString()].t
	engine.mut.Unlock()
	metadataErr := source.SetInfoBytes(data)
	after, err := os.ReadFile(statePath)
	requireOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("asynchronous metadata modified reserved state before validation")
	}
	if metadataErr == nil {
		t.Fatal("reserved metadata reached storage initialization")
	}
	engine.workers.Wait()
	if item := engine.GetTorrents()[hash.HexString()]; item.Error == "" || item.Status != "error" || item.Started {
		t.Fatal("rejected metadata did not become a visible paused error")
	}
	if err := engine.StartTorrent(hash.HexString()); err == nil {
		t.Fatal("rejected metadata could be resumed")
	}
}
