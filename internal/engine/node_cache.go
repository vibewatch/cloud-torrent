package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/dht/v2"
	"github.com/anacrolix/torrent"
	"github.com/jpillora/cloud-torrent/internal/ed2k"
)

const (
	p2pIdentityFilename      = "p2p-identity.json"
	btDHTCacheFilename       = "bt-dht-nodes.json"
	kadCacheFilename         = "kad-nodes.json"
	ed2kServersFilename      = "ed2k-servers.json"
	maxCachedBTDHTNodes      = 256
	maxCachedKADContacts     = 512
	nodeCacheFlushPeriod     = 5 * time.Minute
	remoteNodeSyncPeriod     = 24 * time.Hour
	kadMaintenancePeriod     = 30 * time.Minute
	ed2kServerFailBackoffMin = 5 * time.Minute
	ed2kServerFailBackoffMax = 6 * time.Hour
)

func ed2kServerBackoff(failCount int) time.Duration {
	if failCount < 3 {
		return 0
	}
	shift := min(failCount-3, 7)
	d := ed2kServerFailBackoffMin << shift
	if d > ed2kServerFailBackoffMax {
		return ed2kServerFailBackoffMax
	}
	return d
}

func ed2kServerCoolingDown(s ed2k.ServerEntry, now time.Time) bool {
	if s.FailCount < 3 || s.LastTried <= 0 {
		return false
	}
	backoff := ed2kServerBackoff(s.FailCount)
	return now.Sub(time.Unix(s.LastTried, 0)) < backoff
}

// selectActiveED2KServers returns healthy/untested servers plus at most one backoff-expired
// probe server so permanently dead servers are not hammered on every lookup cycle.
func selectActiveED2KServers(servers []ed2k.ServerEntry, now time.Time) []ed2k.ServerEntry {
	if len(servers) == 0 {
		return nil
	}
	ready := make([]ed2k.ServerEntry, 0, len(servers))
	var bestProbe *ed2k.ServerEntry
	for i := range servers {
		s := servers[i]
		if s.FailCount < 3 {
			ready = append(ready, s)
			continue
		}
		if ed2kServerCoolingDown(s, now) {
			continue
		}
		if bestProbe == nil || s.LastTried < bestProbe.LastTried {
			candidate := s
			bestProbe = &candidate
		}
	}
	if bestProbe != nil {
		ready = append(ready, *bestProbe)
	}
	if len(ready) > 0 {
		return ready
	}
	// All servers are currently cooling down (e.g. after a transient network outage):
	// fall back to up to 4 servers with the oldest LastTried so recovery isn't stalled.
	fallback := append([]ed2k.ServerEntry(nil), servers...)
	sort.SliceStable(fallback, func(i, j int) bool {
		if fallback[i].LastTried != fallback[j].LastTried {
			return fallback[i].LastTried < fallback[j].LastTried
		}
		return fallback[i].FailCount < fallback[j].FailCount
	})
	if len(fallback) > 4 {
		fallback = fallback[:4]
	}
	return fallback
}

type p2pIdentityState struct {
	ED2KUserHash      string `json:"ed2kUserHash"`
	KadID             string `json:"kadId"`
	LastNodesDatSync  int64  `json:"lastNodesDatSync,omitempty"`
	LastServerMetSync int64  `json:"lastServerMetSync,omitempty"`
}

type btDHTNodeEntry struct {
	Addr     string `json:"addr"`
	ID       string `json:"id,omitempty"`
	LastGood int64  `json:"lastGood"`
}

type btDHTNodeCache struct {
	UpdatedAt int64            `json:"updatedAt"`
	Nodes     []btDHTNodeEntry `json:"nodes"`
}

type kadNodeCache struct {
	UpdatedAt int64             `json:"updatedAt"`
	Contacts  []ed2k.KadContact `json:"contacts"`
}

