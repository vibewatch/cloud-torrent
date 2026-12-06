package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	mediaMetadataSweepInterval = 15 * time.Minute
	mediaMetadataItemTimeout   = 20 * time.Second
	maxCandidatePosters        = 128
)

var (
	imdbSuggestionNonWord = regexp.MustCompile(`[^a-z0-9]+`)
	doubanDurationMinutes = regexp.MustCompile(`(\d{1,3})\s*(?:分钟|min)`)
)

type metadataAttempt struct {
	count  int
	nextAt time.Time
}

type mediaMetadataCandidate struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Year     int      `json:"year,omitempty"`
	Kind     string   `json:"kind"`
	Summary  string   `json:"summary,omitempty"`
	Genres   []string `json:"genres,omitempty"`
	Director []string `json:"director,omitempty"`
	Stars    []string `json:"stars,omitempty"`
	Rating   float64  `json:"rating,omitempty"`
	Runtime  int      `json:"runtime,omitempty"`
	Poster   string   `json:"poster,omitempty"`
	Source   string   `json:"source,omitempty"`
	posterURL string
}

type seriesEpisodeMeta struct {
	Season  int
	Episode int
	Title   string
}

type resolvedSeriesMeta struct {
	release   movieRelease
	posterURL string
	episodes  map[[2]int]string
}

func (m *mediaLibraryManager) wakeMetadata() {
	if m == nil || m.metadataWake == nil {
		return
	}
	select {
	case m.metadataWake <- struct{}{}:
	default:
	}
}

func (m *mediaLibraryManager) metadataWorker(ctx context.Context) {
	bgCtx := context.WithValue(ctx, catalogProviderRequest{}, true)
	timer := time.NewTimer(mediaMetadataSweepInterval)
	defer timer.Stop()
	m.backfillMissingMetadata(bgCtx)
	for {
		timer.Reset(mediaMetadataSweepInterval)
		select {
		case <-ctx.Done():
			return
		case <-m.metadataWake:
			m.backfillMissingMetadata(bgCtx)
		case <-timer.C:
			m.backfillMissingMetadata(bgCtx)
		}
	}
}

func (s *Server) autoMetadataProvidersEnabled() bool {
	return s.publicMetadataFallback || s.multiSourceCatalog || s.tmdbAPIKey() != "" || s.omdbAPIKey() != ""
}

func needsMediaMetadata(item mediaLibraryItem) bool {
	if item.DeleteState == "deleted" || item.ContentState != "ready" || !isVideoPath(item.Path) || nonFeatureVideo(item) {
		return false
	}
	c := item.Catalog
	if c.ID == "" || c.Name == "" || (c.Kind != "movie" && c.Kind != "series") {
		return true
	}
	if c.Summary == "" || (len(c.Stars) == 0 && len(c.Director) == 0) || c.Poster == "" || item.PosterURL == "" {
		return true
	}
	baseID, _, _ := strings.Cut(c.ID, ":")
	if c.Kind == "series" && c.Episode > 0 && c.EpisodeName == "" && metadataIMDbID.MatchString(baseID) {
		return true
	}
	return false
}

func effectiveMediaNaming(item mediaLibraryItem) mediaOrganization {
	suggested := suggestMediaOrganization(item)
	if item.Organization != nil && item.Organization.Title != "" {
		out := *item.Organization
		if out.Year == 0 {
			out.Year = suggested.Year
		}
		if out.Category == "series" {
			if out.Season == 0 && suggested.Season > 0 {
				out.Season = suggested.Season
			}
			if out.Episode == 0 && suggested.Episode > 0 {
				out.Episode = suggested.Episode
			}
			if out.EpisodeTitle == "" {
				out.EpisodeTitle = suggested.EpisodeTitle
			}
		}
		return out
	}
	if strings.HasPrefix(item.Path, "Movies/") {
		parts := strings.Split(item.Path, "/")
		if len(parts) >= 2 {
			if title, year := splitSeriesTitleYear(parts[1]); title != "" && year > 0 {
				suggested.Category, suggested.Title, suggested.Year = "movie", title, year
			}
		}
	} else if strings.HasPrefix(item.Path, "TV/") || strings.HasPrefix(item.Path, "TV Series/") {
		parts := strings.Split(item.Path, "/")
		if len(parts) >= 2 {
			if title, year := splitSeriesTitleYear(parts[1]); title != "" {
				suggested.Category, suggested.Title = "series", title
				if suggested.Year == 0 {
					suggested.Year = year
				}
			}
		}
	}
	if item.LibraryCategory == "movie" || item.LibraryCategory == "series" {
		suggested.Category = item.LibraryCategory
	}
	return suggested
}

func autoMetadataEligible(item mediaLibraryItem) bool {
	if !needsMediaMetadata(item) {
		return false
	}
	if item.Catalog.ID != "" {
		return true
	}
	naming := effectiveMediaNaming(item)
	if strings.TrimSpace(naming.Title) == "" {
		return false
	}
	if naming.Category == "series" {
		return naming.Episode > 0
	}
	return naming.Year >= 1888 && naming.Year <= 2200
}

func seriesMetadataGroupKey(item mediaLibraryItem) string {
	naming := effectiveMediaNaming(item)
	if naming.Category != "series" {
		return ""
	}
	if item.LibraryGroup != "" {
		return item.DownloadDirectory + "|group|" + item.LibraryGroup
	}
	dir := path.Dir(item.Path)
	if organizationSeasonFolder.MatchString(path.Base(dir)) {
		dir = path.Dir(dir)
	}
	return item.DownloadDirectory + "|series|" + dir + "|" + normalizeMovieTitle(naming.Title)
}

