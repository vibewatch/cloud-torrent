package engine

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/merkle"
	"github.com/anacrolix/torrent/metainfo"
)

func testV2Spec(t *testing.T, hybrid bool) (*torrent.TorrentSpec, map[string][]byte) {
	t.Helper()
	return testV2SpecLayout(t, hybrid, false)
}

func testV2SpecLayout(t *testing.T, hybrid, unaligned bool) (*torrent.TorrentSpec, map[string][]byte) {
	t.Helper()
	const pieceLength = 2 * merkle.BlockSize
	files := map[string][]byte{
		"first.bin":  bytes.Repeat([]byte("a"), 4*pieceLength),
		"second.bin": bytes.Repeat([]byte("b"), pieceLength),
	}
	if unaligned {
		files["first.bin"] = files["first.bin"][:3*pieceLength+137]
		files["second.bin"] = files["second.bin"][:merkle.BlockSize+234]
	}
	info := metainfo.Info{
		Name: "v2-sample", PieceLength: pieceLength, MetaVersion: 2,
		FileTree: metainfo.FileTree{Dir: make(map[string]metainfo.FileTree)},
	}
	layers := make(map[string]string)
	for _, name := range []string{"first.bin", "second.bin"} {
		data := files[name]
		var blocks [][sha256.Size]byte
		for offset := 0; offset < len(data); offset += merkle.BlockSize {
			blocks = append(blocks, sha256.Sum256(data[offset:min(offset+merkle.BlockSize, len(data))]))
		}
		root := merkle.RootWithPadHash(blocks, [sha256.Size]byte{})
		info.FileTree.Dir[name] = metainfo.FileTree{File: metainfo.FileTreeFile{
			Length: int64(len(data)), PiecesRoot: string(root[:]),
		}}
		if len(data) > pieceLength {
			var layer []byte
			for offset := 0; offset < len(blocks); offset += 2 {
				var pair [2][sha256.Size]byte
				copy(pair[:], blocks[offset:min(offset+2, len(blocks))])
				hash := merkle.Root(pair[:])
				layer = append(layer, hash[:]...)
			}
			layers[string(root[:])] = string(layer)
		}
		if hybrid {
			info.Files = append(info.Files, metainfo.FileInfo{Length: int64(len(data)), Path: []string{name}})
			if padding := (pieceLength - len(data)%pieceLength) % pieceLength; name == "first.bin" && padding != 0 {
				info.Files = append(info.Files, metainfo.FileInfo{
					Length: int64(padding), Path: []string{".pad", strconv.Itoa(padding)},
					ExtendedFileAttrs: metainfo.ExtendedFileAttrs{Attr: "p"},
				})
				data = append(bytes.Clone(data), make([]byte, padding)...)
			}
			for offset := 0; offset < len(data); offset += pieceLength {
				hash := sha1.Sum(data[offset:min(offset+pieceLength, len(data))])
				info.Pieces = append(info.Pieces, hash[:]...)
			}
		}
	}
	data, err := bencode.Marshal(&info)
	requireOK(t, err)
	spec, err := torrent.TorrentSpecFromMetaInfoErr(&metainfo.MetaInfo{InfoBytes: data, PieceLayers: layers})
	requireOK(t, err)
	return spec, files
}

func TestV2OnlyMagnetsKeepFullIdentityAcrossRestart(t *testing.T) {
	config := testConfig(t)
	e := testEngine(t, config)
	for _, value := range []string{"1", "2"} {
		hash := strings.Repeat(value, 64)
		uri := "magnet:?xt=urn:btmh:1220" + hash
		requireOK(t, e.NewMagnet(uri))
		requireOK(t, e.NewMagnet(uri+"&dn=duplicate"))
		snapshot := e.GetTorrents()[hash]
		if snapshot == nil || snapshot.InfoHash != hash || snapshot.Loaded {
			t.Fatalf("v2 magnet lost its full identity: %+v", snapshot)
		}
		requireOK(t, e.StartTorrent(strings.ToUpper(hash)))
		requireOK(t, e.StopTorrent(hash))
	}
	if len(e.GetTorrents()) != 2 {
		t.Fatal("v2 magnets were duplicated or merged")
	}
	requireOK(t, e.Close())
	restored := testEngine(t, config)
	for _, value := range []string{"1", "2"} {
		hash := strings.Repeat(value, 64)
		if restored.GetTorrents()[hash] == nil {
			t.Fatal("v2-only magnet was not restored")
		}
		if err := restored.StartTorrent(hash[:40]); err == nil {
			t.Fatal("truncated v2 identity was accepted")
		}
		requireOK(t, restored.DeleteTorrent(hash))
		requireOK(t, restored.NewMagnet("magnet:?xt=urn:btmh:1220"+hash))
	}
}

