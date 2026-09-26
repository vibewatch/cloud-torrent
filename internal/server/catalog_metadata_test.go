package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

const metadataSearchFixture = `{"query":{"search":[{"title":"Q1"}]}}`

func metadataEntityFixture(imdb, labels, extra string) string {
	return fmt.Sprintf(`{"entities":{"Q1":{"id":"Q1","labels":%s,
		"claims":{"P345":[{"rank":"normal","mainsnak":{"snaktype":"value","datavalue":{"value":%q}}}]}
		%s}}}`, labels, imdb, extra)
}

func metadataTestServer(t *testing.T, transport roundTripFunc) *Server {
	t.Helper()
	t.Setenv("TMDB_API_KEY", "")
	return &Server{
		CatalogPath: filepath.Join(t.TempDir(), releaseCatalogFile),
		movies:      []movieRelease{{ID: "tt0111161", Kind: "movie", Name: "Original", SearchQuery: "Original 1994"}},
		remote:      &http.Client{Transport: transport},
	}
}

func TestChineseMetadataTMDBPrimary(t *testing.T) {
	for _, kind := range []string{"movie", "series"} {
		t.Run(kind, func(t *testing.T) {
			var primaryCalls, fallbackCalls atomic.Int32
			s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "www.wikidata.org" {
					primaryCalls.Add(1)
					if r.URL.Query().Has("api_key") {
						t.Error("TMDB credential leaked to Wikidata")
					}
					return nil, errors.New("Wikidata offline")
				}
				fallbackCalls.Add(1)
				if r.URL.Host != "api.themoviedb.org" || r.URL.Query().Get("api_key") != "test-only-key" ||
					r.URL.Query().Get("language") != "zh-CN" {
					t.Errorf("incorrect TMDB request: %s", r.URL.Host)
				}
				if r.URL.Path == "/3/find/tt0111161" {
					if r.URL.Query().Get("external_source") != "imdb_id" {
						t.Error("fallback was not exact IMDb lookup")
					}
					if kind == "series" {
						return searchHTTPResponse(`{"movie_results":[],"tv_results":[{"id":42}]}`), nil
					}
					return searchHTTPResponse(`{"movie_results":[{"id":42}],"tv_results":[]}`), nil
				}
				if r.URL.Query().Get("append_to_response") != "external_ids,credits" {
					t.Error("missing external IMDb verification")
				}
				return searchHTTPResponse(`{"id":42,"title":"电影标题","name":"剧集名称","overview":"中文介绍",
						"external_ids":{"imdb_id":"tt0111161"},"credits":{
						"cast":[{"name":"中文演员"},{"name":"English Actor"}],
						"crew":[{"name":"中文导演","job":"Director"},{"name":"中文编剧","job":"Writer"}]}}`), nil
			})
			t.Setenv("TMDB_API_KEY", "test-only-key")
			id := "tt0111161"
			if kind == "series" {
				id += ":1:2"
				s.series = []movieRelease{{ID: id, Kind: "series", Season: 1, Episode: 2}}
			}
			w := metadataRequest(s, id, kind)
			got := metadataDecode(t, w)
			wantName, wantSummary, wantPath := "电影标题", "中文介绍", "movie/42"
			if kind == "series" {
				wantName, wantPath = "剧集名称", "tv/42"
			}
			if !got.Available || got.Metadata.Name != wantName || got.Metadata.Summary != wantSummary ||
				!reflect.DeepEqual(got.Metadata.Director, []string{"中文导演"}) ||
				!reflect.DeepEqual(got.Metadata.Stars, []string{"中文演员"}) ||
				got.Metadata.SourceName != "TMDB" ||
				got.Metadata.SourceURL != "https://www.themoviedb.org/"+wantPath+"?language=zh-CN" ||
				strings.Contains(w.Body.String(), "test-only-key") {
				t.Fatalf("unexpected fallback metadata: %s", w.Body)
			}
			metadataDecode(t, metadataRequest(s, id, kind))
			if primaryCalls.Load() != 0 || fallbackCalls.Load() != 2 {
				t.Fatal("complete TMDB result should be cached without querying other providers")
			}
			data, err := os.ReadFile(filepath.Join(filepath.Dir(s.CatalogPath), chineseMetadataFile))
			if err != nil || strings.Contains(string(data), "test-only-key") {
				t.Fatalf("credential persisted in metadata cache: %v", err)
			}
		})
	}
}

