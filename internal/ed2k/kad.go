package ed2k

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/crypto/md4"
)

// DefaultNodesDatURL is the canonical community-maintained KAD v2 bootstrap contact list.
const DefaultNodesDatURL = "http://upd.emule-security.org/nodes.dat"

// DefaultServerMetURL is the canonical community-maintained eD2K server list.
const DefaultServerMetURL = "http://upd.emule-security.org/server.met"

const (
	kadMaxContacts     = 512
	kadMaxPacketSize   = 8192
	kadMaxInflatedSize = 64 << 10
	kadProtocolVersion = 8
	kadReqFindValue    = 0x02
	kadReqFindNode     = 0x0B
	kadTagSourceType   = 0xFF
	kadTagSourceIP     = 0xFE
	kadTagSourcePort   = 0xFD
	kadTagSourceUPort  = 0xFC
	kadTagServerIP     = 0xFB // Buddy IP for sourceType=3/5 (uint32)
	kadTagServerPort   = 0xFA // Buddy UDP port for sourceType=3/5 (uint16)
	kadTagClientLowID  = 0xF9 // Client's eD2K LowID (TAG_CLIENTLOWID, NOT an IP)
	kadTagBuddyHash    = 0xF8 // Buddy UserHash/KadID (32-char hex string)
	kadTagEncryption   = 0xF3
	kadTagMiscOptions  = 0xF2 // TAG_KADMISCOPTIONS (bit 0x04 requests KADEMLIA2_HELLO_RES_ACK)
)

// KadID represents a 128-bit Kademlia identifier in eMule CUInt128 wire order:
// four little-endian uint32 words where word 0 is the most-significant 32 bits.
type KadID [16]byte

// NewRandomKadID generates a cryptographically random 128-bit Kademlia node ID.
func NewRandomKadID() KadID {
	var id KadID
	_, _ = rand.Read(id[:])
	return id
}

// KadIDFromHash converts a standard 16-byte MD4 file/user hash into eMule CUInt128
// wire order (each 4-byte word interpreted big-endian and serialized little-endian).
func KadIDFromHash(md4 [16]byte) KadID {
	var id KadID
	for i := 0; i < 16; i += 4 {
		w := binary.BigEndian.Uint32(md4[i : i+4])
		binary.LittleEndian.PutUint32(id[i:i+4], w)
	}
	return id
}

// ToHash converts a CUInt128 KadID back to standard 16-byte hash byte order.
func (id KadID) ToHash() [16]byte {
	var h [16]byte
	for i := 0; i < 16; i += 4 {
		w := binary.LittleEndian.Uint32(id[i : i+4])
		binary.BigEndian.PutUint32(h[i:i+4], w)
	}
	return h
}

// IsZero reports whether all 128 bits are zero.
func (id KadID) IsZero() bool {
	return id == (KadID{})
}

// String returns the 32-char lowercase hex representation of the raw wire bytes.
func (id KadID) String() string {
	return hex.EncodeToString(id[:])
}

func (id KadID) MarshalJSON() ([]byte, error) {
	return json.Marshal(id.String())
}

func (id *KadID) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	b, err := hex.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != 16 {
		return errors.New("invalid kad ID hex")
	}
	copy(id[:], b)
	return nil
}

// KadXORLess reports whether XOR distance(a, target) < XOR distance(b, target)
// in eMule CUInt128 order (word 0 is most-significant).
func KadXORLess(a, b, target KadID) bool {
	for i := 0; i < 16; i += 4 {
		tw := binary.LittleEndian.Uint32(target[i : i+4])
		da := binary.LittleEndian.Uint32(a[i:i+4]) ^ tw
		db := binary.LittleEndian.Uint32(b[i:i+4]) ^ tw
		if da != db {
			return da < db
		}
	}
	return false
}

// KadContact describes a Kademlia v2 peer contact along with local health metrics.
type KadContact struct {
	ID           KadID  `json:"id"`
	IP           string `json:"ip"`
	UDPPort      uint16 `json:"udpPort"`
	TCPPort      uint16 `json:"tcpPort,omitempty"`
	Version      uint8  `json:"version,omitempty"`
	UDPKey       uint32 `json:"udpKey,omitempty"`
	UDPKeyIP     uint32 `json:"udpKeyIP,omitempty"`
	Verified     bool   `json:"verified,omitempty"`
	LastGood     int64  `json:"lastGood,omitempty"`
	RTTMs        int    `json:"rttMs,omitempty"`
	SuccessCount int    `json:"successCount,omitempty"`
	FailCount    int    `json:"failCount,omitempty"`
}

func (c KadContact) addrKey() string {
	return net.JoinHostPort(c.IP, strconv.Itoa(int(c.UDPPort)))
}

// kadUint32ToIP converts an eMule host-order uint32 IP (MSB = first octet) to IPv4.
func kadUint32ToIP(v uint32) net.IP {
	return net.IPv4(byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

// ipToKadUint32 converts an IPv4 address to eMule host-order uint32 (MSB = first octet).
func ipToKadUint32(ip net.IP) (uint32, bool) {
	ip4 := ip.To4()
	if ip4 == nil {
		return 0, false
	}
	return uint32(ip4[0])<<24 | uint32(ip4[1])<<16 | uint32(ip4[2])<<8 | uint32(ip4[3]), true
}

func isUsableKadIP(ip net.IP, allowLoopback bool) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	if allowLoopback && ip4.IsLoopback() {
		return true
	}
	if ip4[0] == 0 || ip4[0] == 10 || ip4[0] == 127 || ip4[0] >= 224 {
		return false
	}
	if ip4[0] == 169 && ip4[1] == 254 {
		return false
	}
	if ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31 {
		return false
	}
	if ip4[0] == 192 && ip4[1] == 168 {
		return false
	}
	if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
		return false
	}
	return true
}

// ParseNodesDat parses a standard eMule/aMule binary nodes.dat file (v0, v1, or v2).
func ParseNodesDat(data []byte) ([]KadContact, error) {
	return parseNodesDat(data, false)
}

func parseNodesDat(data []byte, allowLoopback bool) ([]KadContact, error) {
	if len(data) < 4 {
		return nil, errors.New("nodes.dat too short")
	}
	r := bytes.NewReader(data)
	var first uint32
	if err := binary.Read(r, binary.LittleEndian, &first); err != nil {
		return nil, err
	}
	var version uint32
	var count uint32
	if first == 0 {
		if err := binary.Read(r, binary.LittleEndian, &version); err != nil {
			return nil, err
		}
		if err := binary.Read(r, binary.LittleEndian, &count); err != nil {
			return nil, err
		}
	} else {
		version = 0
		count = first
	}
	if version > 3 {
		return nil, fmt.Errorf("unsupported nodes.dat version %d", version)
	}
	if count > 4096 {
		count = 4096
	}
	out := make([]KadContact, 0, min(int(count), kadMaxContacts))
	seen := make(map[string]bool, count)
	for range count {
		var c KadContact
		if _, err := io.ReadFull(r, c.ID[:]); err != nil {
			break
		}
		var ipRaw uint32
		if err := binary.Read(r, binary.LittleEndian, &ipRaw); err != nil {
			break
		}
		if err := binary.Read(r, binary.LittleEndian, &c.UDPPort); err != nil {
			break
		}
		if err := binary.Read(r, binary.LittleEndian, &c.TCPPort); err != nil {
			break
		}
		verByte, err := r.ReadByte()
		if err != nil {
			break
		}
		c.Version = verByte
		if version >= 2 {
			if err := binary.Read(r, binary.LittleEndian, &c.UDPKey); err != nil {
				break
			}
			if err := binary.Read(r, binary.LittleEndian, &c.UDPKeyIP); err != nil {
				break
			}
			verifiedByte, err := r.ReadByte()
			if err != nil {
				break
			}
			c.Verified = verifiedByte != 0
		}
		ip := kadUint32ToIP(ipRaw)
		if !isUsableKadIP(ip, allowLoopback) || c.UDPPort == 0 || c.ID.IsZero() {
			continue
		}
		c.IP = ip.String()
		key := c.addrKey()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, errors.New("no valid contacts found in nodes.dat")
	}
	return out, nil
}

// KadNodeConfig configures a persistent Kademlia v2 UDP node.
type KadNodeConfig struct {
	ID                KadID
	UserHash          [16]byte // optional eD2K user hash for client UDP obfuscation decryption
	ListenAddr        string   // e.g. ":50008" or ":0"
	TCPPort           uint16   // our inbound eD2K TCP port advertised to KAD peers
	AllowLoopback     bool     // for local unit tests only
	ObfuscateOutbound bool     // force outbound KAD UDP encryption even on loopback (always on when !AllowLoopback)
}

// ReaskResult holds the reply from an eMule UDP OP_REASKFILEPING probe.
type ReaskResult struct {
	Responded bool
	QueueRank uint16
	NotFound  bool
	QueueFull bool
}

// KadStats summarizes the live health of the Kademlia v2 node.
type KadStats struct {
	UDPPort          int    `json:"udpPort"`
	Contacts         int    `json:"contacts"`
	VerifiedContacts int    `json:"verifiedContacts"`
	ExternalIP       string `json:"externalIp,omitempty"`
	Firewalled       bool   `json:"firewalled"`
	Lookups          int64  `json:"lookups"`
	SourcesFound     int64  `json:"sourcesFound"`
}

