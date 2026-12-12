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
	"strings"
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
	FileType        string
	Sources         int
	CompleteSources int
	PeerSources     []string
}

// Link constructs a canonical ed2k://|file|...|/ link for a search result.
func (sf SearchFile) Link() *Link {
	var srcs []string
	if len(sf.PeerSources) > 0 {
		srcs = append([]string(nil), sf.PeerSources...)
		if len(srcs) > 8 {
			srcs = srcs[:8]
		}
	}
	return &Link{
		Kind:    KindFile,
		Name:    decodeED2KName(sf.Name),
		Size:    sf.Size,
		Hash:    sf.Hash,
		Sources: srcs,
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
	WriteTagUint32(&buf, CTServerFlags, SrvCapZlib|SrvCapNewTags|SrvCapUnicode|SrvCapLargeFiles|SrvCapSupportCrypt)
	emuleVer := uint32((0 << 24) | (50 << 17) | (0 << 10))
	WriteTagUint32(&buf, CTEMuleVersion, emuleVer)
	return buf.Bytes()
}

func buildHelloPayload(userHash [16]byte, clientID uint32, listenPort, udpPort uint16, includeHashSize bool) []byte {
	var buf bytes.Buffer
	if includeHashSize {
		buf.WriteByte(16)
	}
	buf.Write(userHash[:])
	_ = binary.Write(&buf, binary.LittleEndian, clientID)
	_ = binary.Write(&buf, binary.LittleEndian, listenPort)
	tagCount := uint32(5)
	if udpPort > 0 {
		tagCount = 6
	}
	_ = binary.Write(&buf, binary.LittleEndian, tagCount)
	WriteTagString(&buf, CTName, "CloudTorrent")
	WriteTagUint32(&buf, CTVersion, 0x3C)
	// MiscOptions1 (eMule BaseClient.cpp layout):
	//   bit 28: UnicodeSupport=1
	//   bits 24..27: UDPVer=4 if listening
	//   bits 20..23: DataCompVer=1
	//   bits 16..19: SupportSecIdent=0 (do not advertise RSA SUI)
	//   bits 12..15: SourceExchange1Ver=2 (28-byte SX1 replies have no byte-order discriminator)
	//   bits 8..11: ExtendedRequestsVer=0 (standard 16-byte OP_REQUESTFILENAME)
	misc1 := uint32((1 << 28) | (1 << 20) | (2 << 12))
	misc2 := uint32((1 << 4) | (1 << 7) | (1 << 8) | (1 << 10))
	if udpPort != 0 {
		misc1 |= 4 << 24
		misc2 |= kadProtocolVersion
	}
	emuleVer := uint32((0 << 24) | (50 << 17) | (0 << 10))
	WriteTagUint32(&buf, CTEMuleMiscOpts1, misc1)
	WriteTagUint32(&buf, CTEMuleMiscOpts2, misc2)
	WriteTagUint32(&buf, CTEMuleVersion, emuleVer)
	if udpPort > 0 {
		// High 16 bits = Kad UDP port, low 16 bits = eMule UDP port (same UDP socket).
		udpPorts := (uint32(udpPort) << 16) | uint32(udpPort)
		WriteTagUint32(&buf, CTEMuleUDPPorts, udpPorts)
	}
	// Trailing server IP (4B) + server Port (2B)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	return buf.Bytes()
}

// ServerQueryResult captures the full outcome of an eD2K server TCP source query,
// including assigned ClientID/HighID status, server-reported external IP, measured RTT,
// and rich PeerSource metadata.
type ServerQueryResult struct {
	ClientID   uint32
	HighID     bool
	ReportedIP net.IP
	RTT        time.Duration
	Sources    map[[16]byte][]PeerSource
}

func bindConnContext(ctx context.Context, conn net.Conn) func() {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-done:
		}
	}()
	return func() { close(done) }
}

// QueryServerSourcesTCP logs into an eD2K server over TCP and requests peer sources for files.
func QueryServerSourcesTCP(ctx context.Context, dial DialFunc, serverAddr string, userHash [16]byte, listenPort uint16, queries []SourceQuery) (map[[16]byte][]string, error) {
	res, err := QueryServerSourcesRichTCP(ctx, dial, serverAddr, userHash, listenPort, queries, nil)
	if err != nil {
		return nil, err
	}
	if res == nil || len(res.Sources) == 0 {
		return make(map[[16]byte][]string), nil
	}
	out := make(map[[16]byte][]string, len(res.Sources))
	for h, srcs := range res.Sources {
		var addrs []string
		for _, s := range srcs {
			if s.IsHighID() && s.Addr != "" {
				addrs = append(addrs, s.Addr)
			}
		}
		if len(addrs) > 0 {
			out[h] = appendUniqueAddrs(nil, addrs)
		}
	}
	return out, nil
}