// P2PStats reports live BitTorrent DHT, eD2K server/port, and KAD routing status.
type P2PStats struct {
	BTPort             int    `json:"btPort"`
	BTDHTNodesLive     int    `json:"btDhtNodesLive"`
	BTDHTNodesCached   int    `json:"btDhtNodesCached"`
	ED2KTCPPort        int    `json:"ed2kTcpPort"`
	ED2KHighID         bool   `json:"ed2kHighId"`
	ED2KServersTotal   int    `json:"ed2kServersTotal"`
	ED2KServersHealthy int    `json:"ed2kServersHealthy"`
	KADUDPPort         int    `json:"kadUdpPort"`
	KADContacts        int    `json:"kadContacts"`
	KADVerified        int    `json:"kadVerified"`
	KADExternalIP      string `json:"kadExternalIp,omitempty"`
	KADFirewalled      bool   `json:"kadFirewalled"`
	KADLookups         int64  `json:"kadLookups"`
	KADSourcesFound    int64  `json:"kadSourcesFound"`
}

func isPublicUDPEndpoint(host string, port int) (string, net.IP, bool) {
	if port < 1 || port > 65535 {
		return "", nil, false
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return "", nil, false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsMulticast() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return "", nil, false
	}
	if ip4 := ip.To4(); ip4 != nil {
		if ip4[0] == 0 || ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 || ip4[0] >= 224 {
			return "", nil, false
		}
		return net.JoinHostPort(ip4.String(), strconv.Itoa(port)), ip4, true
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(port)), ip, true
}

func (e *Engine) loadOrCreateP2PIdentityLocked(cacheDir string) {
	var st p2pIdentityState
	loaded := false
	if cacheDir != "" {
		if data, err := readStateFile(filepath.Join(cacheDir, p2pIdentityFilename)); err == nil {
			if json.Unmarshal(data, &st) == nil {
				loaded = true
			}
		}
	}
	dirty := false
	if b, err := hex.DecodeString(strings.TrimSpace(st.ED2KUserHash)); err == nil && len(b) == 16 {
		copy(e.ed2kUserHash[:], b)
	} else {
		e.ed2kUserHash = ed2k.NewUserHash()
		st.ED2KUserHash = hex.EncodeToString(e.ed2kUserHash[:])
		dirty = true
	}
	if b, err := hex.DecodeString(strings.TrimSpace(st.KadID)); err == nil && len(b) == 16 {
		copy(e.kadID[:], b)
	} else {
		e.kadID = ed2k.NewRandomKadID()
		st.KadID = e.kadID.String()
		dirty = true
	}
	e.lastNodesDatSync = st.LastNodesDatSync
	e.lastServerMetSync = st.LastServerMetSync
	if !loaded || dirty {
		_ = e.saveP2PIdentityLocked()
	}
}

func (e *Engine) saveP2PIdentityLocked() error {
	if e.cacheDir == "" {
		return nil
	}
	st := p2pIdentityState{
		ED2KUserHash:      hex.EncodeToString(e.ed2kUserHash[:]),
		KadID:             e.kadID.String(),
		LastNodesDatSync:  e.lastNodesDatSync,
		LastServerMetSync: e.lastServerMetSync,
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeStateFile(e.cacheDir, p2pIdentityFilename, append(data, '\n'), true)
}

func loadBTDHTNodeCache(cacheDir string) []btDHTNodeEntry {
	if cacheDir == "" {
		return nil
	}
	data, err := readStateFile(filepath.Join(cacheDir, btDHTCacheFilename))
	if err != nil {
		return nil
	}
	var cache btDHTNodeCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil
	}
	out := make([]btDHTNodeEntry, 0, min(len(cache.Nodes), maxCachedBTDHTNodes))
	seen := make(map[string]bool, len(cache.Nodes))
	for _, n := range cache.Nodes {
		host, portStr, err := net.SplitHostPort(strings.TrimSpace(n.Addr))
		if err != nil {
			continue
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			continue
		}
		canon, _, ok := isPublicUDPEndpoint(host, port)
		if !ok || seen[canon] {
			continue
		}
		seen[canon] = true
		n.Addr = canon
		out = append(out, n)
		if len(out) >= maxCachedBTDHTNodes {
			break
		}
	}
	return out
}

