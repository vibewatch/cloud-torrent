package ed2k

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
)

const (
	obfMagicRequester byte   = 34
	obfMagicServer    byte   = 203
	obfMagicSync      uint32 = 0x835E6FC4
	obfMethodBasic    byte   = 0x00
	obfRC4DropBytes          = 1024
	obfMaxPadding            = 16

	obfUDPMagicClient     byte   = 91
	obfUDPMagicSyncClient uint32 = 0x395F2EC1
	obfUDPHeaderMin              = 8
	obfUDPKadReserved1    byte   = 0xA3
	obfUDPKadReserved2    byte   = 0xA2
)

// ObfuscatedConn wraps a net.Conn with eMule client-to-client RC4-drop1024 stream obfuscation.
type ObfuscatedConn struct {
	net.Conn
	readMu  sync.Mutex
	writeMu sync.Mutex
	dec     *rc4.Cipher
	enc     *rc4.Cipher
}

func newRC4Drop1024(key []byte) (*rc4.Cipher, error) {
	c, err := rc4.NewCipher(key)
	if err != nil {
		return nil, err
	}
	var discard [obfRC4DropBytes]byte
	c.XORKeyStream(discard[:], discard[:])
	return c, nil
}

func deriveC2CKeys(targetUserHash [16]byte, randomKeyPart [4]byte) (requesterKey, responderKey [16]byte) {
	var material [21]byte
	copy(material[0:16], targetUserHash[:])
	copy(material[17:21], randomKeyPart[:])

	material[16] = obfMagicRequester
	requesterKey = md5.Sum(material[:])

	material[16] = obfMagicServer
	responderKey = md5.Sum(material[:])
	return requesterKey, responderKey
}

func randomNotProtocolMarker() byte {
	var b [1]byte
	for range 128 {
		_, _ = rand.Read(b[:])
		switch b[0] {
		case ProtoEDonkey, ProtoPacked, ProtoEMule, ProtoKad, ProtoKadPacked:
			continue
		default:
			return b[0]
		}
	}
	return 0x01
}

func (c *ObfuscatedConn) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.dec.XORKeyStream(p[:n], p[:n])
	}
	return n, err
}

func (c *ObfuscatedConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	buf := make([]byte, len(p))
	c.enc.XORKeyStream(buf, p)
	return c.Conn.Write(buf)
}

// HandshakeObfuscatedClient performs the outgoing eMule basic RC4 client-to-client
// obfuscation handshake using the remote peer's 16-byte UserHash.
func HandshakeObfuscatedClient(conn net.Conn, targetUserHash [16]byte) (*ObfuscatedConn, error) {
	var rkp [4]byte
	if _, err := rand.Read(rkp[:]); err != nil {
		return nil, err
	}
	sendKey, recvKey := deriveC2CKeys(targetUserHash, rkp)
	enc, err := newRC4Drop1024(sendKey[:])
	if err != nil {
		return nil, err
	}
	dec, err := newRC4Drop1024(recvKey[:])
	if err != nil {
		return nil, err
	}

	var padLenByte [1]byte
	_, _ = rand.Read(padLenByte[:])
	padLen := int(padLenByte[0] % (obfMaxPadding + 1))

	plain := make([]byte, 7+padLen)
	binary.LittleEndian.PutUint32(plain[0:4], obfMagicSync)
	plain[4] = obfMethodBasic
	plain[5] = obfMethodBasic
	plain[6] = byte(padLen)
	if padLen > 0 {
		_, _ = rand.Read(plain[7:])
	}

	pkt := make([]byte, 5+len(plain))
	pkt[0] = randomNotProtocolMarker()
	copy(pkt[1:5], rkp[:])
	enc.XORKeyStream(pkt[5:], plain)

	if _, err := conn.Write(pkt); err != nil {
		return nil, err
	}

	var respHdr [6]byte
	if _, err := io.ReadFull(conn, respHdr[:]); err != nil {
		return nil, fmt.Errorf("read obfuscation handshake response: %w", err)
	}
	dec.XORKeyStream(respHdr[:], respHdr[:])
	if binary.LittleEndian.Uint32(respHdr[0:4]) != obfMagicSync {
		return nil, errors.New("obfuscation handshake sync mismatch")
	}
	if respHdr[4] != obfMethodBasic {
		return nil, fmt.Errorf("unsupported obfuscation method 0x%02x", respHdr[4])
	}
	respPad := int(respHdr[5])
	if respPad > 0 {
		pad := make([]byte, respPad)
		if _, err := io.ReadFull(conn, pad); err != nil {
			return nil, err
		}
		dec.XORKeyStream(pad, pad)
	}
	return &ObfuscatedConn{Conn: conn, enc: enc, dec: dec}, nil
}

