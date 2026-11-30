package ed2k

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

// DialFunc establishes a TCP or UDP connection (allowing SSRF-guarded netpolicy.DialContext in production
// and local loopback listeners in unit tests).
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// SourceQuery specifies an active eD2K file whose peers we want to discover.
type SourceQuery struct {
	Hash [16]byte
	Size int64
}

// SearchFile represents a file entry returned by an eD2K server OP_SEARCHRESULTS packet.
type SearchFile struct {
	Hash            [16]byte
	Name            string
	Size            int64
	Sources         int
	CompleteSources int
}

// Link constructs a canonical ed2k://|file|...|/ link for a search result.
func (sf SearchFile) Link() *Link {
	return &Link{
		Kind: KindFile,
		Name: decodeED2KName(sf.Name),
		Size: sf.Size,
		Hash: sf.Hash,
	}
}

func buildLoginPacket(userHash [16]byte, listenPort uint16) []byte {
	var buf bytes.Buffer
	buf.Write(userHash[:])
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0)) // clientID = 0 (request assignment)
	_ = binary.Write(&buf, binary.LittleEndian, listenPort)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(4)) // 4 tags
	WriteTagString(&buf, CTName, "CloudTorrent")
	WriteTagUint32(&buf, CTVersion, 0x3C)
	WriteTagUint32(&buf, CTServerFlags, SrvCapZlib|SrvCapNewTags|SrvCapUnicode|SrvCapLargeFiles)
	emuleVer := uint32((0 << 24) | (50 << 17) | (0 << 10))
	WriteTagUint32(&buf, CTEMuleVersion, emuleVer)
	return buf.Bytes()
}

func buildHelloPayload(userHash [16]byte, listenPort uint16, includeHashSize bool) []byte {
	var buf bytes.Buffer
	if includeHashSize {
		buf.WriteByte(16)
	}
	buf.Write(userHash[:])
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, listenPort)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(4)) // 4 tags
	WriteTagString(&buf, CTName, "CloudTorrent")
	WriteTagUint32(&buf, CTVersion, 0x3C)
	// MiscOptions1: UnicodeSupport (bit 16), SourceExchange1 v4 (bits 12..15 = 4), ExtendedRequests v2 (bits 8..11 = 2), DataCompVer = 0
	misc1 := uint32((4 << 12) | (2 << 8) | (1 << 16))
	// MiscOptions2: LargeFiles = 1 (bit 4)
	misc2 := uint32(1 << 4)
	WriteTagUint32(&buf, CTEMuleMiscOpts1, misc1)
	WriteTagUint32(&buf, CTEMuleMiscOpts2, misc2)
	// Trailing server IP (4B) + server Port (2B)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	return buf.Bytes()
}

// QueryServerSourcesTCP logs into an eD2K server over TCP and requests peer sources for files.
func QueryServerSourcesTCP(ctx context.Context, dial DialFunc, serverAddr string, userHash [16]byte, listenPort uint16, queries []SourceQuery) (map[[16]byte][]string, error) {
	if len(queries) == 0 {
		return nil, nil
	}
	conn, err := dial(ctx, "tcp", serverAddr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	}

	if err := WritePacket(conn, ProtoEDonkey, OpLoginRequest, buildLoginPacket(userHash, listenPort)); err != nil {
		return nil, err
	}

	loggedIn := false
	largeFiles := true
	for range 8 {
		proto, opcode, payload, err := ReadPacket(conn)
		if err != nil {
			return nil, err
		}
		if proto != ProtoEDonkey && proto != ProtoEMule {
			continue
		}
		if opcode == OpReject {
			return nil, errors.New("ed2k server rejected login")
		}
		if opcode == OpIDChange {
			if len(payload) >= 8 {
				flags := binary.LittleEndian.Uint32(payload[4:8])
				largeFiles = flags&SrvCapLargeFiles != 0
			}
			loggedIn = true
			break
		}
	}
	if !loggedIn {
		return nil, errors.New("ed2k server did not complete login handshake")
	}

	for _, q := range queries {
		var req bytes.Buffer
		req.Write(q.Hash[:])
		if q.Size >= 1<<32 {
			if !largeFiles {
				continue
			}
			_ = binary.Write(&req, binary.LittleEndian, uint32(0))
			_ = binary.Write(&req, binary.LittleEndian, uint64(q.Size))
		} else {
			_ = binary.Write(&req, binary.LittleEndian, uint32(q.Size))
		}
		if err := WritePacket(conn, ProtoEDonkey, OpGetSources, req.Bytes()); err != nil {
			return nil, err
		}
	}

	found := make(map[[16]byte][]string)
	_ = conn.SetReadDeadline(time.Now().Add(2500 * time.Millisecond))
	for range len(queries) * 4 {
		_, opcode, payload, err := ReadPacket(conn)
		if err != nil {
			break
		}
		if opcode != OpFoundSources && opcode != OpFoundSourcesObf {
			continue
		}
		hash, peers := parseFoundSourcesPayload(payload, opcode == OpFoundSourcesObf)
		if len(peers) > 0 {
			found[hash] = appendUniqueAddrs(found[hash], peers)
		}
	}
	return found, nil
}

