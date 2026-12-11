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
	"time"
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
	if s, e := PartRange(exactSize, -1); s != 0 || e != 0 {
		t.Fatalf("PartRange negative index = (%d, %d), want (0, 0)", s, e)
	}
	if s, e := PartRange(0, 0); s != 0 || e != 0 {
		t.Fatalf("PartRange zero size = (%d, %d), want (0, 0)", s, e)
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

	// 4. Multi-token search against dotted release names
	multiRes, err := SearchServerTCP(ctx, localDial, srvLn.Addr().String(), uh, "Back Future 1080p")
	if err != nil || len(multiRes) != 1 || multiRes[0].Hash != fileHash {
		t.Fatalf("multi-token SearchServerTCP failed: results=%+v err=%v", multiRes, err)
	}
}

func TestExtractLinksUnicodeOffsetsWebSeedSlashAndLongUTF8Name(t *testing.T) {
	// '\u0130' ('İ') expands from 2 bytes to 3 bytes under strings.ToLower; ExtractLinks must not skew or panic!
	prefix := strings.Repeat("İstanbul ", 80)
	longTitle := strings.Repeat("繁花似锦测试长文件名", 12) + ".mkv"
	sum := MD4Sum([]byte("sample"))
	linkStr := fmt.Sprintf(
		"ED2K://|file|%s|6|%s|s=https://cdn.example.com/dl/?a=1&amp;b=2/|/",
		longTitle,
		hex.EncodeToString(sum[:]),
	)
	page := `<html><body>` + prefix + `<a href="` + linkStr + `">Download</a>` + prefix + `</body></html>`
	links := ExtractLinks(strings.NewReader(page), 10)
	if len(links) != 1 {
		t.Fatalf("expected 1 extracted link, got %d", len(links))
	}
	got := links[0]
	if len(got.Name) > 240 || !strings.HasSuffix(got.Name, ".mkv") {
		t.Fatalf("expected UTF-8 truncated <=240B .mkv name, got len=%d %q", len(got.Name), got.Name)
	}
	if len(got.WebSeeds) != 1 || got.WebSeeds[0] != "https://cdn.example.com/dl/?a=1&b=2/" {
		t.Fatalf("expected unescaped webseed preserving trailing slash, got %+v", got.WebSeeds)
	}
}

func TestRejectOutOfBoundsAndDuplicatePartBlocksAnd64BitCompressed(t *testing.T) {
	var fileHash [16]byte
	_, _ = rand.Read(fileHash[:])

	// 1. Out-of-bounds OP_SENDINGPART must be rejected BEFORE calling onBlockData!
	c1, s1 := net.Pipe()
	defer c1.Close()
	defer s1.Close()
	go func() {
		defer s1.Close()
		_, _, _, _ = ReadPacket(s1) // OP_REQUESTPARTS
		var pkt bytes.Buffer
		pkt.Write(fileHash[:])
		_ = binary.Write(&pkt, binary.LittleEndian, uint32(0)) // Peer asked for [184320, 368640), malicious peer sends [0, 16)!
		_ = binary.Write(&pkt, binary.LittleEndian, uint32(16))
		pkt.Write(bytes.Repeat([]byte{0xAA}, 16))
		_ = WritePacket(s1, ProtoEDonkey, OpSendingPart, pkt.Bytes())
	}()
	wroteAny := false
	err := downloadPartBlocks(context.Background(), c1, fileHash, []BlockRange{{Start: BlockSize, End: 2 * BlockSize}}, func(off int64, data []byte) error {
		wroteAny = true
		return nil
	})
	if err == nil || wroteAny {
		t.Fatalf("expected out-of-bounds OP_SENDINGPART rejection without writing, err=%v wrote=%v", err, wroteAny)
	}

	// 2. Duplicate sub-range [0, 16) sent twice must be rejected on the 2nd packet!
	c2, s2 := net.Pipe()
	defer c2.Close()
	defer s2.Close()
	go func() {
		defer s2.Close()
		_, _, _, _ = ReadPacket(s2)
		var pkt bytes.Buffer
		pkt.Write(fileHash[:])
		_ = binary.Write(&pkt, binary.LittleEndian, uint32(0))
		_ = binary.Write(&pkt, binary.LittleEndian, uint32(16))
		pkt.Write(bytes.Repeat([]byte{0xBB}, 16))
		_ = WritePacket(s2, ProtoEDonkey, OpSendingPart, pkt.Bytes())
		_ = WritePacket(s2, ProtoEDonkey, OpSendingPart, pkt.Bytes())
	}()
	writes := 0
	err = downloadPartBlocks(context.Background(), c2, fileHash, []BlockRange{{Start: 0, End: 32}}, func(off int64, data []byte) error {
		writes++
		return nil
	})
	if err == nil || writes != 1 {
		t.Fatalf("expected duplicate OP_SENDINGPART rejection after 1 write, err=%v writes=%d", err, writes)
	}

	// 3. >4 GiB 64-bit wire-opcode compliance (official eMule opcodes.h):
	//    OP_COMPRESSEDPART_I64 = 0xA1, OP_SENDINGPART_I64 = 0xA2, OP_REQUESTPARTS_I64 = 0xA3.
	if OpCompressedPart64 != 0xA1 || OpSendingPartI64 != 0xA2 || OpRequestPartsI64 != 0xA3 {
		t.Fatalf("large-file opcodes diverged from eMule opcodes.h: comp64=0x%02X send64=0x%02X req64=0x%02X",
			OpCompressedPart64, OpSendingPartI64, OpRequestPartsI64)
	}
	const highOffset int64 = (5 << 30) + 12345 // > 5 GiB
	expectedPayload := bytes.Repeat([]byte("64bit-ed2k-compressed-block-"), 1000)
	virtualSize := highOffset + int64(len(expectedPayload))
	sf := &SharedFile{
		Name:     "Large.4K.Remux.mkv",
		Size:     virtualSize,
		Hash:     fileHash,
		Compress: true,
		Reader: readerAtFunc(func(p []byte, off int64) (int, error) {
			if off != highOffset || len(p) != len(expectedPayload) {
				return 0, fmt.Errorf("unexpected ReadAt off=%d len=%d", off, len(p))
			}
			copy(p, expectedPayload)
			return len(expectedPayload), nil
		}),
	}
	c3, s3 := net.Pipe()
	defer c3.Close()
	defer s3.Close()
	go ServePeerConn(s3, NewUserHash(), 4662, func(h [16]byte) *SharedFile {
		if h == fileHash {
			return sf
		}
		return nil
	}, nil)

	var gotHigh []byte
	var gotOff int64
	if err := downloadPartBlocks(context.Background(), c3, fileHash, []BlockRange{{Start: highOffset, End: virtualSize}}, func(off int64, data []byte) error {
		gotOff = off
		gotHigh = append([]byte(nil), data...)
		return nil
	}); err != nil {
		t.Fatalf("64-bit OP_COMPRESSEDPART_I64 download failed: %v", err)
	}
	if gotOff != highOffset || !bytes.Equal(gotHigh, expectedPayload) {
		t.Fatalf("64-bit payload mismatch: off=%d len=%d", gotOff, len(gotHigh))
	}

	// 3b. Raw wire verification: client MUST send literal 0xA3 (OP_REQUESTPARTS_I64) and accept literal 0xA2 (OP_SENDINGPART_I64).
	c3b, s3b := net.Pipe()
	defer c3b.Close()
	defer s3b.Close()
	wireErrCh := make(chan error, 1)
	rawChunk := []byte("raw-emule-i64-block-crossing-4gib")
	crossStart := int64((1 << 32) - 8)
	crossEnd := crossStart + int64(len(rawChunk))
	go func() {
		defer s3b.Close()
		proto, op, payload, rErr := ReadPacket(s3b)
		if rErr != nil {
			wireErrCh <- rErr
			return
		}
		if proto != ProtoEMule || op != 0xA3 || len(payload) != 64 {
			wireErrCh <- fmt.Errorf("expected OP_REQUESTPARTS_I64 (proto=0xC5 op=0xA3 len=64), got proto=0x%02X op=0x%02X len=%d", proto, op, len(payload))
			return
		}
		var resp bytes.Buffer
		resp.Write(fileHash[:])
		_ = binary.Write(&resp, binary.LittleEndian, uint64(crossStart))
		_ = binary.Write(&resp, binary.LittleEndian, uint64(crossEnd))
		resp.Write(rawChunk)
		wireErrCh <- WritePacket(s3b, ProtoEMule, 0xA2, resp.Bytes())
	}()
	var gotCross []byte
	if err := downloadPartBlocks(context.Background(), c3b, fileHash, []BlockRange{{Start: crossStart, End: crossEnd}}, func(off int64, data []byte) error {
		if off != crossStart {
			return fmt.Errorf("unexpected cross-4GiB offset %d", off)
		}
		gotCross = append(gotCross, data...)
		return nil
	}); err != nil {
		t.Fatalf("raw 0xA3/0xA2 cross-4GiB transfer failed: %v", err)
	}
	if wErr := <-wireErrCh; wErr != nil {
		t.Fatalf("wire peer check failed: %v", wErr)
	}
	if !bytes.Equal(gotCross, rawChunk) {
		t.Fatalf("raw 0xA2 payload mismatch: got %q want %q", gotCross, rawChunk)
	}

	// 4. Context cancellation aborts stalled SearchServerTCP promptly!
	stallLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer stallLn.Close()
	go func() {
		conn, aErr := stallLn.Accept()
		if aErr == nil {
			defer conn.Close()
			time.Sleep(5 * time.Second)
		}
	}()
	cancelCtx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	_, err = SearchServerTCP(cancelCtx, func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}, stallLn.Addr().String(), NewUserHash(), "ubuntu")
	if err == nil || time.Since(t0) > 1500*time.Millisecond {
		t.Fatalf("expected fast ctx cancellation, elapsed=%v err=%v", time.Since(t0), err)
	}
}

