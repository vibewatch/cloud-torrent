package server

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestED2KPseudoTorrentFilteringAndParsing(t *testing.T) {
	seeders := 12
	pseudo := searchResult{
		Name:    "[torrent emule-qt.org] 欢迎来龙餐馆.2026.2160p.WEB-DL.H265.国语中字",
		ED2K:    "ed2k://|file|%5Btorrent+emule-qt.org%5D+foo|2500000000|0123456789ABCDEF0123456789ABCDEF|/",
		Size:    2500000000,
		Seeders: &seeders,
	}
	if !isED2KPseudoTorrentEntry(pseudo.Name) {
		t.Fatalf("expected pseudo emule-qt.org torrent entry to be detected")
	}
	if isGenuineED2KVideoResult(pseudo, "movie") {
		t.Fatalf("pseudo emule-qt.org entry must never be accepted as a downloadable eD2K video")
	}
	title, year, _, _, _, isSeries := parseAsianTorrentInfo(pseudo.Name)
	if title != "欢迎来龙餐馆" || year != 2026 || isSeries {
		t.Fatalf("expected parsed movie title 欢迎来龙餐馆 (2026), got title=%q year=%d series=%v", title, year, isSeries)
	}

	genuine := searchResult{
		Name:    "两京十五日.River.of.No.Return.S01E07.2026.2160p.IQ.WEB-DL.H265.DDP5.1-ColorWEB.mkv",
		ED2K:    "ed2k://|file|two-capitals-s01e07.mkv|1600000000|FEDCBA9876543210FEDCBA9876543210|/",
		Size:    1600000000,
		Seeders: &seeders,
	}
	if !isGenuineED2KVideoResult(genuine, "series") {
		t.Fatalf("expected genuine eD2K video file to be accepted")
	}
	sTitle, sYear, season, ep, pack, sIsSeries := parseAsianTorrentInfo(genuine.Name)
	if sTitle != "两京十五日" || sYear != 2026 || season != 1 || ep != 7 || pack != "" || !sIsSeries {
		t.Fatalf("unexpected series parse: title=%q year=%d S%dE%d pack=%q series=%v", sTitle, sYear, season, ep, pack, sIsSeries)
	}

	packTitle, _, pSeason, pEp, pPack, pIsSeries := parseAsianTorrentInfo("【高清剧集】大生意人.2026.第2季.全32集.国语中字.1080p")
	if packTitle != "大生意人" || pSeason != 2 || pEp != 0 || pPack != "全32集" || !pIsSeries {
		t.Fatalf("unexpected CJK pack parse: title=%q S%dE%d pack=%q series=%v", packTitle, pSeason, pEp, pPack, pIsSeries)
	}

	if r := inferRegionFromCountries("中国大陆", "中国香港"); r != "zh" {
		t.Fatalf("expected zh region, got %q", r)
	}
	if r := inferRegionFromCountries("韩国"); r != "kr" {
		t.Fatalf("expected kr region, got %q", r)
	}
	if r := inferRegionFromCountries("日本"); r != "jp" {
		t.Fatalf("expected jp region, got %q", r)
	}
	if r := inferRegionFromCountries("美国"); r != "west" {
		t.Fatalf("expected west region, got %q", r)
	}

	// Regression checks from real-world eD2K noise:
	// 1) Non-video extensions (.pdf/.epub) must be rejected even if large.
	pdfRes := searchResult{
		Name:    "密档.2026.合集.pdf",
		ED2K:    "ed2k://|file|midang.pdf|350000000|AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA|/",
		Size:    350000000,
		Seeders: &seeders,
	}
	if isGenuineED2KVideoResult(pdfRes, "movie") {
		t.Fatalf("PDF file must never pass as a genuine eD2K video")
	}
	// 2) Short CJK title must not match incidental substrings, JAV codes, or old years.
	for _, bad := range []string{
		"世界 间谍 绝密 档案（第1-4卷） 陈玉明.pdf",
		"IPZZ629 异常性欲治疗中心秘密档案 20250807(中字)(720p).x265.mkv",
		"[2018]三级片：香港剥削电影不为人知的故事.mp4",
		"时间和导航：从这里到那里的不为人知的故事Smithsonian Books2015.epub",
		"密档解密.2026.1080p.mkv",
	} {
		if matchesAsianDownloadName(bad, "密档", "Hideaway: The Dossiers", 2026, "movie") ||
			matchesAsianDownloadName(bad, "不为人知的故事", "", 2026, "series") {
			t.Fatalf("false-positive download name should be rejected: %q", bad)
		}
	}
	// 3) Valid CJK & bilingual filenames still match cleanly.
	for _, good := range []struct {
		name, title, orig, kind string
	}{
		{"敦煌英雄.2160p.HD国语中字无水印.mkv", "敦煌英雄", "", "movie"},
		{"Once.Upon.a.Time.in.the.Middle.East.2026.1080p.iQIYI.WEB-DL.H264.AAC-QuickI", "欢迎来龙餐馆", "Once Upon a Time in the Middle East", "movie"},
		{"密档.2026.1080p.WEB-DL.国语中字.mkv", "密档", "Hideaway: The Dossiers", "movie"},
		{"两京十五日.River.of.No.Return.S01E01.2026.2160p.IQ.WEB-DL.H265.mkv", "两京十五日", "River of No Return", "series"},
	} {
		if !matchesAsianDownloadName(good.name, good.title, good.orig, 2026, good.kind) {
			t.Fatalf("expected valid release %q to match %q", good.name, good.title)
		}
	}
}

