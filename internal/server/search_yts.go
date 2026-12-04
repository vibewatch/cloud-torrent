package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const ytsAPIBase = "https://movies-api.accel.li/api/v2/list_movies.json"

type flexibleInt64 int64

func (value *flexibleInt64) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		*value = 0
		return nil
	}
	if data[0] == '"' {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
		parsed, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return err
		}
		*value = flexibleInt64(parsed)
		return nil
	}
	parsed, err := strconv.ParseInt(string(data), 10, 64)
	if err != nil {
		return err
	}
	*value = flexibleInt64(parsed)
	return nil
}

func (s *Server) searchYTS(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	params := url.Values{
		"query_term": {query},
		"limit":      {strconv.Itoa(searchPageSize)},
		"page":       {strconv.Itoa(page)},
		"sort_by":    {"seeds"},
		"order_by":   {"desc"},
	}
	data, err := s.fetchProviderBytes(
		ctx, ytsAPIBase+"?"+params.Encode(), maxSearchResponseBytes, "movies-api.accel.li",
	)
	if err != nil {
		return nil, false, err
	}
	var response struct {
		Status        string `json:"status"`
		StatusMessage string `json:"status_message"`
		Data          struct {
			MovieCount int `json:"movie_count"`
			Limit      int `json:"limit"`
			Page       int `json:"page_number"`
			Movies     []struct {
				Title     string `json:"title"`
				TitleLong string `json:"title_long"`
				URL       string `json:"url"`
				Torrents  []struct {
					URL          string        `json:"url"`
					Hash         string        `json:"hash"`
					Quality      string        `json:"quality"`
					Type         string        `json:"type"`
					VideoCodec   string        `json:"video_codec"`
					BitDepth     string        `json:"bit_depth"`
					SizeBytes    flexibleInt64 `json:"size_bytes"`
					Seeds        int           `json:"seeds"`
					Peers        int           `json:"peers"`
					DateUploaded string        `json:"date_uploaded"`
				} `json:"torrents"`
			} `json:"movies"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, false, errors.New("invalid YTS response")
	}
	if response.Status != "ok" {
		if response.StatusMessage == "" {
			response.StatusMessage = "request failed"
		}
		return nil, false, fmt.Errorf("YTS: %s", response.StatusMessage)
	}
	results := make([]searchResult, 0, min(len(response.Data.Movies)*2, maxCachedProviderResults))
	for _, movie := range response.Data.Movies[:min(len(response.Data.Movies), searchPageSize)] {
		title := movie.TitleLong
		if title == "" {
			title = movie.Title
		}
		title = boundedSearchValue(title, 500)
		if title == "" {
			continue
		}
		details := validProviderURL(movie.URL, ytsWebHosts...)
		for _, torrent := range movie.Torrents {
			if len(results) == maxCachedProviderResults {
				break
			}
			source := strings.TrimSpace(torrent.URL)
			if parsed, err := url.Parse(source); err != nil || parsed.Scheme != "https" || validHTTPSource(source) == "" {
				source = ""
			}
			magnet := ""
			if source == "" {
				magnet = magnetFromHash(torrent.Hash, title)
			}
			if source == "" && magnet == "" {
				continue
			}
			variant := []string{torrent.Quality, torrent.Type, torrent.VideoCodec, torrent.BitDepth}
			name := title
			for _, part := range variant {
				if part = strings.TrimSpace(part); part != "" {
					name += " · " + part
				}
			}
			seeders, leechers := max(torrent.Seeds, 0), max(torrent.Peers, 0)
			size := max(int64(torrent.SizeBytes), 0)
			results = append(results, searchResult{
				infoHash: canonicalInfoHash(torrent.Hash),
				Name:     boundedSearchValue(name, 500), Provider: "YTS", Torrent: source, Magnet: magnet, URL: details,
				Size: size, Seeders: &seeders, Leechers: &leechers,
				Published:  parseSearchDate(torrent.DateUploaded),
				Categories: addSearchCategory(nativeResultCategories("yts", torrent.Quality), 2000),
			})
		}
	}
	limit := response.Data.Limit
	if limit <= 0 {
		limit = searchPageSize
	}
	return results, response.Data.MovieCount > page*limit, nil
}
