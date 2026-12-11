package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type searchCategory struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider,omitempty"`
	Parent   int    `json:"parent,omitempty"`
}

type searchProviderOption struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Protocol          string   `json:"protocol,omitempty"`
	Domains           []string `json:"domains,omitempty"`
	Weight            int      `json:"weight,omitempty"`
	Status            string   `json:"status,omitempty"`
	LatencyMs         int      `json:"latencyMs,omitempty"`
	PreferredHost     string   `json:"preferredHost,omitempty"`
	Categories        []int    `json:"categories"`
	CategoryFiltering string   `json:"categoryFiltering"`
	CategoryNote      string   `json:"categoryNote"`
}

type searchOptions struct {
	Providers           []searchProviderOption `json:"providers"`
	Categories          []searchCategory       `json:"categories"`
	HealthyTrackers     int                    `json:"healthyTrackers,omitempty"`
	KadContacts         int                    `json:"kadContacts,omitempty"`
	KadVerifiedContacts int                    `json:"kadVerifiedContacts,omitempty"`
	ED2KServers         int                    `json:"ed2kServers,omitempty"`
}

func (s *Server) searchProviders() []searchProvider {
	return s.searchProvidersWithObservedCategories(s.observedSearchCategories())
}

func (s *Server) builtinSearchProviders() []searchProvider {
	return []searchProvider{
		{id: "archive", name: "Internet Archive", filtering: "native", search: s.searchInternetArchive},
		{id: "nyaa", name: "Nyaa", filtering: "native", maxPage: 1, search: s.searchNyaa},
		{id: "yts", name: "YTS", filtering: "metadata", search: s.searchYTS},
		{id: "knaben", name: "Knaben", filtering: "native", search: s.searchKnaben},
		{id: "animetosho", name: "Anime Tosho", categories: []int{5000, 5070}, filtering: "provider", fixedCategory: 5070, search: s.searchAnimeTosho},
		{id: "subsplease", name: "SubsPlease", filtering: "metadata", maxPage: subsPleasePageLimit, search: s.searchSubsPlease},
		{id: "yourbittorrent", name: "YourBittorrent", filtering: "metadata", maxPage: yourBittorrentPageLimit, search: s.searchYourBittorrent},
		{id: "bangumi", name: "Bangumi Moe", filtering: "metadata", search: s.searchBangumi},
		{id: "academic", name: "Academic Torrents", filtering: "catalog", search: s.searchAcademicTorrents},
		{id: "foss", name: "FOSS Torrents", categories: []int{4000}, filtering: "provider", fixedCategory: 4000, search: s.searchFOSSTorrents},
		{id: "arch", name: "Arch Linux", categories: []int{4000}, filtering: "provider", fixedCategory: 4000, search: s.searchArchLinux},
		{id: "torrentscsv", name: "Torrents CSV", maxPage: 1, search: s.searchTorrentsCSV},
		{id: "torlock", name: "Torlock", filtering: "native", search: s.searchTorlock},
		{id: "acgrip", name: "ACG.RIP", filtering: "native", search: s.searchACGRip},
		{id: "mikan", name: "Mikan", categories: []int{5000, 5070}, filtering: "provider", fixedCategory: 5070, maxPage: 1, search: s.searchMikan},
		{id: "anirena", name: "AniRena", filtering: "metadata", maxPage: 1, search: s.searchAniRena},
		{id: "apibay", name: "APIBay", filtering: "native", maxPage: apibayPageLimit, search: s.searchAPIBay},
		{id: "bitsearch", name: "BitSearch", filtering: "metadata", maxPage: bitSearchPageLimit, search: s.searchBitSearch},
		{id: "torrentdownloads", name: "TorrentDownloads", filtering: "metadata", maxPage: torrentDownloadsPageLimit, search: s.searchTorrentDownloads},
		{id: "1337x", name: "1337x", filtering: "metadata", maxPage: 8, search: s.search1337x},
		{id: "limetorrents", name: "LimeTorrents", filtering: "metadata", maxPage: 20, search: s.searchLimeTorrents},
		{id: "torrentgalaxy", name: "TorrentGalaxy clone", filtering: "metadata", maxPage: 20, search: s.searchTorrentGalaxy},
		{id: "therarbg", name: "TheRARBG", filtering: "native", maxPage: 25, search: s.searchTheRARBG},
		{id: "eztv", name: "EZTV", categories: []int{5000}, filtering: "provider", fixedCategory: 5000, maxPage: 15, search: s.searchEZTV},
		{id: "rutor", name: "RuTor", filtering: "native", maxPage: 20, search: s.searchRuTor},
		{id: "byrutor", name: "Byrutor", categories: []int{1000, 4000}, filtering: "provider", fixedCategory: 1000, maxPage: 1, search: s.searchByrutor},
		{id: "fitgirl", name: "FitGirl Repacks", categories: []int{1000, 4000}, filtering: "provider", fixedCategory: 1000, maxPage: 1, search: s.searchFitGirl},
		{id: "kiwix", name: "Kiwix Library", categories: []int{7000, 11000, 12000}, filtering: "provider", fixedCategory: 7000, maxPage: 20, search: s.searchKiwix},
		{id: "linuxtracker", name: "LinuxTracker", categories: []int{4000}, filtering: "provider", fixedCategory: 4000, maxPage: 20, search: s.searchLinuxTracker},
		{id: "dmhy", name: "DMHY", filtering: "native", maxPage: 1, search: s.searchDMHY},
		{id: "tokyotosho", name: "Tokyo Toshokan", filtering: "native", maxPage: 1, search: s.searchTokyoTosho},
		{id: "52bt", name: "52BT", filtering: "native", maxPage: 20, search: s.search52BT},
		{id: "ed2k", name: "eD2K Network", categories: []int{2000, 3000, 4000, 5000, 7000, 8000, 9000, 10000}, filtering: "metadata", maxPage: 5, search: s.searchED2K},
		{id: "kad", name: "KAD Network", categories: []int{2000, 3000, 4000, 5000, 7000, 8000, 9000, 10000}, filtering: "metadata", maxPage: 5, search: s.searchKAD},
	}
}

