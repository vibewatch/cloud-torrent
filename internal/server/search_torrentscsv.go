package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"time"
)

const torrentsCSVAPI = "https://torrents-csv.com/service/search"

func (s *Server) searchTorrentsCSV(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	if page > 1 {
		return []searchResult{}, false, nil
	}
	return s.cachedProviderSearch(ctx, "torrents-csv", query, page, 15*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		params := url.Values{"q": {query}, "size": {strconv.Itoa(searchPageSize)}}
		data, err := s.fetchProviderBytes(
			operationCtx, torrentsCSVAPI+"?"+params.Encode(), maxSearchResponseBytes, "torrents-csv.com",
		)
		if err != nil {
			return nil, false, err
		}
		var response struct {
			Torrents []struct {
				InfoHash string `json:"infohash"`
				Name     string `json:"name"`
				Size     int64  `json:"size_bytes"`
				Created  int64  `json:"created_unix"`
				Seeders  int    `json:"seeders"`
				Leechers int    `json:"leechers"`
			} `json:"torrents"`
		}
		if err := json.Unmarshal(data, &response); err != nil || response.Torrents == nil {
			return nil, false, errors.New("invalid Torrents CSV response")
		}
		results := make([]searchResult, 0, min(len(response.Torrents), searchPageSize))
		for _, item := range response.Torrents {
			if len(results) == searchPageSize {
				break
			}
			name := boundedSearchValue(item.Name, 500)
			magnet := magnetFromHash(item.InfoHash, name)
			if name == "" || magnet == "" {
				continue
			}
			seeders, leechers := max(item.Seeders, 0), max(item.Leechers, 0)
			results = append(results, searchResult{
				Name: name, Provider: "Torrents CSV", Magnet: magnet,
				Size: max(item.Size, 0), Seeders: &seeders, Leechers: &leechers,
				Published: unixSearchDate(item.Created),
			})
		}
		return results, false, nil
	})
}

func unixSearchDate(timestamp int64) string {
	if timestamp <= 0 {
		return ""
	}
	parsed := time.Unix(timestamp, 0).UTC()
	if parsed.Year() < 1970 || parsed.Year() > 2200 {
		return ""
	}
	return parsed.Format(time.RFC3339)
}
