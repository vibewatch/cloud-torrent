package server

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func taxonomyFixture(category nativeSearchCategory, r *http.Request) string {
	const hash = "1111111111111111111111111111111111111111"
	const magnet = "magnet:?xt=urn:btih:" + hash
	jsonString := func(value string) string {
		encoded, _ := json.Marshal(value)
		return string(encoded)
	}
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(category.key))
	xmlKey := escaped.String()
	rssItem := `<rss><channel><item><title>example</title><link>` + magnet + `</link><category>` + xmlKey +
		`</category><categoryId>` + xmlKey + `</categoryId><infohash>` + hash + `</infohash></item></channel></rss>`
	switch category.Provider {
	case "archive":
		return `{"response":{"docs":[{"identifier":"example","title":"example","mediatype":` + jsonString(category.key) + `}]}}`
	case "nyaa", "torlock":
		return rssItem
	case "yts":
		return `{"status":"ok","data":{"movies":[{"title":"example","torrents":[{"hash":"` + hash + `","quality":` + jsonString(category.key) + `}]}]}}`
	case "knaben":
		return `{"hits":[{"title":"example","hash":"` + hash + `","categoryId":[` + category.key + `]}]}`
	case "subsplease":
		return `{"example":{"episode":` + jsonString(category.key) + `,"downloads":[{"magnet":"` + magnet + `"}]}}`
	case "yourbittorrent":
		return `{"status":"ok","results":[{"name":"example","infohash":"` + hash + `","category":` + jsonString(category.key) + `}]}`
	case "bangumi":
		return `{"success":true,"torrents":[{"title":"example","infoHash":"` + hash + `","category_tag_id":` + jsonString(category.key) + `}]}`
	case "academic":
		return rssItem
	case "acgrip":
		return `<rss><channel><item><title>example</title><enclosure url="https://acg.rip/t/1.torrent"/></item></channel></rss>`
	case "anirena":
		return `<rss><channel><item><title>example</title><category>` + xmlKey +
			`</category><enclosure url="https://www.anirena.com/torrents/1.torrent"/></item></channel></rss>`
	case "apibay":
		return `[{"id":"1","name":"example","info_hash":"` + hash + `","category":` + jsonString(category.key) + `}]`
	case "torrentdownloads":
		if r.URL.Path == "/rss.xml" {
			return `<rss><channel><item><title>example</title><link>/torrent/1/example</link><info_hash>` + hash + `</info_hash></item></channel></rss>`
		}
		return `<h1 class="movies"><img src="/icons/menu_icon` + category.key + `.png"/></h1>`
	case "1337x":
		if strings.HasPrefix(r.URL.Path, "/search/") {
			return `<table><tr><td><a href="/sub/` + category.key + `/">Category</a><a href="/torrent/1/example/">example</a></td></tr></table>`
		}
	case "limetorrents":
		if strings.HasPrefix(r.URL.Path, "/search/") {
			return `<table><tr><td><a href="/example-torrent-1.html">example</a></td><td>Today - in ` + xmlKey + `</td></tr></table>`
		}
	case "torrentgalaxy":
		if strings.HasPrefix(r.URL.Path, "/get-posts/") {
			return `<div class="tgxtablerow"><a href="/get-posts/category:` + xmlKey + `">Category</a><a href="/post-detail/1/example/">example</a></div>`
		}
	case "therarbg":
		return `{"links":{"next":null},"results":[{"pk":"1","n":"example","c":` + jsonString(category.key) + `,"s":1048576,"se":12,"le":1,"a":1756987200,"h":"` + hash + `"}]}`
	case "rutor":
		return `<table><tr class="gai"><td>01 Sep 25</td><td><a href="` + magnet + `">M</a> <a href="/torrent/1/example">example</a></td><td>10 MB</td><td><span class="green">10</span> <span class="red">1</span></td></tr></table>`
	case "dmhy":
		return `<rss><channel><item><title>example</title><link>https://share.dmhy.org/topics/view/1.html</link><category domain="https://share.dmhy.org/topics/list/sort_id/` + xmlKey + `">cat</category><enclosure url="` + magnet + `" length="1048576"/></item></channel></rss>`
	case "tokyotosho":
		return `<rss><channel><item><title>example</title><link>` + magnet + `</link><category>` + xmlKey + `</category><description>Size: 10MB</description></item></channel></rss>`
	case "52bt":
		return `<article class="resource-card"><a href="/hash/` + hash + `">example</a><div>Size: 10 MB Added: 2025-09-01</div></article>`
	}
	return `<a href="` + magnet + `">Magnet</a>`
}