func TestChineseMetadataTMDBDoesNotHideOutageOrWrongIdentity(t *testing.T) {
	for _, test := range []struct {
		name, found, detail string
	}{
		{"empty-fallback", `{"movie_results":[],"tv_results":[]}`, ""},
		{"wrong-imdb", `{"movie_results":[{"id":42}],"tv_results":[]}`, `{"id":42,"title":"错误电影","external_ids":{"imdb_id":"tt9999999"}}`},
		{"english-only", `{"movie_results":[{"id":42}],"tv_results":[]}`, `{"id":42,"title":"English title","external_ids":{"imdb_id":"tt0111161"}}`},
		{"api-error", `{"success":false}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "www.wikidata.org" {
					calls.Add(1)
					return nil, errors.New("offline")
				}
				if strings.HasPrefix(r.URL.Path, "/3/find/") {
					return searchHTTPResponse(test.found), nil
				}
				return searchHTTPResponse(test.detail), nil
			})
			t.Setenv("TMDB_API_KEY", "test-only-key")
			for range 2 {
				if w := metadataRequest(s, "tt0111161", "movie"); w.Code != http.StatusBadGateway {
					t.Fatalf("outage or wrong identity hidden: %d %s", w.Code, w.Body)
				}
			}
			if calls.Load() != 2 {
				t.Fatal("failed fallback cached")
			}
		})
	}
}

func metadataRequest(s *Server, id, kind string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/catalog/metadata?"+url.Values{
		"id": {id}, "kind": {kind}, "language": {"zh-CN"},
	}.Encode(), nil)
	s.serveAPI(w, r)
	return w
}

func metadataDecode(t *testing.T, w *httptest.ResponseRecorder) chineseMetadataResponse {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("metadata status %d: %s", w.Code, w.Body)
	}
	var response chineseMetadataResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func TestChineseMetadataAlwaysReturnsObjectEnvelope(t *testing.T) {
	for _, test := range []struct {
		name, method, query string
		status              int
	}{
		{"no-chinese", "GET", "id=tt0111161&kind=movie&language=zh-CN", 200},
		{"provider-error", "GET", "id=tt0111161&kind=movie&language=zh-CN", 502},
		{"invalid-language", "GET", "id=tt0111161&kind=movie&language=en", 400},
		{"unknown-id", "GET", "id=tt9999999&kind=movie&language=zh-CN", 404},
		{"invalid-method", "POST", "", 405},
		{"unsupported-id", "GET", "id=local-id&kind=movie&language=zh-CN", 422},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
				if test.status == http.StatusBadGateway {
					return nil, errors.New("offline")
				}
				return searchHTTPResponse(`{"query":{"search":[]}}`), nil
			})
			s.movies = append(s.movies, movieRelease{ID: "local-id", Kind: "movie"})
			w := httptest.NewRecorder()
			s.serveAPI(w, httptest.NewRequest(test.method, "/api/catalog/metadata?"+test.query, nil))
			if w.Code != test.status || w.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("unexpected response: %d %v %s", w.Code, w.Header(), w.Body)
			}
			var response map[string]json.RawMessage
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if string(response["metadata"]) != "{}" || string(response["available"]) != "false" {
				t.Fatalf("missing object/boolean envelope: %s", w.Body)
			}
			if test.status != http.StatusOK && len(response["error"]) == 0 {
				t.Fatalf("error response omitted its reason: %s", w.Body)
			}
			if test.status == http.StatusMethodNotAllowed && w.Header().Get("Allow") != "GET" {
				t.Fatal("method error omitted Allow header")
			}
		})
	}
	if chineseMetadataTimeout >= 20*time.Second {
		t.Fatal("backend timeout must leave room before the frontend's 20-second timeout")
	}
}

func TestChineseMetadataVerifiedIdentityAndAttribution(t *testing.T) {
	var calls atomic.Int32
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > chineseMetadataTimeout {
			t.Error("provider request exceeds the metadata timeout")
		}
		if r.URL.Path != "/w/api.php" || r.URL.Scheme != "https" || r.Header.Get("User-Agent") == "" {
			t.Errorf("invalid provider request: %s", r.URL)
		}
		q := r.URL.Query()
		switch {
		case r.URL.Host == "www.wikidata.org" && q.Get("list") == "search":
			if q.Get("srsearch") != "haswbstatement:P345=tt0111161" {
				t.Errorf("not an exact IMDb search: %s", r.URL)
			}
			return searchHTTPResponse(`{"query":{"search":[{"title":"Q2"},{"title":"Q1"}]}}`), nil
		case r.URL.Host == "www.wikidata.org" && q.Get("ids") == "Q2|Q1":
			if q.Get("languages") != "zh-hans|zh|zh-cn|en" || q.Get("props") != "labels|descriptions|claims|sitelinks" {
				t.Errorf("missing Chinese entity properties: %s", r.URL)
			}
			return searchHTTPResponse(`{"entities":{
				"Q2":{"id":"Q2","labels":{"zh":{"language":"zh","value":"错误作品"}},
					"claims":{"P345":[{"mainsnak":{"snaktype":"value","datavalue":{"value":"tt9999999"}}}]}},
				"Q1":{"id":"Q1","labels":{"zh-hans":{"language":"zh-hans","value":"肖申克的救赎"}},
					"descriptions":{"zh":{"language":"zh","value":"美国剧情电影"}},
					"claims":{
						"P345":[{"mainsnak":{"snaktype":"value","datavalue":{"value":"tt0111161"}}}],
						"P57":[{"mainsnak":{"snaktype":"value","datavalue":{"value":{"id":"Q3"}}}}],
						"P161":[{"mainsnak":{"snaktype":"value","datavalue":{"value":{"id":"Q4"}}}},
							{"mainsnak":{"snaktype":"value","datavalue":{"value":{"id":"Q5"}}}}]},
					"sitelinks":{"zhwiki":{"title":"肖申克的救赎","url":"https://untrusted.invalid/ignored"}}}
			}}`), nil
		case r.URL.Host == "www.wikidata.org" && q.Get("ids") == "Q3|Q4|Q5":
			return searchHTTPResponse(`{"entities":{
				"Q3":{"id":"Q3","labels":{"zh-cn":{"language":"zh-cn","value":"弗兰克·德拉邦特"}}},
				"Q4":{"id":"Q4","labels":{"zh":{"language":"zh","value":"蒂姆·罗宾斯"}}},
				"Q5":{"id":"Q5","labels":{"en":{"language":"en","value":"English only"}}}
			}}`), nil
		case r.URL.Host == "zh.wikipedia.org":
			if q.Get("titles") != "肖申克的救赎" || q.Get("exintro") != "1" ||
				q.Get("explaintext") != "1" || q.Get("variant") != "zh-cn" {
				t.Errorf("not a verified Chinese introduction request: %s", r.URL)
			}
			return searchHTTPResponse(`{"query":{"pages":[{"extract":"这是一部讲述希望与自由的电影。"}]}}`), nil
		default:
			return nil, fmt.Errorf("unexpected provider URL %s", r.URL)
		}
	})
	before := s.movies[0]
	result := metadataDecode(t, metadataRequest(s, "tt0111161", "movie"))
	want := localizedMetadata{
		Name: "肖申克的救赎", Summary: "这是一部讲述希望与自由的电影。",
		Director: []string{"弗兰克·德拉邦特"}, Stars: []string{"蒂姆·罗宾斯"},
		SourceURL:  "https://zh.wikipedia.org/wiki/" + url.PathEscape("肖申克的救赎"),
		SourceName: "Wikidata / Chinese Wikipedia",
		Sources: []metadataSource{
			{Name: "Wikidata", URL: "https://www.wikidata.org/wiki/Q1"},
			{Name: "Wikidata / Chinese Wikipedia", URL: "https://zh.wikipedia.org/wiki/" + url.PathEscape("肖申克的救赎")},
		},
	}
	if !result.Available || !reflect.DeepEqual(result.Metadata, want) {
		t.Fatalf("metadata mismatch: %+v", result)
	}
	if !reflect.DeepEqual(before, s.movies[0]) {
		t.Fatal("metadata lookup changed the source catalog")
	}
	metadataDecode(t, metadataRequest(s, "tt0111161", "movie"))
	if calls.Load() != 4 {
		t.Fatalf("successful metadata not cached: %d requests", calls.Load())
	}
}

func TestChineseMetadataChineseLabelFallbacks(t *testing.T) {
	for _, test := range []struct {
		name, labels, want string
	}{
		{"simplified", `{"zh-hans":{"language":"zh-hans","value":"简体名称"},"zh":{"language":"zh","value":"中文名称"}}`, "简体名称"},
		{"regional", `{"zh-hans":{"language":"zh-hans","value":"English"},"zh-cn":{"language":"zh-cn","value":"大陆名称"},"zh":{"language":"zh","value":"中文名称"}}`, "大陆名称"},
		{"generic", `{"zh":{"language":"zh","value":"中文名称"}}`, "中文名称"},
		{"english", `{"zh":{"language":"zh","value":"English"},"en":{"language":"en","value":"中文不应冒充翻译"}}`, ""},
		{"japanese", `{"zh":{"language":"zh","value":"日本の映画"}}`, ""},
		{"wrong-language", `{"zh":{"language":"en","value":"错误语言"}}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				if r.URL.Query().Get("list") == "search" {
					return searchHTTPResponse(metadataSearchFixture), nil
				}
				return searchHTTPResponse(metadataEntityFixture("tt0111161", test.labels,
					`,"descriptions":{"en":{"language":"en","value":"English description"}}`)), nil
			})
			response := metadataDecode(t, metadataRequest(s, "tt0111161", "movie"))
			if response.Metadata.Name != test.want || response.Available != (test.want != "") ||
				response.Metadata.Summary != "" {
				t.Fatalf("unexpected language fallback: %+v", response)
			}
			w := metadataRequest(s, "tt0111161", "movie")
			if calls.Load() != 2 {
				t.Fatal("positive or negative result was not cached")
			}
			if test.want == "" && strings.TrimSpace(w.Body.String()) != `{"metadata":{},"available":false}` {
				t.Fatalf("missing fields were not omitted: %s", w.Body)
			}
		})
	}
}

