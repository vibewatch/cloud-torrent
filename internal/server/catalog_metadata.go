package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	chineseMetadataFile            = "chinese-metadata.json"
	chineseMetadataTTL             = 7 * 24 * time.Hour
	chineseMetadataTimeout         = 18 * time.Second
	chineseMetadataFlights         = 4
	chineseMetadataNegativeBackoff = 60 * time.Second
)

var (
	metadataIMDbID   = regexp.MustCompile(`^tt[0-9]{7,12}$`)
	metadataDoubanID = regexp.MustCompile(`^db[1-9][0-9]{4,12}$`)
	metadataQID      = regexp.MustCompile(`^Q[1-9][0-9]*$`)
)

type localizedMetadata struct {
	Name           string           `json:"name,omitempty"`
	Summary        string           `json:"summary,omitempty"`
	Director       []string         `json:"director,omitempty"`
	Stars          []string         `json:"stars,omitempty"`
	SourceURL      string           `json:"sourceUrl,omitempty"`
	SourceName     string           `json:"sourceName,omitempty"`
	Sources        []metadataSource `json:"sources,omitempty"`
	EpisodeName    string           `json:"episodeName,omitempty"`
	EpisodeSummary string           `json:"episodeSummary,omitempty"`
}

type metadataSource struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func (m localizedMetadata) available() bool {
	return m.Name != "" || m.Summary != "" || len(m.Director) > 0 || len(m.Stars) > 0 || m.EpisodeName != "" || m.EpisodeSummary != ""
}

type chineseMetadataResponse struct {
	Metadata       localizedMetadata `json:"metadata"`
	Available      bool              `json:"available"`
	Stale          bool              `json:"stale,omitempty"`
	Error          string            `json:"error,omitempty"`
	Warning        string            `json:"warning,omitempty"`
	EpisodeDetails bool              `json:"episodeDetails,omitempty"`
}

func writeChineseMetadataError(w http.ResponseWriter, message string, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	writeJSON(w, chineseMetadataResponse{Error: message})
}

type chineseMetadataEntry struct {
	Metadata    localizedMetadata `json:"metadata"`
	FetchedAt   time.Time         `json:"fetchedAt"`
	TMDBID      int64             `json:"tmdbId,omitempty"`
	TMDBKind    string            `json:"tmdbKind,omitempty"`
	TMDBChecked bool              `json:"tmdbChecked,omitempty"`
	Warning     string            `json:"warning,omitempty"`
}

type chineseMetadataSnapshot struct {
	Version int                             `json:"version"`
	Entries map[string]chineseMetadataEntry `json:"entries"`
}

type chineseMetadataFlight struct {
	done  chan struct{}
	entry chineseMetadataEntry
	err   error
}

type chineseMetadataFailure struct {
	until time.Time
	err   error
}

type chineseMetadataCache struct {
	path    string
	entries map[string]chineseMetadataEntry
	flights map[string]*chineseMetadataFlight
	failed  map[string]chineseMetadataFailure
}

func (s *Server) clearChineseMetadataFailures() {
	s.chineseMetadataMu.Lock()
	defer s.chineseMetadataMu.Unlock()
	if s.chineseMetadata != nil && s.chineseMetadata.failed != nil {
		clear(s.chineseMetadata.failed)
	}
}