type readerAtFunc func(p []byte, off int64) (int, error)

func (f readerAtFunc) ReadAt(p []byte, off int64) (int, error) { return f(p, off) }

func TestExtractAllLinksSpacesSourcesAndMixedKinds(t *testing.T) {
	raw := "ed2k://|file|Back to the Past E01.mkv|1024|0123456789ABCDEF0123456789ABCDEF|/|sources,54.37.74.32:4662| ed2k://|file|Back to the Past E02.rmvb|2048|FEDCBA9876543210FEDCBA9876543210|/trailing ed2k://|server|54.37.74.32|4661|/"
	files := ExtractLinks(strings.NewReader(raw), 10)
	if len(files) != 2 {
		t.Fatalf("expected 2 file links, got %d", len(files))
	}
	if files[0].Name != "Back to the Past E01.mkv" || len(files[0].Sources) != 1 || files[0].Sources[0] != "54.37.74.32:4662" {
		t.Fatalf("unexpected first file link: %+v", files[0])
	}
	if files[1].Name != "Back to the Past E02.rmvb" || files[1].Size != 2048 {
		t.Fatalf("unexpected second file link: %+v", files[1])
	}
	all := ExtractAllLinks(strings.NewReader(raw), 10, false)
	if len(all) != 3 || all[2].Kind != KindServer || all[2].ServerAddr != "54.37.74.32:4661" {
		t.Fatalf("expected 3 links including server, got %+v", all)
	}
}

func TestSourceExchangeV1V2AndHighIDFiltering(t *testing.T) {
	var fileHash [16]byte
	_, _ = rand.Read(fileHash[:])

	// 1. SX1 v4 (28-byte entries: 4B IP + 2B Port + 6B Srv + 16B UserHash) must parse every entry without skew.
	var sx1v4 bytes.Buffer
	sx1v4.Write(fileHash[:])
	_ = binary.Write(&sx1v4, binary.LittleEndian, uint16(2))
	// Entry 1: valid HighID 8.8.4.4:4662 + 6B srv + 16B hash
	sx1v4.Write([]byte{8, 8, 4, 4})
	_ = binary.Write(&sx1v4, binary.LittleEndian, uint16(4662))
	sx1v4.Write(make([]byte, 22))
	// Entry 2: multicast 224.0.0.1:4662 (must be filtered by HighIDToPeerAddr!)
	sx1v4.Write([]byte{224, 0, 0, 1})
	_ = binary.Write(&sx1v4, binary.LittleEndian, uint16(4662))
	sx1v4.Write(make([]byte, 22))

	gotHash, peers := parseSourceExchangePayload(sx1v4.Bytes(), false)
	if gotHash != fileHash || len(peers) != 1 || peers[0] != "8.8.4.4:4662" {
		t.Fatalf("SX1 v4 parse mismatch: hash=%x peers=%+v", gotHash, peers)
	}

	// 2. SX2 v2 (19-byte header: 1B version + 16B hash + 2B count, 29-byte entries with crypt byte).
	var sx2 bytes.Buffer
	sx2.WriteByte(2) // SX2 version 2
	sx2.Write(fileHash[:])
	_ = binary.Write(&sx2, binary.LittleEndian, uint16(2))
	for _, ip := range [][4]byte{{1, 1, 1, 1}, {9, 9, 9, 9}} {
		sx2.Write(ip[:])
		_ = binary.Write(&sx2, binary.LittleEndian, uint16(5662))
		sx2.Write(make([]byte, 23)) // 6B srv + 16B hash + 1B crypt
	}
	gotHash2, peers2 := parseSourceExchangePayload(sx2.Bytes(), true)
	if gotHash2 != fileHash || len(peers2) != 2 || peers2[0] != "1.1.1.1:5662" || peers2[1] != "9.9.9.9:5662" {
		t.Fatalf("SX2 v2 parse mismatch: hash=%x peers=%+v", gotHash2, peers2)
	}

	// 3. ServePeerConn must answer OP_REQUESTSOURCES2 (0x83, 19-byte payload with 3-byte version/options prefix).
	c, s := net.Pipe()
	defer c.Close()
	defer s.Close()
	shared := &SharedFile{
		Name:    "Matrix.mkv",
		Size:    1024,
		Hash:    fileHash,
		Sources: []string{"45.82.80.155:4662", "198.51.100.0:4662"},
		Reader:  bytes.NewReader(make([]byte, 1024)),
	}
	go ServePeerConn(s, NewUserHash(), 4662, func(h [16]byte) *SharedFile {
		if h == fileHash {
			return shared
		}
		return nil
	}, nil)

	var req2 bytes.Buffer
	req2.WriteByte(2)                                     // SX2 version
	_ = binary.Write(&req2, binary.LittleEndian, uint16(0)) // SX2 options
	req2.Write(fileHash[:])
	if err := WritePacket(c, ProtoEMule, OpRequestSources2, req2.Bytes()); err != nil {
		t.Fatalf("WritePacket OpRequestSources2: %v", err)
	}
	proto, opcode, ansPayload, err := ReadPacket(c)
	if err != nil || proto != ProtoEMule || opcode != OpAnswerSources2 {
		t.Fatalf("expected OpAnswerSources2 reply to OpRequestSources2, got proto=0x%x op=0x%x err=%v", proto, opcode, err)
	}
	ansHash, ansPeers := parseSourceExchangePayload(ansPayload, true)
	if ansHash != fileHash || len(ansPeers) != 1 || ansPeers[0] != "45.82.80.155:4662" {
		t.Fatalf("unexpected OpRequestSources2 answer: hash=%x peers=%+v", ansHash, ansPeers)
	}
	req2.Bytes()[0] = 4
	if err := WritePacket(c, ProtoEMule, OpRequestSources2, req2.Bytes()); err != nil {
		t.Fatal(err)
	}
	_, op, body, err := ReadPacket(c)
	if err != nil || op != OpAnswerSources2 || len(body) != 19+2*29 || body[0] != 4 ||
		!bytes.Equal(body[48:52], []byte{0, 100, 51, 198}) {
		t.Fatalf("unexpected v4 hybrid ID reply: %x (%v)", body, err)
	}
	_, rich := parseSourceExchangeSources(body, true)
	if len(rich) != 2 || !rich[1].IsHighID() || rich[1].HasUserHash || rich[1].Addr != "198.51.100.0:4662" {
		t.Fatalf("unusable shared v4 source: %+v", rich)
	}
}

