package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestChineseMetadataPrimaryKeepsFieldsAndSupplementsCredits(t *testing.T) {
	var calls []string
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.Host+r.URL.Path)
		switch r.URL.Host {
		case "api.themoviedb.org":
			if strings.HasPrefix(r.URL.Path, "/3/find/") {
				return searchHTTPResponse(`{"movie_results":[],"tv_results":[{"id":42}]}`), nil
			}
			return searchHTTPResponse(`{"id":42,"name":"TMDB剧名","overview":"TMDB简介","external_ids":{"imdb_id":"tt0111161"}}`), nil
		case "www.wikidata.org":
			if r.URL.Query().Get("action") == "query" {
				return searchHTTPResponse(metadataSearchFixture), nil
			}
			if r.URL.Query().Get("ids") == "Q1" {
				return searchHTTPResponse(`{"entities":{"Q1":{"id":"Q1","labels":{"zh":{"language":"zh","value":"不同译名"}},
					"claims":{"P345":[{"mainsnak":{"snaktype":"value","datavalue":{"value":"tt0111161"}}}],
					"P161":[{"mainsnak":{"snaktype":"value","datavalue":{"value":{"id":"Q2"}}}}]}}}}`), nil
			}
			return searchHTTPResponse(`{"entities":{"Q2":{"id":"Q2","labels":{"zh":{"language":"zh","value":"中文演员"}}}}}`), nil
		}
		return nil, errors.New("unexpected host")
	})
	t.Setenv("TMDB_API_KEY", "test-only-key")
	s.series = []movieRelease{{ID: "tt0111161:1:2", Kind: "series", Season: 1, Episode: 2}}
	got := metadataDecode(t, metadataRequest(s, "tt0111161:1:2", "series"))
	if got.Metadata.Name != "TMDB剧名" || got.Metadata.Summary != "TMDB简介" ||
		len(got.Metadata.Stars) != 1 || got.Metadata.Stars[0] != "中文演员" ||
		len(got.Metadata.Sources) != 2 || !got.EpisodeDetails || !strings.HasPrefix(calls[0], "api.themoviedb.org") {
		t.Fatalf("primary fields or supplemental attribution lost: %+v %v", got, calls)
	}
}

func TestChineseMetadataPartialPrimarySurvivesSupplementOutage(t *testing.T) {
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.themoviedb.org" {
			return nil, errors.New("offline")
		}
		if strings.HasPrefix(r.URL.Path, "/3/find/") {
			return searchHTTPResponse(`{"movie_results":[{"id":42}],"tv_results":[]}`), nil
		}
		return searchHTTPResponse(`{"id":42,"title":"中文标题","external_ids":{"imdb_id":"tt0111161"}}`), nil
	})
	t.Setenv("TMDB_API_KEY", "test-only-key")
	got := metadataDecode(t, metadataRequest(s, "tt0111161", "movie"))
	if got.Metadata.Name != "中文标题" || got.Warning == "" || got.Stale {
		t.Fatalf("successful primary lost or outage hidden: %+v", got)
	}
}

func TestChineseMetadataPrimaryOutageUsesPublicSources(t *testing.T) {
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.themoviedb.org" {
			return nil, errors.New("offline")
		}
		if r.URL.Query().Get("action") == "query" {
			return searchHTTPResponse(metadataSearchFixture), nil
		}
		return searchHTTPResponse(metadataEntityFixture("tt0111161", `{"zh":{"language":"zh","value":"公共来源中文标题"}}`, "")), nil
	})
	t.Setenv("TMDB_API_KEY", "test-only-key")
	got := metadataDecode(t, metadataRequest(s, "tt0111161", "movie"))
	if got.Metadata.Name != "公共来源中文标题" || got.Warning == "" || got.Metadata.SourceName != "Wikidata" {
		t.Fatalf("public fallback unavailable: %+v", got)
	}
}