func TestAsianCatalogDiscoveryMergesDoubanAndED2K(t *testing.T) {
	s := testServer(t)
	s.multiSourceCatalog = true
	now := time.Now().UTC()
	year := now.Year()

	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query().Get("q")
		switch r.URL.Host {
		case "m.douban.com":
			if strings.HasPrefix(r.URL.Path, "/rexxar/api/v2/subject/recent_hot/movie") {
				feedType := r.URL.Query().Get("type")
				category := r.URL.Query().Get("category")
				if feedType == "华语" && category == "热门" {
					return searchHTTPResponse(fmt.Sprintf(`{"items":[
						{"id":"36000001","title":"寒战1994","card_subtitle":"%d / 中国香港 中国大陆 / 犯罪 动作 / 梁乐民 / 郭富城","rating":{"value":7.8},"pic":{"large":"https://img1.doubanio.com/view/photo/l/public/p1.jpg"}}
					]}`, year)), nil
				}

				if feedType == "韩国" && category == "热门" {
					return searchHTTPResponse(fmt.Sprintf(`{"items":[
						{"id":"36000002","title":"帕凡舞曲","card_subtitle":"%d / 韩国 / 爱情 剧情 / 李宗弼 / 高我星","rating":{"value":7.5},"pic":{"large":"https://img2.doubanio.com/view/photo/l/public/p2.jpg"}}
					]}`, year)), nil
				}
				return searchHTTPResponse(`{"items":[]}`), nil
			}
			if strings.HasPrefix(r.URL.Path, "/rexxar/api/v2/subject/recent_hot/tv") {
				if r.URL.Query().Get("type") == "tv_domestic" {
					return searchHTTPResponse(fmt.Sprintf(`{"items":[
						{"id":"37000001","title":"两京十五日","card_subtitle":"%d / 中国大陆 / 古装 悬疑 / 张黎 / 成毅","rating":{"value":8.1},"pic":{"large":"https://img3.doubanio.com/view/photo/l/public/p3.jpg"}}
					]}`, year)), nil
				}
				return searchHTTPResponse(`{"items":[]}`), nil
			}
			if r.URL.Path == "/rexxar/api/v2/movie/36000001" {
				return searchHTTPResponse(fmt.Sprintf(`{"id":"36000001","title":"寒战1994","aka":["Cold War 1994"],"year":"%d","countries":["中国香港","中国大陆"],"genres":["犯罪","动作"],"intro":"香港警界风云再起。","durations":["118分钟"],"pubdate":["%d-03-01(中国大陆)"],"directors":[{"name":"梁乐民"}],"actors":[{"name":"郭富城"}],"rating":{"value":7.8},"pic":{"large":"https://img1.doubanio.com/view/photo/l/public/p1.jpg"}}`, year, year)), nil
			}
			if r.URL.Path == "/rexxar/api/v2/movie/36000002" {
				return searchHTTPResponse(fmt.Sprintf(`{"id":"36000002","title":"帕凡舞曲","aka":["파반느","Pavana"],"year":"%d","countries":["韩国"],"genres":["爱情","剧情"],"intro":"三个年轻人的温暖邂逅。","durations":["113分钟"],"pubdate":["%d-02-20(韩国)"],"directors":[{"name":"李宗弼"}],"actors":[{"name":"高我星"}],"rating":{"value":7.5},"pic":{"large":"https://img2.doubanio.com/view/photo/l/public/p2.jpg"}}`, year, year)), nil
			}
			if r.URL.Path == "/rexxar/api/v2/movie/36000003" {
				return searchHTTPResponse(fmt.Sprintf(`{"id":"36000003","title":"欢迎来龙餐馆","aka":["Welcome to Dragon Restaurant"],"year":"%d","countries":["中国大陆"],"genres":["剧情","喜剧"],"intro":"中餐馆里的人情冷暖。","durations":["121分钟"],"pubdate":["%d-04-01(中国大陆)"],"directors":[{"name":"文牧野"}],"actors":[{"name":"沈腾"}],"rating":{"value":7.6},"pic":{"large":"https://img4.doubanio.com/view/photo/l/public/p4.jpg"}}`, year, year)), nil
			}
			if r.URL.Path == "/rexxar/api/v2/tv/37000001" {
				return searchHTTPResponse(fmt.Sprintf(`{"id":"37000001","title":"两京十五日","aka":["River of No Return"],"year":"%d","countries":["中国大陆"],"genres":["古装","悬疑"],"intro":"大明太子十五日千里还京。","directors":[{"name":"张黎"}],"actors":[{"name":"成毅"}],"rating":{"value":8.1},"pic":{"large":"https://img3.doubanio.com/view/photo/l/public/p3.jpg"}}`, year)), nil
			}
		case "movie.douban.com":
			if r.URL.Path == "/j/subject_suggest" && strings.Contains(q, "欢迎来龙餐馆") {
				return searchHTTPResponse(fmt.Sprintf(`[{"id":"36000003","title":"欢迎来龙餐馆","sub_title":"Welcome to Dragon Restaurant","year":"%d","img":"https://img4.doubanio.com/view/photo/l/public/p4.jpg","type":"movie"}]`, year)), nil
			}
			return searchHTTPResponse(`[]`), nil
		case "ed2k-index.local":
			if strings.Contains(q, "国语") {
				return searchHTTPResponse(fmt.Sprintf(`{"files":[
					{"ed2k":"ed2k://|file|[torrent emule-qt.org] 欢迎来龙餐馆.%d.2160p.WEB-DL.国语中字|2200000000|11111111111111111111111111111111|/","fileType":"Video","sources":50,"completeSources":20},
					{"ed2k":"ed2k://|file|两京十五日.River.of.No.Return.S01E07.%d.2160p.WEB-DL.H265.mkv|1600000000|22222222222222222222222222222222|/","fileType":"Video","sources":18,"completeSources":10}
				]}`, year, year)), nil
			}
			return searchHTTPResponse(`{"files":[]}`), nil
		case "torrents-csv.com":
			switch {
			case strings.Contains(q, "寒战1994"):
				return searchHTTPResponse(fmt.Sprintf(`{"torrents":[{"infohash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","name":"寒战1994.%d.2160p.WEB-DL.粤语中字","size_bytes":4500000000,"seeders":42,"leechers":5,"created_unix":%d}]}`, year, now.Unix())), nil
			case strings.Contains(q, "Pavana"):
				// Korean movie discovered via Douban Chinese title, matched via English AKA fallback!
				return searchHTTPResponse(fmt.Sprintf(`{"torrents":[{"infohash":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","name":"Pavana.%d.1080p.NF.WEB-DL.Korean.Sub","size_bytes":3200000000,"seeders":33,"leechers":4,"created_unix":%d}]}`, year, now.Unix())), nil
			case strings.Contains(q, "欢迎来龙餐馆"):
				return searchHTTPResponse(fmt.Sprintf(`{"torrents":[{"infohash":"cccccccccccccccccccccccccccccccccccccccc","name":"欢迎来龙餐馆.%d.1080p.WEB-DL.国语中字","size_bytes":2800000000,"seeders":25,"leechers":3,"created_unix":%d}]}`, year, now.Unix())), nil
			default:
				return searchHTTPResponse(`{"torrents":[]}`), nil
			}
		}
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}

	movies := s.loadAsianCatalogMovies(t.Context(), now)
	byID := make(map[string]movieRelease, len(movies))
	for _, m := range movies {
		byID[m.ID] = m
	}

	hk, ok := byID["db36000001"]
	if !ok || hk.Region != "zh" || hk.OriginalName != "Cold War 1994" || len(hk.Torrents) == 0 {
		t.Fatalf("expected HK/Mainland movie db36000001 with region=zh and downloads, got %+v (all=%d)", hk, len(movies))
	}
	kr, ok := byID["db36000002"]
	if !ok || kr.Region != "kr" || kr.OriginalName != "Pavana" || len(kr.Torrents) == 0 {
		t.Fatalf("expected Korean movie db36000002 matched via English AKA fallback, got %+v", kr)
	}
	ed2kDiscovered, ok := byID["db36000003"]
	if !ok || len(ed2kDiscovered.Torrents) == 0 {
		t.Fatalf("expected eD2K pseudo-bridge discovered movie db36000003 resolved to TorrentsCSV magnet, got %+v", ed2kDiscovered)
	}
	for _, dl := range ed2kDiscovered.Torrents {
		if dl.ED2K != "" {
			t.Fatalf("pseudo-bridge eD2K entry must never be attached as downloadable ED2K link: %+v", dl)
		}
		if dl.Magnet == "" {
			t.Fatalf("expected real BT magnet from TorrentsCSV for eD2K-discovered movie: %+v", dl)
		}
	}

	series := s.loadAsianCatalogSeries(t.Context(), now)
	if len(series) != 1 {
		t.Fatalf("expected 1 Asian series episode from Douban+eD2K, got %d (%+v)", len(series), series)
	}
	ep := series[0]
	if ep.ID != "db37000001:1:7" || ep.Region != "zh" || len(ep.Torrents) != 1 || !strings.HasPrefix(ep.Torrents[0].ED2K, "ed2k://|file|") {
		t.Fatalf("expected genuine eD2K episode db37000001:1:7, got %+v", ep)
	}
}

