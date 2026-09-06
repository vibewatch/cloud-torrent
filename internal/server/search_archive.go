package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

func (s *Server) searchInternetArchive(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	params := url.Values{
		"q":      {`(` + query + `) AND format:"Archive BitTorrent"`},
		"fl[]":   {"identifier", "title", "item_size", "date", "mediatype"},
		"rows":   {strconv.Itoa(searchPageSize)},
		"page":   {strconv.Itoa(page)},
		"output": {"json"},
	}
	var mediaTypes []string
	for _, key := range nativeCategoryKeys("archive", selectedSearchCategories(ctx)) {
		mediaTypes = append(mediaTypes, "mediatype:"+key)
	}
	if len(mediaTypes) != 0 {
		params.Set("q", params.Get("q")+" AND ("+strings.Join(mediaTypes, " OR ")+")")
	}
	data, err := s.fetchProviderBytes(
		ctx, "https://archive.org/advancedsearch.php?"+params.Encode(), 2<<20, "archive.org",
	)
	if err != nil {
		return nil, false, err
	}
	var response struct {
		Response struct {
			NumFound int `json:"numFound"`
			Docs     []struct {
				Identifier string `json:"identifier"`
				Title      string `json:"title"`
				Size       int64  `json:"item_size"`
				Date       string `json:"date"`
				MediaType  string `json:"mediatype"`
			} `json:"docs"`
		} `json:"response"`
	}
	if err := json.Unmarshal(data, &response); err != nil || response.Response.Docs == nil {
		return nil, false, errors.New("invalid Internet Archive response")
	}
	results := make([]searchResult, 0, min(len(response.Response.Docs), searchPageSize))
	for _, doc := range response.Response.Docs[:min(len(response.Response.Docs), searchPageSize)] {
		if doc.Identifier == "" || len(doc.Identifier) > 500 {
			continue
		}
		id := url.PathEscape(doc.Identifier)
		title := doc.Title
		if title == "" {
			title = doc.Identifier
		}
		results = append(results, searchResult{
			Name: boundedSearchValue(title, 500), Provider: "Internet Archive", Size: max(doc.Size, 0),
			Published:  parseSearchDate(doc.Date),
			Categories: archiveSearchCategories(doc.MediaType),
			Torrent:    "https://archive.org/download/" + id + "/" + id + "_archive.torrent",
			URL:        "https://archive.org/details/" + id,
		})
	}
	return results, response.Response.NumFound > page*searchPageSize, nil
}
