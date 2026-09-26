package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// TMDB_API_KEY is optional and server-only; Wikidata remains the keyless default.
func (s *Server) fetchChineseMetadataWithFallback(ctx context.Context, imdb string) (chineseMetadataEntry, error) {
	key := strings.TrimSpace(os.Getenv("TMDB_API_KEY"))
	if key == "" {
		return s.fetchChineseMetadata(ctx, imdb)
	}
	primary, cancel := context.WithTimeout(ctx, 10*time.Second)
	entry, primaryErr := s.fetchChineseMetadata(primary, imdb)
	cancel()
	if primaryErr == nil && entry.Metadata.available() {
		return entry, nil
	}
	fallback, err := s.fetchTMDBChineseMetadata(ctx, imdb, key)
	if err != nil {
		return chineseMetadataEntry{}, errors.Join(primaryErr, err)
	}
	if !fallback.Metadata.available() && primaryErr != nil {
		// An empty fallback does not turn a provider outage into a negative cache.
		return chineseMetadataEntry{}, primaryErr
	}
	return fallback, nil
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
	return chineseMetadataEntry{Metadata: metadata}, nil
}
