package server

import (
	"bytes"
	"context"
	"errors"
	"time"
)

const academicTorrentsCatalog = "https://academictorrents.com/database.xml"

func (s *Server) searchAcademicTorrents(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.searchCatalog(ctx, "academic", query, page, 24*time.Hour, s.loadAcademicTorrents)
}

func (s *Server) loadAcademicTorrents(ctx context.Context) ([]catalogEntry, error) {
	data, err := s.fetchProviderBytes(ctx, academicTorrentsCatalog, maxSearchResponseBytes, "academictorrents.com")
	if err != nil {
		return nil, err
	}
	items, err := parseCatalogXML(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("invalid Academic Torrents response")
	}
	entries := make([]catalogEntry, 0, len(items))
	for _, item := range items {
		hash := canonicalInfoHash(item.infoHash)
		name := boundedSearchValue(item.title, 500)
		if hash == "" || name == "" {
			continue
		}
		entries = append(entries, catalogEntry{
			result: searchResult{
				Name: name, Provider: "Academic Torrents",
				Magnet:     magnetFromHash(hash, name),
				Torrent:    "https://academictorrents.com/download/" + hash + ".torrent",
				URL:        validProviderURL(item.link, "academictorrents.com"),
				Size:       parseCatalogSize(item.size),
				Categories: nativeResultCategories("academic", item.category),
			},
			text: catalogSearchText(name, item.category, item.description),
		})
	}
	return entries, nil
}
