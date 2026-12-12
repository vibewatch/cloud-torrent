package ed2k

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
)

// Protocol framing identifiers.
const (
	ProtoEDonkey   byte = 0xE3
	ProtoPacked    byte = 0xD4
	ProtoEMule     byte = 0xC5
	ProtoKad       byte = 0xE4
	ProtoKadPacked byte = 0xE5

	MaxPacketBytes   = 2 << 20 // 2 MiB wire cap
	MaxInflatedBytes = 4 << 20 // 4 MiB decompressed cap
)

// Server & Peer TCP/UDP opcodes (official eDonkey2000 + eMule specification).
const (
	// Client <-> Server TCP (ProtoEDonkey 0xE3)
	OpLoginRequest      byte = 0x01 // Same byte as OpHello on peer connections
	OpReject            byte = 0x05
	OpGetServerList     byte = 0x14
	OpSearchRequest     byte = 0x16
	OpGetSources        byte = 0x19
	OpCallbackRequest   byte = 0x1C
	OpGetSourcesObfu    byte = 0x23
	OpServerList        byte = 0x32
	OpSearchResults     byte = 0x33
	OpServerStatus      byte = 0x34
	OpCallbackRequested byte = 0x35
	OpCallbackFail      byte = 0x36
	OpServerMessage     byte = 0x38
	OpIDChange          byte = 0x40
	OpServerIdent       byte = 0x41
	OpFoundSources      byte = 0x42
	OpFoundSourcesObf   byte = 0x44

	// Client <-> Server UDP (ProtoEDonkey 0xE3)
	OpGlobGetSources2  byte = 0x94
	OpGlobServStatReq  byte = 0x96
	OpGlobServStatRes  byte = 0x97
	OpGlobGetSources   byte = 0x9A
	OpGlobFoundSources byte = 0x9B

	// Kademlia v2 UDP (ProtoKad 0xE4 / ProtoKadPacked 0xE5)
	OpKad2BootstrapReq    byte = 0x01
	OpKad2BootstrapRes    byte = 0x09
	OpKad2HelloReq        byte = 0x11
	OpKad2HelloRes        byte = 0x19
	OpKad2Req             byte = 0x21
	OpKad2HelloResAck     byte = 0x22
	OpKad2Res             byte = 0x29
	OpKad2SearchKeyReq    byte = 0x33
	OpKad2SearchSourceReq byte = 0x34
	OpKad2SearchRes       byte = 0x3B
	OpKad2FirewalledReq   byte = 0x50
	OpKadCallbackReq      byte = 0x52
	OpKad2Firewalled2Req  byte = 0x53
	OpKad2FirewalledRes   byte = 0x58
	OpKad2FirewalledAck   byte = 0x59
	OpKad2Ping            byte = 0x60
	OpKad2Pong            byte = 0x61

	// Client <-> Client Peer TCP (ProtoEDonkey 0xE3)
	OpHello            byte = 0x01
	OpSendingPart      byte = 0x46
	OpRequestParts     byte = 0x47
	OpFileReqAnsNoFil  byte = 0x48
	OpEndOfDownload    byte = 0x49
	OpHelloAnswer      byte = 0x4C
	OpChangeClientID   byte = 0x4D
	OpMessage          byte = 0x4E
	OpSetReqFileID     byte = 0x4F
	OpFileStatus       byte = 0x50
	OpHashSetRequest   byte = 0x51
	OpHashSetAnswer    byte = 0x52
	OpStartUploadReq   byte = 0x54
	OpAcceptUploadReq  byte = 0x55
	OpCancelTransfer   byte = 0x56
	OpOutOfPartReqs    byte = 0x57
	OpRequestFileName  byte = 0x58
	OpReqFileNameAns   byte = 0x59
	OpQueueRank        byte = 0x5C

	// Client <-> Client Extended TCP (ProtoEMule 0xC5)
	OpEMuleInfo        byte = 0x01
	OpEMuleInfoAnswer  byte = 0x02
	OpCompressedPart   byte = 0x40
	OpQueueRanking     byte = 0x60
	OpRequestSources   byte = 0x81
	OpAnswerSources    byte = 0x82
	OpRequestSources2   byte = 0x83
	OpAnswerSources2    byte = 0x84
	OpReaskFilePing     byte = 0x90 // UDP: [16B fileHash]
	OpReaskAck          byte = 0x91 // UDP: [uint16 queueRank] or [partStatus][uint16 queueRank]
	OpFileNotFound      byte = 0x92 // UDP: empty
	OpQueueFull         byte = 0x93 // UDP: empty
	OpDirectCallbackReq byte = 0x95 // UDP: [uint16 tcpPort][16B userHash][byte cryptOpts]
	OpCompressedPart64  byte = 0xA1 // Official eMule OP_COMPRESSEDPART_I64
	OpSendingPartI64    byte = 0xA2 // Official eMule OP_SENDINGPART_I64
	OpRequestPartsI64   byte = 0xA3 // Official eMule OP_REQUESTPARTS_I64
	OpKadFWTCPCheckAck  byte = 0xA8 // Official eMule OP_KAD_FWTCPCHECK_ACK
)

