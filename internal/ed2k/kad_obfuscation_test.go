package ed2k

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestObfuscationClientServerRoundTripAndPlaintextFallback(t *testing.T) {
	var targetHash [16]byte
	for i := range targetHash {
		targetHash[i] = byte(0x10 + i)
	}
	targetHash[5] = 14
	targetHash[14] = 111

	t.Run("obfuscated RC4-drop1024", func(t *testing.T) {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()

		type srvResult struct {
			obf     bool
			opcode  byte
			payload []byte
			err     error
		}
		srvCh := make(chan srvResult, 1)
		go func() {
			conn, obf, err := AcceptMaybeObfuscated(c2, targetHash)
			if err != nil {
				srvCh <- srvResult{err: err}
				return
			}
			_, op, payload, err := ReadPacket(conn)
			if err != nil {
				srvCh <- srvResult{obf: obf, err: err}
				return
			}
			if err := WritePacket(conn, ProtoEDonkey, OpHelloAnswer, []byte("pong-obf")); err != nil {
				srvCh <- srvResult{obf: obf, err: err}
				return
			}
			srvCh <- srvResult{obf: obf, opcode: op, payload: payload}
		}()

		clientConn, err := HandshakeObfuscatedClient(c1, targetHash)
		if err != nil {
			t.Fatalf("HandshakeObfuscatedClient: %v", err)
		}
		if err := WritePacket(clientConn, ProtoEDonkey, OpHello, []byte("hello-obf")); err != nil {
			t.Fatalf("WritePacket: %v", err)
		}
		_, replyOp, replyPayload, err := ReadPacket(clientConn)
		if err != nil {
			t.Fatalf("ReadPacket reply: %v", err)
		}
		res := <-srvCh
		if res.err != nil {
			t.Fatalf("server error: %v", res.err)
		}
		if !res.obf {
			t.Fatalf("expected server to detect obfuscated handshake")
		}
		if res.opcode != OpHello || string(res.payload) != "hello-obf" {
			t.Fatalf("unexpected server packet: op=0x%02x payload=%q", res.opcode, string(res.payload))
		}
		if replyOp != OpHelloAnswer || string(replyPayload) != "pong-obf" {
			t.Fatalf("unexpected client reply: op=0x%02x payload=%q", replyOp, string(replyPayload))
		}
	})

	t.Run("plaintext fallback", func(t *testing.T) {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()

		srvCh := make(chan struct {
			obf     bool
			opcode  byte
			payload []byte
			err     error
		}, 1)
		go func() {
			conn, obf, err := AcceptMaybeObfuscated(c2, targetHash)
			if err != nil {
				srvCh <- struct {
					obf     bool
					opcode  byte
					payload []byte
					err     error
				}{err: err}
				return
			}
			_, op, payload, err := ReadPacket(conn)
			srvCh <- struct {
				obf     bool
				opcode  byte
				payload []byte
				err     error
			}{obf: obf, opcode: op, payload: payload, err: err}
		}()

		if err := WritePacket(c1, ProtoEDonkey, OpHello, []byte("plain")); err != nil {
			t.Fatalf("WritePacket plain: %v", err)
		}
		res := <-srvCh
		if res.err != nil {
			t.Fatalf("server plain error: %v", res.err)
		}
		if res.obf {
			t.Fatalf("expected plaintext detection, got obfuscated")
		}
		if res.opcode != OpHello || string(res.payload) != "plain" {
			t.Fatalf("unexpected plain packet: op=0x%02x payload=%q", res.opcode, string(res.payload))
		}
	})
}

func TestParseNodesDatV2AndKadID(t *testing.T) {
	// Build a minimal valid v2 nodes.dat with 1 verified public contact.
	var buf bytes.Buffer
	binary.Write(&buf, binary.LittleEndian, uint32(0)) // v1+ marker
	binary.Write(&buf, binary.LittleEndian, uint32(2)) // version 2
	binary.Write(&buf, binary.LittleEndian, uint32(1)) // 1 contact

	var rawHash [16]byte
	for i := range rawHash {
		rawHash[i] = byte(i + 1)
	}
	id := KadIDFromHash(rawHash)
	buf.Write(id[:])
	// Public IP 1.2.3.4 in eMule host-uint32 LE order (bytes: 4, 3, 2, 1)
	binary.Write(&buf, binary.LittleEndian, uint32(0x01020304))
	binary.Write(&buf, binary.LittleEndian, uint16(4672)) // UDP port
	binary.Write(&buf, binary.LittleEndian, uint16(4662)) // TCP port
	buf.WriteByte(8)                                      // Kad version 8
	binary.Write(&buf, binary.LittleEndian, uint32(0x11223344))
	binary.Write(&buf, binary.LittleEndian, uint32(0x01020304))
	buf.WriteByte(1) // verified

	contacts, err := ParseNodesDat(buf.Bytes())
	if err != nil {
		t.Fatalf("ParseNodesDat: %v", err)
	}
	if len(contacts) != 1 {
		t.Fatalf("expected 1 contact, got %d", len(contacts))
	}
	c := contacts[0]
	if c.ID != id {
		t.Fatalf("id mismatch: got %s want %s", c.ID.String(), id.String())
	}
	if c.IP != "1.2.3.4" || c.UDPPort != 4672 || c.TCPPort != 4662 || c.Version != 8 || !c.Verified {
		t.Fatalf("unexpected contact: %+v", c)
	}

	// Verify XOR distance ordering (CUInt128 word0 = bytes 0..3 little-endian).
	var target, closeID, farID KadID
	target[3] = 0x80
	closeID[3] = 0x81
	farID[3] = 0x00
	if !KadXORLess(closeID, farID, target) {
		t.Fatalf("expected closeID to be closer to target than farID")
	}
	if KadXORLess(farID, closeID, target) {
		t.Fatalf("expected farID not to be closer than closeID")
	}
}

func TestKadBootstrapFindSourcesAndBuddyCallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var idA, idB [16]byte
	idA[0], idA[15] = 0xAA, 0x01
	idB[0], idB[15] = 0xBB, 0x02

	var targetFile [16]byte
	for i := range targetFile {
		targetFile[i] = byte(0x40 + i)
	}
	targetKadID := KadIDFromHash(targetFile)

	// Start remote peer B (serves as bootstrap + routing hub).
	nodeB, err := StartKadNode(KadNodeConfig{
		ListenAddr:    "127.0.0.1:0",
		ID:            KadIDFromHash(idB),
		TCPPort:       55002,
		AllowLoopback: true,
	})
	if err != nil {
		t.Fatalf("StartKadNode B: %v", err)
	}
	defer nodeB.Close()

	// Run custom UDP responder C: answers KADEMLIA2_SEARCH_SOURCE_REQ with KADEMLIA2_SEARCH_RES
	// and captures KADEMLIA_CALLBACK_REQ sent via RequestBuddyCallback.
	pcC, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen C: %v", err)
	}
	defer pcC.Close()
	cPort := uint16(pcC.LocalAddr().(*net.UDPAddr).Port)
	var idC [16]byte
	copy(idC[:], targetFile[:])
	idC[15] ^= 0x01 // very close to targetFile
	kadIDC := KadIDFromHash(idC)

	// Add C to nodeB's routing table so nodeB returns C in KADEMLIA2_RES!
	nodeB.AddContacts([]KadContact{{
		ID:       kadIDC,
		IP:       "127.0.0.1",
		UDPPort:  cPort,
		TCPPort:  55003,
		Version:  8,
		Verified: true,
	}})

	cbReceivedCh := make(chan []byte, 1)
	go func() {
		buf := make([]byte, 4096)
		for {
			_ = pcC.SetReadDeadline(time.Now().Add(5 * time.Second))
			n, from, err := pcC.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 2 || buf[0] != ProtoKad {
				continue
			}
			switch buf[1] {
			case OpKad2SearchSourceReq:
				// Build KADEMLIA2_SEARCH_RES:
				// [16B senderID][16B targetID][2B count=1]
				// [16B answerID][1B tagCount=3]:
				//   TAG_SOURCETYPE (0xFF)=1, TAG_SOURCEIP (0xFE)=127.0.0.1, TAG_SOURCEPORT (0xFD)=55099
				var out bytes.Buffer
				out.Write(kadIDC[:])
				out.Write(targetKadID[:])
				binary.Write(&out, binary.LittleEndian, uint16(1))
				var ansID [16]byte
				ansID[0] = 0x77
				out.Write(ansID[:])
				out.WriteByte(3) // 3 tags
				// TAG_SOURCETYPE (uint8 = 1)
				out.WriteByte(0x09) // TagTypeUint8
				binary.Write(&out, binary.LittleEndian, uint16(1))
				out.WriteByte(kadTagSourceType)
				out.WriteByte(1)
				// TAG_SOURCEIP (uint32 = 127.0.0.1 = 0x7F000001)
				out.WriteByte(0x03) // TagTypeUint32
				binary.Write(&out, binary.LittleEndian, uint16(1))
				out.WriteByte(kadTagSourceIP)
				binary.Write(&out, binary.LittleEndian, uint32(0x7F000001))
				// TAG_SOURCEPORT (uint16 = 55099)
				out.WriteByte(0x08) // TagTypeUint16
				binary.Write(&out, binary.LittleEndian, uint16(1))
				out.WriteByte(kadTagSourcePort)
				binary.Write(&out, binary.LittleEndian, uint16(55099))

				pkt := make([]byte, 2+out.Len())
				pkt[0] = ProtoKad
				pkt[1] = OpKad2SearchRes
				copy(pkt[2:], out.Bytes())
				_, _ = pcC.WriteTo(pkt, from)
			case OpKadCallbackReq:
				cp := make([]byte, n-2)
				copy(cp, buf[2:n])
				select {
				case cbReceivedCh <- cp:
				default:
				}
			}
		}
	}()

	// Start nodeA with nodeB as seed.
	nodeA, err := StartKadNode(KadNodeConfig{
		ListenAddr:    "127.0.0.1:0",
		ID:            KadIDFromHash(idA),
		TCPPort:       55001,
		AllowLoopback: true,
	})
	if err != nil {
		t.Fatalf("StartKadNode A: %v", err)
	}
	defer nodeA.Close()
	nodeA.AddContacts([]KadContact{{
		ID:      nodeB.ID(),
		IP:      "127.0.0.1",
		UDPPort: uint16(nodeB.UDPPort()),
		TCPPort: 55002,
		Version: 8,
	}})

	// 1. Bootstrap nodeA against nodeB.
	if verified := nodeA.Bootstrap(ctx); verified == 0 {
		t.Fatalf("expected Bootstrap to verify at least 1 node, got %d (stats=%+v)", verified, nodeA.Stats())
	}

	// 2. Iterative FindSources should ask nodeB -> learn C -> query C -> receive 127.0.0.1:55099!
	sources, err := nodeA.FindSources(ctx, targetFile, 123456)
	if err != nil {
		t.Fatalf("FindSources: %v", err)
	}
	found := false
	for _, src := range sources {
		if src.Addr == "127.0.0.1:55099" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected source 127.0.0.1:55099 from KAD FindSources, got %+v", sources)
	}

	// 3. Buddy callback request from nodeA to C.
	var buddyHash [16]byte
	buddyHash[0] = 0x55
	if err := nodeA.RequestBuddyCallback(pcC.LocalAddr().String(), buddyHash, targetFile, 55001); err != nil {
		t.Fatalf("RequestBuddyCallback: %v", err)
	}
	select {
	case payload := <-cbReceivedCh:
		if len(payload) < 34 {
			t.Fatalf("short callback payload: %d bytes", len(payload))
		}
		gotPort := binary.LittleEndian.Uint16(payload[32:34])
		if gotPort != 55001 {
			t.Fatalf("unexpected callback port: %d", gotPort)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for KAD buddy callback packet on C")
	}
}

