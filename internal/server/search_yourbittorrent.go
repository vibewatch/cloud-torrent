package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	yourBittorrentAPI       = "https://yourbittorrent.com/api/search.json"
	yourBittorrentPageLimit = 1000 / searchPageSize
)

func (s *Server) searchYourBittorrent(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.cachedProviderSearch(ctx, "yourbittorrent", query, page, 15*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		return s.fetchYourBittorrent(operationCtx, query, page)
	})
}

func (s *Server) fetchYourBittorrent(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	params := url.Values{
		"q":     {query},
		"page":  {strconv.Itoa(page)},
		"limit": {strconv.Itoa(searchPageSize)},
		"sort":  {"seeds"},
		"order": {"desc"},
	}
	data, err := s.fetchProviderBytes(
		ctx, yourBittorrentAPI+"?"+params.Encode(), maxSearchResponseBytes, "yourbittorrent.com",
	)
	if err != nil {
		return nil, false, err
	}
	var response struct {
		Status     string `json:"status"`
		Count      int    `json:"count"`
		TotalFound int    `json:"total_found"`
		Results    []struct {
			Name        string `json:"name"`
			InfoHash    string `json:"infohash"`
			Magnet      string `json:"magnet"`
			TorrentFile string `json:"torrent_file"`
			URL         string `json:"url"`
			Category    string `json:"category"`
			Size        int64  `json:"size_bytes"`
			Seeds       int    `json:"seeds"`
			Peers       int    `json:"peers"`
			Added       string `json:"added_iso"`
		} `json:"results"`
	}
	if err := json.Unmarshal(data, &response); err != nil || response.Status != "ok" {
		return nil, false, errors.New("invalid YourBittorrent response")
	}
	results := make([]searchResult, 0, min(len(response.Results), searchPageSize))
	for _, item := range response.Results {
		if len(results) == searchPageSize {
			break
		}
		if strings.EqualFold(item.Category, "adult") || strings.EqualFold(item.Category, "xxx") {
			continue
		}
		name := boundedSearchValue(item.Name, 500)
		magnet := validMagnet(item.Magnet)
		if magnet == "" {
			magnet = magnetFromHash(item.InfoHash, name)
		}
		torrent := validProviderURL(item.TorrentFile, "yourbittorrent.com")
		if name == "" || (magnet == "" && torrent == "") {
			continue
		}
		seeders, leechers := max(item.Seeds, 0), max(item.Peers, 0)
		results = append(results, searchResult{
			Name: name, Provider: "YourBittorrent", Magnet: magnet, Torrent: torrent,
			URL:  validProviderURL(item.URL, "yourbittorrent.com"),
			Size: max(item.Size, 0), Seeders: &seeders, Leechers: &leechers,
			Published: parseSearchDate(item.Added),
		})
	}
	return results, page < yourBittorrentPageLimit && response.TotalFound > page*searchPageSize, nil
}
