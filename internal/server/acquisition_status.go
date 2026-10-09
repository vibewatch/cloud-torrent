package server

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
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

// The caller holds mu (and opMu for HTTP operations). A filtered lookup and the
// subsequent durable reservation/engine add must share the same critical section.
func (m *mediaLibraryManager) titleStatusesLocked(only string) ([]acquisitionTitleStatus, error) {
	directory := m.server.engine.Config().DownloadDirectory
	torrents := m.server.engine.GetTorrentSummaries()
	statuses := make(map[string]acquisitionTitleStatus)
	rank := map[string]int{"other-directory": 1, "downloading": 2, "library": 3, "deleting": 4}
	put := func(release movieRelease, state, itemID, hash string) {
		key := catalogTitleKey(release)
		if key == "" || only != "" && only != key {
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
		}
	}
	eligible := func(release movieRelease) bool {
		key := catalogTitleKey(release)
		return key != "" && (only == "" || only == key)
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
	incomplete := m.incompleteMediaUnits()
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
		} else if m.visibleInLibrary(item) && !incomplete[mediaUnitID(item)] && (item.DownloadDirectory != directory || ready[item.Path]) {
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
	result := make([]acquisitionTitleStatus, 0, len(statuses))
	for _, status := range statuses {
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