func TestKadFirewalledReqExact2BytesAndPingEchoesSenderPort(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	// Peer responder validating official eMule KADEMLIA_FIREWALLED_REQ (exact 2 bytes: tcpPort)
	// and answering KADEMLIA2_BOOTSTRAP_RES, KADEMLIA_FIREWALLED_RES, and KADEMLIA_FIREWALLED_ACK_RES.
	pcPeer, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen peer: %v", err)
	}
	defer pcPeer.Close()
	peerPort := uint16(pcPeer.LocalAddr().(*net.UDPAddr).Port)
	var peerRawID [16]byte
	peerRawID[0] = 0xAA
	peerID := KadIDFromHash(peerRawID)

	fwReqLenCh := make(chan int, 2)
	fwReqPortCh := make(chan uint16, 2)
	go func() {
		buf := make([]byte, 2048)
		for {
			_ = pcPeer.SetReadDeadline(time.Now().Add(5 * time.Second))
			n, from, err := pcPeer.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 2 || buf[0] != ProtoKad {
				continue
			}
			body := buf[2:n]
			switch buf[1] {
			case OpKad2BootstrapReq:
				var resp bytes.Buffer
				resp.Write(peerID[:])
				binary.Write(&resp, binary.LittleEndian, uint16(4662))
				resp.WriteByte(kadProtocolVersion)
				binary.Write(&resp, binary.LittleEndian, uint16(0))
				pkt := append([]byte{ProtoKad, OpKad2BootstrapRes}, resp.Bytes()...)
				_, _ = pcPeer.WriteTo(pkt, from)

			case OpKad2FirewalledReq:
				fwReqLenCh <- len(body)
				if len(body) == 2 {
					fwReqPortCh <- binary.LittleEndian.Uint16(body[0:2])
					// Reply KADEMLIA_FIREWALLED_RES with 4-byte external IP (127.0.0.1) + ACK.
					var res [6]byte
					res[0] = ProtoKad
					res[1] = OpKad2FirewalledRes
					binary.LittleEndian.PutUint32(res[2:6], 0x7F000001)
					_, _ = pcPeer.WriteTo(res[:], from)
					_, _ = pcPeer.WriteTo([]byte{ProtoKad, OpKad2FirewalledAck}, from)
				}
			}
		}
	}()

	var nodeRawID [16]byte
	nodeRawID[0] = 0x11
	node, err := StartKadNode(KadNodeConfig{
		ListenAddr:    "127.0.0.1:0",
		ID:            KadIDFromHash(nodeRawID),
		TCPPort:       50008,
		AllowLoopback: true,
	})
	if err != nil {
		t.Fatalf("StartKadNode: %v", err)
	}
	defer node.Close()

	node.AddContacts([]KadContact{{
		ID:      peerID,
		IP:      "127.0.0.1",
		UDPPort: peerPort,
		TCPPort: 4662,
		Version: 8,
	}})

	if replied := node.Bootstrap(ctx); replied != 1 {
		t.Fatalf("expected 1 bootstrap reply, got %d", replied)
	}
	select {
	case gotLen := <-fwReqLenCh:
		if gotLen != 2 {
			t.Fatalf("KADEMLIA_FIREWALLED_REQ payload must be exactly 2 bytes, got %d", gotLen)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for KADEMLIA_FIREWALLED_REQ")
	}
	if gotPort := <-fwReqPortCh; gotPort != 50008 {
		t.Fatalf("expected TCP port 50008 in KADEMLIA_FIREWALLED_REQ, got %d", gotPort)
	}

	// Wait briefly for ACK processing.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := node.Stats()
		if st.ExternalIP == "127.0.0.1" && !st.Firewalled {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := node.Stats()
	if st.ExternalIP != "127.0.0.1" {
		t.Fatalf("expected externalIP=127.0.0.1 after Bootstrap, got %q", st.ExternalIP)
	}
	if st.Firewalled {
		t.Fatal("expected Firewalled=false after OpKad2FirewalledAck")
	}

	// Verify OpKad2Ping echoes the sender's UDP port (not the receiver's own port).
	pcPing, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ping socket: %v", err)
	}
	defer pcPing.Close()
	pingPort := uint16(pcPing.LocalAddr().(*net.UDPAddr).Port)
	nodeAddr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: node.UDPPort()}
	if _, err := pcPing.WriteTo([]byte{ProtoKad, OpKad2Ping}, nodeAddr); err != nil {
		t.Fatalf("send ping: %v", err)
	}
	_ = pcPing.SetReadDeadline(time.Now().Add(2 * time.Second))
	respBuf := make([]byte, 64)
	n, _, err := pcPing.ReadFrom(respBuf)
	if err != nil {
		t.Fatalf("read pong: %v", err)
	}
	if n != 4 || respBuf[0] != ProtoKad || respBuf[1] != OpKad2Pong {
		t.Fatalf("unexpected pong packet: len=%d bytes=%x", n, respBuf[:n])
	}
	if echoed := binary.LittleEndian.Uint16(respBuf[2:4]); echoed != pingPort {
		t.Fatalf("OpKad2Pong must echo sender UDP port %d, got %d", pingPort, echoed)
	}
}