// QueryServerSourcesUDP sends lightweight OP_GLOBGETSOURCES2 / OP_GLOBGETSOURCES UDP datagrams to an eD2K server.
// eD2K server UDP uses serverTCPPort + 4 by convention.
func QueryServerSourcesUDP(ctx context.Context, dial DialFunc, serverTCPAddr string, queries []SourceQuery) (map[[16]byte][]string, error) {
	if len(queries) == 0 {
		return nil, nil
	}
	host, portStr, err := net.SplitHostPort(serverTCPAddr)
	if err != nil {
		return nil, err
	}
	tcpPort, err := strconv.Atoi(portStr)
	if err != nil || tcpPort < 1 || tcpPort+4 > 65535 {
		return nil, errors.New("invalid server port for UDP source query")
	}
	udpAddr := net.JoinHostPort(host, strconv.Itoa(tcpPort+4))
	conn, err := dial(ctx, "udp", udpAddr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(time.Now().Add(2*time.Second)) {
		_ = conn.SetDeadline(deadline)
	}

	var pkt bytes.Buffer
	pkt.WriteByte(ProtoEDonkey)
	pkt.WriteByte(OpGlobGetSources2)
	for _, q := range queries {
		pkt.Write(q.Hash[:])
		if q.Size >= 1<<32 {
			_ = binary.Write(&pkt, binary.LittleEndian, uint32(0))
			_ = binary.Write(&pkt, binary.LittleEndian, uint64(q.Size))
		} else {
			_ = binary.Write(&pkt, binary.LittleEndian, uint32(q.Size))
		}
	}
	if _, err := conn.Write(pkt.Bytes()); err != nil {
		return nil, err
	}

	found := make(map[[16]byte][]string)
	buf := make([]byte, 8192)
	for range len(queries) + 2 {
		n, err := conn.Read(buf)
		if err != nil || n < 19 {
			break
		}
		if buf[0] != ProtoEDonkey || buf[1] != OpGlobFoundSources {
			continue
		}
		r := bytes.NewReader(buf[2:n])
		for r.Len() >= 17 {
			var hash [16]byte
			if _, err := io.ReadFull(r, hash[:]); err != nil {
				break
			}
			count, err := r.ReadByte()
			if err != nil {
				break
			}
			var peers []string
			for range int(count) {
				var ipRaw [4]byte
				var port uint16
				if _, err := io.ReadFull(r, ipRaw[:]); err != nil {
					break
				}
				if err := binary.Read(r, binary.LittleEndian, &port); err != nil {
					break
				}
				if addr, ok := HighIDToPeerAddr(ipRaw, port); ok {
					peers = append(peers, addr)
				}
			}
			if len(peers) > 0 {
				found[hash] = appendUniqueAddrs(found[hash], peers)
			}
		}
	}
	return found, nil
}

// SearchServerTCP connects to an eD2K server and runs a keyword OP_SEARCHREQUEST (0x16).
func SearchServerTCP(ctx context.Context, dial DialFunc, serverAddr string, userHash [16]byte, query string) ([]SearchFile, error) {
	conn, err := dial(ctx, "tcp", serverAddr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	}

	if err := WritePacket(conn, ProtoEDonkey, OpLoginRequest, buildLoginPacket(userHash, 4662)); err != nil {
		return nil, err
	}
	loggedIn := false
	for range 8 {
		_, opcode, _, err := ReadPacket(conn)
		if err != nil {
			return nil, err
		}
		if opcode == OpReject {
			return nil, errors.New("ed2k server rejected login")
		}
		if opcode == OpIDChange {
			loggedIn = true
			break
		}
	}
	if !loggedIn {
		return nil, errors.New("ed2k server login incomplete")
	}

	// Search expression: [0x01 = string keyword][uint16 len][utf8 query]
	var sreq bytes.Buffer
	sreq.WriteByte(0x01)
	_ = binary.Write(&sreq, binary.LittleEndian, uint16(len(query)))
	sreq.WriteString(query)
	if err := WritePacket(conn, ProtoEDonkey, OpSearchRequest, sreq.Bytes()); err != nil {
		return nil, err
	}

	for range 8 {
		_, opcode, payload, err := ReadPacket(conn)
		if err != nil {
			return nil, err
		}
		if opcode == OpSearchResults {
			return parseSearchResultsPayload(payload)
		}
	}
	return nil, errors.New("ed2k server returned no search results packet")
}

func parseSearchResultsPayload(payload []byte) ([]SearchFile, error) {
	r := bytes.NewReader(payload)
	var count uint32
	if err := binary.Read(r, binary.LittleEndian, &count); err != nil {
		return nil, err
	}
	if count > 500 {
		count = 500
	}
	out := make([]SearchFile, 0, count)
	for range count {
		if r.Len() < 26 {
			break
		}
		var hash [16]byte
		_, _ = io.ReadFull(r, hash[:])
		// Skip clientID (4B) + clientPort (2B)
		_, _ = r.Seek(6, io.SeekCurrent)
		var tagCount uint32
		if err := binary.Read(r, binary.LittleEndian, &tagCount); err != nil {
			break
		}
		tags, err := ReadTags(r, tagCount)
		if err != nil {
			break
		}
		var sf SearchFile
		sf.Hash = hash
		var sizeLo, sizeHi uint64
		for _, t := range tags {
			switch t.ID {
			case FTFileName:
				sf.Name = t.Str
			case FTFileSize:
				sizeLo = t.Uint64
			case FTFileSizeHi:
				sizeHi = t.Uint64
			case FTSources:
				sf.Sources = int(t.Uint64)
			case FTCompleteSources:
				sf.CompleteSources = int(t.Uint64)
			}
		}
		sf.Size = int64(sizeLo | (sizeHi << 32))
		if sf.Name != "" && sf.Size > 0 {
			out = append(out, sf)
		}
	}
	return out, nil
}

func parseFoundSourcesPayload(payload []byte, obf bool) ([16]byte, []string) {
	var hash [16]byte
	if len(payload) < 17 {
		return hash, nil
	}
	copy(hash[:], payload[:16])
	count := int(payload[16])
	r := bytes.NewReader(payload[17:])
	var peers []string
	for range count {
		var ipRaw [4]byte
		var port uint16
		if _, err := io.ReadFull(r, ipRaw[:]); err != nil {
			break
		}
		if err := binary.Read(r, binary.LittleEndian, &port); err != nil {
			break
		}
		if obf {
			obfSettings, err := r.ReadByte()
			if err != nil {
				break
			}
			if obfSettings&0x80 != 0 {
				_, _ = r.Seek(16, io.SeekCurrent)
			}
		}
		if addr, ok := HighIDToPeerAddr(ipRaw, port); ok {
			peers = append(peers, addr)
		}
	}
	return hash, peers
}

func parseSourceExchangePayload(payload []byte, v2 bool) ([16]byte, []string) {
	var hash [16]byte
	if len(payload) < 18 {
		return hash, nil
	}
	copy(hash[:], payload[:16])
	count := int(binary.LittleEndian.Uint16(payload[16:18]))
	r := bytes.NewReader(payload[18:])
	var peers []string
	for range count {
		var ipRaw [4]byte
		var port uint16
		if _, err := io.ReadFull(r, ipRaw[:]); err != nil {
			break
		}
		if err := binary.Read(r, binary.LittleEndian, &port); err != nil {
			break
		}
		// Server IP (4B) + Server Port (2B)
		if _, err := r.Seek(6, io.SeekCurrent); err != nil {
			break
		}
		if v2 {
			// 16-byte peer userHash in source exchange v2+
			if _, err := r.Seek(16, io.SeekCurrent); err != nil {
				break
			}
		}
		if addr, ok := HighIDToPeerAddr(ipRaw, port); ok {
			peers = append(peers, addr)
		}
	}
	return hash, peers
}

func appendUniqueAddrs(existing, incoming []string) []string {
	seen := make(map[string]bool, len(existing))
	for _, a := range existing {
		seen[a] = true
	}
	for _, a := range incoming {
		if !seen[a] {
			seen[a] = true
			existing = append(existing, a)
		}
	}
	return existing
}

// BlockRange represents a byte interval [Start, End) within an eD2K file.
type BlockRange struct {
	Start int64
	End   int64
}

// PeerCallbacks connects an active PeerDownloadSession to the owning transfer state.
type PeerCallbacks struct {
	FileHash     [16]byte
	FileSize     int64
	NeedHashSet  func() bool
	OnHashSet    func(hashes [][16]byte) error
	OnSources    func(addrs []string)
	ClaimPart    func(peerBitmap []bool) (partIndex int, blocks []BlockRange, ok bool)
	ReleasePart  func(partIndex int, completed bool)
	OnBlockData  func(offset int64, data []byte) error
}

// DownloadFromPeer connects to a single eD2K/eMule peer over TCP, negotiates the file
// and optional MD4 hashset, and downloads claimed 9.28 MiB parts in 180 KiB sub-blocks.
func DownloadFromPeer(ctx context.Context, dial DialFunc, peerAddr string, userHash [16]byte, listenPort uint16, cb PeerCallbacks) error {
	conn, err := dial(ctx, "tcp", peerAddr)
	if err != nil {
		return err
	}
	defer conn.Close()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-done:
		}
	}()

	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	if err := WritePacket(conn, ProtoEDonkey, OpHello, buildHelloPayload(userHash, listenPort, true)); err != nil {
		return err
	}

	// Wait for OP_HELLOANSWER (or OP_HELLO)
	greeted := false
	for range 6 {
		proto, opcode, _, err := ReadPacket(conn)
		if err != nil {
			return err
		}
		if proto == ProtoEDonkey && (opcode == OpHelloAnswer || opcode == OpHello) {
			if opcode == OpHello {
				_ = WritePacket(conn, ProtoEDonkey, OpHelloAnswer, buildHelloPayload(userHash, listenPort, false))
			}
			greeted = true
			break
		}
	}
	if !greeted {
		return errors.New("ed2k peer did not complete hello handshake")
	}

	// Request file name, status, source exchange, and hashset if needed.
	if err := WritePacket(conn, ProtoEDonkey, OpRequestFileName, cb.FileHash[:]); err != nil {
		return err
	}
	if err := WritePacket(conn, ProtoEDonkey, OpSetReqFileID, cb.FileHash[:]); err != nil {
		return err
	}
	_ = WritePacket(conn, ProtoEMule, OpRequestSources, cb.FileHash[:])

	totalParts := DataPartCount(cb.FileSize)
	var peerBitmap []bool // nil means all parts available (complete seed)

	// Read status replies until we get OP_FILESTATUS or OP_REQFILENAMEANSWER.
	gotFileAck := false
	for range 10 {
		proto, opcode, payload, err := ReadPacket(conn)
		if err != nil {
			return err
		}
		if proto == ProtoEDonkey && opcode == OpFileReqAnsNoFil {
			return errors.New("peer does not share requested ed2k file")
		}
		if proto == ProtoEMule && (opcode == OpAnswerSources || opcode == OpAnswerSources2) {
			h, addrs := parseSourceExchangePayload(payload, opcode == OpAnswerSources2)
			if h == cb.FileHash && len(addrs) > 0 && cb.OnSources != nil {
				cb.OnSources(addrs)
			}
			continue
		}
		if proto == ProtoEDonkey && opcode == OpReqFileNameAns {
			gotFileAck = true
		}
		if proto == ProtoEDonkey && opcode == OpFileStatus && len(payload) >= 18 {
			var h [16]byte
			copy(h[:], payload[:16])
			if h == cb.FileHash {
				partCount := int(binary.LittleEndian.Uint16(payload[16:18]))
				if partCount > 0 {
					bm := make([]bool, totalParts)
					rawBits := payload[18:]
					for i := range totalParts {
						byteIdx := i / 8
						if byteIdx < len(rawBits) && (rawBits[byteIdx]&(1<<uint(i%8))) != 0 {
							bm[i] = true
						}
					}
					peerBitmap = bm
				}
				gotFileAck = true
				break
			}
		}
	}
	if !gotFileAck {
		return errors.New("peer did not confirm requested ed2k file")
	}

	// Fetch MD4 part hashset if multi-part and not yet verified.
	if cb.FileSize >= PartSize && cb.NeedHashSet != nil && cb.NeedHashSet() {
		if err := WritePacket(conn, ProtoEDonkey, OpHashSetRequest, cb.FileHash[:]); err != nil {
			return err
		}
		for range 8 {
			proto, opcode, payload, err := ReadPacket(conn)
			if err != nil {
				return err
			}
			if proto == ProtoEDonkey && opcode == OpHashSetAnswer && len(payload) >= 18 {
				var h [16]byte
				copy(h[:], payload[:16])
				if h != cb.FileHash {
					continue
				}
				count := int(binary.LittleEndian.Uint16(payload[16:18]))
				if 18+count*16 > len(payload) {
					return errors.New("truncated OP_HASHSETANSWER")
				}
				hashes := make([][16]byte, count)
				for i := range count {
					copy(hashes[i][:], payload[18+i*16:18+(i+1)*16])
				}
				if cb.OnHashSet != nil {
					if err := cb.OnHashSet(hashes); err != nil {
						return err
					}
				}
				break
			}
		}
	}

	// Request upload slot!
	if err := WritePacket(conn, ProtoEDonkey, OpStartUploadReq, cb.FileHash[:]); err != nil {
		return err
	}

	accepted := false
	queueDeadline := time.Now().Add(45 * time.Second)
	for !accepted {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = conn.SetReadDeadline(minTime(queueDeadline, time.Now().Add(20*time.Second)))
		proto, opcode, payload, err := ReadPacket(conn)
		if err != nil {
			return err
		}
		if proto == ProtoEMule && (opcode == OpAnswerSources || opcode == OpAnswerSources2) {
			h, addrs := parseSourceExchangePayload(payload, opcode == OpAnswerSources2)
			if h == cb.FileHash && len(addrs) > 0 && cb.OnSources != nil {
				cb.OnSources(addrs)
			}
			continue
		}
		if proto == ProtoEDonkey && opcode == OpAcceptUploadReq {
			accepted = true
			break
		}
		if (proto == ProtoEDonkey && opcode == OpQueueRank) || (proto == ProtoEMule && opcode == OpQueueRanking) {
			// Peer placed us in its upload queue; keep waiting until queueDeadline or ctx cancellation.
			if time.Now().After(queueDeadline) {
				return errors.New("ed2k peer upload queue wait timed out")
			}
			continue
		}
		if proto == ProtoEDonkey && opcode == OpCancelTransfer {
			return errors.New("ed2k peer cancelled upload slot")
		}
	}

	// Download claimed parts in batches of up to 3 sub-blocks (180 KiB each), per eD2K spec!
	for ctx.Err() == nil {
		partIdx, blocks, ok := cb.ClaimPart(peerBitmap)
		if !ok {
			_ = WritePacket(conn, ProtoEDonkey, OpCancelTransfer, nil)
			return nil
		}
		partDone := false
		partErr := downloadPartBlocks(ctx, conn, cb.FileHash, blocks, cb.OnBlockData)
		if partErr == nil {
			partDone = true
		}
		cb.ReleasePart(partIdx, partDone)
		if partErr != nil {
			return partErr
		}
	}
	return ctx.Err()
}

