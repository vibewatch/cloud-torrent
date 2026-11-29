package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMediaMetadataBackfillAndInteractiveMatch(t *testing.T) {
	t.Setenv("TMDB_API_KEY", "")
	t.Setenv("OMDB_API_KEY", "")

	s, m := testMediaLibrary(t)
	s.publicMetadataFallback = true
	mediaRoot := t.TempDir()
	configureMediaStorage(t, s, mediaRoot)
	for _, rel := range []string{
		"Movies/Fall 2- Deadpoint (2026)/Fall.2.Deadpoint.2026.1080p.mkv",
		"Movies/Personal/native movie #1.mp4",
		"Movies/Fall 2- Deadpoint (2026)/Extras/Deleted Scenes/Scene1.mkv",
		"TV Series/Black Mirror (2011)/Season 06/Black.Mirror.S06E01.Joan.Is.Awful.1080p.mkv",
		"TV Series/Black Mirror (2011)/Season 06/Black.Mirror.S06E02.Loch.Henry.1080p.mkv",
		"TV Series/Life/Season 01/Life.S01E01.Challenges.of.Life.1080p.mkv",
		"TV Series/河西走廊 1080P/河西走廊EP01.mp4",
		"Downloads/the.vietnam.war.2017.part01.1080p.mkv",
	} {
		full := filepath.Join(mediaRoot, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("video"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var providerHits atomic.Int32
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		providerHits.Add(1)
		switch r.URL.Host {
		case "v3-cinemeta.strem.io":
			p := r.URL.Path
			switch {
			case strings.Contains(p, "/catalog/movie/top/search="):
				if strings.Contains(strings.ToLower(p), "fall") {
					return searchHTTPResponse(`{"metas":[{"id":"tt29567915","name":"Fall 2: Deadpoint","releaseInfo":"2026","type":"movie","poster":"https://images.metahub.space/poster/medium/tt29567915/img"}]}`), nil
				}
				return searchHTTPResponse(`{"metas":[]}`), nil
			case p == "/meta/movie/tt29567915.json":
				return searchHTTPResponse(`{"meta":{"id":"tt29567915","name":"Fall 2: Deadpoint","year":"2026","description":"Two climbers face a deadly ridge.","genre":["Thriller"],"director":["Michael Spierig"],"cast":["Harriet Slater","Arsema Thomas"],"imdbRating":"6.8","runtime":"104 min","poster":"https://images.metahub.space/poster/medium/tt29567915/img"}}`), nil
			case strings.Contains(p, "/catalog/series/top/search="):
				lower := strings.ToLower(p)
				switch {
				case strings.Contains(lower, "black"):
					return searchHTTPResponse(`{"metas":[{"id":"tt2085059","name":"Black Mirror","releaseInfo":"2011–","type":"series","poster":"https://images.metahub.space/poster/medium/tt2085059/img"}]}`), nil
				case strings.Contains(lower, "life"):
					return searchHTTPResponse(`{"metas":[{"id":"tt0874936","name":"Life","releaseInfo":"2007–2009","type":"series"},{"id":"tt1533395","name":"Life","releaseInfo":"2009","type":"series"}]}`), nil
				case strings.Contains(lower, "vietnam"):
					return searchHTTPResponse(`{"metas":[{"id":"tt1877514","name":"The Vietnam War","releaseInfo":"2017","type":"series"}]}`), nil
				}
				return searchHTTPResponse(`{"metas":[]}`), nil
			case p == "/meta/series/tt2085059.json":
				return searchHTTPResponse(`{"meta":{"id":"tt2085059","name":"Black Mirror","releaseInfo":"2011–","description":"Sci-fi anthology series.","genre":["Drama","Sci-Fi"],"director":["Charlie Brooker"],"cast":["Annie Murphy","Salma Hayek"],"imdbRating":"8.7","runtime":"60 min","poster":"https://images.metahub.space/poster/medium/tt2085059/img","videos":[{"season":6,"episode":1,"name":"Joan Is Awful"},{"season":6,"episode":2,"name":"Loch Henry"}]}}`), nil
			case p == "/meta/series/tt0874936.json":
				return searchHTTPResponse(`{"meta":{"id":"tt0874936","name":"Life","releaseInfo":"2007–2009","description":"Detective drama.","director":["Rand Ravich"],"cast":["Damian Lewis"],"videos":[{"season":1,"episode":1,"name":"Merit Badge"}]}}`), nil
			case p == "/meta/series/tt1533395.json":
				return searchHTTPResponse(`{"meta":{"id":"tt1533395","name":"Life","releaseInfo":"2009","description":"BBC nature documentary exploring animal survival.","genre":["Documentary"],"director":["Martha Holmes"],"cast":["David Attenborough"],"imdbRating":"9.1","poster":"https://images.metahub.space/poster/medium/tt1533395/img","videos":[{"season":1,"episode":1,"name":"Challenges of Life"}]}}`), nil
			case p == "/meta/series/tt1877514.json":
				return searchHTTPResponse(`{"meta":{"id":"tt1877514","name":"The Vietnam War","releaseInfo":"2017","description":"Ten-part documentary series.","genre":["Documentary","History"],"director":["Ken Burns","Lynn Novick"],"cast":["Peter Coyote"],"imdbRating":"9.1","poster":"https://images.metahub.space/poster/medium/tt1877514/img","videos":[{"season":1,"episode":1,"name":"Deja Vu (1858-1961)"}]}}`), nil
			case p == "/meta/movie/tt0133093.json":
				return searchHTTPResponse(`{"meta":{"id":"tt0133093","name":"The Matrix","year":"1999","description":"A hacker learns the truth about reality.","genre":["Action","Sci-Fi"],"director":["Lana Wachowski"],"cast":["Keanu Reeves","Carrie-Anne Moss"],"imdbRating":"8.7","runtime":"136 min","poster":"https://m.media-amazon.com/images/M/matrix.jpg"}}`), nil
			}
		case "v3.sg.media-imdb.com":
			return searchHTTPResponse(`{"d":[]}`), nil
		case "movie.douban.com":
			if strings.Contains(r.URL.RawQuery, urlQueryCheck("河西走廊")) {
				if r.Header.Get("Referer") == "" {
					t.Errorf("Douban suggest missing Referer header")
				}
				return searchHTTPResponse(`[{"id":"25784883","title":"河西走廊","year":"2015","type":"tv","img":"https://img9.doubanio.com/view/photo/s_ratio_poster/public/p2231637184.jpg"}]`), nil
			}
			return searchHTTPResponse(`[]`), nil
		case "m.douban.com":
			if r.Header.Get("Referer") == "" {
				t.Errorf("Douban Rexxar missing Referer header")
			}
			switch r.URL.Path {
			case "/rexxar/api/v2/tv/25784883":
				return searchHTTPResponse(`{"id":"25784883","title":"河西走廊","original_title":"河西走廊","year":"2015","type":"tv","intro":"一部关于河西走廊历史与文明的纪录片。","genres":["纪录片","历史"],"durations":["50分钟"],"directors":[{"name":"赵启辰"}],"actors":[{"name":"吕树廷"}],"rating":{"value":9.7},"pic":{"large":"https://img9.doubanio.com/view/photo/s_ratio_poster/public/p2231637184.jpg"}}`), nil
			case "/rexxar/api/v2/search":
				if r.URL.Query().Get("q") == "tt29567915" {
					return searchHTTPResponse(`{"subjects":{"items":[{"target_type":"movie","target":{"id":"36900001","title":"坠落2：死点","year":"2026"}}]}}`), nil
				}
				return searchHTTPResponse(`{"subjects":{"items":[]}}`), nil
			case "/rexxar/api/v2/movie/36900001":
				return searchHTTPResponse(`{"id":"36900001","title":"坠落2：死点","original_title":"Fall 2: Deadpoint","year":"2026","type":"movie","intro":"两名登山者在绝壁求生。","genres":["惊悚"],"directors":[{"name":"迈克尔·斯派瑞"}],"actors":[{"name":"哈丽特·斯莱特"}],"rating":{"value":6.8},"pic":{"large":"https://img2.doubanio.com/view/photo/s_ratio_poster/public/p1.jpg"}}`), nil
			}
		case "www.wikidata.org", "www.themoviedb.org":
			return nil, errors.New("unreachable from mainland network")
		case "img9.doubanio.com":
			if r.Header.Get("Referer") == "" {
				t.Errorf("Douban image missing Referer header")
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
				Body:       searchHTTPResponse("fakejpeg").Body,
			}, nil
		}
		return searchHTTPResponse(`{}`), nil
	})}

	addStoredItem := func(id, relPath, category, title string, year, season, episode int, epTitle string) {
		var org *mediaOrganization
		if category != "" {
			org = &mediaOrganization{
				Category:     category,
				Title:        title,
				Year:         year,
				Season:       season,
				Episode:      episode,
				EpisodeTitle: epTitle,
			}
		}
		m.items[id] = mediaLibraryItem{
			ID:                id,
			Path:              relPath,
			FileName:          filepath.Base(relPath),
			DownloadDirectory: mediaRoot,
			StorageState:      "stored",
			ContentState:      "ready",
			DeleteState:       "active",
			Decision:          "kept",
			LibraryCategory:   category,
			LibraryTitle:      title,
			Organization:      org,
		}
	}

	addStoredItem("fall2", "Movies/Fall 2- Deadpoint (2026)/Fall.2.Deadpoint.2026.1080p.mkv", "movie", "Fall 2- Deadpoint", 2026, 0, 0, "")
	addStoredItem("personal", "Movies/Personal/native movie #1.mp4", "movie", "native movie #1", 0, 0, 0, "")
	addStoredItem("deleted-scene", "Movies/Fall 2- Deadpoint (2026)/Extras/Deleted Scenes/Scene1.mkv", "movie", "Scene1", 2026, 0, 0, "")
	orgBM1 := suggestMediaOrganization(mediaLibraryItem{
		Path:     "TV Series/Black Mirror (2011)/Season 06/Black.Mirror.S06E01.Joan.Is.Awful.1080p.mkv",
		FileName: "Black.Mirror.S06E01.Joan.Is.Awful.1080p.mkv",
	})
	if orgBM1.Title != "Black Mirror" || orgBM1.Year != 2011 || orgBM1.Season != 6 || orgBM1.Episode != 1 {
		t.Fatalf("unexpected Black Mirror organization: %+v", orgBM1)
	}
	addStoredItem("bm1", "TV Series/Black Mirror (2011)/Season 06/Black.Mirror.S06E01.Joan.Is.Awful.1080p.mkv", "series", orgBM1.Title, orgBM1.Year, 6, 1, orgBM1.EpisodeTitle)
	addStoredItem("bm2", "TV Series/Black Mirror (2011)/Season 06/Black.Mirror.S06E02.Loch.Henry.1080p.mkv", "series", "Black Mirror", 2011, 6, 2, "")
	addStoredItem("life1", "TV Series/Life/Season 01/Life.S01E01.Challenges.of.Life.1080p.mkv", "series", "Life", 0, 1, 1, "Challenges of Life")
	orgHX := suggestMediaOrganization(mediaLibraryItem{
		Path:     "TV Series/河西走廊 1080P/河西走廊EP01.mp4",
		FileName: "河西走廊EP01.mp4",
	})
	if orgHX.Season != 1 || orgHX.Episode != 1 {
		t.Fatalf("expected standalone EP01 to parse as S01E01, got %+v", orgHX)
	}
	addStoredItem("hexi1", "TV Series/河西走廊 1080P/河西走廊EP01.mp4", "series", orgHX.Title, 0, orgHX.Season, orgHX.Episode, "")
	addStoredItem("vietnam1", "Downloads/the.vietnam.war.2017.part01.1080p.mkv", "movie", "the vietnam war", 2017, 0, 0, "")

	m.backfillMissingMetadata(context.Background())

	m.mu.Lock()
	fall := m.items["fall2"]
	personal := m.items["personal"]
	deletedScene := m.items["deleted-scene"]
	bm1 := m.items["bm1"]
	bm2 := m.items["bm2"]
	life1 := m.items["life1"]
	hexi1 := m.items["hexi1"]
	vietnam1 := m.items["vietnam1"]
	m.mu.Unlock()

	if fall.Catalog.ID != "tt29567915" || fall.Catalog.Summary == "" || len(fall.Catalog.Stars) == 0 || fall.Catalog.Poster == "" {
		t.Fatalf("Fall 2 metadata incomplete: %+v", fall.Catalog)
	}
	if personal.Catalog.ID != "" {
		t.Fatalf("yearless personal video should not auto-match: %+v", personal.Catalog)
	}
	if deletedScene.Catalog.ID != "" {
		t.Fatalf("Deleted Scenes extra should be excluded from feature metadata backfill: %+v", deletedScene.Catalog)
	}
	if bm1.Catalog.ID != "tt2085059:6:1" || bm2.Catalog.ID != "tt2085059:6:2" || bm2.Catalog.EpisodeName != "Loch Henry" {
		t.Fatalf("Black Mirror group metadata incomplete: bm1=%+v bm2=%+v", bm1.Catalog, bm2.Catalog)
	}
	if life1.Catalog.ID != "tt1533395:1:1" || !strings.Contains(life1.Catalog.Summary, "BBC") {
		t.Fatalf("Life failed episode-title disambiguation: %+v", life1.Catalog)
	}
	if hexi1.Catalog.ID != "db25784883:1:1" || hexi1.Catalog.Name != "河西走廊" || len(hexi1.Catalog.Director) == 0 || hexi1.Catalog.Poster == "" {
		t.Fatalf("Hexi Corridor Douban fallback failed: %+v", hexi1.Catalog)
	}
	if vietnam1.Catalog.ID != "tt1877514:1:1" || vietnam1.Catalog.Kind != "series" {
		t.Fatalf("Vietnam War miniseries part01 fallback failed: %+v", vietnam1.Catalog)
	}

	// Second sweep on complete items must not rewrite library file.
	statBefore, err := os.Stat(m.path)
	if err != nil {
		t.Fatal(err)
	}
	m.backfillMissingMetadata(context.Background())
	statAfter, err := os.Stat(m.path)
	if err != nil {
		t.Fatal(err)
	}
	if !statAfter.ModTime().Equal(statBefore.ModTime()) {
		t.Fatalf("unchanged metadata sweep rewrote media-library.json")
	}

	// Douban zh-CN metadata fallback when Wikidata & TMDB HTML are unreachable (both base series ID and episode ID):
	w := request(s, "GET", "/api/catalog/metadata?id=db25784883&kind=series&language=zh-CN", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "河西走廊") {
		t.Fatalf("Douban ID zh-CN metadata endpoint failed: %d %s", w.Code, w.Body.String())
	}
	w = request(s, "GET", "/api/catalog/metadata?id=db25784883:1:1&kind=series&language=zh-CN", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "河西走廊") {
		t.Fatalf("Douban episode ID zh-CN metadata endpoint failed: %d %s", w.Code, w.Body.String())
	}
	w = request(s, "GET", "/api/catalog/metadata?id=tt29567915&kind=movie&language=zh-CN", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "坠落2：死点") {
		t.Fatalf("Douban IMDb zh-CN fallback failed: %d %s", w.Code, w.Body.String())
	}

	// Douban poster proxy allowlist & series episode poster fallback:
	w = request(s, "GET", hexi1.Catalog.Poster, "")
	if w.Code != http.StatusOK || w.Body.String() != "fakejpeg" {
		t.Fatalf("Douban series poster proxy failed: %d", w.Code)
	}

	// Interactive search via GET /api/media-library/{id}/metadata:
	w = request(s, "GET", "/api/media-library/personal/metadata?q=Fall+2&kind=movie", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "tt29567915") {
		t.Fatalf("interactive metadata search failed: %d %s", w.Code, w.Body.String())
	}

	// Interactive manual metadata apply on yearless item via POST /api/media-library/{id}/metadata:
	w = request(s, "POST", "/api/media-library/personal/metadata", `{"catalogId":"tt0133093","kind":"movie","scope":"file"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("manual metadata apply failed: %d %s", w.Code, w.Body.String())
	}
	var applied struct {
		Updated int `json:"updated"`
		Item    struct {
			Catalog *movieRelease `json:"catalog"`
		} `json:"item"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &applied); err != nil {
		t.Fatal(err)
	}
	if applied.Updated != 1 || applied.Item.Catalog == nil || applied.Item.Catalog.ID != "tt0133093" || applied.Item.Catalog.Name != "The Matrix" {
		t.Fatalf("unexpected manual metadata apply payload: %+v", applied)
	}
}

func urlQueryCheck(sub string) string {
	return strings.ReplaceAll(url.QueryEscape(sub), "+", "%20")
}