type kadWaiter struct {
	ch chan kadEvent
}

type kadEvent struct {
	opcode   byte
	from     *net.UDPAddr
	senderID KadID
	contacts []KadContact
	sources  []PeerSource
	hits     []SearchFile
	extIP    string
}

// KadNode implements an active Kademlia v2 UDP node with persistent routing table,
// incoming request responder, iterative source/keyword lookup, and buddy callback signaling.
type KadNode struct {
	id                KadID
	userHash          [16]byte
	udpVerifySecret   uint32
	tcpPort           uint16
	allowLoopback     bool
	obfuscateOutbound bool

	conn net.PacketConn
	port int

	mu          sync.RWMutex
	contacts    map[string]*KadContact // key: ip:udpPort
	externalIP  string
	firewalled  bool
	inboundPkts int64

	waitMu          sync.Mutex
	bootstrapWait   map[*kadWaiter]struct{}
	routeWait       map[KadID]map[*kadWaiter]struct{}
	searchWait      map[KadID]map[*kadWaiter]struct{}
	firewalledWait  map[*kadWaiter]struct{}
	reaskWait       map[string]chan ReaskResult
	pendingSentTime map[string]time.Time

	lookups      atomic.Int64
	sourcesFound atomic.Int64

	stopOnce sync.Once
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

// StartKadNode binds a UDP socket and launches the KAD v2 packet receive/responder loop.
func StartKadNode(cfg KadNodeConfig) (*KadNode, error) {
	id := cfg.ID
	if id.IsZero() {
		id = NewRandomKadID()
	}
	listenAddr := cfg.ListenAddr
	if listenAddr == "" {
		listenAddr = ":0"
	}
	conn, err := net.ListenPacket("udp4", listenAddr)
	if err != nil {
		// Fall back to any available ephemeral UDP port if preferred port is busy.
		if host, port, splitErr := net.SplitHostPort(listenAddr); splitErr == nil && port != "0" {
			conn, err = net.ListenPacket("udp4", net.JoinHostPort(host, "0"))
		}
		if err != nil {
			return nil, err
		}
	}
	udpPort := 0
	if ua, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		udpPort = ua.Port
	}
	var secBuf [4]byte
	_, _ = rand.Read(secBuf[:])
	verifySecret := binary.LittleEndian.Uint32(secBuf[:])
	if verifySecret == 0 {
		verifySecret = 0x5A3C9617
	}
	n := &KadNode{
		id:                id,
		userHash:          cfg.UserHash,
		udpVerifySecret:   verifySecret,
		tcpPort:           cfg.TCPPort,
		allowLoopback:     cfg.AllowLoopback,
		obfuscateOutbound: !cfg.AllowLoopback || cfg.ObfuscateOutbound,
		conn:              conn,
		port:              udpPort,
		contacts:          make(map[string]*KadContact),
		firewalled:        true,
		bootstrapWait:     make(map[*kadWaiter]struct{}),
		routeWait:         make(map[KadID]map[*kadWaiter]struct{}),
		searchWait:        make(map[KadID]map[*kadWaiter]struct{}),
		firewalledWait:    make(map[*kadWaiter]struct{}),
		reaskWait:         make(map[string]chan ReaskResult),
		pendingSentTime:   make(map[string]time.Time),
		stopCh:            make(chan struct{}),
	}
	n.wg.Add(1)
	go n.readLoop()
	return n, nil
}

// ID returns the node's 128-bit KAD identifier.
func (n *KadNode) ID() KadID { return n.id }

// UDPPort returns the locally bound UDP port, or zero when KAD is disabled.
func (n *KadNode) UDPPort() int {
	if n == nil {
		return 0
	}
	return n.port
}

// Close shuts down the UDP socket and waits for the receive loop to exit.
func (n *KadNode) Close() error {
	var err error
	n.stopOnce.Do(func() {
		close(n.stopCh)
		err = n.conn.Close()
	})
	n.wg.Wait()
	return err
}