// Tag types and common tag IDs.
const (
	TagTypeHash      byte = 0x01
	TagTypeString    byte = 0x02
	TagTypeUint32    byte = 0x03
	TagTypeFloat32   byte = 0x04
	TagTypeBool      byte = 0x05
	TagTypeBoolArray byte = 0x06
	TagTypeBlob      byte = 0x07
	TagTypeUint16    byte = 0x08
	TagTypeUint8     byte = 0x09
	TagTypeBSOB      byte = 0x0A
	TagTypeUint64    byte = 0x0B

	// Short string tag base: 0x11..0x20 encode strings of length 1..16.
	TagTypeShortStrMin byte = 0x11
	TagTypeShortStrMax byte = 0x20

	// Client hello / login tags
	CTName             byte = 0x01
	CTPort             byte = 0x0F
	CTVersion          byte = 0x11
	CTServerFlags      byte = 0x20
	CTEMuleUDPPorts    byte = 0xF9
	CTEMuleMiscOpts1   byte = 0xFA
	CTEMuleVersion     byte = 0xFB
	CTEMuleMiscOpts2   byte = 0xFE

	// File search / server tags
	FTFileName        byte = 0x01
	FTFileSize        byte = 0x02
	FTFileType        byte = 0x03
	FTSources         byte = 0x15
	FTCompleteSources byte = 0x30
	FTFileSizeHi      byte = 0x3A

	// Server capability flags
	SrvCapZlib         uint32 = 0x0001
	SrvCapNewTags      uint32 = 0x0008
	SrvCapUnicode      uint32 = 0x0010
	SrvCapLargeFiles   uint32 = 0x0100
	SrvCapSupportCrypt uint32 = 0x0200
	SrvCapRequestCrypt uint32 = 0x0400

	// Peer obfuscation option bits (OP_FOUNDSOURCES_OBF & KAD TAG_ENCRYPTION)
	PeerCryptSupports  byte = 0x01
	PeerCryptRequests  byte = 0x02
	PeerCryptRequires  byte = 0x04
	PeerCryptDirectUDP byte = 0x08
	PeerCryptHasHash   byte = 0x80
)

// ServerEntry describes an eD2K server endpoint along with local health metrics.
type ServerEntry struct {
	Name         string `json:"name,omitempty"`
	Description  string `json:"description,omitempty"`
	Addr         string `json:"addr"`
	TCPFlags     uint32 `json:"tcpFlags,omitempty"`
	LastGood     int64  `json:"lastGood,omitempty"`
	LastTried    int64  `json:"lastTried,omitempty"`
	RTTMs        int    `json:"rttMs,omitempty"`
	SuccessCount int    `json:"successCount,omitempty"`
	FailCount    int    `json:"failCount,omitempty"`
}

// PeerSource describes an eD2K/KAD peer endpoint along with optional obfuscation,
// LowID server callback, KAD buddy callback, and Direct UDP callback metadata.
type PeerSource struct {
	Addr         string
	UDPAddr      string
	HasDirectUDP bool
	ClientID     uint32
	Port         uint16
	UserHash     [16]byte
	HasUserHash  bool
	CryptOptions byte
	ServerAddr   string
	BuddyAddr    string
	BuddyID      [16]byte
	HasBuddy     bool
	SourceType   byte
}