func (m *mediaLibraryManager) backfillMissingMetadata(ctx context.Context) {
	if m == nil || m.server == nil {
		return
	}
	allowRemote := m.server.autoMetadataProvidersEnabled()
	downloadDir := m.server.engine.Config().DownloadDirectory
	now := time.Now()

	m.mu.Lock()
	var candidates []mediaLibraryItem
	for _, item := range m.items {
		if !autoMetadataEligible(item) {
			continue
		}
		if attempt, ok := m.metadataAttempts[item.ID]; ok && now.Before(attempt.nextAt) {
			continue
		}
		if !allowRemote && !m.hasLocalCatalogCandidate(item) {
			continue
		}
		candidates = append(candidates, item)
	}
	m.mu.Unlock()
	if len(candidates) == 0 {
		return
	}

	slices.SortFunc(candidates, func(a, b mediaLibraryItem) int {
		aStored := a.DownloadDirectory != downloadDir
		bStored := b.DownloadDirectory != downloadDir
		if aStored != bStored {
			if aStored {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})

	processedGroups := make(map[string]bool)
	for _, item := range candidates {
		if ctx.Err() != nil {
			return
		}
		if groupKey := seriesMetadataGroupKey(item); groupKey != "" && item.Catalog.ID == "" {
			if processedGroups[groupKey] {
				continue
			}
			processedGroups[groupKey] = true
			itemCtx, cancel := context.WithTimeout(ctx, mediaMetadataItemTimeout)
			_, _ = m.resolveAndSaveSeriesGroup(itemCtx, item.ID, groupKey, "", false, allowRemote)
			cancel()
			continue
		}
		itemCtx, cancel := context.WithTimeout(ctx, mediaMetadataItemTimeout)
		_, _ = m.resolveAndSaveSingleItem(itemCtx, item.ID, "", "", false, allowRemote)
		cancel()
	}
}

func (m *mediaLibraryManager) hasLocalCatalogCandidate(item mediaLibraryItem) bool {
	naming := effectiveMediaNaming(item)
	norm := normalizeMovieTitle(naming.Title)
	if norm == "" {
		return false
	}
	m.server.moviesMu.Lock()
	defer m.server.moviesMu.Unlock()
	for _, movie := range m.server.movies {
		if movie.ID == item.Catalog.ID || (normalizeMovieTitle(movie.Name) == norm && (naming.Year == 0 || absInt(movie.Year-naming.Year) <= 1)) {
			return true
		}
	}
	for _, show := range m.server.series {
		baseID, _, _ := strings.Cut(show.ID, ":")
		if show.ID == item.Catalog.ID || baseID == item.Catalog.ID || normalizeMovieTitle(show.Name) == norm {
			return true
		}
	}
	return false
}

func (m *mediaLibraryManager) recordMetadataAttemptLocked(id string, resolved, complete bool) {
	if m.metadataAttempts == nil {
		m.metadataAttempts = make(map[string]metadataAttempt)
	}
	prev := m.metadataAttempts[id]
	count := prev.count + 1
	var delay time.Duration
	switch {
	case complete:
		delete(m.metadataAttempts, id)
		return
	case resolved:
		delay = 6 * time.Hour
	case count == 1:
		delay = 5 * time.Minute
	case count == 2:
		delay = 30 * time.Minute
	default:
		delay = 6 * time.Hour
	}
	m.metadataAttempts[id] = metadataAttempt{count: count, nextAt: time.Now().Add(delay)}
}

func applyCatalogToItem(item *mediaLibraryItem, release movieRelease, posterURL string) bool {
	beforeCatalog := item.Catalog
	beforePoster := item.PosterURL
	merged := mergeMovieReleases(item.Catalog, release)
	nextPoster := item.PosterURL
	if posterURL != "" {
		nextPoster = posterURL
	}
	if merged.ID != "" && nextPoster != "" && merged.Poster == "" {
		merged.Poster = buildMoviePosterPath(merged.ID, merged.Kind)
	}
	changed := !reflect.DeepEqual(beforeCatalog, merged) || beforePoster != nextPoster
	if changed {
		item.Catalog = merged
		item.PosterURL = nextPoster
	}
	return changed
}

func mergeMovieReleases(existing, incoming movieRelease) movieRelease {
	if incoming.ID != "" && (existing.ID == "" || existing.ID != incoming.ID) {
		out := incoming
		if out.Name == "" {
			out.Name = existing.Name
		}
		if out.Year == 0 {
			out.Year = existing.Year
		}
		if out.Summary == "" {
			out.Summary = existing.Summary
		}
		if len(out.Genres) == 0 {
			out.Genres = existing.Genres
		}
		if len(out.Director) == 0 {
			out.Director = existing.Director
		}
		if len(out.Stars) == 0 {
			out.Stars = existing.Stars
		}
		if out.Rating == 0 {
			out.Rating = existing.Rating
		}
		if out.Runtime == 0 {
			out.Runtime = existing.Runtime
		}
		if out.Released == "" {
			out.Released = existing.Released
		}
		if out.Season == 0 {
			out.Season = existing.Season
		}
		if out.Episode == 0 {
			out.Episode = existing.Episode
		}
		if out.EpisodeName == "" {
			out.EpisodeName = existing.EpisodeName
		}
		if out.Poster == "" {
			out.Poster = existing.Poster
		}
		out.Metadata = out.Metadata || existing.Metadata || out.Summary != "" || len(out.Stars) > 0 || len(out.Director) > 0
		return out
	}
	out := existing
	if out.Kind == "" {
		out.Kind = incoming.Kind
	}
	if out.Name == "" {
		out.Name = incoming.Name
	}
	if out.Year == 0 {
		out.Year = incoming.Year
	}
	if out.Summary == "" {
		out.Summary = incoming.Summary
	}
	if len(out.Genres) == 0 {
		out.Genres = incoming.Genres
	}
	if len(out.Director) == 0 {
		out.Director = incoming.Director
	}
	if len(out.Stars) == 0 {
		out.Stars = incoming.Stars
	}
	if out.Rating == 0 {
		out.Rating = incoming.Rating
	}
	if out.Runtime == 0 {
		out.Runtime = incoming.Runtime
	}
	if out.Released == "" {
		out.Released = incoming.Released
	}
	if out.Season == 0 {
		out.Season = incoming.Season
	}
	if out.Episode == 0 {
		out.Episode = incoming.Episode
	}
	if out.EpisodeName == "" {
		out.EpisodeName = incoming.EpisodeName
	}
	if out.Poster == "" {
		out.Poster = incoming.Poster
	}
	out.Metadata = out.Metadata || incoming.Metadata || out.Summary != "" || len(out.Stars) > 0 || len(out.Director) > 0
	return out
}

func buildMoviePosterPath(id, kind string) string {
	if id == "" {
		return ""
	}
	q := url.Values{"id": {id}}
	if kind == "series" {
		q.Set("kind", "series")
	}
	return "/api/movies/poster?" + q.Encode()
}

func (m *mediaLibraryManager) resolveAndSaveSingleItem(
	ctx context.Context,
	id, explicitID, explicitKind string,
	force, allowRemote bool,
) (int, error) {
	m.mu.Lock()
	item, exists := m.items[id]
	m.mu.Unlock()
	if !exists || item.DeleteState == "deleted" {
		return 0, errors.New("media item not found")
	}
	release, posterURL, ok := m.server.resolveMediaItemCatalog(ctx, item, explicitID, explicitKind, force, allowRemote)
	m.mu.Lock()
	defer m.mu.Unlock()
	current, exists := m.items[id]
	if !exists || current.DeleteState == "deleted" {
		return 0, errors.New("media item not found")
	}
	if !ok {
		if !force {
			m.recordMetadataAttemptLocked(id, false, false)
		}
		return 0, nil
	}
	if explicitID != "" && current.Catalog.ID != "" && current.Catalog.ID != release.ID {
		current.Catalog = movieRelease{}
		current.PosterURL = ""
	}
	changed := applyCatalogToItem(&current, release, posterURL)
	complete := !needsMediaMetadata(current)
	m.recordMetadataAttemptLocked(id, true, complete)
	if !changed {
		return 0, nil
	}
	current.UpdatedAt = time.Now().UTC()
	m.items[id] = current
	m.reviewRevision++
	if err := m.saveLocked(); err != nil {
		log.Printf("Save backfilled media metadata for %s: %v", id, err)
		m.reconcileDirty = true
		return 0, err
	}
	return 1, nil
}

func (m *mediaLibraryManager) resolveAndSaveSeriesGroup(
	ctx context.Context,
	seedID, groupKey, explicitID string,
	force, allowRemote bool,
) (int, error) {
	m.mu.Lock()
	var groupItems []mediaLibraryItem
	for _, candidate := range m.items {
		if candidate.DeleteState != "deleted" && isVideoPath(candidate.Path) && !nonFeatureVideo(candidate) &&
			seriesMetadataGroupKey(candidate) == groupKey {
			groupItems = append(groupItems, candidate)
		}
	}
	m.mu.Unlock()
	if len(groupItems) == 0 {
		return m.resolveAndSaveSingleItem(ctx, seedID, explicitID, "series", force, allowRemote)
	}

	seriesMeta, ok := m.server.resolveSeriesGroupCatalog(ctx, groupItems, explicitID, force, allowRemote)
	m.mu.Lock()
	defer m.mu.Unlock()
	if !ok {
		if !force {
			for _, candidate := range groupItems {
				m.recordMetadataAttemptLocked(candidate.ID, false, false)
			}
		}
		return 0, nil
	}

	baseID, _, _ := strings.Cut(seriesMeta.release.ID, ":")
	updated := 0
	now := time.Now().UTC()
	for _, snapshotItem := range groupItems {
		current, exists := m.items[snapshotItem.ID]
		if !exists || current.DeleteState == "deleted" {
			continue
		}
		if explicitID == "" && !force && !needsMediaMetadata(current) {
			continue
		}
		naming := effectiveMediaNaming(current)
		epRelease := seriesMeta.release
		epRelease.Kind = "series"
		season, episode := naming.Season, naming.Episode
		if season == 0 && episode > 0 {
			season = 1
		}
		if episode > 0 {
			epRelease.Season, epRelease.Episode = season, episode
			epRelease.ID = fmt.Sprintf("%s:%d:%d", baseID, season, episode)
			if epTitle := seriesMeta.episodes[[2]int{season, episode}]; epTitle != "" {
				epRelease.EpisodeName = epTitle
			} else if naming.EpisodeTitle != "" {
				epRelease.EpisodeName = naming.EpisodeTitle
			}
		} else {
			epRelease.ID = baseID
		}
		if seriesMeta.posterURL != "" {
			epRelease.Poster = buildMoviePosterPath(epRelease.ID, "series")
		}
		if explicitID != "" && current.Catalog.ID != "" {
			curBase, _, _ := strings.Cut(current.Catalog.ID, ":")
			if curBase != baseID {
				current.Catalog = movieRelease{}
				current.PosterURL = ""
			}
		}
		changed := applyCatalogToItem(&current, epRelease, seriesMeta.posterURL)
		m.recordMetadataAttemptLocked(current.ID, true, !needsMediaMetadata(current))
		if changed {
			current.UpdatedAt = now
			m.items[current.ID] = current
			updated++
		}
	}
	if updated > 0 {
		m.reviewRevision++
		if err := m.saveLocked(); err != nil {
			log.Printf("Save backfilled series metadata for %s: %v", groupKey, err)
			m.reconcileDirty = true
			return 0, err
		}
	}
	return updated, nil
}

func (s *Server) resolveMediaItemCatalog(
	ctx context.Context,
	item mediaLibraryItem,
	explicitID, explicitKind string,
	force, allowRemote bool,
) (movieRelease, string, bool) {
	naming := effectiveMediaNaming(item)
	targetKind := explicitKind
	if targetKind != "movie" && targetKind != "series" {
		if item.Catalog.Kind == "movie" || item.Catalog.Kind == "series" {
			targetKind = item.Catalog.Kind
		} else if naming.Category == "series" {
			targetKind = "series"
		} else {
			targetKind = "movie"
		}
	}

	targetID := strings.TrimSpace(explicitID)
	if targetID == "" && item.Catalog.ID != "" {
		targetID = item.Catalog.ID
	}
	if targetID != "" {
		baseID, _, _ := strings.Cut(targetID, ":")
		if targetKind == "series" {
			meta, ok := s.fetchFullSeriesByID(ctx, baseID, allowRemote)
			if !ok {
				return movieRelease{}, "", false
			}
			epRelease := meta.release
			season, episode := naming.Season, naming.Episode
			if episode == 0 {
				stem := strings.TrimSuffix(item.FileName, path.Ext(item.FileName))
				if pm := organizationPart.FindStringSubmatch(stem); len(pm) >= 2 {
					if pNum, err := strconv.Atoi(pm[1]); err == nil && pNum > 0 {
						season, episode = 1, pNum
					}
				}
			}
			if item.Catalog.Episode > 0 && explicitID == "" {
				season, episode = item.Catalog.Season, item.Catalog.Episode
			}
			if episode > 0 {
				if season == 0 {
					season = 1
				}
				epRelease.Season, epRelease.Episode = season, episode
				epRelease.ID = fmt.Sprintf("%s:%d:%d", baseID, season, episode)
				if epTitle := meta.episodes[[2]int{season, episode}]; epTitle != "" {
					epRelease.EpisodeName = epTitle
				} else if naming.EpisodeTitle != "" {
					epRelease.EpisodeName = naming.EpisodeTitle
				}
			} else {
				epRelease.ID = baseID
			}
			posterURL := meta.posterURL
			if posterURL == "" {
				posterURL = item.PosterURL
			}
			if posterURL != "" {
				epRelease.Poster = buildMoviePosterPath(epRelease.ID, "series")
			}
			return epRelease, posterURL, true
		}
		release, posterURL, ok := s.fetchFullMovieByID(ctx, baseID, allowRemote)
		if !ok {
			return movieRelease{}, "", false
		}
		if posterURL == "" {
			posterURL = item.PosterURL
		}
		if posterURL != "" {
			release.Poster = buildMoviePosterPath(release.ID, "movie")
		}
		return release, posterURL, true
	}

	if targetKind == "series" {
		meta, ok := s.resolveSeriesGroupCatalog(ctx, []mediaLibraryItem{item}, "", force, allowRemote)
		if !ok {
			return movieRelease{}, "", false
		}
		baseID, _, _ := strings.Cut(meta.release.ID, ":")
		epRelease := meta.release
		season, episode := naming.Season, naming.Episode
		if episode > 0 {
			if season == 0 {
				season = 1
			}
			epRelease.Season, epRelease.Episode = season, episode
			epRelease.ID = fmt.Sprintf("%s:%d:%d", baseID, season, episode)
			if epTitle := meta.episodes[[2]int{season, episode}]; epTitle != "" {
				epRelease.EpisodeName = epTitle
			} else if naming.EpisodeTitle != "" {
				epRelease.EpisodeName = naming.EpisodeTitle
			}
		} else {
			epRelease.ID = baseID
		}
		if meta.posterURL != "" {
			epRelease.Poster = buildMoviePosterPath(epRelease.ID, "series")
		}
		return epRelease, meta.posterURL, true
	}

	stem := strings.TrimSuffix(item.FileName, path.Ext(item.FileName))
	partMatch := organizationPart.FindStringSubmatch(stem)
	partNumber := 0
	if len(partMatch) >= 2 {
		partNumber, _ = strconv.Atoi(partMatch[1])
	}

	// Multi-part documentaries/miniseries (e.g. "the.vietnam.war.2017.part01") are often indexed as series.
	if partNumber == 0 {
		if release, posterURL, ok := s.matchMovieByTitleYear(ctx, naming.Title, naming.Year, force, allowRemote); ok {
			return release, posterURL, true
		}
	}
	if naming.Year > 0 {
		if meta, ok := s.matchSeriesByTitleYear(ctx, naming.Title, naming.Year, nil, true, allowRemote); ok {
			baseID, _, _ := strings.Cut(meta.release.ID, ":")
			epRelease := meta.release
			epRelease.Kind = "series"
			if partNumber > 0 {
				epRelease.Season, epRelease.Episode = 1, partNumber
				epRelease.ID = fmt.Sprintf("%s:1:%d", baseID, partNumber)
				if epTitle := meta.episodes[[2]int{1, partNumber}]; epTitle != "" {
					epRelease.EpisodeName = epTitle
				}
			} else {
				epRelease.ID = baseID
			}
			if meta.posterURL != "" {
				epRelease.Poster = buildMoviePosterPath(epRelease.ID, "series")
			}
			return epRelease, meta.posterURL, true
		}
	}
	if partNumber > 0 {
		if release, posterURL, ok := s.matchMovieByTitleYear(ctx, naming.Title, naming.Year, force, allowRemote); ok {
			return release, posterURL, true
		}
	}
	return movieRelease{}, "", false
}

func (s *Server) resolveSeriesGroupCatalog(
	ctx context.Context,
	items []mediaLibraryItem,
	explicitID string,
	force, allowRemote bool,
) (resolvedSeriesMeta, bool) {
	if explicitID != "" {
		baseID, _, _ := strings.Cut(strings.TrimSpace(explicitID), ":")
		return s.fetchFullSeriesByID(ctx, baseID, allowRemote)
	}
	if len(items) == 0 {
		return resolvedSeriesMeta{}, false
	}
	naming := effectiveMediaNaming(items[0])
	var hints []seriesEpisodeMeta
	for _, it := range items {
		n := effectiveMediaNaming(it)
		if n.Title != "" && naming.Title == "" {
			naming.Title = n.Title
		}
		if n.Year > 0 && naming.Year == 0 {
			naming.Year = n.Year
		}
		if n.Episode > 0 && n.EpisodeTitle != "" {
			season := n.Season
			if season == 0 {
				season = 1
			}
			hints = append(hints, seriesEpisodeMeta{Season: season, Episode: n.Episode, Title: n.EpisodeTitle})
		}
	}
	return s.matchSeriesByTitleYear(ctx, naming.Title, naming.Year, hints, false, allowRemote)
}

func metadataTitleQueries(rawTitle string) []string {
	title := strings.TrimSpace(rawTitle)
	if title == "" {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	add := func(v string) {
		v = strings.Join(strings.Fields(strings.TrimSpace(v)), " ")
		if v == "" {
			return
		}
		key := strings.ToLower(v)
		if !seen[key] {
			seen[key] = true
			out = append(out, v)
		}
	}
	add(title)
	cleaned := strings.NewReplacer("-", " ", ":", " ", "—", " ", "–", " ").Replace(title)
	add(cleaned)

	var cjk, latin strings.Builder
	for _, r := range title {
		switch {
		case unicode.Is(unicode.Han, r):
			cjk.WriteRune(r)
		case r <= unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) || r == '\'' || r == '-'):
			latin.WriteRune(r)
		default:
			cjk.WriteRune(' ')
			latin.WriteRune(' ')
		}
	}
	if cjkText := strings.TrimSpace(cjk.String()); cjkText != "" && latin.Len() > 0 {
		add(latin.String())
		add(cjkText)
	}
	return out
}

func titleMatchesQuery(candidateName string, queryNorms []string) bool {
	norm := normalizeMovieTitle(candidateName)
	if norm != "" && slices.Contains(queryNorms, norm) {
		return true
	}
	trimmed := strings.TrimSpace(candidateName)
	for _, q := range queryNorms {
		if q != "" && strings.EqualFold(trimmed, q) {
			return true
		}
	}
	return false
}

func queryMatchKeys(queries []string) []string {
	var keys []string
	for _, q := range queries {
		if norm := normalizeMovieTitle(q); norm != "" && !slices.Contains(keys, norm) {
			keys = append(keys, norm)
		}
		cjk := compactCJKKey(q)
		if cjk != "" && !slices.Contains(keys, cjk) {
			keys = append(keys, cjk)
		}
	}
	return keys
}

func compactCJKKey(value string) string {
	var b strings.Builder
	for _, r := range value {
		if unicode.Is(unicode.Han, r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	if hasChineseText(b.String()) {
		return b.String()
	}
	return ""
}

func candidateMatchesTitleKeys(name string, keys []string) bool {
	if norm := normalizeMovieTitle(name); norm != "" && slices.Contains(keys, norm) {
		return true
	}
	if cjk := compactCJKKey(name); cjk != "" && slices.Contains(keys, cjk) {
		return true
	}
	return false
}

func (s *Server) matchMovieByTitleYear(
	ctx context.Context,
	title string,
	year int,
	allowYearless, allowRemote bool,
) (movieRelease, string, bool) {
	queries := metadataTitleQueries(title)
	keys := queryMatchKeys(queries)
	if len(keys) == 0 || (year == 0 && !allowYearless) {
		return movieRelease{}, "", false
	}

	s.moviesMu.Lock()
	for _, movie := range s.movies {
		if candidateMatchesTitleKeys(movie.Name, keys) && (year == 0 || absInt(movie.Year-year) <= 1) {
			found := movie
			posterURL := movie.posterURL
			s.moviesMu.Unlock()
			if allowRemote && (found.Summary == "" || (len(found.Stars) == 0 && len(found.Director) == 0)) {
				if full, pURL, ok := s.fetchFullMovieByID(ctx, found.ID, true); ok {
					found = mergeMovieReleases(found, full)
					if posterURL == "" {
						posterURL = pURL
					}
				}
			}
			if posterURL != "" && found.Poster == "" {
				found.Poster = buildMoviePosterPath(found.ID, "movie")
			}
			return found, posterURL, true
		}
	}
	s.moviesMu.Unlock()

	if !allowRemote {
		return movieRelease{}, "", false
	}

	candidates := s.searchMetadataCandidates(ctx, queries, "movie", year, true)
	var bestID string
	bestScore := -1
	for _, c := range candidates {
		if !candidateMatchesTitleKeys(c.Name, keys) {
			continue
		}
		if year > 0 && c.Year > 0 && absInt(c.Year-year) > 1 {
			continue
		}
		score := 10
		if year > 0 && c.Year == year {
			score += 20
		} else if year > 0 && c.Year > 0 && absInt(c.Year-year) == 1 {
			score += 10
		}
		if metadataIMDbID.MatchString(c.ID) {
			score += 5
		}
		if score > bestScore {
			bestScore = score
			bestID = c.ID
		}
	}
	if bestID == "" {
		return movieRelease{}, "", false
	}
	return s.fetchFullMovieByID(ctx, bestID, true)
}

func (s *Server) matchSeriesByTitleYear(
	ctx context.Context,
	title string,
	year int,
	hints []seriesEpisodeMeta,
	requireExactYear, allowRemote bool,
) (resolvedSeriesMeta, bool) {
	queries := metadataTitleQueries(title)
	keys := queryMatchKeys(queries)
	if len(keys) == 0 {
		return resolvedSeriesMeta{}, false
	}

	s.moviesMu.Lock()
	for _, show := range s.series {
		baseID, _, _ := strings.Cut(show.ID, ":")
		if baseID != "" && candidateMatchesTitleKeys(show.Name, keys) && (year == 0 || (!requireExactYear && absInt(show.Year-year) <= 1) || show.Year == year) {
			s.moviesMu.Unlock()
			if allowRemote {
				if full, ok := s.fetchFullSeriesByID(ctx, baseID, true); ok {
					return full, true
				}
			}
			cp := show
			cp.ID = baseID
			return resolvedSeriesMeta{release: cp, posterURL: show.posterURL}, true
		}
	}
	s.moviesMu.Unlock()

	if !allowRemote {
		return resolvedSeriesMeta{}, false
	}

	candidates := s.searchMetadataCandidates(ctx, queries, "series", year, true)
	var matching []mediaMetadataCandidate
	for _, c := range candidates {
		if !candidateMatchesTitleKeys(c.Name, keys) {
			continue
		}
		if requireExactYear && (year == 0 || c.Year != year) {
			continue
		}
		if year > 0 && c.Year > 0 && absInt(c.Year-year) > 1 {
			continue
		}
		matching = append(matching, c)
	}
	if len(matching) == 0 {
		return resolvedSeriesMeta{}, false
	}

	if len(matching) > 1 && year == 0 && len(hints) > 0 {
		bestIdx := -1
		bestEpMatches := 0
		var bestMeta resolvedSeriesMeta
		limit := min(len(matching), 4)
		for i := range limit {
			meta, ok := s.fetchFullSeriesByID(ctx, matching[i].ID, true)
			if !ok {
				continue
			}
			epMatches := 0
			for _, h := range hints {
				wantNorm := normalizeMovieTitle(h.Title)
				if gotTitle := meta.episodes[[2]int{h.Season, h.Episode}]; gotTitle != "" && wantNorm != "" {
					gotNorm := normalizeMovieTitle(gotTitle)
					if gotNorm == wantNorm || strings.Contains(gotNorm, wantNorm) || strings.Contains(wantNorm, gotNorm) {
						epMatches++
					}
				}
			}
			if epMatches > bestEpMatches {
				bestEpMatches = epMatches
				bestIdx = i
				bestMeta = meta
			}
		}
		if bestIdx >= 0 && bestEpMatches > 0 {
			return bestMeta, true
		}
	}

	slices.SortStableFunc(matching, func(a, b mediaMetadataCandidate) int {
		score := func(c mediaMetadataCandidate) int {
			sc := 0
			if year > 0 && c.Year == year {
				sc += 20
			} else if year > 0 && c.Year > 0 && absInt(c.Year-year) == 1 {
				sc += 10
			}
			if metadataIMDbID.MatchString(c.ID) {
				sc += 5
			}
			return sc
		}
		return cmp.Compare(score(b), score(a))
	})
	return s.fetchFullSeriesByID(ctx, matching[0].ID, true)
}

func (s *Server) fetchFullMovieByID(ctx context.Context, id string, allowRemote bool) (movieRelease, string, bool) {
	baseID, _, _ := strings.Cut(strings.TrimSpace(id), ":")
	var out movieRelease
	var posterURL string

	s.moviesMu.Lock()
	for _, m := range s.movies {
		if m.ID == baseID {
			out = m
			posterURL = m.posterURL
			break
		}
	}
	s.moviesMu.Unlock()

	if !allowRemote {
		return out, posterURL, out.ID != "" && out.Name != ""
	}

	if metadataDoubanID.MatchString(baseID) {
		return s.fetchDoubanReleaseByID(ctx, strings.TrimPrefix(baseID, "db"), "movie")
	}
	if !metadataIMDbID.MatchString(baseID) {
		return movieRelease{}, "", false
	}

	out.ID, out.Kind = baseID, "movie"
	if meta, pURL, ok := s.fetchCinemetaMovieMeta(ctx, baseID); ok {
		out = mergeMovieReleases(out, meta)
		if posterURL == "" {
			posterURL = pURL
		}
	}
	if key := s.tmdbAPIKey(); key != "" && (out.Name == "" || out.Summary == "" || len(out.Stars) == 0 || posterURL == "") {
		var tmdbRelease movieRelease
		tmdbRelease.ID, tmdbRelease.Kind = baseID, "movie"
		if s.enrichFromTMDBByIMDb(ctx, &tmdbRelease, baseID, "movie", key) {
			out = mergeMovieReleases(out, tmdbRelease)
			if posterURL == "" && tmdbRelease.posterURL != "" {
				posterURL = tmdbRelease.posterURL
			}
		}
	}
	if key := s.omdbAPIKey(); key != "" && (out.Name == "" || out.Summary == "" || len(out.Stars) == 0 || out.Rating == 0 || posterURL == "") {
		var omdbRelease movieRelease
		omdbRelease.ID, omdbRelease.Kind = baseID, "movie"
		if s.enrichFromOMDbByIMDb(ctx, &omdbRelease, baseID, key) {
			out = mergeMovieReleases(out, omdbRelease)
			if posterURL == "" && omdbRelease.posterURL != "" {
				posterURL = omdbRelease.posterURL
			}
		}
	}
	if s.publicMetadataFallback && (out.Name == "" || out.Summary == "" || (len(out.Stars) == 0 && len(out.Director) == 0) || posterURL == "") {
		if dbRel, dbPoster, ok := s.fetchDoubanReleaseByIMDb(ctx, baseID, "movie"); ok {
			out = mergeMovieReleases(out, dbRel)
			if posterURL == "" {
				posterURL = dbPoster
			}
		}
	}
	if out.Name == "" {
		return movieRelease{}, "", false
	}
	out.ID, out.Kind = baseID, "movie"
	out.Metadata = out.Summary != "" || len(out.Stars) > 0 || len(out.Director) > 0
	if posterURL != "" {
		out.Poster = buildMoviePosterPath(out.ID, "movie")
	} else {
		ensureIMDbPosterPath(&out, "movie")
	}
	return out, posterURL, true
}

func (s *Server) fetchFullSeriesByID(ctx context.Context, id string, allowRemote bool) (resolvedSeriesMeta, bool) {
	baseID, _, _ := strings.Cut(strings.TrimSpace(id), ":")
	var out movieRelease
	var posterURL string
	episodes := make(map[[2]int]string)

	s.moviesMu.Lock()
	for _, show := range s.series {
		b, _, _ := strings.Cut(show.ID, ":")
		if b == baseID {
			if out.Name == "" {
				out = show
				out.ID = baseID
				posterURL = show.posterURL
			}
			if show.Episode > 0 && show.EpisodeName != "" {
				episodes[[2]int{show.Season, show.Episode}] = show.EpisodeName
			}
		}
	}
	s.moviesMu.Unlock()

	if !allowRemote {
		out.ID, out.Kind = baseID, "series"
		return resolvedSeriesMeta{release: out, posterURL: posterURL, episodes: episodes}, out.Name != ""
	}

	if metadataDoubanID.MatchString(baseID) {
		rel, pURL, ok := s.fetchDoubanReleaseByID(ctx, strings.TrimPrefix(baseID, "db"), "series")
		if !ok {
			return resolvedSeriesMeta{}, false
		}
		return resolvedSeriesMeta{release: rel, posterURL: pURL, episodes: episodes}, true
	}
	if !metadataIMDbID.MatchString(baseID) {
		return resolvedSeriesMeta{}, false
	}

	out.ID, out.Kind = baseID, "series"
	if meta, pURL, eps, ok := s.fetchCinemetaSeriesMeta(ctx, baseID); ok {
		out = mergeMovieReleases(out, meta)
		if posterURL == "" {
			posterURL = pURL
		}
		for k, v := range eps {
			episodes[k] = v
		}
	}
	if key := s.tmdbAPIKey(); key != "" && (out.Name == "" || out.Summary == "" || len(out.Stars) == 0 || posterURL == "") {
		var tmdbRelease movieRelease
		tmdbRelease.ID, tmdbRelease.Kind = baseID, "series"
		if s.enrichFromTMDBByIMDb(ctx, &tmdbRelease, baseID, "series", key) {
			out = mergeMovieReleases(out, tmdbRelease)
			if posterURL == "" && tmdbRelease.posterURL != "" {
				posterURL = tmdbRelease.posterURL
			}
		}
	}
	if key := s.omdbAPIKey(); key != "" && (out.Name == "" || out.Summary == "" || len(out.Stars) == 0 || out.Rating == 0 || posterURL == "") {
		var omdbRelease movieRelease
		omdbRelease.ID, omdbRelease.Kind = baseID, "series"
		if s.enrichFromOMDbByIMDb(ctx, &omdbRelease, baseID, key) {
			out = mergeMovieReleases(out, omdbRelease)
			if posterURL == "" && omdbRelease.posterURL != "" {
				posterURL = omdbRelease.posterURL
			}
		}
	}
	if s.publicMetadataFallback && (out.Name == "" || out.Summary == "" || posterURL == "") {
		var tvmazeRelease movieRelease
		tvmazeRelease.ID, tvmazeRelease.Kind = baseID, "series"
		if s.enrichFromTVmaze(ctx, &tvmazeRelease, baseID) {
			out = mergeMovieReleases(out, tvmazeRelease)
			if posterURL == "" && tvmazeRelease.posterURL != "" {
				posterURL = tvmazeRelease.posterURL
			}
		}
	}
	if s.publicMetadataFallback && (out.Name == "" || out.Summary == "" || (len(out.Stars) == 0 && len(out.Director) == 0) || posterURL == "") {
		if dbRel, dbPoster, ok := s.fetchDoubanReleaseByIMDb(ctx, baseID, "series"); ok {
			out = mergeMovieReleases(out, dbRel)
			if posterURL == "" {
				posterURL = dbPoster
			}
		}
	}
	if out.Name == "" {
		return resolvedSeriesMeta{}, false
	}
	out.ID, out.Kind = baseID, "series"
	out.Metadata = out.Summary != "" || len(out.Stars) > 0 || len(out.Director) > 0
	if posterURL != "" {
		out.Poster = buildMoviePosterPath(out.ID, "series")
	} else {
		ensureIMDbPosterPath(&out, "series")
	}
	return resolvedSeriesMeta{release: out, posterURL: posterURL, episodes: episodes}, true
}

type cinemetaMetaEntry struct {
	ID          string          `json:"id"`
	IMDBID      string          `json:"imdb_id"`
	Name        string          `json:"name"`
	ReleaseInfo string          `json:"releaseInfo"`
	Year        json.RawMessage `json:"year"`
	Description string          `json:"description"`
	Genres      []string        `json:"genres"`
	Genre       []string        `json:"genre"`
	Director    []string        `json:"director"`
	Cast        []string        `json:"cast"`
	Runtime     string          `json:"runtime"`
	IMDBRating  string          `json:"imdbRating"`
	Poster      string          `json:"poster"`
	Released    string          `json:"released"`
}

func (m cinemetaMetaEntry) canonicalIMDb() string {
	if id := canonicalCatalogIMDb(m.IMDBID); id != "" {
		return id
	}
	return canonicalCatalogIMDb(m.ID)
}

func (m cinemetaMetaEntry) allGenres() []string {
	if len(m.Genres) > 0 {
		return m.Genres
	}
	return m.Genre
}

func parseCinemetaYear(releaseInfo string, rawYear json.RawMessage) int {
	for _, candidate := range []string{releaseInfo, strings.Trim(string(rawYear), `"`)} {
		candidate = strings.TrimSpace(candidate)
		if len(candidate) >= 4 {
			if y, err := strconv.Atoi(candidate[:4]); err == nil && y >= 1888 && y <= 2200 {
				return y
			}
		}
	}
	return 0
}

func parseCinemetaMinutes(runtime string) int {
	if m := doubanDurationMinutes.FindStringSubmatch(runtime); len(m) >= 2 {
		if v, err := strconv.Atoi(m[1]); err == nil && v > 0 {
			return v
		}
	}
	return 0
}

func (s *Server) fetchCinemetaMovieMeta(ctx context.Context, imdb string) (movieRelease, string, bool) {
	metaURL := "https://v3-cinemeta.strem.io/meta/movie/" + url.PathEscape(imdb) + ".json"
	data, err := s.fetchProviderBytes(ctx, metaURL, 2<<20, cinemetaAllowedHosts...)
	if err != nil {
		return movieRelease{}, "", false
	}
	var payload struct {
		Meta cinemetaMetaEntry `json:"meta"`
	}
	if json.Unmarshal(data, &payload) != nil || payload.Meta.canonicalIMDb() != imdb || strings.TrimSpace(payload.Meta.Name) == "" {
		return movieRelease{}, "", false
	}
	m := payload.Meta
	rel := movieRelease{
		ID:       imdb,
		Name:     boundedSearchValue(m.Name, 300),
		Year:     parseCinemetaYear(m.ReleaseInfo, m.Year),
		Kind:     "movie",
		Summary:  boundedSearchValue(m.Description, 2000),
		Genres:   boundedMovieValues(m.allGenres(), 6),
		Director: boundedMovieValues(m.Director, 4),
		Stars:    boundedMovieValues(m.Cast, 5),
		Runtime:  parseCinemetaMinutes(m.Runtime),
	}
	if rating, err := strconv.ParseFloat(strings.TrimSpace(m.IMDBRating), 64); err == nil && rating > 0 {
		rel.Rating = rating
	}
	if released := parseMovieTime(m.Released); !released.IsZero() {
		rel.Released = released.Format(time.RFC3339)
	}
	posterURL := ""
	if exactProviderURL(m.Poster, "images.metahub.space", "live.metahub.space", "image.tmdb.org", "m.media-amazon.com") {
		posterURL = m.Poster
	}
	rel.Metadata = rel.Summary != "" || len(rel.Stars) > 0 || len(rel.Director) > 0
	return rel, posterURL, true
}

func (s *Server) fetchCinemetaSeriesMeta(ctx context.Context, imdb string) (movieRelease, string, map[[2]int]string, bool) {
	metaURL := "https://v3-cinemeta.strem.io/meta/series/" + url.PathEscape(imdb) + ".json"
	data, err := s.fetchProviderBytes(ctx, metaURL, 4<<20, cinemetaAllowedHosts...)
	if err != nil {
		return movieRelease{}, "", nil, false
	}
	var payload struct {
		Meta struct {
			cinemetaMetaEntry
			Videos []struct {
				Season  int    `json:"season"`
				Episode int    `json:"episode"`
				Number  int    `json:"number"`
				Name    string `json:"name"`
				Title   string `json:"title"`
			} `json:"videos"`
		} `json:"meta"`
	}
	if json.Unmarshal(data, &payload) != nil || payload.Meta.canonicalIMDb() != imdb || strings.TrimSpace(payload.Meta.Name) == "" {
		return movieRelease{}, "", nil, false
	}
	m := payload.Meta
	rel := movieRelease{
		ID:       imdb,
		Name:     boundedSearchValue(m.Name, 300),
		Year:     parseCinemetaYear(m.ReleaseInfo, m.Year),
		Kind:     "series",
		Summary:  boundedSearchValue(m.Description, 2000),
		Genres:   boundedMovieValues(m.allGenres(), 6),
		Director: boundedMovieValues(m.Director, 4),
		Stars:    boundedMovieValues(m.Cast, 5),
		Runtime:  parseCinemetaMinutes(m.Runtime),
	}
	if rating, err := strconv.ParseFloat(strings.TrimSpace(m.IMDBRating), 64); err == nil && rating > 0 {
		rel.Rating = rating
	}
	posterURL := ""
	if exactProviderURL(m.Poster, "images.metahub.space", "live.metahub.space", "image.tmdb.org", "m.media-amazon.com") {
		posterURL = m.Poster
	}
	eps := make(map[[2]int]string, len(m.Videos))
	for _, v := range m.Videos {
		epNum := v.Episode
		if epNum == 0 {
			epNum = v.Number
		}
		epTitle := strings.TrimSpace(v.Name)
		if epTitle == "" {
			epTitle = strings.TrimSpace(v.Title)
		}
		if v.Season >= 0 && epNum > 0 && epTitle != "" {
			eps[[2]int{v.Season, epNum}] = boundedSearchValue(epTitle, 300)
		}
	}
	rel.Metadata = rel.Summary != "" || len(rel.Stars) > 0 || len(rel.Director) > 0
	return rel, posterURL, eps, true
}

func (s *Server) fetchDoubanReleaseByIMDb(ctx context.Context, imdb, kind string) (movieRelease, string, bool) {
	searchURL := "https://m.douban.com/rexxar/api/v2/search?q=" + url.QueryEscape(imdb)
	data, err := s.fetchProviderBytes(ctx, searchURL, maxSearchResponseBytes, "m.douban.com")
	if err != nil {
		return movieRelease{}, "", false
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
	if json.Unmarshal(data, &payload) != nil {
		return movieRelease{}, "", false
	}
	wantType := "movie"
	if kind == "series" {
		wantType = "tv"
	}
	var matches []struct{ id, t string }
	for _, item := range payload.Subjects.Items {
		targetID := strings.TrimSpace(item.TargetID)
		if targetID == "" {
			targetID = strings.TrimSpace(item.Target.ID)
		}
		if (item.TargetType == "movie" || item.TargetType == "tv") && metadataDoubanID.MatchString("db"+targetID) {
			if item.TargetType == wantType || len(payload.Subjects.Items) == 1 {
				matches = append(matches, struct{ id, t string }{targetID, item.TargetType})
			}
		}
	}
	if len(matches) != 1 {
		return movieRelease{}, "", false
	}
	rel, posterURL, ok := s.fetchDoubanReleaseWithType(ctx, matches[0].id, matches[0].t, kind)
	if !ok {
		return movieRelease{}, "", false
	}
	rel.ID = imdb
	return rel, posterURL, true
}

func (s *Server) fetchDoubanReleaseByID(ctx context.Context, subjectID, kind string) (movieRelease, string, bool) {
	types := []string{"movie", "tv"}
	if kind == "series" {
		types = []string{"tv", "movie"}
	}
	for _, t := range types {
		if rel, posterURL, ok := s.fetchDoubanReleaseWithType(ctx, subjectID, t, kind); ok {
			return rel, posterURL, true
		}
	}
	return movieRelease{}, "", false
}

func (s *Server) fetchDoubanReleaseWithType(ctx context.Context, subjectID, targetType, kind string) (movieRelease, string, bool) {
	detail, err := s.fetchDoubanSubjectDetail(ctx, subjectID, targetType)
	if err != nil {
		return movieRelease{}, "", false
	}
	year, _ := strconv.Atoi(strings.TrimSpace(detail.Year))
	name := strings.TrimSpace(detail.Title)
	for _, aka := range detail.AKA {
		trimmed := strings.TrimSpace(aka)
		if trimmed != "" && !hasChineseText(trimmed) {
			name = trimmed
			break
		}
	}
	if name == "" {
		return movieRelease{}, "", false
	}
	var directors, stars []string
	for _, d := range detail.Directors {
		if n := strings.TrimSpace(d.Name); n != "" {
			directors = append(directors, n)
			if len(directors) == 4 {
				break
			}
		}
	}
	for _, a := range detail.Actors {
		if n := strings.TrimSpace(a.Name); n != "" {
			stars = append(stars, n)
			if len(stars) == 5 {
				break
			}
		}
	}
	runtime := 0
	for _, dur := range detail.Durations {
		if m := doubanDurationMinutes.FindStringSubmatch(dur); len(m) >= 2 {
			runtime, _ = strconv.Atoi(m[1])
			if runtime > 0 {
				break
			}
		}
	}
	posterURL := ""
	for _, candidateURL := range []string{detail.Pic.Large, detail.Pic.Normal} {
		if exactProviderURL(candidateURL, doubanPosterHosts...) {
			posterURL = candidateURL
			break
		}
	}
	effectiveKind := kind
	if effectiveKind != "movie" && effectiveKind != "series" {
		if targetType == "tv" || detail.Type == "tv" || detail.Subtype == "tv" {
			effectiveKind = "series"
		} else {
			effectiveKind = "movie"
		}
	}
	rel := movieRelease{
		ID:       "db" + subjectID,
		Name:     boundedSearchValue(name, 300),
		Year:     year,
		Kind:     effectiveKind,
		Summary:  boundedSearchValue(strings.TrimSpace(detail.Intro), 2000),
		Genres:   boundedMovieValues(detail.Genres, 6),
		Director: directors,
		Stars:    stars,
		Rating:   detail.Rating.Value,
		Runtime:  runtime,
		Metadata: detail.Intro != "" || len(stars) > 0 || len(directors) > 0,
	}
	if posterURL != "" {
		rel.Poster = buildMoviePosterPath(rel.ID, rel.Kind)
	}
	return rel, posterURL, true
}

func (s *Server) searchMetadataCandidates(
	ctx context.Context,
	queries []string,
	kind string,
	year int,
	autoMode bool,
) []mediaMetadataCandidate {
	seen := make(map[string]bool)
	var results []mediaMetadataCandidate
	add := func(c mediaMetadataCandidate) {
		if c.ID == "" || c.Name == "" || (c.Kind != "movie" && c.Kind != "series") {
			return
		}
		key := c.Kind + ":" + c.ID
		if seen[key] {
			return
		}
		seen[key] = true
		results = append(results, c)
	}

	kinds := []string{"movie", "series"}
	if kind == "movie" || kind == "series" {
		kinds = []string{kind}
	}

	// 1. Direct ID lookup if user entered tt... or db...
	for _, q := range queries {
		trimmed := strings.TrimSpace(q)
		base, _, _ := strings.Cut(trimmed, ":")
		if metadataIMDbID.MatchString(base) || metadataDoubanID.MatchString(base) {
			for _, k := range kinds {
				if k == "series" {
					if meta, ok := s.fetchFullSeriesByID(ctx, base, true); ok {
						add(candidateFromRelease(meta.release, meta.posterURL, "Catalog"))
					}
				} else if rel, pURL, ok := s.fetchFullMovieByID(ctx, base, true); ok {
					add(candidateFromRelease(rel, pURL, "Catalog"))
				}
			}
		}
	}

	// 2. Local catalog
	qKeys := queryMatchKeys(queries)
	s.moviesMu.Lock()
	if slices.Contains(kinds, "movie") {
		for _, m := range s.movies {
			if candidateMatchesTitleKeys(m.Name, qKeys) || (!autoMode && strings.Contains(strings.ToLower(m.Name), strings.ToLower(queries[0]))) {
				add(candidateFromRelease(m, m.posterURL, "Local"))
			}
		}
	}
	if slices.Contains(kinds, "series") {
		for _, show := range s.series {
			baseID, _, _ := strings.Cut(show.ID, ":")
			if baseID != "" && (candidateMatchesTitleKeys(show.Name, qKeys) || (!autoMode && strings.Contains(strings.ToLower(show.Name), strings.ToLower(queries[0])))) {
				cp := show
				cp.ID = baseID
				add(candidateFromRelease(cp, show.posterURL, "Local"))
			}
		}
	}
	s.moviesMu.Unlock()

	// 3. Cinemeta search
	for _, q := range queries {
		if hasChineseText(q) {
			continue
		}
		for _, k := range kinds {
			searchURL := "https://v3-cinemeta.strem.io/catalog/" + k + "/top/search=" + url.QueryEscape(q) + ".json"
			data, err := s.fetchProviderBytes(ctx, searchURL, maxSearchResponseBytes, cinemetaAllowedHosts...)
			if err != nil {
				continue
			}
			var payload struct {
				Metas []cinemetaMetaEntry `json:"metas"`
			}
			if json.Unmarshal(data, &payload) != nil {
				continue
			}
			for _, meta := range payload.Metas {
				imdb := meta.canonicalIMDb()
				if imdb == "" || strings.TrimSpace(meta.Name) == "" {
					continue
				}
				pURL := ""
				if exactProviderURL(meta.Poster, "images.metahub.space", "live.metahub.space", "image.tmdb.org", "m.media-amazon.com") {
					pURL = meta.Poster
				}
				rating, _ := strconv.ParseFloat(strings.TrimSpace(meta.IMDBRating), 64)
				add(mediaMetadataCandidate{
					ID:        imdb,
					Name:      boundedSearchValue(meta.Name, 300),
					Year:      parseCinemetaYear(meta.ReleaseInfo, meta.Year),
					Kind:      k,
					Summary:   boundedSearchValue(meta.Description, 600),
					Genres:    boundedMovieValues(meta.Genres, 4),
					Director:  boundedMovieValues(meta.Director, 3),
					Stars:     boundedMovieValues(meta.Cast, 4),
					Rating:    rating,
					Runtime:   parseCinemetaMinutes(meta.Runtime),
					Source:    "Cinemeta",
					posterURL: pURL,
				})
				if len(results) >= 16 {
					break
				}
			}
		}
		if autoMode && hasMatchingTitleCandidate(results, qKeys, year) {
			return results
		}
	}

	// 4. IMDb public suggestion CDN (fast & key-free)
	for _, q := range queries {
		if hasChineseText(q) {
			continue
		}
		slug := strings.Trim(imdbSuggestionNonWord.ReplaceAllString(strings.ToLower(q), "_"), "_")
		if slug == "" {
			continue
		}
		suggestURL := "https://v3.sg.media-imdb.com/suggestion/" + string(slug[0]) + "/" + url.PathEscape(slug) + ".json"
		data, err := s.fetchProviderBytes(ctx, suggestURL, maxSearchResponseBytes, "v3.sg.media-imdb.com")
		if err != nil {
			continue
		}
		var payload struct {
			D []struct {
				ID  string `json:"id"`
				L   string `json:"l"`
				Y   int    `json:"y"`
				QID string `json:"qid"`
				S   string `json:"s"`
				I   struct {
					ImageURL string `json:"imageUrl"`
				} `json:"i"`
			} `json:"d"`
		}
		if json.Unmarshal(data, &payload) != nil {
			continue
		}
		for _, entry := range payload.D {
			imdb := canonicalCatalogIMDb(entry.ID)
			if imdb == "" || strings.TrimSpace(entry.L) == "" {
				continue
			}
			entryKind := ""
			switch entry.QID {
			case "movie", "tvMovie", "video":
				entryKind = "movie"
			case "tvSeries", "tvMiniSeries":
				entryKind = "series"
			default:
				continue
			}
			if !slices.Contains(kinds, entryKind) {
				continue
			}
			pURL := ""
			if exactProviderURL(entry.I.ImageURL, "m.media-amazon.com") {
				pURL = entry.I.ImageURL
			}
			var stars []string
			if entry.S != "" {
				stars = boundedMovieValues(strings.Split(entry.S, ","), 4)
			}
			add(mediaMetadataCandidate{
				ID:        imdb,
				Name:      boundedSearchValue(entry.L, 300),
				Year:      entry.Y,
				Kind:      entryKind,
				Stars:     stars,
				Source:    "IMDb",
				posterURL: pURL,
			})
		}
		if autoMode && hasMatchingTitleCandidate(results, qKeys, year) {
			return results
		}
	}

	// 5. Douban search for Chinese titles or when public fallback is active
	if s.publicMetadataFallback || slices.ContainsFunc(queries, hasChineseText) {
		for _, q := range queries {
			for _, c := range s.searchDoubanMetadataCandidates(ctx, q, kinds) {
				add(c)
			}
			if autoMode && hasMatchingTitleCandidate(results, qKeys, year) {
				return results
			}
		}
	}
	return results
}

func hasMatchingTitleCandidate(candidates []mediaMetadataCandidate, keys []string, year int) bool {
	for _, c := range candidates {
		if candidateMatchesTitleKeys(c.Name, keys) && (year == 0 || c.Year == 0 || absInt(c.Year-year) <= 1) {
			return true
		}
	}
	return false
}

func (s *Server) searchDoubanMetadataCandidates(ctx context.Context, query string, kinds []string) []mediaMetadataCandidate {
	suggestURL := "https://movie.douban.com/j/subject_suggest?q=" + url.QueryEscape(query)
	data, err := s.fetchProviderBytes(ctx, suggestURL, maxSearchResponseBytes, "movie.douban.com")
	if err != nil {
		return nil
	}
	var items []struct {
		ID      string `json:"id"`
		Title   string `json:"title"`
		SubName string `json:"sub_title"`
		Year    string `json:"year"`
		Type    string `json:"type"`
		Episode string `json:"episode"`
		Img     string `json:"img"`
	}
	if json.Unmarshal(data, &items) != nil {
		return nil
	}
	var out []mediaMetadataCandidate
	for _, item := range items {
		if !metadataDoubanID.MatchString("db" + item.ID) {
			continue
		}
		itemKind := "movie"
		if item.Episode != "" || strings.EqualFold(item.Type, "tv") {
			itemKind = "series"
		}
		if !slices.Contains(kinds, itemKind) {
			continue
		}
		year, _ := strconv.Atoi(strings.TrimSpace(item.Year))
		name := strings.TrimSpace(item.Title)
		if sub := strings.TrimSpace(item.SubName); sub != "" && !hasChineseText(sub) {
			name = sub
		}
		pURL := ""
		if exactProviderURL(item.Img, doubanPosterHosts...) {
			pURL = item.Img
		}
		out = append(out, mediaMetadataCandidate{
			ID:        "db" + item.ID,
			Name:      boundedSearchValue(name, 300),
			Year:      year,
			Kind:      itemKind,
			Source:    "Douban",
			posterURL: pURL,
		})
		if sub := strings.TrimSpace(item.Title); sub != "" && sub != name {
			out = append(out, mediaMetadataCandidate{
				ID:        "db" + item.ID,
				Name:      boundedSearchValue(sub, 300),
				Year:      year,
				Kind:      itemKind,
				Source:    "Douban",
				posterURL: pURL,
			})
		}
	}
	return out
}

func candidateFromRelease(rel movieRelease, posterURL, source string) mediaMetadataCandidate {
	baseID, _, _ := strings.Cut(rel.ID, ":")
	return mediaMetadataCandidate{
		ID:        baseID,
		Name:      rel.Name,
		Year:      rel.Year,
		Kind:      rel.Kind,
		Summary:   boundedSearchValue(rel.Summary, 600),
		Genres:    rel.Genres,
		Director:  rel.Director,
		Stars:     rel.Stars,
		Rating:    rel.Rating,
		Runtime:   rel.Runtime,
		Source:    source,
		posterURL: posterURL,
	}
}

func (s *Server) rememberCandidatePoster(id, kind, posterURL string) string {
	if id == "" || posterURL == "" {
		return ""
	}
	baseID, _, _ := strings.Cut(id, ":")
	key := kind + ":" + baseID
	s.posterMu.Lock()
	defer s.posterMu.Unlock()
	if s.candidatePosters == nil {
		s.candidatePosters = make(map[string]string)
	}
	if _, exists := s.candidatePosters[key]; !exists {
		if len(s.candidatePosterOrder) >= maxCandidatePosters {
			evict := s.candidatePosterOrder[0]
			s.candidatePosterOrder = s.candidatePosterOrder[1:]
			delete(s.candidatePosters, evict)
		}
		s.candidatePosterOrder = append(s.candidatePosterOrder, key)
	}
	s.candidatePosters[key] = posterURL
	return buildMoviePosterPath(baseID, kind)
}

func (s *Server) candidatePosterURL(id, kind string) string {
	baseID, _, _ := strings.Cut(id, ":")
	if kind != "series" {
		kind = "movie"
	}
	s.posterMu.Lock()
	defer s.posterMu.Unlock()
	return s.candidatePosters[kind+":"+baseID]
}

func (s *Server) serveMediaMetadata(w http.ResponseWriter, r *http.Request, id string) {
	item, exists := s.mediaLibrary.item(id)
	if !exists || item.DeleteState == "deleted" {
		http.NotFound(w, r)
		return
	}
	if !isVideoPath(item.Path) {
		http.Error(w, "Movie and TV metadata applies only to video media", http.StatusUnprocessableEntity)
		return
	}

	switch r.Method {
	case http.MethodGet:
		naming := effectiveMediaNaming(item)
		queryText := strings.TrimSpace(r.URL.Query().Get("q"))
		if queryText == "" {
			if item.Catalog.Name != "" {
				queryText = item.Catalog.Name
			} else {
				queryText = naming.Title
			}
		}
		kind := strings.TrimSpace(r.URL.Query().Get("kind"))
		if kind != "" && kind != "movie" && kind != "series" {
			http.Error(w, "kind must be movie or series", http.StatusBadRequest)
			return
		}
		effectiveKind := kind
		if effectiveKind == "" {
			if item.Catalog.Kind == "movie" || item.Catalog.Kind == "series" {
				effectiveKind = item.Catalog.Kind
			} else if naming.Category == "series" {
				effectiveKind = "series"
			} else {
				effectiveKind = "movie"
			}
		}
		year := naming.Year
		if yText := strings.TrimSpace(r.URL.Query().Get("year")); yText != "" {
			if y, err := strconv.Atoi(yText); err == nil && y >= 1888 && y <= 2200 {
				year = y
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), mediaMetadataItemTimeout)
		defer cancel()
		queries := metadataTitleQueries(queryText)
		rawCandidates := s.searchMetadataCandidates(ctx, queries, kind, year, false)
		seenBase := make(map[string]bool)
		candidates := make([]mediaMetadataCandidate, 0, min(len(rawCandidates), 12))
		for _, c := range rawCandidates {
			key := c.Kind + ":" + c.ID
			if seenBase[key] {
				continue
			}
			seenBase[key] = true
			if c.posterURL != "" {
				c.Poster = s.rememberCandidatePoster(c.ID, c.Kind, c.posterURL)
			}
			candidates = append(candidates, c)
			if len(candidates) == 12 {
				break
			}
		}
		writeJSON(w, struct {
			Query      string                   `json:"query"`
			Kind       string                   `json:"kind"`
			Year       int                      `json:"year,omitempty"`
			Candidates []mediaMetadataCandidate `json:"candidates"`
		}{queryText, effectiveKind, year, candidates})

	case http.MethodPost:
		var req struct {
			ID        string `json:"id"`
			CatalogID string `json:"catalogId"`
			Kind      string `json:"kind"`
			Name      string `json:"name"`
			Year      int    `json:"year"`
			Scope     string `json:"scope"`
			Refresh   bool   `json:"refresh"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		defer r.Body.Close()
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "Invalid metadata request body", http.StatusBadRequest)
			return
		}
		if len(strings.TrimSpace(string(body))) > 0 {
			decoder := json.NewDecoder(strings.NewReader(string(body)))
			decoder.DisallowUnknownFields()
			if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
				http.Error(w, "Invalid metadata request payload", http.StatusBadRequest)
				return
			}
		}
		if req.Kind != "" && req.Kind != "movie" && req.Kind != "series" {
			http.Error(w, "kind must be movie or series", http.StatusBadRequest)
			return
		}
		if req.Scope == "file" {
			req.Scope = "item"
		}
		if req.Scope != "" && req.Scope != "item" && req.Scope != "group" {
			http.Error(w, "scope must be item or group", http.StatusBadRequest)
			return
		}
		explicitID := strings.TrimSpace(req.ID)
		if explicitID == "" {
			explicitID = strings.TrimSpace(req.CatalogID)
		}
		if explicitID != "" {
			baseID, _, _ := strings.Cut(explicitID, ":")
			if !metadataIMDbID.MatchString(baseID) && !metadataDoubanID.MatchString(baseID) {
				http.Error(w, "id must be a valid IMDb (tt...) or Douban (db...) identifier", http.StatusBadRequest)
				return
			}
		}

		ctx, cancel := context.WithTimeout(r.Context(), mediaMetadataItemTimeout)
		defer cancel()

		naming := effectiveMediaNaming(item)
		targetKind := req.Kind
		if targetKind == "" {
			if item.Catalog.Kind == "movie" || item.Catalog.Kind == "series" {
				targetKind = item.Catalog.Kind
			} else if naming.Category == "series" {
				targetKind = "series"
			} else {
				targetKind = "movie"
			}
		}

		var updated int
		var applyErr error
		groupKey := seriesMetadataGroupKey(item)
		if targetKind == "series" && groupKey != "" && req.Scope != "item" {
			updated, applyErr = s.mediaLibrary.resolveAndSaveSeriesGroup(ctx, id, groupKey, explicitID, true, true)
		} else {
			updated, applyErr = s.mediaLibrary.resolveAndSaveSingleItem(ctx, id, explicitID, targetKind, true, true)
		}
		if applyErr != nil {
			http.Error(w, "Unable to save metadata: "+applyErr.Error(), http.StatusInternalServerError)
			return
		}
		refreshed, exists := s.mediaLibrary.item(id)
		if !exists {
			http.NotFound(w, r)
			return
		}
		if updated == 0 && refreshed.Catalog.ID == "" {
			http.Error(w, "No matching movie or TV metadata was found; search by title or IMDb ID.", http.StatusNotFound)
			return
		}
		writeJSON(w, struct {
			Item    mediaLibraryItem `json:"item"`
			Updated int              `json:"updated"`
		}{refreshed, updated})

	default:
		methodError(w, "GET, POST")
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