func TestQueryServerSourcesRichAndLowIDCallbackDownload(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	fileData := bytes.Repeat([]byte("ed2k-callback-obfu-payload-"), 256)
	fileHash := MD4Sum(fileData)

	var ourHash, peerHash [16]byte
	for i := range ourHash {
		ourHash[i] = byte(0xA0 + i)
		peerHash[i] = byte(0xB0 + i)
	}
	ourHash[5], ourHash[14] = 14, 111
	peerHash[5], peerHash[14] = 14, 111

	// Start our inbound peer listener (handles obfuscation + callback handoff).
	inboundLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen inbound: %v", err)
	}
	defer inboundLn.Close()
	inboundPort := uint16(inboundLn.Addr().(*net.TCPAddr).Port)

	cbConnCh := make(chan net.Conn, 1)
	go func() {
		conn, err := inboundLn.Accept()
		if err != nil {
			return
		}
		ServePeerConnWithOptions(conn, ourHash, inboundPort, PeerServerOptions{
			OnCallbackPeer: func(c net.Conn, remoteHash [16]byte) bool {
				if remoteHash == peerHash {
					cbConnCh <- c
					return true
				}
				return false
			},
		})
	}()

	// Mock eD2K server: grants HighID (0x04030201 >= 16777216), answers OP_GETSOURCES_OBFU
	// with 1 LowID peer (ID=42), and verifies OP_CALLBACKREQUEST(42) is sent.
	srvLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock server: %v", err)
	}
	defer srvLn.Close()

	cbReqCh := make(chan uint32, 1)
	go func() {
		conn, err := srvLn.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, opcode, payload, err := ReadPacket(conn)
			if err != nil {
				return
			}
			switch opcode {
			case OpLoginRequest:
				var idChange [8]byte
				binary.LittleEndian.PutUint32(idChange[0:4], 0x04030201) // HighID
				binary.LittleEndian.PutUint32(idChange[4:8], SrvCapZlib|SrvCapLargeFiles|SrvCapSupportCrypt)
				_ = WritePacket(conn, ProtoEDonkey, OpIDChange, idChange[:])
			case OpGetSourcesObfu, OpGetSources:
				var resp bytes.Buffer
				resp.Write(fileHash[:])
				resp.WriteByte(1) // 1 source (LowID=42)
				binary.Write(&resp, binary.LittleEndian, uint32(42))
				binary.Write(&resp, binary.LittleEndian, uint16(4662))
				resp.WriteByte(PeerCryptSupports | PeerCryptRequests | PeerCryptHasHash)
				resp.Write(peerHash[:])
				unrequested := bytes.Clone(resp.Bytes())
				unrequested[0] ^= 0xff
				_ = WritePacket(conn, ProtoEDonkey, OpFoundSourcesObf, unrequested)
				_ = WritePacket(conn, ProtoEDonkey, OpFoundSourcesObf, resp.Bytes())
			case OpCallbackRequest:
				if len(payload) >= 4 {
					cbReqCh <- binary.LittleEndian.Uint32(payload[0:4])
				}
				return
			}
		}
	}()

	dial := func(dctx context.Context, network, addr string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(dctx, network, addr)
	}

	var lowIDNotified []PeerSource
	res, err := QueryServerSourcesRichTCP(
		ctx, dial, srvLn.Addr().String(), ourHash, inboundPort,
		[]SourceQuery{{Hash: fileHash, Size: int64(len(fileData))}},
		func(fh [16]byte, src PeerSource) {
			if fh == fileHash {
				lowIDNotified = append(lowIDNotified, src)
			}
		},
	)
	if err != nil {
		t.Fatalf("QueryServerSourcesRichTCP: %v", err)
	}
	if !res.HighID || len(res.Sources) != 1 {
		t.Fatalf("expected HighID=true, got %+v", res)
	}
	gotSrcs := res.Sources[fileHash]
	if len(gotSrcs) != 1 || gotSrcs[0].IsHighID() || gotSrcs[0].ClientID != 42 || gotSrcs[0].UserHash != peerHash {
		t.Fatalf("unexpected rich sources: %+v", gotSrcs)
	}
	if len(lowIDNotified) != 1 || lowIDNotified[0].ClientID != 42 {
		t.Fatalf("expected onLowIDCallback to fire for client 42, got %+v", lowIDNotified)
	}
	select {
	case reqID := <-cbReqCh:
		if reqID != 42 {
			t.Fatalf("expected OP_CALLBACKREQUEST for 42, got %d", reqID)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("expected OP_CALLBACKREQUEST to be sent to server")
	}

	// Simulate the LowID peer dialing back our inboundPort using RC4 obfuscation,
	// sending OP_HELLO, and then serving the file when we send OP_REQUESTFILENAME.
	go func() {
		raw, err := net.Dial("tcp", inboundLn.Addr().String())
		if err != nil {
			return
		}
		defer raw.Close()
		obfConn, err := HandshakeObfuscatedClient(raw, ourHash)
		if err != nil {
			return
		}
		if err := WritePacket(obfConn, ProtoEDonkey, OpHello, buildHelloPayload(peerHash, 0, 4662, 0, true)); err != nil {
			return
		}
		// Read OP_HELLOANSWER from our inbound listener.
		if _, _, _, err := ReadPacket(obfConn); err != nil {
			return
		}
		// Now act as peer file server for our downloader on the same connection.
		for {
			_, opcode, payload, err := ReadPacket(obfConn)
			if err != nil {
				return
			}
			switch opcode {
			case OpRequestFileName:
				var out bytes.Buffer
				out.Write(fileHash[:])
				binary.Write(&out, binary.LittleEndian, uint16(len("movie.mkv")))
				out.WriteString("movie.mkv")
				_ = WritePacket(obfConn, ProtoEDonkey, OpReqFileNameAns, out.Bytes())
			case OpSetReqFileID:
				var out bytes.Buffer
				out.Write(fileHash[:])
				binary.Write(&out, binary.LittleEndian, uint16(0)) // single-part complete
				_ = WritePacket(obfConn, ProtoEDonkey, OpFileStatus, out.Bytes())
			case OpStartUploadReq:
				_ = WritePacket(obfConn, ProtoEDonkey, OpAcceptUploadReq, nil)
			case OpRequestParts:
				if len(payload) < 16+24 {
					return
				}
				start0 := binary.LittleEndian.Uint32(payload[16:20])
				end0 := binary.LittleEndian.Uint32(payload[28:32])
				if end0 > start0 && int(end0) <= len(fileData) {
					var out bytes.Buffer
					out.Write(fileHash[:])
					binary.Write(&out, binary.LittleEndian, start0)
					binary.Write(&out, binary.LittleEndian, end0)
					out.Write(fileData[start0:end0])
					_ = WritePacket(obfConn, ProtoEDonkey, OpSendingPart, out.Bytes())
				}
			}
		}
	}()

	// Receive the already-helloed obfuscated callback connection and download via DownloadFromPeerConn!
	var cbConn net.Conn
	select {
	case cbConn = <-cbConnCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for inbound callback connection")
	}
	defer cbConn.Close()

	gotBuf := make([]byte, len(fileData))
	received := int64(0)
	claimed := false
	err = DownloadFromPeerConn(ctx, cbConn, ourHash, inboundPort, true, PeerCallbacks{
		FileHash: fileHash,
		FileSize: int64(len(fileData)),
		ClaimPart: func(peerBitmap []bool) (int, []BlockRange, bool) {
			if claimed {
				return 0, nil, false
			}
			claimed = true
			return 0, []BlockRange{{Start: 0, End: int64(len(fileData))}}, true
		},
		ReleasePart: func(partIndex int, completed bool) {},
		OnBlockData: func(offset int64, data []byte) error {
			copy(gotBuf[offset:], data)
			received += int64(len(data))
			return nil
		},
	})
	if err != nil && err != io.EOF {
		t.Fatalf("DownloadFromPeerConn: %v", err)
	}
	if !bytes.Equal(gotBuf, fileData) {
		t.Fatalf("downloaded data mismatch (received %d/%d bytes)", received, len(fileData))
	}
}

func TestHelloPayloadHighIDAndEMuleMiscOptions1Bitfield(t *testing.T) {
	uh := NewUserHash()
	highID := binary.LittleEndian.Uint32([]byte{139, 217, 229, 154})
	payload := buildHelloPayload(uh, highID, 50008, 50008, true)

	if len(payload) < 27 || payload[0] != 16 {
		t.Fatalf("unexpected OP_HELLO prefix len=%d", len(payload))
	}
	if gotID := binary.LittleEndian.Uint32(payload[17:21]); gotID != highID {
		t.Fatalf("clientID = %d, want HighID %d", gotID, highID)
	}
	if gotPort := binary.LittleEndian.Uint16(payload[21:23]); gotPort != 50008 {
		t.Fatalf("listenPort = %d, want 50008", gotPort)
	}
	r := bytes.NewReader(payload[23:])
	var tagCount uint32
	if err := binary.Read(r, binary.LittleEndian, &tagCount); err != nil {
		t.Fatalf("read tagCount: %v", err)
	}
	tags, err := ReadTags(r, tagCount)
	if err != nil {
		t.Fatalf("ReadTags: %v", err)
	}
	var misc1 uint32
	foundMisc1 := false
	for _, tag := range tags {
		if tag.ID == CTEMuleMiscOpts1 {
			misc1 = uint32(tag.Uint64)
			foundMisc1 = true
		}
	}
	if !foundMisc1 {
		t.Fatal("missing CT_EMULE_MISCOPTIONS1 tag in OP_HELLO")
	}
	if (misc1>>16)&0x0F != 0 {
		t.Fatalf("SupportSecIdent must be 0, got %d (misc1=0x%08x)", (misc1>>16)&0x0F, misc1)
	}
	if (misc1>>8)&0x0F != 0 {
		t.Fatalf("ExtendedRequestsVer must be 0, got %d (misc1=0x%08x)", (misc1>>8)&0x0F, misc1)
	}
	if (misc1>>28)&0x01 != 1 {
		t.Fatalf("UnicodeSupport bit 28 must be 1 (misc1=0x%08x)", misc1)
	}
	if (misc1>>20)&0x0F != 1 {
		t.Fatalf("DataCompVer must be 1 (misc1=0x%08x)", misc1)
	}
}