func TestV2MetadataSelectionsAndStableHybridIdentities(t *testing.T) {
	for _, hybrid := range []bool{false, true} {
		t.Run(map[bool]string{false: "pure-v2", true: "hybrid-via-v2-magnet"}[hybrid], func(t *testing.T) {
			config := testConfig(t)
			e := testEngine(t, config)
			spec, _ := testV2Spec(t, hybrid)
			hash := spec.InfoHashV2.Value.HexString()
			requireOK(t, e.NewMagnet("magnet:?xt=urn:btmh:1220"+hash))
			requireOK(t, e.NewTorrent(spec))
			e.workers.Wait()
			requireOK(t, e.StartFile(hash, "v2-sample/second.bin"))
			requireOK(t, e.StopTorrent(hash))
			requireOK(t, e.NewTorrent(spec))
			if len(e.GetTorrents()) != 1 || e.GetTorrents()[hash] == nil {
				t.Fatal("metadata changed or duplicated the original v2 identity")
			}
			records, err := loadState(e.cacheDir, e.config.DownloadDirectory)
			requireOK(t, err)
			requireOK(t, validateRecords(records))
			restoredSpec, err := records[0].spec()
			requireOK(t, err)
			if len(restoredSpec.PieceLayers) != len(spec.PieceLayers) || len(restoredSpec.PieceLayers) == 0 {
				t.Fatal("v2 piece layers were not persisted")
			}
			requireOK(t, e.Close())
			restored := testEngine(t, config)
			requireOK(t, restored.StartTorrent(hash))
			snapshot := restored.GetTorrents()[hash]
			if snapshot == nil || !snapshot.Loaded || snapshot.Files[0].Started || !snapshot.Files[1].Started {
				t.Fatalf("v2 metadata or selection did not survive restart: %+v", snapshot)
			}
			requireOK(t, restored.DeleteTorrent(hash))
		})
	}
}

