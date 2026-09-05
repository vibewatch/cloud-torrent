package engine

import (
	"fmt"
	"strings"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/mse"
	"golang.org/x/time/rate"
)

type Config struct {
	AutoStart         bool
	DisableEncryption bool
	DownloadDirectory string
	EnableUpload      bool
	EnableSeeding     bool
	IncomingPort      int
	DownloadRateLimit int64
	UploadRateLimit   int64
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
	// Keep non-nil limiters even when unlimited so existing peers support live
	// changes. One MiB accommodates upstream peer chunks and HTTP/2 reads.
	config.DownloadRateLimiter = rate.NewLimiter(transferLimit(c.DownloadRateLimit), 1<<20)
	config.UploadRateLimiter = rate.NewLimiter(transferLimit(c.UploadRateLimit), 1<<20)
	if c.DisableEncryption {
		config.HeaderObfuscationPolicy = torrent.HeaderObfuscationPolicy{RequirePreferred: true}
		config.CryptoProvides = mse.CryptoMethodPlaintext
	}
	return config
}

func transferLimit(bytesPerSecond int64) rate.Limit {
	if bytesPerSecond == 0 {
		return rate.Inf
	}
	return rate.Limit(bytesPerSecond)
}
