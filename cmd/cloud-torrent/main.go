package main

import (
	"bufio"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/jpillora/cloud-torrent/internal/server"
	"github.com/jpillora/opts"
)

var version = "0.1.122" // Overridden by ldflags for tagged releases.

func configureDefaultFileIO() {
	// Default to classic pread/pwrite file I/O instead of mmap so sustained
	// multi-stream BitTorrent downloads do not bloat process RSS with multi-GiB
	// kernel mmap page cache while preserving ReleaseCompletedFiles eviction.
	if _, ok := os.LookupEnv("TORRENT_STORAGE_DEFAULT_FILE_IO"); !ok {
		_ = os.Setenv("TORRENT_STORAGE_DEFAULT_FILE_IO", "classic")
	}
}

func configureDefaultMemoryLimit() {
	if os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	const minLimit int64 = 384 << 20
	const maxLimit int64 = 1536 << 20 // 1.5 GiB soft GC target
	target := maxLimit
	if f, err := os.Open("/proc/meminfo"); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "MemTotal:") {
				fields := strings.Fields(line)
				if len(fields) >= 2 {
					if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil && kb > 0 {
						thirtyFivePct := (kb * 1024 * 35) / 100
						if thirtyFivePct < target {
							target = thirtyFivePct
						}
					}
				}
				break
			}
		}
	}
	if target < minLimit {
		target = minLimit
	}
	debug.SetMemoryLimit(target)
}

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "auth" {
		if err := server.RunAuthCLI(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	configureDefaultFileIO()
	configureDefaultMemoryLimit()
	s := server.Server{
		Title:      "Cloud Torrent",
		Port:       3000,
		ConfigPath: filepath.Join("config", "cloud-torrent.json"),
	}

	o := opts.New(&s)
	o.Version(version)
	o.PkgRepo()
	o.SetLineWidth(96)
	o.Parse()

	if err := s.Run(version); err != nil {
		log.Fatal(err)
	}
}