// IsHighID reports whether this source is directly reachable over TCP.
func (p PeerSource) IsHighID() bool {
	return p.Addr != "" && (p.ClientID == 0 || p.ClientID >= 16777216)
}

// DefaultBootstrapServers lists verified public plain-TCP eD2K servers used as
// initial source-discovery and search bootstrap nodes.
var DefaultBootstrapServers = []ServerEntry{
	{Name: "anarchia networks 1", Addr: "54.37.74.32:4661"},
	{Name: "ed2k-rust", Addr: "85.17.116.222:6082"},
	{Name: "Drunken Donkey", Addr: "82.192.72.186:4661"},
	{Name: "Razorback 4", Addr: "176.116.0.62:7555"},
	{Name: "emule-qt.org - eNode", Addr: "176.125.242.230:5555"},
	{Name: "anarchia networks 2", Addr: "185.213.22.235:4661"},
	{Name: "emule-qt.org - BiG BanG eNode", Addr: "176.116.0.51:6555"},
	{Name: "eMule Sunrise", Addr: "176.123.5.89:4725"},
}

// NewUserHash generates a random 16-byte eMule-compatible user hash
// (bytes 5 = 14 and 14 = 111 identify modern eMule-compatible clients).
func NewUserHash() [16]byte {
	var h [16]byte
	_, _ = rand.Read(h[:])
	h[5] = 14
	h[14] = 111
	return h
}