func TestChineseMetadataVerifiedBangumi(t *testing.T) {
	for _, test := range []struct {
		name, property, response string
		want                     bool
	}{
		{"verified", `"253"`, `{"id":253,"type":2,"name_cn":"星际牛仔","summary":"赏金猎人的冒险故事。"}`, true},
		{"wrong-subject", `"253"`, `{"id":254,"type":2,"name_cn":"错误作品"}`, false},
		{"non-video", `"253"`, `{"id":253,"type":1,"name_cn":"漫画"}`, false},
		{"malformed-identity", `"../253"`, `{}`, false},
		{"no-mapping", `""`, `{}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var bangumiCalls int
			s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "api.bgm.tv" {
					bangumiCalls++
					if r.URL.Path != "/v0/subjects/253" || !strings.Contains(r.Header.Get("User-Agent"), "vibewatch/cloud-torrent") {
						t.Errorf("invalid Bangumi request: %s", r.URL)
					}
					return searchHTTPResponse(test.response), nil
				}
				if r.URL.Query().Get("action") == "query" {
					return searchHTTPResponse(metadataSearchFixture), nil
				}
				property := ""
				if test.name != "no-mapping" {
					property = `,"P5732":[{"mainsnak":{"snaktype":"value","datavalue":{"value":` + test.property + `}}}]`
				}
				return searchHTTPResponse(`{"entities":{"Q1":{"id":"Q1","labels":{"zh":{"language":"zh","value":"维基译名"}},
					"claims":{"P345":[{"mainsnak":{"snaktype":"value","datavalue":{"value":"tt0111161"}}}]` + property + `}}}}`), nil
			})
			got := metadataDecode(t, metadataRequest(s, "tt0111161", "movie"))
			if test.want {
				if got.Metadata.Name != "星际牛仔" || got.Metadata.Summary != "赏金猎人的冒险故事。" ||
					got.Metadata.SourceURL != "https://bgm.tv/subject/253" || bangumiCalls != 1 {
					t.Fatalf("verified Bangumi missing: %+v", got)
				}
			} else {
				if got.Metadata.Name != "维基译名" {
					t.Fatalf("unverified metadata used: %+v", got)
				}
				if test.name == "no-mapping" || test.name == "malformed-identity" {
					if bangumiCalls != 0 {
						t.Fatal("requested unverified subject")
					}
				}
				if test.name != "no-mapping" && got.Warning == "" {
					t.Fatal("Bangumi failure hidden")
				}
			}
		})
	}
}

func episodeMetadataRequest(s *Server, id string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.serveAPI(w, httptest.NewRequest(http.MethodGet, "/api/catalog/metadata?"+
		url.Values{"id": {id}, "kind": {"series"}, "language": {"zh-CN"}, "scope": {"episode"}}.Encode(), nil))
	return w
}

func TestChineseMetadataEpisodesUseSeparateCacheAndExactNumbers(t *testing.T) {
	var finds, episodes atomic.Int32
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.themoviedb.org" {
			return nil, errors.New("unexpected supplement")
		}
		if strings.HasPrefix(r.URL.Path, "/3/find/") {
			finds.Add(1)
			return searchHTTPResponse(`{"movie_results":[],"tv_results":[{"id":42}]}`), nil
		}
		if r.URL.Path == "/3/tv/42" {
			return searchHTTPResponse(`{"id":42,"name":"中文剧名","overview":"整剧简介","external_ids":{"imdb_id":"tt0111161"},
				"credits":{"cast":[{"name":"演员"}],"crew":[{"name":"导演","job":"Director"}]}}`), nil
		}
		episodes.Add(1)
		var season, episode int
		if _, err := fmt.Sscanf(r.URL.Path, "/3/tv/42/season/%d/episode/%d", &season, &episode); err != nil {
			t.Errorf("unexpected episode URL: %s", r.URL)
		}
		return searchHTTPResponse(fmt.Sprintf(`{"id":100,"season_number":%d,"episode_number":%d,"name":"第%d集中文标题","overview":"本集中文介绍%d"}`, season, episode, episode, episode)), nil
	})
	t.Setenv("TMDB_API_KEY", "test-only-key")
	for _, number := range []int{2, 10} {
		s.series = append(s.series, movieRelease{ID: fmt.Sprintf("tt0111161:1:%d", number), Kind: "series", Season: 1, Episode: number})
	}
	for _, number := range []int{10, 2, 10} {
		got := metadataDecode(t, episodeMetadataRequest(s, fmt.Sprintf("tt0111161:1:%d", number)))
		if got.Metadata.EpisodeName != fmt.Sprintf("第%d集中文标题", number) || got.Metadata.EpisodeSummary != fmt.Sprintf("本集中文介绍%d", number) ||
			got.Metadata.Name != "" || got.Metadata.Summary != "" {
			t.Fatalf("episode leaked to other scope: %+v", got)
		}
	}
	base := metadataDecode(t, metadataRequest(s, "tt0111161:1:2", "series"))
	if base.Metadata.Name != "中文剧名" || base.Metadata.Summary != "整剧简介" || base.Metadata.EpisodeName != "" ||
		finds.Load() != 1 || episodes.Load() != 2 {
		t.Fatalf("show identity not shared: %+v", base)
	}
	restarted := &Server{CatalogPath: s.CatalogPath, series: s.series, remote: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("fresh episode cache should work offline")
		return nil, errors.New("offline")
	})}}
	metadataDecode(t, episodeMetadataRequest(restarted, "tt0111161:1:10"))
}

func TestChineseMetadataEpisodeRejectsMismatchedAndMissingNumbers(t *testing.T) {
	for _, body := range []string{
		`{"id":1,"season_number":1,"episode_number":3,"name":"错集"}`,
		`{"id":1,"name":"缺少集数"}`,
		`{"id":0,"season_number":1,"episode_number":2,"name":"错误身份"}`,
	} {
		t.Run(body, func(t *testing.T) {
			s := metadataTestServer(t, func(*http.Request) (*http.Response, error) { return searchHTTPResponse(body), nil })
			t.Setenv("TMDB_API_KEY", "test-only-key")
			s.series = []movieRelease{{ID: "tt0111161:1:2", Kind: "series", Season: 1, Episode: 2}}
			s.chineseMetadata = &chineseMetadataCache{path: s.CatalogPath + ".chinese", entries: map[string]chineseMetadataEntry{
				"tt0111161": {TMDBID: 42, TMDBKind: "tv", TMDBChecked: true, FetchedAt: time.Now()},
			}, flights: make(map[string]*chineseMetadataFlight)}
			for range 2 {
				if got := episodeMetadataRequest(s, "tt0111161:1:2"); got.Code != http.StatusBadGateway {
					t.Fatalf("invalid episode accepted: %s", got.Body)
				}
			}
		})
	}
}

func TestChineseMetadataEnablingTMDBRefreshesPublicCache(t *testing.T) {
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/3/find/") {
			return searchHTTPResponse(`{"movie_results":[{"id":42}],"tv_results":[]}`), nil
		}

		return searchHTTPResponse(`{"id":42,"title":"新主源","overview":"中文简介","external_ids":{"imdb_id":"tt0111161"},
			"credits":{"cast":[{"name":"演员"}],"crew":[{"name":"导演","job":"Director"}]}}`), nil
	})
	s.chineseMetadata = &chineseMetadataCache{path: s.CatalogPath + ".chinese", entries: map[string]chineseMetadataEntry{
		"tt0111161": {Metadata: localizedMetadata{Name: "旧缓存"}, FetchedAt: time.Now()},
	}, flights: make(map[string]*chineseMetadataFlight)}
	t.Setenv("TMDB_API_KEY", "test-only-key")
	got := metadataDecode(t, metadataRequest(s, "tt0111161", "movie"))
	if got.Metadata.Name != "新主源" {
		t.Fatalf("new provider ignored: %+v", got)
	}
	data, _ := json.Marshal(got)
	if strings.Contains(string(data), "test-only-key") {
		t.Fatal("key leaked")
	}
}

func TestChineseMetadataEpisodeValidationBeforeProviderIO(t *testing.T) {
	s := metadataTestServer(t, func(*http.Request) (*http.Response, error) {
		t.Error("invalid episode requests must not contact a provider")
		return nil, errors.New("unexpected request")
	})
	s.series = []movieRelease{{ID: "tt0111161:1:2", Kind: "series", Season: 1, Episode: 2}}
	if got := episodeMetadataRequest(s, "tt0111161:1:2"); got.Code != http.StatusServiceUnavailable ||
		!strings.Contains(got.Body.String(), "TMDB_API_KEY") {
		t.Fatalf("missing key not explained: %d %s", got.Code, got.Body)
	}
	t.Setenv("TMDB_API_KEY", "test-only-key")
	s.series[0].Episode = 0
	if got := episodeMetadataRequest(s, "tt0111161:1:2"); got.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid catalog numbers accepted: %d %s", got.Code, got.Body)
	}
	for _, scope := range []string{"&scope=invalid", "&scope=episode&scope=episode", "&scope="} {
		w := httptest.NewRecorder()
		s.serveAPI(w, httptest.NewRequest(http.MethodGet, "/api/catalog/metadata?kind=series&id=tt0111161:1:2&language=zh-CN"+scope, nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid scope accepted: %s", scope)
		}
	}
}

func TestChineseMetadataEpisodeStaleCacheSurvivesOutage(t *testing.T) {
	s := metadataTestServer(t, func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	t.Setenv("TMDB_API_KEY", "test-only-key")
	s.series = []movieRelease{{ID: "tt0111161:0:2", Kind: "series", Season: 0, Episode: 2}}
	s.chineseMetadata = &chineseMetadataCache{path: s.CatalogPath + ".chinese",
		entries: map[string]chineseMetadataEntry{
			"tt0111161": {TMDBID: 42, TMDBKind: "tv", TMDBChecked: true, FetchedAt: time.Now()},
			"episode:tt0111161:0:2": {TMDBChecked: true, FetchedAt: time.Now().Add(-8 * 24 * time.Hour),
				Metadata: localizedMetadata{EpisodeName: "特别篇", EpisodeSummary: "缓存的特别篇介绍", SourceName: "TMDB", SourceURL: "https://www.themoviedb.org/tv/42/season/0/episode/2"}},
		}, flights: make(map[string]*chineseMetadataFlight)}
	got := metadataDecode(t, episodeMetadataRequest(s, "tt0111161:0:2"))
	if !got.Stale || got.Error == "" || got.Metadata.EpisodeSummary != "缓存的特别篇介绍" {
		t.Fatalf("episode outage lost cached content: %+v", got)
	}
	if time.Since(s.chineseMetadata.entries["episode:tt0111161:0:2"].FetchedAt) < 7*24*time.Hour {
		t.Fatal("outage incorrectly refreshed cache timestamp")
	}
}

func TestChineseMetadataPublicTMDBFallbackOnWikidataOutage(t *testing.T) {
	var wikidataCalls, cinemetaCalls, tmdbPageCalls atomic.Int32
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "www.wikidata.org":
			wikidataCalls.Add(1)
			return nil, errors.New("ssl timeout")
		case "v3-cinemeta.strem.io":
			cinemetaCalls.Add(1)
			if r.URL.Path != "/meta/movie/tt41791573.json" {
				t.Errorf("unexpected Cinemeta path: %s", r.URL.Path)
			}
			return searchHTTPResponse(`{"meta":{"imdb_id":"tt41791573","moviedb_id":1671548,"type":"movie"}}`), nil
		case "www.themoviedb.org":
			tmdbPageCalls.Add(1)
			if r.URL.Path != "/movie/1671548" || r.URL.Query().Get("language") != "zh-CN" {
				t.Errorf("unexpected TMDB page URL: %s", r.URL)
			}
			return searchHTTPResponse(`<!doctype html><html><head>
				<meta property="og:title" content="给阿嬷的情书" />
				<meta property="og:description" content="潮汕阿嬷叶淑柔多年来守着平淡的生活。" />
			</head><body></body></html>`), nil
		default:
			return nil, fmt.Errorf("unexpected host: %s", r.URL.Host)
		}
	})
	s.publicMetadataFallback = true
	s.movies = []movieRelease{{ID: "tt41791573", Kind: "movie", Name: "Gei a ma de qing shu"}}
	got := metadataDecode(t, metadataRequest(s, "tt41791573", "movie"))
	if !got.Available || got.Metadata.Name != "给阿嬷的情书" ||
		got.Metadata.Summary != "潮汕阿嬷叶淑柔多年来守着平淡的生活。" ||
		got.Metadata.SourceName != "TMDB" ||
		got.Metadata.SourceURL != "https://www.themoviedb.org/movie/1671548?language=zh-CN" {
		t.Fatalf("unexpected public TMDB fallback result: %+v", got)
	}
	if wikidataCalls.Load() != 1 || cinemetaCalls.Load() != 1 || tmdbPageCalls.Load() != 1 {
		t.Fatalf("unexpected call counts: wikidata=%d cinemeta=%d tmdb=%d",
			wikidataCalls.Load(), cinemetaCalls.Load(), tmdbPageCalls.Load())
	}
}

func TestChineseMetadataPublicFallbackOnEmptyWikidataAndLiveED2KSupplements(t *testing.T) {
	// 1. When Wikidata is online (200 OK) but has no entity for a brand-new 2026 film,
	// publicMetadataFallback still resolves Chinese title + summary via public TMDB.
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "www.wikidata.org":
			return searchHTTPResponse(`{"query":{"search":[]}}`), nil
		case "v3-cinemeta.strem.io":
			return searchHTTPResponse(`{"meta":{"imdb_id":"tt55555555","moviedb_id":999999,"type":"movie"}}`), nil
		case "www.themoviedb.org":
			return searchHTTPResponse(`<!doctype html><html><head>
				<meta property="og:title" content="破浪2026" />
				<meta property="og:description" content="一部2026年全新上映的剧情电影。" />
			</head><body></body></html>`), nil
		default:
			return nil, fmt.Errorf("unexpected host: %s", r.URL.Host)
		}
	})
	s.publicMetadataFallback = true
	s.movies = []movieRelease{{ID: "tt55555555", Kind: "movie", Name: "Breaking Waves", Year: 2026}}
	got := metadataDecode(t, metadataRequest(s, "tt55555555", "movie"))
	if !got.Available || got.Metadata.Name != "破浪2026" || got.Metadata.Summary != "一部2026年全新上映的剧情电影。" {
		t.Fatalf("expected public TMDB fallback when Wikidata returns empty search: %+v", got)
	}

	// 2. Verify Douban CDN shards (including img4..img7 and signed qnmob hosts) are accepted as valid poster hosts.
	for _, shard := range []string{"img4.doubanio.com", "img5.doubanio.com", "img6.doubanio.com", "img7.doubanio.com", "qnmob3.doubanio.com", "qnmob3-sign.doubanio.com"} {
		if !exactProviderURL("https://"+shard+"/view/photo/s_ratio_poster/public/p123.jpg", doubanPosterHosts...) {
			t.Fatalf("expected %s to be accepted in doubanPosterHosts", shard)
		}
	}
	if exactProviderURL("https://evil.doubanio.com.example/p123.jpg", doubanPosterHosts...) {
		t.Fatal("expected untrusted lookalike host to be rejected")
	}

	// 3. Verify resolveLiveCatalogDownloads keeps ED2K and direct HTTP supplements from custom indexers.
	feedTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel>
			<item>
				<title>Breaking.Waves.2026.1080p.WEB-DL.mkv</title>
				<link>ed2k://|file|Breaking.Waves.2026.1080p.WEB-DL.mkv|2147483648|31D6CFE0D16AE931B73C59D7E0C089C0|/</link>
				<torznab:attr xmlns:torznab="http://torznab.com/schemas/2015/feed" name="seeders" value="25"/>
			</item>
			<item>
				<title>Breaking.Waves.2026.2160p.WEB-DL.mp4</title>
				<link>https://cdn.example.org/Breaking.Waves.2026.2160p.WEB-DL.mp4</link>
			</item>
		</channel></rss>`))
	}))
	defer feedTS.Close()

	s2 := testServer(t)
	s2.multiSourceCatalog = true
	s2.remote = feedTS.Client()
	s2.integrationsLoaded = true
	s2.integrations.CustomIndexers = []customIndexerDefinition{{
		ID:         "custom-ed2k-http",
		Name:       "Hybrid Feed",
		Kind:       "rss",
		URL:        feedTS.URL + "/rss?q={q}",
		Categories: []int{2000},
		Enabled:    true,
	}}
	rel := movieRelease{
		ID:          "tt55555555",
		Kind:        "movie",
		Name:        "Breaking Waves",
		Year:        2026,
		SearchQuery: "Breaking Waves 2026",
	}
	downloads := s2.resolveLiveCatalogDownloads(t.Context(), rel)
	hasED2K, hasHTTP := false, false
	for _, dl := range downloads {
		if strings.HasPrefix(dl.ED2K, "ed2k://|file|") {
			hasED2K = true
		}
		if dl.Torrent == "https://cdn.example.org/Breaking.Waves.2026.2160p.WEB-DL.mp4" {
			hasHTTP = true
		}
	}
	if !hasED2K || !hasHTTP {
		t.Fatalf("expected both ED2K and direct HTTP supplements in live catalog downloads, got %+v", downloads)
	}
}

