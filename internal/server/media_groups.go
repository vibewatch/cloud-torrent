package server

import (
	"fmt"
	"os"
	"path"
	"strings"
	"time"
)

func mediaUnitPath(item mediaLibraryItem) string {
	if !validDownloadPath(item.Path) {
		return ""
	}
	if item.LibraryGroup != "" {
		return item.LibraryGroup
	}
	return strings.SplitN(item.Path, "/", 2)[0]
}

func mediaUnitID(item mediaLibraryItem) string {
	unit := mediaUnitPath(item)
	if unit == "" {
		return item.ID
	}
	return stableMediaItemID("media-unit", item.DownloadDirectory+"\x00"+unit)
}

// Caller holds m.mu.
func (m *mediaLibraryManager) incompleteMediaUnits() map[string]bool {
	incomplete := make(map[string]bool)
	for _, item := range m.items {
		if item.DeleteState != "deleted" && item.ContentState != "ready" && item.ContentState != "missing" {
			incomplete[mediaUnitID(item)] = true
		}
	}
	return incomplete
}

func (m *mediaLibraryManager) listGrouped(decision, query string) []mediaLibraryItem {
	items := m.list("all", "")
	m.mu.Lock()
	defer m.mu.Unlock()
	incomplete := m.incompleteMediaUnits()
	decisionMatches := make(map[string]bool)
	queryMatches := make(map[string]bool)
	query = strings.ToLower(strings.TrimSpace(query))
	for index := range items {
		item := &items[index]
		item.GroupID = mediaUnitID(*item)
		unit := mediaUnitPath(*item)
		item.GroupName = path.Base(unit)
		item.GroupFolder = unit != "" && unit != item.Path
		item.GroupMemberName = item.FileName
		if item.GroupFolder {
			item.GroupMemberName = strings.TrimPrefix(item.Path, unit+"/")
			item.ImportBlocked = item.KeepImports && m.importBlockedFor(*item, unit)
		}
		if incomplete[item.GroupID] {
			continue
		}
		if decision == "all" || decision == "pending" && item.Decision == "undecided" || decision == "kept" && item.Decision == "kept" {
			decisionMatches[item.GroupID] = true
		}
		if query == "" || strings.Contains(strings.ToLower(item.GroupName+" "+item.GroupMemberName+" "+item.Catalog.Name+" "+item.FileName), query) {
			queryMatches[item.GroupID] = true
		}
	}
	result := make([]mediaLibraryItem, 0, len(items))
	for _, item := range items {
		if decisionMatches[item.GroupID] && queryMatches[item.GroupID] {
			result = append(result, item)
		}
	}
	return result
}

func (m *mediaLibraryManager) setGroupDecision(id, decision string) error {
	item, exists := m.item(id)
	if !exists {
		return os.ErrNotExist
	}
	if decision == "kept" && item.DownloadDirectory == m.server.engine.Config().DownloadDirectory &&
		m.server.engine.Config().MediaDirectories != nil {
		return m.requestImportUnit(id, true)
	}
	m.server.opMu.Lock()
	defer m.server.opMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	current, exists := m.items[id]
	if !exists || current.DeleteState != "active" {
		return os.ErrNotExist
	}
	if err := m.checkDirectory(current); err != nil {
		return err
	}
	unit := mediaUnitID(current)
	previous := make(map[string]mediaLibraryItem)
	for key, member := range m.items {
		if mediaUnitID(member) != unit || member.DeleteState == "deleted" {
			continue
		}
		if member.DeleteState != "active" || member.ImportRequested && (member.Archive == nil || !member.Archive.SourceRemoved) {
			return fmt.Errorf("%w: wait for library import or deletion to finish", errDownloadBusy)
		}
		if member.Archive != nil && member.Archive.Layout != "original" {
			return fmt.Errorf("%w: wait for previous imports to be restored", errDownloadBusy)
		}
		previous[key] = member
	}
	for key, member := range previous {
		member.Decision, member.UpdatedAt = decision, time.Now().UTC()
		m.items[key] = member
	}
	if err := m.saveLocked(); err != nil {
		for key, member := range previous {
			m.items[key] = member
		}
		return err
	}
	m.reviewRevision++
	return nil
}
