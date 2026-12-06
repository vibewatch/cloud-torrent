package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

var cinemetaAllowedHosts = []string{"v3-cinemeta.strem.io", "cinemeta-live.strem.io"}

// Credentials stay on the server; public sources still work without a TMDB key.
func (s *Server) fetchChineseMetadataWithFallback(ctx context.Context, imdb, kind string) (chineseMetadataEntry, error) {
	if metadataDoubanID.MatchString(imdb) {
		doubanCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		return s.fetchDoubanSubjectChineseMetadata(doubanCtx, strings.TrimPrefix(imdb, "db"), kind)
	}
	key := s.tmdbAPIKey()
	if key == "" {
		wikidataCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		entry, err := s.fetchChineseMetadata(wikidataCtx, imdb)
		cancel()
		needFallback := (err != nil && errors.Is(err, errProviderTransport)) || (err == nil && !entry.Metadata.available())
		if needFallback && s.publicMetadataFallback {
			fallback, fallbackErr := s.fetchPublicChineseMetadataFallback(ctx, imdb, kind)
			if fallbackErr == nil && fallback.Metadata.available() {
				return fallback, nil
			}
			if err == nil {
				return entry, nil
			}
			if fallbackErr == nil {
				return fallback, nil
			}
			return chineseMetadataEntry{}, errors.Join(err, fallbackErr)
		}
		return entry, err
	}
	primary, cancel := context.WithTimeout(ctx, 10*time.Second)
	entry, primaryErr := s.fetchTMDBChineseMetadata(primary, imdb, kind, key)
	cancel()
	entry.TMDBChecked = true
	if primaryErr == nil && entry.Metadata.Name != "" && entry.Metadata.Summary != "" &&
		len(entry.Metadata.Director) > 0 && len(entry.Metadata.Stars) > 0 {
		return entry, nil
	}
	supplement, cancelSupplement := context.WithTimeout(ctx, 5*time.Second)
	fallback, supplementErr := s.fetchChineseMetadata(supplement, imdb)
	cancelSupplement()
	mergeChineseMetadata(&entry.Metadata, fallback.Metadata)
	err := errors.Join(primaryErr, supplementErr)
	publicFilledComplete := false
	if s.publicMetadataFallback && (!entry.Metadata.available() || entry.Metadata.Summary == "") {
		publicEntry, publicErr := s.fetchPublicChineseMetadataFallback(ctx, imdb, kind)
		mergeChineseMetadata(&entry.Metadata, publicEntry.Metadata)
		if entry.TMDBID == 0 && publicEntry.TMDBID > 0 {
			entry.TMDBID = publicEntry.TMDBID
			entry.TMDBKind = publicEntry.TMDBKind
		}
		if publicEntry.Metadata.available() && entry.Metadata.Name != "" && entry.Metadata.Summary != "" {
			publicFilledComplete = true
		}
		if publicErr != nil && !entry.Metadata.available() {
			err = errors.Join(err, publicErr)
		}
	}
	if err != nil && !entry.Metadata.available() {
		return chineseMetadataEntry{}, err
	}
	entry.Warning = fallback.Warning
	if err != nil && !publicFilledComplete {
		log.Printf("Chinese metadata supplement for %s: %v", imdb, err)
		entry.Warning = "Some Chinese metadata sources are unavailable; available fields are shown."
	}
	return entry, nil
}

func (s *Server) fetchPublicChineseMetadataFallback(ctx context.Context, imdb, kind string) (chineseMetadataEntry, error) {
	publicCtx, cancelPublic := context.WithTimeout(ctx, 8*time.Second)
	fallback, fallbackErr := s.fetchPublicTMDBChineseMetadata(publicCtx, imdb, kind)
	cancelPublic()
	if fallbackErr == nil && fallback.Metadata.available() && fallback.Metadata.Summary != "" {
		return fallback, nil
	}
	doubanCtx, cancelDouban := context.WithTimeout(ctx, 8*time.Second)
	doubanEntry, doubanErr := s.fetchDoubanChineseMetadata(doubanCtx, imdb, kind)
	cancelDouban()
	if doubanErr == nil {
		if fallback.Metadata.available() {
			mergeChineseMetadata(&fallback.Metadata, doubanEntry.Metadata)
			return fallback, nil
		}
		if doubanEntry.Metadata.available() {
			return doubanEntry, nil
		}
	}
	if fallbackErr == nil && fallback.Metadata.available() {
		return fallback, nil
	}
	if fallbackErr == nil {
		return fallback, nil
	}
	return chineseMetadataEntry{}, errors.Join(fallbackErr, doubanErr)
}

