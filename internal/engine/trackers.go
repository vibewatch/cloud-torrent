package engine

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/jpillora/cloud-torrent/internal/netpolicy"
)

const (
	bep15ProtocolID uint64 = 0x41727101980
	bep15ActionConn uint32 = 0
	maxExtraTrackers       = 12
)

// CuratedPublicTrackers lists widely peered global & Asia-friendly public BitTorrent
// trackers (UDP BEP-15 and HTTPS) probed dynamically per server deployment.
var CuratedPublicTrackers = []string{
	"udp://tracker.opentrackr.org:1337/announce",
	"udp://open.demonii.com:1337/announce",
	"udp://open.stealth.si:80/announce",
	"udp://exodus.desync.com:6969/announce",
	"udp://tracker.torrent.eu.org:451/announce",
	"udp://tracker.openbittorrent.com:6969/announce",
	"udp://explodie.org:6969/announce",
	"udp://opentracker.io:6969/announce",
	"udp://p4p.arenabg.com:1337/announce",
	"udp://tracker.dler.org:6969/announce",
	"udp://tracker.moeking.me:6969/announce",
	"udp://tracker.tiny-vps.com:6969/announce",
	"udp://retracker.lanta.me:2710/announce",
	"udp://open.free-tracker.ga:6969/announce",
	"https://tracker.tamersunion.org:443/announce",
	"https://tracker.gbitt.info:443/announce",
	"https://tracker.loligirl.cn:443/announce",
	"https://tr.burnabyhighstar.com:443/announce",
}

// DialFunc dials network ("udp" or "tcp") to host:port.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// ProbeTracker measures reachability and RTT for a UDP (BEP-15 connect) or HTTP(S)
// BitTorrent tracker without announcing any torrent infohash.
func ProbeTracker(ctx context.Context, rawURL string, dial DialFunc) (time.Duration, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return 0, errors.New("invalid tracker URL")
	}
	if dial == nil {
		dial = netpolicy.DialContext
	}
	switch strings.ToLower(parsed.Scheme) {
	case "udp":
		port := parsed.Port()
		if port == "" {
			return 0, errors.New("UDP tracker URL missing port")
		}
		return probeUDPTracker(ctx, net.JoinHostPort(parsed.Hostname(), port), dial)
	case "http", "https":
		return probeHTTPTracker(ctx, parsed.String(), dial)
	default:
		return 0, errors.New("unsupported tracker scheme")
	}
}

func probeUDPTracker(ctx context.Context, hostPort string, dial DialFunc) (time.Duration, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()

	var txBytes [4]byte
	if _, err := rand.Read(txBytes[:]); err != nil {
		return 0, err
	}
	txID := binary.BigEndian.Uint32(txBytes[:])

	var req [16]byte
	binary.BigEndian.PutUint64(req[0:8], bep15ProtocolID)
	binary.BigEndian.PutUint32(req[8:12], bep15ActionConn)
	binary.BigEndian.PutUint32(req[12:16], txID)

	started := time.Now()
	conn, err := dial(probeCtx, "udp", hostPort)
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	deadline := time.Now().Add(3 * time.Second)
	if ctxDeadline, ok := probeCtx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return 0, err
	}
	if _, err := conn.Write(req[:]); err != nil {
		return 0, err
	}
	var resp [16]byte
	n, err := conn.Read(resp[:])
	if err != nil {
		return 0, err
	}
	if n < 16 {
		return 0, errors.New("short UDP tracker connect response")
	}
	action := binary.BigEndian.Uint32(resp[0:4])
	respTxID := binary.BigEndian.Uint32(resp[4:8])
	if action != bep15ActionConn || respTxID != txID {
		return 0, errors.New("invalid UDP tracker connect response")
	}
	return time.Since(started), nil
}

func probeHTTPTracker(ctx context.Context, address string, dial DialFunc) (time.Duration, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	transport := &http.Transport{
		DialContext:           dial,
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: 3 * time.Second,
		DisableKeepAlives:     true,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, address, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "CloudTorrent-TrackerProbe/1.0")
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
	// Trackers queried without info_hash respond with 200 (bencoded failure reason)
	// or 400 Bad Request; 5xx/403/429 indicate unreachable or blocked endpoints.
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return 0, errors.New("HTTP tracker unavailable")
	}
	return time.Since(started), nil
}

func validTrackerAnnounce(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 512 {
		return false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "udp":
		return parsed.Port() != ""
	case "http", "https":
		return true
	default:
		return false
	}
}

// SetExtraTrackers updates the healthy ranked public trackers injected as a
// fallback announce tier on newly added and active torrents.
func (e *Engine) SetExtraTrackers(urls []string) {
	cleaned := make([]string, 0, min(len(urls), maxExtraTrackers))
	seen := make(map[string]struct{}, len(urls))
	for _, raw := range urls {
		if len(cleaned) >= maxExtraTrackers {
			break
		}
		trimmed := strings.TrimSpace(raw)
		if !validTrackerAnnounce(trimmed) {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		cleaned = append(cleaned, trimmed)
	}

	e.mut.Lock()
	defer e.mut.Unlock()
	if slices.Equal(e.extraTrackers, cleaned) {
		return
	}
	e.extraTrackers = cleaned
	if len(cleaned) == 0 || e.client == nil || e.closed {
		return
	}
	tier := [][]string{slices.Clone(cleaned)}
	for _, entry := range e.ts {
		if entry != nil && entry.t != nil && entry.Started {
			entry.t.AddTrackers(tier)
		}
	}
}

// ExtraTrackers returns a copy of currently configured extra public trackers.
func (e *Engine) ExtraTrackers() []string {
	e.mut.Lock()
	defer e.mut.Unlock()
	return slices.Clone(e.extraTrackers)
}

func (e *Engine) withExtraTrackersLocked(spec *torrent.TorrentSpec) *torrent.TorrentSpec {
	if spec == nil || len(e.extraTrackers) == 0 {
		return spec
	}
	existing := make(map[string]struct{}, 16)
	for _, tier := range spec.Trackers {
		for _, tr := range tier {
			existing[strings.TrimSpace(tr)] = struct{}{}
		}
	}
	missing := make([]string, 0, len(e.extraTrackers))
	for _, tr := range e.extraTrackers {
		if _, ok := existing[tr]; !ok {
			missing = append(missing, tr)
		}
	}
	if len(missing) == 0 {
		return spec
	}
	cloned := *spec
	tiers := make([][]string, 0, len(spec.Trackers)+1)
	for _, tier := range spec.Trackers {
		tiers = append(tiers, slices.Clone(tier))
	}
	tiers = append(tiers, missing)
	cloned.Trackers = tiers
	return &cloned
}
