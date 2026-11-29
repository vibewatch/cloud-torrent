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
	providers := []struct {
		name     string
		query    string
		optional bool
		search   func(*Server, context.Context, string, int) ([]searchResult, bool, error)
	}{
		{name: "Internet Archive", query: "ubuntu", search: (*Server).searchInternetArchive},
		{name: "Nyaa", query: "one piece", search: (*Server).searchNyaa},
		{name: "YTS", query: "matrix", search: (*Server).searchYTS},
		{name: "Knaben", query: "ubuntu", search: (*Server).searchKnaben},
		{name: "Anime Tosho", query: "one piece", search: (*Server).searchAnimeTosho},
		{name: "SubsPlease", query: "one piece", search: (*Server).searchSubsPlease},
		{name: "YourBittorrent", query: "ubuntu", search: (*Server).searchYourBittorrent},
		{name: "Bangumi Moe", query: "one piece", search: (*Server).searchBangumi},
		{name: "Academic Torrents", query: "machine learning", search: (*Server).searchAcademicTorrents},
		{name: "FOSS Torrents", query: "ubuntu", search: (*Server).searchFOSSTorrents},
		{name: "Arch Linux", query: "arch linux", search: (*Server).searchArchLinux},
		{name: "Torrents CSV", query: "ubuntu", search: (*Server).searchTorrentsCSV},
		{name: "Torlock", query: "ubuntu", search: (*Server).searchTorlock},
		{name: "ACG.RIP", query: "1080p", search: (*Server).searchACGRip},
		{name: "Mikan", query: "初音", search: (*Server).searchMikan},
		{name: "AniRena", query: "one piece", optional: true, search: (*Server).searchAniRena},
		{name: "APIBay", query: "ubuntu", optional: true, search: (*Server).searchAPIBay},
		{name: "BitSearch", query: "ubuntu", optional: true, search: (*Server).searchBitSearch},
		{name: "TorrentDownloads", query: "ubuntu", search: (*Server).searchTorrentDownloads},
		{name: "1337x", query: "ubuntu", optional: true, search: (*Server).search1337x},
		{name: "LimeTorrents", query: "ubuntu", optional: true, search: (*Server).searchLimeTorrents},
		{name: "TorrentGalaxy clone", query: "ubuntu", optional: true, search: (*Server).searchTorrentGalaxy},
		{name: "TheRARBG", query: "matrix", optional: true, search: (*Server).searchTheRARBG},
		{name: "EZTV", query: "breaking bad", optional: true, search: (*Server).searchEZTV},
		{name: "RuTor", query: "matrix", optional: true, search: (*Server).searchRuTor},
		{name: "Byrutor", query: "elden ring", optional: true, search: (*Server).searchByrutor},
		{name: "FitGirl Repacks", query: "cyberpunk", optional: true, search: (*Server).searchFitGirl},
		{name: "Kiwix", query: "wikipedia", search: (*Server).searchKiwix},
		{name: "LinuxTracker", query: "debian", search: (*Server).searchLinuxTracker},
		{name: "DMHY", query: "one piece", optional: true, search: (*Server).searchDMHY},
		{name: "Tokyo Toshokan", query: "one piece", search: (*Server).searchTokyoTosho},
		{name: "52BT", query: "流浪地球", optional: true, search: (*Server).search52BT},
	}
	for _, provider := range providers {
		t.Run(provider.name, func(t *testing.T) {
			var results []searchResult
			var err error
			attempts := 1
			if !provider.optional {
				attempts = 2
			}
			for attempt := 1; attempt <= attempts; attempt++ {
				s := &Server{remote: remoteClient()}
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				results, _, err = provider.search(s, ctx, provider.query, 1)
				cancel()
				if err == nil && len(results) != 0 {
					break
				}
				if attempt < attempts {
					t.Logf("provider attempt %d returned %d results with error %v; retrying once", attempt, len(results), err)
					time.Sleep(time.Second)
				}
			}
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
