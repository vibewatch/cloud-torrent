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
