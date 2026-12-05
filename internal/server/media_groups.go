package server

import (
	"path"
	"strings"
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

func (m *mediaLibraryManager) listGrouped(query string) []mediaLibraryItem {
	items := m.list("")
	m.mu.Lock()
	defer m.mu.Unlock()
	download := m.server.engine.Config().DownloadDirectory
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
			item.ImportBlocked = item.DownloadDirectory == download && m.importBlockedFor(*item, unit)
		}
		if query == "" || strings.Contains(strings.ToLower(item.GroupName+" "+item.GroupMemberName+" "+item.Catalog.Name+" "+item.FileName), query) {
			queryMatches[item.GroupID] = true
		}
	}
	result := make([]mediaLibraryItem, 0, len(items))
	for _, item := range items {
		if queryMatches[item.GroupID] {
			result = append(result, item)
		}
	}
	return result
}
