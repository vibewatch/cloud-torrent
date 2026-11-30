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

// ServePeerConn handles an inbound eD2K/eMule TCP peer connection, serving
// file status, MD4 part hashsets, source exchange, and requested sub-blocks.
func ServePeerConn(conn net.Conn, userHash [16]byte, listenPort uint16, lookup LookupSharedFile, onUpload func(hash [16]byte, n int64)) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(60 * time.Second))

	var activeHash [16]byte
	for {
		proto, opcode, payload, err := ReadPacket(conn)
		if err != nil {
			return
		}
		_ = conn.SetDeadline(time.Now().Add(60 * time.Second))

		switch {
		case proto == ProtoEDonkey && opcode == OpHello:
			_ = WritePacket(conn, ProtoEDonkey, OpHelloAnswer, buildHelloPayload(userHash, listenPort, false))

		case proto == ProtoEMule && opcode == OpEMuleInfo:
			var reply bytes.Buffer
			reply.WriteByte(0x50) // version
			reply.WriteByte(0x01) // protocol rev
			_ = binary.Write(&reply, binary.LittleEndian, uint32(0))
			_ = WritePacket(conn, ProtoEMule, OpEMuleInfoAnswer, reply.Bytes())

		case proto == ProtoEDonkey && opcode == OpRequestFileName && len(payload) >= 16:
			var h [16]byte
			copy(h[:], payload[:16])
			sf := lookup(h)
			if sf == nil {
				_ = WritePacket(conn, ProtoEDonkey, OpFileReqAnsNoFil, h[:])
				continue
			}
			activeHash = h
			var ans bytes.Buffer
			ans.Write(h[:])
			_ = binary.Write(&ans, binary.LittleEndian, uint16(len(sf.Name)))
			ans.WriteString(sf.Name)
			_ = WritePacket(conn, ProtoEDonkey, OpReqFileNameAns, ans.Bytes())

		case proto == ProtoEDonkey && opcode == OpSetReqFileID && len(payload) >= 16:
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

		case proto == ProtoEDonkey && opcode == OpHashSetRequest && len(payload) >= 16:
			var h [16]byte
			copy(h[:], payload[:16])
			sf := lookup(h)
			if sf == nil {
				_ = WritePacket(conn, ProtoEDonkey, OpFileReqAnsNoFil, h[:])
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

		case proto == ProtoEMule && (opcode == OpRequestSources || opcode == OpRequestSources2) && len(payload) >= 16:
			var h [16]byte
			copy(h[:], payload[:16])
			sf := lookup(h)
			if sf == nil || len(sf.Sources) == 0 {
				continue
			}
			var sx bytes.Buffer
			sx.Write(h[:])
			var encoded [][]byte
			for _, src := range sf.Sources {
				ip4, port, ok := splitIPv4HostPort(src)
				if !ok {
					continue
				}
				var item [12]byte
				copy(item[0:4], ip4)
				binary.LittleEndian.PutUint16(item[4:6], port)
				encoded = append(encoded, item[:])
			}
			if len(encoded) > 0 {
				_ = binary.Write(&sx, binary.LittleEndian, uint16(len(encoded)))
				for _, item := range encoded {
					sx.Write(item)
				}
				_ = WritePacket(conn, ProtoEMule, OpAnswerSources, sx.Bytes())
			}

		case proto == ProtoEDonkey && opcode == OpStartUploadReq:
			h := activeHash
			if len(payload) >= 16 {
				copy(h[:], payload[:16])
			}
			if lookup(h) == nil {
				_ = WritePacket(conn, ProtoEDonkey, OpFileReqAnsNoFil, h[:])
				continue
			}
			_ = WritePacket(conn, ProtoEDonkey, OpAcceptUploadReq, nil)

		case proto == ProtoEDonkey && opcode == OpRequestParts && len(payload) >= 40:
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

		case proto == ProtoEDonkey && opcode == OpCancelTransfer:
			return
		}
	}
}

func serveRequestedBlocks(conn net.Conn, sf *SharedFile, starts, ends [3]int64, i64 bool, onUpload func(hash [16]byte, n int64)) bool {
	for i := range 3 {
		s, e := starts[i], ends[i]
		if e <= s || s < 0 || e > sf.Size || e-s > MaxPacketBytes {
			continue
		}
		data := make([]byte, e-s)
		if _, err := sf.Reader.ReadAt(data, s); err != nil {
			return false
		}
		if sf.Compress && !i64 {
			var zbuf bytes.Buffer
			zw := zlib.NewWriter(&zbuf)
			_, _ = zw.Write(data)
			_ = zw.Close()
			comp := zbuf.Bytes()
			// Split into <= 10 KiB chunks to exercise real multi-packet OP_COMPRESSEDPART framing!
			const maxChunk = 10240
			for off := 0; off < len(comp); off += maxChunk {
				chunk := comp[off:min(off+maxChunk, len(comp))]
				var pkt bytes.Buffer
				pkt.Write(sf.Hash[:])
				_ = binary.Write(&pkt, binary.LittleEndian, uint32(s))
				_ = binary.Write(&pkt, binary.LittleEndian, uint32(len(comp)))
				pkt.Write(chunk)
				if err := WritePacket(conn, ProtoEMule, OpCompressedPart, pkt.Bytes()); err != nil {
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
			var kw string
			if len(payload) >= 3 && payload[0] == 0x01 {
				kLen := int(binary.LittleEndian.Uint16(payload[1:3]))
				if 3+kLen <= len(payload) {
					kw = strings.ToLower(strings.TrimSpace(string(payload[3 : 3+kLen])))
				}
			}
			var matched []IndexEntry
			for _, ent := range entries {
				if kw == "" || strings.Contains(strings.ToLower(ent.Name), kw) {
					matched = append(matched, ent)
				}
			}
			var res bytes.Buffer
			_ = binary.Write(&res, binary.LittleEndian, uint32(len(matched)))
			for _, m := range matched {
				res.Write(m.Hash[:])
				_ = binary.Write(&res, binary.LittleEndian, uint32(0x05040302))
				_ = binary.Write(&res, binary.LittleEndian, uint16(4662))
				tagCount := uint32(4)
				if m.Size >= 1<<32 {
					tagCount = 5
				}
				_ = binary.Write(&res, binary.LittleEndian, tagCount)
				WriteTagString(&res, FTFileName, m.Name)
				WriteTagUint32(&res, FTFileSize, uint32(uint64(m.Size)&0xFFFFFFFF))
				if m.Size >= 1<<32 {
					WriteTagUint32(&res, FTFileSizeHi, uint32(uint64(m.Size)>>32))
				}
				WriteTagUint32(&res, FTSources, uint32(m.Sources))
				WriteTagUint32(&res, FTCompleteSources, uint32(m.CompleteSources))
			}
			_ = WritePacket(conn, ProtoEDonkey, OpSearchResults, res.Bytes())
		}
	}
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
