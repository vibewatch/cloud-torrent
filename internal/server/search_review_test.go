package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func TestCatalogParserKeepsCompleteFirstLink(t *testing.T) {
	items, err := parseCatalogXML(strings.NewReader(`<rss><channel><item>
		<link><![CDATA[https://fosstorrents.com/]]><![CDATA[linux.torrent]]>?a=1&amp;b=2</link>
		<torrent><link>https://fosstorrents.com/wrong.torrent</link></torrent>
		</item></channel></rss>`))
	if err != nil || len(items) != 1 || items[0].link != "https://fosstorrents.com/linux.torrent?a=1&b=2" {
		t.Fatalf("first link was truncated or combined with another element: %+v %v", items, err)
	}

}

func TestTorrentDownloadsBoundsNumericEntityPrefixes(t *testing.T) {
	input := strings.Repeat("&#1234567890123", 4000)
	escaped := escapeBareXMLAmpersands([]byte(input))
	if string(escaped) != strings.Repeat("&amp;#1234567890123", 4000) {
		t.Fatal("long, unterminated numeric entity prefixes were not escaped")
	}
	if !validXMLEntityPrefix([]byte("&#x1F600;")) || !validXMLEntityPrefix([]byte("&#123;")) {
		t.Fatal("ordinary numeric entities were changed")
	}
}

func TestSearchFeedParsersRejectNonRSS(t *testing.T) {
	parsers := map[string]func(string) error{
		"catalog": func(body string) error {
			_, err := parseCatalogXML(strings.NewReader(body))
			return err
		},
		"Nyaa": func(body string) error {
			_, err := parseNyaaFeed(strings.NewReader(body), searchPageSize)
			return err
		},
		"Torlock": func(body string) error {
			_, err := parseTorlockFeed(strings.NewReader(body))
			return err
		},
	}
	for name, parse := range parsers {
		t.Run(name, func(t *testing.T) {
			for _, body := range []string{"", "<html><body>Unavailable</body></html>", `<error code="100" description="Invalid API key"/>`, "<rss/>"} {
				if err := parse(body); err == nil {
					t.Errorf("non-feed response was accepted as an empty search: %q", body)
				}
			}
			if err := parse("<rss><channel/></rss>"); err != nil {
				t.Fatalf("valid empty RSS rejected: %v", err)
			}
		})
	}
}

func TestNyaaRejectsInvalidMagnetsAndEmptyTitles(t *testing.T) {
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return searchHTTPResponse(`<rss><channel>
			<item><title>Invalid</title><link>magnet:?dn=missing-hash</link></item>
			<item><title> </title><infoHash>1111111111111111111111111111111111111111</infoHash></item>
			<item><title>Fallback</title><link>magnet:?dn=missing-hash</link><infoHash>2222222222222222222222222222222222222222</infoHash></item>
			</channel></rss>`), nil
	})}}
	results, _, err := s.searchNyaa(context.Background(), "linux", 1)
	if err != nil || len(results) != 1 || results[0].Name != "Fallback" || validMagnet(results[0].Magnet) == "" {
		t.Fatalf("unusable Nyaa result survived: %+v %v", results, err)
	}
}

func TestTorlockRetainsEveryCategory(t *testing.T) {
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		var body strings.Builder
		body.WriteString(`<rss xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel>`)
		for index, categories := range []string{
			`<category>6000</category><torznab:attr name="category" value="6000"/>`,
			`<torznab:attr name="category" value="4000"/><torznab:attr name="category" value="6010"/>`,
			`<category>6000</category><category>4000</category>`,
			`<category>6999</category>`,
			`<category>4000</category><torznab:attr name="category" value="4000"/>`,
		} {
			fmt.Fprintf(&body, `<item><title>Item %d</title><link>magnet:?xt=urn:btih:%040x</link>%s</item>`,
				index, index+1, categories)
		}
		body.WriteString(`</channel></rss>`)
		return searchHTTPResponse(body.String()), nil
	})}}
	results, _, err := s.searchTorlock(context.Background(), "linux", 1)
	if err != nil || len(results) != 5 || results[4].Name != "Item 4" {
		t.Fatalf("a category was excluded: %+v %v", results, err)
	}
}