// This is an overlay only: catalog identity, search queries and downloads stay unchanged.
func (s *Server) serveCatalogMetadata(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeChineseMetadataError(w, "method must be GET", http.StatusMethodNotAllowed)
		return
	}
	query := r.URL.Query()
	for _, key := range []string{"id", "kind", "language"} {
		if len(query[key]) != 1 || query.Get(key) == "" {
			writeChineseMetadataError(w, "id, kind and language must appear once", http.StatusBadRequest)
			return
		}
	}
	id, kind := query.Get("id"), query.Get("kind")
	if (kind != "movie" && kind != "series") || query.Get("language") != "zh-CN" {
		writeChineseMetadataError(w, "kind must be movie or series and language must be zh-CN", http.StatusBadRequest)
		return
	}
	episode := query.Get("scope") == "episode"
	if len(query["scope"]) > 1 || query.Has("scope") && (query.Get("scope") != "episode" || kind != "series") {
		writeChineseMetadataError(w, "scope must be episode for a series", http.StatusBadRequest)
		return
	}
	release, ok := s.metadataCatalogRelease(id, kind, !episode)
	if !ok {
		writeChineseMetadataError(w, "catalog entry not found", http.StatusNotFound)
		return
	}
	imdb, _, _ := strings.Cut(release.ID, ":")
	if !metadataIMDbID.MatchString(imdb) && (episode || !metadataDoubanID.MatchString(imdb)) {
		writeChineseMetadataError(w, "catalog entry has no supported IMDb identity", http.StatusUnprocessableEntity)
		return
	}
	if episode && s.tmdbAPIKey() == "" && !s.publicMetadataFallback {
		writeChineseMetadataError(w, "TMDB_API_KEY is not configured on the server", http.StatusServiceUnavailable)
		return
	}
	if episode && (release.Season < 0 || release.Episode <= 0) {
		writeChineseMetadataError(w, "catalog episode numbering is unavailable", http.StatusUnprocessableEntity)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), chineseMetadataTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	entry, err := s.loadChineseMetadataKind(r.Context(), imdb, kind)
	if episode {
		if err != nil && entry.TMDBID <= 0 {
			writeChineseMetadataError(w, "Chinese episode metadata unavailable: "+err.Error(), http.StatusBadGateway)
			return
		}
		base := entry
		entry, err = s.loadChineseMetadataKey(r.Context(), fmt.Sprintf("episode:%s:%d:%d", imdb, release.Season, release.Episode),
			func(ctx context.Context) (chineseMetadataEntry, error) {
				return s.fetchTMDBChineseEpisode(ctx, base, release.Season, release.Episode)
			})
	}
	response := chineseMetadataResponse{Metadata: entry.Metadata, Available: entry.Metadata.available(), Warning: entry.Warning,
		EpisodeDetails: !episode && kind == "series" && entry.TMDBKind == "tv" && entry.TMDBID > 0 && (s.tmdbAPIKey() != "" || s.publicMetadataFallback)}
	if err != nil {
		log.Printf("Chinese catalog metadata for %s: %v", imdb, err)
		w.Header().Set("Retry-After", "5")
		w.Header().Set("Cache-Control", "no-store")
		if !response.Available {
			writeChineseMetadataError(w, "Chinese metadata unavailable: "+err.Error(), http.StatusBadGateway)
			return
		}
		response.Stale, response.Error = true, "Chinese metadata refresh failed: "+err.Error()
	}
	// Show metadata is shared; explicit episode scope uses a separate cache entry.
	if !response.Available {
		response.Metadata = localizedMetadata{}
	}
	writeJSON(w, response)
}

func (s *Server) metadataCatalogRelease(id, kind string, allowSeriesBase bool) (movieRelease, bool) {
	if release, ok := s.catalogRelease(id, kind); ok {
		return release, true
	}
	seriesPrefix := ""
	if allowSeriesBase && kind == "series" && !strings.Contains(id, ":") {
		seriesPrefix = id + ":"
	}
	if s.mediaLibrary != nil {
		s.mediaLibrary.mu.Lock()
		defer s.mediaLibrary.mu.Unlock()
		for _, item := range s.mediaLibrary.items {
			if item.Catalog.Kind == kind && (item.Catalog.ID == id || (seriesPrefix != "" && strings.HasPrefix(item.Catalog.ID, seriesPrefix))) {
				return item.Catalog, true
			}
		}
		for _, acquisition := range s.mediaLibrary.acquisitions {
			if acquisition.Catalog.Kind == kind && (acquisition.Catalog.ID == id || (seriesPrefix != "" && strings.HasPrefix(acquisition.Catalog.ID, seriesPrefix))) {
				return acquisition.Catalog, true
			}
		}
	}
	return movieRelease{}, false
}

func (s *Server) chineseMetadataCacheLocked() (*chineseMetadataCache, error) {
	if s.chineseMetadata != nil {
		return s.chineseMetadata, nil
	}
	cache := &chineseMetadataCache{
		path:    filepath.Join(filepath.Dir(s.releaseCatalogPath()), chineseMetadataFile),
		entries: make(map[string]chineseMetadataEntry),
		flights: make(map[string]*chineseMetadataFlight),
	}
	data, err := os.ReadFile(cache.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read Chinese metadata cache: %w", err)
	}
	if err == nil {
		var snapshot chineseMetadataSnapshot
		if err := json.Unmarshal(data, &snapshot); err != nil {
			return nil, fmt.Errorf("decode Chinese metadata cache: %w", err)
		}
		if snapshot.Version != 1 || snapshot.Entries == nil {
			return nil, errors.New("unsupported or incomplete Chinese metadata cache")
		}
		cache.entries = snapshot.Entries
	}
	s.chineseMetadata = cache
	return cache, nil
}