func TestParseKadSearchResBuddyType3DirectUDPType6AndDirectCallbackWire(t *testing.T) {
	var targetFile [16]byte
	for i := range targetFile {
		targetFile[i] = byte(0x21 + i)
	}
	targetKad := KadIDFromHash(targetFile)

	// Build KADEMLIA2_SEARCH_RES with 4 real-world eMule entries:
	//  1. type=3 firewalled w/ KAD Buddy (0xFB=BuddyIP in network byte order per eMule Search.cpp, 0xFA=BuddyPort, 0xF8=32-hex TAG_BUDDYHASH, + unknown BSOB tag)
	//  2. type=6 firewalled w/ Direct UDP Callback (0xFE=IP in Kademlia host order, 0xFC=UDPPort, 0xF3=0x0B)
	//  3. type=4 non-firewalled modern HighID TCP (0xFE=IP, 0xFD=TCPPort, 0xFC=UDPPort for OP_REASKFILEPING)
	//  4. type=2 deprecated source type (must be ignored per eMule DownloadQueue.cpp)
	var body bytes.Buffer
	body.Write(make([]byte, 16)) // senderID
	body.Write(targetKad[:])
	_ = binary.Write(&body, binary.LittleEndian, uint16(4))

	writeTagHdr := func(tType, id byte) {
		body.WriteByte(tType)
		_ = binary.Write(&body, binary.LittleEndian, uint16(1))
		body.WriteByte(id)
	}

	// Entry 1: type=3 Buddy (TAG_SERVERIP is Winsock sin_addr.s_addr network byte order: [80, 29, 84, 188])
	var ans1 [16]byte
	ans1[0] = 0x11
	body.Write(ans1[:])
	body.WriteByte(6) // 6 tags including BSOB
	writeTagHdr(TagTypeUint8, kadTagSourceType)
	body.WriteByte(3)
	writeTagHdr(TagTypeUint32, kadTagServerIP)
	body.Write([]byte{80, 29, 84, 188}) // 80.29.84.188 in network byte order (sin_addr.s_addr)
	writeTagHdr(TagTypeUint16, kadTagServerPort)
	_ = binary.Write(&body, binary.LittleEndian, uint16(41619))
	writeTagHdr(TagTypeString, kadTagBuddyHash)
	buddyHex := "F74D96F11AD2D207A39CAC1F5D21D86B"
	_ = binary.Write(&body, binary.LittleEndian, uint16(len(buddyHex)))
	body.WriteString(buddyHex)
	writeTagHdr(TagTypeBSOB, 0xEE) // unknown BSOB tag must not break parsing
	body.WriteByte(3)
	body.Write([]byte{1, 2, 3})
	writeTagHdr(TagTypeUint8, kadTagEncryption)
	body.WriteByte(0x03)

	// Entry 2: type=6 Direct UDP Callback
	var ans2 [16]byte
	ans2[0] = 0x22
	body.Write(ans2[:])
	body.WriteByte(4)
	writeTagHdr(TagTypeUint8, kadTagSourceType)
	body.WriteByte(6)
	writeTagHdr(TagTypeUint32, kadTagSourceIP)
	_ = binary.Write(&body, binary.LittleEndian, uint32(0x7D555728)) // 125.85.87.40
	writeTagHdr(TagTypeUint16, kadTagSourceUPort)
	_ = binary.Write(&body, binary.LittleEndian, uint16(38419))
	writeTagHdr(TagTypeUint8, kadTagEncryption)
	body.WriteByte(PeerCryptSupports | PeerCryptRequests | PeerCryptDirectUDP)

	// Entry 3: type=4 Direct TCP HighID + UDP port for OP_REASKFILEPING
	var ans3 [16]byte
	ans3[0] = 0x33
	body.Write(ans3[:])
	body.WriteByte(4)
	writeTagHdr(TagTypeUint8, kadTagSourceType)
	body.WriteByte(4)
	writeTagHdr(TagTypeUint32, kadTagSourceIP)
	_ = binary.Write(&body, binary.LittleEndian, uint32(0x1BDF3EBE)) // 27.223.62.190
	writeTagHdr(TagTypeUint16, kadTagSourcePort)
	_ = binary.Write(&body, binary.LittleEndian, uint16(22929))
	writeTagHdr(TagTypeUint16, kadTagSourceUPort)
	_ = binary.Write(&body, binary.LittleEndian, uint16(22939))

	// Entry 4: deprecated type=2 must be skipped
	var ans4 [16]byte
	ans4[0] = 0x44
	body.Write(ans4[:])
	body.WriteByte(3)
	writeTagHdr(TagTypeUint8, kadTagSourceType)
	body.WriteByte(2)
	writeTagHdr(TagTypeUint32, kadTagSourceIP)
	_ = binary.Write(&body, binary.LittleEndian, uint32(0xCB007163)) // 203.0.113.99
	writeTagHdr(TagTypeUint16, kadTagSourcePort)
	_ = binary.Write(&body, binary.LittleEndian, uint16(4662))

	gotTarget, srcs, _ := parseKadSearchRes(body.Bytes(), false)
	if gotTarget != targetKad {
		t.Fatalf("target mismatch")
	}
	if len(srcs) != 3 {
		t.Fatalf("expected 3 parsed KAD sources (type=2 ignored), got %d: %+v", len(srcs), srcs)
	}
	if !srcs[0].HasBuddy || srcs[0].BuddyAddr != "80.29.84.188:41619" || srcs[0].Addr != "" {
		t.Fatalf("unexpected type=3 buddy source: %+v", srcs[0])
	}
	if !srcs[1].HasDirectUDP || srcs[1].UDPAddr != "125.85.87.40:38419" || srcs[1].Addr != "" {
		t.Fatalf("unexpected type=6 direct UDP source: %+v", srcs[1])
	}
	if !srcs[2].IsHighID() || srcs[2].Addr != "27.223.62.190:22929" || srcs[2].UDPAddr != "27.223.62.190:22939" {
		t.Fatalf("unexpected type=4 HighID source (expected UDPAddr populated): %+v", srcs[2])
	}

	// Verify RequestBuddyCallback sends fileHash in CUInt128 order AND RequestDirectCallback sends 0xC5 0x95.
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	defer pc.Close()
	node, err := StartKadNode(KadNodeConfig{
		ListenAddr:    "127.0.0.1:0",
		ID:            NewRandomKadID(),
		TCPPort:       50008,
		AllowLoopback: true,
	})
	if err != nil {
		t.Fatalf("StartKadNode: %v", err)
	}
	defer node.Close()

	if err := node.RequestBuddyCallback(pc.LocalAddr().String(), srcs[0].BuddyID, targetFile, 50008); err != nil {
		t.Fatalf("RequestBuddyCallback: %v", err)
	}
	buf := make([]byte, 256)
	_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatalf("read buddy callback: %v", err)
	}
	if n != 36 || buf[0] != ProtoKad || buf[1] != OpKadCallbackReq {
		t.Fatalf("unexpected buddy callback header: n=%d proto=0x%x op=0x%x", n, buf[0], buf[1])
	}
	wantBuddyRaw, _ := hex.DecodeString(buddyHex)
	if !bytes.Equal(buf[2:18], wantBuddyRaw) {
		t.Fatalf("buddy callback buddyID must match TAG_BUDDYHASH raw wire bytes without swapping: got %x want %x", buf[2:18], wantBuddyRaw)
	}
	if !bytes.Equal(buf[18:34], targetKad[:]) {
		t.Fatalf("buddy callback fileHash not in CUInt128 wire order: got %x want %x", buf[18:34], targetKad[:])
	}

	uh := NewUserHash()
	if err := node.RequestDirectCallback(pc.LocalAddr().String(), uh, 50008, PeerCryptSupports|PeerCryptRequests); err != nil {
		t.Fatalf("RequestDirectCallback: %v", err)
	}
	_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err = pc.ReadFrom(buf)
	if err != nil {
		t.Fatalf("read direct callback: %v", err)
	}
	if n != 21 || buf[0] != ProtoEMule || buf[1] != OpDirectCallbackReq {
		t.Fatalf("unexpected direct callback packet: n=%d proto=0x%x op=0x%x", n, buf[0], buf[1])
	}
	if gotPort := binary.LittleEndian.Uint16(buf[2:4]); gotPort != 50008 {
		t.Fatalf("direct callback tcp port = %d, want 50008", gotPort)
	}
	if !bytes.Equal(buf[4:20], uh[:]) || buf[20] != (PeerCryptSupports|PeerCryptRequests) {
		t.Fatalf("direct callback userHash/crypt mismatch")
	}
}

