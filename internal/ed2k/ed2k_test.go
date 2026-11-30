package ed2k

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
)

func TestParseLinkVariantsAndGB18030(t *testing.T) {
	data := []byte("hello-ed2k-world")
	sum := MD4Sum(data)
	raw := fmt.Sprintf(
		"ed2k://|file|Movie%%20Title.2026.1080p.mkv|%d|%s|h=ABCDEF1234567890ABCDEF1234567890|s=https://cdn.example.com/movie.mkv|/|sources,8.8.8.8:4662,1.1.1.1:4662|/",
		len(data),
		strings.ToUpper(hex.EncodeToString(sum[:])),
	)
	link, err := ParseLink(raw)
	if err != nil {
		t.Fatalf("ParseLink failed: %v", err)
	}
	if link.Kind != KindFile || link.Name != "Movie Title.2026.1080p.mkv" || link.Size != int64(len(data)) {
		t.Fatalf("unexpected link metadata: %+v", link)
	}
	if link.Hash != sum {
		t.Fatalf("hash mismatch: got %x want %x", link.Hash, sum)
	}
	if len(link.WebSeeds) != 1 || link.WebSeeds[0] != "https://cdn.example.com/movie.mkv" {
		t.Fatalf("unexpected webseeds: %+v", link.WebSeeds)
	}
	if len(link.Sources) != 2 || link.Sources[0] != "8.8.8.8:4662" {
		t.Fatalf("unexpected sources: %+v", link.Sources)
	}

	// GB18030 percent-encoded Chinese filename ("测试电影.mkv" in GBK: B2 E2 CA D4 B5 E7 D3 B0)
	gbLink, err := ParseLink("ed2k://|file|%B2%E2%CA%D4%B5%E7%D3%B0.mkv|1024|31d6cfe0d16ae931b73c59d7e0c089c0|/")
	if err != nil {
		t.Fatalf("GB18030 ParseLink failed: %v", err)
	}
	if gbLink.Name != "测试电影.mkv" {
		t.Fatalf("expected GB18030 decoded name 测试电影.mkv, got %q", gbLink.Name)
	}

	// Server & serverlist links
	srvLink, err := ParseLink("ed2k://|server|45.82.80.155|5687|/")
	if err != nil || srvLink.Kind != KindServer || srvLink.ServerAddr != "45.82.80.155:5687" {
		t.Fatalf("unexpected server link: %+v, err=%v", srvLink, err)
	}
	listLink, err := ParseLink("ed2k://|serverlist|http://upd.emule-security.org/server.met|/")
	if err != nil || listLink.Kind != KindServerList || listLink.ServerListURL != "http://upd.emule-security.org/server.met" {
		t.Fatalf("unexpected serverlist link: %+v, err=%v", listLink, err)
	}
}

func TestMultiPartAndExactBoundaryHashing(t *testing.T) {
	// Test exact multiple of PartSize (2 * 9,728,000 bytes -> 2 data parts, 3 wire hashes with trailing EmptyMD4).
	exactSize := 2 * PartSize
	buf := make([]byte, exactSize)
	for i := range buf {
		buf[i] = byte((i * 31) % 251)
	}
	fileHash, dataHashes, wireHashes, err := ComputeHashes(bytes.NewReader(buf), exactSize)
	if err != nil {
		t.Fatalf("ComputeHashes: %v", err)
	}
	if len(dataHashes) != 2 || len(wireHashes) != 3 || wireHashes[2] != EmptyMD4 {
		t.Fatalf("unexpected hash counts: data=%d wire=%d", len(dataHashes), len(wireHashes))
	}
	// Verify both classic wire hashset (3 hashes) and compact data-part hashset (2 hashes) pass verification!
	gotFromWire, err := VerifyHashSet(exactSize, fileHash, wireHashes)
	if err != nil || len(gotFromWire) != 2 {
		t.Fatalf("VerifyHashSet(wire) failed: %v", err)
	}
	gotFromData, err := VerifyHashSet(exactSize, fileHash, dataHashes)
	if err != nil || len(gotFromData) != 2 {
		t.Fatalf("VerifyHashSet(data) failed: %v", err)
	}
	// Corrupting a part hash must fail verification.
	corrupt := append([][16]byte(nil), wireHashes...)
	corrupt[1][0] ^= 0xFF
	if _, err := VerifyHashSet(exactSize, fileHash, corrupt); err == nil {
		t.Fatal("expected VerifyHashSet to reject tampered part hash")
	}
}

func TestParseServerMetAndPackedPacket(t *testing.T) {
	var met bytes.Buffer
	met.WriteByte(0x0E)
	_ = binary.Write(&met, binary.LittleEndian, uint32(1))
	met.Write([]byte{45, 82, 80, 155})
	_ = binary.Write(&met, binary.LittleEndian, uint16(5687))
	_ = binary.Write(&met, binary.LittleEndian, uint32(2))
	WriteTagString(&met, 0x01, "Test eMule Server")
	WriteTagString(&met, 0x0B, "Unit test server")

	servers, err := ParseServerMet(met.Bytes())
	if err != nil || len(servers) != 1 {
		t.Fatalf("ParseServerMet failed: servers=%+v err=%v", servers, err)
	}
	if servers[0].Addr != "45.82.80.155:5687" || servers[0].Name != "Test eMule Server" {
		t.Fatalf("unexpected server entry: %+v", servers[0])
	}

	// ProtoPacked (0xD4) zlib-compressed packet round-trip
	rawPayload := bytes.Repeat([]byte("ed2k-packed-search-results"), 40)
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	_, _ = zw.Write(rawPayload)
	_ = zw.Close()

	var wire bytes.Buffer
	if err := WritePacket(&wire, ProtoPacked, OpSearchResults, zbuf.Bytes()); err != nil {
		t.Fatalf("WritePacket: %v", err)
	}
	proto, opcode, inflated, err := ReadPacket(&wire)
	if err != nil {
		t.Fatalf("ReadPacket: %v", err)
	}
	if proto != ProtoEMule || opcode != OpSearchResults || !bytes.Equal(inflated, rawPayload) {
		t.Fatalf("ProtoPacked round-trip mismatch: proto=0x%x opcode=0x%x len=%d", proto, opcode, len(inflated))
	}
}