func (s *Server) loadChineseMetadata(ctx context.Context, imdb string) (chineseMetadataEntry, error) {
	return s.loadChineseMetadataKind(ctx, imdb, "")
}

func (s *Server) loadChineseMetadataKind(ctx context.Context, imdb, kind string) (chineseMetadataEntry, error) {
	return s.loadChineseMetadataKey(ctx, imdb, func(ctx context.Context) (chineseMetadataEntry, error) {
		return s.fetchChineseMetadataWithFallback(ctx, imdb, kind)
	})
}

func (s *Server) loadChineseMetadataKey(ctx context.Context, imdb string, fetch func(context.Context) (chineseMetadataEntry, error)) (chineseMetadataEntry, error) {
	s.chineseMetadataMu.Lock()
	cache, err := s.chineseMetadataCacheLocked()
	if err != nil {
		s.chineseMetadataMu.Unlock()
		return chineseMetadataEntry{}, err
	}
	entry, ok := cache.entries[imdb]
	ttl := chineseMetadataTTL
	if entry.Warning != "" {
		ttl = 5 * time.Minute
	}
	if ok && time.Since(entry.FetchedAt) < ttl && (entry.TMDBChecked || s.tmdbAPIKey() == "") {
		s.chineseMetadataMu.Unlock()
		return entry, nil
	}
	if !ok && cache.failed != nil {
		if fail, hasFail := cache.failed[imdb]; hasFail {
			if time.Now().Before(fail.until) {
				s.chineseMetadataMu.Unlock()
				return chineseMetadataEntry{}, fail.err
			}
			delete(cache.failed, imdb)
		}
	}
	flight := cache.flights[imdb]
	if flight == nil {
		if len(cache.flights) >= chineseMetadataFlights {
			entry := cache.entries[imdb]
			s.chineseMetadataMu.Unlock()
			return entry, errors.New("Chinese metadata provider is busy; retry later")
		}
		flight = &chineseMetadataFlight{done: make(chan struct{})}
		cache.flights[imdb] = flight
		// One canceled card request must not cancel other waiters for the same show.
		go s.fetchAndCacheChineseMetadata(context.WithoutCancel(ctx), cache, imdb, flight, fetch)
	}
	s.chineseMetadataMu.Unlock()
	select {
	case <-ctx.Done():
		return chineseMetadataEntry{}, ctx.Err()
	case <-flight.done:
		return flight.entry, flight.err
	}
}

func (s *Server) fetchAndCacheChineseMetadata(parent context.Context, cache *chineseMetadataCache, imdb string, flight *chineseMetadataFlight, fetch func(context.Context) (chineseMetadataEntry, error)) {
	// Leave time for returning partial or stale data before the HTTP deadline.
	ctx, cancel := context.WithTimeout(parent, chineseMetadataTimeout-2*time.Second)
	defer cancel()
	entry, err := fetch(ctx)
	s.chineseMetadataMu.Lock()
	defer s.chineseMetadataMu.Unlock()
	if err == nil {
		entry.FetchedAt = time.Now()
		entries := make(map[string]chineseMetadataEntry, len(cache.entries)+1)
		for key, value := range cache.entries {
			entries[key] = value
		}
		entries[imdb] = entry
		var data []byte
		data, err = json.Marshal(chineseMetadataSnapshot{Version: 1, Entries: entries})
		if err == nil {
			err = writePrivateFileAtomic(cache.path, data)
		}
		if err == nil {
			cache.entries = entries
			if cache.failed != nil {
				delete(cache.failed, imdb)
			}
		} else {
			err = fmt.Errorf("persist Chinese metadata cache: %w", err)
		}
	}
	if err != nil {
		// Keep the original timestamp and disk snapshot so a later request retries refresh.
		entry = cache.entries[imdb]
		if !entry.Metadata.available() && strings.Contains(err.Error(), "provider host cooling down") {
			if cache.failed == nil {
				cache.failed = make(map[string]chineseMetadataFailure)
			}
			if len(cache.failed) >= 1024 {
				clear(cache.failed)
			}
			cache.failed[imdb] = chineseMetadataFailure{
				until: time.Now().Add(chineseMetadataNegativeBackoff),
				err:   err,
			}
		}
	}
	flight.entry, flight.err = entry, err
	delete(cache.flights, imdb)
	close(flight.done)
}

type wikidataText struct {
	Language string `json:"language"`
	Value    string `json:"value"`
}

