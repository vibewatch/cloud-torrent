package server

import (
	"bytes"
	"context"
	"errors"
	"time"
)

const fossTorrentsCatalog = "https://fosstorrents.com/feed/torrents.xml"

func (s *Server) searchFOSSTorrents(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.searchCatalog(ctx, "foss", query, page, time.Hour, s.loadFOSSTorrents)
}

func (s *Server) loadFOSSTorrents(ctx context.Context) ([]catalogEntry, error) {
	data, err := s.fetchProviderBytes(ctx, fossTorrentsCatalog, maxSearchResponseBytes, "fosstorrents.com")
	if err != nil {
		return nil, err
	}
	items, err := parseCatalogXML(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("invalid FOSS Torrents response")
	}
	entries := make([]catalogEntry, 0, len(items))
	for _, item := range items {
		name := boundedSearchValue(item.title, 500)
		torrent := validProviderURL(item.link, "fosstorrents.com")
		if name == "" || torrent == "" {
			continue
		}
		entries = append(entries, catalogEntry{
			result: searchResult{
				Name: name, Provider: "FOSS Torrents", Torrent: torrent,
				Categories: []int{4000},
				Published:  parseSearchDate(item.published),
			},
			text: catalogSearchText(name, item.description),
		})
	}
	return entries, nil
}