type prependConn struct {
	net.Conn
	mu     sync.Mutex
	prefix []byte
}

func (p *prependConn) Read(b []byte) (int, error) {
	p.mu.Lock()
	if len(p.prefix) > 0 {
		n := copy(b, p.prefix)
		p.prefix = p.prefix[n:]
		p.mu.Unlock()
		return n, nil
	}
	p.mu.Unlock()
	return p.Conn.Read(b)
}

// AcceptMaybeObfuscated peeks the first byte of an inbound eD2K peer connection.
// If it is a standard plaintext protocol header (0xE3/0xC5/0xD4), it returns a
// pass-through connection; otherwise it completes the eMule RC4 responder handshake.
func AcceptMaybeObfuscated(conn net.Conn, ourUserHash [16]byte) (net.Conn, bool, error) {
	var first [1]byte
	if _, err := io.ReadFull(conn, first[:]); err != nil {
		return nil, false, err
	}
	switch first[0] {
	case ProtoEDonkey, ProtoEMule, ProtoPacked:
		return &prependConn{Conn: conn, prefix: []byte{first[0]}}, false, nil
	}

	var rkp [4]byte
	if _, err := io.ReadFull(conn, rkp[:]); err != nil {
		return nil, false, err
	}
	recvKey, sendKey := deriveC2CKeys(ourUserHash, rkp)
	dec, err := newRC4Drop1024(recvKey[:])
	if err != nil {
		return nil, false, err
	}
	enc, err := newRC4Drop1024(sendKey[:])
	if err != nil {
		return nil, false, err
	}

	var reqHdr [7]byte
	if _, err := io.ReadFull(conn, reqHdr[:]); err != nil {
		return nil, false, err
	}
	dec.XORKeyStream(reqHdr[:], reqHdr[:])
	if binary.LittleEndian.Uint32(reqHdr[0:4]) != obfMagicSync {
		return nil, false, errors.New("inbound obfuscation handshake sync mismatch")
	}
	reqPad := int(reqHdr[6])
	if reqPad > 0 {
		pad := make([]byte, reqPad)
		if _, err := io.ReadFull(conn, pad); err != nil {
			return nil, false, err
		}
		dec.XORKeyStream(pad, pad)
	}

	var padLenByte [1]byte
	_, _ = rand.Read(padLenByte[:])
	respPad := int(padLenByte[0] % (obfMaxPadding + 1))

	respPlain := make([]byte, 6+respPad)
	binary.LittleEndian.PutUint32(respPlain[0:4], obfMagicSync)
	respPlain[4] = obfMethodBasic
	respPlain[5] = byte(respPad)
	if respPad > 0 {
		_, _ = rand.Read(respPlain[6:])
	}
	respWire := make([]byte, len(respPlain))
	enc.XORKeyStream(respWire, respPlain)
	if _, err := conn.Write(respWire); err != nil {
		return nil, false, err
	}
	return &ObfuscatedConn{Conn: conn, enc: enc, dec: dec}, true, nil
}