type wikidataClaim struct {
	Rank     string `json:"rank"`
	Mainsnak struct {
		SnakType  string `json:"snaktype"`
		DataValue struct {
			Value json.RawMessage `json:"value"`
		} `json:"datavalue"`
	} `json:"mainsnak"`
}

type wikidataEntity struct {
	ID           string                     `json:"id"`
	Missing      json.RawMessage            `json:"missing"`
	Labels       map[string]wikidataText    `json:"labels"`
	Descriptions map[string]wikidataText    `json:"descriptions"`
	Claims       map[string][]wikidataClaim `json:"claims"`
	Sitelinks    map[string]struct {
		Title string `json:"title"`
	} `json:"sitelinks"`
}

func (s *Server) fetchWikimediaJSON(ctx context.Context, host string, query url.Values, result any) error {
	query.Set("format", "json")
	data, err := s.fetchProviderBytes(ctx, "https://"+host+"/w/api.php?"+query.Encode(), 2<<20, host)
	if err != nil {
		return fmt.Errorf("%s: %w", host, err)
	}
	var envelope struct {
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%s: invalid JSON: %w", host, err)
	}
	if envelope.Error != nil {
		return fmt.Errorf("%s API error: %s", host, envelope.Error.Code)
	}
	if err := json.Unmarshal(data, result); err != nil {
		return fmt.Errorf("%s: invalid response: %w", host, err)
	}
	return nil
}

func (s *Server) wikidataEntities(ctx context.Context, ids []string) (map[string]wikidataEntity, error) {
	var response struct {
		Entities map[string]wikidataEntity `json:"entities"`
	}
	err := s.fetchWikimediaJSON(ctx, "www.wikidata.org", url.Values{
		"action": {"wbgetentities"}, "ids": {strings.Join(ids, "|")},
		"languages": {"zh-hans|zh|zh-cn|en"}, "props": {"labels|descriptions|claims|sitelinks"},
	}, &response)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		entity, ok := response.Entities[id]
		if !ok || entity.ID != id || len(entity.Missing) > 0 {
			return nil, errors.New("Wikidata returned an incomplete entity response")
		}
	}
	return response.Entities, nil
}

func (s *Server) fetchChineseMetadata(ctx context.Context, imdb string) (chineseMetadataEntry, error) {
	var search struct {
		Query *struct {
			Search []struct {
				Title string `json:"title"`
			} `json:"search"`
		} `json:"query"`
	}
	err := s.fetchWikimediaJSON(ctx, "www.wikidata.org", url.Values{
		"action": {"query"}, "list": {"search"}, "srsearch": {"haswbstatement:P345=" + imdb},
		"srnamespace": {"0"}, "srlimit": {"5"}, "srprop": {""},
	}, &search)
	if err != nil {
		return chineseMetadataEntry{}, err
	}
	if search.Query == nil || search.Query.Search == nil {
		return chineseMetadataEntry{}, errors.New("Wikidata returned an incomplete search response")
	}
	if len(search.Query.Search) == 0 {
		return chineseMetadataEntry{}, nil
	}
	var ids []string
	for _, result := range search.Query.Search {
		if !metadataQID.MatchString(result.Title) || len(ids) >= 5 {
			return chineseMetadataEntry{}, errors.New("Wikidata returned invalid search results")
		}
		ids = append(ids, result.Title)
	}
	entities, err := s.wikidataEntities(ctx, ids)
	if err != nil {
		return chineseMetadataEntry{}, err
	}
	var verified *wikidataEntity
	for _, id := range ids {
		entity := entities[id]
		for _, claim := range entity.Claims["P345"] {
			var value string
			if claim.Rank != "deprecated" && claim.Mainsnak.SnakType == "value" &&
				json.Unmarshal(claim.Mainsnak.DataValue.Value, &value) == nil && value == imdb {
				if verified != nil && verified.ID != id {
					return chineseMetadataEntry{}, errors.New("Wikidata returned ambiguous IMDb identities")
				}
				verified = &entity
				break
			}
		}
	}
	if verified == nil {
		return chineseMetadataEntry{}, errors.New("Wikidata search results did not verify the IMDb identity")
	}
	entity := *verified
	metadata := localizedMetadata{
		Name: chineseWikidataText(entity.Labels), Summary: chineseWikidataText(entity.Descriptions),
		SourceURL: "https://www.wikidata.org/wiki/" + entity.ID, SourceName: "Wikidata",
	}
	// Prefer a verified Bangumi synopsis to a short Wikidata description.
	bangumiCtx, cancelBangumi := context.WithTimeout(ctx, 4*time.Second)
	bangumi, bangumiErr := s.fetchBangumiChineseMetadata(bangumiCtx, entity)
	cancelBangumi()
	bangumiSynopsis := bangumi.Summary != ""
	if bangumi.available() {
		mergeChineseMetadata(&bangumi, metadata)
		metadata = bangumi
	}
	var warning error = bangumiErr
	directors, stars := wikidataPeople(entity.Claims["P57"], 10), wikidataPeople(entity.Claims["P161"], 20)
	peopleIDs := append(append([]string{}, directors...), stars...)
	if len(peopleIDs) > 0 {
		people, err := s.wikidataEntities(ctx, peopleIDs)
		if err != nil {
			warning = errors.Join(warning, err)
		} else {
			metadata.Director = chinesePeopleLabels(people, directors)
			metadata.Stars = chinesePeopleLabels(people, stars)
			if len(metadata.Director) > 0 || len(metadata.Stars) > 0 {
				addMetadataSource(&metadata, metadataSource{Name: "Wikidata", URL: "https://www.wikidata.org/wiki/" + entity.ID})
			}
		}
	}
	if title := entity.Sitelinks["zhwiki"].Title; title != "" && !bangumiSynopsis {
		summary, err := s.chineseWikipediaIntro(ctx, title)
		if err != nil {
			warning = errors.Join(warning, err)
		}
		if summary != "" {
			metadata.Summary = summary
			metadata.SourceURL = "https://zh.wikipedia.org/wiki/" + url.PathEscape(title)
			metadata.SourceName = "Wikidata / Chinese Wikipedia"
			addMetadataSource(&metadata, metadataSource{Name: metadata.SourceName, URL: metadata.SourceURL})
		}
	}
	entry := chineseMetadataEntry{Metadata: metadata}
	if warning != nil {
		if !metadata.available() {
			return entry, warning
		}
		log.Printf("Chinese metadata partial result for %s: %v", imdb, warning)
		entry.Warning = "Some Chinese metadata sources are unavailable; available fields are shown."
	}
	return entry, nil
}