func TestChineseMetadataRejectsUnknownAndInvalidRequests(t *testing.T) {
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		t.Errorf("rejected request contacted provider: %s", r.URL)
		return nil, errors.New("unexpected provider request")
	})
	for _, test := range []struct {
		query string
		code  int
	}{
		{"id=tt9999999&kind=movie&language=zh-CN", 404},
		{"id=tt0111161&kind=series&language=zh-CN", 404},
		{"id=https://example.com&kind=movie&language=zh-CN", 404},
		{"id=tt0111161&kind=movie&language=en", 400},
		{"id=tt0111161&kind=movie&language=zh", 400},
		{"id=tt0111161&kind=movie", 400},
		{"id=tt0111161&id=tt9999999&kind=movie&language=zh-CN", 400},
		{"id=tt0111161&kind=movie&kind=series&language=zh-CN", 400},
		{"id=tt0111161&kind=movie&language=zh-CN&language=en", 400},
		{"id=tt0111161&kind=unknown&language=zh-CN", 400},
	} {
		w := httptest.NewRecorder()
		s.serveAPI(w, httptest.NewRequest("GET", "/api/catalog/metadata?"+test.query, nil))
		if w.Code != test.code {
			t.Errorf("%s: got %d, want %d", test.query, w.Code, test.code)
		}
	}
	w := httptest.NewRecorder()
	s.serveAPI(w, httptest.NewRequest("POST", "/api/catalog/metadata", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST accepted: %d", w.Code)
	}
	s.movies = append(s.movies, movieRelease{ID: "not-imdb", Kind: "movie"})
	if w := metadataRequest(s, "not-imdb", "movie"); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unsupported catalog identity returned %d", w.Code)
	}
}

