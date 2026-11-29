package server

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

func canonicalCatalogIMDb(raw string) string {
	imdb := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "tt")
	if imdb == "" || strings.ContainsAny(imdb, "+- \t\r\n") {
		return ""
	}
	value, err := strconv.ParseUint(imdb, 10, 64)
	if err != nil || value == 0 {
		return ""
	}
	imdb = strings.TrimLeft(imdb, "0")
	if len(imdb) < 7 {
		imdb = strings.Repeat("0", 7-len(imdb)) + imdb
	}
	return "tt" + imdb
}

func stripHTMLSummary(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.Contains(raw, "<") {
		return boundedSearchValue(raw, 2000)
	}
	tokenizer := html.NewTokenizer(strings.NewReader(raw))
	var out strings.Builder
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return boundedSearchValue(strings.Join(strings.Fields(out.String()), " "), 2000)
		case html.TextToken:
			out.WriteString(string(tokenizer.Text()))
			out.WriteByte(' ')
		}
	}
}

func (s *Server) fallbackVerifyReleaseMetadata(ctx context.Context, movie *movieRelease, kind string) bool {
	if movie == nil || !s.publicMetadataFallback {
		return false
	}
	imdb, _, _ := strings.Cut(movie.ID, ":")
	imdb = canonicalCatalogIMDb(imdb)
	if imdb == "" {
		return false
	}

	subCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	if kind == "series" {
		if s.enrichFromTVmaze(subCtx, movie, imdb) {
			return true
		}
	}
	if key := s.tmdbAPIKey(); key != "" {
		if s.enrichFromTMDBByIMDb(subCtx, movie, imdb, kind, key) {
			return true
		}
	}
	if key := s.omdbAPIKey(); key != "" {
		if s.enrichFromOMDbByIMDb(subCtx, movie, imdb, key) {
			return true
		}
	}
	if kind == "movie" {
		if s.enrichMovieFromYTSByIMDb(subCtx, movie, imdb) {
			return true
		}
	}
	if entry, err := s.fetchChineseMetadata(subCtx, imdb); err == nil && entry.Metadata.available() {
		if movie.Name == "" && entry.Metadata.Name != "" {
			movie.Name = boundedSearchValue(entry.Metadata.Name, 300)
		}
		if entry.Metadata.Summary != "" {
			movie.Summary = boundedSearchValue(entry.Metadata.Summary, 2000)
		}
		if len(entry.Metadata.Director) > 0 {
			movie.Director = boundedMovieValues(entry.Metadata.Director, 4)
		}
		if len(entry.Metadata.Stars) > 0 {
			movie.Stars = boundedMovieValues(entry.Metadata.Stars, 5)
		}
		if movie.Name != "" {
			movie.Metadata = true
			return true
		}
	}
	return false
}

func (s *Server) enrichFromTVmaze(ctx context.Context, movie *movieRelease, imdb string) bool {
	address := "https://api.tvmaze.com/lookup/shows?imdb=" + url.QueryEscape(imdb)
	data, err := s.fetchProviderBytes(ctx, address, maxSearchResponseBytes, "api.tvmaze.com")
	if err != nil {
		return false
	}
	var show struct {
		ID             int      `json:"id"`
		Name           string   `json:"name"`
		Genres         []string `json:"genres"`
		Premiered      string   `json:"premiered"`
		Runtime        int      `json:"runtime"`
		AverageRuntime int      `json:"averageRuntime"`
		Summary        string   `json:"summary"`
		Rating         struct {
			Average float64 `json:"average"`
		} `json:"rating"`
		Externals struct {
			IMDb string `json:"imdb"`
		} `json:"externals"`
		Image struct {
			Medium   string `json:"medium"`
			Original string `json:"original"`
		} `json:"image"`
	}
	if json.Unmarshal(data, &show) != nil || canonicalCatalogIMDb(show.Externals.IMDb) != imdb {
		return false
	}
	if name := boundedSearchValue(show.Name, 300); name != "" {
		movie.Name = name
	}
	if summary := stripHTMLSummary(show.Summary); summary != "" {
		movie.Summary = summary
	}
	if genres := boundedMovieValues(show.Genres, 8); len(genres) > 0 {
		movie.Genres = genres
	}
	if show.Rating.Average > 0 {
		movie.Rating = show.Rating.Average
	}
	if rt := max(show.AverageRuntime, show.Runtime); rt > 0 {
		movie.Runtime = rt
	}
	if premiered := parseMovieTime(show.Premiered); !premiered.IsZero() {
		movie.Released = premiered.Format(time.RFC3339)
		movie.Year = premiered.Year()
	}
	poster := validProviderURL(show.Image.Medium, "static.tvmaze.com")
	if poster == "" {
		poster = validProviderURL(show.Image.Original, "static.tvmaze.com")
	}
	if poster != "" {
		movie.posterURL = poster
		movie.Poster = "/api/movies/poster?id=" + url.QueryEscape(movie.ID) + "&kind=series"
	}
	if show.ID > 0 && movie.Season > 0 && movie.Episode > 0 && movie.EpisodeName == "" {
		epURL := "https://api.tvmaze.com/shows/" + strconv.Itoa(show.ID) + "/episodebynumber?season=" + strconv.Itoa(movie.Season) + "&number=" + strconv.Itoa(movie.Episode)
		if epData, epErr := s.fetchProviderBytes(ctx, epURL, maxSearchResponseBytes, "api.tvmaze.com"); epErr == nil {
			var ep struct {
				Name    string `json:"name"`
				Airdate string `json:"airdate"`
				Runtime int    `json:"runtime"`
			}
			if json.Unmarshal(epData, &ep) == nil {
				if epName := boundedSearchValue(ep.Name, 300); epName != "" {
					movie.EpisodeName = epName
				}
				if ep.Runtime > 0 {
					movie.Runtime = ep.Runtime
				}
				if aired := parseMovieTime(ep.Airdate); !aired.IsZero() {
					movie.Released = aired.Format(time.RFC3339)
				}
			}
		}
	}
	movie.Metadata = movie.Name != ""
	return movie.Metadata
}

