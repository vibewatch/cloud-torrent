package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	knabenCatalogCandidates = 400
	knabenCatalogPages      = 6
)

var torrentMovieYear = regexp.MustCompile(`(?i)^(.+?)[\s._-]+[\[(]?((?:19|20)\d{2})[\])]?(?:[\s._-]|$)`)

type knabenMovieCandidate struct {
	title     string
	year      int
	published string
	variants  int
	downloads []movieTorrent
}

type knabenMovieHit struct {
	Title     string  `json:"title"`
	Date      string  `json:"date"`
	Hash      *string `json:"hash"`
	Link      *string `json:"link"`
	MagnetURL *string `json:"magnetUrl"`
	Bytes     int64   `json:"bytes"`
	Seeders   int     `json:"seeders"`
	Peers     int     `json:"peers"`
}

func (s *Server) loadRecentKnabenMovies(ctx context.Context, now time.Time) ([]movieRelease, error) {
	candidates := make(map[string]knabenMovieCandidate)
	var requestErrors []error
	for _, year := range []int{now.UTC().Year()} {
		for page := 0; page < knabenCatalogPages; page++ {
			hits, err := s.fetchRecentKnabenMovies(ctx, year, page*100)
			if err != nil {
				requestErrors = append(requestErrors, err)
				break
			}
			for _, hit := range hits {
				title, releaseYear := parseTorrentMovieTitle(hit.Title)
				published := parseMovieTime(hit.Date)
				if title == "" || releaseYear != year || published.IsZero() ||
					published.Year() != year || published.After(now.Add(24*time.Hour)) {
					continue
				}
				magnet := validMagnet(optionalString(hit.MagnetURL))
				torrent := ""
				if magnet == "" {
					torrent = validHTTPSource(optionalString(hit.Link))
				}
				if magnet == "" && torrent == "" {
					magnet = magnetFromHash(optionalString(hit.Hash), hit.Title)
				}
				if magnet == "" && torrent == "" {
					continue
				}
				key := normalizeMovieTitle(title) + "\x00" + strconv.Itoa(releaseYear)
				candidate := candidates[key]
				if candidate.title == "" {
					candidate = knabenMovieCandidate{title: title, year: releaseYear}
				}
				candidate.variants++
				formatted := published.Format(time.RFC3339)
				candidate.downloads = append(candidate.downloads, movieTorrent{
					Name: boundedSearchValue(hit.Title, 200), Magnet: magnet, Torrent: torrent,
					Provider: "Knaben", Size: max(hit.Bytes, 0), Seeders: max(hit.Seeders, 0),
					Leechers: max(hit.Peers, 0), Published: formatted,
				})
				if formatted > candidate.published {
					candidate.published = formatted
				}
				candidates[key] = candidate
			}
			if len(hits) < 100 {
				break
			}
		}
	}
	if len(candidates) == 0 && len(requestErrors) != 0 {
		return nil, errors.Join(requestErrors...)
	}
	ordered := make([]knabenMovieCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		ordered = append(ordered, candidate)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].published > ordered[j].published
	})
	if len(ordered) > knabenCatalogCandidates {
		ordered = ordered[:knabenCatalogCandidates]
	}
	return s.matchKnabenMovies(ctx, ordered), nil
}