type compressedBlockState struct {
	start          int64
	expectedTarget int64
	compressedTotal int
	buf            bytes.Buffer
}

func downloadPartBlocks(ctx context.Context, conn net.Conn, fileHash [16]byte, blocks []BlockRange, onBlockData func(offset int64, data []byte) error) error {
	for idx := 0; idx < len(blocks); idx += 3 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		batch := blocks[idx:min(idx+3, len(blocks))]
		if err := sendRequestParts(conn, fileHash, batch); err != nil {
			return err
		}
		remaining := make(map[int64]int64, len(batch))
		expectedLen := make(map[int64]int64, len(batch))
		var totalRemaining int64
		for _, b := range batch {
			span := b.End - b.Start
			remaining[b.Start] = span
			expectedLen[b.Start] = span
			totalRemaining += span
		}
		compStreams := make(map[int64]*compressedBlockState)

		for totalRemaining > 0 {
			_ = conn.SetDeadline(time.Now().Add(25 * time.Second))
			proto, opcode, payload, err := ReadPacket(conn)
			if err != nil {
				return err
			}
			switch {
			case proto == ProtoEDonkey && opcode == OpSendingPart && len(payload) >= 24:
				var h [16]byte
				copy(h[:], payload[:16])
				if h != fileHash {
					continue
				}
				start := int64(binary.LittleEndian.Uint32(payload[16:20]))
				end := int64(binary.LittleEndian.Uint32(payload[20:24]))
				data := payload[24:]
				if end <= start || int64(len(data)) != end-start {
					return errors.New("malformed OP_SENDINGPART range")
				}
				if err := onBlockData(start, data); err != nil {
					return err
				}
				totalRemaining -= int64(len(data))

			case proto == ProtoEMule && opcode == OpSendingPartI64 && len(payload) >= 32:
				var h [16]byte
				copy(h[:], payload[:16])
				if h != fileHash {
					continue
				}
				start := int64(binary.LittleEndian.Uint64(payload[16:24]))
				end := int64(binary.LittleEndian.Uint64(payload[24:32]))
				data := payload[32:]
				if end <= start || int64(len(data)) != end-start {
					return errors.New("malformed OP_SENDINGPART_I64 range")
				}
				if err := onBlockData(start, data); err != nil {
					return err
				}
				totalRemaining -= int64(len(data))

			case proto == ProtoEMule && (opcode == OpCompressedPart || opcode == OpCompressedPart64):
				var start int64
				var compSize uint32
				var chunk []byte
				if opcode == OpCompressedPart {
					if len(payload) < 24 {
						return errors.New("truncated OP_COMPRESSEDPART")
					}
					var h [16]byte
					copy(h[:], payload[:16])
					if h != fileHash {
						continue
					}
					start = int64(binary.LittleEndian.Uint32(payload[16:20]))
					compSize = binary.LittleEndian.Uint32(payload[20:24])
					chunk = payload[24:]
				} else {
					if len(payload) < 28 {
						return errors.New("truncated OP_COMPRESSEDPART_I64")
					}
					var h [16]byte
					copy(h[:], payload[:16])
					if h != fileHash {
						continue
					}
					start = int64(binary.LittleEndian.Uint64(payload[16:24]))
					compSize = binary.LittleEndian.Uint32(payload[24:28])
					chunk = payload[28:]
				}
				st := compStreams[start]
				if st == nil {
					targetSpan := expectedLen[start]
					if targetSpan <= 0 || compSize == 0 || compSize > MaxPacketBytes {
						return errors.New("unexpected compressed block start offset")
					}
					st = &compressedBlockState{
						start:           start,
						expectedTarget:  targetSpan,
						compressedTotal: int(compSize),
					}
					compStreams[start] = st
				}
				st.buf.Write(chunk)
				if st.buf.Len() >= st.compressedTotal {
					zr, zErr := zlib.NewReader(bytes.NewReader(st.buf.Bytes()[:st.compressedTotal]))
					if zErr != nil {
						return fmt.Errorf("inflate OP_COMPRESSEDPART: %w", zErr)
					}
					raw, rErr := io.ReadAll(io.LimitReader(zr, st.expectedTarget+1))
					_ = zr.Close()
					if rErr != nil || int64(len(raw)) != st.expectedTarget {
						return errors.New("inflated OP_COMPRESSEDPART size mismatch")
					}
					if err := onBlockData(start, raw); err != nil {
						return err
					}
					totalRemaining -= int64(len(raw))
					delete(compStreams, start)
				}

			case proto == ProtoEDonkey && (opcode == OpOutOfPartReqs || opcode == OpCancelTransfer):
				return errors.New("peer ended block transfer")
			}
		}
	}
	return nil
}

func sendRequestParts(conn net.Conn, fileHash [16]byte, batch []BlockRange) error {
	use64 := false
	for _, b := range batch {
		if b.End >= 1<<32 {
			use64 = true
			break
		}
	}
	var buf bytes.Buffer
	buf.Write(fileHash[:])
	if use64 {
		for i := range 3 {
			var s uint64
			if i < len(batch) {
				s = uint64(batch[i].Start)
			}
			_ = binary.Write(&buf, binary.LittleEndian, s)
		}
		for i := range 3 {
			var e uint64
			if i < len(batch) {
				e = uint64(batch[i].End)
			}
			_ = binary.Write(&buf, binary.LittleEndian, e)
		}
		return WritePacket(conn, ProtoEMule, OpRequestPartsI64, buf.Bytes())
	}
	for i := range 3 {
		var s uint32
		if i < len(batch) {
			s = uint32(batch[i].Start)
		}
		_ = binary.Write(&buf, binary.LittleEndian, s)
	}
	for i := range 3 {
		var e uint32
		if i < len(batch) {
			e = uint32(batch[i].End)
		}
		_ = binary.Write(&buf, binary.LittleEndian, e)
	}
	return WritePacket(conn, ProtoEDonkey, OpRequestParts, buf.Bytes())
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