func TestChineseMetadataProviderErrorsAreRetryable(t *testing.T) {
	for _, test := range []struct {
		name, search, entity string
	}{
		{"network", "", ""},
		{"api-error", `{"error":{"code":"maxlag"}}`, ""},
		{"invalid-json", `<html>challenge</html>`, ""},
		{"missing-search", `{}`, ""},
		{"invalid-entity-id", `{"query":{"search":[{"title":"https://example.com"}]}}`, ""},
		{"mismatched-imdb", metadataSearchFixture, metadataEntityFixture("tt9999999", `{}`, "")},
		{"missing-entity", metadataSearchFixture, `{"entities":{}}`},
		{"deprecated-imdb", metadataSearchFixture, `{"entities":{"Q1":{"id":"Q1","claims":{"P345":[{"rank":"deprecated","mainsnak":{"snaktype":"value","datavalue":{"value":"tt0111161"}}}]}}}}`},
		{"wiki-error", metadataSearchFixture, metadataEntityFixture("tt0111161", `{}`, `,"sitelinks":{"zhwiki":{"title":"中文条目"}}`)},
	} {
		t.Run(test.name, func(t *testing.T) {
			var searches atomic.Int32
			s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "zh.wikipedia.org" {
					return nil, errors.New("Wikipedia offline")
				}
				if r.URL.Query().Get("list") == "search" {
					searches.Add(1)
					if test.search == "" {
						return nil, errors.New("offline")
					}
					return searchHTTPResponse(test.search), nil
				}
				return searchHTTPResponse(test.entity), nil
			})
			for range 2 {
				w := metadataRequest(s, "tt0111161", "movie")
				if w.Code != http.StatusBadGateway || w.Header().Get("Retry-After") == "" {
					t.Fatalf("provider error hidden: %d %s", w.Code, w.Body)
				}
			}
			if searches.Load() != 2 {
				t.Fatal("provider failure was cached")
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(s.CatalogPath), chineseMetadataFile)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("failure created a success cache: %v", err)
			}
		})
	}
}

