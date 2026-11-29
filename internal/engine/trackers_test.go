package engine

import (
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
)

func TestProbeTrackerUDPConnectHandshake(t *testing.T) {
	serverConn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	defer serverConn.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		var buf [64]byte
		n, clientAddr, err := serverConn.ReadFrom(buf[:])
		if err != nil || n < 16 {
			return
		}
		if binary.BigEndian.Uint64(buf[0:8]) != bep15ProtocolID || binary.BigEndian.Uint32(buf[8:12]) != bep15ActionConn {
			return
		}
		var resp [16]byte
		binary.BigEndian.PutUint32(resp[0:4], bep15ActionConn)
		copy(resp[4:8], buf[12:16]) // echo transaction_id
		binary.BigEndian.PutUint64(resp[8:16], 0x9988776655443322)
		_, _ = serverConn.WriteTo(resp[:], clientAddr)
	}()

	localDial := func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}

	rtt, err := ProbeTracker(context.Background(), "udp://"+serverConn.LocalAddr().String()+"/announce", localDial)
	if err != nil {
		t.Fatalf("expected UDP tracker probe to succeed, got %v", err)
	}
	if rtt <= 0 {
		t.Fatalf("expected positive RTT, got %v", rtt)
	}
	<-done
}

func TestProbeTrackerRejectsMismatchedUDPTransactionID(t *testing.T) {
	serverConn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	defer serverConn.Close()

	go func() {
		var buf [64]byte
		n, clientAddr, err := serverConn.ReadFrom(buf[:])
		if err != nil || n < 16 {
			return
		}
		var resp [16]byte
		binary.BigEndian.PutUint32(resp[0:4], bep15ActionConn)
		binary.BigEndian.PutUint32(resp[4:8], binary.BigEndian.Uint32(buf[12:16])^0xffffffff)
		_, _ = serverConn.WriteTo(resp[:], clientAddr)
	}()

	localDial := func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}

	if _, err := ProbeTracker(context.Background(), "udp://"+serverConn.LocalAddr().String()+"/announce", localDial); err == nil {
		t.Fatal("expected mismatched UDP transaction ID to fail")
	}
}

func TestProbeTrackerHTTPStatuses(t *testing.T) {
	localDial := func(ctx context.Context, network, address string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}

	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("d14:failure reason17:missing info_hashe"))
	}))
	defer healthy.Close()

	if _, err := ProbeTracker(context.Background(), healthy.URL+"/announce", localDial); err != nil {
		t.Fatalf("expected HTTP 400 bencoded tracker response to count as reachable, got %v", err)
	}

	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer blocked.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := ProbeTracker(ctx, blocked.URL+"/announce", localDial); err == nil {
		t.Fatal("expected HTTP 403 tracker response to fail")
	}
}

func TestSetExtraTrackersDeduplicatesAndInjectsFallbackTier(t *testing.T) {
	e := New()
	e.SetExtraTrackers([]string{
		" udp://tracker.opentrackr.org:1337/announce ",
		"udp://tracker.opentrackr.org:1337/announce",
		"udp://missing-port/announce",
		"ftp://invalid.example.com:21/announce",
		"https://user:pass@secret.example.com/announce",
		"https://tracker.tamersunion.org:443/announce",
	})

	got := e.ExtraTrackers()
	want := []string{
		"udp://tracker.opentrackr.org:1337/announce",
		"https://tracker.tamersunion.org:443/announce",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ExtraTrackers() = %v, want %v", got, want)
	}

	spec := &torrent.TorrentSpec{
		Trackers: [][]string{{"udp://tracker.opentrackr.org:1337/announce"}},
	}
	e.mut.Lock()
	enriched := e.withExtraTrackersLocked(spec)
	e.mut.Unlock()

	if len(enriched.Trackers) != 2 {
		t.Fatalf("expected 2 tracker tiers, got %v", enriched.Trackers)
	}
	if !slices.Equal(enriched.Trackers[1], []string{"https://tracker.tamersunion.org:443/announce"}) {
		t.Fatalf("unexpected injected tier: %v", enriched.Trackers[1])
	}
}