func TestDeepSearchExprAndPeerSpamProtection(t *testing.T) {
	// 1. Deeply nested 0x00 boolean search expression must not stack-overflow.
	deep := bytes.Repeat([]byte{0x00, 0x00}, 50000)
	if eval := parseSearchExpr(bytes.NewReader(deep)); eval != nil {
		t.Fatal("expected overly deep boolean search expression to return nil safely")
	}

	// 2. Peer flooding unrelated packets during downloadPartBlocks must abort fast without hanging.
	var fileHash [16]byte
	_, _ = rand.Read(fileHash[:])
	c, s := net.Pipe()
	defer c.Close()
	defer s.Close()
	go func() {
		defer s.Close()
		_, _, _, _ = ReadPacket(s) // OP_REQUESTPARTS
		for range 80 {
			if err := WritePacket(s, ProtoEDonkey, OpMessage, []byte("keepalive-spam")); err != nil {
				return
			}
		}
	}()
	err := downloadPartBlocks(context.Background(), c, fileHash, []BlockRange{{Start: 0, End: 1024}}, func(off int64, data []byte) error {
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "excessive") {
		t.Fatalf("expected fast abort on non-data packet spam, got %v", err)
	}
}

func FuzzED2KProtocolParsers(f *testing.F) {
	f.Add([]byte("ed2k://|file|Test.mkv|1024|31d6cfe0d16ae931b73c59d7e0c089c0|/"))
	f.Add([]byte{0x0E, 1, 0, 0, 0, 8, 8, 8, 8, 0x35, 0x12, 0, 0, 0, 0})
	f.Add([]byte{ProtoEDonkey, 5, 0, 0, 0, OpIDChange, 1, 2, 3, 4})
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = ParseLink(string(data))
		_ = ExtractAllLinks(bytes.NewReader(data), 8, false)
		_, _ = ParseServerMet(data)
		_, _, _, _ = ReadPacket(bytes.NewReader(data))
		_, _ = ReadTags(bytes.NewReader(data), 16)
		_, _ = parseSearchResultsPayload(data)
		_, _ = parseFoundSourcesPayload(data, true)
		_, _ = parseSourceExchangePayload(data, false)
		_, _ = parseSourceExchangePayload(data, true)
		_ = parseSearchExpr(bytes.NewReader(data))
	})
}