func buildDHTStartingNodesGetter(cached []btDHTNodeEntry) func(network string) dht.StartingNodesGetter {
	snapshot := append([]btDHTNodeEntry(nil), cached...)
	return func(network string) dht.StartingNodesGetter {
		return func() ([]dht.Addr, error) {
			var addrs []dht.Addr
			seen := make(map[string]bool)
			wantV4 := network == "udp4" || network == "udp"
			wantV6 := network == "udp6" || network == "udp"
			for _, entry := range snapshot {
				if len(addrs) >= 64 {
					break
				}
				host, portStr, err := net.SplitHostPort(entry.Addr)
				if err != nil {
					continue
				}
				port, err := strconv.Atoi(portStr)
				if err != nil {
					continue
				}
				canon, ip, ok := isPublicUDPEndpoint(host, port)
				if !ok || seen[canon] {
					continue
				}
				isV4 := ip.To4() != nil
				if (isV4 && !wantV4) || (!isV4 && !wantV6) {
					continue
				}
				seen[canon] = true
				addrs = append(addrs, dht.NewAddr(&net.UDPAddr{IP: ip, Port: port}))
			}
			// Always include official global bootstrap nodes after cached peers so cold starts succeed.
			globalAddrs, err := dht.GlobalBootstrapAddrs(network)
			for _, ga := range globalAddrs {
				key := ga.String()
				if !seen[key] {
					seen[key] = true
					addrs = append(addrs, ga)
				}
			}
			if len(addrs) > 0 {
				return addrs, nil
			}
			return globalAddrs, err
		}
	}
}

func loadKADNodeCache(cacheDir string) []ed2k.KadContact {
	if cacheDir == "" {
		return nil
	}
	data, err := readStateFile(filepath.Join(cacheDir, kadCacheFilename))
	if err != nil {
		return nil
	}
	var cache kadNodeCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil
	}
	if len(cache.Contacts) > maxCachedKADContacts {
		return cache.Contacts[:maxCachedKADContacts]
	}
	return cache.Contacts
}