func (s *Server) enrichFromTMDBByIMDb(ctx context.Context, movie *movieRelease, imdb, kind, key string) bool {
	var found struct {
		Movies []struct {
			ID          int64   `json:"id"`
			Title       string  `json:"title"`
			Overview    string  `json:"overview"`
			ReleaseDate string  `json:"release_date"`
			PosterPath  string  `json:"poster_path"`
			VoteAverage float64 `json:"vote_average"`
		} `json:"movie_results"`
		Series []struct {
			ID           int64   `json:"id"`
			Name         string  `json:"name"`
			Overview     string  `json:"overview"`
			FirstAirDate string  `json:"first_air_date"`
			PosterPath   string  `json:"poster_path"`
			VoteAverage  float64 `json:"vote_average"`
		} `json:"tv_results"`
	}
	query := url.Values{"api_key": {key}, "external_source": {"imdb_id"}}
	data, err := s.fetchProviderBytes(ctx, "https://api.themoviedb.org/3/find/"+url.PathEscape(imdb)+"?"+query.Encode(),
		maxSearchResponseBytes, "api.themoviedb.org")
	if err != nil || json.Unmarshal(data, &found) != nil {
		return false
	}
	if kind == "series" && len(found.Series) == 1 {
		hit := found.Series[0]
		if name := boundedSearchValue(hit.Name, 300); name != "" {
			movie.Name = name
		}
		if summary := boundedSearchValue(hit.Overview, 2000); summary != "" {
			movie.Summary = summary
		}
		if hit.VoteAverage > 0 {
			movie.Rating = hit.VoteAverage
		}
		if released := parseMovieTime(hit.FirstAirDate); !released.IsZero() {
			movie.Released = released.Format(time.RFC3339)
			movie.Year = released.Year()
		}
		if strings.HasPrefix(hit.PosterPath, "/") {
			movie.posterURL = "https://image.tmdb.org/t/p/w500" + hit.PosterPath
			movie.Poster = "/api/movies/poster?id=" + url.QueryEscape(movie.ID) + "&kind=series"
		}
		movie.Metadata = movie.Name != ""
		return movie.Metadata
	}
	if kind == "movie" && len(found.Movies) == 1 {
		hit := found.Movies[0]
		if name := boundedSearchValue(hit.Title, 300); name != "" {
			movie.Name = name
		}
		if summary := boundedSearchValue(hit.Overview, 2000); summary != "" {
			movie.Summary = summary
		}
		if hit.VoteAverage > 0 {
			movie.Rating = hit.VoteAverage
		}
		if released := parseMovieTime(hit.ReleaseDate); !released.IsZero() {
			movie.Released = released.Format(time.RFC3339)
			if movie.Year == 0 {
				movie.Year = released.Year()
			}
		}
		if strings.HasPrefix(hit.PosterPath, "/") {
			movie.posterURL = "https://image.tmdb.org/t/p/w500" + hit.PosterPath
			movie.Poster = "/api/movies/poster?id=" + url.QueryEscape(movie.ID) + "&kind=movie"
		}
		movie.Metadata = movie.Name != ""
		return movie.Metadata
	}
	return false
}