func mergeChineseMetadata(target *localizedMetadata, supplement localizedMetadata) {
	used := false
	if target.Name == "" && supplement.Name != "" {
		target.Name, used = supplement.Name, true
	}
	if target.Summary == "" && supplement.Summary != "" {
		target.Summary, used = supplement.Summary, true
	}
	if len(target.Director) == 0 && len(supplement.Director) > 0 {
		target.Director, used = supplement.Director, true
	}
	if len(target.Stars) == 0 && len(supplement.Stars) > 0 {
		target.Stars, used = supplement.Stars, true
	}
	if !used {
		return
	}
	if target.SourceURL != "" && len(target.Sources) == 0 {
		target.Sources = append(target.Sources, metadataSource{Name: target.SourceName, URL: target.SourceURL})
	}
	sources := supplement.Sources
	if len(sources) == 0 && supplement.SourceURL != "" {
		sources = []metadataSource{{Name: supplement.SourceName, URL: supplement.SourceURL}}
	}
	for _, source := range sources {
		addMetadataSource(target, source)
	}
	if target.SourceURL == "" {
		target.SourceURL, target.SourceName = supplement.SourceURL, supplement.SourceName
	}
}

func addMetadataSource(metadata *localizedMetadata, source metadataSource) {
	if len(metadata.Sources) == 0 && metadata.SourceURL != "" {
		metadata.Sources = append(metadata.Sources, metadataSource{Name: metadata.SourceName, URL: metadata.SourceURL})
	}
	for _, existing := range metadata.Sources {
		if existing.URL == source.URL {
			return
		}
	}
	metadata.Sources = append(metadata.Sources, source)
}

func (s *Server) fetchTMDBMetadataJSON(ctx context.Context, path, key string, query url.Values, result any) error {
	query.Set("api_key", key)
	query.Set("language", "zh-CN")
	data, err := s.fetchProviderBytes(ctx, "https://api.themoviedb.org/3/"+path+"?"+query.Encode(),
		2<<20, "api.themoviedb.org")
	if err != nil {
		return fmt.Errorf("TMDB metadata: %w", err)
	}
	var status struct {
		Success *bool `json:"success"`
	}
	if err := json.Unmarshal(data, &status); err != nil {
		return fmt.Errorf("invalid TMDB metadata: %w", err)
	}
	if status.Success != nil && !*status.Success {
		return errors.New("TMDB metadata API returned an error")
	}
	if err := json.Unmarshal(data, result); err != nil {
		return fmt.Errorf("invalid TMDB metadata: %w", err)
	}
	return nil
}