func TestChineseMetadataTMDBKeyFallsBackToDoubanWhenAPIAndWikidataOffline(t *testing.T) {
	var tmdbAPICalls, wikidataCalls, doubanCalls atomic.Int32
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.themoviedb.org":
			tmdbAPICalls.Add(1)
			return nil, errors.New("connection timeout")
		case "www.wikidata.org":
			wikidataCalls.Add(1)
			return nil, errors.New("connection timeout")
		case "v3-cinemeta.strem.io":
			return searchHTTPResponse(`{"meta":{"imdb_id":"tt16995302","moviedb_id":1137888,"type":"movie"}}`), nil
		case "www.themoviedb.org":
			return searchHTTPResponse(`<!doctype html><html><head><meta property="og:title" content="The Man with the Bag" /></head><body></body></html>`), nil
		case "m.douban.com":
			doubanCalls.Add(1)
			if strings.HasPrefix(r.URL.Path, "/rexxar/api/v2/search") {
				return searchHTTPResponse(`{"subjects":{"items":[{"target_type":"movie","target_id":"36434510","target":{"id":"36434510","title":"丢失的圣诞礼物"}}]}}`), nil
			}
			return searchHTTPResponse(`{"id":"36434510","title":"丢失的圣诞礼物","intro":"当圣诞老人的魔法袋被偷后，他决定向一位前小偷求助。","directors":[{"name":"亚当·山克曼"}],"actors":[{"name":"阿诺·施瓦辛格"}]}`), nil
		default:
			return nil, fmt.Errorf("unexpected host: %s", r.URL.Host)
		}
	})
	t.Setenv("TMDB_API_KEY", "test-only-key")
	s.publicMetadataFallback = true
	s.movies = []movieRelease{{ID: "tt16995302", Kind: "movie", Name: "The Man with the Bag"}}
	got := metadataDecode(t, metadataRequest(s, "tt16995302", "movie"))
	if !got.Available || got.Metadata.Name != "丢失的圣诞礼物" ||
		got.Metadata.Summary == "" || len(got.Metadata.Director) != 1 || len(got.Metadata.Stars) != 1 ||
		got.Warning != "" {
		t.Fatalf("expected clean Douban Chinese fallback when TMDB API and Wikidata are offline, got %+v", got)
	}
	if tmdbAPICalls.Load() == 0 || wikidataCalls.Load() == 0 || doubanCalls.Load() != 2 {
		t.Fatalf("unexpected call counts: tmdbAPI=%d wikidata=%d douban=%d",
			tmdbAPICalls.Load(), wikidataCalls.Load(), doubanCalls.Load())
	}
}