func isReservedUDPProtocolMarker(b byte) bool {
	switch b {
	case ProtoEMule, ProtoKadPacked, ProtoKad, obfUDPKadReserved1, obfUDPKadReserved2, ProtoPacked:
		return true
	default:
		return false
	}
}

func randomUDPProtocolMarker(isKad bool, kadUseRecvKey bool) byte {
	var b [1]byte
	for range 128 {
		_, _ = rand.Read(b[:])
		v := b[0]
		if isKad {
			if kadUseRecvKey {
				v = (v & 0xFE) | 0x02 // marker bits: 10
			} else {
				v &= 0xFC // marker bits: 00
			}
		} else {
			v |= 0x01 // marker bit 0: 1 (eD2K)
		}
		if !isReservedUDPProtocolMarker(v) {
			return v
		}
	}
	if isKad {
		if kadUseRecvKey {
			return 0x02
		}
		return 0x04
	}
	return 0x01
}

// EncryptED2KUDPPacket encrypts an outbound client-to-client eD2K UDP datagram
// (such as OP_DIRECTCALLBACKREQ) using eMule's EncryptedDatagramSocket RC4-MD5
// scheme (without RC4 drop-1024, per eMule specification).
func EncryptED2KUDPPacket(plain []byte, targetUserHash [16]byte, ourPublicIP net.IP) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errors.New("empty UDP payload")
	}
	ip4 := ourPublicIP.To4()
	if ip4 == nil {
		return nil, errors.New("public IPv4 required for eD2K UDP obfuscation")
	}
	var rkp [2]byte
	if _, err := rand.Read(rkp[:]); err != nil {
		return nil, err
	}
	var keyMat [23]byte
	copy(keyMat[0:16], targetUserHash[:])
	copy(keyMat[16:20], ip4)
	keyMat[20] = obfUDPMagicClient
	copy(keyMat[21:23], rkp[:])
	sum := md5.Sum(keyMat[:])
	enc, err := rc4.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}

	out := make([]byte, obfUDPHeaderMin+len(plain))
	out[0] = randomUDPProtocolMarker(false, false)
	copy(out[1:3], rkp[:])
	var hdr [5]byte
	binary.LittleEndian.PutUint32(hdr[0:4], obfUDPMagicSyncClient)
	hdr[4] = 0 // padLen = 0
	enc.XORKeyStream(out[3:8], hdr[:])
	enc.XORKeyStream(out[8:], plain)
	return out, nil
}

// EncryptKadUDPPacket encrypts an outbound KAD v2 UDP datagram using eMule's
// EncryptedDatagramSocket RC4-MD5 scheme (keyed by targetKadID or receiverVerifyKey).
func EncryptKadUDPPacket(plain []byte, targetKadID KadID, receiverVerifyKey, senderVerifyKey uint32) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errors.New("empty KAD UDP payload")
	}
	var rkp [2]byte
	if _, err := rand.Read(rkp[:]); err != nil {
		return nil, err
	}
	var sum [16]byte
	useRecvKey := false
	if targetKadID.IsZero() && receiverVerifyKey != 0 {
		useRecvKey = true
		var keyMat [6]byte
		binary.LittleEndian.PutUint32(keyMat[0:4], receiverVerifyKey)
		copy(keyMat[4:6], rkp[:])
		sum = md5.Sum(keyMat[:])
	} else if !targetKadID.IsZero() {
		var keyMat [18]byte
		copy(keyMat[0:16], targetKadID[:])
		copy(keyMat[16:18], rkp[:])
		sum = md5.Sum(keyMat[:])
	} else {
		return nil, errors.New("missing KAD encryption key")
	}
	enc, err := rc4.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}

	out := make([]byte, obfUDPHeaderMin+8+len(plain))
	out[0] = randomUDPProtocolMarker(true, useRecvKey)
	copy(out[1:3], rkp[:])
	var hdr [13]byte
	binary.LittleEndian.PutUint32(hdr[0:4], obfUDPMagicSyncClient)
	hdr[4] = 0 // padLen = 0
	binary.LittleEndian.PutUint32(hdr[5:9], receiverVerifyKey)
	binary.LittleEndian.PutUint32(hdr[9:13], senderVerifyKey)
	enc.XORKeyStream(out[3:16], hdr[:])
	enc.XORKeyStream(out[16:], plain)
	return out, nil
}