func TestChineseMetadataRestoresOfflineCacheAndExpires(t *testing.T) {
	for _, found := range []bool{true, false} {
		t.Run(fmt.Sprint(found), func(t *testing.T) {
			s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("list") == "search" {
					if !found {
						return searchHTTPResponse(`{"query":{"search":[]}}`), nil
					}
					return searchHTTPResponse(metadataSearchFixture), nil
				}
				return searchHTTPResponse(metadataEntityFixture("tt0111161",
					`{"zh":{"language":"zh","value":"中文标题"}}`, "")), nil
			})
			original := metadataDecode(t, metadataRequest(s, "tt0111161", "movie"))
			path := filepath.Join(filepath.Dir(s.CatalogPath), chineseMetadataFile)
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("cache is not private: %v %v", info, err)
			}
			if err := s.saveReleaseCatalog(); err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			restored := &Server{CatalogPath: s.CatalogPath, remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls.Add(1)
				return nil, errors.New("offline")
			})}}
			if err := restored.loadReleaseCatalog(); err != nil {
				t.Fatal(err)
			}
			got := metadataDecode(t, metadataRequest(restored, "tt0111161", "movie"))
			if !reflect.DeepEqual(original, got) || calls.Load() != 0 {
				t.Fatalf("disk cache did not survive restart offline: %+v", got)
			}
			restored.chineseMetadataMu.Lock()
			entry := restored.chineseMetadata.entries["tt0111161"]
			entry.FetchedAt = time.Now().Add(-chineseMetadataTTL - time.Second)
			restored.chineseMetadata.entries["tt0111161"] = entry
			expired, err := json.Marshal(chineseMetadataSnapshot{Version: 1, Entries: restored.chineseMetadata.entries})
			restored.chineseMetadata = nil
			restored.chineseMetadataMu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if err := writePrivateFileAtomic(path, expired); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				w := metadataRequest(restored, "tt0111161", "movie")
				if found {
					got := metadataDecode(t, w)
					if !got.Available || !got.Stale || got.Error == "" ||
						!reflect.DeepEqual(got.Metadata, original.Metadata) ||
						w.Header().Get("Cache-Control") != "no-store" {
						t.Fatalf("expired successful metadata/attribution not retained explicitly: %s", w.Body)
					}
				} else if w.Code != http.StatusBadGateway {
					t.Fatalf("expired negative cache masked an outage: %d %s", w.Code, w.Body)
				}
			}
			if calls.Load() != 2 {
				t.Fatalf("failed refresh was cached: %d calls", calls.Load())
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != string(expired) ||
				!restored.chineseMetadata.entries["tt0111161"].FetchedAt.Equal(entry.FetchedAt) {
				t.Fatal("failed refresh renewed or overwrote the original cache")
			}
			restored.remote = s.remote
			refreshed := metadataDecode(t, metadataRequest(restored, "tt0111161", "movie"))
			if refreshed.Stale || refreshed.Error != "" || !reflect.DeepEqual(refreshed.Metadata, original.Metadata) ||
				!restored.chineseMetadata.entries["tt0111161"].FetchedAt.After(entry.FetchedAt) {
				t.Fatalf("successful refresh did not replace stale state: %+v", refreshed)
			}
		})
	}
}

