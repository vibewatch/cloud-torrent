package main

import (
	"log"
	"path/filepath"

	"github.com/jpillora/cloud-torrent/internal/server"
	"github.com/jpillora/opts"
)

var version = "0.1.93" // Overridden by ldflags for tagged releases.

func main() {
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
