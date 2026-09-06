package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

const (
	subsPleaseAPI       = "https://subsplease.org/api/"
	subsPleasePageSize  = 30
	subsPleasePageLimit = 5
)

func (s *Server) searchSubsPlease(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	if page > subsPleasePageLimit {
		return []searchResult{}, false, nil
	}
	params := url.Values{
		"f":  {"search"},
		"tz": {"UTC"},
		"s":  {query},
		"p":  {strconv.Itoa(page - 1)},
	}
	data, err := s.fetchProviderBytes(
		ctx, subsPleaseAPI+"?"+params.Encode(), maxSearchResponseBytes, "subsplease.org",
	)
	if err != nil {
		return nil, false, err
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return nil, false, errors.New("invalid SubsPlease response")
	}
	if data[0] == '[' {
		var empty []json.RawMessage
		if err := json.Unmarshal(data, &empty); err != nil || len(empty) != 0 {
			return nil, false, errors.New("invalid SubsPlease response")
		}
		return []searchResult{}, false, nil
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(data, &payload); err != nil || payload == nil {
		return nil, false, errors.New("invalid SubsPlease response")
	}
	if raw, ok := payload["error"]; ok {
		var message string
		if json.Unmarshal(raw, &message) == nil && message == "limit_reached" {
			return []searchResult{}, false, nil
		}
		return nil, false, errors.New("SubsPlease search failed")
	}
	keys := make([]string, 0, len(payload))
	for key := range payload {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	results := make([]searchResult, 0, min(len(keys)*3, maxCachedProviderResults))
	for _, title := range keys {
		titleName := boundedSearchValue(title, 500)
		if titleName == "" {
			continue
		}
		var release struct {
			ReleaseDate string `json:"release_date"`
			Page        string `json:"page"`
			Episode     string `json:"episode"`
			Downloads   []struct {
				Resolution string `json:"res"`
				Magnet     string `json:"magnet"`
			} `json:"downloads"`
		}
		if err := json.Unmarshal(payload[title], &release); err != nil {
			continue
		}
		details := ""
		if slug := validSlug(release.Page); slug != "" {
			details = "https://subsplease.org/shows/" + slug + "/"
		}
		for _, download := range release.Downloads {
			if len(results) == maxCachedProviderResults {
				break
			}
			magnet := validMagnet(download.Magnet)
			if magnet == "" {
				continue
			}
			name := titleName
			if resolution := strings.TrimSpace(download.Resolution); resolution != "" {
				name += " · " + resolution + "p"
			}
			categories := nativeResultCategories("subsplease", "anime")
			if strings.EqualFold(release.Episode, "movie") {
				categories = append(categories, nativeResultCategories("subsplease", "movie")...)
			}
			results = append(results, searchResult{
				Name: boundedSearchValue(name, 500), Provider: "SubsPlease", Magnet: magnet, URL: details,
				Size: magnetSize(magnet), Published: parseSearchDate(release.ReleaseDate),
				Categories: categories,
			})
		}
	}
	return results, page < subsPleasePageLimit && len(keys) >= subsPleasePageSize, nil
}

func magnetSize(value string) int64 {
	parsed, err := url.Parse(value)
	if err != nil {
		return 0
	}
	size, err := strconv.ParseInt(parsed.Query().Get("xl"), 10, 64)
	if err != nil || size < 0 {
		return 0
	}
	return size
}

func validSlug(value string) string {
	value = strings.Trim(strings.TrimSpace(value), "/")
	if value == "" {
		return ""
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') && (character < 'A' || character > 'Z') &&
			(character < '0' || character > '9') && character != '-' {
			return ""
		}
	}
	return value
}