func unlimitedTaxonomyServer(transport roundTripFunc) *Server {
	s := &Server{remote: &http.Client{Transport: transport}}
	s.torlockOnce.Do(func() { s.torlockLimiter = rate.NewLimiter(rate.Inf, 1) })
	s.bitSearchOnce.Do(func() { s.bitSearchLimiter = rate.NewLimiter(rate.Inf, 1) })
	s.knabenOnce.Do(func() {
		s.knaben = &knabenProvider{
			limiter: rate.NewLimiter(rate.Inf, 1), cache: make(map[string]knabenCacheEntry),
			inflight: make(map[string]*knabenCall), acquire: s.acquireProviderSlot, release: s.releaseProviderSlot,
		}
	})
	return s
}

func TestSearchTaxonomyEveryNativeCategoryIsSelectable(t *testing.T) {
	hosts := map[string]string{
		"archive": "archive.org", "nyaa": "nyaa.si", "yts": "movies-api.accel.li",
		"knaben": "api.knaben.org", "subsplease": "subsplease.org", "yourbittorrent": "yourbittorrent.com",
		"bangumi": "bangumi.moe", "academic": "academictorrents.com", "torlock": "www.torlock.com",
		"acgrip": "acg.rip", "anirena": "www.anirena.com", "apibay": "apibay.org",
		"torrentdownloads": "www.torrentdownloads.pro", "1337x": "1337x.to",
		"limetorrents": "www.limetorrents.fun", "torrentgalaxy": "torrentgalaxy.info",
		"therarbg": "therarbg.com", "rutor": "rutor.is", "dmhy": "share.dmhy.org",
		"tokyotosho": "www.tokyotosho.se", "52bt": "ytxwhdnw.529075.xyz",
	}
	for _, category := range nativeSearchCategories {
		t.Run(category.Provider+"/"+category.key, func(t *testing.T) {
			calls := 0
			s := unlimitedTaxonomyServer(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Host != hosts[category.Provider] {
					t.Errorf("selected native category executed another provider: %s", r.URL)
				}
				switch category.Provider {
				case "nyaa":
					if r.URL.Query().Get("c") != category.key {
						t.Errorf("wrong native category: %s", r.URL)
					}
				case "torlock", "apibay":
					if r.URL.Query().Get("cat") != category.key {
						t.Errorf("wrong native category: %s", r.URL)
					}
				case "archive":
					if !strings.Contains(r.URL.Query().Get("q"), "mediatype:"+category.key) {
						t.Errorf("missing native media type: %s", r.URL)
					}
				case "acgrip":
					if r.URL.Path != "/"+category.key+".xml" {
						t.Errorf("RSS did not select the requested category: %s", r.URL)
					}
				case "therarbg":
					if !strings.Contains(r.URL.Path, "category:"+category.key+":") {
						t.Errorf("TheRARBG did not select requested category: %s", r.URL)
					}
				case "rutor":
					if !strings.HasPrefix(r.URL.Path, "/search/0/"+category.key+"/") {
						t.Errorf("RuTor did not select requested category: %s", r.URL)
					}
				case "dmhy":
					if r.URL.Query().Get("sort_id") != category.key {
						t.Errorf("DMHY did not select requested category: %s", r.URL)
					}
				case "tokyotosho":
					if r.URL.Query().Get("type") != category.key {
						t.Errorf("Tokyo Toshokan did not select requested category: %s", r.URL)
					}
				case "52bt":
					if !strings.Contains(r.URL.Path, "-"+category.key+"-2-1.html") {
						t.Errorf("52BT did not select requested category: %s", r.URL)
					}
				case "knaben":
					var body struct {
						Categories []int `json:"categories"`
						HideUnsafe bool  `json:"hide_unsafe"`
						HideXXX    *bool `json:"hide_xxx"`
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					var expected []int
					for _, key := range nativeCategoryKeys("knaben", []int{category.ID}) {
						id, _ := strconv.Atoi(key)
						expected = append(expected, id)
					}
					if !slices.Equal(body.Categories, expected) || !body.HideUnsafe || body.HideXXX == nil || *body.HideXXX {
						t.Errorf("incorrect Knaben category/safety request: %+v", body)
					}
				}
				return searchHTTPResponse(taxonomyFixture(category, r)), nil
			})
			response := filteredSearch(t, s, "category="+strconv.Itoa(category.ID))
			if len(response.Results) != 1 ||
				!slices.Contains(response.Results[0].Categories, category.ID) || calls == 0 {
				t.Fatalf("native category was cosmetic, excluded, or lost: %+v calls=%d", response, calls)
			}
			if !matchesSearchCategories(response.Results[0].Categories, []int{category.common}) {
				t.Fatalf("common category identity lost: %+v", response.Results[0])
			}
		})
	}
}