func (s *Server) searchProvidersWithObservedCategories(observed []searchCategory) []searchProvider {
	overrides := s.getIntegrations().IndexerOverrides
	allBuiltin := s.builtinSearchProviders()
	providers := make([]searchProvider, 0, len(allBuiltin)+4)
	for _, p := range allBuiltin {
		if ov, ok := overrides[p.id]; ok && ov.Enabled != nil && !*ov.Enabled {
			continue
		}
		providers = append(providers, p)
	}
	providers = append(providers, s.customSearchProviders()...)
	for index := range providers {
		provider := &providers[index]
		provider.categories = append(provider.categories, providerCategoryIDs(provider.id)...)
		if provider.id == "bitsearch" {
			for _, category := range observed {
				provider.categories = append(provider.categories, category.ID)
			}
		}
		for _, category := range slices.Clone(provider.categories) {
			for parent := searchCategoriesByID[category].Parent; parent != 0; parent = searchCategoriesByID[parent].Parent {
				provider.categories = addSearchCategory(provider.categories, parent)
			}
		}
	}
	return providers
}

func (s *Server) serveSearchOptions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	writeJSON(w, s.currentSearchOptions())
}

func (s *Server) currentSearchOptions() searchOptions {
	s.loadProviderHealth()
	s.loadTrackerHealth()
	observed := s.observedSearchCategories()
	options := searchOptions{
		Categories:      append(slices.Clone(searchCategories), observed...),
		HealthyTrackers: len(s.rankedHealthyTrackers()),
	}
	if s.engine != nil {
		if kad := s.engine.KADNode(); kad != nil {
			st := kad.Stats()
			options.KadContacts = st.Contacts
			options.KadVerifiedContacts = st.VerifiedContacts
		}
		options.ED2KServers = len(s.engine.ED2KServersForQuery(32))
	}
	for _, provider := range s.searchProvidersWithObservedCategories(observed) {
		filtering, note := provider.filtering, ""
		switch filtering {
		case "native":
			note = "Uses native categories where possible. Explicit filters require matching metadata or a category-scoped feed; unfiltered searches retain all categories."
		case "metadata":
			note = "Filters verified categories within each provider page; pages may be sparse or empty."
		case "catalog":
			note = "Filters verified catalog categories before pagination; unclassified entries are omitted."
		case "provider":
			note = "Dedicated catalog; all results belong to the listed category."
		default:
			filtering = "none"
			note = "This interface supplies no category metadata or category filter; available only without category filters."
		}
		switch provider.id {
		case "nyaa":
			note += " Multiple native categories filter the latest RSS window."
		case "acgrip", "dmhy", "tokyotosho":
			note += " Filtered searches combine up to six category-scoped feeds."
		case "rutor":
			note += " Filtered searches combine up to eight category-scoped feeds."
		case "bitsearch":
			note += " Native numeric categories are discovered from successful searches. Current category names could not be verified and are not guessed; refresh options after searching."
		case "yts":
			note += " Movie variants use the API's quality field; unknown qualities remain available under Movies."
		case "foss", "arch", "animetosho", "mikan", "eztv", "byrutor", "fitgirl", "kiwix", "linuxtracker":
			note += " This interface has no finer category taxonomy."
		}
		profile := providerProfiles[provider.id]
		status, weight, latencyMs, _ := s.providerStatusAndWeight(provider.id, nil)
		protocol := "bt"
		switch provider.id {
		case "ed2k":
			protocol = "ed2k"
		case "kad":
			protocol = "kad"
		}
		options.Providers = append(options.Providers, searchProviderOption{
			ID:                provider.id,
			Name:              provider.name,
			Protocol:          protocol,
			Domains:           slices.Clone(profile.domains),
			Weight:            weight,
			Status:            status,
			LatencyMs:         latencyMs,
			PreferredHost:     s.providerPreferredHost(provider.id),
			Categories:        append([]int{}, provider.categories...),
			CategoryFiltering: filtering,
			CategoryNote:      note,
		})
	}
	return options
}

