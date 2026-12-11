package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/net/html"
	"golang.org/x/time/rate"
)

func filteredSearch(t *testing.T, s *Server, params string) searchResponse {
	t.Helper()
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/search?q=example&"+params, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("search failed: %d %s", w.Code, w.Body)
	}
	var response searchResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Results == nil {
		t.Fatal("results must be an array, including empty selections")
	}
	return response
}

func TestSearchOptionsAuthenticatedReadOnly(t *testing.T) {
	s := &Server{Auth: "user:password"}
	for _, tc := range []struct {
		method string
		auth   bool
		status int
	}{
		{http.MethodGet, false, http.StatusUnauthorized},
		{http.MethodGet, true, http.StatusOK},
		{http.MethodPost, true, http.StatusMethodNotAllowed},
		{http.MethodHead, true, http.StatusMethodNotAllowed},
	} {
		r := httptest.NewRequest(tc.method, "/api/search/options", nil)
		if tc.auth {
			r.SetBasicAuth("user", "password")
		}
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%s auth=%v: %d %s", tc.method, tc.auth, w.Code, w.Body)
		}
		if tc.status != http.StatusOK {
			continue
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("options must use normal authenticated API cache policy")
		}
		var options searchOptions
		if err := json.Unmarshal(w.Body.Bytes(), &options); err != nil {
			t.Fatal(err)
		}
		expected := strings.Fields("archive nyaa yts knaben animetosho subsplease yourbittorrent bangumi academic foss arch torrentscsv torlock acgrip mikan anirena apibay bitsearch torrentdownloads 1337x limetorrents torrentgalaxy therarbg eztv rutor byrutor fitgirl kiwix linuxtracker dmhy tokyotosho 52bt ed2k kad")
		if len(options.Providers) != len(expected) || len(options.Categories) != len(searchCategories) {
			t.Fatalf("incomplete options: %+v", options)
		}
		for index, provider := range options.Providers {
			if provider.ID != expected[index] || provider.Name == "" || provider.Categories == nil ||
				provider.CategoryFiltering == "" || provider.CategoryNote == "" ||
				provider.Weight <= 0 || provider.Status == "" || len(provider.Domains) == 0 {
				t.Fatalf("invalid provider capabilities: %+v", provider)
			}
			if provider.ID != "bitsearch" && (len(provider.Categories) == 0) != (provider.CategoryFiltering == "none") {
				t.Fatalf("misleading category capability: %+v", provider)
			}
			for _, category := range provider.Categories {
				if !slices.ContainsFunc(options.Categories, func(option searchCategory) bool { return option.ID == category }) {
					t.Fatalf("provider advertises unsupported category %d", category)
				}
			}
		}
	}
}

func TestSearchFilterRejectsInvalidParametersBeforeRequests(t *testing.T) {
	var calls atomic.Int32
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return searchHTTPResponse(""), nil
	})}}
	for _, query := range []string{
		"q=example&provider=missing", "q=example&provider=", "q=example&provider=Nyaa",
		"q=example&category=", "q=example&category=2000,3000", "q=example&category=666666",
		"q=example&category=-2000", "q=example&category=2000.0", "q=example&category=02000",
		"q=example&category=%2B2000", "q=example&category=9999999999999999999999999999999",
		"q=example&category=unknown", "q=example&category=2000&category=666666",
		"q=example&provider=nyaa&provider=missing", "q=example&category=%zz",
		"q=example;provider=nyaa", "q=example&q=other", "q=example&page=1&page=2",
		"q=example&page=", "q=example&page=0", "q=example&page=1001", "q=example&page=1.5",
		"q=example%00", "q=exam%0Aple", "q=example%0A", "q=exam%FFple", "q=example&categories=2000",
	} {
		t.Run(query, func(t *testing.T) {
			w := httptest.NewRecorder()
			s.serveSearch(w, httptest.NewRequest(http.MethodGet, "/api/search?"+query, nil))
			if w.Code != http.StatusBadRequest || strings.TrimSpace(w.Body.String()) == "" {
				t.Fatalf("invalid search accepted: %d %s", w.Code, w.Body)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatal("invalid filters triggered upstream requests")
	}
}

func TestSearchFilterOnlySelectedProvidersExecute(t *testing.T) {
	var nyaa, yts atomic.Int32
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "nyaa.si":
			nyaa.Add(1)
			return searchHTTPResponse(`<rss><channel><item><title>example</title>
				<link>magnet:?xt=urn:btih:1111111111111111111111111111111111111111</link>
				<categoryId>1_2</categoryId></item></channel></rss>`), nil
		case "movies-api.accel.li":
			yts.Add(1)
			return searchHTTPResponse(`{"status":"error"}`), nil
		default:
			t.Errorf("unselected provider executed: %s", r.URL)
			return nil, fmt.Errorf("unexpected provider")
		}
	})}}
	response := filteredSearch(t, s, "provider=nyaa&provider=nyaa&provider=yts")
	if nyaa.Load() != 1 || yts.Load() != 1 || len(response.Results) != 1 ||
		!slices.Equal(response.Warnings, []string{"YTS search is unavailable"}) {
		t.Fatalf("selection did not isolate execution/failures: %+v, calls=%d/%d", response, nyaa.Load(), yts.Load())
	}
	if !slices.Contains(response.Results[0].Categories, 5070) {
		t.Fatalf("missing normalized categories: %+v", response.Results[0])
	}
}