func TestSearchTaxonomyHierarchyAndStableNamespaces(t *testing.T) {
	s := &Server{}
	providers := s.searchProviders()
	seen := make(map[int]bool)
	for _, category := range searchCategories {
		if seen[category.ID] {
			t.Fatalf("category ID collision: %+v", category)
		}
		seen[category.ID] = true
		if category.Parent != 0 {
			if _, ok := searchCategoriesByID[category.Parent]; !ok {
				t.Fatalf("unknown category parent: %+v", category)
			}
			selection, err := parseSearchSelection(fmt.Sprintf("q=example&category=%d&category=%d&category=%d",
				category.ID, category.Parent, category.ID), providers)
			if err != nil || !slices.Equal(selection.categories, []int{category.Parent}) {
				t.Fatalf("parent/leaf canonicalization failed: %+v %+v %v", category, selection, err)
			}
		}
		if category.Provider == "" {
			continue
		}
		base := searchCategoryNamespaces[category.Provider]
		if category.ID < base || category.ID >= base+1_000_000 {
			t.Fatalf("native ID escaped its namespace: %+v", category)
		}
		provider := slices.IndexFunc(providers, func(p searchProvider) bool { return p.id == category.Provider })
		if provider < 0 || !slices.Contains(providers[provider].categories, category.ID) {
			t.Fatalf("registered native category not advertised by its provider: %+v", category)
		}
	}
	for _, tc := range []struct {
		provider, key string
		id            int
	}{
		{"nyaa", "1_2", 2_000_102}, {"knaben", "5001000", 4_005_001},
		{"bangumi", "549ef207fe682f7549f1ea90", 8_000_001}, {"apibay", "501", 17_000_501},
		{"1337x", "48", 20_000_048}, {"torlock", "6000", 13_006_000},
	} {
		if categories := nativeResultCategories(tc.provider, tc.key); len(categories) == 0 || categories[0] != tc.id {
			t.Fatalf("stable native identifier changed: %+v => %v", tc, categories)
		}
	}
	for _, pair := range [][2]int{{9000, 5070}, {5000, 2_000_102}, {17_000_200, 17_000_211}, {8000, 9_000_003}} {
		if !categoryIncludes(pair[0], pair[1]) || categoryIncludes(pair[1], pair[0]) {
			t.Fatalf("incorrect parent/leaf direction: %v", pair)
		}
	}
}

