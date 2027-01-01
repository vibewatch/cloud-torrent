package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	movieFeedPages = 40
	maxMoviePoster = 2 << 20
)

type movieRelease struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"`
	Name         string   `json:"name"`
	OriginalName string   `json:"originalName,omitempty"`
	Year         int      `json:"year"`
	Region       string   `json:"region,omitempty"`
	Rating       float64  `json:"rating,omitempty"`
	Runtime      int      `json:"runtime,omitempty"`
	Genres       []string `json:"genres,omitempty"`
	Summary      string   `json:"summary,omitempty"`
	Poster       string   `json:"poster,omitempty"`
	posterURL    string
	Director     []string       `json:"director,omitempty"`
	Stars        []string       `json:"stars,omitempty"`
	Metadata     bool           `json:"metadata"`
	Released     string         `json:"released,omitempty"`
	Published    string         `json:"published"`
	Season       int            `json:"season,omitempty"`
	Episode      int            `json:"episode,omitempty"`
	EpisodeName  string         `json:"episodeName,omitempty"`
	SearchQuery  string         `json:"searchQuery"`
	Variants     int            `json:"variants,omitempty"`
	Sources      []string       `json:"sources,omitempty"`
	SourceURL    string         `json:"sourceUrl,omitempty"`
	Torrents     []movieTorrent `json:"-"`
}