func TestKnabenUsesProviderHostCooldown(t *testing.T) {
	var hits atomic.Int32
	s := testServer(t)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		return nil, errors.New("dial tcp timeout")
	})}
	for i := 0; i < providerFailureThreshold; i++ {
		if _, err := s.fetchRecentKnabenMovies(t.Context(), 2026, i*100); err == nil {
			t.Fatal("expected transport failure")
		}
	}
	if !s.providerHostCoolingDown("api.knaben.org") {
		t.Fatal("expected api.knaben.org to enter cooldown after repeated transport failures")
	}
	before := hits.Load()
	if _, _, err := s.searchKnaben(t.Context(), "ubuntu", 1); !errors.Is(err, errProviderCooldown) {
		t.Fatalf("expected errProviderCooldown from searchKnaben, got %v", err)
	}
	if _, err := s.fetchRecentKnabenMovies(t.Context(), 2026, 0); err == nil {
		t.Fatal("expected error from fetchRecentKnabenMovies during cooldown")
	}
	if _, err := s.fetchRecentKnabenCategoryHits(t.Context(), "S0", []int{2000000}, 0); err == nil {
		t.Fatal("expected error from fetchRecentKnabenCategoryHits during cooldown")
	}
	if hits.Load() != before {
		t.Fatalf("expected zero outbound requests during cooldown, got %d extra", hits.Load()-before)
	}
}