func (s *Server) enrichMovieFromYTSByIMDb(ctx context.Context, movie *movieRelease, imdb string) bool {
	data, err := s.fetchProviderBytes(ctx, ytsAPIBase+"?"+url.Values{
		"query_term": {imdb}, "limit": {"1"},
	}.Encode(), maxSearchResponseBytes, "movies-api.accel.li")
	if err != nil {
		return false
	}
	var response struct {
		Status string `json:"status"`
		Data   struct {
			Movies []ytsFeedMovie `json:"movies"`
		} `json:"data"`
	}
	if json.Unmarshal(data, &response) != nil || response.Status != "ok" {
		return false
	}
	for _, item := range response.Data.Movies {
		if canonicalCatalogIMDb(item.IMDB) != imdb {
			continue
		}
		if movie.Name == "" {
			movie.Name = boundedSearchValue(item.Title, 300)
		}
		if item.Summary != "" && movie.Summary == "" {
			movie.Summary = boundedSearchValue(item.Summary, 2000)
		}
		if len(item.Genres) > 0 && len(movie.Genres) == 0 {
			movie.Genres = boundedMovieValues(item.Genres, 8)
		}
		if item.Rating > 0 && movie.Rating == 0 {
			movie.Rating = item.Rating
		}
		if item.Runtime > 0 && movie.Runtime == 0 {
			movie.Runtime = item.Runtime
		}
		if item.Year > 0 && movie.Year == 0 {
			movie.Year = item.Year
		}
		if poster := validProviderURL(item.MediumCover, "yts.gg", "img.yts.gg"); poster != "" && movie.posterURL == "" {
			movie.posterURL = poster
			movie.Poster = "/api/movies/poster?id=" + url.QueryEscape(movie.ID) + "&kind=movie"
		}
		movie.Metadata = movie.Name != "" && movie.Year > 0
		return movie.Metadata
	}
	return false
}

func (s *Server) resolveMovieTitleToIMDb(ctx context.Context, title string, targetYear int) (string, string, bool) {
	normalized := normalizeMovieTitle(title)
	if normalized == "" || targetYear <= 0 {
		return "", "", false
	}
	address := "https://v3-cinemeta.strem.io/catalog/movie/top/search=" + url.PathEscape(title) + ".json"
	if data, err := s.fetchProviderBytes(ctx, address, maxSearchResponseBytes, "v3-cinemeta.strem.io"); err == nil {
		var response struct {
			Metas []struct {
				ID          string `json:"id"`
				Name        string `json:"name"`
				ReleaseInfo string `json:"releaseInfo"`
			} `json:"metas"`
		}
		if json.Unmarshal(data, &response) == nil {
			for _, meta := range response.Metas {
				releaseText := strings.TrimSpace(meta.ReleaseInfo)
				if len(releaseText) >= 4 {
					releaseText = releaseText[:4]
				}
				year, _ := strconv.Atoi(releaseText)
				id := canonicalCatalogIMDb(meta.ID)
				if year == targetYear && normalizeMovieTitle(meta.Name) == normalized && id != "" {
					return id, boundedSearchValue(meta.Name, 300), true
				}
			}
		}
	}
	if !s.publicMetadataFallback {
		return "", "", false
	}
	key := s.tmdbAPIKey()
	if key == "" {
		return "", "", false
	}
	query := url.Values{"api_key": {key}, "query": {title}, "year": {strconv.Itoa(targetYear)}}
	data, err := s.fetchProviderBytes(ctx, "https://api.themoviedb.org/3/search/movie?"+query.Encode(),
		maxSearchResponseBytes, "api.themoviedb.org")
	if err != nil {
		return "", "", false
	}
	var searchResp struct {
		Results []struct {
			ID            int64  `json:"id"`
			Title         string `json:"title"`
			OriginalTitle string `json:"original_title"`
			ReleaseDate   string `json:"release_date"`
		} `json:"results"`
	}
	if json.Unmarshal(data, &searchResp) != nil {
		return "", "", false
	}
	for _, hit := range searchResp.Results {
		if len(hit.ReleaseDate) < 4 {
			continue
		}
		year, _ := strconv.Atoi(hit.ReleaseDate[:4])
		if year != targetYear ||
			(normalizeMovieTitle(hit.Title) != normalized && normalizeMovieTitle(hit.OriginalTitle) != normalized) {
			continue
		}
		extData, err := s.fetchProviderBytes(ctx, "https://api.themoviedb.org/3/movie/"+strconv.FormatInt(hit.ID, 10)+"/external_ids?api_key="+url.QueryEscape(key),
			maxSearchResponseBytes, "api.themoviedb.org")
		if err != nil {
			continue
		}
		var ext struct {
			IMDb string `json:"imdb_id"`
		}
		if json.Unmarshal(extData, &ext) == nil {
			if id := canonicalCatalogIMDb(ext.IMDb); id != "" {
				return id, boundedSearchValue(hit.Title, 300), true
			}
		}
	}
	return "", "", false
}