func (s *Server) fetchRecentKnabenMovies(ctx context.Context, year, offset int) ([]knabenMovieHit, error) {
	body, err := json.Marshal(struct {
		SearchType     string `json:"search_type"`
		SearchField    string `json:"search_field"`
		Query          string `json:"query"`
		OrderBy        string `json:"order_by"`
		OrderDirection string `json:"order_direction"`
		From           int    `json:"from"`
		Size           int    `json:"size"`
		HideUnsafe     bool   `json:"hide_unsafe"`
		HideXXX        bool   `json:"hide_xxx"`
		Categories     []int  `json:"categories"`
	}{
		SearchType: "100%", SearchField: "title", Query: strconv.Itoa(year),
		OrderBy: "date", OrderDirection: "desc", From: offset, Size: 100, HideUnsafe: true, HideXXX: true,
		Categories: []int{3000000, 3001000, 3002000, 3003000, 3004000, 3005000, 3006000, 3007000, 3008000},
	})
	if err != nil {
		return nil, err
	}
	if err := s.acquireProviderSlot(ctx); err != nil {
		return nil, err
	}
	defer s.releaseProviderSlot()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, knabenAPI, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", providerUserAgent)
	response, err := providerHTTPClient(s.remote, "api.knaben.org").Do(request)
	if err != nil {
		return nil, errors.New("Knaben movie catalog request failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("Knaben movie catalog request was rejected")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxSearchResponseBytes+1))
	if err != nil || len(data) > maxSearchResponseBytes {
		return nil, errors.New("invalid Knaben movie catalog response size")
	}
	var payload struct {
		Hits []knabenMovieHit `json:"hits"`
	}
	if json.Unmarshal(data, &payload) != nil || payload.Hits == nil {
		return nil, errors.New("invalid Knaben movie catalog response")
	}
	return payload.Hits, nil
}

func (s *Server) matchKnabenMovies(ctx context.Context, candidates []knabenMovieCandidate) []movieRelease {
	type result struct {
		release movieRelease
		ok      bool
	}
	results := make(chan result, len(candidates))
	for _, candidate := range candidates {
		go func(candidate knabenMovieCandidate) {
			item := result{}
			address := "https://v3-cinemeta.strem.io/catalog/movie/top/search=" +
				url.PathEscape(candidate.title) + ".json"
			data, err := s.fetchProviderBytes(ctx, address, maxSearchResponseBytes, "v3-cinemeta.strem.io")
			if err != nil {
				results <- item
				return
			}
			var response struct {
				Metas []struct {
					ID          string `json:"id"`
					Name        string `json:"name"`
					ReleaseInfo string `json:"releaseInfo"`
				} `json:"metas"`
			}
			if json.Unmarshal(data, &response) != nil {
				results <- item
				return
			}
			normalized := normalizeMovieTitle(candidate.title)
			for _, meta := range response.Metas {
				year, _ := strconv.Atoi(strings.TrimSpace(meta.ReleaseInfo))
				id := strings.ToLower(strings.TrimSpace(meta.ID))
				if year != candidate.year || normalizeMovieTitle(meta.Name) != normalized ||
					!strings.HasPrefix(id, "tt") {
					continue
				}
				item.ok = true
				item.release = movieRelease{
					ID: id, Kind: "movie", Name: boundedSearchValue(meta.Name, 300), Year: year,
					Published: candidate.published, SearchQuery: strings.TrimSpace(meta.Name + " " + strconv.Itoa(year)),
					Variants: candidate.variants, Sources: []string{"Knaben"},
					Torrents: rankedMovieTorrents(candidate.downloads, 8),
				}
				break
			}
			results <- item
		}(candidate)
	}
	releases := make([]movieRelease, 0, len(candidates))
	for range candidates {
		if item := <-results; item.ok {
			releases = append(releases, item.release)
		}
	}
	sort.SliceStable(releases, func(i, j int) bool {
		return releases[i].Published > releases[j].Published
	})
	return releases
}

func parseTorrentMovieTitle(value string) (string, int) {
	match := torrentMovieYear.FindStringSubmatch(strings.TrimSpace(value))
	if len(match) != 3 {
		return "", 0
	}
	title := strings.NewReplacer(".", " ", "_", " ").Replace(match[1])
	title = strings.Join(strings.Fields(strings.Trim(title, " -([")), " ")
	year, _ := strconv.Atoi(match[2])
	if len([]rune(title)) < 2 {
		return "", 0
	}
	return title, year
}

func normalizeMovieTitle(value string) string {
	var normalized strings.Builder
	for _, character := range strings.ToLower(value) {
		if unicode.IsLetter(character) || unicode.IsDigit(character) {
			normalized.WriteRune(character)
		}
	}
	return normalized.String()
}