func TestFileNameOnlySeedAckDelimitedLinksAndTagStringClamp(t *testing.T) {
	// 1. Minimal seed peer that answers OP_REQFILENAMEANSWER without OP_FILESTATUS
	// must complete DownloadFromPeer promptly without hitting the 15s read deadline,
	// and asynchronous OP_ANSWERSOURCES arriving during block transfer must be forwarded.
	payload := bytes.Repeat([]byte("minimal-ed2k-seed-"), 64)
	fileHash := MD4Sum(payload)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	go func() {
		conn, aErr := ln.Accept()
		if aErr != nil {
			return
		}
		defer conn.Close()
		for {
			proto, opcode, pkt, rErr := ReadPacket(conn)
			if rErr != nil {
				return
			}
			switch {
			case proto == ProtoEDonkey && opcode == OpHello:
				_ = WritePacket(conn, ProtoEDonkey, OpHelloAnswer, buildHelloPayload(NewUserHash(), 0, 4662, 0, false))
			case proto == ProtoEDonkey && opcode == OpRequestFileName:
				var ans bytes.Buffer
				ans.Write(fileHash[:])
				name := "MinimalSeed.mkv"
				_ = binary.Write(&ans, binary.LittleEndian, uint16(len(name)))
				ans.WriteString(name)
				_ = WritePacket(conn, ProtoEDonkey, OpReqFileNameAns, ans.Bytes())
			case proto == ProtoEDonkey && opcode == OpSetReqFileID:
				// Intentionally omit OP_FILESTATUS to simulate minimal complete seed!
			case proto == ProtoEDonkey && opcode == OpStartUploadReq:
				_ = WritePacket(conn, ProtoEDonkey, OpAcceptUploadReq, nil)
			case proto == ProtoEDonkey && opcode == OpRequestParts && len(pkt) >= 40:
				// Send delayed SX1 answer mid-transfer before sending the requested block!
				var sx bytes.Buffer
				sx.Write(fileHash[:])
				_ = binary.Write(&sx, binary.LittleEndian, uint16(1))
				sx.Write([]byte{9, 9, 9, 9})
				_ = binary.Write(&sx, binary.LittleEndian, uint16(4662))
				sx.Write(make([]byte, 6))
				_ = WritePacket(conn, ProtoEMule, OpAnswerSources, sx.Bytes())

				s := binary.LittleEndian.Uint32(pkt[16:20])
				e := binary.LittleEndian.Uint32(pkt[28:32])
				var dp bytes.Buffer
				dp.Write(fileHash[:])
				_ = binary.Write(&dp, binary.LittleEndian, s)
				_ = binary.Write(&dp, binary.LittleEndian, e)
				dp.Write(payload[s:e])
				_ = WritePacket(conn, ProtoEDonkey, OpSendingPart, dp.Bytes())
			case proto == ProtoEDonkey && opcode == OpCancelTransfer:
				return
			}
		}
	}()

	got := make([]byte, len(payload))
	claimed := false
	var lateSources []string
	t0 := time.Now()
	err = DownloadFromPeer(context.Background(), func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}, ln.Addr().String(), NewUserHash(), 4662, PeerCallbacks{
		FileHash: fileHash,
		FileSize: int64(len(payload)),
		OnSources: func(addrs []string) {
			lateSources = append(lateSources, addrs...)
		},
		ClaimPart: func(peerBitmap []bool) (int, []BlockRange, bool) {
			if claimed {
				return 0, nil, false
			}
			claimed = true
			return 0, []BlockRange{{Start: 0, End: int64(len(payload))}}, true
		},
		ReleasePart: func(partIndex int, completed bool) {},
		OnBlockData: func(offset int64, data []byte) error {
			copy(got[offset:], data)
			return nil
		},
	})
	if err != nil || !bytes.Equal(got, payload) || time.Since(t0) > 3*time.Second {
		t.Fatalf("minimal seed download failed or stalled: elapsed=%v err=%v", time.Since(t0), err)
	}
	if len(lateSources) != 1 || lateSources[0] != "9.9.9.9:4662" {
		t.Fatalf("expected late SX sources during block transfer, got %+v", lateSources)
	}

	// 2. Comma/semicolon delimited ed2k:// links without whitespace must both be extracted.
	csv := "ed2k://|file|Ep1.mkv|1024|0123456789ABCDEF0123456789ABCDEF|/,ed2k://|file|Ep2.mkv|2048|FEDCBA9876543210FEDCBA9876543210|/"
	extracted := ExtractLinks(strings.NewReader(csv), 10)
	if len(extracted) != 2 || extracted[0].Name != "Ep1.mkv" || extracted[1].Name != "Ep2.mkv" {
		t.Fatalf("expected 2 extracted links from comma-separated list, got %+v", extracted)
	}

	// 3. WriteTagString clamps strings > 8192B so ReadTags can always decode them without uint16 wraparound.
	var tagBuf bytes.Buffer
	WriteTagString(&tagBuf, FTFileName, strings.Repeat("中", 4000)) // 12,000 UTF-8 bytes
	tags, err := ReadTags(bytes.NewReader(tagBuf.Bytes()), 1)
	if err != nil || len(tags) != 1 || len(tags[0].Str) > 8192 || len(tags[0].Str) == 0 {
		t.Fatalf("WriteTagString/ReadTags clamp failed: err=%v tags=%+v", err, tags)
	}
}

func TestQueryServerSourcesUDPPackedAndChunked(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}
	defer pc.Close()

	const queryCount = 40 // > 32 maxQueriesPerPacket, so must split across 2 UDP datagrams
	queries := make([]SourceQuery, queryCount)
	for i := range queries {
		queries[i].Hash = MD4Sum(fmt.Appendf(nil, "ed2k-udp-query-%d", i))
		queries[i].Size = int64(1024 * (i + 1))
	}

	var datagramSizes []int
	var sizeMu sync.Mutex
	go func() {
		buf := make([]byte, 4096)
		for range 2 {
			n, addr, rErr := pc.ReadFrom(buf)
			if rErr != nil {
				return
			}
			sizeMu.Lock()
			datagramSizes = append(datagramSizes, n)
			sizeMu.Unlock()
			if n < 22 || buf[0] != ProtoEDonkey || buf[1] != OpGlobGetSources2 {
				continue
			}
			// Reply with a ProtoPacked (0xD4) zlib-compressed OpGlobFoundSources packet containing
			// TWO file entries separated by [0xE3, 0x9B] per official eMule UDPSocket.cpp!
			var rawBody bytes.Buffer
			rawBody.Write(buf[2:18]) // 1st queried hash in this batch
			rawBody.WriteByte(1)     // 1 High-ID peer
			rawBody.Write([]byte{8, 8, 8, byte(len(datagramSizes))})
			_ = binary.Write(&rawBody, binary.LittleEndian, uint16(4662))
			if n >= 2+20+16 {
				// Official eMule server prepends [ProtoEDonkey, OpGlobFoundSources] before each extra file!
				rawBody.WriteByte(ProtoEDonkey)
				rawBody.WriteByte(OpGlobFoundSources)
				rawBody.Write(buf[2+20 : 2+20+16]) // 2nd queried hash in this batch (16B hash + 4B size)
				rawBody.WriteByte(1)
				rawBody.Write([]byte{1, 1, 1, byte(len(datagramSizes))})
				_ = binary.Write(&rawBody, binary.LittleEndian, uint16(4663))
			}

			var zbuf bytes.Buffer
			zw := zlib.NewWriter(&zbuf)
			_, _ = zw.Write(rawBody.Bytes())
			_ = zw.Close()

			var resp bytes.Buffer
			resp.WriteByte(ProtoPacked)
			resp.WriteByte(OpGlobFoundSources)
			resp.Write(zbuf.Bytes())
			_, _ = pc.WriteTo(resp.Bytes(), addr)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	udpPort := pc.LocalAddr().(*net.UDPAddr).Port
	serverTCPAddr := fmt.Sprintf("127.0.0.1:%d", udpPort-4)
	found, err := QueryServerSourcesUDP(ctx, func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}, serverTCPAddr, queries)
	if err != nil {
		t.Fatalf("QueryServerSourcesUDP failed: %v", err)
	}
	sizeMu.Lock()
	sizes := append([]int(nil), datagramSizes...)
	sizeMu.Unlock()
	if len(sizes) != 2 || sizes[0] > 1200 || sizes[1] > 1200 {
		t.Fatalf("expected 2 MTU-safe UDP datagrams (<1200B), got %v", sizes)
	}
	if got1 := found[queries[0].Hash]; len(got1) != 1 || got1[0] != "8.8.8.1:4662" {
		t.Fatalf("expected ProtoPacked peer for batch 1 hash 0, got %v", got1)
	}
	if got1b := found[queries[1].Hash]; len(got1b) != 1 || got1b[0] != "1.1.1.1:4663" {
		t.Fatalf("expected multi-file 0xE3 0x9B separated peer for batch 1 hash 1, got %v", got1b)
	}
	if got2 := found[queries[32].Hash]; len(got2) != 1 || got2[0] != "8.8.8.2:4662" {
		t.Fatalf("expected ProtoPacked peer for batch 2 hash 0, got %v", got2)
	}
	if got2b := found[queries[33].Hash]; len(got2b) != 1 || got2b[0] != "1.1.1.2:4663" {
		t.Fatalf("expected multi-file 0xE3 0x9B separated peer for batch 2 hash 1, got %v", got2b)
	}
}