// QueryServerSourcesRichTCP logs into an eD2K server over TCP, requests obfuscation-aware
// sources (OP_GETSOURCES_OBFU when supported), preserves UserHash/CryptOptions metadata,
// and triggers OP_CALLBACKREQUEST for LowID peers whenever the server assigns us a HighID.
func QueryServerSourcesRichTCP(ctx context.Context, dial DialFunc, serverAddr string, userHash [16]byte, listenPort uint16, queries []SourceQuery, onLowIDCallback func(fileHash [16]byte, src PeerSource)) (*ServerQueryResult, error) {
	if len(queries) == 0 {
		return nil, nil
	}
	start := time.Now()
	conn, err := dial(ctx, "tcp", serverAddr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stopCancel := bindConnContext(ctx, conn)
	defer stopCancel()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(12 * time.Second))
	}

	if err := WritePacket(conn, ProtoEDonkey, OpLoginRequest, buildLoginPacket(userHash, listenPort)); err != nil {
		return nil, err
	}

	loggedIn := false
	largeFiles := true
	supportCrypt := false
	var clientID uint32
	var reportedIP net.IP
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
			if len(payload) >= 4 {
				clientID = binary.LittleEndian.Uint32(payload[0:4])
			}
			if len(payload) >= 8 {
				flags := binary.LittleEndian.Uint32(payload[4:8])
				largeFiles = flags&SrvCapLargeFiles != 0
				supportCrypt = flags&SrvCapSupportCrypt != 0
			}
			if len(payload) >= 20 {
				// Official eMule ServerSocket.cpp: dwServerReportedIP at offset 12..16 (sin_addr order).
				if binary.LittleEndian.Uint32(payload[12:16]) >= 16777216 {
					ip := net.IPv4(payload[12], payload[13], payload[14], payload[15])
					if isUsableKadIP(ip, false) {
						reportedIP = ip
					}
				}
			}
			loggedIn = true
			break
		}
	}
	if !loggedIn {
		return nil, errors.New("ed2k server did not complete login handshake")
	}
	result := &ServerQueryResult{
		ClientID:   clientID,
		HighID:     clientID >= 16777216,
		ReportedIP: reportedIP,
		RTT:        time.Since(start),
		Sources:    make(map[[16]byte][]PeerSource),
	}

	pending := make(map[[16]byte]bool, len(queries))
	queryOpcode := OpGetSources
	if supportCrypt {
		queryOpcode = OpGetSourcesObfu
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
		if err := WritePacket(conn, ProtoEDonkey, queryOpcode, req.Bytes()); err != nil {
			return result, err
		}
		pending[q.Hash] = true
	}
	if len(pending) == 0 {
		return result, nil
	}
	remaining := len(pending)

	readDeadline := time.Now().Add(2500 * time.Millisecond)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(readDeadline) {
		readDeadline = deadline
	}
	_ = conn.SetReadDeadline(readDeadline)
	maxPackets := max(32, len(pending)*8)
	lowIDCallbacksSent := 0
	for range maxPackets {
		_, opcode, payload, err := ReadPacket(conn)
		if err != nil {
			break
		}
		if opcode != OpFoundSources && opcode != OpFoundSourcesObf {
			continue
		}
		if len(payload) < 17 {
			continue
		}
		if _, requested := pending[[16]byte(payload[:16])]; !requested {
			continue
		}
		hash, peers := parseFoundSourcesRichPayload(payload, opcode == OpFoundSourcesObf, serverAddr)
		if len(peers) > 0 {
			result.Sources[hash] = appendUniquePeerSources(result.Sources[hash], peers)
			if result.HighID {
				for _, p := range peers {
					if !p.IsHighID() && p.ClientID > 0 && p.ClientID < 16777216 && lowIDCallbacksSent < 12 {
						if onLowIDCallback != nil {
							onLowIDCallback(hash, p)
						}
						var cbPayload [4]byte
						binary.LittleEndian.PutUint32(cbPayload[:], p.ClientID)
						_ = WritePacket(conn, ProtoEDonkey, OpCallbackRequest, cbPayload[:])
						lowIDCallbacksSent++
					}
				}
			}
		}
		if pending[hash] {
			pending[hash] = false
			remaining--
		}
		if remaining == 0 {
			// Allow a brief tail window for companion OP_FOUNDSOURCES_OBF packets,
			// and up to 5s when LowID callbacks were requested so the server finishes relaying.
			if lowIDCallbacksSent > 0 {
				cbDeadline := time.Now().Add(5 * time.Second)
				if deadline, ok := ctx.Deadline(); ok && deadline.Before(cbDeadline) {
					cbDeadline = deadline
				}
				_ = conn.SetReadDeadline(cbDeadline)
			} else {
				_ = conn.SetReadDeadline(minTime(readDeadline, time.Now().Add(120*time.Millisecond)))
			}
		}
	}
	return result, nil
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
	stopCancel := bindConnContext(ctx, conn)
	defer stopCancel()
	overallDeadline := time.Now().Add(2 * time.Second)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(overallDeadline) {
		overallDeadline = deadline
	}
	_ = conn.SetDeadline(overallDeadline)

	const maxQueriesPerPacket = 32
	pending := make(map[[16]byte]bool, len(queries))
	for _, q := range queries {
		pending[q.Hash] = true
	}
	remaining := len(pending)
	expectedPackets := 0
	for start := 0; start < len(queries); start += maxQueriesPerPacket {
		chunk := queries[start:min(start+maxQueriesPerPacket, len(queries))]
		var pkt bytes.Buffer
		pkt.WriteByte(ProtoEDonkey)
		pkt.WriteByte(OpGlobGetSources2)
		for _, q := range chunk {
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
		expectedPackets++
	}

	found := make(map[[16]byte][]string)
	buf := make([]byte, 1<<16)
	for range len(queries) + expectedPackets + 2 {
		n, err := conn.Read(buf)
		if err != nil {
			break
		}
		if n < 2 {
			continue
		}
		if (buf[0] != ProtoEDonkey && buf[0] != ProtoPacked) || buf[1] != OpGlobFoundSources {
			continue
		}
		body := buf[2:n]
		if buf[0] == ProtoPacked {
			zr, zErr := zlib.NewReader(bytes.NewReader(body))
			if zErr != nil {
				continue
			}
			inflated, rErr := io.ReadAll(io.LimitReader(zr, 64<<10+1))
			_ = zr.Close()
			if rErr != nil || len(inflated) > 64<<10 {
				continue
			}
			body = inflated
		}
		remaining -= collectUDPSourceRecords(body, pending, found)
		if remaining == 0 {
			// A server can split the sources for one hash across several datagrams.
			_ = conn.SetReadDeadline(minTime(overallDeadline, time.Now().Add(120*time.Millisecond)))
		}
	}
	return found, nil
}

// Keep answered hashes in pending (with value false) so split replies still contribute sources.
func collectUDPSourceRecords(body []byte, pending map[[16]byte]bool, found map[[16]byte][]string) (answered int) {
	for first := true; len(body) >= 17; first = false {
		if !first && len(body) >= 19 && body[0] == ProtoEDonkey && body[1] == OpGlobFoundSources {
			// Prefer a framed reply, but accept a bare requested hash starting with E3 9B.
			_, framed := pending[[16]byte(body[2:18])]
			_, bare := pending[[16]byte(body[:16])]
			if framed || !bare {
				body = body[2:]
			}
		}
		hash, size := [16]byte(body[:16]), int(body[16])*6
		body = body[17:]
		if len(body) < size {
			break
		}
		records := body[:size]
		body = body[size:]
		waiting, requested := pending[hash]
		if !requested {
			continue
		}
		if waiting {
			pending[hash] = false
			answered++
		}
		var peers []string
		for len(records) != 0 {
			if addr, ok := HighIDToPeerAddr([4]byte(records[:4]), binary.LittleEndian.Uint16(records[4:6])); ok {
				peers = append(peers, addr)
			}
			records = records[6:]
		}
		if len(peers) != 0 {
			found[hash] = appendUniqueAddrs(found[hash], peers)
		}
	}
	return answered
}