type movieTorrent struct {
	Name      string `json:"name"`
	Magnet    string `json:"magnet,omitempty"`
	ED2K      string `json:"ed2k,omitempty"`
	Torrent   string `json:"torrent,omitempty"`
	Provider  string `json:"provider,omitempty"`
	Quality   string `json:"quality,omitempty"`
	Type      string `json:"type,omitempty"`
	Codec     string `json:"codec,omitempty"`
	HDR       string `json:"hdr,omitempty"`
	Audio     string `json:"audio,omitempty"`
	Subtitles string `json:"subtitles,omitempty"`
	Cam       bool   `json:"cam,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Seeders   int    `json:"seeders,omitempty"`
	Leechers  int    `json:"leechers,omitempty"`
	Published string `json:"published,omitempty"`
}

func (s *Server) serveCatalogDownloads(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	ids := r.URL.Query()["id"]
	kinds := r.URL.Query()["kind"]
	if len(ids) != 1 || ids[0] == "" || len(kinds) != 1 ||
		(kinds[0] != "movie" && kinds[0] != "series") {
		http.Error(w, "id and kind must appear once", http.StatusBadRequest)
		return
	}
	s.moviesMu.Lock()
	releases := s.movies
	if kinds[0] == "series" {
		releases = s.series
	}
	for _, release := range releases {
		if release.ID == ids[0] {
			snapshot := release
			snapshot.Torrents = append([]movieTorrent(nil), release.Torrents...)
			s.moviesMu.Unlock()
			options := s.resolveLiveCatalogDownloads(r.Context(), snapshot)
			writeJSON(w, struct {
				Downloads   []movieTorrent `json:"downloads"`
				SearchQuery string         `json:"searchQuery"`
			}{options, snapshot.SearchQuery})
			return
		}
	}
	s.moviesMu.Unlock()
	http.NotFound(w, r)
}

type ytsFeedMovie struct {
	IMDB        string   `json:"imdb_code"`
	Title       string   `json:"title"`
	Year        int      `json:"year"`
	Rating      float64  `json:"rating"`
	Runtime     int      `json:"runtime"`
	Genres      []string `json:"genres"`
	Summary     string   `json:"summary"`
	URL         string   `json:"url"`
	MediumCover string   `json:"medium_cover_image"`
	Torrents    []struct {
		Hash         string        `json:"hash"`
		Quality      string        `json:"quality"`
		Type         string        `json:"type"`
		VideoCodec   string        `json:"video_codec"`
		SizeBytes    flexibleInt64 `json:"size_bytes"`
		Seeds        int           `json:"seeds"`
		Peers        int           `json:"peers"`
		DateUploaded string        `json:"date_uploaded"`
	} `json:"torrents"`
}

func (s *Server) serveMovies(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	movies, updated, err := s.recentMovies(r.Context())
	if err != nil {
		http.Error(w, "New movie feed is unavailable", http.StatusBadGateway)
		return
	}
	writeJSON(w, struct {
		Movies    []movieRelease `json:"movies"`
		UpdatedAt string         `json:"updatedAt"`
	}{movies, updated.Format(time.RFC3339)})
}

func (s *Server) serveMoviePoster(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	ids := r.URL.Query()["id"]
	if len(ids) != 1 || ids[0] == "" {
		http.Error(w, "id must appear once", http.StatusBadRequest)
		return
	}
	kind := "movie"
	if r.URL.Query().Get("kind") == "series" {
		kind = "series"
	}
	s.moviesMu.Lock()
	source := ""
	found := false
	releases := s.movies
	if kind == "series" {
		releases = s.series
	}
	for _, movie := range releases {
		if movie.ID == ids[0] {
			found = true
			source = movie.posterURL
			break
		}
	}
	s.moviesMu.Unlock()
	if source == "" && s.mediaLibrary != nil {
		source = s.mediaLibrary.posterURL(ids[0], kind)
		if !found && s.mediaLibrary.hasCatalogID(ids[0], kind) {
			found = true
		}
	}
	if source == "" {
		source = s.candidatePosterURL(ids[0], kind)
	}
	imdb, _, _ := strings.Cut(ids[0], ":")
	if source == "" && (!found || !metadataIMDbID.MatchString(imdb)) {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), searchProviderTimeout)
	defer cancel()
	data, headers, err := s.fetchMoviePoster(ctx, ids[0], kind, source)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		log.Printf("Movie poster %q (%s): %v", ids[0], kind, err)
		http.Error(w, "Movie poster is unavailable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", headers.Get("Content-Type"))
	if source := headers.Get("X-Poster-Source"); source != "" {
		w.Header().Set("X-Poster-Source", source)
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	if value := headers.Get("ETag"); value != "" {
		w.Header().Set("ETag", value)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}

func (s *Server) recentMovies(ctx context.Context) ([]movieRelease, time.Time, error) {
	s.moviesMu.Lock()
	if len(s.movies) != 0 || !s.moviesUpdated.IsZero() {
		movies, updated := currentYearMovies(s.movies, time.Now()), s.moviesUpdated
		s.moviesMu.Unlock()
		return movies, updated, nil
	}
	s.moviesMu.Unlock()

	if !s.catalogRefreshMu.TryLock() {
		return nil, time.Time{}, errors.New("movie catalog is being collected; retry shortly")
	}
	defer s.catalogRefreshMu.Unlock()
	loadCtx, cancel := context.WithTimeout(ctx, searchProviderTimeout)
	defer cancel()
	movies, err := s.loadRecentMovies(loadCtx, time.Now())
	if err != nil {
		return nil, time.Time{}, err
	}
	updated := time.Now()
	zhNames := s.snapshotChineseNames()
	s.moviesMu.Lock()
	var movieMerges []crossProviderMerge
	s.movies, movieMerges = dedupeCrossProviderMovies(mergeYearMovies(s.movies, movies, updated), zhNames)
	movies = append([]movieRelease(nil), s.movies...)
	s.moviesUpdated = updated
	s.moviesMu.Unlock()
	if len(movieMerges) > 0 {
		s.seedChineseMetadataFromMerges(movieMerges)
	}
	if err := s.saveReleaseCatalog(); err != nil {
		return nil, time.Time{}, err
	}
	return movies, updated, nil
}

// Keep the current and previous calendar years so January does not empty the catalog.
func movieReleaseCutoff(now time.Time) time.Time {
	return time.Date(now.UTC().Year()-1, 1, 1, 0, 0, 0, 0, time.UTC)
}

func (s *Server) loadRecentMovies(ctx context.Context, now time.Time) ([]movieRelease, error) {
	candidates := make([]movieRelease, 0, 200)
	seen := make(map[string]struct{})
	var ytsErr error
	uploadCutoff := movieReleaseCutoff(now)
	maxPages := movieFeedPages
	if s.multiSourceCatalog {
		maxPages = 8
	}
	for page := 1; page <= maxPages; page++ {
		params := url.Values{
			"limit":    {"50"},
			"page":     {strconv.Itoa(page)},
			"sort_by":  {"year"},
			"order_by": {"desc"},
		}
		data, err := s.fetchProviderBytes(ctx, ytsAPIBase+"?"+params.Encode(), maxSearchResponseBytes, "movies-api.accel.li")
		if err != nil {
			if page == 1 {
				ytsErr = err
			}
			break
		}
		var response struct {
			Status string `json:"status"`
			Data   struct {
				Movies []ytsFeedMovie `json:"movies"`
			} `json:"data"`
		}
		if json.Unmarshal(data, &response) != nil || response.Status != "ok" {
			if page == 1 {
				ytsErr = errors.New("invalid YTS movie feed")
			}
			break
		}
		if len(response.Data.Movies) == 0 {
			break
		}
		for _, movie := range response.Data.Movies {
			if movie.Year < uploadCutoff.Year() || movie.Year > now.UTC().Year() {
				continue
			}
			id := strings.ToLower(strings.TrimSpace(movie.IMDB))
			if id == "" {
				id = strings.ToLower(strings.TrimSpace(movie.Title)) + "\x00" + strconv.Itoa(movie.Year)
			}
			if _, exists := seen[id]; exists {
				continue
			}
			poster := validProviderURL(movie.MediumCover, ytsPosterHosts...)
			release := movieRelease{
				ID: id, Kind: "movie", Name: boundedSearchValue(movie.Title, 300), Year: movie.Year,
				Rating: movie.Rating, Runtime: max(movie.Runtime, 0),
				Genres: boundedMovieValues(movie.Genres, 8), Summary: boundedSearchValue(movie.Summary, 2000),
				posterURL: poster,
				SourceURL: validProviderURL(movie.URL, ytsWebHosts...),
				Sources:   []string{"YTS"},
				Torrents:  make([]movieTorrent, 0, len(movie.Torrents)),
			}
			if poster != "" {
				release.Poster = "/api/movies/poster?id=" + url.QueryEscape(id) + "&kind=movie"
			}
			var newest time.Time
			for _, torrent := range movie.Torrents {
				published := parseMovieTime(torrent.DateUploaded)
				if published.IsZero() || published.Before(uploadCutoff) || published.After(now.Add(24*time.Hour)) {
					continue
				}
				magnet := magnetFromHash(torrent.Hash, movie.Title)
				if magnet == "" {
					continue
				}
				if published.After(newest) {
					newest = published
				}
				release.Torrents = append(release.Torrents, enrichMovieTorrent(movieTorrent{
					Name:   movieTorrentName(torrent.Quality, torrent.Type, torrent.VideoCodec),
					Magnet: magnet, Provider: "YTS", Quality: boundedSearchValue(torrent.Quality, 30),
					Type: boundedSearchValue(torrent.Type, 30), Codec: boundedSearchValue(torrent.VideoCodec, 30),
					Size: max(int64(torrent.SizeBytes), 0), Seeders: max(torrent.Seeds, 0),
					Leechers: max(torrent.Peers, 0), Published: published.Format(time.RFC3339),
				}))
			}
			if release.Name == "" || len(release.Torrents) == 0 {
				continue
			}
			release.Published = newest.Format(time.RFC3339)
			release.SearchQuery = strings.TrimSpace(release.Name + " " + strconv.Itoa(release.Year))
			release.Variants = len(release.Torrents)
			seen[id] = struct{}{}
			candidates = append(candidates, release)
		}
		if response.Data.Movies[len(response.Data.Movies)-1].Year < uploadCutoff.Year() {
			break
		}
	}

	mergeDiscoveredMovies := func(discovered []movieRelease, sourceLabel string) {
		for _, movie := range discovered {
			if _, exists := seen[movie.ID]; exists {
				for candidateIndex := range candidates {
					if candidates[candidateIndex].ID != movie.ID {
						continue
					}
					candidates[candidateIndex].Sources = addMovieSource(candidates[candidateIndex].Sources, sourceLabel)
					candidates[candidateIndex].Variants += movie.Variants
					candidates[candidateIndex].Torrents = rankedMovieTorrents(
						append(candidates[candidateIndex].Torrents, movie.Torrents...), 8,
					)
					if movie.Published > candidates[candidateIndex].Published {
						candidates[candidateIndex].Published = movie.Published
					}
					break
				}
				continue
			}
			seen[movie.ID] = struct{}{}
			candidates = append(candidates, movie)
		}
	}

	knaben, knabenErr := s.loadRecentKnabenMovies(ctx, now)
	mergeDiscoveredMovies(knaben, "Knaben")

	rarbg, rarbgErr := s.loadRecentTheRARBGMovies(ctx, now)
	mergeDiscoveredMovies(rarbg, "TheRARBG")

	asianMovies := s.loadAsianCatalogMovies(ctx, now)

	if len(candidates) == 0 && len(asianMovies) == 0 && ytsErr != nil && knabenErr != nil && (!s.multiSourceCatalog || rarbgErr != nil) {
		return nil, errors.Join(ytsErr, knabenErr, rarbgErr)
	}
	s.enrichReleaseMetadata(ctx, candidates, "movie")
	if len(asianMovies) > 0 {
		candidates = mergeAsianMoviesIntoCatalog(candidates, asianMovies)
	}
	metadataAvailable := false
	movies := candidates[:0]
	for _, movie := range candidates {
		metadataAvailable = metadataAvailable || movie.Metadata
		if !movie.Metadata || !isCurrentYearMovie(movie, now) {
			continue
		}
		ensureDefaultCatalogRegion(&movie)
		movie.Torrents = rankedMovieTorrents(movie.Torrents, 8)
		movies = append(movies, movie)
	}
	if len(candidates) > 0 && !metadataAvailable {
		return nil, errors.New("movie metadata verification is unavailable")
	}
	sort.SliceStable(movies, func(i, j int) bool {
		return movies[i].Published > movies[j].Published
	})
	return movies, nil
}

func isCurrentYearMovie(movie movieRelease, now time.Time) bool {
	released := parseMovieTime(movie.Released)
	return movie.Year >= movieReleaseCutoff(now).Year() && movie.Year <= now.UTC().Year() &&
		(released.IsZero() || released.Year() == movie.Year && !released.After(now.Add(24*time.Hour)))
}

func currentYearMovies(releases []movieRelease, now time.Time) []movieRelease {
	movies := make([]movieRelease, 0, len(releases))
	for _, movie := range releases {
		if isCurrentYearMovie(movie, now) {
			movies = append(movies, movie)
		}
	}
	return movies
}

func mergeYearMovies(previous, incoming []movieRelease, now time.Time) []movieRelease {
	byID := make(map[string]movieRelease)
	for _, movie := range currentYearMovies(previous, now) {
		byID[movie.ID] = movie
	}
	for _, movie := range incoming {
		if !isCurrentYearMovie(movie, now) {
			delete(byID, movie.ID)
			continue
		}
		if old, ok := byID[movie.ID]; ok {
			movie.Torrents = rankedMovieTorrents(append(append([]movieTorrent(nil), movie.Torrents...), old.Torrents...), 8)
			movie.Sources = append([]string(nil), movie.Sources...)
			for _, source := range old.Sources {
				movie.Sources = addMovieSource(movie.Sources, source)
			}
			movie.Variants = max(movie.Variants, old.Variants)
			if movie.Region == "" {
				movie.Region = old.Region
			}
			if movie.OriginalName == "" {
				movie.OriginalName = old.OriginalName
			}
			if old.Published > movie.Published {
				movie.Published = old.Published
			}
		}
		ensureDefaultCatalogRegion(&movie)
		byID[movie.ID] = movie
	}
	movies := make([]movieRelease, 0, len(byID))
	for _, movie := range byID {
		movies = append(movies, movie)
	}
	sort.Slice(movies, func(i, j int) bool {
		if movies[i].Published != movies[j].Published {
			return movies[i].Published > movies[j].Published
		}
		return movies[i].ID < movies[j].ID
	})
	return movies
}

func (s *Server) enrichReleaseMetadata(ctx context.Context, movies []movieRelease, kind string) {
	type result struct {
		index int
		ok    bool
		meta  struct {
			Cast        []string        `json:"cast"`
			Director    []string        `json:"director"`
			Description string          `json:"description"`
			Released    string          `json:"released"`
			Name        string          `json:"name"`
			Poster      string          `json:"poster"`
			Writer      []string        `json:"writer"`
			Genres      []string        `json:"genres"`
			IMDBRating  json.RawMessage `json:"imdbRating"`
			Runtime     string          `json:"runtime"`
			Year        string          `json:"year"`
			Videos      []struct {
				Name    string `json:"name"`
				Season  int    `json:"season"`
				Episode int    `json:"episode"`
				Number  int    `json:"number"`
			} `json:"videos"`
		}
	}
	results := make(chan result, len(movies))
	pending := 0
	for index := range movies {
		if !strings.HasPrefix(movies[index].ID, "tt") {
			continue
		}
		pending++
		go func(index int) {
			item := result{index: index}
			address := "https://v3-cinemeta.strem.io/meta/" + kind + "/" + url.PathEscape(movies[index].ID) + ".json"
			data, err := s.fetchProviderBytes(ctx, address, maxSearchResponseBytes, cinemetaAllowedHosts...)
			if err == nil {
				var response struct {
					Meta json.RawMessage `json:"meta"`
				}
				if json.Unmarshal(data, &response) == nil {
					item.ok = len(response.Meta) != 0 && response.Meta[0] == '{' && json.Unmarshal(response.Meta, &item.meta) == nil
				}
			}
			results <- item
		}(index)
	}
	var fallbackIndices []int
	for range pending {
		item := <-results
		movie := &movies[item.index]
		movie.Metadata = item.ok
		movie.Director = boundedMovieValues(item.meta.Director, 4)
		movie.Stars = boundedMovieValues(item.meta.Cast, 5)
		if summary := boundedSearchValue(item.meta.Description, 2000); summary != "" {
			movie.Summary = summary
		}
		if released := parseMovieTime(item.meta.Released); !released.IsZero() {
			movie.Released = released.Format(time.RFC3339)
		}
		if item.ok {
			if genres := boundedMovieValues(item.meta.Genres, 8); len(genres) != 0 {
				movie.Genres = genres
			}
			if poster := validProviderURL(item.meta.Poster, "metahub.space"); poster != "" {
				movie.posterURL = poster
				movie.Poster = "/api/movies/poster?id=" + url.QueryEscape(movie.ID) + "&kind=" + kind
			} else {
				ensureIMDbPosterPath(movie, kind)
			}
			if rating := parseMovieRating(item.meta.IMDBRating); rating > 0 {
				movie.Rating = rating
			}
			if runtime := strings.Fields(item.meta.Runtime); len(runtime) != 0 {
				movie.Runtime, _ = strconv.Atoi(runtime[0])
			}
			if len(item.meta.Year) >= 4 {
				movie.Year, _ = strconv.Atoi(item.meta.Year[:4])
			}
		}
		if kind == "series" && item.ok {
			if name := boundedSearchValue(item.meta.Name, 300); name != "" {
				movie.Name = name
			}
			movie.Director = boundedMovieValues(item.meta.Writer, 4)
			for _, video := range item.meta.Videos {
				episode := video.Episode
				if episode == 0 {
					episode = video.Number
				}
				if video.Season == movie.Season && episode == movie.Episode {
					movie.EpisodeName = boundedSearchValue(video.Name, 200)
					break
				}
			}
		}
		if !movie.Metadata {
			fallbackIndices = append(fallbackIndices, item.index)
		}
	}
	if len(fallbackIndices) > 0 && s.publicMetadataFallback {
		var wg sync.WaitGroup
		for _, idx := range fallbackIndices {
			wg.Go(func() {
				if s.fallbackVerifyReleaseMetadata(ctx, &movies[idx], kind) {
					ensureIMDbPosterPath(&movies[idx], kind)
				}
			})
		}
		wg.Wait()
	}
}

func addMovieSource(sources []string, source string) []string {
	for _, existing := range sources {
		if existing == source {
			return sources
		}
	}
	return append(sources, source)
}

func rankedMovieTorrents(torrents []movieTorrent, limit int) []movieTorrent {
	return deduplicateAndRankMovieTorrents(torrents, limit)
}

func parseMovieRating(data json.RawMessage) float64 {
	var number float64
	if json.Unmarshal(data, &number) == nil {
		return number
	}
	var text string
	if json.Unmarshal(data, &text) == nil {
		number, _ = strconv.ParseFloat(text, 64)
	}
	return number
}

func parseMovieTime(value string) time.Time {
	value = strings.TrimSpace(value)
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC()
		}
	}
	return time.Time{}
}

func boundedMovieValues(values []string, limit int) []string {
	result := make([]string, 0, min(len(values), limit))
	for _, value := range values {
		if value = boundedSearchValue(value, 100); value != "" {
			result = append(result, value)
			if len(result) == limit {
				break
			}
		}
	}
	return result
}

func movieTorrentName(parts ...string) string {
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			values = append(values, part)
		}
	}
	if len(values) == 0 {
		return "Torrent"
	}
	return strings.Join(values, " · ")
}