func TestChineseEpisodeMetadataFallsBackToPublicTMDB(t *testing.T) {
	// Case 1: TMDB_API_KEY configured, api.themoviedb.org blocked, publicMetadataFallback enabled.
	var apiCalls, episodeWebCalls atomic.Int32
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.themoviedb.org":
			apiCalls.Add(1)
			return nil, errors.New("connection timeout")
		case "v3-cinemeta.strem.io":
			return searchHTTPResponse(`{"meta":{"imdb_id":"tt1796960","moviedb_id":1407,"type":"series"}}`), nil
		case "www.themoviedb.org":
			if r.URL.Path == "/tv/1407" {
				return searchHTTPResponse(`<!doctype html><html><head>
					<meta property="og:title" content="国土安全" />
					<meta property="og:description" content="反恐悬疑剧。" />
				</head><body></body></html>`), nil
			}
			episodeWebCalls.Add(1)
			if r.URL.Path != "/tv/1407/season/1/episode/1" || r.URL.Query().Get("language") != "zh-CN" {
				t.Errorf("unexpected TMDB episode page URL: %s", r.URL)
			}
			return searchHTTPResponse(`<!doctype html><html><head>
				<meta property="og:title" content="试播集" />
				<meta property="og:description" content="海军陆战队中士被解救归国，中情局特工怀疑其已变节。" />
				<meta property="og:url" content="https://www.themoviedb.org/tv/1407/season/1/episode/1" />
			</head><body></body></html>`), nil
		default:
			return nil, fmt.Errorf("unexpected host: %s", r.URL.Host)
		}
	})
	t.Setenv("TMDB_API_KEY", "test-only-key")
	s.publicMetadataFallback = true
	s.series = []movieRelease{{ID: "tt1796960:1:1", Kind: "series", Name: "Homeland", Season: 1, Episode: 1}}

	got := metadataDecode(t, episodeMetadataRequest(s, "tt1796960:1:1"))
	if !got.Available || got.Metadata.EpisodeName != "试播集" ||
		!strings.Contains(got.Metadata.EpisodeSummary, "中情局特工") ||
		got.Metadata.SourceURL != "https://www.themoviedb.org/tv/1407/season/1/episode/1?language=zh-CN" {
		t.Fatalf("expected public TMDB episode fallback when API fails: %+v", got)
	}
	if apiCalls.Load() == 0 || episodeWebCalls.Load() != 1 {
		t.Fatalf("unexpected call counts: api=%d episodeWeb=%d", apiCalls.Load(), episodeWebCalls.Load())
	}

	// Case 2: No TMDB_API_KEY at all, publicMetadataFallback enabled -> still serves episode details.
	t.Setenv("TMDB_API_KEY", "")
	s2 := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "v3-cinemeta.strem.io":
			return searchHTTPResponse(`{"meta":{"imdb_id":"tt1796960","moviedb_id":1407,"type":"series"}}`), nil
		case "www.themoviedb.org":
			return searchHTTPResponse(`<!doctype html><html><head>
				<meta property="og:title" content="试播集" />
				<meta property="og:description" content="海军陆战队中士被解救归国。" />
				<meta property="og:url" content="https://www.themoviedb.org/tv/1407/season/1/episode/1" />
			</head><body></body></html>`), nil
		default:
			return nil, fmt.Errorf("unexpected host: %s", r.URL.Host)
		}
	})
	s2.publicMetadataFallback = true
	s2.series = []movieRelease{{ID: "tt1796960:1:1", Kind: "series", Name: "Homeland", Season: 1, Episode: 1}}
	got2 := metadataDecode(t, episodeMetadataRequest(s2, "tt1796960:1:1"))
	if !got2.Available || got2.Metadata.EpisodeName != "试播集" {
		t.Fatalf("expected no-key public TMDB episode fallback: %+v", got2)
	}

	// Case 3: Mismatched og:url (e.g. redirected to parent show page) is rejected.
	s3 := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "v3-cinemeta.strem.io":
			return searchHTTPResponse(`{"meta":{"imdb_id":"tt1796960","moviedb_id":1407,"type":"series"}}`), nil
		case "www.themoviedb.org":
			return searchHTTPResponse(`<!doctype html><html><head>
				<meta property="og:title" content="国土安全" />
				<meta property="og:description" content="全剧简介" />
				<meta property="og:url" content="https://www.themoviedb.org/tv/1407" />
			</head><body></body></html>`), nil
		default:
			return nil, fmt.Errorf("unexpected host: %s", r.URL.Host)
		}
	})
	s3.publicMetadataFallback = true
	s3.series = []movieRelease{{ID: "tt1796960:1:99", Kind: "series", Name: "Homeland", Season: 1, Episode: 99}}
	if w3 := episodeMetadataRequest(s3, "tt1796960:1:99"); w3.Code != http.StatusBadGateway {
		t.Fatalf("expected mismatched og:url episode fallback to return 502, got %d: %s", w3.Code, w3.Body.String())
	}
}