// SearchServerTCP connects to an eD2K server and runs a keyword OP_SEARCHREQUEST (0x16).
func SearchServerTCP(ctx context.Context, dial DialFunc, serverAddr string, userHash [16]byte, query string) ([]SearchFile, error) {
	return SearchServerTCPWithPort(ctx, dial, serverAddr, userHash, 4662, query)
}

// SearchServerTCPWithPort connects to an eD2K server advertising listenPort and runs OP_SEARCHREQUEST (0x16).
func SearchServerTCPWithPort(ctx context.Context, dial DialFunc, serverAddr string, userHash [16]byte, listenPort uint16, query string) ([]SearchFile, error) {
	cleaned := strings.NewReplacer(":", " ", ";", " ", "/", " ", "\\", " ").Replace(query)
	trimmed := strings.Join(strings.Fields(cleaned), " ")
	if trimmed == "" {
		return nil, errors.New("ed2k search query must not be empty")
	}
	if len(trimmed) > 256 {
		trimmed = truncateFilenameUTF8(trimmed, 256)
	}
	if listenPort == 0 {
		listenPort = 4662
	}
	conn, err := dial(ctx, "tcp", serverAddr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stopCancel := bindConnContext(ctx, conn)
	defer stopCancel()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(12 * time.Second))
	}

	if err := WritePacket(conn, ProtoEDonkey, OpLoginRequest, buildLoginPacket(userHash, listenPort)); err != nil {
		return nil, err
	}
	loggedIn := false
	for range 10 {
		_, opcode, _, err := ReadPacket(conn)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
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
	_ = binary.Write(&sreq, binary.LittleEndian, uint16(len(trimmed)))
	sreq.WriteString(trimmed)
	if err := WritePacket(conn, ProtoEDonkey, OpSearchRequest, sreq.Bytes()); err != nil {
		return nil, err
	}

	for range 12 {
		_, opcode, payload, err := ReadPacket(conn)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		if opcode == OpReject {
			return nil, errors.New("ed2k server rejected search request")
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
		var ipRaw [4]byte
		var clientPort uint16
		_, _ = io.ReadFull(r, ipRaw[:])
		_ = binary.Read(r, binary.LittleEndian, &clientPort)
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
		if peerAddr, ok := HighIDToPeerAddr(ipRaw, clientPort); ok {
			sf.PeerSources = []string{peerAddr}
		}
		var sizeLo, sizeHi uint64
		for _, t := range tags {
			switch t.ID {
			case FTFileName:
				sf.Name = t.Str
			case FTFileSize:
				sizeLo = t.Uint64
			case FTFileSizeHi:
				sizeHi = t.Uint64
			case FTFileType:
				if t.Str != "" {
					sf.FileType = t.Str
				} else {
					switch t.Uint64 {
					case 1:
						sf.FileType = "Audio"
					case 2:
						sf.FileType = "Video"
					case 3:
						sf.FileType = "Image"
					case 4:
						sf.FileType = "Pro"
					case 5:
						sf.FileType = "Doc"
					}
				}
			case FTSources:
				sf.Sources = int(t.Uint64)
			case FTCompleteSources:
				sf.CompleteSources = int(t.Uint64)
			}
		}
		rawSize := sizeLo | (sizeHi << 32)
		if sf.Name != "" && rawSize > 0 && rawSize <= maxED2KFileSize {
			sf.Size = int64(rawSize)
			out = append(out, sf)
		}
	}
	return out, nil
}

func parseFoundSourcesPayload(payload []byte, obf bool) ([16]byte, []string) {
	hash, rich := parseFoundSourcesRichPayload(payload, obf, "")
	var peers []string
	for _, p := range rich {
		if p.IsHighID() && p.Addr != "" {
			peers = append(peers, p.Addr)
		}
	}
	return hash, peers
}

func parseFoundSourcesRichPayload(payload []byte, obf bool, serverAddr string) ([16]byte, []PeerSource) {
	var hash [16]byte
	if len(payload) < 17 {
		return hash, nil
	}
	copy(hash[:], payload[:16])
	count := int(payload[16])
	r := bytes.NewReader(payload[17:])
	var peers []PeerSource
	for range count {
		var ipRaw [4]byte
		var port uint16
		if _, err := io.ReadFull(r, ipRaw[:]); err != nil {
			break
		}
		if err := binary.Read(r, binary.LittleEndian, &port); err != nil {
			break
		}
		src := PeerSource{
			ClientID:   binary.LittleEndian.Uint32(ipRaw[:]),
			Port:       port,
			ServerAddr: serverAddr,
		}
		if obf {
			obfSettings, err := r.ReadByte()
			if err != nil {
				break
			}
			src.CryptOptions = obfSettings
			if obfSettings&PeerCryptHasHash != 0 {
				if _, err := io.ReadFull(r, src.UserHash[:]); err != nil {
					break
				}
				src.HasUserHash = src.UserHash != ([16]byte{})
			}
		}
		if addr, ok := HighIDToPeerAddr(ipRaw, port); ok {
			src.Addr = addr
			peers = append(peers, src)
		} else if src.ClientID > 0 && src.ClientID < 16777216 && port > 0 {
			// Retain LowID source so a HighID client can send OP_CALLBACKREQUEST.
			peers = append(peers, src)
		}
	}
	return hash, peers
}

func appendUniquePeerSources(existing, incoming []PeerSource) []PeerSource {
	idxByKey := make(map[string]int, len(existing))
	keyOf := func(s PeerSource) string {
		if s.Addr != "" {
			return "addr:" + s.Addr
		}
		if s.ClientID > 0 && s.ClientID < 16777216 {
			return fmt.Sprintf("lowid:%s:%d", s.ServerAddr, s.ClientID)
		}
		if s.HasBuddy {
			return fmt.Sprintf("buddy:%s:%x", s.BuddyAddr, s.UserHash[:])
		}
		return ""
	}
	for i, s := range existing {
		if k := keyOf(s); k != "" {
			idxByKey[k] = i
		}
	}
	for _, s := range incoming {
		k := keyOf(s)
		if k == "" {
			continue
		}
		if idx, ok := idxByKey[k]; ok {
			if !existing[idx].HasUserHash && s.HasUserHash {
				existing[idx].UserHash = s.UserHash
				existing[idx].HasUserHash = true
			}
			if s.CryptOptions != 0 && existing[idx].CryptOptions == 0 {
				existing[idx].CryptOptions = s.CryptOptions
			}
			continue
		}
		idxByKey[k] = len(existing)
		existing = append(existing, s)
	}
	return existing
}

func parseSourceExchangeSources(payload []byte, v2 bool) ([16]byte, []PeerSource) {
	var hash [16]byte
	var count int
	var body []byte
	var sxVer byte
	if v2 {
		if len(payload) < 19 {
			return hash, nil
		}
		sxVer = payload[0]
		copy(hash[:], payload[1:17])
		count = int(binary.LittleEndian.Uint16(payload[17:19]))
		body = payload[19:]
	} else {
		if len(payload) < 18 {
			return hash, nil
		}
		copy(hash[:], payload[:16])
		count = int(binary.LittleEndian.Uint16(payload[16:18]))
		body = payload[18:]
	}
	if count <= 0 || len(body) < 12 {
		return hash, nil
	}
	// Official eMule SX2 record sizes (PartFile.cpp):
	//   v1: 12B (ip+port+srvIP+srvPort)
	//   v2/v3: 28B (+16B userHash)
	//   v4: 29B (+1B cryptOptions)
	entrySize := 12
	rem := len(body)
	if v2 {
		switch sxVer {
		case 1:
			if rem == count*13 {
				entrySize = 13
			}
		case 2, 3:
			entrySize = 28
			if rem == count*29 {
				entrySize = 29
			}
		case 4:
			entrySize = 29
		default:
			return hash, nil
		}
		if rem < count*entrySize {
			return hash, nil
		}
	} else {
		entrySize = rem / count
		if rem%count != 0 || (entrySize != 12 && entrySize != 13 && entrySize != 28 && entrySize != 29) {
			return hash, nil
		}
	}
	// Official eMule/aMule PartFile.cpp: SX v3/v4 serialize dwID in hybrid (host)
	// byte order (so HighID *.*.*.0 is >= 16777216 and not mistaken for LowID),
	// whereas SX v1/v2 serialize dwID in ED2K network byte order.
	hybridID := (v2 && sxVer >= 3) || (!v2 && entrySize == 29)
	var peers []PeerSource
	for i := 0; i < min(count, 512) && (i+1)*entrySize <= len(body); i++ {
		rec := body[i*entrySize : (i+1)*entrySize]
		port := binary.LittleEndian.Uint16(rec[4:6])
		var addr string
		var clientID uint32
		if hybridID {
			dwID := binary.LittleEndian.Uint32(rec[0:4])
			if dwID < 0x01000000 || port == 0 {
				continue
			}
			ipRaw := [4]byte{rec[3], rec[2], rec[1], rec[0]}
			if ipRaw[0] == 0 || ipRaw[0] >= 224 {
				continue
			}
			ip := net.IPv4(ipRaw[0], ipRaw[1], ipRaw[2], ipRaw[3])
			if ip.IsMulticast() || ip.Equal(net.IPv4bcast) {
				continue
			}
			addr = net.JoinHostPort(ip.String(), strconv.Itoa(int(port)))
			clientID = dwID
		} else {
			var ipRaw [4]byte
			copy(ipRaw[:], rec[0:4])
			var ok bool
			addr, ok = HighIDToPeerAddr(ipRaw, port)
			if !ok {
				continue
			}
			clientID = binary.LittleEndian.Uint32(ipRaw[:])
		}
		ps := PeerSource{
			Addr:     addr,
			ClientID: clientID,
			Port:     port,
		}
		switch entrySize {
		case 13:
			ps.CryptOptions = rec[12]
		case 28, 29:
			copy(ps.UserHash[:], rec[12:28])
			ps.HasUserHash = ps.UserHash != ([16]byte{})
			if entrySize == 29 {
				ps.CryptOptions = rec[28]
			}
		}
		peers = append(peers, ps)
	}
	return hash, peers
}

func parseSourceExchangePayload(payload []byte, v2 bool) ([16]byte, []string) {
	hash, rich := parseSourceExchangeSources(payload, v2)
	if len(rich) == 0 {
		return hash, nil
	}
	addrs := make([]string, 0, len(rich))
	for _, s := range rich {
		addrs = append(addrs, s.Addr)
	}
	return hash, addrs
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
	FileHash        [16]byte
	FileSize        int64
	FileName        string
	ClientID        uint32
	UDPPort         uint16
	AlreadyAccepted bool
	NeedHashSet     func() bool
	OnHashSet       func(hashes [][16]byte) error
	OnSources       func(addrs []string)
	OnRichSources   func(srcs []PeerSource)
	OnQueued        func(remoteUserHash [16]byte, hasUserHash bool, queueRank uint16)
	OnNoFile        func()
	HasNeededPart   func(peerBitmap []bool) bool
	OnPeerBitmap    func(peerBitmap []bool)
	CompletedBitmap func() []bool
	OnProgress      func()
	ClaimPart       func(peerBitmap []bool) (partIndex int, blocks []BlockRange, ok bool)
	ReleasePart     func(partIndex int, completed bool)
	OnBlockData     func(offset int64, data []byte) error
}

func deliverSXSources(cb PeerCallbacks, payload []byte, v2 bool) {
	h, rich := parseSourceExchangeSources(payload, v2)
	if h != cb.FileHash || len(rich) == 0 {
		return
	}
	if cb.OnRichSources != nil {
		cb.OnRichSources(rich)
		return
	}
	if cb.OnSources != nil {
		addrs := make([]string, 0, len(rich))
		for _, s := range rich {
			addrs = append(addrs, s.Addr)
		}
		cb.OnSources(addrs)
	}
}

func handleBiDirectionalPeerReq(conn net.Conn, proto, opcode byte, payload []byte, cb PeerCallbacks, totalParts int) bool {
	if proto == ProtoEMule && opcode == OpEMuleInfo {
		writeEMuleInfoAnswer(conn)
		return true
	}
	if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpRequestFileName && len(payload) >= 16 {
		var h [16]byte
		copy(h[:], payload[:16])
		if h == cb.FileHash && cb.FileName != "" {
			name := cb.FileName
			if len(name) > 4096 {
				name = truncateFilenameUTF8(name, 4096)
			}
			var ans bytes.Buffer
			ans.Write(h[:])
			_ = binary.Write(&ans, binary.LittleEndian, uint16(len(name)))
			ans.WriteString(name)
			_ = WritePacket(conn, ProtoEDonkey, OpReqFileNameAns, ans.Bytes())
		} else {
			_ = WritePacket(conn, ProtoEDonkey, OpFileReqAnsNoFil, h[:])
		}
		return true
	}
	if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpSetReqFileID && len(payload) >= 16 {
		var h [16]byte
		copy(h[:], payload[:16])
		if h == cb.FileHash && totalParts > 0 {
			var st bytes.Buffer
			st.Write(h[:])
			_ = binary.Write(&st, binary.LittleEndian, uint16(totalParts))
			bmBytes := (totalParts + 7) / 8
			bits := make([]byte, bmBytes)
			if cb.CompletedBitmap != nil {
				doneParts := cb.CompletedBitmap()
				for i := 0; i < totalParts && i < len(doneParts); i++ {
					if doneParts[i] {
						bits[i/8] |= 1 << uint(i%8)
					}
				}
			}
			st.Write(bits)
			_ = WritePacket(conn, ProtoEDonkey, OpFileStatus, st.Bytes())
		} else {
			_ = WritePacket(conn, ProtoEDonkey, OpFileReqAnsNoFil, h[:])
		}
		return true
	}
	return false
}

func sendRequestSources2(conn net.Conn, fileHash [16]byte) {
	var req [19]byte
	req[0] = 4 // SOURCEEXCHANGE2_VERSION = 4 (includes UserHash + CryptOptions)
	binary.LittleEndian.PutUint16(req[1:3], 0)
	copy(req[3:19], fileHash[:])
	_ = WritePacket(conn, ProtoEMule, OpRequestSources2, req[:])
}

// DownloadFromPeer connects to a single eD2K/eMule peer over TCP, negotiates the file
// and optional MD4 hashset, and downloads claimed 9.28 MiB parts in 180 KiB sub-blocks.
func DownloadFromPeer(ctx context.Context, dial DialFunc, peerAddr string, userHash [16]byte, listenPort uint16, cb PeerCallbacks) error {
	return DownloadFromPeerSource(ctx, dial, PeerSource{Addr: peerAddr}, userHash, listenPort, cb)
}

// DownloadFromPeerSource connects to a PeerSource (automatically negotiating eMule C2C
// RC4 protocol obfuscation when the peer supports/requests/requires it, with plaintext
// fallback when obfuscation is optional) and downloads claimed parts.
func DownloadFromPeerSource(ctx context.Context, dial DialFunc, src PeerSource, userHash [16]byte, listenPort uint16, cb PeerCallbacks) error {
	if src.Addr == "" {
		return errors.New("peer source has no direct TCP address")
	}
	wantObf := src.HasUserHash && (src.CryptOptions&(PeerCryptSupports|PeerCryptRequests|PeerCryptRequires) != 0)
	requireObf := src.CryptOptions&PeerCryptRequires != 0
	if requireObf && !src.HasUserHash {
		return errors.New("peer requires obfuscation but has no user hash")
	}

	if wantObf {
		rawConn, err := dial(ctx, "tcp", src.Addr)
		if err != nil {
			return err
		}
		stopCancel := bindConnContext(ctx, rawConn)
		_ = rawConn.SetDeadline(time.Now().Add(10 * time.Second))
		obfConn, obfErr := HandshakeObfuscatedClient(rawConn, src.UserHash)
		stopCancel()
		if obfErr == nil {
			defer obfConn.Close()
			return DownloadFromPeerConn(ctx, obfConn, userHash, listenPort, false, cb)
		}
		_ = rawConn.Close()
		if requireObf || ctx.Err() != nil {
			return obfErr
		}
	}

	conn, err := dial(ctx, "tcp", src.Addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	return DownloadFromPeerConn(ctx, conn, userHash, listenPort, false, cb)
}

// DownloadFromPeerConn runs the eD2K/eMule client download protocol over an established
// connection (either an outbound connection with alreadyHelloed=false or an inbound
// LowID/KAD/queued-upload callback connection with alreadyHelloed=true).
func DownloadFromPeerConn(ctx context.Context, conn net.Conn, userHash [16]byte, listenPort uint16, alreadyHelloed bool, cb PeerCallbacks) error {
	stopCancel := bindConnContext(ctx, conn)
	defer stopCancel()

	var remoteUserHash [16]byte
	hasRemoteUserHash := false
	totalParts := DataPartCount(cb.FileSize)

	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	if !alreadyHelloed {
		if err := WritePacket(conn, ProtoEDonkey, OpHello, buildHelloPayload(userHash, cb.ClientID, listenPort, cb.UDPPort, true)); err != nil {
			return err
		}

		// Wait for OP_HELLOANSWER (or OP_HELLO)
		greeted := false
		for range 8 {
			proto, opcode, payload, err := ReadPacket(conn)
			if err != nil {
				return err
			}
			if proto == ProtoEMule && opcode == OpEMuleInfo {
				writeEMuleInfoAnswer(conn)
				continue
			}
			if proto == ProtoEDonkey && (opcode == OpHelloAnswer || opcode == OpHello) {
				remoteUserHash, hasRemoteUserHash = parseHelloUserHash(payload, opcode)
				if !hasRemoteUserHash {
					return errors.New("invalid eD2K hello hash")
				}
				if opcode == OpHello {
					_ = WritePacket(conn, ProtoEDonkey, OpHelloAnswer, buildHelloPayload(userHash, cb.ClientID, listenPort, cb.UDPPort, false))
				}
				greeted = true
				break
			}
		}
		if !greeted {
			return errors.New("ed2k peer did not complete hello handshake")
		}
	}

	accepted := cb.AlreadyAccepted
	var peerBitmap []bool // nil means all parts available (complete seed)

	needHashSet := cb.FileSize >= PartSize && cb.NeedHashSet != nil && cb.NeedHashSet()
	if !accepted || needHashSet {
		// Request file name, status, and source exchange (SX2 + SX1 fallback handled on receive).
		if err := WritePacket(conn, ProtoEDonkey, OpRequestFileName, cb.FileHash[:]); err != nil {
			return err
		}
		if err := WritePacket(conn, ProtoEDonkey, OpSetReqFileID, cb.FileHash[:]); err != nil {
			return err
		}
		sendRequestSources2(conn, cb.FileHash)

		// Read status replies until we get OP_FILESTATUS, OP_REQFILENAMEANSWER, or immediate OP_ACCEPTUPLOADREQ.
		// Note: ReadPacket inflates ProtoPacked (0xD4) into ProtoEMule (0xC5), so non-colliding
		// standard opcodes (0x50, 0x52, 0x55, 0x59) may arrive under either ProtoEDonkey or ProtoEMule.
		gotFileAck := false
		handshakeDeadline := time.Now().Add(15 * time.Second)
		if deadline, ok := ctx.Deadline(); ok && deadline.Before(handshakeDeadline) {
			handshakeDeadline = deadline
		}
		for range 16 {
			if gotFileAck || accepted {
				wait := 250 * time.Millisecond
				if accepted && !gotFileAck {
					// OP_ACCEPTUPLOADREQ carries no fileHash; wait briefly for OP_REQFILENAMEANSWER,
					// OP_FILESTATUS, or OP_FILEREQANSNOFIL so multi-file hooks don't hijack another file's slot.
					wait = 600 * time.Millisecond
				} else if totalParts > 1 && !accepted {
					wait = 1200 * time.Millisecond
				}
				_ = conn.SetReadDeadline(minTime(handshakeDeadline, time.Now().Add(wait)))
			}
			proto, opcode, payload, err := ReadPacket(conn)
			if err != nil {
				if (gotFileAck || accepted) && ctx.Err() == nil {
					var netErr net.Error
					if errors.As(err, &netErr) && netErr.Timeout() {
						if accepted && !gotFileAck {
							gotFileAck = true
						}
						break
					}
				}
				return err
			}
			if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpFileReqAnsNoFil {
				if len(payload) < 16 || bytes.Equal(payload[:16], cb.FileHash[:]) {
					if cb.OnNoFile != nil {
						cb.OnNoFile()
					}
					return errors.New("peer does not share requested ed2k file")
				}
				continue
			}
			if handleBiDirectionalPeerReq(conn, proto, opcode, payload, cb, totalParts) {
				continue
			}
			if proto == ProtoEMule && (opcode == OpAnswerSources || opcode == OpAnswerSources2) {
				deliverSXSources(cb, payload, opcode == OpAnswerSources2)
				continue
			}
			if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpAcceptUploadReq {
				accepted = true
				continue
			}
			if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpReqFileNameAns && len(payload) >= 16 {
				var h [16]byte
				copy(h[:], payload[:16])
				if h == cb.FileHash {
					gotFileAck = true
				}
			}
			if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpFileStatus {
				if bm, ok := parsePeerFileStatus(payload, cb.FileHash, totalParts); ok {
					peerBitmap = bm
					if cb.OnPeerBitmap != nil {
						cb.OnPeerBitmap(bm)
					}
					gotFileAck = true
					break
				}
			}
		}
		if !gotFileAck {
			return errors.New("peer did not confirm requested ed2k file")
		}
	}
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))

	// Fetch MD4 part hashset if multi-part and not yet verified.
	if cb.FileSize >= PartSize && cb.NeedHashSet != nil && cb.NeedHashSet() {
		if err := WritePacket(conn, ProtoEDonkey, OpHashSetRequest, cb.FileHash[:]); err != nil {
			return err
		}
		for range 16 {
			proto, opcode, payload, err := ReadPacket(conn)
			if err != nil {
				return err
			}
			if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpFileReqAnsNoFil {
				if len(payload) < 16 || bytes.Equal(payload[:16], cb.FileHash[:]) {
					if cb.OnNoFile != nil {
						cb.OnNoFile()
					}
					return errors.New("peer does not share requested ed2k file")
				}
				continue
			}
			if handleBiDirectionalPeerReq(conn, proto, opcode, payload, cb, totalParts) {
				continue
			}
			if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpAcceptUploadReq {
				accepted = true
				continue
			}
			if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpFileStatus {
				if bm, ok := parsePeerFileStatus(payload, cb.FileHash, totalParts); ok {
					peerBitmap = bm
					if cb.OnPeerBitmap != nil {
						cb.OnPeerBitmap(bm)
					}
				}
				continue
			}
			if proto == ProtoEMule && (opcode == OpAnswerSources || opcode == OpAnswerSources2) {
				deliverSXSources(cb, payload, opcode == OpAnswerSources2)
				continue
			}
			if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpHashSetAnswer && len(payload) >= 18 {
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
		if cb.NeedHashSet() {
			return errors.New("peer did not provide required ed2k part hashset")
		}
	}

	// Avoid wasting an upload-queue slot on a partial peer that has zero parts we still need.
	if !accepted && peerBitmap != nil && cb.HasNeededPart != nil && !cb.HasNeededPart(peerBitmap) {
		return nil
	}

	// Request upload slot (unless peer already sent OP_ACCEPTUPLOADREQ on an inbound callback!).
	if !accepted {
		if err := WritePacket(conn, ProtoEDonkey, OpStartUploadReq, cb.FileHash[:]); err != nil {
			return err
		}
	}

	inUploadQueue := false
	queueDeadline := time.Now().Add(30 * time.Second)
	queuePackets := 0
	for !accepted {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		queuePackets++
		if queuePackets > 128 {
			return errors.New("excessive packets while waiting in ed2k upload queue")
		}
		readDeadline := minTime(queueDeadline, time.Now().Add(20*time.Second))
		if inUploadQueue {
			readDeadline = queueDeadline
		}
		_ = conn.SetReadDeadline(readDeadline)
		proto, opcode, payload, err := ReadPacket(conn)
		if err != nil {
			return err
		}
		if handleBiDirectionalPeerReq(conn, proto, opcode, payload, cb, totalParts) {
			continue
		}
		if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpFileStatus {
			if bm, ok := parsePeerFileStatus(payload, cb.FileHash, totalParts); ok {
				peerBitmap = bm
			}
			continue
		}
		if proto == ProtoEMule && (opcode == OpAnswerSources || opcode == OpAnswerSources2) {
			deliverSXSources(cb, payload, opcode == OpAnswerSources2)
			continue
		}
		if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpAcceptUploadReq {
			accepted = true
			break
		}
		if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpFileReqAnsNoFil {
			if len(payload) < 16 || bytes.Equal(payload[:16], cb.FileHash[:]) {
				if cb.OnNoFile != nil {
					cb.OnNoFile()
				}
				return errors.New("peer does not share requested ed2k file")
			}
			continue
		}
		if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpOutOfPartReqs {
			return errors.New("ed2k peer reported out of part requests")
		}
		if (proto == ProtoEDonkey && opcode == OpQueueRank) || (proto == ProtoEMule && opcode == OpQueueRanking) {
			var rank uint16
			if opcode == OpQueueRanking && len(payload) >= 2 {
				rank = binary.LittleEndian.Uint16(payload[0:2])
			} else if opcode == OpQueueRank && len(payload) >= 4 {
				r32 := binary.LittleEndian.Uint32(payload[0:4])
				if r32 > 0xFFFF {
					rank = 0xFFFF
				} else {
					rank = uint16(r32)
				}
			}
			if cb.OnQueued != nil {
				cb.OnQueued(remoteUserHash, hasRemoteUserHash, rank)
			}
			// Peer placed us in its upload queue; wait briefly for an immediate slot or clean EOF,
			// then rely on our registered inbound TCP callback when our turn reaches the front.
			if !inUploadQueue {
				inUploadQueue = true
				extended := time.Now().Add(25 * time.Second)
				if extended.Before(queueDeadline) {
					queueDeadline = extended
				}
			}
			if time.Now().After(queueDeadline) {
				return errors.New("ed2k peer upload queue wait timed out")
			}
			continue
		}
		if (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpCancelTransfer {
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
		partErr := downloadPartBlocksWithCallbacks(ctx, conn, cb, totalParts, blocks)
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
	start           int64
	expectedTarget  int64
	compressedTotal int
	buf             bytes.Buffer
}

type blockRecvState struct {
	start      int64
	cursor     int64
	end        int64
	compressed bool
}

func acceptRawSubBlock(states []*blockRecvState, start, end int64) bool {
	if end <= start {
		return false
	}
	for _, bs := range states {
		if !bs.compressed && bs.cursor == start && end <= bs.end {
			bs.cursor = end
			return true
		}
	}
	return false
}

func downloadPartBlocks(ctx context.Context, conn net.Conn, fileHash [16]byte, blocks []BlockRange, onBlockData func(offset int64, data []byte) error) error {
	return downloadPartBlocksWithCallbacks(ctx, conn, PeerCallbacks{FileHash: fileHash, OnBlockData: onBlockData}, 0, blocks)
}

func downloadPartBlocksWithCallbacks(ctx context.Context, conn net.Conn, cb PeerCallbacks, totalParts int, blocks []BlockRange) error {
	fileHash := cb.FileHash
	onBlockData := cb.OnBlockData

	validBlocks := make([]BlockRange, 0, len(blocks))
	var totalRemaining int64
	for _, b := range blocks {
		if b.End > b.Start {
			validBlocks = append(validBlocks, b)
			totalRemaining += b.End - b.Start
		}
	}
	if len(validBlocks) == 0 {
		return nil
	}

	const maxInFlight = 3
	nextIdx := 0
	inFlight := make([]*blockRecvState, 0, maxInFlight)
	byStart := make(map[int64]*blockRecvState, maxInFlight)
	compStreams := make(map[int64]*compressedBlockState)

	enqueueBlocks := func(maxToSend int) error {
		availSlots := maxInFlight - len(inFlight)
		if maxToSend > availSlots {
			maxToSend = availSlots
		}
		remBlocks := len(validBlocks) - nextIdx
		if maxToSend > remBlocks {
			maxToSend = remBlocks
		}
		if maxToSend <= 0 {
			return nil
		}
		batch := validBlocks[nextIdx : nextIdx+maxToSend]
		if err := sendRequestParts(conn, fileHash, batch); err != nil {
			return err
		}
		for _, b := range batch {
			bs := &blockRecvState{start: b.Start, cursor: b.Start, end: b.End}
			inFlight = append(inFlight, bs)
			byStart[b.Start] = bs
		}
		nextIdx += maxToSend
		return nil
	}

	pruneAndRefill := func() error {
		kept := inFlight[:0]
		for _, bs := range inFlight {
			if bs.cursor >= bs.end {
				delete(byStart, bs.start)
				continue
			}
			kept = append(kept, bs)
		}
		inFlight = kept
		// Sliding-window pipeline (matches eMule DownloadClient.cpp::SendBlockRequests):
		// refill whenever in-flight blocks drop to <= 1 so the link stays saturated without RTT stalls.
		if len(inFlight) <= 1 && nextIdx < len(validBlocks) {
			return enqueueBlocks(maxInFlight - len(inFlight))
		}
		return nil
	}

	if err := enqueueBlocks(maxInFlight); err != nil {
		return err
	}

	progressDeadline := time.Now().Add(25 * time.Second)
	ignoredPackets := 0

	for totalRemaining > 0 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = conn.SetDeadline(progressDeadline)
		proto, opcode, payload, err := ReadPacket(conn)
		if err != nil {
			return err
		}
		switch {
		case (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpSendingPart && len(payload) >= 24:
			var h [16]byte
			copy(h[:], payload[:16])
			if h != fileHash {
				ignoredPackets++
				if ignoredPackets > 64 {
					return errors.New("excessive unrelated packets during ed2k block transfer")
				}
				continue
			}
			start := int64(binary.LittleEndian.Uint32(payload[16:20]))
			end := int64(binary.LittleEndian.Uint32(payload[20:24]))
			data := payload[24:]
			if end <= start || int64(len(data)) != end-start {
				return errors.New("malformed OP_SENDINGPART range")
			}
			if !acceptRawSubBlock(inFlight, start, end) {
				return errors.New("out-of-bounds or duplicate OP_SENDINGPART range")
			}
			if err := onBlockData(start, data); err != nil {
				return err
			}
			if cb.OnProgress != nil {
				cb.OnProgress()
			}
			totalRemaining -= int64(len(data))
			progressDeadline = time.Now().Add(25 * time.Second)
			ignoredPackets = 0
			if err := pruneAndRefill(); err != nil {
				return err
			}

		case proto == ProtoEMule && opcode == OpSendingPartI64 && len(payload) >= 32:
			var h [16]byte
			copy(h[:], payload[:16])
			if h != fileHash {
				ignoredPackets++
				if ignoredPackets > 64 {
					return errors.New("excessive unrelated packets during ed2k block transfer")
				}
				continue
			}
			start := int64(binary.LittleEndian.Uint64(payload[16:24]))
			end := int64(binary.LittleEndian.Uint64(payload[24:32]))
			data := payload[32:]
			if end <= start || int64(len(data)) != end-start || start < 0 || end < 0 {
				return errors.New("malformed OP_SENDINGPART_I64 range")
			}
			if !acceptRawSubBlock(inFlight, start, end) {
				return errors.New("out-of-bounds or duplicate OP_SENDINGPART_I64 range")
			}
			if err := onBlockData(start, data); err != nil {
				return err
			}
			if cb.OnProgress != nil {
				cb.OnProgress()
			}
			totalRemaining -= int64(len(data))
			progressDeadline = time.Now().Add(25 * time.Second)
			ignoredPackets = 0
			if err := pruneAndRefill(); err != nil {
				return err
			}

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
					ignoredPackets++
					if ignoredPackets > 64 {
						return errors.New("excessive unrelated packets during ed2k block transfer")
					}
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
					ignoredPackets++
					if ignoredPackets > 64 {
						return errors.New("excessive unrelated packets during ed2k block transfer")
					}
					continue
				}
				rawStart := binary.LittleEndian.Uint64(payload[16:24])
				if rawStart > uint64(maxED2KFileSize) {
					return errors.New("out-of-range OP_COMPRESSEDPART_I64 start offset")
				}
				start = int64(rawStart)
				compSize = binary.LittleEndian.Uint32(payload[24:28])
				chunk = payload[28:]
			}
			bs := byStart[start]
			if bs == nil || bs.cursor != bs.start {
				return errors.New("unexpected or duplicate compressed block start offset")
			}
			st := compStreams[start]
			if st == nil {
				targetSpan := bs.end - bs.start
				if targetSpan <= 0 || compSize == 0 || compSize > MaxPacketBytes {
					return errors.New("invalid compressed block header")
				}
				bs.compressed = true
				st = &compressedBlockState{
					start:           start,
					expectedTarget:  targetSpan,
					compressedTotal: int(compSize),
				}
				compStreams[start] = st
			} else if int(compSize) != st.compressedTotal {
				return errors.New("inconsistent OP_COMPRESSEDPART total size")
			}
			if len(chunk) == 0 || st.buf.Len()+len(chunk) > st.compressedTotal {
				return errors.New("overflowing OP_COMPRESSEDPART stream")
			}
			st.buf.Write(chunk)
			if cb.OnProgress != nil {
				cb.OnProgress()
			}
			progressDeadline = time.Now().Add(25 * time.Second)
			ignoredPackets = 0
			if st.buf.Len() == st.compressedTotal {
				zr, zErr := zlib.NewReader(bytes.NewReader(st.buf.Bytes()))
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
				bs.cursor = bs.end
				totalRemaining -= int64(len(raw))
				delete(compStreams, start)
				if err := pruneAndRefill(); err != nil {
					return err
				}
			}

		case proto == ProtoEMule && (opcode == OpAnswerSources || opcode == OpAnswerSources2):
			deliverSXSources(cb, payload, opcode == OpAnswerSources2)

		case (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpFileReqAnsNoFil:
			if len(payload) < 16 || bytes.Equal(payload[:16], fileHash[:]) {
				if cb.OnNoFile != nil {
					cb.OnNoFile()
				}
				return errors.New("peer does not share requested ed2k file")
			}

		case (proto == ProtoEDonkey || proto == ProtoEMule) && (opcode == OpOutOfPartReqs || opcode == OpCancelTransfer):
			return errors.New("peer ended block transfer")

		default:
			if handleBiDirectionalPeerReq(conn, proto, opcode, payload, cb, totalParts) {
				continue
			}
			ignoredPackets++
			if ignoredPackets > 64 {
				return errors.New("excessive non-data packets during ed2k block transfer")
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

func writeEMuleInfoAnswer(conn net.Conn) {
	var reply bytes.Buffer
	reply.WriteByte(0x50)
	reply.WriteByte(0x01)
	_ = binary.Write(&reply, binary.LittleEndian, uint32(0))
	_ = WritePacket(conn, ProtoEMule, OpEMuleInfoAnswer, reply.Bytes())
}

func parsePeerFileStatus(payload []byte, fileHash [16]byte, totalParts int) ([]bool, bool) {
	if len(payload) < 18 {
		return nil, false
	}
	var h [16]byte
	copy(h[:], payload[:16])
	if h != fileHash {
		return nil, false
	}
	partCount := int(binary.LittleEndian.Uint16(payload[16:18]))
	if partCount == 0 {
		return nil, true
	}
	bm := make([]bool, totalParts)
	rawBits := payload[18:]
	for i := range totalParts {
		byteIdx := i / 8
		if byteIdx < len(rawBits) && (rawBits[byteIdx]&(1<<uint(i%8))) != 0 {
			bm[i] = true
		}
	}
	return bm, true
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