func TestSingleQueryBannerFloodPackedPeerRequestsAndDelayedBitmap(t *testing.T) {
	var fileHash [16]byte
	_, _ = rand.Read(fileHash[:])

	// 1. Single-file QueryServerSourcesTCP must read past >4 post-login MOTD/status/ident packets!
	srvLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer srvLn.Close()
	go func() {
		conn, aErr := srvLn.Accept()
		if aErr != nil {
			return
		}
		defer conn.Close()
		_, _, _, _ = ReadPacket(conn) // OpLoginRequest
		var idPkt [8]byte
		binary.LittleEndian.PutUint32(idPkt[0:4], 0x10203040)
		binary.LittleEndian.PutUint32(idPkt[4:8], SrvCapLargeFiles)
		_ = WritePacket(conn, ProtoEDonkey, OpIDChange, idPkt[:])

		_, opcode, _, rErr := ReadPacket(conn)
		if rErr != nil || opcode != OpGetSources {
			return
		}
		// Send 6 post-login banner/status packets BEFORE OpFoundSources!
		for i := range 6 {
			msg := fmt.Sprintf("Welcome banner line %d", i)
			var m bytes.Buffer
			_ = binary.Write(&m, binary.LittleEndian, uint16(len(msg)))
			m.WriteString(msg)
			_ = WritePacket(conn, ProtoEDonkey, OpServerMessage, m.Bytes())
		}
		var fs bytes.Buffer
		fs.Write(fileHash[:])
		fs.WriteByte(1)
		fs.Write([]byte{9, 9, 9, 8})
		_ = binary.Write(&fs, binary.LittleEndian, uint16(4662))
		_ = WritePacket(conn, ProtoEDonkey, OpFoundSources, fs.Bytes())
	}()

	localDial := func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}
	gotSrc, err := QueryServerSourcesTCP(context.Background(), localDial, srvLn.Addr().String(), NewUserHash(), 4662, []SourceQuery{{Hash: fileHash, Size: 4096}})
	if err != nil || len(gotSrc[fileHash]) != 1 || gotSrc[fileHash][0] != "9.9.9.8:4662" {
		t.Fatalf("single-file QueryServerSourcesTCP after server banner flood failed: got=%+v err=%v", gotSrc, err)
	}

	// 2. ServePeerConn must accept ProtoPacked (0xD4) zlib-framed peer requests (OpSetReqFileID, OpRequestParts).
	raw := bytes.Repeat([]byte("packed-inbound-req-"), 16)
	rawHash := MD4Sum(raw)
	c, s := net.Pipe()
	defer c.Close()
	defer s.Close()
	go ServePeerConn(s, NewUserHash(), 4662, func(h [16]byte) *SharedFile {
		if h == rawHash {
			return &SharedFile{Name: "PackedReq.bin", Size: int64(len(raw)), Hash: rawHash, Reader: bytes.NewReader(raw)}
		}
		return nil
	}, nil)

	writePacked := func(opcode byte, body []byte) {
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		_, _ = zw.Write(body)
		_ = zw.Close()
		if wErr := WritePacket(c, ProtoPacked, opcode, z.Bytes()); wErr != nil {
			t.Fatalf("WritePacket packed 0x%x: %v", opcode, wErr)
		}
	}
	writePacked(OpSetReqFileID, rawHash[:])
	_, op, _, err := ReadPacket(c)
	if err != nil || op != OpFileStatus {
		t.Fatalf("expected OpFileStatus for packed OpSetReqFileID, got op=0x%x err=%v", op, err)
	}
	var reqParts bytes.Buffer
	reqParts.Write(rawHash[:])
	for i := range 3 {
		var st uint32
		if i == 0 {
			st = 0
		}
		_ = binary.Write(&reqParts, binary.LittleEndian, st)
	}
	for i := range 3 {
		var en uint32
		if i == 0 {
			en = uint32(len(raw))
		}
		_ = binary.Write(&reqParts, binary.LittleEndian, en)
	}
	writePacked(OpRequestParts, reqParts.Bytes())
	_, op, partPkt, err := ReadPacket(c)
	if err != nil || op != OpSendingPart || len(partPkt) != 24+len(raw) || !bytes.Equal(partPkt[24:], raw) {
		t.Fatalf("expected OpSendingPart for packed OpRequestParts, got op=0x%x len=%d err=%v", op, len(partPkt), err)
	}

	// 3. Delayed OP_FILESTATUS (>300ms after OP_REQFILENAMEANS) on a multi-part partial peer must NOT be mistaken for a complete seed!
	twoPartSize := int64(PartSize + 1024)
	part1Data := bytes.Repeat([]byte{0x5A}, 1024)
	var p0Hash, p1Hash [16]byte
	p1Hash = MD4Sum(part1Data)
	var rootInput [32]byte
	copy(rootInput[0:16], p0Hash[:])
	copy(rootInput[16:32], p1Hash[:])
	multiHash := MD4Sum(rootInput[:])

	peerLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer peerLn.Close()
	go func() {
		conn, aErr := peerLn.Accept()
		if aErr != nil {
			return
		}
		defer conn.Close()
		for {
			_, opcode, pkt, rErr := ReadPacket(conn)
			if rErr != nil {
				return
			}
			switch opcode {
			case OpHello:
				_ = WritePacket(conn, ProtoEDonkey, OpHelloAnswer, buildHelloPayload(NewUserHash(), 0, 4662, 0, false))
			case OpRequestFileName:
				var ans bytes.Buffer
				ans.Write(multiHash[:])
				name := "PartialMulti.mkv"
				_ = binary.Write(&ans, binary.LittleEndian, uint16(len(name)))
				ans.WriteString(name)
				_ = WritePacket(conn, ProtoEDonkey, OpReqFileNameAns, ans.Bytes())
			case OpSetReqFileID:
				// Simulate 350ms transcontinental RTT before OP_FILESTATUS arrives (only part 1 available: bit 1 = 0x02)!
				go func() {
					time.Sleep(350 * time.Millisecond)
					var st bytes.Buffer
					st.Write(multiHash[:])
					_ = binary.Write(&st, binary.LittleEndian, uint16(2))
					st.WriteByte(0x02) // part 0 = false, part 1 = true
					_ = WritePacket(conn, ProtoEDonkey, OpFileStatus, st.Bytes())
				}()
			case OpHashSetRequest:
				var hs bytes.Buffer
				hs.Write(multiHash[:])
				_ = binary.Write(&hs, binary.LittleEndian, uint16(2))
				hs.Write(p0Hash[:])
				hs.Write(p1Hash[:])
				_ = WritePacket(conn, ProtoEDonkey, OpHashSetAnswer, hs.Bytes())
			case OpStartUploadReq:
				_ = WritePacket(conn, ProtoEDonkey, OpAcceptUploadReq, nil)
			case OpRequestParts:
				s := binary.LittleEndian.Uint32(pkt[16:20])
				e := binary.LittleEndian.Uint32(pkt[28:32])
				var dp bytes.Buffer
				dp.Write(multiHash[:])
				_ = binary.Write(&dp, binary.LittleEndian, s)
				_ = binary.Write(&dp, binary.LittleEndian, e)
				dp.Write(part1Data)
				_ = WritePacket(conn, ProtoEDonkey, OpSendingPart, dp.Bytes())
			case OpCancelTransfer:
				return
			}
		}
	}()

	var observedBitmap []bool
	donePart1 := false
	err = DownloadFromPeer(context.Background(), localDial, peerLn.Addr().String(), NewUserHash(), 4662, PeerCallbacks{
		FileHash:    multiHash,
		FileSize:    twoPartSize,
		NeedHashSet: func() bool { return false },
		ClaimPart: func(peerBitmap []bool) (int, []BlockRange, bool) {
			if donePart1 {
				return 0, nil, false
			}
			observedBitmap = append([]bool(nil), peerBitmap...)
			donePart1 = true
			return 1, []BlockRange{{Start: PartSize, End: twoPartSize}}, true
		},
		ReleasePart: func(partIndex int, completed bool) {},
		OnBlockData: func(offset int64, data []byte) error { return nil },
	})
	if err != nil {
		t.Fatalf("delayed OP_FILESTATUS DownloadFromPeer failed: %v", err)
	}
	if len(observedBitmap) != 2 || observedBitmap[0] || !observedBitmap[1] {
		t.Fatalf("expected partial peer bitmap [false, true] after 350ms RTT, got %+v", observedBitmap)
	}
}

