package ed2k

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// SharedFile describes a locally verified eD2K file available to serve to peers.
type SharedFile struct {
	Name       string
	Size       int64
	Hash       [16]byte
	PartHashes [][16]byte
	Reader     io.ReaderAt
	Sources    []string
	Compress   bool // when true, send OP_COMPRESSEDPART instead of OP_SENDINGPART
}

// LookupSharedFile resolves a 16-byte eD2K file hash to a SharedFile (or nil if not shared).
type LookupSharedFile func(hash [16]byte) *SharedFile

// PeerServerOptions configures inbound eD2K peer handling, including optional
// LowID/KAD/queued-upload callback handoff to active downloads.
type PeerServerOptions struct {
	ClientID           uint32
	UDPPort            uint16
	Lookup             LookupSharedFile
	OnUpload           func(hash [16]byte, n int64)
	OnCallbackPeer     func(conn net.Conn, remoteUserHash [16]byte) bool
	OnUploadAccepted   func(conn net.Conn, remoteUserHash [16]byte) bool
	OnKadFWTCPCheckAck func()
}

// ServePeerConn handles an inbound eD2K/eMule TCP peer connection, serving
// file status, MD4 part hashsets, source exchange, and requested sub-blocks.
func ServePeerConn(conn net.Conn, userHash [16]byte, listenPort uint16, lookup LookupSharedFile, onUpload func(hash [16]byte, n int64)) {
	ServePeerConnWithOptions(conn, userHash, listenPort, PeerServerOptions{
		Lookup:   lookup,
		OnUpload: onUpload,
	})
}

func parseHelloUserHash(payload []byte, opcode byte) ([16]byte, bool) {
	if opcode == OpHello {
		if len(payload) < 17 || payload[0] != 16 {
			return [16]byte{}, false
		}
		payload = payload[1:]
	}
	if len(payload) < 16 {
		return [16]byte{}, false
	}
	return [16]byte(payload[:16]), true
}