// AddContacts seeds or refreshes the local routing table with contacts.
func (n *KadNode) AddContacts(list []KadContact) int {
	if len(list) == 0 {
		return 0
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	added := 0
	for _, c := range list {
		ip := net.ParseIP(c.IP)
		if !isUsableKadIP(ip, n.allowLoopback) || c.UDPPort == 0 || c.ID.IsZero() {
			continue
		}
		c.IP = ip.To4().String()
		key := c.addrKey()
		if existing, ok := n.contacts[key]; ok {
			existing.ID = c.ID
			if c.TCPPort != 0 {
				existing.TCPPort = c.TCPPort
			}
			if c.Version > existing.Version {
				existing.Version = c.Version
			}
			if c.Verified {
				existing.Verified = true
			}
			if c.LastGood > existing.LastGood {
				existing.LastGood = c.LastGood
			}
			if c.RTTMs > 0 && (existing.RTTMs == 0 || c.RTTMs < existing.RTTMs) {
				existing.RTTMs = c.RTTMs
			}
			if c.SuccessCount > existing.SuccessCount {
				existing.SuccessCount = c.SuccessCount
			}
			continue
		}
		cp := c
		n.contacts[key] = &cp
		added++
	}
	n.trimContactsLocked()
	return added
}

func (n *KadNode) trimContactsLocked() {
	if len(n.contacts) <= kadMaxContacts {
		return
	}
	all := make([]*KadContact, 0, len(n.contacts))
	for _, c := range n.contacts {
		all = append(all, c)
	}
	sort.Slice(all, func(i, j int) bool {
		return kadContactBetter(all[i], all[j])
	})
	for _, c := range all[kadMaxContacts:] {
		delete(n.contacts, c.addrKey())
	}
}

func kadContactBetter(a, b *KadContact) bool {
	if a.Verified != b.Verified {
		return a.Verified
	}
	if a.SuccessCount > 0 != (b.SuccessCount > 0) {
		return a.SuccessCount > 0
	}
	if a.FailCount != b.FailCount {
		return a.FailCount < b.FailCount
	}
	if a.LastGood != b.LastGood {
		return a.LastGood > b.LastGood
	}
	if a.RTTMs > 0 && b.RTTMs > 0 && a.RTTMs != b.RTTMs {
		return a.RTTMs < b.RTTMs
	}
	return a.addrKey() < b.addrKey()
}

// ExportContacts returns up to limit healthiest contacts for persistence to kad-nodes.json.
func (n *KadNode) ExportContacts(limit int) []KadContact {
	if limit <= 0 || limit > kadMaxContacts {
		limit = kadMaxContacts
	}
	n.mu.RLock()
	all := make([]KadContact, 0, len(n.contacts))
	for _, c := range n.contacts {
		all = append(all, *c)
	}
	n.mu.RUnlock()
	sort.Slice(all, func(i, j int) bool {
		return kadContactBetter(&all[i], &all[j])
	})
	if len(all) > limit {
		all = all[:limit]
	}
	return all
}

// Stats returns live routing table and discovery metrics.
func (n *KadNode) Stats() KadStats {
	n.mu.RLock()
	total := len(n.contacts)
	verified := 0
	for _, c := range n.contacts {
		if c.Verified || c.SuccessCount > 0 {
			verified++
		}
	}
	extIP := n.externalIP
	fw := n.firewalled
	n.mu.RUnlock()
	return KadStats{
		UDPPort:          n.port,
		Contacts:         total,
		VerifiedContacts: verified,
		ExternalIP:       extIP,
		Firewalled:       fw,
		Lookups:          n.lookups.Load(),
		SourcesFound:     n.sourcesFound.Load(),
	}
}

func (n *KadNode) closestContacts(target KadID, limit int) []KadContact {
	n.mu.RLock()
	all := make([]KadContact, 0, len(n.contacts))
	for _, c := range n.contacts {
		all = append(all, *c)
	}
	n.mu.RUnlock()
	sort.Slice(all, func(i, j int) bool {
		return KadXORLess(all[i].ID, all[j].ID, target)
	})
	if len(all) > limit {
		all = all[:limit]
	}
	return all
}

func (n *KadNode) sendKad(addr *net.UDPAddr, opcode byte, payload []byte) error {
	pkt := make([]byte, 2+len(payload))
	pkt[0] = ProtoKad
	pkt[1] = opcode
	copy(pkt[2:], payload)
	return n.sendRawUDP(addr, pkt)
}

func (n *KadNode) externalIPNetU32Locked() uint32 {
	if n.externalIP == "" {
		return 0
	}
	ip4 := net.ParseIP(n.externalIP).To4()
	if ip4 == nil {
		return 0
	}
	return binary.LittleEndian.Uint32(ip4)
}

func (n *KadNode) sendKadToContact(c KadContact, opcode byte, payload []byte) error {
	ip := net.ParseIP(c.IP)
	if ip == nil || c.UDPPort == 0 {
		return errors.New("invalid kad contact address")
	}
	ua := &net.UDPAddr{IP: ip, Port: int(c.UDPPort)}
	plain := make([]byte, 2+len(payload))
	plain[0] = ProtoKad
	plain[1] = opcode
	copy(plain[2:], payload)
	wire := plain
	if n.obfuscateOutbound && c.Version >= 6 {
		recvKey := c.UDPKey
		if recvKey != 0 && c.UDPKeyIP != 0 {
			n.mu.RLock()
			myIP := n.externalIPNetU32Locked()
			n.mu.RUnlock()
			if myIP == 0 || c.UDPKeyIP != myIP {
				recvKey = 0
			}
		}
		if !c.ID.IsZero() || recvKey != 0 {
			if enc, err := EncryptKadUDPPacket(plain, c.ID, recvKey, n.udpVerifyKeyForIP(ip)); err == nil {
				wire = enc
			}
		}
	}
	return n.sendRawUDP(ua, wire)
}

func (n *KadNode) sendKadReply(addr *net.UDPAddr, opcode byte, payload []byte, peerSendKey uint32, targetID KadID) error {
	if peerSendKey == 0 {
		return n.sendKad(addr, opcode, payload)
	}
	plain := make([]byte, 2+len(payload))
	plain[0] = ProtoKad
	plain[1] = opcode
	copy(plain[2:], payload)
	wire := plain
	if enc, err := EncryptKadUDPPacket(plain, targetID, peerSendKey, n.udpVerifyKeyForIP(addr.IP)); err == nil {
		wire = enc
	}
	return n.sendRawUDP(addr, wire)
}

func (n *KadNode) sendRawUDP(addr *net.UDPAddr, pkt []byte) error {
	key := addr.String()
	n.waitMu.Lock()
	if len(n.pendingSentTime) > 1024 {
		cutoff := time.Now().Add(-15 * time.Second)
		for k, ts := range n.pendingSentTime {
			if ts.Before(cutoff) {
				delete(n.pendingSentTime, k)
			}
		}
	}
	n.pendingSentTime[key] = time.Now()
	n.waitMu.Unlock()
	_, err := n.conn.WriteTo(pkt, addr)
	return err
}

func (n *KadNode) recordContactResponded(from *net.UDPAddr, senderID KadID, tcpPort uint16, version uint8) {
	n.recordContactRespondedWithKey(from, senderID, tcpPort, version, 0)
}

func (n *KadNode) recordContactRespondedWithKey(from *net.UDPAddr, senderID KadID, tcpPort uint16, version uint8, peerUDPKey uint32) {
	if from == nil || !isUsableKadIP(from.IP, n.allowLoopback) || from.Port <= 0 || from.Port > 65535 {
		return
	}
	key := net.JoinHostPort(from.IP.To4().String(), strconv.Itoa(from.Port))
	var rttMs int
	n.waitMu.Lock()
	if sent, ok := n.pendingSentTime[key]; ok {
		d := time.Since(sent)
		if d > 0 && d < 10*time.Second {
			rttMs = max(1, int(d.Milliseconds()))
		}
		delete(n.pendingSentTime, key)
	}
	n.waitMu.Unlock()

	now := time.Now().Unix()
	n.mu.Lock()
	defer n.mu.Unlock()
	if c, ok := n.contacts[key]; ok {
		if !senderID.IsZero() {
			c.ID = senderID
		}
		if tcpPort != 0 {
			c.TCPPort = tcpPort
		}
		if version > c.Version {
			c.Version = version
		}
		if peerUDPKey != 0 {
			c.UDPKey = peerUDPKey
			c.UDPKeyIP = n.externalIPNetU32Locked()
		}
		c.Verified = true
		c.LastGood = now
		c.SuccessCount++
		c.FailCount = 0
		if rttMs > 0 {
			if c.RTTMs == 0 {
				c.RTTMs = rttMs
			} else {
				c.RTTMs = (c.RTTMs*3 + rttMs) / 4
			}
		}
		return
	}
	if senderID.IsZero() {
		return
	}
	var udpKeyIP uint32
	if peerUDPKey != 0 {
		udpKeyIP = n.externalIPNetU32Locked()
	}
	n.contacts[key] = &KadContact{
		ID:           senderID,
		IP:           from.IP.To4().String(),
		UDPPort:      uint16(from.Port),
		TCPPort:      tcpPort,
		Version:      version,
		UDPKey:       peerUDPKey,
		UDPKeyIP:     udpKeyIP,
		Verified:     true,
		LastGood:     now,
		RTTMs:        rttMs,
		SuccessCount: 1,
	}
	n.trimContactsLocked()
}

func (n *KadNode) udpVerifyKeyForIP(ip net.IP) uint32 {
	ip4 := ip.To4()
	if ip4 == nil {
		return 0
	}
	var buf [8]byte
	binary.LittleEndian.PutUint32(buf[0:4], n.udpVerifySecret)
	copy(buf[4:8], ip4)
	sum := md5.Sum(buf[:])
	k := binary.LittleEndian.Uint32(sum[0:4])
	if k == 0 {
		k = 1
	}
	return k
}

func (n *KadNode) markContactsFailed(keys []string) {
	if len(keys) == 0 {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, k := range keys {
		if c, ok := n.contacts[k]; ok {
			c.FailCount++
			if c.FailCount >= 3 {
				c.Verified = false
			}
			if (c.FailCount >= 5 && c.SuccessCount == 0) || c.FailCount >= 8 {
				delete(n.contacts, k)
			}
		}
	}
}

func (n *KadNode) readLoop() {
	defer n.wg.Done()
	buf := make([]byte, kadMaxPacketSize)
	for {
		cnt, rawAddr, err := n.conn.ReadFrom(buf)
		if err != nil {
			select {
			case <-n.stopCh:
				return
			default:
				continue
			}
		}
		if cnt < 2 {
			continue
		}
		from, ok := rawAddr.(*net.UDPAddr)
		if !ok || !isUsableKadIP(from.IP, n.allowLoopback) {
			continue
		}
		pkt := buf[:cnt]
		var peerSendKey uint32
		if pkt[0] != ProtoKad && pkt[0] != ProtoKadPacked && pkt[0] != ProtoEMule {
			plain, isKad, _, sendKey, decrypted := DecryptClientUDPPacket(pkt, n.id, n.userHash, from.IP, n.udpVerifyKeyForIP(from.IP))
			if !decrypted || len(plain) < 2 {
				continue
			}
			if !isKad && plain[0] == ProtoEMule {
				n.handleEMuleUDPPacket(from, plain[1], plain[2:])
				continue
			}
			if !isKad {
				continue
			}
			peerSendKey = sendKey
			pkt = plain
		}
		proto := pkt[0]
		opcode := pkt[1]
		body := pkt[2:]
		if proto == ProtoEMule {
			n.handleEMuleUDPPacket(from, opcode, body)
			continue
		}
		if proto == ProtoKadPacked {
			zr, zErr := zlib.NewReader(bytes.NewReader(body))
			if zErr != nil {
				continue
			}
			inflated, rErr := io.ReadAll(io.LimitReader(zr, kadMaxInflatedSize+1))
			_ = zr.Close()
			if rErr != nil || len(inflated) > kadMaxInflatedSize {
				continue
			}
			body = inflated
		} else if proto != ProtoKad {
			continue
		}
		n.handlePacket(from, opcode, body, peerSendKey)
	}
}

func (n *KadNode) handleEMuleUDPPacket(from *net.UDPAddr, opcode byte, body []byte) {
	if from == nil || from.IP.To4() == nil {
		return
	}
	key := net.JoinHostPort(from.IP.To4().String(), strconv.Itoa(from.Port))
	var res ReaskResult
	switch opcode {
	case OpReaskAck:
		if len(body) != 2 {
			// UDPv4 adds a uint16 part count and its bitmap before the rank.
			if len(body) < 4 || len(body) != 4+(int(binary.LittleEndian.Uint16(body))+7)/8 {
				return
			}
		}
		res.Responded = true
		res.QueueRank = binary.LittleEndian.Uint16(body[len(body)-2:])
	case OpFileNotFound:
		res.Responded = true
		res.NotFound = true
	case OpQueueFull:
		res.Responded = true
		res.QueueFull = true
	default:
		return
	}
	n.waitMu.Lock()
	ch := n.reaskWait[key]
	n.waitMu.Unlock()
	if ch != nil {
		select {
		case ch <- res:
		default:
		}
	}
}

func (n *KadNode) handlePacket(from *net.UDPAddr, opcode byte, body []byte, peerSendKey uint32) {
	switch opcode {
	case OpKad2Ping:
		n.recordInboundTraffic()
		if peerSendKey != 0 {
			n.recordContactRespondedWithKey(from, KadID{}, 0, 0, peerSendKey)
		}
		var resp [2]byte
		binary.LittleEndian.PutUint16(resp[:], uint16(from.Port))
		_ = n.sendKadReply(from, OpKad2Pong, resp[:], peerSendKey, KadID{})

	case OpKad2Pong:
		n.recordContactRespondedWithKey(from, KadID{}, 0, 0, peerSendKey)

	case OpKad2HelloReq:
		n.recordInboundTraffic()
		var senderID KadID
		if len(body) >= 19 {
			copy(senderID[:], body[0:16])
			tcpPort := binary.LittleEndian.Uint16(body[16:18])
			ver := body[18]
			n.recordContactRespondedWithKey(from, senderID, tcpPort, ver, peerSendKey)
		}
		var resp [20]byte
		copy(resp[0:16], n.id[:])
		binary.LittleEndian.PutUint16(resp[16:18], n.tcpPort)
		resp[18] = kadProtocolVersion
		resp[19] = 0 // 0 tags
		_ = n.sendKadReply(from, OpKad2HelloRes, resp[:], peerSendKey, senderID)

	case OpKad2HelloRes:
		if len(body) >= 19 {
			var senderID KadID
			copy(senderID[:], body[0:16])
			tcpPort := binary.LittleEndian.Uint16(body[16:18])
			ver := body[18]
			n.recordContactRespondedWithKey(from, senderID, tcpPort, ver, peerSendKey)
			if ver >= 8 && peerSendKey != 0 && len(body) >= 20 && kadHelloRequestsAck(body[19:]) {
				var ack [17]byte
				copy(ack[0:16], n.id[:])
				ack[16] = 0 // 0 tags
				_ = n.sendKadReply(from, OpKad2HelloResAck, ack[:], peerSendKey, KadID{})
			}
		}

	case OpKad2BootstrapReq:
		n.recordInboundTraffic()
		if peerSendKey != 0 {
			n.recordContactRespondedWithKey(from, KadID{}, 0, 0, peerSendKey)
		}
		contacts := n.ExportContacts(20)
		var encoded bytes.Buffer
		var encodedCount uint16
		for _, c := range contacts {
			if writeKadContactWire(&encoded, c) {
				encodedCount++
			}
		}
		var resp bytes.Buffer
		resp.Write(n.id[:])
		_ = binary.Write(&resp, binary.LittleEndian, n.tcpPort)
		resp.WriteByte(kadProtocolVersion)
		_ = binary.Write(&resp, binary.LittleEndian, encodedCount)
		resp.Write(encoded.Bytes())
		_ = n.sendKadReply(from, OpKad2BootstrapRes, resp.Bytes(), peerSendKey, KadID{})

	case OpKad2BootstrapRes:
		if len(body) < 21 {
			return
		}
		var senderID KadID
		copy(senderID[:], body[0:16])
		tcpPort := binary.LittleEndian.Uint16(body[16:18])
		ver := body[18]
		count := int(binary.LittleEndian.Uint16(body[19:21]))
		n.recordContactRespondedWithKey(from, senderID, tcpPort, ver, peerSendKey)
		contacts := parseKadContactList(body[21:], count, n.allowLoopback)
		n.AddContacts(contacts)
		n.broadcastBootstrap(kadEvent{opcode: opcode, from: from, senderID: senderID, contacts: contacts})

	case OpKad2Req:
		n.recordInboundTraffic()
		if len(body) < 33 {
			return
		}
		if peerSendKey != 0 {
			n.recordContactRespondedWithKey(from, KadID{}, 0, 0, peerSendKey)
		}
		reqType := body[0]
		var target KadID
		copy(target[:], body[1:17])
		want := int(reqType & 0x1F)
		if want <= 0 || want > 16 {
			want = 11
		}
		closest := n.closestContacts(target, want)
		var encoded bytes.Buffer
		var encodedCount byte
		for _, c := range closest {
			if writeKadContactWire(&encoded, c) {
				encodedCount++
			}
		}
		var resp bytes.Buffer
		resp.Write(target[:])
		resp.WriteByte(encodedCount)
		resp.Write(encoded.Bytes())
		_ = n.sendKadReply(from, OpKad2Res, resp.Bytes(), peerSendKey, KadID{})

	case OpKad2Res:
		if len(body) < 17 {
			return
		}
		var target KadID
		copy(target[:], body[0:16])
		count := int(body[16])
		n.recordContactRespondedWithKey(from, KadID{}, 0, 0, peerSendKey)
		contacts := parseKadContactList(body[17:], count, n.allowLoopback)
		n.AddContacts(contacts)
		n.broadcastTarget(n.routeWait, target, kadEvent{opcode: opcode, from: from, contacts: contacts})

	case OpKad2SearchRes:
		target, sources, hits := parseKadSearchRes(body, n.allowLoopback)
		n.recordContactRespondedWithKey(from, KadID{}, 0, 0, peerSendKey)
		if len(sources) > 0 || len(hits) > 0 {
			n.broadcastTarget(n.searchWait, target, kadEvent{opcode: opcode, from: from, sources: sources, hits: hits})
		}

	case OpKad2FirewalledRes:
		if peerSendKey != 0 {
			n.recordContactRespondedWithKey(from, KadID{}, 0, 0, peerSendKey)
		}
		if len(body) >= 4 {
			ipRaw := binary.LittleEndian.Uint32(body[0:4])
			extIP := kadUint32ToIP(ipRaw)
			if isUsableKadIP(extIP, n.allowLoopback) {
				n.mu.Lock()
				n.externalIP = extIP.String()
				n.mu.Unlock()
				n.broadcastFirewalled(kadEvent{opcode: opcode, from: from, extIP: extIP.String()})
			}
		}

	case OpKad2FirewalledAck:
		if peerSendKey != 0 {
			n.recordContactRespondedWithKey(from, KadID{}, 0, 0, peerSendKey)
		}
		n.MarkTCPReachable()
	}
}

func kadHelloRequestsAck(data []byte) bool {
	if len(data) < 1 {
		return false
	}
	tagCount := int(data[0])
	r := bytes.NewReader(data[1:])
	for range tagCount {
		tType, err := r.ReadByte()
		if err != nil {
			return false
		}
		var nameLen uint16
		if err := binary.Read(r, binary.LittleEndian, &nameLen); err != nil || nameLen > 256 || r.Len() < int(nameLen) {
			return false
		}
		name := make([]byte, nameLen)
		if _, err := io.ReadFull(r, name); err != nil {
			return false
		}
		var uval uint64
		switch tType {
		case TagTypeHash:
			if r.Len() < 16 {
				return false
			}
			_, _ = r.Seek(16, io.SeekCurrent)
		case TagTypeString:
			var sl uint16
			if err := binary.Read(r, binary.LittleEndian, &sl); err != nil || int(sl) > r.Len() {
				return false
			}
			_, _ = r.Seek(int64(sl), io.SeekCurrent)
		case TagTypeUint32, TagTypeFloat32:
			var v uint32
			if err := binary.Read(r, binary.LittleEndian, &v); err != nil {
				return false
			}
			uval = uint64(v)
		case TagTypeUint16:
			var v uint16
			if err := binary.Read(r, binary.LittleEndian, &v); err != nil {
				return false
			}
			uval = uint64(v)
		case TagTypeUint8, TagTypeBool:
			v, err := r.ReadByte()
			if err != nil {
				return false
			}
			uval = uint64(v)
		case TagTypeBoolArray:
			var bits uint16
			if err := binary.Read(r, binary.LittleEndian, &bits); err != nil {
				return false
			}
			nBytes := (int(bits) / 8) + 1
			if nBytes > r.Len() {
				return false
			}
			_, _ = r.Seek(int64(nBytes), io.SeekCurrent)
		case TagTypeUint64:
			if err := binary.Read(r, binary.LittleEndian, &uval); err != nil {
				return false
			}
		case TagTypeBlob:
			var bl uint32
			if err := binary.Read(r, binary.LittleEndian, &bl); err != nil || bl > 4096 || int(bl) > r.Len() {
				return false
			}
			_, _ = r.Seek(int64(bl), io.SeekCurrent)
		case TagTypeBSOB:
			bl, err := r.ReadByte()
			if err != nil || int(bl) > r.Len() {
				return false
			}
			_, _ = r.Seek(int64(bl), io.SeekCurrent)
		default:
			if tType >= TagTypeShortStrMin && tType <= TagTypeShortStrMax {
				sl := int(tType - TagTypeShortStrMin + 1)
				if sl > r.Len() {
					return false
				}
				_, _ = r.Seek(int64(sl), io.SeekCurrent)
			} else {
				return false
			}
		}
		if nameLen == 1 && name[0] == kadTagMiscOptions && uval&0x04 != 0 {
			return true
		}
	}
	return false
}

// SetExternalIP records a discovered public IPv4 address for this KAD node
// (e.g. from an eD2K server HighID assignment) if usable and not yet set.
func (n *KadNode) SetExternalIP(ip net.IP) {
	ip4 := ip.To4()
	if ip4 == nil || !isUsableKadIP(ip4, n.allowLoopback) {
		return
	}
	n.mu.Lock()
	if n.externalIP == "" {
		n.externalIP = ip4.String()
	}
	n.mu.Unlock()
}

// MarkTCPReachable marks the local node as externally reachable on its eD2K TCP port
// (e.g. after receiving a KADEMLIA_FIREWALLED_ACK_RES or a valid inbound TCP OP_HELLO).
func (n *KadNode) MarkTCPReachable() {
	n.mu.Lock()
	n.firewalled = false
	n.mu.Unlock()
}

func (n *KadNode) recordInboundTraffic() {
	n.mu.Lock()
	n.inboundPkts++
	if n.inboundPkts >= 2 {
		n.firewalled = false
	}
	n.mu.Unlock()
}

func writeKadContactWire(buf *bytes.Buffer, c KadContact) bool {
	ipRaw, ok := ipToKadUint32(net.ParseIP(c.IP))
	if !ok {
		return false
	}
	buf.Write(c.ID[:])
	_ = binary.Write(buf, binary.LittleEndian, ipRaw)
	_ = binary.Write(buf, binary.LittleEndian, c.UDPPort)
	_ = binary.Write(buf, binary.LittleEndian, c.TCPPort)
	ver := c.Version
	if ver == 0 {
		ver = kadProtocolVersion
	}
	buf.WriteByte(ver)
	return true
}

func parseKadContactList(data []byte, count int, allowLoopback bool) []KadContact {
	if count <= 0 {
		return nil
	}
	if count > 64 {
		count = 64
	}
	out := make([]KadContact, 0, count)
	off := 0
	for range count {
		if off+25 > len(data) {
			break
		}
		var c KadContact
		copy(c.ID[:], data[off:off+16])
		ipRaw := binary.LittleEndian.Uint32(data[off+16 : off+20])
		c.UDPPort = binary.LittleEndian.Uint16(data[off+20 : off+22])
		c.TCPPort = binary.LittleEndian.Uint16(data[off+22 : off+24])
		c.Version = data[off+24]
		off += 25
		ip := kadUint32ToIP(ipRaw)
		if !isUsableKadIP(ip, allowLoopback) || c.UDPPort == 0 || c.ID.IsZero() {
			continue
		}
		c.IP = ip.String()
		out = append(out, c)
	}
	return out
}

func parseKadSearchRes(body []byte, allowLoopback bool) (KadID, []PeerSource, []SearchFile) {
	var target KadID
	if len(body) < 34 {
		return target, nil, nil
	}
	// Layout: [16B senderID][16B targetID][uint16 resultCount]
	copy(target[:], body[16:32])
	count := int(binary.LittleEndian.Uint16(body[32:34]))
	if count > 200 {
		count = 200
	}
	r := bytes.NewReader(body[34:])
	var out []PeerSource
	var hits []SearchFile
	for range count {
		if r.Len() < 17 {
			break
		}
		var answerID KadID
		if _, err := io.ReadFull(r, answerID[:]); err != nil {
			break
		}
		tagCountByte, err := r.ReadByte()
		if err != nil {
			break
		}
		var src PeerSource
		src.UserHash = answerID.ToHash()
		src.HasUserHash = src.UserHash != ([16]byte{})
		var srcIP uint32
		var srcUDPPort uint16
		var buddyIP uint32
		var buddyPort uint16
		var hasBuddyID bool
		var hasSourceTag bool
		var fileName string
		var fileType string
		var fileSizeLo uint64
		var fileSizeHi uint64
		var fileSources int
		var fileComplete int
		var okTags = true
		for range int(tagCountByte) {
			tType, err := r.ReadByte()
			if err != nil {
				okTags = false
				break
			}
			var nameLen uint16
			if err := binary.Read(r, binary.LittleEndian, &nameLen); err != nil {
				okTags = false
				break
			}
			if nameLen > 256 || r.Len() < int(nameLen) {
				okTags = false
				break
			}
			name := make([]byte, nameLen)
			if _, err := io.ReadFull(r, name); err != nil {
				okTags = false
				break
			}
			var tagID byte
			if nameLen == 1 {
				tagID = name[0]
			}
			var uval uint64
			var bval []byte
			var sval string
			switch tType {
			case TagTypeHash:
				bval = make([]byte, 16)
				if _, err := io.ReadFull(r, bval); err != nil {
					okTags = false
				}
			case TagTypeString:
				var sl uint16
				if err := binary.Read(r, binary.LittleEndian, &sl); err != nil || int(sl) > r.Len() {
					okTags = false
				} else if sl > 0 {
					sb := make([]byte, sl)
					if _, err := io.ReadFull(r, sb); err != nil {
						okTags = false
					} else {
						sval = string(sb)
					}
				}
			case TagTypeUint32, TagTypeFloat32:
				var v uint32
				if err := binary.Read(r, binary.LittleEndian, &v); err != nil {
					okTags = false
				}
				uval = uint64(v)
			case TagTypeUint16:
				var v uint16
				if err := binary.Read(r, binary.LittleEndian, &v); err != nil {
					okTags = false
				}
				uval = uint64(v)
			case TagTypeUint8, TagTypeBool:
				v, err := r.ReadByte()
				if err != nil {
					okTags = false
				}
				uval = uint64(v)
			case TagTypeBoolArray:
				var bits uint16
				if err := binary.Read(r, binary.LittleEndian, &bits); err != nil {
					okTags = false
				} else {
					// Official eMule (>= 0.42e.29) and aMule Tag.cpp use (bits/8)+1 bytes.
					nBytes := (int(bits) / 8) + 1
					if nBytes > r.Len() {
						okTags = false
					} else {
						_, _ = r.Seek(int64(nBytes), io.SeekCurrent)
					}
				}
			case TagTypeUint64:
				if err := binary.Read(r, binary.LittleEndian, &uval); err != nil {
					okTags = false
				}
			case TagTypeBlob:
				var bl uint32
				if err := binary.Read(r, binary.LittleEndian, &bl); err != nil || bl > 4096 || int(bl) > r.Len() {
					okTags = false
				} else {
					_, _ = r.Seek(int64(bl), io.SeekCurrent)
				}
			case TagTypeBSOB:
				bl, err := r.ReadByte()
				if err != nil || int(bl) > r.Len() {
					okTags = false
				} else {
					_, _ = r.Seek(int64(bl), io.SeekCurrent)
				}
			default:
				if tType >= TagTypeShortStrMin && tType <= TagTypeShortStrMax {
					sl := int(tType - TagTypeShortStrMin + 1)
					if sl > r.Len() {
						okTags = false
					} else {
						sb := make([]byte, sl)
						if _, err := io.ReadFull(r, sb); err != nil {
							okTags = false
						} else {
							sval = string(sb)
						}
					}
				} else {
					okTags = false
				}
			}
			if !okTags {
				break
			}
			switch tagID {
			case FTFileName:
				if sval != "" {
					fileName = sval
				}
			case FTFileSize:
				if tType == TagTypeUint64 {
					fileSizeLo = uval
				} else {
					fileSizeLo = uval & 0xFFFFFFFF
				}
			case FTFileSizeHi:
				fileSizeHi = uval & 0xFFFFFFFF
			case FTFileType:
				if sval != "" {
					fileType = sval
				}
			case FTSources:
				fileSources = int(uval)
			case FTCompleteSources:
				fileComplete = int(uval)
			case kadTagSourceType:
				src.SourceType = byte(uval)
				hasSourceTag = true
			case kadTagSourceIP:
				srcIP = uint32(uval)
				hasSourceTag = true
			case kadTagSourcePort:
				src.Port = uint16(uval)
				hasSourceTag = true
			case kadTagSourceUPort:
				srcUDPPort = uint16(uval)
			case kadTagEncryption:
				src.CryptOptions = byte(uval)
			case kadTagServerIP:
				if tType == TagTypeHash && len(bval) == 16 {
					copy(src.BuddyID[:], bval)
					hasBuddyID = true
				} else if uval != 0 {
					buddyIP = uint32(uval)
				}
			case kadTagServerPort:
				buddyPort = uint16(uval)
			case kadTagClientLowID:
				// TAG_CLIENTLOWID carries the peer's eD2K LowID (< 16777216), never a buddy IP.
			case kadTagBuddyHash:
				// eMule Search.cpp publishes TAG_BUDDYHASH via md4str(uBuddyID.GetData())
				// (already in CUInt128 wire order) and reads it straight back without swapping.
				if len(bval) == 16 {
					copy(src.BuddyID[:], bval)
					hasBuddyID = true
				} else if len(sval) == 32 {
					if raw, dErr := hex.DecodeString(sval); dErr == nil && len(raw) == 16 {
						copy(src.BuddyID[:], raw)
						hasBuddyID = true
					}
				}
			}
		}
		if !okTags {
			break
		}
		totalSize := fileSizeLo
		if fileSizeHi > 0 && fileSizeLo <= 0xFFFFFFFF {
			totalSize = (fileSizeHi << 32) | fileSizeLo
		}
		if !hasSourceTag && fileName != "" && totalSize > 0 && totalSize <= maxED2KFileSize {
			hits = append(hits, SearchFile{
				Hash:            answerID.ToHash(),
				Name:            strings.TrimSpace(fileName),
				Size:            int64(totalSize),
				FileType:        strings.TrimSpace(fileType),
				Sources:         fileSources,
				CompleteSources: fileComplete,
			})
			continue
		}
		switch src.SourceType {
		case 3, 5:
			// Firewalled source reachable via KAD Buddy callback (eMule TAG_SOURCETYPE=3 or 5).
			// Official eMule Search.cpp / DownloadQueue.cpp store TAG_SERVERIP directly from
			// GetBuddy()->GetIP() (network byte order / sin_addr.s_addr), NOT Kademlia host order!
			if buddyIP != 0 && buddyPort != 0 && hasBuddyID {
				bip := net.IPv4(byte(buddyIP), byte(buddyIP>>8), byte(buddyIP>>16), byte(buddyIP>>24))
				if isUsableKadIP(bip, allowLoopback) {
					src.BuddyAddr = net.JoinHostPort(bip.String(), strconv.Itoa(int(buddyPort)))
					src.HasBuddy = true
					out = append(out, src)
				}
			}
		case 6:
			// Firewalled source supporting Direct UDP Callback (OP_DIRECTCALLBACKREQ).
			if srcIP != 0 && srcUDPPort != 0 {
				ip := kadUint32ToIP(srcIP)
				if isUsableKadIP(ip, allowLoopback) {
					src.UDPAddr = net.JoinHostPort(ip.String(), strconv.Itoa(int(srcUDPPort)))
					src.HasDirectUDP = true
					out = append(out, src)
				}
			}
		case 0, 1, 4:
			// Direct connectable HighID sources: type 1 (legacy non-firewalled), 4 (modern non-firewalled), or 0.
			if srcIP != 0 && src.Port != 0 {
				ip := kadUint32ToIP(srcIP)
				if isUsableKadIP(ip, allowLoopback) {
					src.Addr = net.JoinHostPort(ip.String(), strconv.Itoa(int(src.Port)))
					if srcUDPPort != 0 {
						src.UDPAddr = net.JoinHostPort(ip.String(), strconv.Itoa(int(srcUDPPort)))
					}
					out = append(out, src)
				}
			}
		}
	}
	return target, out, hits
}

func (n *KadNode) addBootstrapWaiter() (*kadWaiter, func()) {
	w := &kadWaiter{ch: make(chan kadEvent, 64)}
	n.waitMu.Lock()
	n.bootstrapWait[w] = struct{}{}
	n.waitMu.Unlock()
	return w, func() {
		n.waitMu.Lock()
		delete(n.bootstrapWait, w)
		n.waitMu.Unlock()
	}
}

func (n *KadNode) broadcastBootstrap(ev kadEvent) {
	n.waitMu.Lock()
	for w := range n.bootstrapWait {
		select {
		case w.ch <- ev:
		default:
		}
	}
	n.waitMu.Unlock()
}

func (n *KadNode) addFirewalledWaiter() (*kadWaiter, func()) {
	w := &kadWaiter{ch: make(chan kadEvent, 16)}
	n.waitMu.Lock()
	n.firewalledWait[w] = struct{}{}
	n.waitMu.Unlock()
	return w, func() {
		n.waitMu.Lock()
		delete(n.firewalledWait, w)
		n.waitMu.Unlock()
	}
}

func (n *KadNode) broadcastFirewalled(ev kadEvent) {
	n.waitMu.Lock()
	for w := range n.firewalledWait {
		select {
		case w.ch <- ev:
		default:
		}
	}
	n.waitMu.Unlock()
}

func (n *KadNode) addTargetWaiter(m map[KadID]map[*kadWaiter]struct{}, target KadID) (*kadWaiter, func()) {
	w := &kadWaiter{ch: make(chan kadEvent, 128)}
	n.waitMu.Lock()
	if m[target] == nil {
		m[target] = make(map[*kadWaiter]struct{})
	}
	m[target][w] = struct{}{}
	n.waitMu.Unlock()
	return w, func() {
		n.waitMu.Lock()
		if set := m[target]; set != nil {
			delete(set, w)
			if len(set) == 0 {
				delete(m, target)
			}
		}
		n.waitMu.Unlock()
	}
}

func (n *KadNode) broadcastTarget(m map[KadID]map[*kadWaiter]struct{}, target KadID, ev kadEvent) {
	n.waitMu.Lock()
	for w := range m[target] {
		select {
		case w.ch <- ev:
		default:
		}
	}
	n.waitMu.Unlock()
}

// Bootstrap contacts up to 24 seed/cached contacts via KADEMLIA2_BOOTSTRAP_REQ to
// verify live nodes, populate the routing table, and detect external IP.
func (n *KadNode) Bootstrap(ctx context.Context) int {
	seeds := n.ExportContacts(24)
	if len(seeds) == 0 {
		return 0
	}
	w, done := n.addBootstrapWaiter()
	defer done()

	sentKeys := make(map[string]bool, len(seeds))
	for _, c := range seeds {
		if err := n.sendKadToContact(c, OpKad2BootstrapReq, nil); err == nil {
			sentKeys[c.addrKey()] = true
		}
	}

	bCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	responded := make(map[string]bool)
	for len(responded) < min(len(sentKeys), 12) {
		select {
		case <-bCtx.Done():
			goto finish
		case <-n.stopCh:
			return len(responded)
		case ev := <-w.ch:
			if ev.from != nil {
				responded[net.JoinHostPort(ev.from.IP.To4().String(), strconv.Itoa(ev.from.Port))] = true
			}
		}
	}
finish:
	var failed []string
	for k := range sentKeys {
		if !responded[k] {
			failed = append(failed, k)
		}
	}
	n.markContactsFailed(failed)

	// Probe external IP & TCP firewall reachability from live responsive peers.
	// Uses KADEMLIA_FIREWALLED2_REQ (0x53) for v7+ peers when our userHash is set,
	// falling back to exact 2-byte KADEMLIA_FIREWALLED_REQ (0x50).
	if len(responded) > 0 && n.tcpPort > 0 {
		var peers []KadContact
		n.mu.RLock()
		for k := range responded {
			if len(peers) >= 4 {
				break
			}
			if c, ok := n.contacts[k]; ok {
				peers = append(peers, *c)
			} else if ua, err := net.ResolveUDPAddr("udp4", k); err == nil {
				peers = append(peers, KadContact{IP: ua.IP.String(), UDPPort: uint16(ua.Port)})
			}
		}
		n.mu.RUnlock()
		n.probeFirewallPeers(ctx, peers, 900*time.Millisecond)
	}
	return len(responded)
}

// ProbeFirewall sends KADEMLIA_FIREWALLED2_REQ (or legacy 2-byte KADEMLIA_FIREWALLED_REQ)
// and KADEMLIA2_PING to up to 4 verified KAD contacts to detect or refresh external IP
// and TCP reachability.
func (n *KadNode) ProbeFirewall(ctx context.Context) string {
	if n.tcpPort == 0 {
		return ""
	}
	contacts := n.ExportContacts(16)
	var peers []KadContact
	for _, c := range contacts {
		if !c.Verified {
			continue
		}
		if ip := net.ParseIP(c.IP); ip != nil && c.UDPPort > 0 {
			peers = append(peers, c)
			if len(peers) >= 4 {
				break
			}
		}
	}
	return n.probeFirewallPeers(ctx, peers, 1200*time.Millisecond)
}

func (n *KadNode) probeFirewallPeers(ctx context.Context, peers []KadContact, wait time.Duration) string {
	if len(peers) == 0 || n.tcpPort == 0 {
		return ""
	}
	fwWaiter, fwDone := n.addFirewalledWaiter()
	defer fwDone()

	var fwPayload [2]byte
	binary.LittleEndian.PutUint16(fwPayload[0:2], n.tcpPort)
	var fw2Payload [19]byte
	hasUserHash := n.userHash != ([16]byte{})
	if hasUserHash {
		binary.LittleEndian.PutUint16(fw2Payload[0:2], n.tcpPort)
		userID := KadIDFromHash(n.userHash)
		copy(fw2Payload[2:18], userID[:])
		fw2Payload[18] = PeerCryptSupports | PeerCryptRequests
	}
	for _, c := range peers {
		if hasUserHash && c.Version >= 7 {
			_ = n.sendKadToContact(c, OpKad2Firewalled2Req, fw2Payload[:])
		} else {
			_ = n.sendKadToContact(c, OpKad2FirewalledReq, fwPayload[:])
		}
		_ = n.sendKadToContact(c, OpKad2Ping, nil)
	}
	wCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	select {
	case ev := <-fwWaiter.ch:
		return ev.extIP
	case <-wCtx.Done():
	case <-n.stopCh:
	}
	return n.Stats().ExternalIP
}

// routeClosest runs up to maxHops iterative KADEMLIA2_REQ traversals toward target,
// returning up to 24 closest responsive/unqueried contacts (plus dead-contact keys to demote).
func (n *KadNode) routeClosest(ctx context.Context, target KadID, maxHops int, hopWait time.Duration) ([]KadContact, []string, error) {
	routeWaiter, closeRoute := n.addTargetWaiter(n.routeWait, target)
	defer closeRoute()

	candidates := make(map[string]KadContact)
	for _, c := range n.closestContacts(target, 32) {
		candidates[c.addrKey()] = c
	}
	if len(candidates) == 0 {
		return nil, nil, nil
	}

	queriedRoute := make(map[string]bool)
	respondedRoute := make(map[string]bool)
	sortShortlist := func(unqueriedOnly bool, limit int) []KadContact {
		list := make([]KadContact, 0, len(candidates))
		for k, c := range candidates {
			if unqueriedOnly && queriedRoute[k] {
				continue
			}
			list = append(list, c)
		}
		sort.Slice(list, func(i, j int) bool {
			return KadXORLess(list[i].ID, list[j].ID, target)
		})
		if len(list) > limit {
			list = list[:limit]
		}
		return list
	}

	var prevTop KadID
	stagnantHops := 0
	for hop := 0; hop < maxHops && ctx.Err() == nil; hop++ {
		batch := sortShortlist(true, 10)
		if len(batch) == 0 {
			break
		}
		reqType := byte(kadReqFindNode)
		if hop >= maxHops-2 && maxHops > 2 {
			reqType = kadReqFindValue
		}
		for _, c := range batch {
			queriedRoute[c.addrKey()] = true
			var req [33]byte
			req[0] = reqType
			copy(req[1:17], target[:])
			copy(req[17:33], c.ID[:])
			_ = n.sendKadToContact(c, OpKad2Req, req[:])
		}
		hopTimer := time.NewTimer(hopWait)
		hopReplies := 0
	hopLoop:
		for hopReplies < len(batch) {
			select {
			case <-ctx.Done():
				hopTimer.Stop()
				goto doneRoute
			case <-n.stopCh:
				hopTimer.Stop()
				return nil, nil, errors.New("kad node closed")
			case <-hopTimer.C:
				break hopLoop
			case ev := <-routeWaiter.ch:
				hopReplies++
				if ev.from != nil {
					respondedRoute[net.JoinHostPort(ev.from.IP.To4().String(), strconv.Itoa(ev.from.Port))] = true
				}
				for _, c := range ev.contacts {
					k := c.addrKey()
					if _, exists := candidates[k]; !exists {
						candidates[k] = c
					}
				}
			}
		}
		hopTimer.Stop()
		if top := sortShortlist(false, 1); len(top) > 0 {
			if hop > 0 && top[0].ID == prevTop {
				stagnantHops++
				if stagnantHops >= 2 {
					break
				}
			} else {
				prevTop = top[0].ID
				stagnantHops = 0
			}
		}
	}

doneRoute:
	liveList := make([]KadContact, 0, len(candidates))
	deadList := make([]KadContact, 0, len(candidates))
	for k, c := range candidates {
		if queriedRoute[k] && !respondedRoute[k] {
			deadList = append(deadList, c)
		} else {
			liveList = append(liveList, c)
		}
	}
	sort.Slice(liveList, func(i, j int) bool {
		return KadXORLess(liveList[i].ID, liveList[j].ID, target)
	})
	closest := liveList
	if len(closest) < 24 && len(deadList) > 0 {
		sort.Slice(deadList, func(i, j int) bool {
			return KadXORLess(deadList[i].ID, deadList[j].ID, target)
		})
		need := 24 - len(closest)
		if need > len(deadList) {
			need = len(deadList)
		}
		closest = append(closest, deadList[:need]...)
	}
	if len(closest) > 24 {
		closest = closest[:24]
	}
	var failed []string
	for k := range queriedRoute {
		if !respondedRoute[k] {
			failed = append(failed, k)
		}
	}
	return closest, failed, nil
}

// FindSources performs an iterative Kademlia v2 routing traversal toward the file hash
// and queries the closest nodes with KADEMLIA2_SEARCH_SOURCE_REQ to find eD2K peers.
func (n *KadNode) FindSources(ctx context.Context, fileHash [16]byte, fileSize int64) ([]PeerSource, error) {
	if fileSize <= 0 {
		return nil, errors.New("invalid file size for KAD lookup")
	}
	target := KadIDFromHash(fileHash)
	n.lookups.Add(1)

	searchWaiter, closeSearch := n.addTargetWaiter(n.searchWait, target)
	defer closeSearch()

	closest, failed, err := n.routeClosest(ctx, target, 6, 650*time.Millisecond)
	if err != nil {
		return nil, err
	}
	if len(closest) == 0 {
		return nil, nil
	}

	var sreq [26]byte
	copy(sreq[0:16], target[:])
	binary.LittleEndian.PutUint16(sreq[16:18], 0) // startPos = 0
	binary.LittleEndian.PutUint64(sreq[18:26], uint64(fileSize))

	for _, c := range closest {
		_ = n.sendKadToContact(c, OpKad2SearchSourceReq, sreq[:])
	}

	var sources []PeerSource
	seenKey := make(map[string]bool)
	appendSource := func(src PeerSource) {
		key := src.Addr
		if key == "" && src.HasBuddy {
			key = "buddy:" + src.BuddyAddr + ":" + hex.EncodeToString(src.UserHash[:])
		} else if key == "" && src.HasDirectUDP {
			key = "dudp:" + src.UDPAddr + ":" + hex.EncodeToString(src.UserHash[:])
		}
		if key == "" || seenKey[key] {
			return
		}
		seenKey[key] = true
		sources = append(sources, src)
	}

	collectTimer := time.NewTimer(2500 * time.Millisecond)
	defer collectTimer.Stop()
collectLoop:
	for {
		select {
		case <-ctx.Done():
			break collectLoop
		case <-n.stopCh:
			break collectLoop
		case <-collectTimer.C:
			break collectLoop
		case ev := <-searchWaiter.ch:
			for _, src := range ev.sources {
				appendSource(src)
			}
			if len(sources) >= 64 {
				break collectLoop
			}
		}
	}

	n.markContactsFailed(failed)

	if len(sources) > 0 {
		n.sourcesFound.Add(int64(len(sources)))
	}
	return sources, nil
}

func isGenericKadKeyword(tok string) bool {
	switch tok {
	case "1080p", "2160p", "720p", "480p", "4k", "uhd", "hd", "fhd", "hdr", "hdr10",
		"web", "dl", "webrip", "bdrip", "bluray", "remux", "hdtv", "dvdrip",
		"x264", "x265", "h264", "h265", "hevc", "avc", "aac", "dts", "ac3", "flac", "mp3",
		"mkv", "mp4", "avi", "mov", "wmv", "iso", "zip", "rar", "7z",
		"chs", "cht", "eng", "sub", "subs", "srt", "ass", "the", "and", "for", "with":
		return true
	}
	if len(tok) == 4 {
		if y, err := strconv.Atoi(tok); err == nil && y >= 1900 && y <= 2099 {
			return true
		}
	}
	return false
}

func hasCJKRunes(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return true
		}
	}
	return false
}