func TestSearchTaxonomyUnfilteredKeepsAdultAndUnknownMetadata(t *testing.T) {
	fixtures := map[string]string{
		"apibay": `[{"id":"1","name":"example 1","info_hash":"1111111111111111111111111111111111111111","category":"501"},
			{"id":"2","name":"example 2","info_hash":"2222222222222222222222222222222222222222","category":"99999"}]`,
		"knaben": `{"hits":[{"title":"example 1","hash":"1111111111111111111111111111111111111111","categoryId":[5001000]},
			{"title":"example 2","hash":"2222222222222222222222222222222222222222","categoryId":[99999999]}]}`,
		"yourbittorrent": `{"status":"ok","results":[
			{"name":"example 1","infohash":"1111111111111111111111111111111111111111","category":"Adult"},
			{"name":"example 2","infohash":"2222222222222222222222222222222222222222","category":"Unpublished"}]}`,
		"torlock": `<rss><channel>
			<item><title>example 1</title><link>magnet:?xt=urn:btih:1111111111111111111111111111111111111111</link><category>6000</category></item>
			<item><title>example 2</title><link>magnet:?xt=urn:btih:2222222222222222222222222222222222222222</link><category>Unpublished</category></item></channel></rss>`,
		"bitsearch": `{"success":true,"results":[
			{"title":"example 1","infohash":"1111111111111111111111111111111111111111","category":10},
			{"title":"example 2","infohash":"2222222222222222222222222222222222222222"}]}`,
	}
	for provider, fixture := range fixtures {
		t.Run(provider, func(t *testing.T) {
			s := unlimitedTaxonomyServer(func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Has("cat") {
					t.Errorf("unfiltered request sent a category allowlist: %s", r.URL)
				}
				if provider == "knaben" {
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					if body["hide_xxx"] != false || body["categories"] != nil || body["hide_unsafe"] != true {
						t.Errorf("unfiltered Knaben request excludes categories or disables malware protection: %+v", body)
					}
				}
				return searchHTTPResponse(fixture), nil
			})
			response := filteredSearch(t, s, "provider="+provider)
			if len(response.Results) != 2 || len(response.Results[1].Categories) != 0 {
				t.Fatalf("unfiltered categories were dropped or fabricated: %+v", response)
			}
			if provider != "bitsearch" && !slices.Contains(response.Results[0].Categories, 6000) {
				t.Fatalf("adult category identity lost: %+v", response.Results[0])
			}
		})
	}
}

func TestSearchTaxonomyBitSearchDiscoversNumericCategories(t *testing.T) {
	var calls atomic.Int32
	s := unlimitedTaxonomyServer(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return searchHTTPResponse(`{"success":true,"results":[
			{"title":"example 1","infohash":"1111111111111111111111111111111111111111","category":10},
			{"title":"example 2","infohash":"2222222222222222222222222222222222222222","category":5}]}`), nil
	})
	all := filteredSearch(t, s, "provider=bitsearch")
	if len(all.Results) != 2 {
		t.Fatalf("BitSearch dropped a numeric category: %+v", all)
	}
	w := httptest.NewRecorder()
	s.serveSearchOptions(w, httptest.NewRequest(http.MethodGet, "/api/search/options", nil))
	var options searchOptions
	if err := json.Unmarshal(w.Body.Bytes(), &options); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{18_000_005, 18_000_010} {
		if !slices.ContainsFunc(options.Categories, func(category searchCategory) bool {
			return category.ID == id && category.Provider == "bitsearch" && category.Parent == 0
		}) {
			t.Fatalf("observed native category not advertised: %d", id)
		}
	}
	selected := filteredSearch(t, s, "provider=bitsearch&category=18000010")
	if len(selected.Results) != 1 || selected.Results[0].Name != "example 1" || calls.Load() != 2 {
		t.Fatalf("BitSearch numeric filter/cache failed: %+v calls=%d", selected, calls.Load())
	}
	cache := s.searchCaches["bitsearch"]
	cache.mu.Lock()
	cache.entries = make(map[string]providerSearchCacheEntry)
	cache.mu.Unlock()
	if categories := s.observedSearchCategories(); len(categories) != 2 {
		t.Fatalf("cache eviction invalidated previously advertised IDs: %+v", categories)
	}
}

