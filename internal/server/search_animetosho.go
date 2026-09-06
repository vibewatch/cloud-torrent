package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
)

const animeToshoAPI = "https://feed.animetosho.net/json"

func (s *Server) searchAnimeTosho(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	params := url.Values{
		"q":     {query},
		"limit": {strconv.Itoa(searchPageSize)},
		"page":  {strconv.Itoa(page)},
	}
	data, err := s.fetchProviderBytes(
		ctx, animeToshoAPI+"?"+params.Encode(), maxSearchResponseBytes, "feed.animetosho.net",
	)
	if err != nil {
		return nil, false, err
	}
	var items []struct {
		Title      string `json:"title"`
		InfoHash   string `json:"info_hash"`
		TotalSize  int64  `json:"total_size"`
		Timestamp  int64  `json:"timestamp"`
		Seeders    int    `json:"seeders"`
		Leechers   int    `json:"leechers"`
		TorrentURL string `json:"torrent_url"`
		MagnetURI  string `json:"magnet_uri"`
		Link       string `json:"link"`
	}
	if err := json.Unmarshal(data, &items); err != nil || items == nil {
		return nil, false, errors.New("invalid Anime Tosho response")
	}
	results := make([]searchResult, 0, min(len(items), searchPageSize))
	for _, item := range items {
		if len(results) == searchPageSize {
			break
		}
		name := boundedSearchValue(item.Title, 500)
		if name == "" {
			continue
		}
		magnet := validMagnet(item.MagnetURI)
		torrent := validHTTPSource(item.TorrentURL)
		if magnet == "" && torrent == "" {
			magnet = magnetFromHash(item.InfoHash, name)
		}
		if magnet == "" && torrent == "" {
			continue
		}
		seeders, leechers := max(item.Seeders, 0), max(item.Leechers, 0)
		results = append(results, searchResult{
			infoHash: canonicalInfoHash(item.InfoHash),
			Name:     name, Provider: "Anime Tosho",
			Magnet: magnet, Torrent: torrent, URL: validHTTPSource(item.Link),
			Size: max(item.TotalSize, 0), Seeders: &seeders, Leechers: &leechers,
			Published: unixSearchDate(item.Timestamp),
		})
	}
	return results, len(items) >= searchPageSize, nil
}