func TestChineseMetadataSeriesCoalescesWithShowIntroduction(t *testing.T) {
	started, unblock := make(chan struct{}), make(chan struct{})
	var searches atomic.Int32
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("list") == "search" {
			if searches.Add(1) == 1 {
				close(started)
			}
			<-unblock
			if r.URL.Query().Get("srsearch") != "haswbstatement:P345=tt0111161" {
				t.Errorf("episode suffix used in lookup: %s", r.URL)
			}
			return searchHTTPResponse(metadataSearchFixture), nil
		}
		return searchHTTPResponse(metadataEntityFixture("tt0111161",
			`{"zh":{"language":"zh","value":"中文剧名"}}`,
			`,"descriptions":{"zh":{"language":"zh","value":"整部剧的介绍"}}`)), nil
	})
	for episode := 1; episode <= 12; episode++ {
		s.series = append(s.series, movieRelease{
			ID: fmt.Sprintf("tt0111161:1:%d", episode), Kind: "series", Season: 1, Episode: episode,
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	firstDone := make(chan error, 1)
	go func() {
		_, err := s.loadChineseMetadata(ctx, "tt0111161")
		firstDone <- err
	}()
	<-started
	if !s.opMu.TryLock() {
		t.Error("provider I/O is holding the server operation lock")
	} else {
		s.opMu.Unlock()
	}
	cancel()
	if err := <-firstDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled caller: %v", err)
	}
	s.chineseMetadataMu.Lock()
	if len(s.chineseMetadata.flights) != 1 {
		t.Fatal("canceled caller canceled shared lookup")
	}
	s.chineseMetadataMu.Unlock()
	var wg sync.WaitGroup
	responses := make(chan *httptest.ResponseRecorder, 12)
	for _, release := range s.series {
		wg.Go(func() { responses <- metadataRequest(s, release.ID, "series") })
	}
	close(unblock)
	wg.Wait()
	close(responses)
	for w := range responses {
		got := metadataDecode(t, w)
		if !got.Available || got.Metadata.Name != "中文剧名" || got.Metadata.Summary != "整部剧的介绍" ||
			strings.Contains(w.Body.String(), "episodeName") || got.Metadata.SourceName != "Wikidata" {
			t.Fatalf("missing show introduction or unexpected episode name override: %s", w.Body)
		}
	}
	if searches.Load() != 1 {
		t.Fatalf("same-show requests not coalesced: %d", searches.Load())
	}
	got := metadataDecode(t, metadataRequest(s, "tt0111161", "movie"))
	if got.Metadata.Summary != "整部剧的介绍" || searches.Load() != 1 {
		t.Fatal("same-IMDb requests did not preserve the shared introduction")
	}
}

func TestChineseMetadataAllowsPersistedMediaLibraryCatalog(t *testing.T) {
	for _, acquisition := range []bool{false, true} {
		t.Run(fmt.Sprint(acquisition), func(t *testing.T) {
			s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
				return searchHTTPResponse(`{"query":{"search":[]}}`), nil
			})
			s.engine = engine.New()
			t.Cleanup(func() { s.engine.Close() })
			release := s.movies[0]
			s.movies = nil
			manager := &mediaLibraryManager{
				server: s, path: filepath.Join(filepath.Dir(s.CatalogPath), mediaLibraryFile),
				items: map[string]mediaLibraryItem{}, acquisitions: map[string]mediaAcquisition{},
			}
			if acquisition {
				manager.acquisitions["a"] = mediaAcquisition{ID: "a", Catalog: release}
			} else {
				manager.items["i"] = mediaLibraryItem{ID: "i", Catalog: release}
			}
			if err := manager.saveLocked(); err != nil {
				t.Fatal(err)
			}
			var err error
			s.mediaLibrary, err = newMediaLibraryManager(s)
			if err != nil {
				t.Fatal(err)
			}
			metadataDecode(t, metadataRequest(s, release.ID, "movie"))
			if w := metadataRequest(s, release.ID, "series"); w.Code != http.StatusNotFound {
				t.Fatal("persisted library accepted mismatched kind")
			}
		})
	}
}