func TestSearchTaxonomyHTMLUnfilteredKeepsAllCategories(t *testing.T) {
	fixtures := map[string]string{
		"1337x": `<table>
			<tr><td><a href="/sub/48/">Category</a><a href="/torrent/1/example/">example 1</a></td></tr>
			<tr><td><a href="/sub/40/">Category</a><a href="/torrent/2/example/">example 2</a></td></tr>
			<tr><td><a href="/torrent/3/example/">example 3</a></td></tr></table>`,
		"limetorrents": `<table>
			<tr><td><a href="/example-torrent-1.html">example 1</a></td><td>Today - in XXX</td></tr>
			<tr><td><a href="/example-torrent-2.html">example 2</a></td><td>Today - in Other</td></tr>
			<tr><td><a href="/example-torrent-3.html">example 3</a></td><td>Today</td></tr></table>`,
		"torrentgalaxy": `<div class="tgxtablerow"><a href="/get-posts/category:XXX">Category</a><a href="/post-detail/1/example/">example 1</a></div>
			<div class="tgxtablerow"><a href="/get-posts/category:Other">Category</a><a href="/post-detail/2/example/">example 2</a></div>
			<div class="tgxtablerow"><a href="/post-detail/3/example/">example 3</a></div>`,
	}
	for provider, fixture := range fixtures {
		t.Run(provider, func(t *testing.T) {
			s := unlimitedTaxonomyServer(func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Path, "/search/") || strings.HasPrefix(r.URL.Path, "/get-posts/") {
					return searchHTTPResponse(fixture), nil
				}
				id := 3
				if strings.Contains(r.URL.Path, "1") {
					id = 1
				} else if strings.Contains(r.URL.Path, "2") {
					id = 2
				}
				return searchHTTPResponse(fmt.Sprintf(`<a href="magnet:?xt=urn:btih:%040x">Magnet</a>`, id)), nil
			})
			response := filteredSearch(t, s, "provider="+provider)
			if len(response.Results) != 3 || len(response.Results[2].Categories) != 0 {
				t.Fatalf("HTML categories were excluded or unknown metadata invented: %+v", response)
			}
			if provider != "limetorrents" && !slices.Contains(response.Results[0].Categories, 6000) {
				t.Fatalf("adult category metadata lost: %+v", response.Results[0])
			}
		})
	}
}

