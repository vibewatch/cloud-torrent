package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/jpillora/cloud-torrent/internal/ed2k"
)

const kadMockSearchHost = "kad-index.local"

func (s *Server) searchKAD(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.cachedProviderSearch(ctx, "kad", query, page, 5*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		all, err := s.fetchKADSearchResults(opCtx, query)
		if err != nil {
			return nil, false, err
		}
		paged, more := paginateSearchResults(all, page)
		return paged, more, nil
	})
}

func (s *Server) fetchKADSearchResults(ctx context.Context, query string) ([]searchResult, error) {
	var kadNode *ed2k.KadNode
	if s.engine != nil {
		kadNode = s.engine.KADNode()
	}
	if kadNode == nil || kadNode.Stats().Contacts == 0 {
		if s.usesMockHTTPTransport() {
			return s.fetchMockKADSearchResults(ctx, query)
		}
		return nil, errors.New("KAD network is bootstrapping (0 contacts)")
	}

	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	kCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	files, err := kadNode.SearchKeywords(kCtx, query)
	if err != nil {
		return nil, err
	}

	results := make([]searchResult, 0, len(files))
	for _, entry := range files {
		if entry.Name == "" || entry.Size <= 0 {
			continue
		}
		lnk := entry.Link()
		sources := max(entry.Sources, 0)
		complete := max(entry.CompleteSources, 0)
		if complete > sources && sources > 0 {
			complete = sources
		}
		incomplete := max(sources-complete, 0)
		results = append(results, searchResult{
			ed2kHash:        lnk.TransferID(),
			Name:            boundedSearchValue(lnk.Name, 500),
			ED2K:            lnk.String(),
			Provider:        "KAD Network",
			Protocol:        "kad",
			Protocols:       []string{"kad"},
			Size:            entry.Size,
			Seeders:         &sources,
			Leechers:        &incomplete,
			Sources:         &sources,
			CompleteSources: &complete,
			Categories:      ed2kFileTypeCategories(entry.FileType, lnk.Name),
		})
	}
	return results, nil
}

func (s *Server) fetchMockKADSearchResults(ctx context.Context, query string) ([]searchResult, error) {
	target := "https://" + kadMockSearchHost + "/search?q=" + url.QueryEscape(query)
	data, _, status, err := s.fetchProviderData(ctx, target, maxSearchResponseBytes, kadMockSearchHost)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, errors.New("KAD search unavailable")
	}
	if len(data) == 0 {
		return nil, nil
	}
	var payload struct {
		Files []struct {
			ED2K            string `json:"ed2k"`
			FileType        string `json:"fileType"`
			Sources         int    `json:"sources"`
			CompleteSources int    `json:"completeSources"`
		} `json:"files"`
	}
	if json.Unmarshal(data, &payload) == nil && len(payload.Files) > 0 {
		results := make([]searchResult, 0, len(payload.Files))
		for _, item := range payload.Files {
			link, pErr := parseED2KFileLink(item.ED2K)
			if pErr != nil {
				continue
			}
			sources := max(item.Sources, 0)
			complete := max(item.CompleteSources, 0)
			leechers := max(sources-complete, 0)
			results = append(results, searchResult{
				ed2kHash:        link.TransferID(),
				Name:            boundedSearchValue(link.Name, 500),
				ED2K:            link.String(),
				Provider:        "KAD Network",
				Protocol:        "kad",
				Protocols:       []string{"kad"},
				Size:            link.Size,
				Seeders:         &sources,
				Leechers:        &leechers,
				Sources:         &sources,
				CompleteSources: &complete,
				Categories:      ed2kFileTypeCategories(item.FileType, link.Name),
			})
		}
		return results, nil
	}
	return nil, nil
}