func TestSearchFilterUnsupportedAndExhaustedSelections(t *testing.T) {
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("incompatible or exhausted selection executed: %s", r.URL)
		return nil, fmt.Errorf("unexpected provider")
	})}}
	for _, selection := range []string{
		"provider=yts&category=4000",
		"provider=knaben&category=9000003",
		"provider=torrentscsv&category=5000&category=5070",
		"provider=nyaa&page=2",
		"provider=nyaa&provider=yts&category=5070&page=2",
		"provider=apibay&page=6",
	} {
		response := filteredSearch(t, s, selection)
		if len(response.Results) != 0 || response.More || len(response.Warnings) == 0 {
			t.Fatalf("empty selection incorrectly fell back: %s %+v", selection, response)
		}
		for _, warning := range response.Warnings {
			if strings.Contains(warning, "unavailable") {
				t.Fatalf("nonparticipating provider reported unavailable: %s", warning)
			}
		}
	}
}

func TestSearchFilterTorlockNativeCategoriesAndCacheSeparation(t *testing.T) {
	var requests []string
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "www.torlock.com" || r.URL.Query().Get("offset") != "0" {
			t.Errorf("unexpected Torlock request: %s", r.URL)
		}
		requests = append(requests, r.URL.Query().Get("cat"))
		return searchHTTPResponse(`<rss xmlns:t="urn:torznab"><channel>
			<item><title>Movie</title><link>magnet:?xt=urn:btih:1111111111111111111111111111111111111111</link><category>2040</category></item>
			<item><title>Music</title><link>magnet:?xt=urn:btih:2222222222222222222222222222222222222222</link><t:attr name="category" value="3010"/></item>
			<item><title>Movie unknown</title><link>magnet:?xt=urn:btih:3333333333333333333333333333333333333333</link></item>
			<item><title>Adult</title><link>magnet:?xt=urn:btih:4444444444444444444444444444444444444444</link><category>2000</category><category>6010</category></item>
			</channel></rss>`), nil
	})}}
	s.torlockOnce.Do(func() { s.torlockLimiter = rate.NewLimiter(rate.Inf, 1) })
	for _, tc := range []struct {
		selection string
		count     int
	}{
		{"", 4},
		{"&category=2000", 2},
		{"&category=2000&category=2000", 2},
		{"&category=2000&category=3000", 3},
		{"&category=3000&category=2000", 3},
		{"&category=5070&category=5000", 0},
		{"&category=5000", 0},
		{"", 4},
	} {
		response := filteredSearch(t, s, "provider=torlock"+tc.selection)
		if len(response.Results) != tc.count || len(response.Warnings) != 0 {
			t.Fatalf("wrong Torlock categories %s: %+v", tc.selection, response)
		}
	}
	if !slices.Equal(requests, []string{"", "2000", "2000,3000", "5000"}) {
		t.Fatalf("native/category cache identity mismatch: %v", requests)
	}
}