func TestSearchTaxonomyNativeKnabenCacheIsolation(t *testing.T) {
	var requests [][]int
	s := unlimitedTaxonomyServer(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Categories []int `json:"categories"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		requests = append(requests, body.Categories)
		return searchHTTPResponse(`{"hits":[{"title":"example","hash":"1111111111111111111111111111111111111111","categoryId":[5001000]}]}`), nil
	})
	for _, filter := range []string{"", "&category=6000", "&category=4005001", "&category=4005000&category=4005001", "&category=4005000"} {
		response := filteredSearch(t, s, "provider=knaben"+filter)
		if len(response.Results) != 1 {
			t.Fatalf("native/parent/adult filtering failed: %s %+v", filter, response)
		}
	}
	adultFamily := []int{5000000, 5001000, 5002000, 5003000, 5004000, 5005000}
	if len(requests) != 4 || len(requests[0]) != 0 ||
		!slices.Equal(requests[1], adultFamily) || !slices.Equal(requests[2], []int{5001000}) ||
		!slices.Equal(requests[3], adultFamily) {
		t.Fatalf("Knaben category caches mixed requests: %v", requests)
	}
}

func TestSearchTaxonomyACGRipMixedFeedsAndFailures(t *testing.T) {
	var paths []string
	s := unlimitedTaxonomyServer(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.Path)
		return searchHTTPResponse(`<rss><channel><item><title>example</title><enclosure url="https://acg.rip/t` + r.URL.Path + `.torrent"/></item></channel></rss>`), nil
	})
	response := filteredSearch(t, s, "provider=acgrip&category=14000001&category=14000004")
	if len(response.Results) != 2 || !slices.Equal(paths, []string{"/1.xml", "/4.xml"}) {
		t.Fatalf("mixed ACG.RIP selection did not use both scoped feeds: %+v %v", response, paths)
	}
	filteredSearch(t, s, "provider=acgrip&category=14000004&category=14000001")
	filteredSearch(t, s, "provider=acgrip")
	if !slices.Equal(paths, []string{"/1.xml", "/4.xml", "/.xml"}) {
		t.Fatalf("ACG.RIP category/unfiltered caches were mixed: %v", paths)
	}
	s = unlimitedTaxonomyServer(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("offline")
	})
	w := httptest.NewRecorder()
	s.serveSearch(w, httptest.NewRequest(http.MethodGet, "/api/search?q=example&provider=acgrip&category=14000001", nil))
	if w.Code != http.StatusBadGateway {
		t.Fatalf("category feed failure was masked: %d %s", w.Code, w.Body)
	}
}

func TestSearchTaxonomyCanceledFilteredCacheWaiter(t *testing.T) {
	s := &Server{}
	ctx, cancel := context.WithCancel(context.Background())
	ctx = context.WithValue(ctx, searchCategoriesContextKey{}, []int{17_000_501})
	cancel()
	_, _, err := s.cachedProviderSearch(ctx, "apibay", "example", 1, time.Minute,
		func(context.Context) ([]searchResult, bool, error) {
			t.Error("canceled category request executed")
			return nil, false, nil
		})
	if err != context.Canceled {
		t.Fatalf("category request lost cancellation: %v", err)
	}
}

func TestSearchOptionsOfflineProtocolContract(t *testing.T) {
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("offline options/incompatible selection contacted a provider: %s", r.URL)
		return nil, fmt.Errorf("unexpected outbound request")
	})}}
	var first string
	for range 2 {
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/search/options", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("options failed: %d %s", w.Code, w.Body)
		}
		if first == "" {
			first = w.Body.String()
		} else if first != w.Body.String() {
			t.Fatal("offline options are not deterministic")
		}
	}
	var options searchOptions
	if err := json.Unmarshal([]byte(first), &options); err != nil {
		t.Fatal(err)
	}
	providers := make(map[string]bool)
	for _, provider := range options.Providers {
		providers[provider.ID] = true
	}
	categories := make(map[int]searchCategory)
	for _, category := range options.Categories {
		if category.ID <= 0 || int64(category.ID) > 1<<53-1 {
			t.Fatalf("category ID is not a positive JS-safe integer: %+v", category)
		}
		if _, exists := categories[category.ID]; exists {
			t.Fatalf("duplicate category ID: %+v", category)
		}
		if category.Provider != "" && !providers[category.Provider] {
			t.Fatalf("unknown category provider: %+v", category)
		}
		categories[category.ID] = category
		encoded, _ := json.Marshal(category)
		if category.Parent == 0 && strings.Contains(string(encoded), `"parent"`) {
			t.Fatalf("root parent must be omitted, not zero: %s", encoded)
		}
	}
	for _, category := range categories {
		seen := map[int]bool{category.ID: true}
		for parent := category.Parent; parent != 0; parent = categories[parent].Parent {
			if _, exists := categories[parent]; !exists || seen[parent] {
				t.Fatalf("missing or cyclic category parent: %+v", category)
			}
			seen[parent] = true
		}
	}
	for _, provider := range options.Providers {
		seen := make(map[int]bool)
		for _, id := range provider.Categories {
			if _, exists := categories[id]; !exists || seen[id] {
				t.Fatalf("provider category reference is unknown or duplicated: %+v", provider)
			}
			seen[id] = true
		}
	}
	for _, category := range []int{6000, 1_000_004} {
		response := filteredSearch(t, s, "provider=yts&category="+strconv.Itoa(category))
		if len(response.Results) != 0 || response.More || len(response.Warnings) == 0 {
			t.Fatalf("incompatible native/adult YTS selection was not empty: %+v", response)
		}
	}
}