func digestBTDHTNodes(nodes []btDHTNodeEntry) [32]byte {
	h := sha256.New()
	for _, n := range nodes {
		_, _ = io.WriteString(h, n.Addr)
		_, _ = io.WriteString(h, "|")
		_, _ = io.WriteString(h, n.ID)
		_, _ = io.WriteString(h, "\n")
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func digestKADContacts(contacts []ed2k.KadContact) [32]byte {
	h := sha256.New()
	for _, c := range contacts {
		_, _ = io.WriteString(h, c.ID.String())
		_, _ = io.WriteString(h, "|")
		_, _ = io.WriteString(h, c.IP)
		_, _ = io.WriteString(h, ":")
		_, _ = io.WriteString(h, strconv.Itoa(int(c.UDPPort)))
		if c.Verified {
			_, _ = io.WriteString(h, "|v")
		}
		_, _ = io.WriteString(h, "\n")
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func digestED2KServers(servers []ed2k.ServerEntry) [32]byte {
	h := sha256.New()
	for _, s := range servers {
		_, _ = io.WriteString(h, s.Addr)
		_, _ = io.WriteString(h, "|")
		_, _ = io.WriteString(h, strconv.Itoa(s.SuccessCount))
		_, _ = io.WriteString(h, "|")
		_, _ = io.WriteString(h, strconv.Itoa(s.FailCount))
		_, _ = io.WriteString(h, "|")
		_, _ = io.WriteString(h, strconv.Itoa(s.RTTMs))
		_, _ = io.WriteString(h, "\n")
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

// persistNodeCachesLocked snapshots live BT DHT nodes, KAD contacts, and eD2K server
// health metrics to config/state/, writing each file atomically only when changed.
func (e *Engine) persistNodeCachesLocked() {
	if e.cacheDir == "" {
		return
	}
	now := time.Now().Unix()

	// 1. BitTorrent DHT good nodes
	var live []btDHTNodeEntry
	if e.client != nil {
		for _, ds := range e.client.DhtServers() {
			wrapper, ok := ds.(torrent.AnacrolixDhtServerWrapper)
			if !ok || wrapper.Server == nil {
				continue
			}
			for _, ni := range wrapper.Nodes() {
				ua := ni.Addr.UDP()
				if ua == nil {
					continue
				}
				canon, _, ok := isPublicUDPEndpoint(ua.IP.String(), ua.Port)
				if !ok {
					continue
				}
				live = append(live, btDHTNodeEntry{
					Addr:     canon,
					ID:       hex.EncodeToString(ni.ID[:]),
					LastGood: now,
				})
			}
		}
	}
	e.persistBTDHTNodesLocked(live)

	// 2. KAD good nodes
	if e.kadNode != nil {
		contacts := e.kadNode.ExportContacts(maxCachedKADContacts)
		if len(contacts) > 0 {
			sum := digestKADContacts(contacts)
			if sum != e.kadDigest {
				payload, err := json.Marshal(kadNodeCache{UpdatedAt: now, Contacts: contacts})
				if err == nil {
					if err := writeStateFile(e.cacheDir, kadCacheFilename, append(payload, '\n'), true); err == nil {
						e.kadDigest = sum
					}
				}

			}
		}
	}

	// 3. eD2K server health rankings
	if len(e.ed2kServers) > 0 {
		e.sortED2KServersLocked()
		sum := digestED2KServers(e.ed2kServers)
		if sum != e.ed2kSrvDigest {
			if err := e.saveED2KServersLocked(); err == nil {
				e.ed2kSrvDigest = sum
			}
		}
	}
}

func (e *Engine) persistBTDHTNodesLocked(live []btDHTNodeEntry) {
	merged := make(map[string]btDHTNodeEntry, len(e.btDHTCached)+len(live))
	for _, prev := range e.btDHTCached {
		merged[prev.Addr] = prev
	}
	for _, entry := range live {
		merged[entry.Addr] = entry
	}
	if len(merged) == 0 {
		return
	}
	list := make([]btDHTNodeEntry, 0, len(merged))
	for _, entry := range merged {
		list = append(list, entry)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].LastGood != list[j].LastGood {
			return list[i].LastGood > list[j].LastGood
		}
		return list[i].Addr < list[j].Addr
	})
	if len(list) > maxCachedBTDHTNodes {
		list = list[:maxCachedBTDHTNodes]
	}
	e.btDHTCached = list
	sum := digestBTDHTNodes(list)
	if sum == e.btDHTDigest {
		return
	}
	payload, err := json.Marshal(btDHTNodeCache{UpdatedAt: time.Now().Unix(), Nodes: list})
	if err == nil {
		if err := writeStateFile(e.cacheDir, btDHTCacheFilename, append(payload, '\n'), true); err == nil {
			e.btDHTDigest = sum
		}
	}
}

func (e *Engine) sortED2KServersLocked() {
	sort.SliceStable(e.ed2kServers, func(i, j int) bool {
		a, b := e.ed2kServers[i], e.ed2kServers[j]
		aHealthy := a.SuccessCount > 0 && a.FailCount == 0
		bHealthy := b.SuccessCount > 0 && b.FailCount == 0
		if aHealthy != bHealthy {
			return aHealthy
		}
		if a.FailCount != b.FailCount && (a.FailCount == 0 || b.FailCount == 0) {
			return a.FailCount < b.FailCount
		}
		if aHealthy && bHealthy {
			if a.RTTMs > 0 && b.RTTMs > 0 && a.RTTMs != b.RTTMs {
				return a.RTTMs < b.RTTMs
			}
			if a.LastGood != b.LastGood {
				return a.LastGood > b.LastGood
			}
		}
		if a.FailCount != b.FailCount {
			return a.FailCount < b.FailCount
		}
		return a.Addr < b.Addr
	})
}

// RecordED2KServerOutcome updates health, RTT, and HighID stats for an eD2K server
// from external callers (such as interactive eD2K search).
func (e *Engine) RecordED2KServerOutcome(addr string, ok bool, rtt time.Duration, highID bool) {
	e.mut.Lock()
	if e.closed || e.client == nil || e.cancel == nil {
		e.mut.Unlock()
		return
	}
	engineCancel := e.cancel
	e.mut.Unlock()
	e.recordED2KServerOutcome(engineCancel, addr, ok, rtt, highID)
}

// ED2KServersForQuery returns active (non-cooling-down) eD2K servers ordered by health/RTT.
func (e *Engine) ED2KServersForQuery(limit int) []ed2k.ServerEntry {
	e.mut.Lock()
	var list []ed2k.ServerEntry
	if !e.closed && e.client != nil && len(e.ed2kServers) > 0 {
		e.sortED2KServersLocked()
		list = append([]ed2k.ServerEntry(nil), e.ed2kServers...)
	}
	e.mut.Unlock()
	if len(list) == 0 {
		list = append([]ed2k.ServerEntry(nil), ed2k.DefaultBootstrapServers...)
	}
	active := selectActiveED2KServers(list, time.Now())
	if limit > 0 && len(active) > limit {
		active = active[:limit]
	}
	return active
}

func (e *Engine) recordED2KClientID(engineCancel chan struct{}, clientID uint32) {
	if clientID < 16777216 || !e.lockIfActive(engineCancel) {
		return
	}
	e.ed2kClientID = clientID
	e.ed2kHighID = true
	e.ed2kHighIDAt = time.Now().Unix()
	kad := e.kadNode
	e.mut.Unlock()
	if kad != nil {
		kad.SetExternalIP(net.IPv4(byte(clientID), byte(clientID>>8), byte(clientID>>16), byte(clientID>>24)))
	}
}

func (e *Engine) recordED2KServerOutcome(engineCancel chan struct{}, addr string, ok bool, rtt time.Duration, highID bool) {
	if addr == "" || !e.lockIfActive(engineCancel) {
		return
	}
	defer e.mut.Unlock()
	now := time.Now().Unix()
	if ok && highID {
		e.ed2kHighID = true
		e.ed2kHighIDAt = now
	}
	for i := range e.ed2kServers {
		if !strings.EqualFold(e.ed2kServers[i].Addr, addr) {
			continue
		}
		e.ed2kServers[i].LastTried = now
		if ok {
			e.ed2kServers[i].LastGood = now
			e.ed2kServers[i].SuccessCount++
			e.ed2kServers[i].FailCount = 0
			rttMs := max(1, int(rtt.Milliseconds()))
			if e.ed2kServers[i].RTTMs == 0 {
				e.ed2kServers[i].RTTMs = rttMs
			} else {
				e.ed2kServers[i].RTTMs = (e.ed2kServers[i].RTTMs*3 + rttMs) / 4
			}
		} else {
			e.ed2kServers[i].FailCount++
		}
		return
	}
}

// StartP2PBootstrap kicks off background synchronization of community eD2K server.met
// and KAD nodes.dat lists (when cache is sparse or stale) and bootstraps the KAD node.
func (e *Engine) StartP2PBootstrap() {
	e.mut.Lock()
	if e.closed || e.client == nil || e.cancel == nil {
		e.mut.Unlock()
		return
	}
	engineCancel := e.cancel
	kad := e.kadNode
	lastNodes := e.lastNodesDatSync
	lastServers := e.lastServerMetSync
	serverCount := len(e.ed2kServers)
	e.mut.Unlock()

	e.workers.Add(1)
	go func() {
		defer e.workers.Done()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-engineCancel:
				cancel()
			case <-ctx.Done():
			}
		}()

		now := time.Now().Unix()
		client := e.externalHTTPClient()

		// 1. Sync nodes.dat if KAD routing table is sparse or last sync > 24h ago.
		if kad != nil {
			stats := kad.Stats()
			needNodes := stats.Contacts < 32 || (now-lastNodes) > int64(remoteNodeSyncPeriod.Seconds())
			if needNodes {
				if contacts, err := fetchRemoteNodesDat(ctx, client, ed2k.DefaultNodesDatURL); err == nil && len(contacts) > 0 {
					added := kad.AddContacts(contacts)
					if e.lockIfActive(engineCancel) {
						e.lastNodesDatSync = now
						_ = e.saveP2PIdentityLocked()
						e.mut.Unlock()
					}
					log.Printf("[p2p-kad] synced %d contacts from nodes.dat (added=%d)", len(contacts), added)
				}
			}
			bCtx, bCancel := context.WithTimeout(ctx, 5*time.Second)
			replied := kad.Bootstrap(bCtx)
			bCancel()
			if replied > 0 {
				st := kad.Stats()
				log.Printf("[p2p-kad] bootstrapped udp=%d replied=%d contacts=%d verified=%d extIP=%s",
					st.UDPPort, replied, st.Contacts, st.VerifiedContacts, st.ExternalIP)
			}
		}

		// 2. Sync server.met if server list is small or last sync > 24h ago.
		persisted := false
		needServers := serverCount < 12 || (now-lastServers) > int64(remoteNodeSyncPeriod.Seconds())
		if needServers && ctx.Err() == nil {
			if servers, err := fetchRemoteServerMet(ctx, client, ed2k.DefaultServerMetURL); err == nil && len(servers) > 0 {
				if e.lockIfActive(engineCancel) {
					e.mergeED2KServersLocked(servers)
					e.lastServerMetSync = now
					_ = e.saveP2PIdentityLocked()
					e.persistNodeCachesLocked()
					e.mut.Unlock()
					persisted = true
					log.Printf("[p2p-ed2k] synced %d servers from server.met", len(servers))
				}
			}
		}

		if !persisted && e.lockIfActive(engineCancel) {
			e.persistNodeCachesLocked()
			e.mut.Unlock()
		}

		// 3. Periodic lightweight maintenance: keep KAD routing table & external IP fresh
		// across multi-day uptime and auto-detect when inbound firewall ports open.
		ticker := time.NewTicker(kadMaintenancePeriod)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if kad != nil {
					st := kad.Stats()
					if st.VerifiedContacts < 16 {
						bCtx, bCancel := context.WithTimeout(ctx, 5*time.Second)
						_ = kad.Bootstrap(bCtx)
						bCancel()
					} else if st.ExternalIP == "" || st.Firewalled {
						fCtx, fCancel := context.WithTimeout(ctx, 3*time.Second)
						_ = kad.ProbeFirewall(fCtx)
						fCancel()
					}
				}
				if e.lockIfActive(engineCancel) {
					e.persistNodeCachesLocked()
					e.mut.Unlock()
				}
			}
		}
	}()
}