func (s *Server) fetchTMDBChineseMetadata(ctx context.Context, imdb, expectedKind, key string) (chineseMetadataEntry, error) {
	type tmdbResult struct {
		ID int64 `json:"id"`
	}
	var found struct {
		Movies []tmdbResult `json:"movie_results"`
		Series []tmdbResult `json:"tv_results"`
	}
	err := s.fetchTMDBMetadataJSON(ctx, "find/"+imdb, key,
		url.Values{"external_source": {"imdb_id"}}, &found)
	if err != nil {
		return chineseMetadataEntry{}, err
	}
	if found.Movies == nil || found.Series == nil {
		return chineseMetadataEntry{}, errors.New("TMDB returned an incomplete IMDb lookup")
	}
	count := len(found.Movies) + len(found.Series)
	if count == 0 {
		return chineseMetadataEntry{}, nil
	}
	kind, candidates := "movie", found.Movies
	if count == 1 {
		if len(found.Series) > 0 {
			kind, candidates = "tv", found.Series
		}
	} else if expectedKind == "series" && len(found.Series) == 1 {
		kind, candidates = "tv", found.Series
	} else if expectedKind == "movie" && len(found.Movies) == 1 {
		kind, candidates = "movie", found.Movies
	} else {
		return chineseMetadataEntry{}, errors.New("TMDB returned ambiguous IMDb identities")
	}
	id := candidates[0].ID
	if id <= 0 {
		return chineseMetadataEntry{}, errors.New("TMDB returned an invalid identity")
	}
	path := kind + "/" + strconv.FormatInt(id, 10)
	var detail struct {
		ID          int64  `json:"id"`
		Title       string `json:"title"`
		Name        string `json:"name"`
		Overview    string `json:"overview"`
		ExternalIDs struct {
			IMDb string `json:"imdb_id"`
		} `json:"external_ids"`
		Credits struct {
			Cast []struct {
				Name string `json:"name"`
			} `json:"cast"`
			Crew []struct {
				Name string `json:"name"`
				Job  string `json:"job"`
			} `json:"crew"`
		} `json:"credits"`
	}
	err = s.fetchTMDBMetadataJSON(ctx, path, key,
		url.Values{"append_to_response": {"external_ids,credits"}}, &detail)
	if err != nil {
		return chineseMetadataEntry{}, err
	}
	if detail.ID != id || detail.ExternalIDs.IMDb != imdb {
		return chineseMetadataEntry{}, errors.New("TMDB did not verify the IMDb identity")
	}
	metadata := localizedMetadata{SourceURL: "https://www.themoviedb.org/" + path + "?language=zh-CN", SourceName: "TMDB"}
	name := detail.Title
	if kind == "tv" {
		name = detail.Name
	}
	if hasChineseText(name) {
		metadata.Name = strings.TrimSpace(name)
	}
	if hasChineseText(detail.Overview) {
		metadata.Summary = strings.TrimSpace(detail.Overview)
	}
	for _, person := range detail.Credits.Cast {
		if hasChineseText(person.Name) {
			metadata.Stars = append(metadata.Stars, strings.TrimSpace(person.Name))
			if len(metadata.Stars) == 20 {
				break
			}
		}
	}
	for _, person := range detail.Credits.Crew {
		if person.Job == "Director" && hasChineseText(person.Name) {
			metadata.Director = append(metadata.Director, strings.TrimSpace(person.Name))
			if len(metadata.Director) == 10 {
				break
			}
		}
	}
	return chineseMetadataEntry{Metadata: metadata, TMDBID: id, TMDBKind: kind, TMDBChecked: true}, nil
}

func (s *Server) fetchTMDBChineseEpisode(ctx context.Context, show chineseMetadataEntry, season, episode int) (chineseMetadataEntry, error) {
	entry := chineseMetadataEntry{TMDBChecked: true}
	if show.TMDBKind != "tv" || show.TMDBID <= 0 {
		return entry, nil
	}
	key := s.tmdbAPIKey()
	if key == "" {
		if s.publicMetadataFallback {
			return s.fetchPublicTMDBChineseEpisode(ctx, show, season, episode)
		}
		return entry, errors.New("TMDB_API_KEY is not configured on the server")
	}
	path := fmt.Sprintf("tv/%d/season/%d/episode/%d", show.TMDBID, season, episode)
	var detail struct {
		ID       int64  `json:"id"`
		Season   *int   `json:"season_number"`
		Episode  *int   `json:"episode_number"`
		Name     string `json:"name"`
		Overview string `json:"overview"`
	}
	if err := s.fetchTMDBMetadataJSON(ctx, path, key, url.Values{}, &detail); err != nil {
		if s.publicMetadataFallback {
			if fallback, fbErr := s.fetchPublicTMDBChineseEpisode(ctx, show, season, episode); fbErr == nil {
				return fallback, nil
			}
		}
		return entry, err
	}
	if detail.ID <= 0 || detail.Season == nil || detail.Episode == nil || *detail.Season != season || *detail.Episode != episode {
		return entry, errors.New("TMDB episode numbering did not match the catalog")
	}
	if hasChineseText(detail.Name) {
		entry.Metadata.EpisodeName = strings.TrimSpace(detail.Name)
	}
	if hasChineseText(detail.Overview) {
		entry.Metadata.EpisodeSummary = strings.TrimSpace(detail.Overview)
	}
	entry.Metadata.SourceName = "TMDB"
	entry.Metadata.SourceURL = "https://www.themoviedb.org/" + path + "?language=zh-CN"
	return entry, nil
}