func TestDownloadFromPeerConnQueuedAndImmediateAcceptCallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	fileData := bytes.Repeat([]byte("EMULE-CALLBACK-DATA-"), 256)
	fileHash := MD4Sum(fileData)
	peerHash := NewUserHash()
	peerHash[0] = 16 // In HELLOANSWER this is a hash byte, not a length prefix.
	ourHash := NewUserHash()

	tcpPair := func(t *testing.T) (net.Conn, net.Conn) {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer ln.Close()
		accepted := make(chan net.Conn, 1)
		go func() {
			c, aErr := ln.Accept()
			if aErr == nil {
				accepted <- c
			}
		}()
		client, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		return client, <-accepted
	}

	// Part A: Outbound dial receives OP_QUEUERANKING + SX2 rich peer, invokes OnQueued(peerHash, rank=7) and OnRichSources.
	c1, c2 := tcpPair(t)
	go func() {
		defer c2.Close()
		for {
			_, op, _, err := ReadPacket(c2)
			if err != nil {
				return
			}
			switch op {
			case OpHello:
				_ = WritePacket(c2, ProtoEDonkey, OpHelloAnswer, buildHelloPayload(peerHash, 0x01020304, 4662, 0, false))
			case OpRequestFileName:
				var ans bytes.Buffer
				ans.Write(fileHash[:])
				_ = binary.Write(&ans, binary.LittleEndian, uint16(4))
				ans.WriteString("a.ts")
				_ = WritePacket(c2, ProtoEDonkey, OpReqFileNameAns, ans.Bytes())
			case OpSetReqFileID:
				var st bytes.Buffer
				st.Write(fileHash[:])
				_ = binary.Write(&st, binary.LittleEndian, uint16(0))
				_ = WritePacket(c2, ProtoEDonkey, OpFileStatus, st.Bytes())
			case OpRequestSources2:
				// SX2 v2 record (29 bytes): ip + port + srvIP + srvPort + 16B hash + 1B crypt
				var sx bytes.Buffer
				sx.WriteByte(2)
				sx.Write(fileHash[:])
				_ = binary.Write(&sx, binary.LittleEndian, uint16(1))
				sx.Write([]byte{8, 8, 8, 8})
				_ = binary.Write(&sx, binary.LittleEndian, uint16(4662))
				sx.Write(make([]byte, 6))
				sx.Write(peerHash[:])
				sx.WriteByte(PeerCryptSupports | PeerCryptRequests)
				_ = WritePacket(c2, ProtoEMule, OpAnswerSources2, sx.Bytes())
			case OpStartUploadReq:
				var qr [12]byte
				binary.LittleEndian.PutUint16(qr[0:2], 7)
				_ = WritePacket(c2, ProtoEMule, OpQueueRanking, qr[:])
				return // Real eMule closes TCP after placing client in upload queue
			}
		}
	}()

	var gotQueuedHash [16]byte
	var gotRank uint16
	var gotSX []PeerSource
	_ = DownloadFromPeerConn(ctx, c1, ourHash, 50008, false, PeerCallbacks{
		FileHash: fileHash,
		FileSize: int64(len(fileData)),
		FileName: "a.ts",
		OnRichSources: func(srcs []PeerSource) {
			gotSX = append(gotSX, srcs...)
		},
		OnQueued: func(remoteUserHash [16]byte, hasUserHash bool, queueRank uint16) {
			if hasUserHash {
				gotQueuedHash = remoteUserHash
			}
			gotRank = queueRank
		},
	})
	_ = c1.Close()

	if gotQueuedHash != peerHash || gotRank != 7 {
		t.Fatalf("OnQueued mismatch: hashMatch=%v rank=%d", gotQueuedHash == peerHash, gotRank)
	}
	if len(gotSX) != 1 || !gotSX[0].HasUserHash || gotSX[0].UserHash != peerHash || gotSX[0].CryptOptions != (PeerCryptSupports|PeerCryptRequests) {
		t.Fatalf("SX2 rich source mismatch: %+v", gotSX)
	}

	// Part B: Inbound callback peer immediately sends OP_ACCEPTUPLOADREQ (0x55) right after OP_HELLOANSWER!
	in1, in2 := tcpPair(t)
	go func() {
		defer in2.Close()
		// Peer immediately grants upload slot without waiting for OP_STARTUPLOADREQ.
		_ = WritePacket(in2, ProtoEDonkey, OpAcceptUploadReq, nil)
		for {
			_, op, payload, err := ReadPacket(in2)
			if err != nil {
				return
			}
			if op == OpRequestParts && len(payload) >= 40 {
				start0 := binary.LittleEndian.Uint32(payload[16:20])
				end0 := binary.LittleEndian.Uint32(payload[28:32])
				var out bytes.Buffer
				out.Write(fileHash[:])
				_ = binary.Write(&out, binary.LittleEndian, start0)
				_ = binary.Write(&out, binary.LittleEndian, end0)
				out.Write(fileData[start0:end0])
				_ = WritePacket(in2, ProtoEDonkey, OpSendingPart, out.Bytes())
				return
			}
		}
	}()

	got := make([]byte, len(fileData))
	claimed := false
	err := DownloadFromPeerConn(ctx, in1, ourHash, 50008, true, PeerCallbacks{
		FileHash: fileHash,
		FileSize: int64(len(fileData)),
		ClaimPart: func(peerBitmap []bool) (int, []BlockRange, bool) {
			if claimed {
				return 0, nil, false
			}
			claimed = true
			return 0, []BlockRange{{Start: 0, End: int64(len(fileData))}}, true
		},
		ReleasePart: func(partIndex int, completed bool) {},
		OnBlockData: func(offset int64, data []byte) error {
			copy(got[offset:], data)
			return nil
		},
	})
	_ = in1.Close()
	if err != nil && err != io.EOF {
		t.Fatalf("inbound immediate accept download failed: %v", err)
	}
	if !bytes.Equal(got, fileData) {
		t.Fatal("inbound immediate accept downloaded bytes mismatch")
	}
}

func TestUDPObfuscationRoundTripKadInboundAndStaleEviction(t *testing.T) {
	ourKadID := NewRandomKadID()
	ourUserHash := NewUserHash()
	remoteHash := NewUserHash()
	pubIP := net.IPv4(139, 217, 229, 154)

	// 1. eD2K UDP RC4-MD5 encrypt/decrypt round-trip (OP_DIRECTCALLBACKREQ)
	plainDirect := make([]byte, 21)
	plainDirect[0] = ProtoEMule
	plainDirect[1] = OpDirectCallbackReq
	binary.LittleEndian.PutUint16(plainDirect[2:4], 50008)
	copy(plainDirect[4:20], ourUserHash[:])
	plainDirect[20] = PeerCryptSupports | PeerCryptRequests

	encED2K, err := EncryptED2KUDPPacket(plainDirect, remoteHash, pubIP)
	if err != nil {
		t.Fatalf("EncryptED2KUDPPacket: %v", err)
	}
	if isReservedUDPProtocolMarker(encED2K[0]) {
		t.Fatalf("obfuscated marker collided with plaintext protocol byte: 0x%x", encED2K[0])
	}
	dec, isKad, _, _, ok := DecryptClientUDPPacket(encED2K, KadID{}, remoteHash, pubIP, 0)
	if !ok || isKad || !bytes.Equal(dec, plainDirect) {
		t.Fatalf("DecryptClientUDPPacket eD2K mismatch: ok=%v isKad=%v got=%x want=%x", ok, isKad, dec, plainDirect)
	}

	// 2. KAD UDP RC4-MD5 encrypt/decrypt (both targetKadID and receiverVerifyKey modes)
	kadPing := []byte{ProtoKad, OpKad2Ping}
	encKadID, err := EncryptKadUDPPacket(kadPing, ourKadID, 0x11223344, 0x55667788)
	if err != nil {
		t.Fatalf("EncryptKadUDPPacket(id): %v", err)
	}
	dec, isKad, rk, sk, ok := DecryptClientUDPPacket(encKadID, ourKadID, ourUserHash, pubIP, 0)
	if !ok || !isKad || rk != 0x11223344 || sk != 0x55667788 || !bytes.Equal(dec, kadPing) {
		t.Fatalf("DecryptClientUDPPacket KAD(id) mismatch: ok=%v isKad=%v rk=0x%x sk=0x%x", ok, isKad, rk, sk)
	}
	encKadKey, err := EncryptKadUDPPacket(kadPing, KadID{}, 0xAABBCCDD, 0x12345678)
	if err != nil {
		t.Fatalf("EncryptKadUDPPacket(key): %v", err)
	}
	dec, isKad, rk, sk, ok = DecryptClientUDPPacket(encKadKey, ourKadID, ourUserHash, pubIP, 0xAABBCCDD)
	if !ok || !isKad || rk != 0xAABBCCDD || sk != 0x12345678 || !bytes.Equal(dec, kadPing) {
		t.Fatalf("DecryptClientUDPPacket KAD(key) mismatch: ok=%v isKad=%v rk=0x%x sk=0x%x", ok, isKad, rk, sk)
	}

	// 3. Live KadNode decrypts obfuscated KADEMLIA2_PING and replies KADEMLIA2_PONG,
	//    and RequestDirectCallbackWithOptions sends encrypted OP_DIRECTCALLBACKREQ when requested.
	node, err := StartKadNode(KadNodeConfig{
		ID:            ourKadID,
		UserHash:      ourUserHash,
		ListenAddr:    "127.0.0.1:0",
		TCPPort:       50008,
		AllowLoopback: true,
	})
	if err != nil {
		t.Fatalf("StartKadNode: %v", err)
	}
	defer node.Close()
	node.SetExternalIP(net.IPv4(127, 0, 0, 1))

	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	defer pc.Close()

	nodeAddr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: node.Stats().UDPPort}
	if _, err := pc.WriteTo(encKadID, nodeAddr); err != nil {
		t.Fatalf("send obfuscated kad ping: %v", err)
	}
	buf := make([]byte, 256)
	_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatalf("read kad pong for obfuscated ping: %v", err)
	}
	decPong, isKadPong, pongRK, pongSK, okPong := DecryptClientUDPPacket(buf[:n], KadID{}, [16]byte{}, net.IPv4(127, 0, 0, 1), 0x55667788)
	if !okPong || !isKadPong || pongRK != 0x55667788 || pongSK == 0 || len(decPong) != 4 || decPong[0] != ProtoKad || decPong[1] != OpKad2Pong {
		t.Fatalf("expected encrypted KADEMLIA2_PONG reply keyed by peerSendKey, ok=%v isKad=%v rk=0x%x sk=0x%x len=%d raw=%x", okPong, isKadPong, pongRK, pongSK, len(decPong), buf[:n])
	}
	wantPort := uint16(pc.LocalAddr().(*net.UDPAddr).Port)
	if gotPort := binary.LittleEndian.Uint16(decPong[2:4]); gotPort != wantPort {
		t.Fatalf("expected echoed UDP port %d, got %d", wantPort, gotPort)
	}

	if err := node.RequestDirectCallbackWithOptions(pc.LocalAddr().String(), ourUserHash, 50008, PeerCryptSupports|PeerCryptRequests, remoteHash, true, PeerCryptSupports|PeerCryptRequests); err != nil {
		t.Fatalf("RequestDirectCallbackWithOptions: %v", err)
	}
	_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err = pc.ReadFrom(buf)
	if err != nil {
		t.Fatalf("read encrypted direct callback: %v", err)
	}
	decCB, isKadCB, _, _, okCB := DecryptClientUDPPacket(buf[:n], KadID{}, remoteHash, net.IPv4(127, 0, 0, 1), 0)
	if !okCB || isKadCB || len(decCB) != 21 || decCB[0] != ProtoEMule || decCB[1] != OpDirectCallbackReq {
		t.Fatalf("expected RC4-MD5 encrypted OP_DIRECTCALLBACKREQ, ok=%v isKad=%v len=%d", okCB, isKadCB, len(decCB))
	}

	// 4. markContactsFailed demotes Verified at 3 failures and evicts stale verified contacts at 8 failures.
	deadKey := "198.51.100.10:4672"
	node.mu.Lock()
	node.contacts[deadKey] = &KadContact{
		ID:           NewRandomKadID(),
		IP:           "198.51.100.10",
		UDPPort:      4672,
		Verified:     true,
		SuccessCount: 5,
	}
	node.mu.Unlock()
	for range 3 {
		node.markContactsFailed([]string{deadKey})
	}
	node.mu.RLock()
	c := node.contacts[deadKey]
	if c == nil || c.Verified {
		node.mu.RUnlock()
		t.Fatalf("expected Verified cleared after 3 failures, got %+v", c)
	}
	node.mu.RUnlock()
	for range 5 {
		node.markContactsFailed([]string{deadKey})
	}
	node.mu.RLock()
	_, stillPresent := node.contacts[deadKey]
	node.mu.RUnlock()
	if stillPresent {
		t.Fatal("expected persistently dead verified contact to be evicted after 8 failures")
	}
}