func TestSearchFilterNyaaMixedCategoriesAndHybridMagnets(t *testing.T) {
	v2 := "magnet:?xt=urn:btmh:1220" + strings.Repeat("a", 64)
	hybrid := v2 + "&amp;xt=urn:btih:" + strings.Repeat("b", 40)
	nativeCategory := ""
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("c") != nativeCategory {
			t.Errorf("unexpected native Nyaa category: %s, want %s", r.URL, nativeCategory)
		}
		return searchHTTPResponse(`<rss><channel>
			<item><title>Anime</title><link>` + hybrid + `</link><categoryId>1_2</categoryId></item>
			<item><title>Same v2</title><link>` + v2 + `</link><categoryId>1_2</categoryId></item>
			<item><title>Software</title><link>magnet:?xt=urn:btih:2222222222222222222222222222222222222222</link><categoryId>6_1</categoryId></item>
			<item><title>Anime.mp4 unclassified</title><link>magnet:?xt=urn:btih:3333333333333333333333333333333333333333</link></item>
			<item><title>Mixed live action</title><link>magnet:?xt=urn:btih:4444444444444444444444444444444444444444</link><categoryId>4_1</categoryId></item>
			</channel></rss>`), nil
	})}}
	for _, tc := range []struct {
		filter string
		count  int
		native string
	}{
		{"", 4, "0_0"}, {"&category=4000", 1, "6_0"}, {"&category=5070", 1, "1_0"},
		{"&category=5000", 1, "1_0"}, {"&category=4000&category=5070", 2, "0_0"},
	} {
		nativeCategory = tc.native
		response := filteredSearch(t, s, "provider=nyaa"+tc.filter)
		if len(response.Results) != tc.count || response.More {
			t.Fatalf("Nyaa strict filtering/deduplication failed: %s %+v", tc.filter, response)
		}
		if strings.Contains(tc.filter, "5070") && (!strings.Contains(response.Results[0].Magnet, "urn:btmh:") ||
			!strings.Contains(response.Results[0].Magnet, "urn:btih:")) {
			t.Fatal("category filtering lost the hybrid magnet")
		}
	}
	if nyaaNativeCategory([]int{5070}) != "1_0" || nyaaNativeCategory([]int{4000}) != "6_0" ||
		nyaaNativeCategory([]int{4000, 5070}) != "0_0" {
		t.Fatal("invalid Nyaa native category mapping")
	}
}

func TestSearchFilterAPIBayBeforeLocalPagination(t *testing.T) {
	var payload strings.Builder
	payload.WriteByte('[')
	for index := range 30 {
		if index != 0 {
			payload.WriteByte(',')
		}
		category := "303"
		if index < 10 {
			category = "201"
		}
		fmt.Fprintf(&payload, `{"id":"%d","name":"example %d","info_hash":"%040x","category":"%s"}`, index+1, index, index+1, category)
	}
	payload.WriteByte(']')
	var native []string
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		native = append(native, r.URL.Query().Get("cat"))
		return searchHTTPResponse(payload.String()), nil
	})}}
	for _, tc := range []struct {
		filter string
		count  int
		more   bool
	}{
		{"&category=4000&page=1", 20, false},
		{"&category=4000&page=2", 0, false},
		{"&page=1", 20, true},
		{"&page=2", 10, false},
		{"&category=2000&category=4000&page=1", 20, true},
		{"&category=4000&category=2000&page=2", 10, false},
	} {
		response := filteredSearch(t, s, "provider=apibay"+tc.filter)
		if len(response.Results) != tc.count || response.More != tc.more {
			t.Fatalf("APIBay filtered paging failed: %s %+v", tc.filter, response)
		}
	}
	if !slices.Equal(native, []string{"300,401,402", "", "201,202,204,207,209,210,211,300,401,402"}) {
		t.Fatalf("APIBay cache/native separation failed: %v", native)
	}
}