// KadKeywordTokens splits a user search query into eMule-compatible KAD keyword tokens
// and selects the most selective primary keyword for KADEMLIA2_SEARCH_KEY_REQ.
func KadKeywordTokens(query string) (string, []string) {
	raw := strings.FieldsFunc(strings.TrimSpace(query), func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsNumber(r))
	})
	seen := make(map[string]bool, len(raw))
	tokens := make([]string, 0, len(raw))
	for _, tok := range raw {
		low := strings.ToLower(tok)
		runeCount := len([]rune(low))
		if runeCount < 2 && !(runeCount == 1 && hasCJKRunes(low)) {
			continue
		}
		if seen[low] {
			continue
		}
		seen[low] = true
		tokens = append(tokens, low)
	}
	if len(tokens) == 0 {
		trimmed := strings.ToLower(strings.TrimSpace(query))
		if trimmed == "" {
			return "", nil
		}
		return trimmed, []string{trimmed}
	}
	scoreToken := func(tok string) int {
		s := len([]rune(tok)) * 10
		if hasCJKRunes(tok) {
			s += 40
		}
		if isGenericKadKeyword(tok) {
			s -= 100
		}
		return s
	}
	primary := tokens[0]
	bestScore := scoreToken(primary)
	for _, tok := range tokens[1:] {
		if sc := scoreToken(tok); sc > bestScore {
			primary = tok
			bestScore = sc
		}
	}
	return primary, tokens
}