func TestTorlockKeepsMagnetAttributesSeparateFromLinks(t *testing.T) {
	v1 := "magnet:?xt=urn:btih:" + strings.Repeat("1", 40)
	v2 := "magnet:?xt=urn:btmh:1220" + strings.Repeat("2", 64)
	for name, magnet := range map[string]string{"v1": v1, "v2": v2, "hybrid": v1 + "&xt=" + strings.TrimPrefix(v2, "magnet:?xt=")} {
		for _, attributeFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/attribute-first=%t", name, attributeFirst), func(t *testing.T) {
				details := "https://www.torlock.com/torrent/1/linux.html"
				link := "<link>" + details + "</link>"
				attribute := `<torznab:attr name="magneturl" value="` + html.EscapeString(magnet) + `"/>`
				elements := link + attribute
				if attributeFirst {
					elements = attribute + link
				}
				s := &Server{remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
					return searchHTTPResponse(`<rss xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel><item><title>Linux</title>` +
						elements + `</item></channel></rss>`), nil
				})}}
				results, _, err := s.searchTorlock(context.Background(), "linux", 1)
				if err != nil || len(results) != 1 || results[0].Magnet != magnet || results[0].URL != details {
					t.Fatalf("magnet/details were lost or combined: %+v %v", results, err)
				}
			})
		}
	}
}

func TestHumanSizeRejectsNonfiniteAndOverflow(t *testing.T) {
	for _, value := range []string{"NaN B", "+Inf B", "-Inf B", "9223372036854775808 B", "1e30 GiB", "-1 MiB"} {
		if size := parseHumanSize(value); size != 0 {
			t.Errorf("invalid size %q became %d", value, size)
		}
	}
	if size := parseHumanSize("1.5 GiB"); size != 1610612736 {
		t.Fatalf("ordinary size changed: %d", size)
	}
}

func TestProviderSlotRejectsAlreadyCanceledContext(t *testing.T) {
	s := &Server{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 32 {
		if err := s.acquireProviderSlot(ctx); !errors.Is(err, context.Canceled) {
			if err == nil {
				s.releaseProviderSlot()
			}
			t.Fatalf("canceled caller acquired provider capacity: %v", err)
		}
	}
}

func TestKnabenRateWaitDoesNotReserveProviderCapacity(t *testing.T) {
	var acquired atomic.Int32
	provider := &knabenProvider{
		cache: make(map[string]knabenCacheEntry), inflight: make(map[string]*knabenCall),
		limiter: rate.NewLimiter(rate.Every(time.Hour), 1),
		acquire: func(context.Context) error { acquired.Add(1); return nil },
		release: func() {},
	}
	provider.limiter.Allow()
	if _, _, err := provider.search(context.Background(), &http.Client{}, "linux", 1); err == nil {
		t.Fatal("exhausted limiter should reject a request beyond its deadline")
	}
	if acquired.Load() != 0 {
		t.Fatalf("rate-limited request occupied shared provider capacity %d times", acquired.Load())
	}
}

func TestBitSearchSerializesUnknownQuotaWindow(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	overlap := make(chan struct{}, 1)
	var requests atomic.Int32
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		if requests.Add(1) == 1 {
			close(started)
		} else {
			overlap <- struct{}{}
		}
		<-release
		response := searchHTTPResponse(`{"success":true,"results":[],"pagination":{"page":1,"hasNext":false}}`)
		response.Header.Set("X-RateLimit-Remaining", strconv.Itoa(bitSearchQuotaReserve))
		response.Header.Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
		return response, nil
	})}}
	s.bitSearchOnce.Do(func() {
		s.bitSearchLimiter = rate.NewLimiter(rate.Inf, 1)
	})
	first, second := make(chan error, 1), make(chan error, 1)
	go func() {
		_, _, err := s.searchBitSearch(context.Background(), "linux", 1)
		first <- err
	}()
	<-started
	go func() {
		_, _, err := s.searchBitSearch(context.Background(), "ubuntu", 1)
		second <- err
	}()
	deadline := time.After(time.Second)
	for {
		s.searchCacheMu.Lock()
		cache := s.searchCaches["bitsearch"]
		s.searchCacheMu.Unlock()
		cache.mu.Lock()
		inflight := len(cache.inflight)
		cache.mu.Unlock()
		if inflight == 2 {
			break
		}
		select {
		case <-deadline:
			close(release)
			t.Fatal("second search did not join the cache")
		case <-time.After(time.Millisecond):
		}
	}
	select {
	case <-overlap:
		close(release)
		<-first
		<-second
		t.Fatal("another request started before the quota window was known")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; !errors.Is(err, errProviderQuotaUnavailable) {
		t.Fatalf("second search did not honor the first quota response: %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests overspent the initially unknown quota: %d", requests.Load())
	}
}

