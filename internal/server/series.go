package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	seriesAPIBase = "https://eztvx.to/api/get-torrents"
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
	if len(s.series) != 0 || !s.seriesUpdated.IsZero() {
		series, updated := mergeRecentSeries(s.series, nil, time.Now()), s.seriesUpdated
		s.moviesMu.Unlock()
		return series, updated, nil
	}
	s.moviesMu.Unlock()

	if !s.catalogRefreshMu.TryLock() {
		return nil, time.Time{}, errors.New("TV catalog is being collected; retry shortly")
	}
	defer s.catalogRefreshMu.Unlock()
	loadCtx, cancel := context.WithTimeout(ctx, searchProviderTimeout)
	defer cancel()
	series, err := s.loadRecentSeries(loadCtx, time.Now())
	if err != nil {
		return nil, time.Time{}, err
	}
	updated := time.Now()
	zhNames := s.snapshotChineseNames()
	s.moviesMu.Lock()
	var seriesMerges []crossProviderMerge
	s.series, seriesMerges = dedupeCrossProviderSeries(mergeRecentSeries(s.series, series, updated), zhNames)
	series = append([]movieRelease{}, s.series...)
	s.seriesUpdated = updated
	s.moviesMu.Unlock()
	if len(seriesMerges) > 0 {
		s.seedChineseMetadataFromMerges(seriesMerges)
	}
	if err := s.saveReleaseCatalog(); err != nil {
		return nil, time.Time{}, err
	}
	return series, updated, nil
}

func (s *Server) loadRecentSeries(ctx context.Context, now time.Time) ([]movieRelease, error) {
	s.moviesMu.Lock()
	resume, refreshed := s.seriesNextPage, s.seriesUpdated
	if len(s.series) == 0 {
		refreshed = time.Time{}
	}
	s.moviesMu.Unlock()
	items, next, err := s.scanRecentSeries(ctx, now, resume, refreshed)
	supplemental := s.loadSupplementalSeries(ctx, now)
	items = mergeRecentSeries(items, supplemental, now)
	if err != nil && len(items) == 0 {
		return nil, err
	}
	if err != nil {
		log.Printf("TV catalog backfill paused at page %d; retaining collected episodes: %v", next, err)
	}
	s.moviesMu.Lock()
	s.seriesNextPage = next
	s.moviesMu.Unlock()
	return items, nil
}

func (s *Server) seriesFeedMirrors() []string {
	if s.multiSourceCatalog {
		return eztvMirrors
	}
	return []string{"eztvx.to"}
}

const maxEZTVSeriesPages = 100

func normalizeSeriesNextPage(page int) int {
	if page <= 1 || page > maxEZTVSeriesPages {
		return 1
	}
	return page
}

func (s *Server) scanRecentSeries(ctx context.Context, now time.Time, resume int, refreshed time.Time) ([]movieRelease, int, error) {
	collected := []movieRelease{}
	cutoff := now.UTC().AddDate(0, -12, 0)
	seenPages := make(map[[sha256.Size]byte]struct{})
	resume = normalizeSeriesNextPage(resume)
	page := 1
	next := resume
	mirrors := s.seriesFeedMirrors()
	for {
		if err := ctx.Err(); err != nil {
			return collected, next, err
		}
		params := url.Values{"limit": {"100"}, "page": {strconv.Itoa(page)}}
		data, _, err := s.fetchProviderMirrorBytes(ctx, maxSearchResponseBytes, func(host string) string {
			return "https://" + host + "/api/get-torrents?" + params.Encode()
		}, s.providerMirrors("eztv", mirrors...)...)
		if err != nil {
			return collected, next, err
		}
		var response struct {
			Page     int           `json:"page"`
			Torrents []eztvTorrent `json:"torrents"`
		}
		if json.Unmarshal(data, &response) != nil || response.Torrents == nil {
			return collected, next, errors.New("invalid EZTV series feed")
		}
		if len(response.Torrents) == 0 {
			return collected, 1, nil
		}
		signature := sha256.Sum256(data)
		if _, repeated := seenPages[signature]; repeated {
			return collected, 1, nil
		}
		seenPages[signature] = struct{}{}
		allOlder, reachedRefresh := true, false
		for _, torrent := range response.Torrents {
			published := time.Unix(int64(torrent.ReleasedUnix), 0).UTC()
			if torrent.ReleasedUnix <= 0 || !published.Before(cutoff) {
				allOlder = false
			}
			if !refreshed.IsZero() && torrent.ReleasedUnix > 0 && !published.After(refreshed) {
				reachedRefresh = true
			}
		}
		items := s.seriesPage(ctx, response.Torrents, now)
		collected = append(collected, items...)
		if ctx.Err() != nil {
			return collected, next, ctx.Err()
		}
		if allOlder || page >= maxEZTVSeriesPages || (response.Page > 0 && response.Page < page) {
			return collected, 1, nil
		}
		// Refresh new releases first, then resume the historical scan. Revisit
		// the cursor page because inserts at the head shift page boundaries.
		if page >= 3 && reachedRefresh {
			if resume > page+1 {
				page = resume
			} else if resume <= 1 && !refreshed.IsZero() {
				return collected, 1, nil
			} else {
				page++
			}
		} else {
			page++
		}
		if page > maxEZTVSeriesPages {
			return collected, 1, nil
		}
		next = max(next, page)
	}
}