func (s *Server) fetchPublicTMDBChineseEpisode(ctx context.Context, show chineseMetadataEntry, season, episode int) (chineseMetadataEntry, error) {
	entry := chineseMetadataEntry{}
	if show.TMDBKind != "tv" || show.TMDBID <= 0 {
		return entry, nil
	}
	path := fmt.Sprintf("tv/%d/season/%d/episode/%d", show.TMDBID, season, episode)
	pageURL := "https://www.themoviedb.org/" + path + "?language=zh-CN"
	doc, err := s.fetchProviderHTML(ctx, pageURL, "www.themoviedb.org")
	if err != nil {
		return entry, fmt.Errorf("www.themoviedb.org: %w", err)
	}
	title, description, canonicalURL := extractOpenGraphMetaWithURL(doc)
	wantSuffix := fmt.Sprintf("/season/%d/episode/%d", season, episode)
	if canonicalURL != "" {
		parsed, parseErr := url.Parse(canonicalURL)
		if parseErr != nil || !strings.HasSuffix(strings.TrimSuffix(parsed.Path, "/"), wantSuffix) {
			return entry, errors.New("TMDB public episode numbering did not match the catalog")
		}
	}
	if hasChineseText(title) {
		entry.Metadata.EpisodeName = strings.TrimSpace(title)
	}
	if hasChineseText(description) {
		entry.Metadata.EpisodeSummary = strings.TrimSpace(description)
	}
	if entry.Metadata.available() {
		entry.Metadata.SourceName = "TMDB"
		entry.Metadata.SourceURL = pageURL
	}
	return entry, nil
}