func TestSearchFilterArchiveNativeMediaTypes(t *testing.T) {
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		query := r.URL.Query().Get("q")
		if r.URL.Host != "archive.org" || !strings.Contains(query, "mediatype:audio") ||
			!strings.Contains(query, "mediatype:texts") || !slices.Contains(r.URL.Query()["fl[]"], "mediatype") {
			t.Errorf("Archive did not send native category filters: %s", r.URL)
		}
		return searchHTTPResponse(`{"response":{"numFound":21,"docs":[
			{"identifier":"book","title":"Book","mediatype":"texts"},
			{"identifier":"audio","title":"Music","mediatype":"audio"},
			{"identifier":"software","title":"Software","mediatype":"software"},
			{"identifier":"unknown","title":"Audio.mp3 without metadata"}
		]}}`), nil
	})}}
	response := filteredSearch(t, s, "provider=archive&category=3000&category=7000")
	if len(response.Results) != 2 || !response.More ||
		!slices.Contains(response.Results[0].Categories, 7000) ||
		!slices.Contains(response.Results[1].Categories, 3000) {
		t.Fatalf("Archive filters were cosmetic: %+v", response)
	}
}

func TestSearchFilterMetadataPagesRemainSparse(t *testing.T) {
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "yourbittorrent.com" {
			t.Errorf("unexpected selected provider: %s", r.URL)
		}
		return searchHTTPResponse(`{"status":"ok","total_found":40,"results":[
			{"name":"Film","infohash":"1111111111111111111111111111111111111111","category":"Movies"},
			{"name":"Anime","infohash":"2222222222222222222222222222222222222222","category":"Anime"},
			{"name":"Software.iso","infohash":"3333333333333333333333333333333333333333"},
			{"name":"Adult","infohash":"4444444444444444444444444444444444444444","category":"adult"}
		]}`), nil
	})}}
	empty := filteredSearch(t, s, "provider=yourbittorrent&category=4000")
	if len(empty.Results) != 0 || !empty.More {
		t.Fatalf("unclassified title matched or hid later pages: %+v", empty)
	}
	mixed := filteredSearch(t, s, "provider=yourbittorrent&category=2000&category=5000&page=2")
	if len(mixed.Results) != 2 || mixed.More ||
		!slices.Contains(mixed.Results[1].Categories, 5070) {
		t.Fatalf("mixed category union/TV hierarchy failed: %+v", mixed)
	}
}

func TestSearchFilterDedicatedCatalogCategory(t *testing.T) {
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "fosstorrents.com":
			return searchHTTPResponse(`<rss><channel><item><title>example software</title>
				<link>https://fosstorrents.com/direct-files/example.torrent</link></item></channel></rss>`), nil
		case "archlinux.org":
			return searchHTTPResponse(`{"releases":[{"version":"example","available":true,"torrent_url":"/releng/example.torrent"}]}`), nil
		default:
			t.Errorf("unexpected provider: %s", r.URL)
			return nil, fmt.Errorf("unexpected provider")
		}
	})}}
	response := filteredSearch(t, s, "provider=foss&provider=arch&category=4000")
	if len(response.Results) != 2 {
		t.Fatalf("dedicated catalog filter lost results: %+v", response)
	}
	for _, result := range response.Results {
		if !slices.Equal(result.Categories, []int{4000}) {
			t.Fatalf("dedicated catalog category missing: %+v", result)
		}
	}
}

func TestSearchFilterCatalogBeforePaginationAndSharedCache(t *testing.T) {
	var feed strings.Builder
	feed.WriteString("<rss><channel>")
	for index := range 45 {
		category := "Dataset"
		if index%2 != 0 {
			category = "Paper"
		}
		fmt.Fprintf(&feed, `<item><title>example %d</title><category>%s</category><infohash>%040x</infohash></item>`, index, category, index+1)
	}
	feed.WriteString("</channel></rss>")
	var calls atomic.Int32
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return searchHTTPResponse(feed.String()), nil
	})}}
	first := filteredSearch(t, s, "provider=academic&category=7000&page=1")
	second := filteredSearch(t, s, "provider=academic&category=7000&page=2")
	other := filteredSearch(t, s, "provider=academic&category=8000&page=2")
	unfiltered := filteredSearch(t, s, "provider=academic&page=2")
	if len(first.Results) != 20 || !first.More || len(second.Results) != 2 || second.More ||
		len(other.Results) != 3 || other.More || len(unfiltered.Results) != 20 || !unfiltered.More || calls.Load() != 1 {
		t.Fatalf("catalog pagination/cache mismatch: %d/%d/%d/%d calls=%d",
			len(first.Results), len(second.Results), len(other.Results), len(unfiltered.Results), calls.Load())
	}
	if first.Results[0].Name != "example 1" || second.Results[0].Name != "example 41" {
		t.Fatal("catalog categories were filtered after pagination")
	}
}