func TestProviderCooldownIgnoresShortSharedDeadlineAndTracksDeadStatuses(t *testing.T) {
	s := testServer(t)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "movies-api.accel.li":
			return nil, context.DeadlineExceeded
		case "52bt.example":
			return &http.Response{
				StatusCode: http.StatusGone,
				Header:     http.Header{"Content-Type": []string{"text/html"}},
				Body:       io.NopCloser(strings.NewReader("Gone")),
			}, nil
		case "cf.example":
			return &http.Response{
				StatusCode: http.StatusForbidden,
				Header:     http.Header{"Content-Type": []string{"text/html"}},
				Body:       io.NopCloser(strings.NewReader("<title>Just a moment...</title>")),
			}, nil
		default:
			return nil, fmt.Errorf("unexpected host %s", r.URL.Host)
		}
	})}

	// Fast shared context deadline (<3s RTT) must NOT penalize a healthy host into cooldown.
	for range providerFailureThreshold + 1 {
		expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		_, err := s.fetchProviderBytes(expired, "https://movies-api.accel.li/api/v2/list_movies.json", 64<<10, "movies-api.accel.li")
		cancel()
		if err == nil {
			t.Fatal("expected deadline exceeded error")
		}
	}
	if s.providerHostCoolingDown("movies-api.accel.li") {
		t.Fatal("short shared deadline must not put movies-api.accel.li into cooldown")
	}

	// HTTP 410 Gone and Cloudflare challenge pages MUST trip cooldown after threshold failures.
	for range providerFailureThreshold {
		_, _ = s.fetchProviderBytes(context.Background(), "https://52bt.example/search", 64<<10, "52bt.example")
		_, _ = s.fetchProviderBytes(context.Background(), "https://cf.example/search", 64<<10, "cf.example")
	}
	if !s.providerHostCoolingDown("52bt.example") {
		t.Fatal("expected 410 Gone host to enter cooldown")
	}
	if !s.providerHostCoolingDown("cf.example") {
		t.Fatal("expected Cloudflare challenge host to enter cooldown")
	}
}