type searchSelection struct {
	query      string
	page       int
	providers  map[string]bool
	categories []int
}

func parseSearchSelection(rawQuery string, providers []searchProvider) (searchSelection, error) {
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return searchSelection{}, errors.New("Malformed search query parameters")
	}
	for key := range values {
		switch key {
		case "q", "page", "provider", "category":
		default:
			return searchSelection{}, errors.New("Unknown search parameter: " + boundedLabel(key))
		}
	}
	query := strings.TrimSpace(values.Get("q"))
	if len(values["q"]) != 1 || !utf8.ValidString(query) || len(query) < 2 || len(query) > 200 ||
		strings.ContainsFunc(values.Get("q"), unicode.IsControl) {
		return searchSelection{}, errors.New("Use a search of 2-200 characters without control characters")
	}
	page := 1
	if pages, ok := values["page"]; ok {
		page, err = strconv.Atoi(values.Get("page"))
		if len(pages) != 1 || err != nil || page < 1 || page > 1000 || strconv.Itoa(page) != pages[0] {
			return searchSelection{}, errors.New("Use a page between 1 and 1000")
		}
	}
	selection := searchSelection{query: query, page: page, providers: make(map[string]bool)}
	for _, id := range values["provider"] {
		if !slices.ContainsFunc(providers, func(provider searchProvider) bool { return provider.id == id }) {
			return searchSelection{}, errors.New("Unknown search provider: " + boundedLabel(id))
		}
		selection.providers[id] = true
	}
	for _, value := range values["category"] {
		id, err := strconv.Atoi(value)
		_, known := searchCategoriesByID[id]
		if !known {
			known = slices.ContainsFunc(providers, func(provider searchProvider) bool { return slices.Contains(provider.categories, id) })
		}
		if err != nil || strconv.Itoa(id) != value || !known {
			return searchSelection{}, errors.New("Unknown or invalid search category: " + boundedLabel(value))
		}
		if !slices.Contains(selection.categories, id) {
			selection.categories = append(selection.categories, id)
		}
	}
	selection.categories = canonicalSearchCategories(selection.categories)
	return selection, nil
}

type searchCategoriesContextKey struct{}

func selectedSearchCategories(ctx context.Context) []int {
	categories, _ := ctx.Value(searchCategoriesContextKey{}).([]int)
	return categories
}

func searchCategoryKey(categories []int) string {
	values := make([]string, len(categories))
	for index, category := range categories {
		values[index] = strconv.Itoa(category)
	}
	return strings.Join(values, ",")
}

func matchesSearchCategories(categories, selected []int) bool {
	if len(selected) == 0 {
		return true
	}
	for _, category := range categories {
		for _, requested := range selected {
			if categoryIncludes(requested, category) {
				return true
			}
		}
	}
	return false
}

func filterSearchResults(results []searchResult, categories []int) []searchResult {
	if len(categories) == 0 {
		return results
	}
	filtered := make([]searchResult, 0, len(results))
	for _, result := range results {
		if matchesSearchCategories(result.Categories, categories) {
			filtered = append(filtered, result)
		}
	}
	return filtered
}