func chineseWikidataText(values map[string]wikidataText) string {
	for _, language := range []string{"zh-hans", "zh-cn", "zh"} {
		text := values[language]
		if text.Language == language && hasChineseText(text.Value) {
			return strings.TrimSpace(text.Value)
		}
	}
	return ""
}

func hasChineseText(text string) bool {
	hasHan := false
	for _, r := range text {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return false
		}
		hasHan = hasHan || unicode.Is(unicode.Han, r)
	}
	return hasHan
}

func wikidataPeople(claims []wikidataClaim, limit int) []string {
	var ids []string
	seen := make(map[string]bool)
	for _, claim := range claims {
		var value struct {
			ID string `json:"id"`
		}
		if claim.Rank == "deprecated" || claim.Mainsnak.SnakType != "value" ||
			json.Unmarshal(claim.Mainsnak.DataValue.Value, &value) != nil ||
			!metadataQID.MatchString(value.ID) || seen[value.ID] {
			continue
		}
		seen[value.ID] = true
		ids = append(ids, value.ID)
		if len(ids) == limit {
			break
		}
	}
	return ids
}

func chinesePeopleLabels(entities map[string]wikidataEntity, ids []string) []string {
	var labels []string
	for _, id := range ids {
		if label := chineseWikidataText(entities[id].Labels); label != "" {
			labels = append(labels, label)
		}
	}
	return labels
}

func (s *Server) chineseWikipediaIntro(ctx context.Context, title string) (string, error) {
	var response struct {
		Query *struct {
			Pages []struct {
				Extract string `json:"extract"`
			} `json:"pages"`
		} `json:"query"`
	}
	err := s.fetchWikimediaJSON(ctx, "zh.wikipedia.org", url.Values{
		"action": {"query"}, "formatversion": {"2"}, "prop": {"extracts"}, "titles": {title},
		"exintro": {"1"}, "explaintext": {"1"}, "exchars": {"4000"}, "exlimit": {"1"},
		"redirects": {"1"}, "variant": {"zh-cn"},
	}, &response)
	if err != nil {
		return "", err
	}
	if response.Query == nil || len(response.Query.Pages) != 1 {
		return "", errors.New("Chinese Wikipedia returned an incomplete page response")
	}
	extract := strings.TrimSpace(response.Query.Pages[0].Extract)
	if !hasChineseText(extract) {
		return "", nil
	}
	return extract, nil
}