func TestLinkTraversalServerMetPrivateIPRejectAndNilReaderGuard(t *testing.T) {
	// 1. Space-padded dot traversal names must not survive decodeED2KName.
	for _, raw := range []string{
		"ed2k://|file|%20..%20|1024|0123456789ABCDEF0123456789ABCDEF|/",
		"ed2k://|file| . |1024|0123456789ABCDEF0123456789ABCDEF|/",
	} {
		if _, err := ParseLink(raw); err == nil {
			t.Fatalf("expected dot-traversal link %q to be rejected", raw)
		}
	}

	// 2. ParseServerMet must drop RFC1918 private IPs and 255.255.255.255 broadcast.
	var met bytes.Buffer
	met.WriteByte(0x0E)
	_ = binary.Write(&met, binary.LittleEndian, uint32(4))
	for _, ip := range [][4]byte{{10, 0, 0, 1}, {192, 168, 1, 1}, {255, 255, 255, 255}, {203, 0, 113, 10}} {
		met.Write(ip[:])
		_ = binary.Write(&met, binary.LittleEndian, uint16(4661))
		_ = binary.Write(&met, binary.LittleEndian, uint32(0))
	}
	servers, err := ParseServerMet(met.Bytes())
	if err != nil || len(servers) != 1 || servers[0].Addr != "203.0.113.10:4661" {
		t.Fatalf("expected only public server to survive ParseServerMet, got %+v err=%v", servers, err)
	}

	// 3. SearchServerTCPWithPort must fail fast on OpReject instead of waiting for deadline.
	srvLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer srvLn.Close()
	go func() {
		conn, aErr := srvLn.Accept()
		if aErr != nil {
			return
		}
		defer conn.Close()
		_, _, _, _ = ReadPacket(conn) // OpLoginRequest
		var idPkt [8]byte
		binary.LittleEndian.PutUint32(idPkt[0:4], 0x10203040)
		_ = WritePacket(conn, ProtoEDonkey, OpIDChange, idPkt[:])
		_, _, _, _ = ReadPacket(conn) // OpSearchRequest
		_ = WritePacket(conn, ProtoEDonkey, OpReject, nil)
	}()
	localDial := func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}
	t0 := time.Now()
	_, err = SearchServerTCPWithPort(context.Background(), localDial, srvLn.Addr().String(), NewUserHash(), 4662, "test")
	if err == nil || !strings.Contains(err.Error(), "rejected") || time.Since(t0) > 2*time.Second {
		t.Fatalf("expected fast OpReject error, got err=%v elapsed=%v", err, time.Since(t0))
	}

	// 4. serveRequestedBlocks must return false safely if SharedFile.Reader is nil.
	c, s := net.Pipe()
	defer c.Close()
	defer s.Close()
	if ok := serveRequestedBlocks(c, &SharedFile{Name: "Empty.bin", Size: 1024}, [3]int64{0}, [3]int64{100}, false, nil); ok {
		t.Fatal("expected serveRequestedBlocks to return false when Reader is nil")
	}
}