func TestAsianMovieDiscoveryKeepsPreviousCalendarYear(t *testing.T) {
	s := testServer(t)
	now := time.Date(2027, 1, 1, 6, 0, 0, 0, time.UTC)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "m.douban.com":
			return searchHTTPResponse(`{"items":[
				{"id":"36000001","title":"Previous Film","card_subtitle":"2026 / 中国大陆 / 剧情"},
				{"id":"36000002","title":"Expired Film","card_subtitle":"2025 / 中国大陆 / 剧情"}
			]}`), nil
		case "ed2k-index.local":
			return searchHTTPResponse(`{"files":[]}`), nil
		}
		return nil, fmt.Errorf("unexpected host %q", r.URL.Host)
	})}
	candidates := s.collectDoubanCandidates(t.Context(), "movie", now)
	if len(candidates) != 1 || candidates[0].ID != "db36000001" || candidates[0].Year != 2026 {
		t.Fatalf("unexpected Asian movie retention: %+v", candidates)
	}
}

func TestLiveCatalogDownloadsRoutesAsianSafely(t *testing.T) {
	s := testServer(t)
	s.multiSourceCatalog = true
	var apiBayCJKCalls atomic.Int32

	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query().Get("q")
		switch r.URL.Host {
		case "apibay.org":
			if hasNonASCII(q) {
				apiBayCJKCalls.Add(1)
			}
			return searchHTTPResponse(`[]`), nil
		case "torrents-csv.com":
			return searchHTTPResponse(`{"torrents":[
				{"infohash":"dddddddddddddddddddddddddddddddddddddddd","name":"两京十五日.2026.第07集.1080p.WEB-DL.国语中字","size_bytes":1800000000,"seeders":30,"leechers":2,"created_unix":1770000000}
			]}`), nil
		case "ed2k-index.local":
			return searchHTTPResponse(`{"files":[
				{"ed2k":"ed2k://|file|[torrent emule-qt.org] 两京十五日.2026.第07集.2160p|2000000000|33333333333333333333333333333333|/","fileType":"Video","sources":99,"completeSources":50},
				{"ed2k":"ed2k://|file|两京十五日.S01E07.2026.1080p.WEB-DL.mkv|1400000000|44444444444444444444444444444444|/","fileType":"Video","sources":11,"completeSources":6}
			]}`), nil
		}
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}

	// Directly verify Western-only provider query guard.
	if _, ok := selectCatalogQueryForProvider("apibay", movieRelease{Name: "两京十五日", Kind: "series"}, "", "两京十五日 S01E07"); ok {
		t.Fatalf("expected apibay to skip raw CJK query with no Latin OriginalName")
	}
	if altQ, ok := selectCatalogQueryForProvider("apibay", movieRelease{Name: "两京十五日", OriginalName: "River of No Return", Kind: "series", Season: 1, Episode: 7}, "", "两京十五日 S01E07"); !ok || altQ != "River of No Return S01E07" {
		t.Fatalf("expected apibay to rewrite CJK query using Latin OriginalName, got ok=%v q=%q", ok, altQ)
	}

	rel := movieRelease{
		ID:          "db37000001:1:7",
		Kind:        "series",
		Name:        "两京十五日",
		Year:        2026,
		Region:      "zh",
		Season:      1,
		Episode:     7,
		SearchQuery: "两京十五日 S01E07",
	}
	downloads := s.resolveLiveCatalogDownloads(t.Context(), rel)
	if apiBayCJKCalls.Load() != 0 {
		t.Fatalf("expected 0 raw CJK calls to apibay.org, got %d", apiBayCJKCalls.Load())
	}
	hasMagnet, hasRealED2K := false, false
	for _, dl := range downloads {
		if strings.Contains(dl.Name, "emule-qt.org") {
			t.Fatalf("pseudo-bridge eD2K entry leaked into live downloads: %+v", dl)
		}
		if dl.Magnet != "" {
			hasMagnet = true
		}
		if strings.HasPrefix(dl.ED2K, "ed2k://|file|") && strings.Contains(dl.ED2K, "44444444444444444444444444444444") {
			hasRealED2K = true
		}
	}
	if !hasMagnet || !hasRealED2K {
		t.Fatalf("expected both CJK TorrentsCSV magnet and genuine eD2K link, got %+v", downloads)
	}
}