func (s *Server) resolveSeriesTitleToIMDb(ctx context.Context, showTitle string) (string, string, bool) {
	normalized := normalizeMovieTitle(showTitle)
	if len([]rune(normalized)) < 2 {
		return "", "", false
	}
	address := "https://v3-cinemeta.strem.io/catalog/series/top/search=" + url.PathEscape(showTitle) + ".json"
	if data, err := s.fetchProviderBytes(ctx, address, maxSearchResponseBytes, "v3-cinemeta.strem.io"); err == nil {
		var response struct {
			Metas []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"metas"`
		}
		if json.Unmarshal(data, &response) == nil {
			for _, meta := range response.Metas {
				id := canonicalCatalogIMDb(meta.ID)
				if id != "" && normalizeMovieTitle(meta.Name) == normalized {
					return id, boundedSearchValue(meta.Name, 300), true
				}
			}
		}
	}
	if !s.publicMetadataFallback {
		return "", "", false
	}
	tvmazeURL := "https://api.tvmaze.com/singlesearch/shows?q=" + url.QueryEscape(showTitle)
	if data, err := s.fetchProviderBytes(ctx, tvmazeURL, maxSearchResponseBytes, "api.tvmaze.com"); err == nil {
		var show struct {
			Name      string `json:"name"`
			Externals struct {
				IMDb string `json:"imdb"`
			} `json:"externals"`
		}
		if json.Unmarshal(data, &show) == nil {
			id := canonicalCatalogIMDb(show.Externals.IMDb)
			if id != "" && normalizeMovieTitle(show.Name) == normalized {
				return id, boundedSearchValue(show.Name, 300), true
			}
		}
	}
	return "", "", false
}

func (s *Server) enrichFromOMDbByIMDb(ctx context.Context, movie *movieRelease, imdb, apiKey string) bool {
	q := url.Values{"apikey": {apiKey}, "i": {imdb}, "plot": {"full"}}
	data, err := s.fetchProviderBytes(ctx, "https://www.omdbapi.com/?"+q.Encode(), 128<<10, "www.omdbapi.com")
	if err != nil {
		return false
	}
	var payload struct {
		Response   string `json:"Response"`
		Title      string `json:"Title"`
		Year       string `json:"Year"`
		Runtime    string `json:"Runtime"`
		Genre      string `json:"Genre"`
		Director   string `json:"Director"`
		Actors     string `json:"Actors"`
		Plot       string `json:"Plot"`
		IMDbRating string `json:"imdbRating"`
		Poster     string `json:"Poster"`
	}
	if json.Unmarshal(data, &payload) != nil || !strings.EqualFold(payload.Response, "True") {
		return false
	}
	if title := strings.TrimSpace(payload.Title); title != "" && title != "N/A" {
		movie.Name = boundedSearchValue(title, 300)
	}
	if len(payload.Year) >= 4 {
		if y, err := strconv.Atoi(payload.Year[:4]); err == nil && y >= 1888 {
			movie.Year = y
		}
	}
	if rt := strings.TrimSpace(strings.TrimSuffix(payload.Runtime, "min")); rt != "" && rt != "N/A" {
		if minutes, err := strconv.Atoi(strings.TrimSpace(rt)); err == nil && minutes > 0 {
			movie.Runtime = minutes
		}
	}
	if g := strings.TrimSpace(payload.Genre); g != "" && g != "N/A" {
		movie.Genres = boundedMovieValues(strings.Split(g, ","), 6)
	}
	if d := strings.TrimSpace(payload.Director); d != "" && d != "N/A" {
		movie.Director = boundedMovieValues(strings.Split(d, ","), 4)
	}
	if a := strings.TrimSpace(payload.Actors); a != "" && a != "N/A" {
		movie.Stars = boundedMovieValues(strings.Split(a, ","), 5)
	}
	if p := strings.TrimSpace(payload.Plot); p != "" && p != "N/A" {
		movie.Summary = boundedSearchValue(p, 2000)
	}
	if rating, err := strconv.ParseFloat(strings.TrimSpace(payload.IMDbRating), 64); err == nil && rating > 0 {
		movie.Rating = rating
	}
	if poster := strings.TrimSpace(payload.Poster); exactProviderURL(poster, "m.media-amazon.com") && movie.posterURL == "" {
		movie.posterURL = poster
		if movie.Poster == "" && movie.ID != "" {
			query := url.Values{"id": {movie.ID}}
			if movie.Kind == "series" {
				query.Set("kind", "series")
			}
			movie.Poster = "/api/movies/poster?" + query.Encode()
		}
	}
	if movie.Name != "" && movie.Year > 0 {
		movie.Metadata = true
		return true
	}
	return false
}