// WritePacket writes a framed eD2K/eMule TCP packet.
func WritePacket(w io.Writer, proto, opcode byte, payload []byte) error {
	var header [6]byte
	header[0] = proto
	binary.LittleEndian.PutUint32(header[1:5], uint32(len(payload)+1))
	header[5] = opcode
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

// ReadPacket reads a framed eD2K/eMule TCP packet, automatically inflating
// ProtoPacked (0xD4) zlib-compressed payloads into ProtoEMule (0xC5) semantics.
func ReadPacket(r io.Reader) (proto, opcode byte, payload []byte, err error) {
	var header [6]byte
	if _, err = io.ReadFull(r, header[:]); err != nil {
		return 0, 0, nil, err
	}
	proto = header[0]
	switch proto {
	case ProtoEDonkey, ProtoEMule, ProtoPacked:
	default:
		return 0, 0, nil, fmt.Errorf("unsupported ed2k protocol byte 0x%02x", proto)
	}
	length := binary.LittleEndian.Uint32(header[1:5])
	if length < 1 || length-1 > MaxPacketBytes {
		return 0, 0, nil, fmt.Errorf("invalid ed2k packet length %d", length)
	}
	opcode = header[5]
	bodyLen := int(length - 1)
	if bodyLen > 0 {
		payload = make([]byte, bodyLen)
		if _, err = io.ReadFull(r, payload); err != nil {
			return 0, 0, nil, err
		}
	}
	if proto == ProtoPacked {
		zr, zErr := zlib.NewReader(bytes.NewReader(payload))
		if zErr != nil {
			return 0, 0, nil, fmt.Errorf("decompress ed2k packet: %w", zErr)
		}
		defer zr.Close()
		inflated, zErr := io.ReadAll(io.LimitReader(zr, MaxInflatedBytes+1))
		if zErr != nil || len(inflated) > MaxInflatedBytes {
			return 0, 0, nil, errors.New("ed2k compressed packet exceeds limit or is corrupt")
		}
		payload = inflated
		proto = ProtoEMule
	}
	return proto, opcode, payload, nil
}

// Tag represents an eD2K metadata tag.
type Tag struct {
	ID     byte
	Name   string
	Type   byte
	Uint64 uint64
	Str    string
}

// WriteTag appends a classic eD2K tag with a 1-byte tag ID.
func WriteTagUint32(buf *bytes.Buffer, id byte, val uint32) {
	buf.WriteByte(TagTypeUint32)
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	buf.WriteByte(id)
	_ = binary.Write(buf, binary.LittleEndian, val)
}

// WriteTagString appends a classic eD2K UTF-8 string tag with a 1-byte tag ID.
func WriteTagString(buf *bytes.Buffer, id byte, val string) {
	if len(val) > 8192 {
		val = truncateFilenameUTF8(val, 8192)
	}
	buf.WriteByte(TagTypeString)
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	buf.WriteByte(id)
	_ = binary.Write(buf, binary.LittleEndian, uint16(len(val)))
	buf.WriteString(val)
}

// ReadTags parses count eD2K tags (supporting both classic and lugdunum compact 0x80 tags).
func ReadTags(r *bytes.Reader, count uint32) ([]Tag, error) {
	if count > 256 {
		return nil, errors.New("excessive ed2k tag count")
	}
	tags := make([]Tag, 0, count)
	for range count {
		rawType, err := r.ReadByte()
		if err != nil {
			return tags, err
		}
		var tag Tag
		if rawType&0x80 != 0 {
			tag.Type = rawType & 0x7F
			id, err := r.ReadByte()
			if err != nil {
				return tags, err
			}
			tag.ID = id
		} else {
			tag.Type = rawType
			var nameLen uint16
			if err := binary.Read(r, binary.LittleEndian, &nameLen); err != nil {
				return tags, err
			}
			if nameLen == 1 {
				id, err := r.ReadByte()
				if err != nil {
					return tags, err
				}
				tag.ID = id
			} else if nameLen > 0 {
				if int(nameLen) > r.Len() || nameLen > 512 {
					return tags, errors.New("invalid ed2k tag name length")
				}
				nb := make([]byte, nameLen)
				if _, err := io.ReadFull(r, nb); err != nil {
					return tags, err
				}
				tag.Name = string(nb)
			}
		}

		switch {
		case tag.Type == TagTypeString:
			var sLen uint16
			if err := binary.Read(r, binary.LittleEndian, &sLen); err != nil {
				return tags, err
			}
			if int(sLen) > r.Len() || sLen > 8192 {
				return tags, errors.New("invalid ed2k string tag length")
			}
			sb := make([]byte, sLen)
			if _, err := io.ReadFull(r, sb); err != nil {
				return tags, err
			}
			tag.Str = string(sb)
		case tag.Type >= TagTypeShortStrMin && tag.Type <= TagTypeShortStrMax:
			sLen := int(tag.Type - TagTypeShortStrMin + 1)
			if sLen > r.Len() {
				return tags, errors.New("truncated ed2k short string tag")
			}
			sb := make([]byte, sLen)
			if _, err := io.ReadFull(r, sb); err != nil {
				return tags, err
			}
			tag.Type = TagTypeString
			tag.Str = string(sb)
		case tag.Type == TagTypeUint32:
			var v uint32
			if err := binary.Read(r, binary.LittleEndian, &v); err != nil {
				return tags, err
			}
			tag.Uint64 = uint64(v)
		case tag.Type == TagTypeUint16:
			var v uint16
			if err := binary.Read(r, binary.LittleEndian, &v); err != nil {
				return tags, err
			}
			tag.Uint64 = uint64(v)
		case tag.Type == TagTypeUint8:
			v, err := r.ReadByte()
			if err != nil {
				return tags, err
			}
			tag.Uint64 = uint64(v)
		case tag.Type == TagTypeUint64:
			var v uint64
			if err := binary.Read(r, binary.LittleEndian, &v); err != nil {
				return tags, err
			}
			tag.Uint64 = v
		case tag.Type == TagTypeFloat32:
			if r.Len() < 4 {
				return tags, io.ErrUnexpectedEOF
			}
			_, _ = r.Seek(4, io.SeekCurrent)
		case tag.Type == TagTypeBool:
			if _, err := r.ReadByte(); err != nil {
				return tags, err
			}
		case tag.Type == TagTypeBoolArray:
			var bits uint16
			if err := binary.Read(r, binary.LittleEndian, &bits); err != nil {
				return tags, errors.New("invalid ed2k boolarray tag")
			}
			// Official eMule (>= 0.42e.29) and aMule Tag.cpp use (bits/8)+1 bytes.
			nBytes := (int(bits) / 8) + 1
			if nBytes > r.Len() {
				return tags, errors.New("truncated ed2k boolarray tag")
			}
			_, _ = r.Seek(int64(nBytes), io.SeekCurrent)
		case tag.Type == TagTypeHash:
			if r.Len() < 16 {
				return tags, errors.New("truncated ed2k hash tag")
			}
			_, _ = r.Seek(16, io.SeekCurrent)
		case tag.Type == TagTypeBlob:
			var bLen uint32
			if err := binary.Read(r, binary.LittleEndian, &bLen); err != nil || uint64(bLen) > uint64(r.Len()) {
				return tags, errors.New("invalid ed2k blob tag")
			}
			_, _ = r.Seek(int64(bLen), io.SeekCurrent)
		case tag.Type == TagTypeBSOB:
			bLen, err := r.ReadByte()
			if err != nil || int(bLen) > r.Len() {
				return tags, errors.New("invalid ed2k bsob tag")
			}
			_, _ = r.Seek(int64(bLen), io.SeekCurrent)
		default:
			return tags, fmt.Errorf("unsupported ed2k tag type 0x%02x", tag.Type)
		}
		tags = append(tags, tag)
	}
	return tags, nil
}

// ParseServerMet parses a binary eDonkey/eMule server.met (or gzipped server.met.gz) file.
func ParseServerMet(data []byte) ([]ServerEntry, error) {
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		gr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("invalid gzipped server.met: %w", err)
		}
		inflated, rErr := io.ReadAll(io.LimitReader(gr, 8<<20+1))
		_ = gr.Close()
		if rErr != nil || len(inflated) > 8<<20 {
			return nil, errors.New("gzipped server.met exceeds size limit or is corrupt")
		}
		data = inflated
	}
	r := bytes.NewReader(data)
	header, err := r.ReadByte()
	if err != nil || (header != 0x0E && header != 0xE0) {
		return nil, errors.New("invalid server.met header")
	}
	var count uint32
	if err := binary.Read(r, binary.LittleEndian, &count); err != nil {
		return nil, errors.New("truncated server.met count")
	}
	if count > 2048 {
		count = 2048
	}
	var out []ServerEntry
	seen := make(map[string]bool)
	for range count {
		if r.Len() < 10 {
			break
		}
		var ipBytes [4]byte
		if _, err := io.ReadFull(r, ipBytes[:]); err != nil {
			break
		}
		var port uint16
		var tagCount uint32
		if err := binary.Read(r, binary.LittleEndian, &port); err != nil {
			break
		}
		if err := binary.Read(r, binary.LittleEndian, &tagCount); err != nil {
			break
		}
		tags, err := ReadTags(r, tagCount)
		if err != nil {
			break
		}
		if port == 0 {
			continue
		}
		ip := net.IPv4(ipBytes[0], ipBytes[1], ipBytes[2], ipBytes[3])
		if ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.Equal(net.IPv4bcast) {
			continue
		}
		addr := net.JoinHostPort(ip.String(), strconv.Itoa(int(port)))
		if seen[addr] {
			continue
		}
		seen[addr] = true
		entry := ServerEntry{Addr: addr}
		for _, t := range tags {
			switch t.ID {
			case 0x01:
				entry.Name = t.Str
			case 0x0B:
				entry.Description = t.Str
			case 0x92:
				entry.TCPFlags = uint32(t.Uint64)
			}
		}
		out = append(out, entry)
	}
	if len(out) == 0 && count > 0 {
		return nil, errors.New("no valid server entries in server.met")
	}
	return out, nil
}

// HighIDToPeerAddr converts a 4-byte eD2K High-ID IPv4 + uint16 port to "a.b.c.d:port".
// Returns "", false for Low-ID clients (< 16777216) or invalid ports.
func HighIDToPeerAddr(ipRaw [4]byte, port uint16) (string, bool) {
	idLE := binary.LittleEndian.Uint32(ipRaw[:])
	if idLE < 0x01000000 || ipRaw[0] == 0 || ipRaw[0] >= 224 || port == 0 {
		return "", false
	}
	ip := net.IPv4(ipRaw[0], ipRaw[1], ipRaw[2], ipRaw[3])
	if ip.IsMulticast() || ip.Equal(net.IPv4bcast) {
		return "", false
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(int(port))), true
}
