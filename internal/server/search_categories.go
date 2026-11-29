package server

import (
	"slices"
	"strconv"
	"strings"
)

type nativeCategorySpec struct {
	number int
	key    string
	name   string
	common int
	parent int
}

type nativeSearchCategory struct {
	searchCategory
	key    string
	common int
}

// Namespaces are permanent protocol identifiers, not positions in the provider list.
var searchCategoryNamespaces = map[string]int{
	"archive": 1_000_000, "nyaa": 2_000_000, "yts": 3_000_000,
	"knaben": 4_000_000, "animetosho": 5_000_000, "subsplease": 6_000_000,
	"yourbittorrent": 7_000_000, "bangumi": 8_000_000, "academic": 9_000_000,
	"foss": 10_000_000, "arch": 11_000_000, "torrentscsv": 12_000_000,
	"torlock": 13_000_000, "acgrip": 14_000_000, "mikan": 15_000_000,
	"anirena": 16_000_000, "apibay": 17_000_000, "bitsearch": 18_000_000,
	"torrentdownloads": 19_000_000, "1337x": 20_000_000,
	"limetorrents": 21_000_000, "torrentgalaxy": 22_000_000,
	"therarbg": 23_000_000, "rutor": 24_000_000,
	"dmhy": 25_000_000, "tokyotosho": 26_000_000,
	"52bt": 27_000_000, "eztv": 28_000_000,
	"byrutor": 29_000_000, "fitgirl": 30_000_000,
	"kiwix": 31_000_000, "linuxtracker": 32_000_000,
	"jackett": 33_000_000,
}

var nativeSearchCategories = buildNativeSearchCategories()
var nativeSearchCategoriesByID = func() map[int]nativeSearchCategory {
	categories := make(map[int]nativeSearchCategory, len(nativeSearchCategories))
	for _, category := range nativeSearchCategories {
		categories[category.ID] = category
	}
	return categories
}()
var nativeSearchCategoriesByKey = func() map[string]nativeSearchCategory {
	categories := make(map[string]nativeSearchCategory, len(nativeSearchCategories))
	for _, category := range nativeSearchCategories {
		key := category.Provider + "\x00" + strings.ToLower(category.key)
		if _, exists := categories[key]; exists {
			panic("duplicate provider category key")
		}
		categories[key] = category
	}
	return categories
}()
var searchCategories = buildSearchCategories()
var searchCategoriesByID = func() map[int]searchCategory {
	categories := make(map[int]searchCategory, len(searchCategories))
	for _, category := range searchCategories {
		if _, exists := categories[category.ID]; exists {
			panic("duplicate search category ID")
		}
		categories[category.ID] = category
	}
	return categories
}()

func buildSearchCategories() []searchCategory {
	categories := []searchCategory{
		{ID: 1000, Name: "Console / Games"},
		{ID: 2000, Name: "Movies", Parent: 9000},
		{ID: 3000, Name: "Audio"},
		{ID: 4000, Name: "PC / Software"},
		{ID: 5000, Name: "TV", Parent: 9000},
		{ID: 5070, Name: "Anime", Parent: 5000},
		{ID: 6000, Name: "Adult"},
		{ID: 7000, Name: "Books"},
		{ID: 8000, Name: "Other"},
		{ID: 9000, Name: "Video / Live Action"},
		{ID: 10000, Name: "Images", Parent: 8000},
		{ID: 11000, Name: "Courses / Education", Parent: 8000},
		{ID: 12000, Name: "Datasets", Parent: 8000},
	}
	for _, category := range nativeSearchCategories {
		categories = append(categories, category.searchCategory)
	}
	return categories
}

func addSearchCategory(categories []int, category int) []int {
	if category != 0 && !slices.Contains(categories, category) {
		categories = append(categories, category)
	}
	return categories
}

func nativeResultCategories(provider, key string) []int {
	if category, ok := nativeSearchCategoriesByKey[provider+"\x00"+strings.ToLower(strings.TrimSpace(key))]; ok {
		return addSearchCategory([]int{category.ID}, category.common)
	}
	return nil
}

func categoryIncludes(parent, child int) bool {
	for depth := 0; child != 0 && depth < 16; depth++ {
		if parent == child {
			return true
		}
		if common := nativeSearchCategoriesByID[child].common; common != 0 && categoryIncludes(parent, common) {
			return true
		}
		child = searchCategoriesByID[child].Parent
	}
	return false
}