func TestReaskRepliesStayWithOriginalFile(t *testing.T) {
	peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	// Force UDP to choose another port on the requested interface.
	node, err := StartKadNode(KadNodeConfig{ListenAddr: peer.LocalAddr().String(), AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	if addr := node.conn.LocalAddr().(*net.UDPAddr); !addr.IP.IsLoopback() || addr.Port == peer.LocalAddr().(*net.UDPAddr).Port {
		t.Fatalf("unexpected UDP fallback: %v", addr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	type reply struct {
		ReaskResult
		err error
	}
	first := make(chan reply, 1)
	go func() {
		res, err := node.SendReaskFilePing(ctx, peer.LocalAddr().String(), [16]byte{1}, [16]byte{}, false, 0)
		first <- reply{res, err}
	}()
	var packet [64]byte
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	_, from, err := peer.ReadFromUDP(packet[:])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := node.SendReaskFilePing(ctx, peer.LocalAddr().String(), [16]byte{2}, [16]byte{}, false, 0); err == nil {
		t.Fatal("sent a second file request to a peer with a pending reply")
	}
	// The first ACK declares nine parts but omits their bitmap.
	node.handleEMuleUDPPacket(peer.LocalAddr().(*net.UDPAddr), OpReaskAck, []byte{9, 0, 7, 0})
	if _, err := peer.WriteToUDP([]byte{ProtoEMule, OpReaskAck, 9, 0, 0xff, 1, 42, 0}, from); err != nil {
		t.Fatal(err)
	}
	if got := <-first; got.err != nil || !got.Responded || got.QueueRank != 42 {
		t.Fatalf("original file got %+v", got)
	}
}

func TestRequiredObfuscationDoesNotFallBackToPlaintext(t *testing.T) {
	src := PeerSource{Addr: "127.0.0.1:4662", CryptOptions: PeerCryptRequires}
	err := DownloadFromPeerSource(context.Background(), func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("dialed despite missing required peer hash")
		return nil, nil
	}, src, NewUserHash(), 4662, PeerCallbacks{})
	if err == nil {
		t.Fatal("accepted a peer missing its required hash")
	}
	node, err := StartKadNode(KadNodeConfig{ListenAddr: "127.0.0.1:0", AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	peer, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	call := func(hash [16]byte, flags byte) error {
		return node.RequestDirectCallbackWithOptions(peer.LocalAddr().String(), hash, 4662, 0, NewUserHash(), true, flags)
	}
	if err := call([16]byte{1}, PeerCryptRequires); err == nil {
		t.Fatal("sent required-obfuscation callback without a public IP")
	}
	if err := call([16]byte{2}, PeerCryptRequests); err != nil {
		t.Fatal(err)
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	var packet [64]byte
	n, _, err := peer.ReadFrom(packet[:])
	if err != nil || n != 21 || packet[0] != ProtoEMule || packet[4] != 2 {
		t.Fatalf("expected only the optional callback, got %x (%v)", packet[:n], err)
	}
}

func TestKadSearchKeywordsAndReaskPing(t *testing.T) {
	// 1. Verify primary keyword selection prefers title tokens over generic resolution/year tags.
	primary, tokens := KadKeywordTokens("消失的人 2160p WEB-DL")
	if primary != "消失的人" || len(tokens) != 4 {
		t.Fatalf("unexpected CJK tokenization: primary=%q tokens=%v", primary, tokens)
	}
	primaryEn, tokensEn := KadKeywordTokens("Dune 2024 1080p")
	if primaryEn != "dune" || len(tokensEn) != 3 {
		t.Fatalf("unexpected EN tokenization: primary=%q tokens=%v", primaryEn, tokensEn)
	}

	// 2. End-to-end SearchKeywords with outbound KAD UDP encryption enabled.
	targetKeywordID := KadKeywordID("消失的人")
	responderID := targetKeywordID
	responderID[15] ^= 0x01

	pcResp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen responder: %v", err)
	}
	defer pcResp.Close()
	respPort := uint16(pcResp.LocalAddr().(*net.UDPAddr).Port)

	var fileHashA, fileHashB [16]byte
	fileHashA[0], fileHashA[15] = 0xAA, 0x01
	fileHashB[0], fileHashB[15] = 0xBB, 0x02
	fileKadA := KadIDFromHash(fileHashA)
	fileKadB := KadIDFromHash(fileHashB)

	sawEncryptedKeyReq := make(chan bool, 1)
	go func() {
		buf := make([]byte, 4096)
		for {
			_ = pcResp.SetReadDeadline(time.Now().Add(4 * time.Second))
			n, from, err := pcResp.ReadFrom(buf)
			if err != nil {
				return
			}
			pkt := buf[:n]
			wasEncrypted := false
			if pkt[0] != ProtoKad {
				plain, isKad, _, _, ok := DecryptClientUDPPacket(pkt, responderID, [16]byte{}, from.(*net.UDPAddr).IP, 0)
				if !ok || !isKad || len(plain) < 2 {
					continue
				}
				pkt = plain
				wasEncrypted = true
			}
			switch pkt[1] {
			case OpKad2Req:
				var out bytes.Buffer
				out.Write(targetKeywordID[:])
				out.WriteByte(0)
				resp := append([]byte{ProtoKad, OpKad2Res}, out.Bytes()...)
				_, _ = pcResp.WriteTo(resp, from)
			case OpKad2SearchKeyReq:
				select {
				case sawEncryptedKeyReq <- wasEncrypted:
				default:
				}
				var out bytes.Buffer
				out.Write(responderID[:])
				out.Write(targetKeywordID[:])
				_ = binary.Write(&out, binary.LittleEndian, uint16(2))
				writeTag := func(tagType, tagID byte) {
					out.WriteByte(tagType)
					_ = binary.Write(&out, binary.LittleEndian, uint16(1))
					out.WriteByte(tagID)
				}
				// Hit A: matches both "消失的人" and "2160p", >4GiB size via FTFileSize + FTFileSizeHi
				out.Write(fileKadA[:])
				out.WriteByte(6)
				nameA := "消失的人.2026.2160p.WEB-DL.mkv"
				writeTag(TagTypeString, FTFileName)
				_ = binary.Write(&out, binary.LittleEndian, uint16(len(nameA)))
				out.WriteString(nameA)
				writeTag(TagTypeUint32, FTFileSize)
				_ = binary.Write(&out, binary.LittleEndian, uint32(0x10000000))
				writeTag(TagTypeUint32, FTFileSizeHi)
				_ = binary.Write(&out, binary.LittleEndian, uint32(1)) // 4GiB + 256MiB
				writeTag(TagTypeString, FTFileType)
				_ = binary.Write(&out, binary.LittleEndian, uint16(len("Video")))
				out.WriteString("Video")
				writeTag(TagTypeUint32, FTSources)
				_ = binary.Write(&out, binary.LittleEndian, uint32(25))
				writeTag(TagTypeUint32, FTCompleteSources)
				_ = binary.Write(&out, binary.LittleEndian, uint32(12))

				// Hit B: matches only "消失的人" (not "2160p"), should be filtered out when exact match exists
				out.Write(fileKadB[:])
				out.WriteByte(3)
				nameB := "消失的人.720p.mp4"
				writeTag(TagTypeString, FTFileName)
				_ = binary.Write(&out, binary.LittleEndian, uint16(len(nameB)))
				out.WriteString(nameB)
				writeTag(TagTypeUint32, FTFileSize)
				_ = binary.Write(&out, binary.LittleEndian, uint32(500<<20))
				writeTag(TagTypeUint32, FTSources)
				_ = binary.Write(&out, binary.LittleEndian, uint32(3))

				resp := append([]byte{ProtoKad, OpKad2SearchRes}, out.Bytes()...)
				_, _ = pcResp.WriteTo(resp, from)
			}
		}
	}()

	node, err := StartKadNode(KadNodeConfig{
		ID:                NewRandomKadID(),
		UserHash:          NewUserHash(),
		ListenAddr:        "127.0.0.1:0",
		TCPPort:           50008,
		AllowLoopback:     true,
		ObfuscateOutbound: true,
	})
	if err != nil {
		t.Fatalf("StartKadNode: %v", err)
	}
	defer node.Close()
	node.AddContacts([]KadContact{{
		ID:       responderID,
		IP:       "127.0.0.1",
		UDPPort:  respPort,
		TCPPort:  4662,
		Version:  8,
		Verified: true,
	}})

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	hits, err := node.SearchKeywords(ctx, "消失的人 2160p")
	if err != nil {
		t.Fatalf("SearchKeywords: %v", err)
	}
	select {
	case enc := <-sawEncryptedKeyReq:
		if !enc {
			t.Fatal("expected outbound KADEMLIA2_SEARCH_KEY_REQ to be RC4-MD5 encrypted for v8 contact")
		}
	default:
		t.Fatal("responder never received KADEMLIA2_SEARCH_KEY_REQ")
	}
	if len(hits) != 1 {
		t.Fatalf("expected 1 exact multi-token KAD hit, got %d: %+v", len(hits), hits)
	}
	wantSize := int64((uint64(1) << 32) | 0x10000000)
	if hits[0].Hash != fileHashA || hits[0].Size != wantSize || hits[0].Sources != 25 || hits[0].CompleteSources != 12 || hits[0].FileType != "Video" {
		t.Fatalf("unexpected KAD hit: %+v (wantSize=%d)", hits[0], wantSize)
	}

	// 3. End-to-end SendReaskFilePing receiving OP_REASKACK with queue rank 42.
	pcPeer, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen peer udp: %v", err)
	}
	defer pcPeer.Close()
	go func() {
		buf := make([]byte, 256)
		_ = pcPeer.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, from, err := pcPeer.ReadFrom(buf)
		// UDPv4 OP_REASKFILEPING is 22 bytes: [0xC5][0x90][16B hash][2B partCount=0][2B completeSources=0]
		if err != nil || n != 22 || buf[0] != ProtoEMule || buf[1] != OpReaskFilePing ||
			[16]byte(buf[2:18]) != fileHashA || binary.LittleEndian.Uint32(buf[18:22]) != 0 {
			return
		}
		var ack [4]byte
		ack[0] = ProtoEMule
		ack[1] = OpReaskAck
		binary.LittleEndian.PutUint16(ack[2:4], 42)
		_, _ = pcPeer.WriteTo(ack[:], from)
	}()
	reaskRes, err := node.SendReaskFilePing(ctx, pcPeer.LocalAddr().String(), fileHashA, [16]byte{}, false, 0)
	if err != nil || !reaskRes.Responded || reaskRes.QueueRank != 42 || reaskRes.NotFound {
		t.Fatalf("unexpected SendReaskFilePing result: %+v err=%v", reaskRes, err)
	}
}

func TestKadEncryptedRepliesHelloResAckFirewalled2AndUDPKeyIP(t *testing.T) {
	// 1. Official OP_UDPRESERVEDPROT2 is 0xB2 (not 0xA2).
	if obfUDPKadReserved2 != 0xB2 {
		t.Fatalf("expected obfUDPKadReserved2=0xB2, got 0x%x", obfUDPKadReserved2)
	}
	reservedPkt := make([]byte, 24)
	reservedPkt[0] = 0xB2
	if _, _, _, _, ok := DecryptClientUDPPacket(reservedPkt, NewRandomKadID(), NewUserHash(), net.IPv4(127, 0, 0, 1), 1234); ok {
		t.Fatal("expected 0xB2 OP_UDPRESERVEDPROT2 marker not to be decrypted")
	}

	ourKadID := NewRandomKadID()
	ourUserHash := NewUserHash()
	peerKadID := NewRandomKadID()

	node, err := StartKadNode(KadNodeConfig{
		ID:                ourKadID,
		UserHash:          ourUserHash,
		ListenAddr:        "127.0.0.1:0",
		TCPPort:           50123,
		AllowLoopback:     true,
		ObfuscateOutbound: true,
	})
	if err != nil {
		t.Fatalf("StartKadNode: %v", err)
	}
	defer node.Close()
	node.SetExternalIP(net.IPv4(127, 0, 0, 1))
	nodeAddr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: node.Stats().UDPPort}

	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	defer pc.Close()
	peerPort := uint16(pc.LocalAddr().(*net.UDPAddr).Port)
	const peerSendKey uint32 = 0x44556677

	// 2. Encrypted KADEMLIA2_HELLO_REQ must receive encrypted KADEMLIA2_HELLO_RES keyed by peerKadID
	//    and store peerSendKey even for a brand-new contact.
	var helloReq [22]byte
	helloReq[0] = ProtoKad
	helloReq[1] = OpKad2HelloReq
	copy(helloReq[2:18], peerKadID[:])
	binary.LittleEndian.PutUint16(helloReq[18:20], 4662)
	helloReq[20] = 8
	helloReq[21] = 0
	encHelloReq, err := EncryptKadUDPPacket(helloReq[:], ourKadID, 0, peerSendKey)
	if err != nil {
		t.Fatalf("EncryptKadUDPPacket hello req: %v", err)
	}
	if _, err := pc.WriteTo(encHelloReq, nodeAddr); err != nil {
		t.Fatalf("send hello req: %v", err)
	}
	buf := make([]byte, 512)
	_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatalf("read hello res: %v", err)
	}
	decHello, isKad, rk, _, ok := DecryptClientUDPPacket(buf[:n], peerKadID, [16]byte{}, net.IPv4(127, 0, 0, 1), peerSendKey)
	if !ok || !isKad || rk != peerSendKey || len(decHello) < 22 || decHello[0] != ProtoKad || decHello[1] != OpKad2HelloRes {
		t.Fatalf("expected encrypted KADEMLIA2_HELLO_RES, ok=%v isKad=%v rk=0x%x len=%d", ok, isKad, rk, len(decHello))
	}

	// 3. Encrypted v8 KADEMLIA2_HELLO_RES with TAG_KADMISCOPTIONS bit 0x04 must trigger
	//    encrypted KADEMLIA2_HELLO_RES_ACK (0x22) keyed by peerSendKey.
	var helloRes bytes.Buffer
	helloRes.WriteByte(ProtoKad)
	helloRes.WriteByte(OpKad2HelloRes)
	helloRes.Write(peerKadID[:])
	_ = binary.Write(&helloRes, binary.LittleEndian, uint16(4662))
	helloRes.WriteByte(8) // Kad v8
	helloRes.WriteByte(1) // 1 tag
	helloRes.WriteByte(TagTypeUint8)
	_ = binary.Write(&helloRes, binary.LittleEndian, uint16(1))
	helloRes.WriteByte(kadTagMiscOptions)
	helloRes.WriteByte(0x04) // request ACK bit
	encHelloRes, err := EncryptKadUDPPacket(helloRes.Bytes(), ourKadID, 0, peerSendKey)
	if err != nil {
		t.Fatalf("EncryptKadUDPPacket hello res: %v", err)
	}
	if _, err := pc.WriteTo(encHelloRes, nodeAddr); err != nil {
		t.Fatalf("send hello res: %v", err)
	}
	_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err = pc.ReadFrom(buf)
	if err != nil {
		t.Fatalf("read hello res ack: %v", err)
	}
	decAck, isKadAck, ackRK, _, okAck := DecryptClientUDPPacket(buf[:n], KadID{}, [16]byte{}, net.IPv4(127, 0, 0, 1), peerSendKey)
	if !okAck || !isKadAck || ackRK != peerSendKey || len(decAck) != 19 || decAck[0] != ProtoKad || decAck[1] != OpKad2HelloResAck {
		t.Fatalf("expected encrypted KADEMLIA2_HELLO_RES_ACK, ok=%v isKad=%v rk=0x%x len=%d", okAck, isKadAck, ackRK, len(decAck))
	}
	if !bytes.Equal(decAck[2:18], ourKadID[:]) {
		t.Fatal("KADEMLIA2_HELLO_RES_ACK carried wrong KadID")
	}

	// 4. OpKad2BootstrapReq contact count matches actually encoded contacts even if an invalid IP entry exists.
	node.mu.Lock()
	node.contacts["bad-entry:1"] = &KadContact{ID: NewRandomKadID(), IP: "not-an-ip", UDPPort: 4672, Version: 8, Verified: true}
	node.mu.Unlock()

	encBootReq, err := EncryptKadUDPPacket([]byte{ProtoKad, OpKad2BootstrapReq}, ourKadID, 0, peerSendKey)
	if err != nil {
		t.Fatalf("EncryptKadUDPPacket bootstrap req: %v", err)
	}
	if _, err := pc.WriteTo(encBootReq, nodeAddr); err != nil {
		t.Fatalf("send bootstrap req: %v", err)
	}
	_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err = pc.ReadFrom(buf)
	if err != nil {
		t.Fatalf("read bootstrap res: %v", err)
	}
	decBoot, isKadBoot, _, _, okBoot := DecryptClientUDPPacket(buf[:n], KadID{}, [16]byte{}, net.IPv4(127, 0, 0, 1), peerSendKey)
	if !okBoot || !isKadBoot || len(decBoot) < 23 || decBoot[1] != OpKad2BootstrapRes {
		t.Fatalf("expected encrypted KADEMLIA2_BOOTSTRAP_RES, ok=%v len=%d", okBoot, len(decBoot))
	}
	declaredCount := int(binary.LittleEndian.Uint16(decBoot[21:23]))
	if len(decBoot)-23 != declaredCount*25 {
		t.Fatalf("bootstrap res declared %d contacts (%d bytes) but payload has %d bytes", declaredCount, declaredCount*25, len(decBoot)-23)
	}

	// Replace peer's UDPKeyIP with a foreign IP (as if loaded from a third-party nodes.dat) to verify recvKey is zeroed.
	peerKey := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(peerPort)))
	node.mu.Lock()
	if c := node.contacts[peerKey]; c != nil {
		c.UDPKey = 0xDEADBEEF
		c.UDPKeyIP = 0x01020304 // foreign generator IP != 127.0.0.1
	}
	node.mu.Unlock()

	// ProbeFirewall on v8 contact with ourUserHash must send encrypted KADEMLIA_FIREWALLED2_REQ (19-byte body)
	// with receiverVerifyKey == 0 (because UDPKeyIP did not match our external IP).
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go func() {
		_ = node.ProbeFirewall(ctx)
	}()
	sawFW2 := false
	for range 2 {
		_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, _, err = pc.ReadFrom(buf)
		if err != nil {
			t.Fatalf("read probe packet: %v", err)
		}
		dec, isK, rk, _, ok := DecryptClientUDPPacket(buf[:n], peerKadID, [16]byte{}, net.IPv4(127, 0, 0, 1), 0)
		if !ok || !isK {
			t.Fatalf("expected encrypted probe packet keyed by peerKadID, ok=%v isKad=%v", ok, isK)
		}
		if rk != 0 {
			t.Fatalf("expected foreign nodes.dat UDPKey to be ignored (rk=0), got rk=0x%x", rk)
		}
		if len(dec) >= 2 && dec[1] == OpKad2Firewalled2Req {
			sawFW2 = true
			if len(dec) != 21 {
				t.Fatalf("expected 21-byte KADEMLIA_FIREWALLED2_REQ (2B header + 19B body), got %d", len(dec))
			}
			if gotPort := binary.LittleEndian.Uint16(dec[2:4]); gotPort != 50123 {
				t.Fatalf("fw2 port mismatch: got %d", gotPort)
			}
			wantUserID := KadIDFromHash(ourUserHash)
			if !bytes.Equal(dec[4:20], wantUserID[:]) {
				t.Fatal("fw2 userHash wire order mismatch")
			}
			if dec[20] != (PeerCryptSupports | PeerCryptRequests) {
				t.Fatalf("fw2 connect options mismatch: got 0x%x", dec[20])
			}
		}
	}
	if !sawFW2 {
		t.Fatal("expected ProbeFirewall to send KADEMLIA_FIREWALLED2_REQ to v8 contact")
	}
}