func TestTorrentDownloadsEmptyAndUnclassifiedFeeds(t *testing.T) {
	for _, empty := range []bool{true, false} {
		t.Run(strconv.FormatBool(empty), func(t *testing.T) {
			var requests atomic.Int32
			s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests.Add(1)
				if r.URL.Path == "/rss.xml" {
					if empty {
						return searchHTTPResponse("<rss><channel/></rss>"), nil
					}
					return searchHTTPResponse(`<rss><channel><item><title>Linux</title>
						<link>/torrent/1/linux</link><info_hash>1111111111111111111111111111111111111111</info_hash>
						</item></channel></rss>`), nil
				}
				return searchHTTPResponse(`<html><div class="grey_bar3">
					<img src="/icons/menu_icon7.png"/><a href="/torrent/2/related">Related safe item</a></div></html>`), nil
			})}}
			results, more, err := s.searchTorrentDownloads(context.Background(), "linux", 1)
			expected := 1
			if empty {
				expected = 0
			}
			if len(results) != expected || more || err != nil {
				t.Fatalf("empty/unclassified feed result: %+v %v %v", results, more, err)
			}
			if !empty && len(results[0].Categories) != 0 {
				t.Fatal("related item metadata classified an unknown result")
			}
			if empty && requests.Load() != 1 {
				t.Fatal("empty feed triggered unnecessary HTML requests")
			}
		})
	}
}