// ServePeerConnWithOptions handles an inbound eD2K/eMule TCP peer connection with
// transparent plaintext/RC4-obfuscated detection and optional callback handoff.
func ServePeerConnWithOptions(rawConn net.Conn, userHash [16]byte, listenPort uint16, opts PeerServerOptions) {
	_ = rawConn.SetDeadline(time.Now().Add(20 * time.Second))
	conn, _, err := AcceptMaybeObfuscated(rawConn, userHash)
	if err != nil {
		_ = rawConn.Close()
		return
	}
	handedOff := false
	defer func() {
		if !handedOff {
			_ = conn.Close()
		}
	}()
	_ = conn.SetDeadline(time.Now().Add(60 * time.Second))

	lookup := opts.Lookup
	if lookup == nil {
		lookup = func([16]byte) *SharedFile { return nil }
	}
	onUpload := opts.OnUpload

	var activeHash [16]byte
	var remoteHash [16]byte
	for {
		proto, opcode, payload, err := ReadPacket(conn)
		if err != nil {
			return
		}
		_ = conn.SetDeadline(time.Now().Add(60 * time.Second))

		switch {
		case proto == ProtoEDonkey && opcode == OpHello:
			var ok bool
			if remoteHash, ok = parseHelloUserHash(payload, opcode); !ok {
				return
			}
			if err := WritePacket(conn, ProtoEDonkey, OpHelloAnswer, buildHelloPayload(userHash, opts.ClientID, listenPort, opts.UDPPort, false)); err != nil {
				return
			}
			if opts.OnCallbackPeer != nil && opts.OnCallbackPeer(conn, remoteHash) {
				handedOff = true
				return
			}

		case (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpAcceptUploadReq:
			if opts.OnUploadAccepted != nil && opts.OnUploadAccepted(conn, remoteHash) {
				handedOff = true
				return
			}

		case proto == ProtoEMule && opcode == OpEMuleInfo:
			var reply bytes.Buffer
			reply.WriteByte(0x50) // version
			reply.WriteByte(0x01) // protocol rev
			_ = binary.Write(&reply, binary.LittleEndian, uint32(0))
			_ = WritePacket(conn, ProtoEMule, OpEMuleInfoAnswer, reply.Bytes())

		case (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpRequestFileName && len(payload) >= 16:
			var h [16]byte
			copy(h[:], payload[:16])
			sf := lookup(h)
			if sf == nil {
				_ = WritePacket(conn, ProtoEDonkey, OpFileReqAnsNoFil, h[:])
				continue
			}
			activeHash = h
			name := sf.Name
			if len(name) > 4096 {
				name = truncateFilenameUTF8(name, 4096)
			}
			var ans bytes.Buffer
			ans.Write(h[:])
			_ = binary.Write(&ans, binary.LittleEndian, uint16(len(name)))
			ans.WriteString(name)
			_ = WritePacket(conn, ProtoEDonkey, OpReqFileNameAns, ans.Bytes())

		case (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpSetReqFileID && len(payload) >= 16:
			var h [16]byte
			copy(h[:], payload[:16])
			sf := lookup(h)
			if sf == nil {
				_ = WritePacket(conn, ProtoEDonkey, OpFileReqAnsNoFil, h[:])
				continue
			}
			activeHash = h
			// Complete seed sends partCount = 0 in OP_FILESTATUS per eD2K spec!
			var st bytes.Buffer
			st.Write(h[:])
			_ = binary.Write(&st, binary.LittleEndian, uint16(0))
			_ = WritePacket(conn, ProtoEDonkey, OpFileStatus, st.Bytes())

		case (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpHashSetRequest && len(payload) >= 16:
			var h [16]byte
			copy(h[:], payload[:16])
			sf := lookup(h)
			if sf == nil {
				_ = WritePacket(conn, ProtoEDonkey, OpFileReqAnsNoFil, h[:])
				continue
			}
			if sf.Size >= PartSize && len(sf.PartHashes) != DataPartCount(sf.Size) {
				continue
			}
			wireHashes := WireHashesFromDataParts(sf.Size, sf.PartHashes)
			var hs bytes.Buffer
			hs.Write(h[:])
			_ = binary.Write(&hs, binary.LittleEndian, uint16(len(wireHashes)))
			for _, ph := range wireHashes {
				hs.Write(ph[:])
			}
			_ = WritePacket(conn, ProtoEDonkey, OpHashSetAnswer, hs.Bytes())

		case proto == ProtoEMule && (opcode == OpRequestSources || opcode == OpRequestSources2):
			var h [16]byte
			version := byte(1)
			if opcode == OpRequestSources2 {
				if len(payload) < 19 || payload[0] == 0 {
					continue
				}
				version = min(payload[0], 4)
				copy(h[:], payload[3:19])
			} else {
				if len(payload) < 16 {
					continue
				}
				copy(h[:], payload[:16])
			}
			sf := lookup(h)
			if sf == nil || len(sf.Sources) == 0 {
				continue
			}
			var encoded [][]byte
			for _, src := range sf.Sources {
				if len(encoded) >= 64 {
					break
				}
				ip4, port, ok := splitIPv4HostPort(src)
				if !ok || ip4[0] == 0 || ip4[0] >= 224 || (version < 3 && ip4[3] == 0) {
					continue
				}
				var item [29]byte
				copy(item[0:4], ip4)
				if version >= 3 {
					binary.LittleEndian.PutUint32(item[:4], binary.BigEndian.Uint32(ip4))
				}
				binary.LittleEndian.PutUint16(item[4:6], port)
				size := 12
				if version >= 2 {
					size = 28 // No known user hash for an address-only source.
				}
				if version == 4 {
					size++
				}
				encoded = append(encoded, item[:size])
			}
			if len(encoded) > 0 {
				var out bytes.Buffer
				if opcode == OpRequestSources2 {
					out.WriteByte(version)
				}
				out.Write(h[:])
				_ = binary.Write(&out, binary.LittleEndian, uint16(len(encoded)))
				for _, item := range encoded {
					out.Write(item)
				}
				if opcode == OpRequestSources2 {
					_ = WritePacket(conn, ProtoEMule, OpAnswerSources2, out.Bytes())
				} else {
					_ = WritePacket(conn, ProtoEMule, OpAnswerSources, out.Bytes())
				}
			}

		case proto == ProtoEMule && opcode == OpKadFWTCPCheckAck:
			if opts.OnKadFWTCPCheckAck != nil {
				opts.OnKadFWTCPCheckAck()
			}

		case (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpStartUploadReq:
			h := activeHash
			if len(payload) >= 16 {
				copy(h[:], payload[:16])
			}
			if lookup(h) == nil {
				_ = WritePacket(conn, ProtoEDonkey, OpFileReqAnsNoFil, h[:])
				continue
			}
			_ = WritePacket(conn, ProtoEDonkey, OpAcceptUploadReq, nil)

		case (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpRequestParts && len(payload) >= 40:
			var h [16]byte
			copy(h[:], payload[:16])
			sf := lookup(h)
			if sf == nil {
				_ = WritePacket(conn, ProtoEDonkey, OpFileReqAnsNoFil, h[:])
				continue
			}
			var starts, ends [3]int64
			for i := range 3 {
				starts[i] = int64(binary.LittleEndian.Uint32(payload[16+i*4 : 20+i*4]))
				ends[i] = int64(binary.LittleEndian.Uint32(payload[28+i*4 : 32+i*4]))
			}
			if !serveRequestedBlocks(conn, sf, starts, ends, false, onUpload) {
				return
			}

		case proto == ProtoEMule && opcode == OpRequestPartsI64 && len(payload) >= 64:
			var h [16]byte
			copy(h[:], payload[:16])
			sf := lookup(h)
			if sf == nil {
				_ = WritePacket(conn, ProtoEDonkey, OpFileReqAnsNoFil, h[:])
				continue
			}
			var starts, ends [3]int64
			for i := range 3 {
				starts[i] = int64(binary.LittleEndian.Uint64(payload[16+i*8 : 24+i*8]))
				ends[i] = int64(binary.LittleEndian.Uint64(payload[40+i*8 : 48+i*8]))
			}
			if !serveRequestedBlocks(conn, sf, starts, ends, true, onUpload) {
				return
			}

		case (proto == ProtoEDonkey || proto == ProtoEMule) && opcode == OpCancelTransfer:
			return
		}
	}
}

func serveRequestedBlocks(conn net.Conn, sf *SharedFile, starts, ends [3]int64, i64 bool, onUpload func(hash [16]byte, n int64)) bool {
	if sf == nil || sf.Reader == nil {
		return false
	}
	for i := range 3 {
		s, e := starts[i], ends[i]
		if e <= s || s < 0 || e > sf.Size || e-s > 1<<20 {
			continue
		}
		data := make([]byte, e-s)
		if _, err := sf.Reader.ReadAt(data, s); err != nil {
			return false
		}
		if sf.Compress {
			var zbuf bytes.Buffer
			zw := zlib.NewWriter(&zbuf)
			_, _ = zw.Write(data)
			_ = zw.Close()
			comp := zbuf.Bytes()
			use64 := i64 || e >= 1<<32
			// Split into <= 10 KiB chunks to exercise real multi-packet OP_COMPRESSEDPART framing!
			const maxChunk = 10240
			for off := 0; off < len(comp); off += maxChunk {
				chunk := comp[off:min(off+maxChunk, len(comp))]
				var pkt bytes.Buffer
				pkt.Write(sf.Hash[:])
				op := OpCompressedPart
				if use64 {
					op = OpCompressedPart64
					_ = binary.Write(&pkt, binary.LittleEndian, uint64(s))
				} else {
					_ = binary.Write(&pkt, binary.LittleEndian, uint32(s))
				}
				_ = binary.Write(&pkt, binary.LittleEndian, uint32(len(comp)))
				pkt.Write(chunk)
				if err := WritePacket(conn, ProtoEMule, op, pkt.Bytes()); err != nil {
					return false
				}
			}
		} else if i64 || e >= 1<<32 {
			var pkt bytes.Buffer
			pkt.Write(sf.Hash[:])
			_ = binary.Write(&pkt, binary.LittleEndian, uint64(s))
			_ = binary.Write(&pkt, binary.LittleEndian, uint64(e))
			pkt.Write(data)
			if err := WritePacket(conn, ProtoEMule, OpSendingPartI64, pkt.Bytes()); err != nil {
				return false
			}
		} else {
			var pkt bytes.Buffer
			pkt.Write(sf.Hash[:])
			_ = binary.Write(&pkt, binary.LittleEndian, uint32(s))
			_ = binary.Write(&pkt, binary.LittleEndian, uint32(e))
			pkt.Write(data)
			if err := WritePacket(conn, ProtoEDonkey, OpSendingPart, pkt.Bytes()); err != nil {
				return false
			}
		}
		if onUpload != nil {
			onUpload(sf.Hash, int64(len(data)))
		}
	}
	return true
}

// IndexEntry describes a file indexed on a mock/embedded eD2K server.
type IndexEntry struct {
	SearchFile
	Peers []string
}

// ServeServerConn speaks the eD2K server TCP protocol (OP_LOGINREQUEST, OP_GETSOURCES, OP_SEARCHREQUEST).
func ServeServerConn(conn net.Conn, entries []IndexEntry) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))

	for {
		proto, opcode, payload, err := ReadPacket(conn)
		if err != nil {
			return
		}
		if proto != ProtoEDonkey {
			continue
		}
		switch opcode {
		case OpLoginRequest:
			var idPkt [8]byte
			binary.LittleEndian.PutUint32(idPkt[0:4], 0x05040302) // HighID
			binary.LittleEndian.PutUint32(idPkt[4:8], SrvCapZlib|SrvCapNewTags|SrvCapUnicode|SrvCapLargeFiles)
			_ = WritePacket(conn, ProtoEDonkey, OpIDChange, idPkt[:])

		case OpGetSources:
			if len(payload) < 16 {
				continue
			}
			var h [16]byte
			copy(h[:], payload[:16])
			for _, ent := range entries {
				if ent.Hash != h {
					continue
				}
				var out bytes.Buffer
				out.Write(h[:])
				var validPeers [][6]byte
				for _, p := range ent.Peers {
					ip4, port, ok := splitIPv4HostPort(p)
					if !ok {
						continue
					}
					var raw [6]byte
					copy(raw[0:4], ip4)
					binary.LittleEndian.PutUint16(raw[4:6], port)
					validPeers = append(validPeers, raw)
				}
				out.WriteByte(byte(len(validPeers)))
				for _, raw := range validPeers {
					out.Write(raw[:])
				}
				_ = WritePacket(conn, ProtoEDonkey, OpFoundSources, out.Bytes())
			}

		case OpSearchRequest:
			r := bytes.NewReader(payload)
			eval := parseSearchExpr(r)
			var matched []IndexEntry
			for _, ent := range entries {
				if eval == nil || eval(strings.ToLower(ent.Name)) {
					matched = append(matched, ent)
				}
			}
			var res bytes.Buffer
			_ = binary.Write(&res, binary.LittleEndian, uint32(len(matched)))
			for _, m := range matched {
				res.Write(m.Hash[:])
				var srcIP [4]byte
				var srcPort uint16
				if len(m.Peers) > 0 {
					if ip4, p, ok := splitIPv4HostPort(m.Peers[0]); ok {
						copy(srcIP[:], ip4)
						srcPort = p
					}
				}
				res.Write(srcIP[:])
				_ = binary.Write(&res, binary.LittleEndian, srcPort)
				tagCount := uint32(4)
				if m.Size >= 1<<32 {
					tagCount++
				}
				if m.FileType != "" {
					tagCount++
				}
				_ = binary.Write(&res, binary.LittleEndian, tagCount)
				WriteTagString(&res, FTFileName, m.Name)
				WriteTagUint32(&res, FTFileSize, uint32(uint64(m.Size)&0xFFFFFFFF))
				if m.Size >= 1<<32 {
					WriteTagUint32(&res, FTFileSizeHi, uint32(uint64(m.Size)>>32))
				}
				if m.FileType != "" {
					WriteTagString(&res, FTFileType, m.FileType)
				}
				WriteTagUint32(&res, FTSources, uint32(m.Sources))
				WriteTagUint32(&res, FTCompleteSources, uint32(m.CompleteSources))
			}
			_ = WritePacket(conn, ProtoEDonkey, OpSearchResults, res.Bytes())
		}
	}
}

func parseSearchExpr(r *bytes.Reader) func(lowerName string) bool {
	return parseSearchExprDepth(r, 0)
}

func parseSearchExprDepth(r *bytes.Reader, depth int) func(lowerName string) bool {
	if depth > 32 {
		return nil
	}
	op, err := r.ReadByte()
	if err != nil {
		return nil
	}
	switch op {
	case 0x00:
		boolOp, err := r.ReadByte()
		if err != nil {
			return nil
		}
		left := parseSearchExprDepth(r, depth+1)
		right := parseSearchExprDepth(r, depth+1)
		if left == nil || right == nil {
			return nil
		}
		switch boolOp {
		case 0x00: // AND
			return func(s string) bool { return left(s) && right(s) }
		case 0x01: // OR
			return func(s string) bool { return left(s) || right(s) }
		case 0x02: // NOT
			return func(s string) bool { return left(s) && !right(s) }
		}
	case 0x01:
		var kLen uint16
		if err := binary.Read(r, binary.LittleEndian, &kLen); err != nil || int(kLen) > r.Len() {
			return nil
		}
		buf := make([]byte, kLen)
		_, _ = io.ReadFull(r, buf)
		tokens := strings.Fields(strings.ToLower(string(buf)))
		return func(s string) bool {
			for _, tok := range tokens {
				if !strings.Contains(s, tok) {
					return false
				}
			}
			return true
		}
	}
	return nil
}

func splitIPv4HostPort(addr string) ([]byte, uint16, bool) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, 0, false
	}
	ip := net.ParseIP(host).To4()
	port, pErr := strconv.Atoi(portStr)
	if ip == nil || pErr != nil || port < 1 || port > 65535 {
		return nil, 0, false
	}
	return ip, uint16(port), true
}