func TestOpenSubtitlesUsesProviderHostCooldown(t *testing.T) {
	var hits atomic.Int32
	s := testServer(t)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		return &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":"unavailable"}`)),
		}, nil
	})}

	// OpenSubtitles REST host cooldown.
	for range providerFailureThreshold {
		_, err := s.fetchOpenSubtitlesRaw(context.Background(), "https://rest.opensubtitles.org/search/imdbid-0133093", 64<<10, "rest.opensubtitles.org")
		if err == nil {
			t.Fatal("expected 503 failure from rest.opensubtitles.org")
		}
	}
	if !s.providerHostCoolingDown("rest.opensubtitles.org") {
		t.Fatal("expected rest.opensubtitles.org to enter cooldown")
	}
	before := hits.Load()
	if _, err := s.fetchOpenSubtitlesRaw(context.Background(), "https://rest.opensubtitles.org/search/imdbid-0133093", 64<<10, "rest.opensubtitles.org"); !errors.Is(err, errProviderCooldown) {
		t.Fatalf("expected errProviderCooldown, got %v", err)
	}
	if hits.Load() != before {
		t.Fatalf("expected 0 outbound calls during rest.opensubtitles.org cooldown, got %d", hits.Load()-before)
	}

	// OpenSubtitles v1 API host cooldown.
	for range providerFailureThreshold {
		_, err := s.fetchOpenSubtitlesV1Query(context.Background(), "test-os-key", url.Values{"imdb_id": {"133093"}}, false)
		if err == nil {
			t.Fatal("expected 503 failure from api.opensubtitles.com")
		}
	}
	if !s.providerHostCoolingDown("api.opensubtitles.com") {
		t.Fatal("expected api.opensubtitles.com to enter cooldown")
	}
	before = hits.Load()
	if _, err := s.fetchOpenSubtitlesV1Query(context.Background(), "test-os-key", url.Values{"imdb_id": {"133093"}}, false); !errors.Is(err, errProviderCooldown) {
		t.Fatalf("expected errProviderCooldown for v1 API, got %v", err)
	}
	if hits.Load() != before {
		t.Fatalf("expected 0 outbound calls during api.opensubtitles.com cooldown, got %d", hits.Load()-before)
	}
}

