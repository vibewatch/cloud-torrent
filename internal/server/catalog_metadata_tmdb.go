package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Credentials stay on the server; public sources still work without a TMDB key.
func (s *Server) fetchChineseMetadataWithFallback(ctx context.Context, imdb string) (chineseMetadataEntry, error) {
	key := strings.TrimSpace(os.Getenv("TMDB_API_KEY"))
	if key == "" {
		return s.fetchChineseMetadata(ctx, imdb)
	}
	primary, cancel := context.WithTimeout(ctx, 10*time.Second)
	entry, primaryErr := s.fetchTMDBChineseMetadata(primary, imdb, key)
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
	if err != nil && !entry.Metadata.available() {
		return chineseMetadataEntry{}, err
	}
	entry.Warning = fallback.Warning
	if err != nil {
		log.Printf("Chinese metadata supplement for %s: %v", imdb, err)
		entry.Warning = "Some Chinese metadata sources are unavailable; available fields are shown."
	}
	return entry, nil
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

func (s *Server) fetchTMDBChineseMetadata(ctx context.Context, imdb, key string) (chineseMetadataEntry, error) {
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
	if count != 1 {
		return chineseMetadataEntry{}, errors.New("TMDB returned ambiguous IMDb identities")
	}
	kind, candidates := "movie", found.Movies
	if len(found.Series) > 0 {
		kind, candidates = "tv", found.Series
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
	key := strings.TrimSpace(os.Getenv("TMDB_API_KEY"))
	if key == "" {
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