func TestSourceExchangeV2VersionsAndHelloUDPPorts(t *testing.T) {
	fileHash := MD4Sum([]byte("sx2-version-check"))
	peerHash := NewUserHash()

	// SX2 v1 (12-byte records, ED2K network byte order) with non-palindromic IP + trailing byte
	var v1 bytes.Buffer
	v1.WriteByte(1)
	v1.Write(fileHash[:])
	_ = binary.Write(&v1, binary.LittleEndian, uint16(1))
	v1.Write([]byte{203, 0, 113, 10}) // network order: 203.0.113.10
	_ = binary.Write(&v1, binary.LittleEndian, uint16(4662))
	v1.Write(make([]byte, 6))
	v1.WriteByte(0) // trailing byte forces sxVer branch
	_, srcsV1 := parseSourceExchangeSources(v1.Bytes(), true)
	if len(srcsV1) != 1 || srcsV1[0].Addr != "203.0.113.10:4662" || srcsV1[0].HasUserHash {
		t.Fatalf("SX2 v1 parse mismatch: %+v", srcsV1)
	}

	// SX2 v2 (28-byte records, ED2K network byte order) with non-palindromic IP + trailing byte
	var v2 bytes.Buffer
	v2.WriteByte(2)
	v2.Write(fileHash[:])
	_ = binary.Write(&v2, binary.LittleEndian, uint16(1))
	v2.Write([]byte{203, 0, 113, 20}) // network order: 203.0.113.20
	_ = binary.Write(&v2, binary.LittleEndian, uint16(4662))
	v2.Write(make([]byte, 6))
	v2.Write(peerHash[:])
	v2.WriteByte(0)
	_, srcsV2 := parseSourceExchangeSources(v2.Bytes(), true)
	if len(srcsV2) != 1 || srcsV2[0].Addr != "203.0.113.20:4662" || !srcsV2[0].HasUserHash || srcsV2[0].UserHash != peerHash {
		t.Fatalf("SX2 v2 parse mismatch: %+v", srcsV2)
	}

	// SX2 v3 (28-byte records, HYBRID host byte order per official eMule/aMule PartFile.cpp)
	var v3 bytes.Buffer
	v3.WriteByte(3)
	v3.Write(fileHash[:])
	_ = binary.Write(&v3, binary.LittleEndian, uint16(1))
	_ = binary.Write(&v3, binary.LittleEndian, uint32(0xCB00711E)) // hybrid order: 203.0.113.30
	_ = binary.Write(&v3, binary.LittleEndian, uint16(4662))
	v3.Write(make([]byte, 6))
	v3.Write(peerHash[:])
	_, srcsV3 := parseSourceExchangeSources(v3.Bytes(), true)
	if len(srcsV3) != 1 || srcsV3[0].Addr != "203.0.113.30:4662" || !srcsV3[0].HasUserHash {
		t.Fatalf("SX2 v3 hybrid-order parse mismatch: %+v", srcsV3)
	}

	// SX2 v4 (29-byte records, HYBRID host byte order):
	//   1. Non-palindromic HighID 203.0.113.42 (0xCB00712A -> wire [42, 113, 0, 203])
	//   2. HighID ending in .0: 198.51.100.0 (0xC6336400 -> wire [0, 100, 51, 198]) — must NOT be misclassified as LowID!
	//   3. LowID 42 (0x0000002A) — must be filtered out!
	var v4 bytes.Buffer
	v4.WriteByte(4)
	v4.Write(fileHash[:])
	_ = binary.Write(&v4, binary.LittleEndian, uint16(3))
	for _, dwID := range []uint32{0xCB00712A, 0xC6336400, 42} {
		_ = binary.Write(&v4, binary.LittleEndian, dwID)
		_ = binary.Write(&v4, binary.LittleEndian, uint16(5662))
		v4.Write(make([]byte, 6))
		v4.Write(peerHash[:])
		v4.WriteByte(PeerCryptSupports | PeerCryptRequests)
	}
	_, srcsV4 := parseSourceExchangeSources(v4.Bytes(), true)
	if len(srcsV4) != 2 || srcsV4[0].Addr != "203.0.113.42:5662" || srcsV4[1].Addr != "198.51.100.0:5662" ||
		!srcsV4[1].IsHighID() || !srcsV4[0].HasUserHash || srcsV4[0].CryptOptions != (PeerCryptSupports|PeerCryptRequests) {
		t.Fatalf("SX2 v4 hybrid-order parse mismatch: %+v", srcsV4)
	}
	if _, peers := parseSourceExchangeSources(v4.Bytes()[:19+3*28], true); len(peers) != 0 {
		t.Fatalf("incomplete v4 records were mistaken for v2: %+v", peers)
	}

	// ReadTags must handle TagTypeBoolArray (0x06, (bits/8)+1 bytes) and TagTypeBSOB (0x0A, 1B len + data) without error.
	var tagBuf bytes.Buffer
	// Tag 1: TagTypeBoolArray with bits=8 -> (8/8)+1 = 2 payload bytes
	tagBuf.WriteByte(TagTypeBoolArray)
	_ = binary.Write(&tagBuf, binary.LittleEndian, uint16(1))
	tagBuf.WriteByte(0xEE)
	_ = binary.Write(&tagBuf, binary.LittleEndian, uint16(8))
	tagBuf.Write([]byte{0xFF, 0x00})
	// Tag 2: TagTypeBSOB with len=3
	tagBuf.WriteByte(TagTypeBSOB)
	_ = binary.Write(&tagBuf, binary.LittleEndian, uint16(1))
	tagBuf.WriteByte(0xEF)
	tagBuf.WriteByte(3)
	tagBuf.Write([]byte{0xAA, 0xBB, 0xCC})
	// Tag 3: standard FTFileName string after BoolArray & BSOB
	WriteTagString(&tagBuf, FTFileName, "AfterSpecialTags.mkv")
	parsedTags, tagErr := ReadTags(bytes.NewReader(tagBuf.Bytes()), 3)
	if tagErr != nil || len(parsedTags) != 3 || parsedTags[2].ID != FTFileName || parsedTags[2].Str != "AfterSpecialTags.mkv" {
		t.Fatalf("ReadTags BoolArray/BSOB failed: err=%v tags=%+v", tagErr, parsedTags)
	}

	// sendRequestSources2 must request SX2 version 4
	c, s := net.Pipe()
	defer c.Close()
	defer s.Close()
	go sendRequestSources2(c, fileHash)
	proto, op, payload, err := ReadPacket(s)
	if err != nil || proto != ProtoEMule || op != OpRequestSources2 || len(payload) != 19 || payload[0] != 4 {
		t.Fatalf("sendRequestSources2 mismatch: proto=0x%x op=0x%x len=%d ver=%v err=%v", proto, op, len(payload), payload[:1], err)
	}

	// TCP and UDP can bind different ports.
	hello := buildHelloPayload(peerHash, 0, 50008, 50123, true)
	wantTag := []byte{TagTypeUint32, 0x01, 0x00, CTEMuleUDPPorts}
	idx := bytes.Index(hello, wantTag)
	if idx < 0 || idx+8 > len(hello) {
		t.Fatalf("CT_EMULE_UDPPORTS tag missing in OP_HELLO payload")
	}
	gotPorts := binary.LittleEndian.Uint32(hello[idx+4 : idx+8])
	wantPorts := (uint32(50123) << 16) | uint32(50123)
	if gotPorts != wantPorts {
		t.Fatalf("CT_EMULE_UDPPORTS = 0x%x, want 0x%x", gotPorts, wantPorts)
	}
}

func TestUDPSourceFragmentsAreScopedToCompleteRequestedRecords(t *testing.T) {
	a, b := [16]byte{0xe3, 0x9b, 1}, [16]byte{2}
	requested := map[[16]byte]bool{a: true, b: true}
	found := map[[16]byte][]string{}
	record := func(hash [16]byte, last byte) []byte {
		return append(hash[:], 1, 203, 0, 113, last, 0x36, 0x12)
	}
	if n := collectUDPSourceRecords(record(a, 1), requested, found); n != 1 {
		t.Fatalf("first reply answered %d queries", n)
	}
	body := append(record([16]byte{3}, 2), record(a, 3)...)
	body = append(body, 0xe3, 0x9b)
	body = append(body, record(b, 4)...)
	if n := collectUDPSourceRecords(body[:len(body)-1], requested, found); n != 0 || !requested[b] || len(found) != 1 {
		t.Fatalf("unsolicited or incomplete record accepted: answered=%d sources=%v", n, found)
	}
	if n := collectUDPSourceRecords(body, requested, found); n != 1 || len(found[a]) != 2 || len(found[b]) != 1 {
		t.Fatalf("fragment lost or counted twice: answered=%d sources=%v", n, found)
	}
}

