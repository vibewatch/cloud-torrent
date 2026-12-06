package ed2k

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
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
	if !res.HighID {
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
		if err := WritePacket(obfConn, ProtoEDonkey, OpHello, buildHelloPayload(peerHash, 4662, false)); err != nil {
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
