package server

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
)

// Title status deliberately excludes acquisition sources and filesystem paths.
type acquisitionTitleStatus struct {
	CatalogID    string `json:"catalogId"`
	Kind         string `json:"kind"`
	State        string `json:"state"`
	ItemID       string `json:"itemId,omitempty"`
	InfoHash     string `json:"infoHash,omitempty"`
	StorageState string `json:"storageState,omitempty"`
}

type titleExistsError struct {
	Existing acquisitionTitleStatus `json:"existing"`
}

func (e *titleExistsError) Error() string {
	return "This title already has a download or library item."
}

func catalogTitleKey(release movieRelease) string {
	if release.ID == "" || release.Kind != "movie" && release.Kind != "series" {
		return ""
	}
	return release.Kind + ":" + release.ID
}

func itemAliasExtras(it mediaLibraryItem) ([]string, int) {
	titles := []string{it.LibraryTitle}
	year := 0
	if it.Organization != nil {
		titles = append(titles, it.Organization.Title)
		year = it.Organization.Year
	}
	return titles, year
}
func isDoubanCatalogID(id string) bool { return strings.HasPrefix(id, "db") && len(id) > 2 }
func isIMDbCatalogID(id string) bool   { return strings.HasPrefix(id, "tt") && len(id) > 2 }

func oppositeMovieProvider(a, b string) bool {
	return (isDoubanCatalogID(a) && isIMDbCatalogID(b)) || (isIMDbCatalogID(a) && isDoubanCatalogID(b))
}