func TestDedupeCrossProviderMoviesAndSeries(t *testing.T) {
	zhNames := map[string]string{
		"tt34386754": "欢迎来龙餐馆",
		"tt32500958": "兰香如故",
	}
	moviesIn := []movieRelease{
		{
			ID: "tt34386754", Kind: "movie", Name: "Once Upon a Time in the Middle East", Year: 2026,
			Sources: []string{"TorrentsCSV"},
			Torrents: []movieTorrent{{
				Name: "Once.Upon.2026.1080p", Magnet: "magnet:?xt=urn:btih:1111111111111111111111111111111111111111", Seeders: 10,
			}},
		},
		{
			ID: "db35811064", Kind: "movie", Name: "欢迎来龙餐馆", Year: 2026, Region: "zh",
			Summary: "豆瓣简介", Sources: []string{"eD2K"},
			Torrents: []movieTorrent{{
				Name: "欢迎来龙餐馆.2026.1080p.mkv", ED2K: "ed2k://|file|long.mkv|1500000000|aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa|/", Seeders: 12,
			}},
		},
		{
			ID: "tt41605854", Kind: "movie", Name: "The Odyssey", Year: 2026,
			Torrents: []movieTorrent{{Name: "Odyssey.2026", Magnet: "magnet:?xt=urn:btih:2222222222222222222222222222222222222222", Seeders: 5}},
		},
		{
			ID: "tt33764258", Kind: "movie", Name: "The Odyssey", Year: 2026,
			Torrents: []movieTorrent{{Name: "Odyssey.Other.2026", Magnet: "magnet:?xt=urn:btih:3333333333333333333333333333333333333333", Seeders: 8}},
		},
	}
	moviesOut, movieMerges := dedupeCrossProviderMovies(moviesIn, zhNames)
	if len(moviesOut) != 3 {
		t.Fatalf("expected 3 deduplicated movies (db merged into tt, two distinct tt preserved), got %d: %+v", len(moviesOut), moviesOut)
	}
	if len(movieMerges) != 1 || movieMerges[0].CanonicalID != "tt34386754" {
		t.Fatalf("expected 1 merge into tt34386754, got %+v", movieMerges)
	}
	byMovieID := map[string]movieRelease{}
	for _, m := range moviesOut {
		byMovieID[m.ID] = m
	}
	if merged, ok := byMovieID["tt34386754"]; !ok || merged.Region != "zh" || len(merged.Torrents) != 2 {
		t.Fatalf("expected merged tt34386754 to keep region=zh and both BT+eD2K torrents, got %+v", merged)
	}
	if _, ok := byMovieID["db35811064"]; ok {
		t.Fatalf("expected duplicate Douban entry db35811064 to be merged away, got %+v", byMovieID)
	}

	seriesIn := []movieRelease{
		{
			ID: "tt32500958:1:1", Kind: "series", Name: "The Heir", Year: 2026, Season: 1, Episode: 1,
			Torrents: []movieTorrent{{Name: "The.Heir.S01E01.1080p", Magnet: "magnet:?xt=urn:btih:4444444444444444444444444444444444444444", Seeders: 15}},
		},
		{
			ID: "db36449295:1:1", Kind: "series", Name: "兰香如故", Year: 2026, Region: "zh", Season: 1, Episode: 1,
			Torrents: []movieTorrent{{Name: "兰香如故.S01E01.mkv", ED2K: "ed2k://|file|lx1.mkv|1200000000|bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb|/", Seeders: 8}},
		},
		{
			ID: "db36449295:1:0", Kind: "series", Name: "兰香如故", Year: 2026, Region: "zh", Season: 1, Episode: 0,
			Torrents: []movieTorrent{{Name: "兰香如故.S01.全集.1080p", Magnet: "magnet:?xt=urn:btih:5555555555555555555555555555555555555555", Seeders: 20}},
		},
	}
	seriesOut, seriesMerges := dedupeCrossProviderSeries(seriesIn, zhNames)
	if len(seriesOut) != 2 {
		t.Fatalf("expected 2 deduplicated series entries (S01E01 merged, S01 pack re-keyed to tt32500958:1:0), got %d: %+v", len(seriesOut), seriesOut)
	}
	if len(seriesMerges) != 1 || seriesMerges[0].CanonicalID != "tt32500958" {
		t.Fatalf("expected 1 series merge into tt32500958, got %+v", seriesMerges)
	}
	byID := map[string]movieRelease{}
	for _, ep := range seriesOut {
		byID[ep.ID] = ep
	}
	if ep, ok := byID["tt32500958:1:1"]; !ok || ep.Region != "zh" || len(ep.Torrents) != 2 {
		t.Fatalf("expected merged tt32500958:1:1 with region=zh and 2 torrents, got %+v", ep)
	}
	if pack, ok := byID["tt32500958:1:0"]; !ok || pack.Region != "zh" {
		t.Fatalf("expected season pack re-keyed to tt32500958:1:0, got %+v", byID)
	}
}