func TestServerSearchSourcesAndMultiPartCompressedPeerDownload(t *testing.T) {
	// Create a >1 PartSize file (9.7 MiB) so OP_HASHSETREQUEST + multi-part + OP_COMPRESSEDPART are all exercised!
	fileSize := PartSize + 412345
	original := make([]byte, fileSize)
	_, _ = rand.Read(original[:65536])
	// Make remainder compressible + deterministic
	for i := 65536; i < len(original); i++ {
		original[i] = byte((i / 17) % 97)
	}
	fileHash, partHashes, _, err := ComputeHashes(bytes.NewReader(original), fileSize)
	if err != nil {
		t.Fatalf("ComputeHashes: %v", err)
	}

	// Start in-process eD2K peer listener serving the file with OP_COMPRESSEDPART enabled!
	peerLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen peer: %v", err)
	}
	defer peerLn.Close()
	peerAddr := peerLn.Addr().String()

	shared := &SharedFile{
		Name:       "Back.to.the.Future.1985.1080p.mkv",
		Size:       fileSize,
		Hash:       fileHash,
		PartHashes: partHashes,
		Reader:     bytes.NewReader(original),
		Compress:   true,
	}
	go func() {
		for {
			c, aErr := peerLn.Accept()
			if aErr != nil {
				return
			}
			go ServePeerConn(c, NewUserHash(), 4662, func(h [16]byte) *SharedFile {
				if h == fileHash {
					return shared
				}
				return nil
			}, nil)
		}
	}()

	// Start in-process eD2K server listener indexing the file and returning peerAddr!
	srvLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen server: %v", err)
	}
	defer srvLn.Close()
	entries := []IndexEntry{{
		SearchFile: SearchFile{
			Hash:            fileHash,
			Name:            shared.Name,
			Size:            shared.Size,
			Sources:         12,
			CompleteSources: 9,
		},
		Peers: []string{peerAddr},
	}}
	go func() {
		for {
			c, aErr := srvLn.Accept()
			if aErr != nil {
				return
			}
			go ServeServerConn(c, entries)
		}
	}()

	localDial := func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}
	ctx := context.Background()
	uh := NewUserHash()

	// 1. Test server search over TCP
	results, err := SearchServerTCP(ctx, localDial, srvLn.Addr().String(), uh, "Future")
	if err != nil || len(results) != 1 || results[0].Hash != fileHash || results[0].Sources != 12 {
		t.Fatalf("SearchServerTCP failed: results=%+v err=%v", results, err)
	}

	// 2. Test server source lookup over TCP
	sourcesMap, err := QueryServerSourcesTCP(ctx, localDial, srvLn.Addr().String(), uh, 4662, []SourceQuery{{Hash: fileHash, Size: fileSize}})
	if err != nil || len(sourcesMap[fileHash]) != 1 || sourcesMap[fileHash][0] != peerAddr {
		t.Fatalf("QueryServerSourcesTCP failed: sources=%+v err=%v", sourcesMap, err)
	}

	// 3. Test full multi-part peer download (including OP_HASHSETREQUEST + OP_COMPRESSEDPART + MD4 part verification!)
	var mu sync.Mutex
	var gotHashes [][16]byte
	downloaded := make([]byte, fileSize)
	partState := make([]int, DataPartCount(fileSize)) // 0=pending, 1=claimed, 2=done

	err = DownloadFromPeer(ctx, localDial, peerAddr, uh, 4662, PeerCallbacks{
		FileHash: fileHash,
		FileSize: fileSize,
		NeedHashSet: func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(gotHashes) == 0
		},
		OnHashSet: func(hashes [][16]byte) error {
			verified, vErr := VerifyHashSet(fileSize, fileHash, hashes)
			if vErr != nil {
				return vErr
			}
			mu.Lock()
			gotHashes = verified
			mu.Unlock()
			return nil
		},
		ClaimPart: func(peerBitmap []bool) (int, []BlockRange, bool) {
			mu.Lock()
			defer mu.Unlock()
			for i := range partState {
				if partState[i] == 0 && (peerBitmap == nil || peerBitmap[i]) {
					partState[i] = 1
					start, end := PartRange(fileSize, i)
					var blocks []BlockRange
					for off := start; off < end; off += BlockSize {
						blocks = append(blocks, BlockRange{Start: off, End: min(off+BlockSize, end)})
					}
					return i, blocks, true
				}
			}
			return 0, nil, false
		},
		ReleasePart: func(partIndex int, completed bool) {
			mu.Lock()
			defer mu.Unlock()
			if completed {
				partState[partIndex] = 2
			} else {
				partState[partIndex] = 0
			}
		},
		OnBlockData: func(offset int64, data []byte) error {
			mu.Lock()
			copy(downloaded[offset:offset+int64(len(data))], data)
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("DownloadFromPeer failed: %v", err)
	}
	if !bytes.Equal(downloaded, original) {
		t.Fatal("downloaded payload bytes do not match original")
	}
	for i, expected := range gotHashes {
		ok, err := VerifyPartReader(bytes.NewReader(downloaded), fileSize, i, expected)
		if err != nil || !ok {
			t.Fatalf("VerifyPartReader(%d) failed: ok=%v err=%v", i, ok, err)
		}
	}
}