func normalizedAliasTitles(values ...string) []string {
	var out []string
	seen := make(map[string]bool, len(values))
	for _, raw := range values {
		norm := normalizeMovieTitle(raw)
		if len([]rune(norm)) < 2 || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out
}

func (s *Server) snapshotMovieAliasCatalog() ([]movieRelease, map[string]string) {
	if s == nil {
		return nil, nil
	}
	s.moviesMu.Lock()
	var catalog []movieRelease
	if len(s.movies) > 0 {
		catalog = make([]movieRelease, 0, len(s.movies))
		for _, m := range s.movies {
			if m.Kind == "movie" && (isDoubanCatalogID(m.ID) || isIMDbCatalogID(m.ID)) {
				catalog = append(catalog, m)
			}
		}
	}
	s.moviesMu.Unlock()
	if len(catalog) == 0 {
		return nil, nil
	}

	s.chineseMetadataMu.Lock()
	var zhNames map[string]string
	if cache, err := s.chineseMetadataCacheLocked(); err == nil && cache != nil && len(cache.entries) > 0 {
		zhNames = make(map[string]string, len(cache.entries))
		for id, entry := range cache.entries {
			if name := strings.TrimSpace(entry.Metadata.Name); name != "" {
				zhNames[id] = name
			}
		}
	}
	s.chineseMetadataMu.Unlock()
	return catalog, zhNames
}

func movieTitlesAndYear(release movieRelease, extraTitles []string, extraYear int, zhNames map[string]string) ([]string, int) {
	vals := make([]string, 0, 3+len(extraTitles))
	vals = append(vals, release.Name, release.OriginalName)
	if zh := zhNames[release.ID]; zh != "" {
		vals = append(vals, zh)
	}
	vals = append(vals, extraTitles...)
	year := release.Year
	if year <= 0 {
		year = extraYear
	}
	return normalizedAliasTitles(vals...), year
}

// The caller holds mu (and opMu for HTTP operations). A filtered lookup and the
// subsequent durable reservation/engine add must share the same critical section.
func (m *mediaLibraryManager) titleStatusesLocked(only string) ([]acquisitionTitleStatus, error) {
	directory := m.server.engine.Config().DownloadDirectory
	torrents := m.server.engine.GetTorrentSummaries()
	catalogMovies, zhNames := m.server.snapshotMovieAliasCatalog()

	// If filtering to a single movie (db* or tt*), also allow cross-provider matches
	// (e.g. checking IMDb tt* when the library item was saved under Douban db*).
	var onlyMatchKeys map[string]bool
	if only != "" && strings.HasPrefix(only, "movie:") && len(catalogMovies) > 0 {
		targetID := strings.TrimPrefix(only, "movie:")
		if isDoubanCatalogID(targetID) || isIMDbCatalogID(targetID) {
			for _, cm := range catalogMovies {
				if cm.ID != targetID {
					continue
				}
				targetTitles, targetYear := movieTitlesAndYear(cm, nil, 0, zhNames)
				if len(targetTitles) == 0 || targetYear <= 0 {
					break
				}
				targetSet := make(map[string]bool, len(targetTitles))
				for _, t := range targetTitles {
					targetSet[t] = true
				}
				addIfAlias := func(rel movieRelease, extraTitles []string, extraYear int) {
					if rel.Kind != "movie" || !oppositeMovieProvider(rel.ID, targetID) {
						return
					}
					titles, yr := movieTitlesAndYear(rel, extraTitles, extraYear, zhNames)
					if yr <= 0 || absInt(yr-targetYear) > 1 {
						return
					}
					for _, t := range titles {
						if targetSet[t] {
							if onlyMatchKeys == nil {
								onlyMatchKeys = map[string]bool{only: true}
							}
							onlyMatchKeys[catalogTitleKey(rel)] = true
							return
						}
					}
				}
				for _, item := range m.items {
					extraTitles, extraYear := itemAliasExtras(item)
					addIfAlias(item.Catalog, extraTitles, extraYear)
				}
				for _, acq := range m.acquisitions {
					addIfAlias(acq.Catalog, nil, 0)
				}
				break
			}
		}
	}

	statuses := make(map[string]acquisitionTitleStatus)
	statusMeta := make(map[string]struct {
		release     movieRelease
		extraTitles []string
		extraYear   int
	})
	rank := map[string]int{"other-directory": 1, "downloading": 2, "library": 3, "deleting": 4}
	put := func(release movieRelease, state, itemID, hash string) {
		key := catalogTitleKey(release)
		if key == "" {
			return
		}
		if only != "" && key != only && !onlyMatchKeys[key] {
			return
		}
		next := acquisitionTitleStatus{CatalogID: release.ID, Kind: release.Kind, State: state, ItemID: itemID, InfoHash: hash}
		if state == "library" && m.items[itemID].DownloadDirectory == directory {
			next.StorageState = "staged"
		}
		old, exists := statuses[key]
		if !exists || rank[state] > rank[old.State] ||
			rank[state] == rank[old.State] && itemID+"\x00"+hash < old.ItemID+"\x00"+old.InfoHash {
			statuses[key] = next
			meta := statusMeta[key]
			meta.release = release
			if itemID != "" {
				if it, ok := m.items[itemID]; ok {
					meta.extraTitles, meta.extraYear = itemAliasExtras(it)
				}
			}
			statusMeta[key] = meta
		}
	}
	eligible := func(release movieRelease) bool {
		key := catalogTitleKey(release)
		if key == "" {
			return false
		}
		return only == "" || only == key || onlyMatchKeys[key]
	}
	referenced := make(map[string]bool)
	for _, acquisition := range m.acquisitions {
		if eligible(acquisition.Catalog) {
			referenced[acquisition.ItemID] = true
		}
	}
	// Batch live verification, including other torrents sharing an owned path.
	var paths []string
	for _, item := range m.items {
		if (eligible(item.Catalog) || referenced[item.ID]) && item.DownloadDirectory == directory &&
			item.DeleteState == "active" && item.ContentState == "ready" {
			paths = append(paths, item.Path)
		}
	}
	ready := m.server.engine.FilesReady(paths)
	itemStates := make(map[string]string)
	present := make(map[string]bool)
	for id, item := range m.items {
		if (!eligible(item.Catalog) && !referenced[id]) || item.DownloadDirectory == "" || item.DeleteState == "deleted" {
			continue
		}
		if item.DeleteState == "deleting" {
			itemStates[id] = "deleting"
			put(item.Catalog, "deleting", "", "")
			continue
		}
		if item.ContentState != "ready" && item.CompletedAt.IsZero() {
			continue
		}
		root, err := openDownloadRoot(item.DownloadDirectory, item.Path)
		var info os.FileInfo
		if err == nil {
			info, err = root.Stat(item.Path)
			root.Close()
		}
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, errInvalidDownload) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("check title availability: %w", err)
		}
		if !info.Mode().IsRegular() || info.Size() != item.Size || item.Size <= 0 ||
			item.Origin == "library" && !info.ModTime().Equal(item.FileModifiedAt) {
			continue
		}
		present[id] = true
		if !m.server.mediaDirectoryAvailable(item.DownloadDirectory) {
			itemStates[id] = "other-directory"
			put(item.Catalog, "other-directory", "", "")
		} else if m.visibleInLibrary(item) && (item.DownloadDirectory != directory || ready[item.Path]) {
			itemStates[id] = "library"
			put(item.Catalog, "library", id, "")
		}
	}
	for _, acquisition := range m.acquisitions {
		if !eligible(acquisition.Catalog) {
			continue
		}
		if state := itemStates[acquisition.ItemID]; state != "" {
			itemID := acquisition.ItemID
			if state != "library" {
				itemID = ""
			}
			put(acquisition.Catalog, state, itemID, "")
			continue
		}
		if acquisition.DownloadDirectory != directory {
			continue
		}
		item, hasItem := m.items[acquisition.ItemID]
		if hasItem && (item.DeleteState == "deleted" ||
			(item.ContentState == "ready" || !item.CompletedAt.IsZero()) && !present[item.ID]) {
			// A missing completed file must not be kept alive by a retained seed.
			continue
		}
		current := torrents[acquisition.InfoHash]
		if current == nil {
			continue
		}
		if current.Ready || current.SelectedReady {
			files, err := m.server.engine.GetTorrentFiles(acquisition.InfoHash)
			if err != nil {
				return nil, fmt.Errorf("check title transfer: %w", err)
			}
			primary := primaryMediaFile(files)
			if primary == nil {
				continue
			}
			root, err := openDownloadRoot(directory, primary.Path)
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, errInvalidDownload) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("check completed title: %w", err)
			}
			info, err := root.Stat(primary.Path)
			root.Close()
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return nil, fmt.Errorf("check completed title: %w", err)
			}
			if !info.Mode().IsRegular() || info.Size() != primary.Size {
				continue
			}
		}
		// Until reconciliation supplies a playable item ID, open Transfers.
		put(acquisition.Catalog, "downloading", "", acquisition.InfoHash)
	}

	// Bridge cross-provider movie IDs (Douban db* <-> IMDb tt*) when normalized title
	// and release year (±1) match, so a movie stored under db* still shows In library on
	// its matching tt* Discovery card (and vice versa) without conflating distinct tt* films.
	if len(statuses) > 0 && len(catalogMovies) > 0 {
		type catalogIndexEntry struct {
			release movieRelease
			year    int
		}
		byNorm := make(map[string][]catalogIndexEntry, len(catalogMovies)*2)
		for _, cm := range catalogMovies {
			if only != "" && "movie:"+cm.ID != only {
				continue
			}
			titles, yr := movieTitlesAndYear(cm, nil, 0, zhNames)
			if yr <= 0 {
				continue
			}
			for _, norm := range titles {
				byNorm[norm] = append(byNorm[norm], catalogIndexEntry{release: cm, year: yr})
			}
		}
		projected := make(map[string]acquisitionTitleStatus)
		for key, st := range statuses {
			if st.Kind != "movie" || (!isDoubanCatalogID(st.CatalogID) && !isIMDbCatalogID(st.CatalogID)) {
				continue
			}
			meta := statusMeta[key]
			titles, yr := movieTitlesAndYear(meta.release, meta.extraTitles, meta.extraYear, zhNames)
			if yr <= 0 || len(titles) == 0 {
				continue
			}
			matchedIDs := make(map[string]movieRelease)
			for _, norm := range titles {
				for _, cand := range byNorm[norm] {
					if !oppositeMovieProvider(st.CatalogID, cand.release.ID) {
						continue
					}
					if absInt(yr-cand.year) <= 1 {
						matchedIDs[cand.release.ID] = cand.release
					}
				}
			}
			for aliasID := range matchedIDs {
				aliasKey := "movie:" + aliasID
				if _, exactExists := statuses[aliasKey]; exactExists {
					continue
				}
				next := st
				next.CatalogID = aliasID
				old, exists := projected[aliasKey]
				if !exists || rank[next.State] > rank[old.State] ||
					rank[next.State] == rank[old.State] && next.ItemID+"\x00"+next.InfoHash < old.ItemID+"\x00"+old.InfoHash {
					projected[aliasKey] = next
				}
			}
		}
		for k, v := range projected {
			statuses[k] = v
		}
	}

	result := make([]acquisitionTitleStatus, 0, len(statuses))
	for key, status := range statuses {
		if only != "" && key != only {
			continue
		}
		result = append(result, status)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Kind+":"+result[i].CatalogID < result[j].Kind+":"+result[j].CatalogID
	})
	return result, nil
}

func (s *Server) serveAcquisitionStatuses(w http.ResponseWriter) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mediaLibrary.mu.Lock()
	defer s.mediaLibrary.mu.Unlock()
	titles, err := s.mediaLibrary.titleStatusesLocked("")
	if err != nil {
		log.Printf("Read acquisition title statuses: %v", err)
		http.Error(w, "Title availability could not be checked", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, struct {
		Titles []acquisitionTitleStatus `json:"titles"`
	}{titles})
}