func TestKadSearchResIgnoresClientLowIDAndEnforcesMaxSize(t *testing.T) {
	senderID := NewRandomKadID()
	targetID := NewRandomKadID()
	ansSrc := NewRandomKadID()
	ansHuge := NewRandomKadID()
	buddyID := NewRandomKadID()

	var body bytes.Buffer
	body.Write(senderID[:])
	body.Write(targetID[:])
	_ = binary.Write(&body, binary.LittleEndian, uint16(2))

	// Entry 1: firewalled source with TAG_CLIENTLOWID (0xF9) and NO TAG_SERVERIP (0xFB) — must NOT synthesize BuddyAddr!
	body.Write(ansSrc[:])
	body.WriteByte(4) // 4 tags
	// TAG_SOURCETYPE = 3
	body.WriteByte(TagTypeUint8)
	_ = binary.Write(&body, binary.LittleEndian, uint16(1))
	body.WriteByte(kadTagSourceType)
	body.WriteByte(3)
	// TAG_CLIENTLOWID (0xF9) = 0x00123456 (a LowID, NOT an IP)
	body.WriteByte(TagTypeUint32)
	_ = binary.Write(&body, binary.LittleEndian, uint16(1))
	body.WriteByte(kadTagClientLowID)
	_ = binary.Write(&body, binary.LittleEndian, uint32(0x00123456))
	// TAG_SERVERPORT = 4672
	body.WriteByte(TagTypeUint16)
	_ = binary.Write(&body, binary.LittleEndian, uint16(1))
	body.WriteByte(kadTagServerPort)
	_ = binary.Write(&body, binary.LittleEndian, uint16(4672))
	// TAG_BUDDYHASH
	body.WriteByte(TagTypeHash)
	_ = binary.Write(&body, binary.LittleEndian, uint16(1))
	body.WriteByte(kadTagBuddyHash)
	body.Write(buddyID[:])

	// Entry 2: keyword search hit with size > maxED2KFileSize (256 GiB) — must be rejected!
	body.Write(ansHuge[:])
	body.WriteByte(2)
	body.WriteByte(TagTypeString)
	_ = binary.Write(&body, binary.LittleEndian, uint16(1))
	body.WriteByte(FTFileName)
	name := "oversized.mkv"
	_ = binary.Write(&body, binary.LittleEndian, uint16(len(name)))
	body.WriteString(name)
	body.WriteByte(TagTypeUint64)
	_ = binary.Write(&body, binary.LittleEndian, uint16(1))
	body.WriteByte(FTFileSize)
	_ = binary.Write(&body, binary.LittleEndian, uint64(maxED2KFileSize+1))

	_, srcs, hits := parseKadSearchRes(body.Bytes(), false)
	if len(srcs) != 0 {
		t.Fatalf("expected TAG_CLIENTLOWID not to forge a BuddyAddr source, got %+v", srcs)
	}
	if len(hits) != 0 {
		t.Fatalf("expected keyword hit exceeding maxED2KFileSize to be rejected, got %+v", hits)
	}
}

