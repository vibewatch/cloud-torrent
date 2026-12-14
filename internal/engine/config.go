package engine

import (
	"fmt"
	"math"
	"net/http"
	"reflect"
	"runtime/debug"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/mse"
	"github.com/jpillora/cloud-torrent/internal/netpolicy"
	"golang.org/x/time/rate"
)

const (
	DefaultMaxActiveDownloads         = 10
	DefaultDiskAutoPauseGiB           = 20
	defaultEstablishedConnsPerTorrent = 40
	defaultHalfOpenConnsPerTorrent    = 16
	defaultTotalHalfOpenConns         = 64
	defaultMaxUnverifiedBytes         = 48 << 20
)

type Config struct {
	AutoStart               bool
	DisableEncryption       bool
	DownloadDirectory       string
	StateDirectory          string           `json:"-"`
	MediaDirectories        []MediaDirectory `json:",omitzero"`
	DefaultMediaDirectory   string
	EnableUpload            bool
	EnableSeeding           bool
	IncomingPort            int
	DownloadRateLimit       int64
	UploadRateLimit         int64
	MaxActiveDownloads      int
	CompletedRetentionHours int
	AutoImportCompleted     bool
	AutoFetchSubtitles      bool
	AutoReplaceStalled      bool
	DiskLowWarningGiB       int
	DiskAutoPauseGiB        int
}

type MediaDirectory struct {
	Name string
	Path string
}

func (c Config) MediaRoots() []string {
	if c.MediaDirectories == nil {
		return nil
	}
	roots := make([]string, len(c.MediaDirectories))
	for index, directory := range c.MediaDirectories {
		roots[index] = directory.Path
	}
	return roots
}

func (c Config) Equal(other Config) bool {
	return reflect.DeepEqual(c, other)
}

func (c Config) Validate() error {
	for name, limit := range map[string]int64{"download": c.DownloadRateLimit, "upload": c.UploadRateLimit} {
		if limit < 0 || limit > 1<<40 {
			return fmt.Errorf("invalid %s rate limit %d (must be 0–1099511627776 bytes/second)", name, limit)
		}
	}
	if c.IncomingPort < 1 || c.IncomingPort > 65535 {
		return fmt.Errorf("invalid incoming port %d (must be 1–65535)", c.IncomingPort)
	}
	if c.MaxActiveDownloads < 0 || c.MaxActiveDownloads > 10000 {
		return fmt.Errorf("invalid maximum active downloads %d (must be 0–10000)", c.MaxActiveDownloads)
	}
	if c.CompletedRetentionHours < 0 || c.CompletedRetentionHours > 87600 {
		return fmt.Errorf("invalid completed retention %d hours (must be 0–87600)", c.CompletedRetentionHours)
	}
	if c.DiskLowWarningGiB < 0 || c.DiskLowWarningGiB > 100000 {
		return fmt.Errorf("invalid disk low warning threshold %d GiB (must be 0–100000)", c.DiskLowWarningGiB)
	}
	if c.DiskAutoPauseGiB < 0 || c.DiskAutoPauseGiB > 100000 {
		return fmt.Errorf("invalid disk auto-pause threshold %d GiB (must be 0–100000)", c.DiskAutoPauseGiB)
	}
	if strings.TrimSpace(c.DownloadDirectory) == "" {
		return fmt.Errorf("download directory must not be empty")
	}
	return nil
}

func (c Config) clientConfig() *torrent.ClientConfig {
	config := torrent.NewDefaultClientConfig()
	config.DataDir = c.DownloadDirectory
	config.NoUpload = !c.EnableUpload
	config.Seed = c.EnableSeeding && c.EnableUpload
	config.ListenPort = c.IncomingPort
	config.HTTPDialContext = netpolicy.DialContext
	config.TrackerDialContext = netpolicy.DialContext
	config.WebTransport = &http.Transport{
		DialContext: netpolicy.DialContext, MaxConnsPerHost: 10,
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout: 30 * time.Second,
	}
	// Keep non-nil limiters even when unlimited so existing peers support live
	// changes. One MiB accommodates upstream peer chunks and HTTP/2 reads.
	config.DownloadRateLimiter = rate.NewLimiter(transferLimit(c.DownloadRateLimit), 1<<20)
	config.UploadRateLimiter = rate.NewLimiter(transferLimit(c.UploadRateLimit), 1<<20)
	if c.DisableEncryption {
		config.HeaderObfuscationPolicy = torrent.HeaderObfuscationPolicy{RequirePreferred: true}
		config.CryptoProvides = mse.CryptoMethodPlaintext
	}
	// Apply bounded production peer/buffer caps by default so large queues
	// (100-300+ torrents) stay memory-efficient even without a low GOMEMLIMIT.
	config.EstablishedConnsPerTorrent = min(config.EstablishedConnsPerTorrent, defaultEstablishedConnsPerTorrent)
	config.HalfOpenConnsPerTorrent = min(config.HalfOpenConnsPerTorrent, defaultHalfOpenConnsPerTorrent)
	config.TotalHalfOpenConns = min(config.TotalHalfOpenConns, defaultTotalHalfOpenConns)
	config.MaxUnverifiedBytes = min(config.MaxUnverifiedBytes, defaultMaxUnverifiedBytes)
	config.PieceHashersPerTorrent = min(config.PieceHashersPerTorrent, 2)
	applyMemoryLimit(config, debug.SetMemoryLimit(-1))
	return config
}

func applyMemoryLimit(config *torrent.ClientConfig, limit int64) {
	if limit <= 0 || limit == math.MaxInt64 || limit > 512<<20 {
		return
	}
	if limit <= 256<<20 {
		config.EstablishedConnsPerTorrent = min(config.EstablishedConnsPerTorrent, 16)
		config.HalfOpenConnsPerTorrent = min(config.HalfOpenConnsPerTorrent, 4)
		config.TotalHalfOpenConns = min(config.TotalHalfOpenConns, 16)
		config.TorrentPeersHighWater = min(config.TorrentPeersHighWater, 100)
		config.TorrentPeersLowWater = min(config.TorrentPeersLowWater, 20)
		config.MaxAllocPeerRequestDataPerConn = min(config.MaxAllocPeerRequestDataPerConn, 128<<10)
		config.MaxUnverifiedBytes = min(config.MaxUnverifiedBytes, 8<<20)
		config.PieceHashersPerTorrent = min(config.PieceHashersPerTorrent, 1)
		return
	}
	config.EstablishedConnsPerTorrent = min(config.EstablishedConnsPerTorrent, 32)
	config.HalfOpenConnsPerTorrent = min(config.HalfOpenConnsPerTorrent, 8)
	config.TotalHalfOpenConns = min(config.TotalHalfOpenConns, 32)
	config.TorrentPeersHighWater = min(config.TorrentPeersHighWater, 200)
	config.TorrentPeersLowWater = min(config.TorrentPeersLowWater, 32)
	config.MaxAllocPeerRequestDataPerConn = min(config.MaxAllocPeerRequestDataPerConn, 256<<10)
	config.MaxUnverifiedBytes = min(config.MaxUnverifiedBytes, 32<<20)
	config.PieceHashersPerTorrent = min(config.PieceHashersPerTorrent, 1)
}

func transferLimit(bytesPerSecond int64) rate.Limit {
	if bytesPerSecond == 0 {
		return rate.Inf
	}
	return rate.Limit(bytesPerSecond)
}