func canonicalSearchCategories(categories []int) []int {
	canonical := make([]int, 0, len(categories))
	for _, category := range categories {
		covered := slices.ContainsFunc(categories, func(parent int) bool {
			return parent != category && categoryIncludes(parent, category)
		})
		if !covered {
			canonical = addSearchCategory(canonical, category)
		}
	}
	slices.Sort(canonical)
	return canonical
}

func providerCategoryIDs(provider string) []int {
	var categories []int
	for _, category := range nativeSearchCategories {
		if category.Provider != provider {
			continue
		}
		for _, id := range []int{category.ID, category.common} {
			for id != 0 {
				categories = addSearchCategory(categories, id)
				id = searchCategoriesByID[id].Parent
			}
		}
	}
	return categories
}

func nativeCategoryKeys(provider string, selected []int) []string {
	if len(selected) == 0 {
		return nil
	}
	var matching []int
	for _, category := range nativeSearchCategories {
		if category.Provider == provider && matchesSearchCategories([]int{category.ID, category.common}, selected) {
			matching = append(matching, category.ID)
		}
	}
	// Knaben's categories array is a set of native IDs, not a Torznab parent
	// selector. Include each descendant explicitly instead of relying on expansion.
	if provider != "knaben" {
		matching = canonicalSearchCategories(matching)
	}
	keys := make([]string, 0, len(matching))
	for _, category := range nativeSearchCategories {
		if slices.Contains(matching, category.ID) {
			keys = append(keys, category.key)
		}
	}
	return keys
}

func normalizedTorznabCategory(value string) int {
	id, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0
	}
	if id == 5070 {
		return id
	}
	switch parent := id / 1000 * 1000; parent {
	case 1000, 2000, 3000, 4000, 5000, 6000, 7000, 8000:
		return parent
	default:
		return 0
	}
}

func torlockSearchCategories(value string) []int {
	if categories := nativeResultCategories("torlock", value); len(categories) != 0 {
		return categories
	}
	// Torznab subcategory numbers retain their standard parent even when caps
	// only advertises the parent. Do not invent a selectable native leaf.
	parent := normalizedTorznabCategory(value)
	categories := nativeResultCategories("torlock", strconv.Itoa(parent))
	return addSearchCategory(categories, parent)
}

func nyaaSearchCategories(value string) []int {
	return nativeResultCategories("nyaa", value)
}

func nyaaNativeCategory(categories []int) string {
	keys := nativeCategoryKeys("nyaa", categories)
	if len(keys) == 1 {
		return keys[0]
	}
	return "0_0"
}

func archiveSearchCategories(value string) []int {
	return nativeResultCategories("archive", value)
}

func apibaySearchCategories(value string) []int {
	return nativeResultCategories("apibay", value)
}

func apibayNativeCategories(categories []int) string {
	return strings.Join(nativeCategoryKeys("apibay", categories), ",")
}

func torrentDownloadsSearchCategories(category int) []int {
	return nativeResultCategories("torrentdownloads", strconv.Itoa(category))
}

func aniRenaSearchCategories(category, description string) []int {
	if category == "" {
		for _, field := range strings.Split(description, "|") {
			if value, ok := strings.CutPrefix(strings.TrimSpace(field), "Category:"); ok {
				category = strings.TrimSpace(value)
				break
			}
		}
	}
	return nativeResultCategories("anirena", category)
}

func yourBittorrentSearchCategories(value string) []int {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "tv", "tv shows":
		value = "Television"
	case "applications", "apps":
		value = "Software"
	case "xxx":
		value = "Adult"
	case "e-books", "ebooks":
		value = "Books"
	}
	return nativeResultCategories("yourbittorrent", value)
}

// BitSearch's current API supplies numeric categories, but its published older
// taxonomy describes a different interface. Keep observed IDs without guessing names.
func bitSearchResultCategories(category int) []int {
	if category < 0 || category >= 1_000_000 {
		return nil
	}
	return []int{searchCategoryNamespaces["bitsearch"] + category}
}

func (s *Server) observedSearchCategories() []searchCategory {
	s.searchCacheMu.Lock()
	cache := s.searchCaches["bitsearch"]
	s.searchCacheMu.Unlock()
	if cache == nil {
		return nil
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	var ids []int
	base := searchCategoryNamespaces["bitsearch"]
	for id := range cache.observedCategories {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	categories := make([]searchCategory, 0, len(ids))
	for _, id := range ids {
		categories = append(categories, searchCategory{
			ID: id, Name: "Category " + strconv.Itoa(id-base), Provider: "bitsearch",
		})
	}
	return categories
}