func TestServerReportedIPAndNoFileFastFailAndKadFWTCPCheckAck(t *testing.T) {
	// 1. QueryServerSourcesRichTCP extracts ReportedIP from 20-byte OP_IDCHANGE even on LowID login.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	fileHash := MD4Sum([]byte("reported-ip-test"))
	go func() {
		conn, aErr := ln.Accept()
		if aErr != nil {
			return
		}
		defer conn.Close()
		_, op, _, rErr := ReadPacket(conn)
		if rErr != nil || op != OpLoginRequest {
			return
		}
		var idc [20]byte
		binary.LittleEndian.PutUint32(idc[0:4], 12345) // LowID < 16777216
		binary.LittleEndian.PutUint32(idc[4:8], SrvCapLargeFiles|SrvCapSupportCrypt)
		binary.LittleEndian.PutUint32(idc[8:12], 0)
		// dwServerReportedIP = 198.51.100.77 in sin_addr (network) order
		idc[12], idc[13], idc[14], idc[15] = 198, 51, 100, 77
		_ = WritePacket(conn, ProtoEDonkey, OpIDChange, idc[:])
		// Wait for client's OP_GETSOURCES / OP_GETSOURCES_OBFU before replying and closing.
		_, _, _, _ = ReadPacket(conn)
		var fs [17]byte
		copy(fs[:16], fileHash[:])
		fs[16] = 0
		_ = WritePacket(conn, ProtoEDonkey, OpFoundSources, fs[:])
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	res, err := QueryServerSourcesRichTCP(ctx, dial, ln.Addr().String(), NewUserHash(), 4662, []SourceQuery{{Hash: fileHash, Size: 1024}}, nil)
	if err != nil {
		t.Fatalf("QueryServerSourcesRichTCP: %v", err)
	}
	if res.HighID {
		t.Fatalf("expected LowID, got HighID (%d)", res.ClientID)
	}
	if res.ReportedIP == nil || res.ReportedIP.String() != "198.51.100.77" {
		t.Fatalf("expected ReportedIP 198.51.100.77, got %v", res.ReportedIP)
	}

	// 2. DownloadFromPeerConn with AlreadyAccepted=true fast-fails on OP_FILEREQANSNOFIL during block transfer.
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	go func() {
		_, op, payload, rErr := ReadPacket(c2)
		if rErr != nil || op != OpRequestParts || len(payload) < 16 {
			return
		}
		_ = WritePacket(c2, ProtoEDonkey, OpFileReqAnsNoFil, payload[:16])
	}()
	var gotNoFile bool
	start := time.Now()
	dErr := DownloadFromPeerConn(ctx, c1, NewUserHash(), 4662, true, PeerCallbacks{
		FileHash:        fileHash,
		FileSize:        4096,
		AlreadyAccepted: true,
		OnNoFile:        func() { gotNoFile = true },
		ClaimPart: func([]bool) (int, []BlockRange, bool) {
			return 0, []BlockRange{{Start: 0, End: 4096}}, true
		},
		ReleasePart: func(int, bool) {},
		OnBlockData: func(int64, []byte) error { return nil },
	})
	if dErr == nil || !gotNoFile || time.Since(start) > 2*time.Second {
		t.Fatalf("expected immediate OnNoFile failure during block transfer, err=%v gotNoFile=%v elapsed=%v", dErr, gotNoFile, time.Since(start))
	}

	// 3. ServePeerConnWithOptions invokes OnKadFWTCPCheckAck upon receiving OP_KAD_FWTCPCHECK_ACK (0xA8).
	s1, s2 := net.Pipe()
	defer s1.Close()
	defer s2.Close()
	ackCh := make(chan struct{}, 1)
	go ServePeerConnWithOptions(s1, NewUserHash(), 4662, PeerServerOptions{
		OnKadFWTCPCheckAck: func() {
			select {
			case ackCh <- struct{}{}:
			default:
			}
		},
	})
	peerHash := NewUserHash()
	var hello bytes.Buffer
	hello.WriteByte(16)
	hello.Write(peerHash[:])
	_ = binary.Write(&hello, binary.LittleEndian, uint32(0x01020304))
	_ = binary.Write(&hello, binary.LittleEndian, uint16(4662))
	_ = binary.Write(&hello, binary.LittleEndian, uint32(0))
	_ = binary.Write(&hello, binary.LittleEndian, uint32(0))
	_ = binary.Write(&hello, binary.LittleEndian, uint16(0))
	if err := WritePacket(s2, ProtoEDonkey, OpHello, hello.Bytes()); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	if _, _, _, err := ReadPacket(s2); err != nil {
		t.Fatalf("read hello answer: %v", err)
	}
	if err := WritePacket(s2, ProtoEMule, OpKadFWTCPCheckAck, nil); err != nil {
		t.Fatalf("write OP_KAD_FWTCPCHECK_ACK: %v", err)
	}
	select {
	case <-ackCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected OnKadFWTCPCheckAck callback to fire")
	}
}