func TestSearchMoreStopsAtProviderPageLimit(t *testing.T) {
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "1337x.to" {
			return nil, errors.New("offline")
		}
		if strings.HasPrefix(r.URL.Path, "/search/") {
			var body strings.Builder
			body.WriteString(`<a href="/search/linux/5/">Next</a><table>`)
			for index := range 20 {
				fmt.Fprintf(&body, `<tr><td><a href="/torrent/%d/linux/">Linux</a></td></tr>`, index)
			}
			body.WriteString("</table>")
			return searchHTTPResponse(body.String()), nil
		}
		return searchHTTPResponse(`<a href="magnet:?xt=urn:btih:1111111111111111111111111111111111111111">Magnet</a>`), nil
	})}}
	w := httptest.NewRecorder()
	s.serveSearch(w, httptest.NewRequest("GET", "/api/search?q=linux&page=8", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"more":false`) {
		t.Fatalf("last participating provider advertised an unreachable next page: %d %s", w.Code, w.Body)
	}
}

func TestProviderRequestsRejectExternalRedirectsAndOversizedBodies(t *testing.T) {
	for _, redirect := range []bool{true, false} {
		t.Run(strconv.FormatBool(redirect), func(t *testing.T) {
			var requests atomic.Int32
			s := &Server{remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				requests.Add(1)
				response := searchHTTPResponse("too large")
				if redirect {
					response.StatusCode = http.StatusFound
					response.Header.Set("Location", "https://127.0.0.1/private")
				}

				return response, nil
			})}}
			if _, _, _, err := s.fetchProviderData(context.Background(), "https://example.com/feed", 4, "example.com"); err == nil {
				t.Fatal("invalid provider response was accepted")
			}
			if requests.Load() != 1 || len(s.providerSlots) != 0 {
				t.Fatalf("redirect escaped the allowlist or request leaked capacity: requests=%d slots=%d", requests.Load(), len(s.providerSlots))
			}
		})
	}
}

func TestSearchRejectsMissingJSONProviderCollections(t *testing.T) {
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return searchHTTPResponse("null"), nil
	})}}
	for name, search := range map[string]func(context.Context, string, int) ([]searchResult, bool, error){
		"Archive": s.searchInternetArchive, "Knaben": s.searchKnaben, "Anime Tosho": s.searchAnimeTosho,
		"SubsPlease": s.searchSubsPlease, "Arch Linux": s.searchArchLinux,
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := search(context.Background(), "linux", 1); err == nil {
				t.Fatal("missing provider collection was accepted as an empty search")
			}
		})
	}
}

func TestSearchDeduplicatesTorrentSourcesWithoutChangingDownloads(t *testing.T) {
	const hash = "1111111111111111111111111111111111111111"
	const source = "https://example.com/linux.torrent"
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return searchHTTPResponse(`{"status":"ok","data":{"movie_count":1,"movies":[{"title":"Linux",
							"torrents":[{"url":"` + source + `","hash":"` + hash + `"}]}]}}`), nil
	})}}
	yts, _, err := s.searchYTS(context.Background(), "linux", 1)
	if err != nil || len(yts) != 1 || yts[0].Magnet != "" || yts[0].Torrent != source {
		t.Fatalf("torrent download behavior changed: %+v %v", yts, err)
	}
	results := deduplicateSearchResults(append(yts,
		searchResult{Name: "Same hash", Magnet: magnetFromHash(hash, "Linux")},
		searchResult{Name: "Same source", Torrent: source},
	))
	if len(results) != 1 || results[0].Provider != "YTS" {
		t.Fatalf("known hash or identical torrent URL was not deduplicated: %+v", results)
	}
	encoded, err := json.Marshal(results[0])
	if err != nil || strings.Contains(string(encoded), hash) {
		t.Fatalf("internal hash leaked into the response contract: %s %v", encoded, err)
	}
}

func TestMagnetHashChecksAllExactTopics(t *testing.T) {
	const hash = "1111111111111111111111111111111111111111"
	magnet := "magnet:?xt=urn:btih:invalid&xt=urn:btih:" + hash
	if magnetHash(magnet) != hash || validMagnet(magnet) == "" {
		t.Fatal("an invalid exact topic hid the valid infohash")
	}
}

func TestV2SearchMagnetsAndHybridAliases(t *testing.T) {
	v1 := strings.Repeat("1", 40)
	v2 := strings.Repeat("2", 64)
	pure := "magnet:?xt=urn:btmh:1220" + v2
	hybrid := pure + "&xt=urn:btih:" + v1
	if magnetHash(pure) != v2 || validMagnet(pure) != pure {
		t.Fatal("v2-only provider magnet was rejected or truncated")
	}
	if magnetHash(hybrid) != v1 {
		t.Fatal("hybrid magnet did not retain its v1 search identity")
	}
	for _, invalid := range []string{"magnet:?xt=urn:btmh:1220abcd", "magnet:?xt=urn:btmh:1120" + v2} {
		if validMagnet(invalid) != "" {
			t.Fatalf("invalid v2 multihash accepted: %s", invalid)
		}
	}
	results := deduplicateSearchResults([]searchResult{
		{Name: "Hybrid", Magnet: hybrid},
		{Name: "Same v2", Magnet: pure + "&dn=duplicate"},
		{Name: "Same v1", Magnet: magnetFromHash(v1, "duplicate")},
	})
	if len(results) != 1 || results[0].Name != "Hybrid" {
		t.Fatalf("v1/v2 aliases were not deduplicated: %+v", results)
	}
}

func TestArchLinuxDoesNotInventTorrentURLs(t *testing.T) {
	s := &Server{remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return searchHTTPResponse(`{"releases":[
							{"version":"invalid","available":true},
							{"version":"valid","available":true,"torrent_url":"/releng/releases/valid/torrent/"},
							{"version":"absolute","available":true,"torrent_url":"https://archlinux.org/releng/releases/absolute/torrent/"}
						]}`), nil
	})}}
	entries, err := s.loadArchLinux(context.Background())
	if err != nil || len(entries) != 2 || entries[0].result.Torrent != "https://archlinux.org/releng/releases/valid/torrent/" {
		t.Fatalf("a missing torrent path became the provider homepage: %+v %v", entries, err)
	}
}

func TestSearchBoundsUncachedProviderResults(t *testing.T) {
	for _, provider := range []string{"Archive", "YTS", "SubsPlease"} {
		t.Run(provider, func(t *testing.T) {
			var payload any
			switch provider {
			case "Archive":
				docs := make([]map[string]any, 25)
				for index := range docs {
					docs[index] = map[string]any{"identifier": strconv.Itoa(index), "title": strings.Repeat("a", 1000), "item_size": -1}
				}
				payload = map[string]any{"response": map[string]any{"docs": docs}}
			case "YTS":
				torrents := make([]map[string]any, 125)
				for index := range torrents {
					torrents[index] = map[string]any{"hash": fmt.Sprintf("%040x", index+1)}
				}
				payload = map[string]any{"status": "ok", "data": map[string]any{"movies": []any{
					map[string]any{"title": strings.Repeat("a", 1000), "torrents": torrents},
				}}}
			case "SubsPlease":
				downloads := make([]map[string]any, 125)
				for index := range downloads {
					downloads[index] = map[string]any{"magnet": magnetFromHash(fmt.Sprintf("%040x", index+1), "Linux")}
				}
				payload = map[string]any{strings.Repeat("a", 1000): map[string]any{"downloads": downloads}}
			}
			data, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			s := &Server{remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return searchHTTPResponse(string(data)), nil
			})}}
			search := s.searchYTS
			limit := maxCachedProviderResults
			if provider == "Archive" {
				search, limit = s.searchInternetArchive, searchPageSize
			} else if provider == "SubsPlease" {
				search = s.searchSubsPlease
			}
			results, _, err := search(context.Background(), "linux", 1)
			if err != nil || len(results) != limit {
				t.Fatalf("provider result bound: %d %v", len(results), err)
			}
			for _, result := range results {
				if len(result.Name) > 500 || result.Size < 0 {
					t.Fatalf("provider metadata was not bounded: name=%d size=%d", len(result.Name), result.Size)
				}
			}
		})
	}
}