func (s *Server) fetchPublicTMDBChineseMetadata(ctx context.Context, imdb, kind string) (chineseMetadataEntry, error) {
	if !metadataIMDbID.MatchString(imdb) {
		return chineseMetadataEntry{}, errors.New("public Chinese metadata requires an IMDb identity")
	}
	candidates := []string{"movie", "series"}
	if kind == "movie" || kind == "series" {
		candidates = []string{kind}
	}
	var tmdbID int64
	var tmdbKind string
	var lastErr error
	for _, candidate := range candidates {
		address := "https://v3-cinemeta.strem.io/meta/" + candidate + "/" + url.PathEscape(imdb) + ".json"
		data, err := s.fetchProviderBytes(ctx, address, 2<<20, cinemetaAllowedHosts...)
		if err != nil {
			lastErr = fmt.Errorf("v3-cinemeta.strem.io: %w", err)
			continue
		}
		var payload struct {
			Meta *struct {
				IMDbID    string `json:"imdb_id"`
				MovieDBID int64  `json:"moviedb_id"`
				Type      string `json:"type"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			lastErr = fmt.Errorf("v3-cinemeta.strem.io: invalid JSON: %w", err)
			continue
		}
		if payload.Meta == nil || payload.Meta.IMDbID == "" {
			continue
		}
		if payload.Meta.IMDbID != imdb || payload.Meta.MovieDBID <= 0 {
			continue
		}
		tmdbID = payload.Meta.MovieDBID
		tmdbKind = "movie"
		if candidate == "series" || payload.Meta.Type == "series" {
			tmdbKind = "tv"
		}
		break
	}
	if tmdbID <= 0 {
		if lastErr != nil {
			return chineseMetadataEntry{}, lastErr
		}
		return chineseMetadataEntry{}, nil
	}
	path := tmdbKind + "/" + strconv.FormatInt(tmdbID, 10)
	pageURL := "https://www.themoviedb.org/" + path + "?language=zh-CN"
	doc, err := s.fetchProviderHTML(ctx, pageURL, "www.themoviedb.org")
	if err != nil {
		return chineseMetadataEntry{}, fmt.Errorf("www.themoviedb.org: %w", err)
	}
	title, description := extractOpenGraphMeta(doc)
	metadata := localizedMetadata{
		SourceName: "TMDB",
		SourceURL:  pageURL,
	}
	if hasChineseText(title) {
		metadata.Name = strings.TrimSpace(title)
	}
	if hasChineseText(description) {
		metadata.Summary = strings.TrimSpace(description)
	}
	if !metadata.available() {
		return chineseMetadataEntry{}, nil
	}
	return chineseMetadataEntry{Metadata: metadata, TMDBID: tmdbID, TMDBKind: tmdbKind}, nil
}

type doubanSubjectDetail struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	AKA       []string `json:"aka"`
	Year      string   `json:"year"`
	Type      string   `json:"type"`
	Subtype   string   `json:"subtype"`
	Countries []string `json:"countries"`
	Genres    []string `json:"genres"`
	Intro     string   `json:"intro"`
	Durations []string `json:"durations"`
	Pubdate   []string `json:"pubdate"`
	Directors []struct {
		Name string `json:"name"`
	} `json:"directors"`
	Actors []struct {
		Name string `json:"name"`
	} `json:"actors"`
	Rating struct {
		Value float64 `json:"value"`
	} `json:"rating"`
	Pic struct {
		Normal string `json:"normal"`
		Large  string `json:"large"`
	} `json:"pic"`
}

func (s *Server) fetchDoubanChineseMetadata(ctx context.Context, imdb, kind string) (chineseMetadataEntry, error) {
	if !metadataIMDbID.MatchString(imdb) {
		return chineseMetadataEntry{}, errors.New("Douban IMDb lookup requires an IMDb identity")
	}
	searchURL := "https://m.douban.com/rexxar/api/v2/search?q=" + url.QueryEscape(imdb)
	data, err := s.fetchProviderBytes(ctx, searchURL, maxSearchResponseBytes, "m.douban.com")
	if err != nil {
		return chineseMetadataEntry{}, fmt.Errorf("m.douban.com search: %w", err)
	}
	var payload struct {
		Subjects struct {
			Items []struct {
				TargetID   string `json:"target_id"`
				TargetType string `json:"target_type"`
				Target     struct {
					ID string `json:"id"`
				} `json:"target"`
			} `json:"items"`
		} `json:"subjects"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return chineseMetadataEntry{}, fmt.Errorf("m.douban.com invalid JSON: %w", err)
	}
	type candidate struct {
		id         string
		targetType string
	}
	var exact, all []candidate
	wantType := "movie"
	if kind == "series" {
		wantType = "tv"
	}
	for _, item := range payload.Subjects.Items {
		if item.TargetType != "movie" && item.TargetType != "tv" {
			continue
		}
		id := strings.TrimSpace(item.TargetID)
		if id == "" {
			id = strings.TrimSpace(item.Target.ID)
		}
		if !metadataDoubanID.MatchString("db" + id) {
			continue
		}
		c := candidate{id: id, targetType: item.TargetType}
		all = append(all, c)
		if kind == "" || item.TargetType == wantType {
			exact = append(exact, c)
		}
	}
	chosen := exact
	if len(chosen) == 0 {
		chosen = all
	}
	if len(chosen) != 1 {
		return chineseMetadataEntry{}, nil
	}
	return s.fetchDoubanSubjectChineseMetadataWithType(ctx, chosen[0].id, chosen[0].targetType)
}

func (s *Server) fetchDoubanSubjectChineseMetadata(ctx context.Context, subjectID, kind string) (chineseMetadataEntry, error) {
	types := []string{"movie", "tv"}
	if kind == "series" {
		types = []string{"tv", "movie"}
	}
	var lastErr error
	for _, targetType := range types {
		entry, err := s.fetchDoubanSubjectChineseMetadataWithType(ctx, subjectID, targetType)
		if err == nil && entry.Metadata.available() {
			return entry, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	return chineseMetadataEntry{}, lastErr
}

func (s *Server) fetchDoubanSubjectChineseMetadataWithType(ctx context.Context, subjectID, targetType string) (chineseMetadataEntry, error) {
	detail, err := s.fetchDoubanSubjectDetail(ctx, subjectID, targetType)
	if err != nil {
		return chineseMetadataEntry{}, err
	}
	metadata := localizedMetadata{
		SourceName: "Douban",
		SourceURL:  "https://movie.douban.com/subject/" + subjectID + "/",
	}
	if hasChineseText(detail.Title) {
		metadata.Name = strings.TrimSpace(detail.Title)
	}
	if hasChineseText(detail.Intro) {
		metadata.Summary = boundedSearchValue(strings.TrimSpace(detail.Intro), 2000)
	}
	for _, director := range detail.Directors {
		if name := strings.TrimSpace(director.Name); hasChineseText(name) {
			metadata.Director = append(metadata.Director, name)
			if len(metadata.Director) == 10 {
				break
			}
		}
	}
	for _, actor := range detail.Actors {
		if name := strings.TrimSpace(actor.Name); hasChineseText(name) {
			metadata.Stars = append(metadata.Stars, name)
			if len(metadata.Stars) == 12 {
				break
			}
		}
	}
	if !metadata.available() {
		return chineseMetadataEntry{}, nil
	}
	return chineseMetadataEntry{Metadata: metadata}, nil
}

func (s *Server) fetchDoubanSubjectDetail(ctx context.Context, subjectID, targetType string) (doubanSubjectDetail, error) {
	if !metadataDoubanID.MatchString("db" + subjectID) {
		return doubanSubjectDetail{}, errors.New("invalid Douban subject ID")
	}
	if targetType != "movie" && targetType != "tv" {
		targetType = "movie"
	}
	detailURL := "https://m.douban.com/rexxar/api/v2/" + targetType + "/" + url.PathEscape(subjectID)
	data, err := s.fetchProviderBytes(ctx, detailURL, maxSearchResponseBytes, "m.douban.com")
	if err != nil {
		return doubanSubjectDetail{}, fmt.Errorf("m.douban.com detail: %w", err)
	}
	var detail doubanSubjectDetail
	if err := json.Unmarshal(data, &detail); err != nil {
		return doubanSubjectDetail{}, fmt.Errorf("m.douban.com detail JSON: %w", err)
	}
	if strings.TrimSpace(detail.ID) != subjectID {
		return doubanSubjectDetail{}, errors.New("m.douban.com detail ID mismatch")
	}
	return detail, nil
}

func extractOpenGraphMeta(root *html.Node) (title, description string) {
	title, description, _ = extractOpenGraphMetaWithURL(root)
	return title, description
}

func extractOpenGraphMetaWithURL(root *html.Node) (title, description, canonicalURL string) {
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node == nil {
			return
		}
		if node.Type == html.ElementNode && node.Data == "meta" {
			var prop, content string
			for _, attr := range node.Attr {
				switch strings.ToLower(attr.Key) {
				case "property", "name":
					prop = strings.ToLower(strings.TrimSpace(attr.Val))
				case "content":
					content = attr.Val
				}
			}
			switch prop {
			case "og:title":
				if title == "" {
					title = content
				}
			case "og:description":
				if description == "" {
					description = content
				}
			case "og:url":
				if canonicalURL == "" {
					canonicalURL = strings.TrimSpace(content)
				}
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			if title != "" && description != "" && canonicalURL != "" {
				return
			}
			walk(child)
		}
	}
	walk(root)
	return title, description, canonicalURL
}