func TestChineseMetadataBoundsConcurrentLookups(t *testing.T) {
	started, unblock := make(chan struct{}, chineseMetadataFlights), make(chan struct{})
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		started <- struct{}{}
		<-unblock
		return searchHTTPResponse(`{"query":{"search":[]}}`), nil
	})
	var wg sync.WaitGroup
	for i := range chineseMetadataFlights {
		wg.Go(func() {
			_, err := s.loadChineseMetadata(context.Background(), fmt.Sprintf("tt%07d", i))
			if err != nil {
				t.Errorf("bounded lookup failed: %v", err)
			}
		})
	}
	for range chineseMetadataFlights {
		<-started
	}
	w := metadataRequest(s, "tt0111161", "movie")
	close(unblock)
	wg.Wait()
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "busy") {
		t.Fatalf("excess work was not bounded: %d %s", w.Code, w.Body)
	}
	if len(s.chineseMetadata.entries) != chineseMetadataFlights {
		t.Fatal("concurrent disk writes lost metadata")
	}
}

func TestChineseMetadataRejectsRedirectToArbitraryHost(t *testing.T) {
	var calls atomic.Int32
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		response := searchHTTPResponse("")
		response.StatusCode = http.StatusFound
		response.Header = http.Header{"Location": {"https://untrusted.invalid/metadata"}}
		return response, nil
	})
	if w := metadataRequest(s, "tt0111161", "movie"); w.Code != http.StatusBadGateway || calls.Load() != 1 {
		t.Fatalf("unsafe provider redirect followed: %d, calls %d", w.Code, calls.Load())
	}
}

func TestChineseMetadataCacheErrorsAreExplicit(t *testing.T) {
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		return searchHTTPResponse(`{"query":{"search":[]}}`), nil
	})
	path := filepath.Join(filepath.Dir(s.CatalogPath), chineseMetadataFile)
	if err := os.WriteFile(path, []byte("{invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := metadataRequest(s, "tt0111161", "movie"); w.Code != http.StatusBadGateway ||
		!strings.Contains(w.Body.String(), "decode Chinese metadata cache") {
		t.Fatalf("corrupt cache was hidden: %d %s", w.Code, w.Body)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	s.chineseMetadata = &chineseMetadataCache{
		path: path, entries: map[string]chineseMetadataEntry{}, flights: map[string]*chineseMetadataFlight{},
	}
	if w := metadataRequest(s, "tt0111161", "movie"); w.Code != http.StatusBadGateway ||
		!strings.Contains(w.Body.String(), "persist Chinese metadata cache") {
		t.Fatalf("failed persistence was hidden: %d %s", w.Code, w.Body)
	}
	if len(s.chineseMetadata.entries) != 0 {
		t.Fatal("failed persistence installed a success cache")
	}
}