func TestCinemetaAllowsLive307RedirectAndBlocksUntrustedHost(t *testing.T) {
	s := metadataTestServer(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "v3-cinemeta.strem.io":
			if strings.Contains(r.URL.Path, "tt45726477") {
				return &http.Response{
					StatusCode: http.StatusTemporaryRedirect,
					Header:     http.Header{"Location": []string{"https://cinemeta-live.strem.io/meta/movie/tt45726477.json"}},
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusTemporaryRedirect,
				Header:     http.Header{"Location": []string{"https://evil.example.com/meta/movie/tt9999999.json"}},
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		case "cinemeta-live.strem.io":
			return searchHTTPResponse(`{"meta":{"id":"tt45726477","imdb_id":"tt45726477","type":"movie","name":"Live Redirect Movie","year":"2026","description":"Served via live redirect"}}`), nil
		default:
			return nil, fmt.Errorf("unexpected host %s", r.URL.Host)
		}
	})

	rel, _, ok := s.fetchCinemetaMovieMeta(context.Background(), "tt45726477")
	if !ok || rel.Name != "Live Redirect Movie" || rel.Summary != "Served via live redirect" {
		t.Fatalf("expected 307 redirect to cinemeta-live.strem.io to succeed, got ok=%v rel=%+v", ok, rel)
	}
	if _, _, ok := s.fetchCinemetaMovieMeta(context.Background(), "tt9999999"); ok {
		t.Fatal("expected redirect to untrusted host evil.example.com to be rejected")
	}
}





