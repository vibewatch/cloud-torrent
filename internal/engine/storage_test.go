package engine

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

func TestCompletedFilesReleaseHandlesWithoutDroppingDownload(t *testing.T) {
	if _, err := os.ReadDir("/proc/self/fd"); err != nil {
		t.Skip("requires Linux descriptor inspection")
	}
	for _, seeding := range []bool{false, true} {
		t.Run(map[bool]string{false: "no-seeding", true: "seeding"}[seeding], func(t *testing.T) {
			config := testConfig(t)
			config.EnableUpload, config.EnableSeeding = seeding, seeding
			requireOK(t, os.MkdirAll(filepath.Join(config.DownloadDirectory, "sample"), 0750))
			for _, name := range []string{"first.bin", "second.bin"} {
				requireOK(t, os.WriteFile(filepath.Join(config.DownloadDirectory, "sample", name), make([]byte, 16384), 0600))
			}
			e := testEngine(t, config)
			spec := testSpec(t)
			hash := spec.InfoHash.HexString()
			requireOK(t, e.NewTorrent(spec))
			e.mut.Lock()
			source := e.ts[hash].t
			e.mut.Unlock()
			waitFor(t, "verified completion", func() bool {
				snapshot := e.GetTorrents()[hash]
				return snapshot.Ready
			})
			assertReleased := func() {
				t.Helper()
				entries, err := os.ReadDir("/proc/self/fd")
				requireOK(t, err)
				for _, entry := range entries {
					path, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
					if err == nil && strings.HasPrefix(path, config.DownloadDirectory+string(os.PathSeparator)) {
						t.Errorf("completed download retains file descriptor %s: %s", entry.Name(), path)
					}
				}
				mappings, err := os.ReadFile("/proc/self/maps")
				requireOK(t, err)
				if bytes.Contains(mappings, []byte(config.DownloadDirectory+string(os.PathSeparator))) {
					t.Error("completed download retains memory mappings")
				}
				select {
				case <-source.Closed():
					t.Fatal("resource cleanup dropped the download")
				default:
				}
				if e.GetTorrents()[hash] == nil {
					t.Fatal("resource cleanup removed download history")
				}
			}
			assertReleased()
			reader := source.NewReader()
			data, err := io.ReadAll(reader)
			requireOK(t, reader.Close())
			requireOK(t, err)
			if !bytes.Equal(data, make([]byte, 32768)) {
				t.Fatal("completed data no longer readable for seeding")
			}
			assertReleased()
			requireOK(t, e.Close())
			e = testEngine(t, config)
			e.mut.Lock()
			source = e.ts[hash].t
			e.mut.Unlock()
			reader = source.NewReader()
			data, err = io.ReadAll(reader)
			requireOK(t, reader.Close())
			requireOK(t, err)
			if len(data) != 32768 {
				t.Fatal("restored completed data no longer readable")
			}
			assertReleased()
		})
	}
}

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
	statePath := filepath.Join(config.StateDirectory, "state.json")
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