func fetchRemoteNodesDat(ctx context.Context, client *http.Client, rawURL string) ([]ed2k.KadContact, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "CloudTorrent/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("nodes.dat HTTP %d", resp.StatusCode)
	}
	const maxNodesDatBytes = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxNodesDatBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxNodesDatBytes {
		return nil, errors.New("nodes.dat exceeds size limit")
	}
	return ed2k.ParseNodesDat(data)
}

func fetchRemoteServerMet(ctx context.Context, client *http.Client, rawURL string) ([]ed2k.ServerEntry, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "CloudTorrent/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("server.met HTTP %d", resp.StatusCode)
	}
	const maxServerMetBytes = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxServerMetBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxServerMetBytes {
		return nil, errors.New("server.met exceeds size limit")
	}
	return ed2k.ParseServerMet(data)
}

// ImportKADNodesDat parses a binary nodes.dat payload and seeds the live KAD routing table.
func (e *Engine) ImportKADNodesDat(data []byte) (int, error) {
	contacts, err := ed2k.ParseNodesDat(data)
	if err != nil {
		return 0, err
	}
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.client == nil || e.closed || e.kadNode == nil {
		return 0, errors.New("kad node is not active")
	}
	added := e.kadNode.AddContacts(contacts)
	e.persistNodeCachesLocked()
	return added, nil
}

