package server

import (
	"context"
	"errors"
	"time"
)

const archLinuxReleasesAPI = "https://archlinux.org/api/v1/releng/releases/"

func (s *Server) searchArchLinux(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.searchCatalog(ctx, "arch", query, page, 24*time.Hour, s.loadArchLinux)
}

func (s *Server) loadArchLinux(ctx context.Context) ([]catalogEntry, error) {
	data, err := s.fetchProviderBytes(ctx, archLinuxReleasesAPI, maxSearchResponseBytes, "archlinux.org")
	if err != nil {
		return nil, err
	}
	var response struct {
		Releases []struct {
			Version       string `json:"version"`
			KernelVersion string `json:"kernel_version"`
			ReleaseDate   string `json:"release_date"`
			Available     bool   `json:"available"`
			Magnet        string `json:"magnet_uri"`
			Torrent       string `json:"torrent_url"`
		} `json:"releases"`
	}
	if err := decodeCatalogJSON(data, &response); err != nil {
		return nil, err
	}
	if response.Releases == nil {
		return nil, errors.New("invalid Arch Linux response")
	}
	entries := make([]catalogEntry, 0, len(response.Releases))
	for _, release := range response.Releases {
		if !release.Available {
			continue
		}
		name := "Arch Linux " + release.Version + " · kernel " + release.KernelVersion
		magnet := validMagnet(release.Magnet)
		torrent := validProviderURL(release.Torrent, "archlinux.org")
		if torrent == "" {
			if path := normalizedRelativePath(release.Torrent); path != "" {
				torrent = "https://archlinux.org" + path
			}
		}
		if magnet == "" && torrent == "" {
			continue
		}
		entries = append(entries, catalogEntry{
			result: searchResult{
				Name: name, Provider: "Arch Linux", Magnet: magnet, Torrent: torrent,
				Categories: []int{4000},
				URL:        "https://archlinux.org/download/",
				Published:  parseSearchDate(release.ReleaseDate),
			},
			text: catalogSearchText("arch linux", release.Version, release.KernelVersion),
		})
	}
	return entries, nil
}