func TestUDPQueryCollectsSplitRepliesForFinalHash(t *testing.T) {
	hash := MD4Sum([]byte("split-reply"))
	conn, server := net.Pipe()
	defer server.Close()
	go func() {
		defer server.Close()
		if _, err := server.Read(make([]byte, 64)); err != nil {
			return
		}
		for _, last := range []byte{1, 2} {
			reply := append([]byte{ProtoEDonkey, OpGlobFoundSources}, hash[:]...)
			reply = append(reply, 1, 203, 0, 113, last, 0x36, 0x12)
			if _, err := server.Write(reply); err != nil {
				return
			}
		}
	}()
	sources, err := QueryServerSourcesUDP(context.Background(), func(context.Context, string, string) (net.Conn, error) {
		return conn, nil
	}, "127.0.0.1:4661", []SourceQuery{{Hash: hash, Size: 42}})
	if err != nil || len(sources[hash]) != 2 {
		t.Fatalf("missing split UDP reply: %v (%v)", sources, err)
	}
}

func TestReadTagsRejectsTruncatedFinalFloat(t *testing.T) {
	if _, err := ReadTags(bytes.NewReader([]byte{0x84, 1, 0, 0, 0}), 1); err == nil {
		t.Fatal("accepted a three-byte float")
	}
}

func TestSlidingWindowBlockPipeliningAndPeerCallbacks(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 7 blocks of 2 KiB each (> maxInFlight=3) to test sliding-window pipelining over real TCP.
	const blockLen = 2048
	const numBlocks = 7
	fullData := make([]byte, blockLen*numBlocks)
	_, _ = rand.Read(fullData)
	fileHash := MD4Sum(fullData)

	blocks := make([]BlockRange, numBlocks)
	for i := range numBlocks {
		blocks[i] = BlockRange{Start: int64(i * blockLen), End: int64((i + 1) * blockLen)}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	var reqCounts []int
	var reqMu sync.Mutex
	serverErr := make(chan error, 1)
	go func() {
		conn, aErr := ln.Accept()
		if aErr != nil {
			serverErr <- aErr
			return
		}
		defer conn.Close()

		type reqSpan struct{ s, e uint32 }
		var queue []reqSpan
		readReq := func() error {
			proto, op, payload, rErr := ReadPacket(conn)
			if rErr != nil {
				return rErr
			}
			if proto != ProtoEDonkey || op != OpRequestParts || len(payload) < 40 {
				return fmt.Errorf("unexpected packet proto=0x%x op=0x%x", proto, op)
			}
			var got int
			for i := range 3 {
				s := binary.LittleEndian.Uint32(payload[16+i*4 : 20+i*4])
				e := binary.LittleEndian.Uint32(payload[28+i*4 : 32+i*4])
				if e > s {
					queue = append(queue, reqSpan{s, e})
					got++
				}
			}
			reqMu.Lock()
			reqCounts = append(reqCounts, got)
			reqMu.Unlock()
			return nil
		}

		// Initial batch of 3 blocks
		if rErr := readReq(); rErr != nil {
			serverErr <- rErr
			return
		}
		sent := 0
		for sent < numBlocks {
			span := queue[0]
			queue = queue[1:]
			// Alternate raw OP_SENDINGPART and 2-chunk zlib OP_COMPRESSEDPART to test both paths + OnProgress heartbeat.
			if sent%2 == 1 {
				var zbuf bytes.Buffer
				zw := zlib.NewWriter(&zbuf)
				_, _ = zw.Write(fullData[span.s:span.e])
				_ = zw.Close()
				comp := zbuf.Bytes()
				mid := len(comp) / 2
				for _, part := range [][]byte{comp[:mid], comp[mid:]} {
					var pkt bytes.Buffer
					pkt.Write(fileHash[:])
					_ = binary.Write(&pkt, binary.LittleEndian, span.s)
					_ = binary.Write(&pkt, binary.LittleEndian, uint32(len(comp)))
					pkt.Write(part)
					if wErr := WritePacket(conn, ProtoEMule, OpCompressedPart, pkt.Bytes()); wErr != nil {
						serverErr <- wErr
						return
					}
				}
			} else {
				var pkt bytes.Buffer
				pkt.Write(fileHash[:])
				_ = binary.Write(&pkt, binary.LittleEndian, span.s)
				_ = binary.Write(&pkt, binary.LittleEndian, span.e)
				pkt.Write(fullData[span.s:span.e])
				if wErr := WritePacket(conn, ProtoEDonkey, OpSendingPart, pkt.Bytes()); wErr != nil {
					serverErr <- wErr
					return
				}
			}
			sent++
			// When 1 block remains in the server's queue and more blocks exist, client must pipeline
			// the next OP_REQUESTPARTS BEFORE the remaining in-flight block is even sent!
			if len(queue) <= 1 && sent+len(queue) < numBlocks {
				if rErr := readReq(); rErr != nil {
					serverErr <- rErr
					return
				}
			}
		}
		serverErr <- nil
	}()

	clientConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer clientConn.Close()

	got := make([]byte, len(fullData))
	progressTicks := 0
	cb := PeerCallbacks{
		FileHash: fileHash,
		FileSize: int64(len(fullData)),
		OnProgress: func() {
			progressTicks++
		},
		OnBlockData: func(offset int64, data []byte) error {
			copy(got[offset:], data)
			return nil
		},
	}
	if err := downloadPartBlocksWithCallbacks(ctx, clientConn, cb, 1, blocks); err != nil {
		t.Fatalf("downloadPartBlocksWithCallbacks: %v", err)
	}
	if sErr := <-serverErr; sErr != nil {
		t.Fatalf("mock peer server error: %v", sErr)
	}
	if !bytes.Equal(got, fullData) {
		t.Fatal("pipelined block download content mismatch")
	}
	// 3 compressed blocks x 2 chunks + 4 raw blocks = 10 progress ticks
	if progressTicks < 10 {
		t.Fatalf("expected OnProgress on every raw and compressed chunk (>=10), got %d", progressTicks)
	}
	reqMu.Lock()
	defer reqMu.Unlock()
	if len(reqCounts) != 3 || reqCounts[0] != 3 || reqCounts[1] != 2 || reqCounts[2] != 2 {
		t.Fatalf("expected sliding-window OP_REQUESTPARTS counts [3 2 2], got %v", reqCounts)
	}

	// Also verify CompletedBitmap is reflected in bidirectional OP_SETREQFILEID response.
	p1, p2 := net.Pipe()
	defer p1.Close()
	defer p2.Close()
	go func() {
		handleBiDirectionalPeerReq(p1, ProtoEDonkey, OpSetReqFileID, fileHash[:], PeerCallbacks{
			FileHash: fileHash,
			CompletedBitmap: func() []bool {
				return []bool{true, false, true, false}
			},
		}, 4)
	}()
	proto, op, stPayload, err := ReadPacket(p2)
	if err != nil || proto != ProtoEDonkey || op != OpFileStatus {
		t.Fatalf("expected OpFileStatus, got proto=0x%x op=0x%x err=%v", proto, op, err)
	}
	bm, ok := parsePeerFileStatus(stPayload, fileHash, 4)
	if !ok || len(bm) != 4 || !bm[0] || bm[1] || !bm[2] || bm[3] {
		t.Fatalf("unexpected CompletedBitmap reply: ok=%v bm=%v", ok, bm)
	}
}