// KadKeywordID computes the 128-bit KAD target ID for a keyword per eMule specification:
// KadIDFromHash(MD4(lowercase(keyword))).
func KadKeywordID(keyword string) KadID {
	h := md4.New()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(keyword))))
	var sum [16]byte
	copy(sum[:], h.Sum(nil))
	return KadIDFromHash(sum)
}

// SearchKeywords performs a decentralized Kademlia v2 keyword search (KADEMLIA2_SEARCH_KEY_REQ)
// for query and returns deduplicated, ranked eD2K file matches.
func (n *KadNode) SearchKeywords(ctx context.Context, query string) ([]SearchFile, error) {
	primary, tokens := KadKeywordTokens(query)
	if primary == "" {
		return nil, errors.New("empty KAD search query")
	}
	target := KadKeywordID(primary)
	n.lookups.Add(1)

	searchWaiter, closeSearch := n.addTargetWaiter(n.searchWait, target)
	defer closeSearch()

	closest, failed, err := n.routeClosest(ctx, target, 5, 500*time.Millisecond)
	if err != nil {
		return nil, err
	}
	if len(closest) == 0 {
		return nil, nil
	}

	// KADEMLIA2_SEARCH_KEY_REQ payload: [16B targetID][uint16 startPos=0 (bit15=0 -> no filter tree)]
	var kreq [18]byte
	copy(kreq[0:16], target[:])
	binary.LittleEndian.PutUint16(kreq[16:18], 0)

	for _, c := range closest {
		_ = n.sendKadToContact(c, OpKad2SearchKeyReq, kreq[:])
	}

	merged := make(map[[16]byte]SearchFile)
	responders := make(map[string]bool)
	collectTimer := time.NewTimer(2200 * time.Millisecond)
	defer collectTimer.Stop()
collectLoop:
	for {
		select {
		case <-ctx.Done():
			break collectLoop
		case <-n.stopCh:
			break collectLoop
		case <-collectTimer.C:
			break collectLoop
		case ev := <-searchWaiter.ch:
			if ev.from != nil {
				responders[ev.from.String()] = true
			}
			for _, hit := range ev.hits {
				if hit.Name == "" || hit.Size <= 0 || hit.Hash == ([16]byte{}) {
					continue
				}
				if prev, ok := merged[hit.Hash]; ok {
					if hit.Sources > prev.Sources {
						prev.Sources = hit.Sources
					}
					if hit.CompleteSources > prev.CompleteSources {
						prev.CompleteSources = hit.CompleteSources
					}
					if prev.FileType == "" && hit.FileType != "" {
						prev.FileType = hit.FileType
					}
					if len(hit.Name) > len(prev.Name) {
						prev.Name = hit.Name
					}
					merged[hit.Hash] = prev
				} else {
					merged[hit.Hash] = hit
				}
			}
			if len(merged) >= 120 && len(responders) >= 6 {
				break collectLoop
			}
		}
	}

	n.markContactsFailed(failed)

	type rankedHit struct {
		file    SearchFile
		matched int
		allHit  bool
	}
	ranked := make([]rankedHit, 0, len(merged))
	allMatchedCount := 0
	for _, f := range merged {
		lowName := strings.ToLower(f.Name)
		matches := 0
		for _, tok := range tokens {
			if strings.Contains(lowName, tok) {
				matches++
			}
		}
		allHit := matches == len(tokens)
		if allHit {
			allMatchedCount++
		}
		ranked = append(ranked, rankedHit{file: f, matched: matches, allHit: allHit})
	}
	// When multi-token queries yield exact all-token matches, drop partial-only noise;
	// otherwise retain matches that hit at least the primary keyword.
	filtered := make([]rankedHit, 0, len(ranked))
	for _, rh := range ranked {
		if allMatchedCount > 0 {
			if !rh.allHit {
				continue
			}
		} else if len(tokens) > 1 && rh.matched == 0 {
			continue
		}
		filtered = append(filtered, rh)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].matched != filtered[j].matched {
			return filtered[i].matched > filtered[j].matched
		}
		if filtered[i].file.CompleteSources != filtered[j].file.CompleteSources {
			return filtered[i].file.CompleteSources > filtered[j].file.CompleteSources
		}
		if filtered[i].file.Sources != filtered[j].file.Sources {
			return filtered[i].file.Sources > filtered[j].file.Sources
		}
		return filtered[i].file.Size > filtered[j].file.Size
	})
	if len(filtered) > 100 {
		filtered = filtered[:100]
	}
	out := make([]SearchFile, len(filtered))
	for i, rh := range filtered {
		out[i] = rh.file
	}
	return out, nil
}

