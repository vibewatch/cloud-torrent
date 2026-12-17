package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jpillora/cloud-torrent/internal/ed2k"
)

func TestP2PNodeCachesPersistReloadAndSkipUnchangedWrites(t *testing.T) {
	dir := t.TempDir()
	dlDir := filepath.Join(dir, "downloads")
	stateDir := filepath.Join(dir, "state")

	cfg := Config{
		DownloadDirectory: dlDir,
		StateDirectory:    stateDir,
		IncomingPort:      54321,
		EnableUpload:      false,
		EnableSeeding:     false,
		DisableEncryption: false,
	}

	e1 := New()
	if err := e1.Configure(cfg); err != nil {
		t.Fatalf("Configure e1: %v", err)
	}
	hash1 := e1.ED2KUserHash()
	var zeroHash [16]byte
	if hash1 == zeroHash {
		t.Fatalf("expected non-zero persistent ED2KUserHash")
	}

	// Seed cached BT DHT nodes, KAD nodes, and eD2K server health outcomes.
	e1.mut.Lock()
	e1.btDHTCached = []btDHTNodeEntry{
		{Addr: "1.2.3.4:6881", LastGood: time.Now().UTC().Unix()},
		{Addr: "5.6.7.8:51413", LastGood: time.Now().UTC().Unix()},
	}
	if e1.kadNode != nil {
		e1.kadNode.AddContacts([]ed2k.KadContact{
			{
				ID:       ed2k.KadIDFromHash(hash1),
				IP:       "8.8.4.4",
				UDPPort:  4672,
				TCPPort:  4662,
				Version:  8,
				Verified: true,
			},
		})
	}
	e1.ed2kServers = []ed2k.ServerEntry{
		{Addr: "10.0.0.1:4661", Name: "slow-fail", FailCount: 3},
		{Addr: "10.0.0.2:4661", Name: "fast-good", SuccessCount: 5, RTTMs: 40, LastGood: time.Now().UTC().Unix()},
	}
	e1.sortED2KServersLocked()
	if e1.ed2kServers[0].Addr != "10.0.0.2:4661" {
		e1.mut.Unlock()
		t.Fatalf("expected healthy fast server first, got %+v", e1.ed2kServers)
	}
	e1.persistNodeCachesLocked()
	e1.mut.Unlock()

	// Verify all four state files exist inside stateDir (never Downloads).
	for _, name := range []string{"p2p-identity.json", "bt-dht-nodes.json", "kad-nodes.json", "ed2k-servers.json"} {
		path := filepath.Join(stateDir, name)
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("expected state file %s: %v", path, err)
		}
	}

	// Record mtime of bt-dht-nodes.json and verify a second persist with unchanged data does NOT rewrite.
	btPath := filepath.Join(stateDir, "bt-dht-nodes.json")
	past := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(btPath, past, past); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	e1.mut.Lock()
	e1.persistBTDHTNodesLocked(nil)
	e1.mut.Unlock()
	infoAfter, err := os.Stat(btPath)
	if err != nil {
		t.Fatalf("Stat bt-dht-nodes.json: %v", err)
	}
	if !infoAfter.ModTime().Equal(past) {
		t.Fatalf("expected unchanged bt-dht-nodes.json not to be rewritten (mtime %v != %v)", infoAfter.ModTime(), past)
	}
	e1.mut.Lock()
	e1.persistBTDHTNodesLocked([]btDHTNodeEntry{{Addr: "9.9.9.9:6881", LastGood: time.Now().UTC().Unix()}})
	e1.mut.Unlock()
	infoAfter, err = os.Stat(btPath)
	if err != nil || infoAfter.ModTime().Equal(past) {
		t.Fatalf("expected changed BT DHT cache to be rewritten: %v", err)
	}

	// Record an eD2K server health update and ensure saveED2KServersLocked atomically replaces existing file.
	e1.mut.Lock()
	cancelCh := e1.cancel
	e1.mut.Unlock()
	e1.recordED2KServerOutcome(cancelCh, "10.0.0.1:4661", true, 12*time.Millisecond, true)
	e1.mut.Lock()
	e1.persistNodeCachesLocked()
	e1.mut.Unlock()

	if err := e1.Close(); err != nil {
		t.Fatalf("Close e1: %v", err)
	}

	// Restart into e2 and confirm identity, BT DHT cache, KAD cache, and server health all reloaded.
	e2 := New()
	if err := e2.Configure(cfg); err != nil {
		t.Fatalf("Configure e2: %v", err)
	}
	defer e2.Close()

	if e2.ED2KUserHash() != hash1 {
		t.Fatalf("expected persistent ED2KUserHash across restart: got %x want %x", e2.ED2KUserHash(), hash1)
	}
	stats := e2.P2PStats()
	if stats.BTDHTNodesCached < 2 {
		t.Fatalf("expected >=2 cached BT DHT nodes, got %+v", stats)
	}
	if stats.KADContacts != 1 {
		t.Fatalf("expected 1 cached KAD contact, got %+v", stats)
	}
	if stats.ED2KServersTotal < 2 || stats.ED2KServersHealthy < 2 {
		t.Fatalf("expected >=2 healthy cached eD2K servers, got %+v", stats)
	}

	// Verify public-IP filter rejects private/loopback BT DHT nodes.
	if _, _, ok := isPublicUDPEndpoint("127.0.0.1", 6881); ok {
		t.Fatalf("loopback must not be treated as public")
	}
	if _, _, ok := isPublicUDPEndpoint("192.168.1.5", 6881); ok {
		t.Fatalf("RFC1918 private address must not be treated as public")
	}
	if _, _, ok := isPublicUDPEndpoint("1.2.3.4", 6881); !ok {
		t.Fatalf("public IPv4 address should be accepted")
	}
}