func TestSearchFilterHTMLSkipsUnmatchedDetailRequests(t *testing.T) {
	var detailCalls atomic.Int32
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/search/") {
			return searchHTTPResponse(`<html><table>
				<tr><td><a href="/sub/1/">Movies</a><a href="/torrent/1/example/">Movie</a></td></tr>
				<tr><td><a href="/sub/18/">Software</a><a href="/torrent/2/example/">Software</a></td></tr>
				<tr><td><a href="/torrent/3/example/">Software.iso unclassified</a></td></tr>
				</table></html>`), nil
		}
		detailCalls.Add(1)
		if r.URL.Path != "/torrent/2/example/" {
			t.Errorf("unclassified/unmatched candidate was resolved: %s", r.URL)
		}
		return searchHTTPResponse(`<a href="magnet:?xt=urn:btih:1111111111111111111111111111111111111111">Magnet</a>`), nil
	})}}
	response := filteredSearch(t, s, "provider=1337x&category=4000")
	if len(response.Results) != 1 || detailCalls.Load() != 1 || !slices.Contains(response.Results[0].Categories, 4000) {
		t.Fatalf("HTML category filtering failed: %+v calls=%d", response, detailCalls.Load())
	}
}

func TestSearchFilterMetadataMappings(t *testing.T) {
	for _, tc := range []struct {
		name       string
		categories []int
		expected   []int
	}{
		{"apibay TV", apibaySearchCategories("208"), []int{5000}},
		{"apibay movies", apibaySearchCategories("211"), []int{2000}},
		{"apibay mixed video", apibaySearchCategories("200"), []int{9000}},
		{"apibay adult", apibaySearchCategories("501"), []int{6000}},
		{"apibay unknown", apibaySearchCategories("999"), nil},
		{"software", yourBittorrentSearchCategories("Software"), []int{4000}},
		{"unclassified title", yourBittorrentSearchCategories("A movie.mp4"), nil},
		{"anirena audio", aniRenaSearchCategories("", "Size: 12 MiB | Category: Audio / Lossless"), []int{3000}},
		{"anirena anime", aniRenaSearchCategories("", "Size: 12 MiB | Category: Anime"), []int{5070}},
		{"anirena unknown", aniRenaSearchCategories("", "Anime title without category"), nil},
		{"torrentdownloads software", torrentDownloadsSearchCategories(7), []int{4000}},
		{"torrentdownloads other", torrentDownloadsSearchCategories(9), []int{8000}},
	} {
		if (len(tc.expected) == 0 && len(tc.categories) != 0) ||
			(len(tc.expected) != 0 && !slices.Contains(tc.categories, tc.expected[0])) {
			t.Errorf("%s: %v, want %v", tc.name, tc.categories, tc.expected)
		}
	}
	lime, _ := html.Parse(strings.NewReader(`<table><tr><td></td><td>Today - in Applications</td></tr></table>`))
	if !slices.Contains(limeTorrentsSearchCategories(lime), 4000) {
		t.Fatal("LimeTorrents lost verified row metadata")
	}
	galaxy, _ := html.Parse(strings.NewReader(`<div class="tgxtablerow"><a href="/get-posts/category:Apps">Apps</a><a href="/post-detail/1/example/">example</a></div>`))
	candidates := parseTorrentGalaxyResults(galaxy)
	if len(candidates) != 1 || !slices.Contains(candidates[0].result.Categories, 4000) {
		t.Fatalf("TorrentGalaxy lost category metadata: %+v", candidates)
	}
}