// SendReaskFilePing sends a lightweight eMule UDP OP_REASKFILEPING (0xC5 0x90)
// to keep an upload queue position alive without opening a TCP connection.
func (n *KadNode) SendReaskFilePing(ctx context.Context, udpAddr string, fileHash [16]byte, remoteUserHash [16]byte, hasRemoteHash bool, remoteCryptOptions byte) (ReaskResult, error) {
	if err := ctx.Err(); err != nil {
		return ReaskResult{}, err
	}
	if udpAddr == "" {
		return ReaskResult{}, errors.New("empty UDP address")
	}
	ua, err := net.ResolveUDPAddr("udp4", udpAddr)
	if err != nil {
		return ReaskResult{}, err
	}
	if !isUsableKadIP(ua.IP, n.allowLoopback) {
		return ReaskResult{}, errors.New("disallowed peer IP address")
	}
	key := net.JoinHostPort(ua.IP.To4().String(), strconv.Itoa(ua.Port))
	ch := make(chan ReaskResult, 1)
	n.waitMu.Lock()
	// ACK, QUEUEFULL and FILENOTFOUND identify only the endpoint, not the file.
	if n.reaskWait[key] != nil {
		n.waitMu.Unlock()
		return ReaskResult{}, errors.New("UDP reask already pending for peer")
	}
	n.reaskWait[key] = ch
	n.waitMu.Unlock()
	defer func() {
		n.waitMu.Lock()
		if n.reaskWait[key] == ch {
			delete(n.reaskWait, key)
		}
		n.waitMu.Unlock()
	}()

	// Official eMule DownloadClient.cpp: UDPv4 OP_REASKFILEPING appends
	// [uint16 partCount=0][uint16 completeSourcesCount=0] after the 16B file hash.
	var pkt [22]byte
	pkt[0] = ProtoEMule
	pkt[1] = OpReaskFilePing
	copy(pkt[2:18], fileHash[:])
	// pkt[18:22] are already zero (partCount=0, completeSourcesCount=0).
	if err := n.writePeerUDP(ua, pkt[:], remoteUserHash, hasRemoteHash, remoteCryptOptions); err != nil {
		return ReaskResult{}, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	select {
	case res := <-ch:
		return res, nil
	case <-waitCtx.Done():
		return ReaskResult{}, ctx.Err()
	case <-n.stopCh:
		return ReaskResult{}, errors.New("kad node closed")
	}
}

// RequestBuddyCallback sends a KADEMLIA_CALLBACK_REQ (0x52) UDP packet to a firewalled
// peer's KAD buddy, asking the firewalled peer to connect back to our inbound TCP port.
// buddyID is in CUInt128 wire order (as parsed from TAG_BUDDYHASH); fileHash is standard
// MD4 order and converted to CUInt128 wire order per eMule KademliaUDPListener.cpp.
func (n *KadNode) RequestBuddyCallback(buddyAddr string, buddyID [16]byte, fileHash [16]byte, ourTCPPort uint16) error {
	if buddyAddr == "" || ourTCPPort == 0 {
		return errors.New("invalid buddy callback parameters")
	}
	ua, err := net.ResolveUDPAddr("udp4", buddyAddr)
	if err != nil {
		return err
	}
	if !isUsableKadIP(ua.IP, n.allowLoopback) {
		return errors.New("disallowed buddy IP address")
	}
	fileKadID := KadIDFromHash(fileHash)
	var payload [34]byte
	copy(payload[0:16], buddyID[:])
	copy(payload[16:32], fileKadID[:])
	binary.LittleEndian.PutUint16(payload[32:34], ourTCPPort)
	return n.sendKad(ua, OpKadCallbackReq, payload[:])
}

// RequestDirectCallback sends an eMule OP_DIRECTCALLBACKREQ (0xC5 0x95) UDP datagram
// to a type=6 firewalled peer, asking it to connect back directly to our inbound TCP port.
func (n *KadNode) RequestDirectCallback(udpAddr string, ourUserHash [16]byte, ourTCPPort uint16, ourCryptOptions byte) error {
	return n.RequestDirectCallbackWithOptions(udpAddr, ourUserHash, ourTCPPort, ourCryptOptions, [16]byte{}, false, 0)
}

// RequestDirectCallbackWithOptions sends OP_DIRECTCALLBACKREQ, encrypting the UDP datagram
// with eMule's RC4-MD5 UDP obfuscation when the remote peer requests or requires encryption
// and both the remote user hash and our public IPv4 address are known.
func (n *KadNode) RequestDirectCallbackWithOptions(udpAddr string, ourUserHash [16]byte, ourTCPPort uint16, ourCryptOptions byte, remoteUserHash [16]byte, hasRemoteHash bool, remoteCryptOptions byte) error {
	if udpAddr == "" || ourTCPPort == 0 {
		return errors.New("invalid direct callback parameters")
	}
	ua, err := net.ResolveUDPAddr("udp4", udpAddr)
	if err != nil {
		return err
	}
	if !isUsableKadIP(ua.IP, n.allowLoopback) {
		return errors.New("disallowed direct callback IP address")
	}
	var pkt [21]byte
	pkt[0] = ProtoEMule
	pkt[1] = OpDirectCallbackReq
	binary.LittleEndian.PutUint16(pkt[2:4], ourTCPPort)
	copy(pkt[4:20], ourUserHash[:])
	pkt[20] = ourCryptOptions
	return n.writePeerUDP(ua, pkt[:], remoteUserHash, hasRemoteHash, remoteCryptOptions)
}

func (n *KadNode) writePeerUDP(addr *net.UDPAddr, wire []byte, remoteHash [16]byte, hasHash bool, options byte) error {
	if options&(PeerCryptRequests|PeerCryptRequires) != 0 {
		n.mu.RLock()
		ip := net.ParseIP(n.externalIP)
		n.mu.RUnlock()
		if hasHash && ip.To4() != nil {
			enc, err := EncryptED2KUDPPacket(wire, remoteHash, ip)
			if err != nil {
				return err
			}
			wire = enc
		} else if options&PeerCryptRequires != 0 {
			return errors.New("peer requires UDP obfuscation but user hash or public IPv4 is unavailable")
		}
	}
	_, err := n.conn.WriteTo(wire, addr)
	return err
}