func TestED2KAlwaysOnInboundTCPAndKADUDPWhenUploadDisabled(t *testing.T) {
	dir := t.TempDir()
	e := New()
	err := e.Configure(Config{
		DownloadDirectory: filepath.Join(dir, "downloads"),
		StateDirectory:    filepath.Join(dir, "state"),
		IncomingPort:      54325,
		EnableUpload:      false,
		EnableSeeding:     false,
	})
	if err != nil {
		t.Fatalf("Configure: %v", err)
	}
	defer e.Close()

	if e.ED2KListenPort() <= 0 {
		t.Fatalf("expected inbound eD2K TCP listener to run even when EnableUpload=false, got port %d", e.ED2KListenPort())
	}
	stats := e.P2PStats()
	if stats.KADUDPPort <= 0 {
		t.Fatalf("expected KAD UDP listener to run even when EnableUpload=false, got stats %+v", stats)
	}
	if stats.ED2KTCPPort != e.ED2KListenPort() {
		t.Fatalf("P2PStats port mismatch: %+v", stats)
	}
}

func TestSelectActiveED2KServersExponentialBackoff(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	servers := []ed2k.ServerEntry{
		{Addr: "1.1.1.1:4661", SuccessCount: 10, FailCount: 0, RTTMs: 25, LastTried: now.Add(-1 * time.Minute).Unix()},
		{Addr: "2.2.2.2:4661", SuccessCount: 0, FailCount: 1, LastTried: now.Add(-1 * time.Minute).Unix()},
		// Cooling down: FailCount=3 -> 5m backoff, tried 2m ago -> must be skipped.
		{Addr: "3.3.3.3:4661", SuccessCount: 0, FailCount: 3, LastTried: now.Add(-2 * time.Minute).Unix()},
		// Backoff expired: FailCount=3 -> 5m backoff, tried 10m ago -> eligible probe.
		{Addr: "4.4.4.4:4661", SuccessCount: 0, FailCount: 3, LastTried: now.Add(-10 * time.Minute).Unix()},
		// Backoff expired too, older LastTried -> should win the single probe slot over 4.4.4.4!
		{Addr: "5.5.5.5:4661", SuccessCount: 0, FailCount: 4, LastTried: now.Add(-20 * time.Minute).Unix()},
		// Heavily dead: FailCount=10 -> capped at 6h backoff, tried 1h ago -> must be skipped.
		{Addr: "6.6.6.6:4661", SuccessCount: 0, FailCount: 10, LastTried: now.Add(-1 * time.Hour).Unix()},
	}

	got := selectActiveED2KServers(servers, now)
	if len(got) != 3 {
		t.Fatalf("expected 2 healthy/active + 1 oldest expired probe = 3 servers, got %d: %+v", len(got), got)
	}
	if got[0].Addr != "1.1.1.1:4661" || got[1].Addr != "2.2.2.2:4661" || got[2].Addr != "5.5.5.5:4661" {
		t.Fatalf("unexpected selected server order: %+v", got)
	}

	// When every server is cooling down, fallback returns up to 4 oldest-tried so recovery never stalls.
	allDead := []ed2k.ServerEntry{
		{Addr: "a:4661", FailCount: 5, LastTried: now.Add(-1 * time.Minute).Unix()},
		{Addr: "b:4661", FailCount: 5, LastTried: now.Add(-3 * time.Minute).Unix()},
		{Addr: "c:4661", FailCount: 5, LastTried: now.Add(-2 * time.Minute).Unix()},
	}
	fb := selectActiveED2KServers(allDead, now)
	if len(fb) != 3 || fb[0].Addr != "b:4661" {
		t.Fatalf("expected oldest-tried fallback first, got %+v", fb)
	}
}
