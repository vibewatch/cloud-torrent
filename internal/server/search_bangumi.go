package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"time"
)

const bangumiAPI = "https://bangumi.moe/api/v2/torrent/search"

func (s *Server) searchBangumi(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.cachedProviderSearch(ctx, "bangumi", query, page, 5*time.Minute, func(operationCtx context.Context) ([]searchResult, bool, error) {
		return s.fetchBangumi(operationCtx, query, page)
	})
}

func (s *Server) fetchBangumi(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	params := url.Values{
		"query": {query},
		"p":     {strconv.Itoa(page)},
		"limit": {strconv.Itoa(searchPageSize)},
	}
	data, err := s.fetchProviderBytes(ctx, bangumiAPI+"?"+params.Encode(), maxSearchResponseBytes, "bangumi.moe")
	if err != nil {
		return nil, false, err
	}
	var response struct {
		Success   bool `json:"success"`
		PageCount int  `json:"page_count"`
		Torrents  []struct {
			Title       string `json:"title"`
			Magnet      string `json:"magnet"`
			InfoHash    string `json:"infoHash"`
			Size        string `json:"size"`
			Seeders     int    `json:"seeders"`
			Leechers    int    `json:"leechers"`
			PublishedAt string `json:"publish_time"`
			CategoryTag string `json:"category_tag_id"`
		} `json:"torrents"`
	}
	if err := json.Unmarshal(data, &response); err != nil || !response.Success {
		return nil, false, errors.New("invalid Bangumi Moe response")
	}
	results := make([]searchResult, 0, min(len(response.Torrents), searchPageSize))
	for _, item := range response.Torrents {
		if len(results) == searchPageSize {
			break
		}
		name := boundedSearchValue(item.Title, 500)
		magnet := validMagnet(item.Magnet)
		if magnet == "" {
			magnet = magnetFromHash(item.InfoHash, name)
		}
		if name == "" || magnet == "" {
			continue
		}
		seeders, leechers := max(item.Seeders, 0), max(item.Leechers, 0)
		results = append(results, searchResult{
			Name: name, Provider: "Bangumi Moe", Magnet: magnet,
			Size: parseHumanSize(item.Size), Seeders: &seeders, Leechers: &leechers,
			Published:  parseSearchDate(item.PublishedAt),
			Categories: nativeResultCategories("bangumi", item.CategoryTag),
		})
	}
	return results, page < response.PageCount, nil
}