func (s *Server) seriesPage(ctx context.Context, torrents []eztvTorrent, now time.Time) []movieRelease {
	releases := make(map[string]*movieRelease)
	order := make([]string, 0, len(torrents))
	cutoff := now.UTC().AddDate(0, -12, 0)
	for _, torrent := range torrents {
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
		}
		release.Torrents = append(release.Torrents, enrichMovieTorrent(movieTorrent{
			Name: boundedSearchValue(seriesQuality(torrent.Title), 120), Magnet: magnet, Provider: "EZTV",
			Size: max(int64(torrent.SizeBytes), 0), Seeders: max(torrent.Seeds, 0),
			Leechers: max(torrent.Peers, 0), Published: published.Format(time.RFC3339),
		}, torrent.Title))
	}
	items := make([]movieRelease, 0, len(order))
	for _, key := range order {
		items = append(items, *releases[key])
	}
	for start := 0; start < len(items) && ctx.Err() == nil; start += 8 {
		s.enrichReleaseMetadata(ctx, items[start:min(start+8, len(items))], "series")
	}
	filtered := items[:0]
	for _, item := range items {
		if !item.Metadata {
			continue
		}
		sort.SliceStable(item.Torrents, func(i, j int) bool {
			return item.Torrents[i].Seeders > item.Torrents[j].Seeders
		})
		if item.Season == 0 && item.Episode == 0 {
			item.SearchQuery = strings.TrimSpace(item.Name)
		} else {
			item.SearchQuery = strings.TrimSpace(item.Name + " " +
				"S" + fmtEpisodeNumber(item.Season) + "E" + fmtEpisodeNumber(item.Episode))
		}
		item.Variants = len(item.Torrents)
		item.Torrents = rankedMovieTorrents(item.Torrents, 8)
		setEpisodeID(&item)
		filtered = append(filtered, item)
	}
	return filtered
}

func mergeRecentSeries(previous, incoming []movieRelease, now time.Time) []movieRelease {
	byID := make(map[string]movieRelease)
	cutoff := now.UTC().AddDate(0, -12, 0)
	for _, group := range [][]movieRelease{previous, incoming} {
		for _, item := range group {
			published := parseMovieTime(item.Published)
			if published.IsZero() || published.Before(cutoff) || published.After(now.Add(24*time.Hour)) {
				continue
			}
			if item.Season == 0 && item.Episode == 0 && strings.HasSuffix(item.SearchQuery, " S00E00") {
				item.SearchQuery = strings.TrimSpace(strings.TrimSuffix(item.SearchQuery, " S00E00"))
			}
			setEpisodeID(&item)
			if old, exists := byID[item.ID]; exists {
				item.Torrents = rankedMovieTorrents(append(append([]movieTorrent(nil), item.Torrents...), old.Torrents...), 8)
				item.Sources = append([]string(nil), item.Sources...)
				for _, source := range old.Sources {
					item.Sources = addMovieSource(item.Sources, source)
				}
				item.Variants = max(item.Variants, old.Variants, len(item.Torrents))
				if item.Region == "" {
					item.Region = old.Region
				}
				if item.OriginalName == "" {
					item.OriginalName = old.OriginalName
				}
				if old.Published > item.Published {
					item.Published = old.Published
				}
			}
			ensureDefaultCatalogRegion(&item)
			byID[item.ID] = item
		}
	}
	items := make([]movieRelease, 0, len(byID))
	for _, item := range byID {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Published != items[j].Published {
			return items[i].Published > items[j].Published
		}
		return items[i].ID < items[j].ID
	})
	return items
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
