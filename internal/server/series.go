package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	seriesAPIBase    = "https://eztvx.to/api/get-torrents"
	seriesFeedPages  = 3
	seriesFeedLimit  = 32
	seriesCandidates = 36
)

var seriesEpisodePattern = regexp.MustCompile(`(?i)\sS\d{1,2}E\d{1,3}\b`)

type eztvTorrent struct {
	Hash         string        `json:"hash"`
	Magnet       string        `json:"magnet_url"`
	Title        string        `json:"title"`
	IMDB         string        `json:"imdb_id"`
	Season       string        `json:"season"`
	Episode      string        `json:"episode"`
	Seeds        int           `json:"seeds"`
	Peers        int           `json:"peers"`
	ReleasedUnix flexibleInt64 `json:"date_released_unix"`
	SizeBytes    flexibleInt64 `json:"size_bytes"`
}

func (s *Server) serveSeries(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	series, updated, err := s.recentSeries(r.Context())
	if err != nil {
		http.Error(w, "TV series feed is unavailable", http.StatusBadGateway)
		return
	}
	writeJSON(w, struct {
		Series    []movieRelease `json:"series"`
		UpdatedAt string         `json:"updatedAt"`
	}{series, updated.Format(time.RFC3339)})
}

func (s *Server) recentSeries(ctx context.Context) ([]movieRelease, time.Time, error) {
	s.moviesMu.Lock()
	if len(s.series) != 0 {
		series, updated := append([]movieRelease(nil), s.series...), s.seriesUpdated
		s.moviesMu.Unlock()
		return series, updated, nil
	}
	s.moviesMu.Unlock()

	loadCtx, cancel := context.WithTimeout(ctx, searchProviderTimeout)
	defer cancel()
	series, err := s.loadRecentSeries(loadCtx, time.Now())
	if err != nil {
		return nil, time.Time{}, err
	}
	updated := time.Now()
	s.moviesMu.Lock()
	s.series = append([]movieRelease(nil), series...)
	s.seriesUpdated = updated
	s.moviesMu.Unlock()
	if err := s.saveReleaseCatalog(); err != nil {
		return nil, time.Time{}, err
	}
	return series, updated, nil
}

func (s *Server) loadRecentSeries(ctx context.Context, now time.Time) ([]movieRelease, error) {
	releases := make(map[string]*movieRelease)
	order := make([]string, 0, seriesCandidates)
	cutoff := now.AddDate(0, 0, -45)
	for page := 1; page <= seriesFeedPages && len(order) < seriesCandidates; page++ {
		params := url.Values{"limit": {"100"}, "page": {strconv.Itoa(page)}}
		data, err := s.fetchProviderBytes(ctx, seriesAPIBase+"?"+params.Encode(), maxSearchResponseBytes, "eztvx.to")
		if err != nil {
			if page == 1 {
				return nil, err
			}
			break
		}
		var response struct {
			Torrents []eztvTorrent `json:"torrents"`
		}
		if json.Unmarshal(data, &response) != nil || response.Torrents == nil {
			if page == 1 {
				return nil, errors.New("invalid EZTV series feed")
			}
			break
		}
		if len(response.Torrents) == 0 {
			break
		}
		for _, torrent := range response.Torrents {
			imdb := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(torrent.IMDB)), "tt")
			if strings.ContainsAny(imdb, "+-") {
				continue
			}
			if value, err := strconv.ParseUint(imdb, 10, 64); err != nil || value == 0 {
				continue
			}
			imdb = strings.TrimLeft(imdb, "0")
			if len(imdb) < 7 {
				imdb = strings.Repeat("0", 7-len(imdb)) + imdb
			}
			id := "tt" + imdb
			season, seasonErr := strconv.Atoi(torrent.Season)
			episode, episodeErr := strconv.Atoi(torrent.Episode)
			published := time.Unix(int64(torrent.ReleasedUnix), 0).UTC()
			if seasonErr != nil || episodeErr != nil || season < 0 || episode < 0 ||
				published.Before(cutoff) || published.After(now.Add(24*time.Hour)) {
				continue
			}
			magnet := validMagnet(torrent.Magnet)
			if magnet == "" {
				magnet = magnetFromHash(torrent.Hash, torrent.Title)
			}
			if magnet == "" {
				continue
			}
			key := id + ":" + strconv.Itoa(season) + ":" + strconv.Itoa(episode)
			release := releases[key]
			if release == nil {
				release = &movieRelease{
					ID: id, Kind: "series", Name: boundedSearchValue(seriesTitle(torrent.Title), 300),
					Season: season, Episode: episode, Published: published.Format(time.RFC3339),
					Sources: []string{"EZTV"}, Torrents: make([]movieTorrent, 0, 3),
				}
				releases[key] = release
				order = append(order, key)
				if len(order) == seriesCandidates {
					break
				}
			}
			release.Torrents = append(release.Torrents, movieTorrent{
				Name: boundedSearchValue(seriesQuality(torrent.Title), 120), Magnet: magnet, Provider: "EZTV",
				Size: max(int64(torrent.SizeBytes), 0), Seeders: max(torrent.Seeds, 0),
				Leechers: max(torrent.Peers, 0), Published: published.Format(time.RFC3339),
			})
		}
	}
	items := make([]movieRelease, 0, len(order))
	for _, key := range order {
		items = append(items, *releases[key])
	}
	s.enrichReleaseMetadata(ctx, items, "series")
	filtered := items[:0]
	for _, item := range items {
		if !item.Metadata {
			continue
		}
		sort.SliceStable(item.Torrents, func(i, j int) bool {
			return item.Torrents[i].Seeders > item.Torrents[j].Seeders
		})
		item.SearchQuery = strings.TrimSpace(item.Name + " " +
			"S" + fmtEpisodeNumber(item.Season) + "E" + fmtEpisodeNumber(item.Episode))
		item.Variants = len(item.Torrents)
		item.Torrents = rankedMovieTorrents(item.Torrents, 8)
		setEpisodeID(&item)
		filtered = append(filtered, item)
		if len(filtered) == seriesFeedLimit {
			break
		}
	}
	return filtered, nil
}

func setEpisodeID(item *movieRelease) {
	imdb, _, _ := strings.Cut(item.ID, ":")
	item.ID = imdb + ":" + strconv.Itoa(item.Season) + ":" + strconv.Itoa(item.Episode)
	if item.Poster != "" {
		item.Poster = "/api/movies/poster?id=" + url.QueryEscape(item.ID) + "&kind=series"
	}
}

func fmtEpisodeNumber(value int) string {
	return fmt.Sprintf("%02d", value)
}

func seriesTitle(title string) string {
	if location := seriesEpisodePattern.FindStringIndex(title); location != nil {
		return strings.TrimSpace(title[:location[0]])
	}
	return title
}

func seriesQuality(title string) string {
	upper := strings.ToUpper(title)
	for _, quality := range []string{"2160P", "1080P", "720P", "480P"} {
		if strings.Contains(upper, quality) {
			return strings.ToLower(quality)
		}
	}
	return "Episode torrent"
}
