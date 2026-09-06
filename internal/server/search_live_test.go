package server

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestLiveSearchProviders(t *testing.T) {
	if os.Getenv("CLOUD_TORRENT_LIVE_SEARCH") != "1" {
		t.Skip("set CLOUD_TORRENT_LIVE_SEARCH=1 to test public provider contracts")
	}
	s := &Server{remote: remoteClient()}
	providers := []struct {
		name     string
		query    string
		optional bool
		search   func(context.Context, string, int) ([]searchResult, bool, error)
	}{
		{name: "Internet Archive", query: "ubuntu", search: s.searchInternetArchive},
		{name: "Nyaa", query: "one piece", search: s.searchNyaa},
		{name: "YTS", query: "matrix", search: s.searchYTS},
		{name: "Knaben", query: "ubuntu", search: s.searchKnaben},
		{name: "Anime Tosho", query: "one piece", search: s.searchAnimeTosho},
		{name: "SubsPlease", query: "one piece", search: s.searchSubsPlease},
		{name: "YourBittorrent", query: "ubuntu", search: s.searchYourBittorrent},
		{name: "Bangumi Moe", query: "one piece", search: s.searchBangumi},
		{name: "Academic Torrents", query: "machine learning", search: s.searchAcademicTorrents},
		{name: "FOSS Torrents", query: "ubuntu", search: s.searchFOSSTorrents},
		{name: "Arch Linux", query: "arch linux", search: s.searchArchLinux},
		{name: "Torrents CSV", query: "ubuntu", search: s.searchTorrentsCSV},
		{name: "Torlock", query: "ubuntu", search: s.searchTorlock},
		{name: "ACG.RIP", query: "1080p", search: s.searchACGRip},
		{name: "Mikan", query: "初音", search: s.searchMikan},
		{name: "AniRena", query: "one piece", search: s.searchAniRena},
		{name: "APIBay", query: "ubuntu", optional: true, search: s.searchAPIBay},
		{name: "BitSearch", query: "ubuntu", optional: true, search: s.searchBitSearch},
		{name: "TorrentDownloads", query: "ubuntu", search: s.searchTorrentDownloads},
		{name: "1337x", query: "ubuntu", optional: true, search: s.search1337x},
		{name: "LimeTorrents", query: "ubuntu", optional: true, search: s.searchLimeTorrents},
		{name: "TorrentGalaxy clone", query: "ubuntu", optional: true, search: s.searchTorrentGalaxy},
	}
	for _, provider := range providers {
		t.Run(provider.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			results, _, err := provider.search(ctx, provider.query, 1)
			if err != nil {
				if provider.optional {
					t.Skipf("best-effort provider unavailable: %v", err)
				}
				t.Fatal(err)
			}
			if len(results) == 0 {
				if provider.optional {
					t.Skip("best-effort provider returned no results for its smoke query")
				}
				t.Fatal("provider returned no results for its smoke query")
			}
			if len(results) > maxCachedProviderResults {
				t.Fatalf("provider exceeded the result limit: %d", len(results))
			}
			for _, result := range results {
				if result.Name == "" || result.Provider != provider.name ||
					(validMagnet(result.Magnet) == "" && validHTTPSource(result.Torrent) == "") {
					t.Fatalf("provider returned an unusable result: %+v", result)
				}
			}
		})
	}
}