// DecryptClientUDPPacket attempts to decrypt an obfuscated eMule client/KAD UDP
// datagram per EncryptedDatagramSocket::DecryptReceivedClient. If pkt starts with
// a plaintext protocol marker or fails magic verification, decrypted is false.
func DecryptClientUDPPacket(pkt []byte, ourKadID KadID, ourUserHash [16]byte, senderIP net.IP, receiverVerifyKey uint32) (plain []byte, isKad bool, recvKey, sendKey uint32, decrypted bool) {
	if len(pkt) <= obfUDPHeaderMin || isReservedUDPProtocolMarker(pkt[0]) {
		return pkt, false, 0, 0, false
	}
	curTry := pkt[0] & 0x03
	if curTry == 3 {
		curTry = 1
	}
	ip4 := senderIP.To4()
	for range 3 {
		var sum [16]byte
		validKey := false
		tryKad := false
		switch curTry {
		case 0: // KAD keyed by our KadID
			if !ourKadID.IsZero() {
				var keyMat [18]byte
				copy(keyMat[0:16], ourKadID[:])
				copy(keyMat[16:18], pkt[1:3])
				sum = md5.Sum(keyMat[:])
				tryKad = true
				validKey = true
			}
		case 1: // eD2K keyed by our UserHash + senderIP
			if ourUserHash != ([16]byte{}) && ip4 != nil {
				var keyMat [23]byte
				copy(keyMat[0:16], ourUserHash[:])
				copy(keyMat[16:20], ip4)
				keyMat[20] = obfUDPMagicClient
				copy(keyMat[21:23], pkt[1:3])
				sum = md5.Sum(keyMat[:])
				tryKad = false
				validKey = true
			}
		case 2: // KAD keyed by our per-IP ReceiverVerifyKey
			if receiverVerifyKey != 0 {
				var keyMat [6]byte
				binary.LittleEndian.PutUint32(keyMat[0:4], receiverVerifyKey)
				copy(keyMat[4:6], pkt[1:3])
				sum = md5.Sum(keyMat[:])
				tryKad = true
				validKey = true
			}
		}
		curTry = (curTry + 1) % 3
		if !validKey {
			continue
		}
		dec, err := rc4.NewCipher(sum[:])
		if err != nil {
			continue
		}
		var magicBuf [4]byte
		dec.XORKeyStream(magicBuf[:], pkt[3:7])
		if binary.LittleEndian.Uint32(magicBuf[:]) != obfUDPMagicSyncClient {
			continue
		}
		var padLenBuf [1]byte
		dec.XORKeyStream(padLenBuf[:], pkt[7:8])
		padLen := int(padLenBuf[0])
		off := obfUDPHeaderMin
		if len(pkt)-off <= padLen {
			return pkt, false, 0, 0, false
		}
		if padLen > 0 {
			discard := make([]byte, padLen)
			dec.XORKeyStream(discard, pkt[off:off+padLen])
			off += padLen
		}
		if tryKad {
			if len(pkt)-off <= 8 {
				return pkt, false, 0, 0, false
			}
			var verifyBuf [8]byte
			dec.XORKeyStream(verifyBuf[:], pkt[off:off+8])
			recvKey = binary.LittleEndian.Uint32(verifyBuf[0:4])
			sendKey = binary.LittleEndian.Uint32(verifyBuf[4:8])
			off += 8
		}
		out := make([]byte, len(pkt)-off)
		dec.XORKeyStream(out, pkt[off:])
		return out, tryKad, recvKey, sendKey, true
	}
	return pkt, false, 0, 0, false
}