// KADNode exposes the active Kademlia v2 node (or nil when closed).
func (e *Engine) KADNode() *ed2k.KadNode {
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.closed {
		return nil
	}
	return e.kadNode
}

// SetEffectiveRateLimits applies live download/upload byte/sec caps to the
// running limiters (used by scheduled bandwidth windows) without overwriting
// the base Config values.
func (e *Engine) SetEffectiveRateLimits(downloadBps, uploadBps int64) {
	if downloadBps < 0 {
		downloadBps = 0
	}
	if uploadBps < 0 {
		uploadBps = 0
	}
	e.mut.Lock()
	defer e.mut.Unlock()
	if e.closed {
		return
	}
	if e.downloadLimiter != nil {
		e.downloadLimiter.SetLimit(transferLimit(downloadBps))
	}
	if e.uploadLimiter != nil {
		e.uploadLimiter.SetLimit(transferLimit(uploadBps))
	}
	e.effectiveDownloadLimit = downloadBps
	e.effectiveUploadLimit = uploadBps
}

// EffectiveRateLimits returns the currently enforced download/upload caps in bytes/sec.
func (e *Engine) EffectiveRateLimits() (int64, int64) {
	e.mut.Lock()
	defer e.mut.Unlock()
	return e.effectiveDownloadLimit, e.effectiveUploadLimit
}