func TestV2LoopbackTransferAndRestart(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		hybrid, magnet, unaligned bool
	}{
		{name: "pure-v2"},
		{name: "hybrid", hybrid: true},
		{name: "pure-v2-magnet", magnet: true},
		{name: "hybrid-v2-magnet", hybrid: true, magnet: true},
		{name: "pure-v2-padded", unaligned: true},
		{name: "hybrid-padded", hybrid: true, unaligned: true},
		{name: "pure-v2-magnet-padded", magnet: true, unaligned: true},
		{name: "hybrid-v2-magnet-padded", hybrid: true, magnet: true, unaligned: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, files := testV2SpecLayout(t, tc.hybrid, tc.unaligned)
			seedHash := specInfoHashes(spec)[0]
			config := testConfig(t)
			config.EnableUpload, config.EnableSeeding, config.AutoStart = true, true, true
			config.DisableEncryption = tc.unaligned
			requireOK(t, os.Mkdir(filepath.Join(config.DownloadDirectory, "v2-sample"), 0750))
			for name, content := range files {
				requireOK(t, os.WriteFile(filepath.Join(config.DownloadDirectory, "v2-sample", name), content, 0600))
			}
			seed := testEngine(t, config)
			requireOK(t, seed.NewTorrent(spec))
			waitFor(t, "v2 seed verification", func() bool { return seed.GetTorrents()[seedHash].Status == "seeding" })

			downloadConfig := testConfig(t)
			downloadConfig.DisableEncryption = config.DisableEncryption
			download := testEngine(t, downloadConfig)
			hash := seedHash
			if tc.magnet {
				hash = spec.InfoHashV2.Value.HexString()
				requireOK(t, download.NewMagnet("magnet:?xt=urn:btmh:1220"+hash))
			} else {
				requireOK(t, download.NewTorrent(spec))
			}
			download.mut.Lock()
			underlying := download.ts[hash].t
			download.mut.Unlock()
			underlying.AddPeers([]torrent.PeerInfo{{Addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: config.IncomingPort}}})
			waitFor(t, "v2 metadata exchange", func() bool { return download.GetTorrents()[hash].Loaded })
			requireOK(t, download.StartFile(hash, "v2-sample/second.bin"))
			waitFor(t, "selected v2 transfer", func() bool { return download.GetTorrents()[hash].Status == "selected-complete" })
			requireOK(t, download.StopTorrent(hash))
			requireOK(t, download.StartFile(hash, "v2-sample/first.bin"))
			waitFor(t, "complete v2 transfer", func() bool { return download.GetTorrents()[hash].Status == "complete" })
			if !underlying.Complete().Bool() {
				t.Fatal("unverified v2 transfer was reported complete")
			}
			for name, content := range files {
				path := filepath.Join(downloadConfig.DownloadDirectory, "v2-sample", name)
				actual, err := os.ReadFile(path)
				requireOK(t, err)
				relative := "v2-sample/" + name
				if !bytes.Equal(actual, content) {
					t.Fatalf("v2 file contents differ: %s", name)
				}
				if !download.FilesReady([]string{relative})[relative] {
					t.Fatalf("verified v2 file is not ready: %s", name)
				}
			}
			requireOK(t, download.Close())
			records, err := loadState(download.cacheDir, download.config.DownloadDirectory)
			requireOK(t, err)
			persisted, err := records[0].spec()
			requireOK(t, err)
			for root, layer := range spec.PieceLayers {
				if persisted.PieceLayers[root] != layer {
					t.Fatal("received v2 piece hashes were not persisted")
				}
			}
			restored := testEngine(t, downloadConfig)
			waitFor(t, "restored v2 completion", func() bool { return restored.GetTorrents()[hash].Status == "complete" })
		})
	}
}

func TestV2UpstreamMetadataInitialization(t *testing.T) {
	spec, files := testV2Spec(t, false)
	config := testConfig(t)
	requireOK(t, os.Mkdir(filepath.Join(config.DownloadDirectory, "v2-sample"), 0750))
	for name, content := range files {
		requireOK(t, os.WriteFile(filepath.Join(config.DownloadDirectory, "v2-sample", name), content, 0600))
	}
	e := testEngine(t, config)
	// Exercise the upstream constructor without the app's paused-first policy.
	source, _, err := e.client.AddTorrentSpec(spec)
	requireOK(t, err)
	waitFor(t, "upstream v2 initialization and verification", func() bool { return source.Complete().Bool() })
}

func TestV2MetadataValidationAndDuplicateAliases(t *testing.T) {
	spec, _ := testV2Spec(t, true)
	var metadata bytes.Buffer
	requireOK(t, (&metainfo.MetaInfo{InfoBytes: spec.InfoBytes, PieceLayers: spec.PieceLayers}).Write(&metadata))
	records := []savedTorrent{
		{InfoHash: spec.InfoHash.HexString(), Magnet: specMagnet(spec), MetaInfo: metadata.Bytes()},
		{InfoHash: spec.InfoHashV2.Value.HexString(), Magnet: specMagnet(spec), MetaInfo: metadata.Bytes()},
	}
	if validateRecords(records) == nil {
		t.Fatal("hybrid v1/v2 aliases restored as separate torrents")
	}
	var info metainfo.Info
	requireOK(t, bencode.Unmarshal(spec.InfoBytes, &info))
	info.FileTree.Dir["first.bin"] = metainfo.FileTree{File: metainfo.FileTreeFile{Length: 1, PiecesRoot: "invalid"}}
	data, err := bencode.Marshal(&info)
	requireOK(t, err)
	if validateInfo(data) == nil {
		t.Fatal("malformed v2 file tree accepted")
	}
}