// RefreshP2P triggers an immediate background refresh of BT DHT, KAD routing
// table + firewall check, and eD2K server list (rate-limited to once per 10s).
func (e *Engine) RefreshP2P() bool {
	e.mut.Lock()
	if e.closed || e.client == nil || e.cancel == nil {
		e.mut.Unlock()
		return false
	}
	if !e.p2pLastRefresh.IsZero() && time.Since(e.p2pLastRefresh) < 10*time.Second {
		e.mut.Unlock()
		return false
	}
	e.p2pLastRefresh = time.Now()
	engineCancel := e.cancel
	kad := e.kadNode
	client := e.client
	e.mut.Unlock()

	e.workers.Add(1)
	go func() {
		defer e.workers.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		go func() {
			select {
			case <-engineCancel:
				cancel()
			case <-ctx.Done():
			}
		}()

		var wg sync.WaitGroup
		if client != nil {
			for _, ds := range client.DhtServers() {
				if wrapper, ok := ds.(torrent.AnacrolixDhtServerWrapper); ok && wrapper.Server != nil {
					srv := wrapper.Server
					wg.Add(1)
					go func() {
						defer wg.Done()
						_, _ = srv.BootstrapContext(ctx)
					}()
				}
			}
		}
		if kad != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				bCtx, bCancel := context.WithTimeout(ctx, 5*time.Second)
				defer bCancel()
				_ = kad.Bootstrap(bCtx)
				fwCtx, fwCancel := context.WithTimeout(ctx, 4*time.Second)
				defer fwCancel()
				_ = kad.ProbeFirewall(fwCtx)
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			httpClient := e.externalHTTPClient()
			if servers, err := fetchRemoteServerMet(ctx, httpClient, ed2k.DefaultServerMetURL); err == nil && len(servers) > 0 {
				if e.lockIfActive(engineCancel) {
					e.mergeED2KServersLocked(servers)
					e.lastServerMetSync = time.Now().Unix()
					e.persistNodeCachesLocked()
					e.mut.Unlock()
				}
			}
			// Wake eD2K server scheduler if active so it refreshes server health / HighID.
			e.ed2kCallbackMu.Lock()
			wake := e.ed2kSrvWake
			e.ed2kCallbackMu.Unlock()
			if wake != nil {
				select {
				case wake <- struct{}{}:
				default:
				}
			}
		}()
		wg.Wait()
		if e.lockIfActive(engineCancel) {
			e.persistNodeCachesLocked()
			e.mut.Unlock()
		}
	}()
	return true
}

// P2PStats returns a thread-safe snapshot of BitTorrent DHT, eD2K, and KAD state.
func (e *Engine) P2PStats() P2PStats {
	e.mut.Lock()
	defer e.mut.Unlock()
	var st P2PStats
	if e.closed || e.client == nil {
		return st
	}
	st.BTPort = e.config.IncomingPort
	st.BTDHTNodesCached = len(e.btDHTCached)
	for _, ds := range e.client.DhtServers() {
		if wrapper, ok := ds.(torrent.AnacrolixDhtServerWrapper); ok && wrapper.Server != nil {
			st.BTDHTNodesLive += len(wrapper.Nodes())
		}
	}
	st.ED2KTCPPort = e.ed2kPort
	st.ED2KHighID = e.ed2kHighID && (time.Now().Unix()-e.ed2kHighIDAt < 3600)
	st.ED2KServersTotal = len(e.ed2kServers)
	for _, srv := range e.ed2kServers {
		if srv.SuccessCount > 0 && srv.FailCount == 0 {
			st.ED2KServersHealthy++
		}
	}
	if e.kadNode != nil {
		ks := e.kadNode.Stats()
		st.KADUDPPort = ks.UDPPort
		st.KADContacts = ks.Contacts
		st.KADVerified = ks.VerifiedContacts
		st.KADExternalIP = ks.ExternalIP
		st.KADFirewalled = ks.Firewalled
		st.KADLookups = ks.Lookups
		st.KADSourcesFound = ks.SourcesFound
	}
	return st
}
