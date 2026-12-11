package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/time/rate"
)

func TestBuiltInSearchAggregatesProviders(t *testing.T) {
	s := testServer(t)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "archive.org":
			if r.URL.Query().Get("page") != "1" || !strings.Contains(r.URL.Query().Get("q"), "Archive BitTorrent") {
				t.Errorf("unexpected Archive request: %s", r.URL)
			}

			return searchHTTPResponse(`{"response":{"numFound":21,"docs":[{"identifier":"archive","title":"Archive result","item_size":4096,"date":"2025-09-01 12:00:00"}]}}`), nil
		case "nyaa.si":
			if r.URL.Query().Get("page") != "rss" || r.URL.Query().Get("m") != "1" || r.URL.Query().Get("q") != "example" {
				t.Errorf("unexpected Nyaa request: %s", r.URL)
			}
			return searchHTTPResponse(`<?xml version="1.0"?>
<rss xmlns:nyaa="https://nyaa.si/xmlns/nyaa"><channel><item>
<title>Nyaa result</title>
<link>magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&amp;dn=Nyaa+result</link>
<guid>https://nyaa.si/view/123</guid>
<pubDate>Mon, 01 Sep 2025 12:00:00 +0000</pubDate>
<nyaa:size>1.5 GiB</nyaa:size><nyaa:seeders>42</nyaa:seeders><nyaa:leechers>3</nyaa:leechers>
</item></channel></rss>`), nil
		case "movies-api.accel.li":
			if r.URL.Query().Get("query_term") != "example" || r.URL.Query().Get("sort_by") != "seeds" {
				t.Errorf("unexpected YTS request: %s", r.URL)
			}
			return searchHTTPResponse(`{"status":"ok","data":{"movie_count":21,"limit":20,"page_number":1,"movies":[{
				"title":"Movie","title_long":"Movie (2025)","url":"https://yts.gg/movies/movie-2025",
				"torrents":[{"url":"https://movies-api.accel.li/torrent/movie.torrent","hash":"abcdef0123456789abcdef0123456789abcdef01",
				"quality":"1080p","type":"bluray","video_codec":"x264","bit_depth":"8","size_bytes":"2097152",
				"seeds":10,"peers":2,"date_uploaded":"2025-09-02 10:30:00"}]}]}}`), nil
		case "api.knaben.org":
			if r.Method != http.MethodPost {
				t.Errorf("unexpected Knaben method: %s", r.Method)
			}
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"query":"example"`) || strings.Contains(string(body), `"hide_xxx":true`) ||
				!strings.Contains(string(body), `"hide_unsafe":true`) {
				t.Errorf("unexpected Knaben body: %s", body)
			}
			return searchHTTPResponse(`{"total":{"relation":"eq","value":21},"hits":[{
				"title":"Knaben result","bytes":3145728,"date":"2025-09-03T12:00:00Z",
				"details":"https://knaben.org/details/example","hash":"1111111111111111111111111111111111111111",
				"link":null,"magnetUrl":"magnet:?xt=urn:btih:1111111111111111111111111111111111111111",
				"tracker":"LinuxTracker","seeders":8,"peers":1}]}`), nil
		case "feed.animetosho.net":
			return searchHTTPResponse(`[{"title":"Anime Tosho result","info_hash":"2222222222222222222222222222222222222222",
				"total_size":4194304,"timestamp":1756987200,"seeders":7,"leechers":2,
				"torrent_url":"https://animetosho.net/download/1/torrent",
				"magnet_uri":"magnet:?xt=urn:btih:2222222222222222222222222222222222222222",
				"link":"https://animetosho.net/view/1"}]`), nil
		case "subsplease.org":
			if r.URL.Query().Get("p") != "0" {
				t.Errorf("application page 1 did not request SubsPlease page 0: %s", r.URL)
			}
			return searchHTTPResponse(`{"SubsPlease result":{"release_date":"Thu, 04 Sep 2025 12:00:00 +0000",
				"page":"subsplease-result","downloads":[{"res":"1080","magnet":"magnet:?xt=urn:btih:3333333333333333333333333333333333333333&xl=5242880"}]}}`), nil
		case "yourbittorrent.com":
			return searchHTTPResponse(`{"status":"ok","count":1,"total_found":21,"results":[{
				"name":"YourBittorrent example","infohash":"4444444444444444444444444444444444444444",
				"magnet":"magnet:?xt=urn:btih:4444444444444444444444444444444444444444",
				"torrent_file":"https://yourbittorrent.com/down/4.torrent",
				"url":"https://yourbittorrent.com/torrent/4/example.html","category":"Software",
				"size_bytes":6291456,"seeds":6,"peers":1,"added_iso":"2025-09-05T12:00:00Z"}]}`), nil
		case "bangumi.moe":
			return searchHTTPResponse(`{"success":true,"count":21,"page_count":2,"torrents":[{
				"title":"Bangumi example","magnet":"magnet:?xt=urn:btih:5555555555555555555555555555555555555555",
				"infoHash":"5555555555555555555555555555555555555555","size":"7.0 MiB",
				"seeders":5,"leechers":1,"publish_time":"2025-09-06T12:00:00Z"}]}`), nil
		case "academictorrents.com":
			return searchHTTPResponse(`<rss><channel><item><title>Academic example</title><category>Dataset</category>
				<infohash>6666666666666666666666666666666666666666</infohash>
				<link>https://academictorrents.com/details/6666666666666666666666666666666666666666</link>
				<description>Example research data</description><size>7340032</size></item></channel></rss>`), nil
		case "fosstorrents.com":
			return searchHTTPResponse(`<rss><channel><item><title>FOSS example</title>
				<description>Example operating system</description>
				<link>https://fosstorrents.com/direct-files/example.iso.torrent</link>
				<pubDate>Sun, 07 Sep 2025 12:00:00 +0000</pubDate></item></channel></rss>`), nil
		case "archlinux.org":
			return searchHTTPResponse(`{"version":1,"releases":[{
				"version":"example","kernel_version":"7.0","release_date":"2025-09-08","available":true,
				"magnet_uri":"magnet:?xt=urn:btih:7777777777777777777777777777777777777777",
				"torrent_url":"/releng/releases/example/torrent/"}]}`), nil
		case "torrents-csv.com":
			return searchHTTPResponse(`{"next":123,"torrents":[{
				"infohash":"8888888888888888888888888888888888888888","name":"CSV example",
				"size_bytes":8388608,"created_unix":1757419200,"seeders":4,"leechers":1}]}`), nil
		case "www.torlock.com":
			return searchHTTPResponse(`<rss xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel><item>
				<title>Torlock example</title>
				<guid>https://www.torlock.com/torrent/1/example.html</guid>
				<pubDate>Wed, 10 Sep 2025 12:00:00 +0000</pubDate><size>9437184</size>
				<link>magnet:?xt=urn:btih:9999999999999999999999999999999999999999</link>
				<category>4000</category><torznab:attr name="seeders" value="9"/>
				<torznab:attr name="peers" value="11"/></item></channel></rss>`), nil
		case "acg.rip":
			return searchHTTPResponse(`<rss xmlns:torrent="http://xmlns.ezrss.it/0.1/"><channel><item>
				<title>ACG example</title><link>https://acg.rip/t/1</link>
				<pubDate>Thu, 11 Sep 2025 12:00:00 +0000</pubDate>
				<enclosure url="https://acg.rip/t/1.torrent" length="0"/>
				<torrent:contentLength>10485760</torrent:contentLength></item></channel></rss>`), nil
		case "mikanani.me":
			return searchHTTPResponse(`<rss><channel><item><title>Mikan example</title>
				<link>https://mikanani.me/Home/Episode/1</link>
				<torrent xmlns="https://mikanani.me/0.1/"><contentLength>11534336</contentLength>
				<pubDate>2025-09-12T12:00:00</pubDate></torrent>
				<enclosure url="https://mikanani.me/Download/1.torrent" length="11534336"/></item></channel></rss>`), nil
		case "www.anirena.com":
			return searchHTTPResponse(`<rss><channel><item><title>AniRena example</title>
				<link>https://www.anirena.com/torrents/1</link>
				<description>Size: 12.0 MiB | Category: Anime</description>
				<pubDate>Sat, 13 Sep 2025 12:00:00 +0000</pubDate>
				<enclosure url="https://www.anirena.com/torrents/1.torrent" length="0"/></item></channel></rss>`), nil
		case "apibay.org":
			return searchHTTPResponse(`[{"id":"1","name":"APIBay example",
				"info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","category":"303",
				"size":"13631488","seeders":"13","leechers":"2","added":"1757937600"}]`), nil
		case "bitsearch.eu":
			return searchHTTPResponse(`{"success":true,"results":[{
				"infohash":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","title":"BitSearch example",
				"size":14680064,"category":5,"seeders":12,"leechers":2,
				"createdAt":"2025-09-16T12:00:00Z"}],
				"pagination":{"page":1,"hasNext":true}}`), nil
		case "www.torrentdownloads.pro":
			if strings.HasPrefix(r.URL.Path, "/torrent/") {
				return searchHTTPResponse(`<html><h1 class="movies">
					<img src="/templates/new/images/icons/menu_icon7.png"/><span>Software</span></h1></html>`), nil
			}
			return searchHTTPResponse(`<rss><channel><item><title>TorrentDownloads example</title>
				<link>/torrent/1/example</link><pubDate>Wed, 17 Sep 2025 12:00:00 +0000</pubDate>
				<size>15728640</size><seeders>11</seeders><leechers>2</leechers>
				<info_hash>cccccccccccccccccccccccccccccccccccccccc</info_hash></item></channel></rss>`), nil
		case "1337x.to":
			if strings.HasPrefix(r.URL.Path, "/search/") {
				return searchHTTPResponse(`<html><table><tr>
					<td class="coll-1"><a href="/sub/1/">Movies</a><a href="/torrent/1/example/">1337x example</a></td>
					<td class="coll-2 seeds">10</td><td class="coll-3 leeches">2</td>
					<td class="coll-4 size">16 MiB</td></tr></table></html>`), nil
			}
			return searchHTTPResponse(`<html><a href="magnet:?xt=urn:btih:dddddddddddddddddddddddddddddddddddddddd">Magnet</a></html>`), nil
		case "www.limetorrents.fun":
			if strings.HasPrefix(r.URL.Path, "/search/") {
				return searchHTTPResponse(`<html><table><tr>
					<td><div class="tt-name"><a href="/lime-example-torrent-1.html">Lime example</a></div></td>
					<td>Today - in Applications</td><td>17 MiB</td><td class="tdseed">9</td><td class="tdleech">1</td>
					</tr></table></html>`), nil
			}
			return searchHTTPResponse(`<html><a href="magnet:?xt=urn:btih:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee">Magnet</a></html>`), nil
		case "torrentgalaxy.info":
			if strings.HasPrefix(r.URL.Path, "/get-posts/") {
				return searchHTTPResponse(`<html><div class="tgxtablerow">
					<a href="/get-posts/category:Apps">Apps</a>
					<a title="TorrentGalaxy example" href="/post-detail/1/example/">TorrentGalaxy example</a>
					<span class="badge-secondary">18 MiB</span>
					<span title="Seeders/Leechers">[8/1]</span></div></html>`), nil
			}
			return searchHTTPResponse(`<html><a href="magnet:?xt=urn:btih:ffffffffffffffffffffffffffffffffffffffff">Magnet</a></html>`), nil
		case "therarbg.com":
			return searchHTTPResponse(`{"links":{"next":"/?page=2"},"results":[{
				"pk":"rarbg1","n":"TheRARBG example","c":"Movies","s":19922944,
				"se":25,"le":3,"a":1757937600,"h":"1000000000000000000000000000000000000001"}]}`), nil
		case "eztvx.to":
			return searchHTTPResponse(`{"torrents":[{
				"hash":"1000000000000000000000000000000000000002",
				"magnet_url":"magnet:?xt=urn:btih:1000000000000000000000000000000000000002",
				"title":"EZTV example S01E01","torrent_url":"https://zoink.ch/torrent/eztv1.torrent",
				"episode_url":"https://eztvx.to/ep/1/example/","seeds":19,"peers":22,
				"date_released_unix":1757937600,"size_bytes":20971520}]}`), nil
		case "rutor.is":
			return searchHTTPResponse(`<html><table><tr class="gai">
				<td>15 Sep 25</td>
				<td><a href="magnet:?xt=urn:btih:1000000000000000000000000000000000000003">M</a>
				<a href="/torrent/99/example">RuTor example</a></td>
				<td>21 MiB</td>
				<td><span class="green">18</span> <span class="red">2</span></td></tr></table></html>`), nil
		case "byrutgame.org":
			if strings.HasPrefix(r.URL.Path, "/engine/ajax/") {
				return searchHTTPResponse(`{"items":[{"title":"Byrutor example","year":"2025","url":"https://byrutgame.org/100-example.html"}]}`), nil
			}
			return searchHTTPResponse(`<html><h1>Byrutor example</h1><div class="persize_bottom">22 MiB</div>
				<a href="magnet:?xt=urn:btih:1000000000000000000000000000000000000004">Magnet</a></html>`), nil
		case "fitgirl-repacks.site":
			return searchHTTPResponse(`<?xml version="1.0"?><rss xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><item>
				<title>FitGirl example</title><link>https://fitgirl-repacks.site/example/</link>
				<pubDate>Tue, 16 Sep 2025 12:00:00 +0000</pubDate>
				<content:encoded><![CDATA[<p>Repack Size: 23 MiB</p><a href="magnet:?xt=urn:btih:1000000000000000000000000000000000000005">magnet</a>]]></content:encoded>
				</item></channel></rss>`), nil
		case "library.kiwix.org", "opds.library.kiwix.org":
			return searchHTTPResponse(`<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><entry>
				<title>Kiwix example</title><summary>Offline Wikipedia archive</summary>
				<updated>2025-09-16T12:00:00Z</updated>
				<link rel="http://opds-spec.org/acquisition/open-access" href="https://download.kiwix.org/zim/wikipedia/example.zim.meta4" length="25165824"/>
				</entry></feed>`), nil
		case "linuxtracker.org":
			return searchHTTPResponse(`<html><table><tr>
				<td><a href="/torrents/1000000000000000000000000000000000000007/">LinuxTracker example</a></td>
				<td>25 MiB</td><td>2025-09-16</td>
				<td class="seeds">17</td><td class="leeches">1</td></tr></table></html>`), nil
		case "share.dmhy.org":
			return searchHTTPResponse(`<?xml version="1.0"?><rss><channel><item>
				<title>DMHY example</title><link>https://share.dmhy.org/topics/view/1_example.html</link>
				<pubDate>Tue, 16 Sep 2025 12:00:00 +0000</pubDate>
				<category domain="https://share.dmhy.org/topics/list/sort_id/2">Anime</category>
				<enclosure url="magnet:?xt=urn:btih:1000000000000000000000000000000000000008" length="26214400"/>
				</item></channel></rss>`), nil
		case "www.tokyotosho.se":
			return searchHTTPResponse(`<?xml version="1.0"?><rss><channel><item>
				<title>TokyoTosho example</title><guid>https://www.tokyotosho.se/details.php?id=1</guid>
				<pubDate>Tue, 16 Sep 2025 12:00:00 +0000</pubDate><category>Anime</category>
				<description><![CDATA[<a href="magnet:?xt=urn:btih:1000000000000000000000000000000000000009">Magnet Link</a> | Size: 26 MiB]]></description>
				</item></channel></rss>`), nil
		case "ytxwhdnw.529075.xyz":
			return searchHTTPResponse(`<html><article class="resource-card">
				<a href="/hash/1000000000000000000000000000000000000010">【Video】52BT example</a>
				<div>Size: 27 MiB Added: 2025-09-16</div></article></html>`), nil
		case "ed2k-index.local":
			return searchHTTPResponse(`{"files":[{"ed2k":"ed2k://|file|eD2K.example.2025.1080p.mkv|29360128|31D6CFE0D16AE931B73C59D7E0C089C0|/","fileType":"Video","sources":15,"completeSources":12}]}`), nil
		case "kad-index.local":
			return searchHTTPResponse(`{"files":[{"ed2k":"ed2k://|file|KAD.example.2025.1080p.mkv|30408704|41D6CFE0D16AE931B73C59D7E0C089C1|/","fileType":"Video","sources":22,"completeSources":14}]}`), nil
		default:
			t.Errorf("unexpected provider host: %s", r.URL.Host)
			return searchHTTPResponse(""), nil
		}
	})}

	w := request(s, "GET", "/api/search?q=example&page=1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("search response: %d %s", w.Code, w.Body)
	}
	var result searchResponse
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Results) != 34 || !result.More || len(result.Warnings) != 0 {
		t.Fatalf("unexpected aggregate response: len=%d more=%v warnings=%v", len(result.Results), result.More, result.Warnings)
	}
	byProvider := make(map[string]searchResult, len(result.Results))
	for _, item := range result.Results {
		byProvider[item.Provider] = item
	}
	if archive := byProvider["Internet Archive"]; archive.Provider != "Internet Archive" || archive.Size != 4096 || archive.Published == "" {
		t.Fatalf("unexpected Archive result: %+v", archive)
	}
	if nyaa := byProvider["Nyaa"]; nyaa.Provider != "Nyaa" || nyaa.Magnet == "" || nyaa.Size != 1610612736 ||
		nyaa.Seeders == nil || *nyaa.Seeders != 42 || nyaa.URL != "https://nyaa.si/view/123" {
		t.Fatalf("unexpected Nyaa result: %+v", nyaa)
	}
	if yts := byProvider["YTS"]; yts.Provider != "YTS" || yts.Torrent == "" || yts.Size != 2097152 ||
		!strings.Contains(yts.Name, "1080p") || yts.Seeders == nil || *yts.Seeders != 10 {
		t.Fatalf("unexpected YTS result: %+v", yts)
	}
	if knaben := byProvider["Knaben"]; knaben.Provider != "Knaben" || knaben.Magnet == "" ||
		knaben.Indexer != "LinuxTracker" || knaben.Seeders == nil || *knaben.Seeders != 8 {
		t.Fatalf("unexpected Knaben result: %+v", knaben)
	}
	if anime := byProvider["Anime Tosho"]; anime.Provider != "Anime Tosho" || anime.Magnet == "" ||
		anime.Size != 4194304 || anime.Seeders == nil || *anime.Seeders != 7 {
		t.Fatalf("unexpected Anime Tosho result: %+v", anime)
	}
	if subs := byProvider["SubsPlease"]; subs.Provider != "SubsPlease" || subs.Magnet == "" ||
		subs.Size != 5242880 || !strings.Contains(subs.Name, "1080p") {
		t.Fatalf("unexpected SubsPlease result: %+v", subs)
	}
	if item := byProvider["YourBittorrent"]; item.Provider != "YourBittorrent" || item.Magnet == "" ||
		item.Torrent == "" || item.Seeders == nil || *item.Seeders != 6 {
		t.Fatalf("unexpected YourBittorrent result: %+v", item)
	}
	if item := byProvider["Bangumi Moe"]; item.Provider != "Bangumi Moe" || item.Magnet == "" ||
		item.Size != 7340032 || item.Seeders == nil || *item.Seeders != 5 {
		t.Fatalf("unexpected Bangumi result: %+v", item)
	}
	if item := byProvider["Academic Torrents"]; item.Provider != "Academic Torrents" || item.Magnet == "" ||
		item.Torrent == "" || item.Size != 7340032 {
		t.Fatalf("unexpected Academic Torrents result: %+v", item)
	}
	if item := byProvider["FOSS Torrents"]; item.Provider != "FOSS Torrents" || item.Torrent == "" ||
		item.Published == "" {
		t.Fatalf("unexpected FOSS Torrents result: %+v", item)
	}
	if item := byProvider["Arch Linux"]; item.Provider != "Arch Linux" || item.Magnet == "" ||
		item.Torrent == "" || item.Published == "" {
		t.Fatalf("unexpected Arch Linux result: %+v", item)
	}
	if item := byProvider["Torrents CSV"]; item.Provider != "Torrents CSV" || item.Magnet == "" ||
		item.Size != 8388608 || item.Seeders == nil || *item.Seeders != 4 {
		t.Fatalf("unexpected Torrents CSV result: %+v", item)
	}
	if item := byProvider["Torlock"]; item.Provider != "Torlock" || item.Magnet == "" ||
		item.Size != 9437184 || item.Leechers == nil || *item.Leechers != 2 {
		t.Fatalf("unexpected Torlock result: %+v", item)
	}
	if item := byProvider["ACG.RIP"]; item.Provider != "ACG.RIP" || item.Torrent == "" ||
		item.Size != 10485760 || item.Published == "" {
		t.Fatalf("unexpected ACG.RIP result: %+v", item)
	}
	if item := byProvider["Mikan"]; item.Provider != "Mikan" || item.Torrent == "" ||
		item.Size != 11534336 || item.Published == "" {
		t.Fatalf("unexpected Mikan result: %+v", item)
	}
	if item := byProvider["AniRena"]; item.Provider != "AniRena" || item.Torrent == "" ||
		item.Size != 12582912 || item.Published == "" {
		t.Fatalf("unexpected AniRena result: %+v", item)
	}
	if item := byProvider["APIBay"]; item.Provider != "APIBay" || item.Magnet == "" ||
		item.Size != 13631488 || item.Seeders == nil || *item.Seeders != 13 {
		t.Fatalf("unexpected APIBay result: %+v", item)
	}
	if item := byProvider["BitSearch"]; item.Provider != "BitSearch" || item.Magnet == "" ||
		item.Size != 14680064 || item.Seeders == nil || *item.Seeders != 12 {
		t.Fatalf("unexpected BitSearch result: %+v", item)
	}
	if item := byProvider["TorrentDownloads"]; item.Provider != "TorrentDownloads" || item.Magnet == "" ||
		item.Size != 15728640 || item.Seeders == nil || *item.Seeders != 11 {
		t.Fatalf("unexpected TorrentDownloads result: %+v", item)
	}
	if item := byProvider["1337x"]; item.Provider != "1337x" || item.Magnet == "" ||
		item.Size != 16777216 || item.Seeders == nil || *item.Seeders != 10 {
		t.Fatalf("unexpected 1337x result: %+v", item)
	}
	if item := byProvider["LimeTorrents"]; item.Provider != "LimeTorrents" || item.Magnet == "" ||
		item.Size != 17825792 || item.Seeders == nil || *item.Seeders != 9 {
		t.Fatalf("unexpected LimeTorrents result: %+v", item)
	}
	if item := byProvider["TorrentGalaxy clone"]; item.Provider != "TorrentGalaxy clone" || item.Magnet == "" ||
		item.Size != 18874368 || item.Seeders == nil || *item.Seeders != 8 {
		t.Fatalf("unexpected TorrentGalaxy result: %+v", item)
	}
	if item := byProvider["TheRARBG"]; item.Provider != "TheRARBG" || item.Magnet == "" ||
		item.Size != 19922944 || item.Seeders == nil || *item.Seeders != 25 {
		t.Fatalf("unexpected TheRARBG result: %+v", item)
	}
	if item := byProvider["EZTV"]; item.Provider != "EZTV" || item.Magnet == "" ||
		item.Torrent == "" || item.Seeders == nil || *item.Seeders != 19 {
		t.Fatalf("unexpected EZTV result: %+v", item)
	}
	if item := byProvider["RuTor"]; item.Provider != "RuTor" || item.Magnet == "" ||
		item.Size != 22020096 || item.Seeders == nil || *item.Seeders != 18 {
		t.Fatalf("unexpected RuTor result: %+v", item)
	}
	if item := byProvider["Byrutor"]; item.Provider != "Byrutor" || item.Magnet == "" ||
		item.Size != 23068672 {
		t.Fatalf("unexpected Byrutor result: %+v", item)
	}
	if item := byProvider["FitGirl Repacks"]; item.Provider != "FitGirl Repacks" || item.Magnet == "" ||
		item.Size != 24117248 {
		t.Fatalf("unexpected FitGirl result: %+v", item)
	}
	if item := byProvider["Kiwix Library"]; item.Provider != "Kiwix Library" ||
		item.Torrent != "https://download.kiwix.org/zim/wikipedia/example.zim.torrent" || item.Size != 25165824 {
		t.Fatalf("unexpected Kiwix result: %+v", item)
	}
	if item := byProvider["LinuxTracker"]; item.Provider != "LinuxTracker" || item.Magnet == "" ||
		item.Size != 26214400 || item.Seeders == nil || *item.Seeders != 17 {
		t.Fatalf("unexpected LinuxTracker result: %+v", item)
	}
	if item := byProvider["DMHY"]; item.Provider != "DMHY" || item.Magnet == "" || item.Size != 26214400 {
		t.Fatalf("unexpected DMHY result: %+v", item)
	}
	if item := byProvider["Tokyo Toshokan"]; item.Provider != "Tokyo Toshokan" || item.Magnet == "" ||
		item.Size != 27262976 {
		t.Fatalf("unexpected Tokyo Toshokan result: %+v", item)
	}
	if item := byProvider["52BT"]; item.Provider != "52BT" || item.Magnet == "" || item.Size != 28311552 {
		t.Fatalf("unexpected 52BT result: %+v", item)
	}
}

func TestSearchRejectsExcessConcurrentRequests(t *testing.T) {
	s := testServer(t)
	for range maxConcurrentSearches {
		if !s.acquireSearchSlot() {
			t.Fatal("failed to reserve configured search capacity")
		}
	}
	t.Cleanup(func() {
		for range maxConcurrentSearches {
			s.releaseSearchSlot()
		}
	})
	w := request(s, "GET", "/api/search?q=example&page=1", "")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "1" {
		t.Fatalf("search saturation response: %d headers=%v body=%s", w.Code, w.Header(), w.Body)
	}
}

func TestBuiltInSearchFallsBackAndPagesNyaaOnce(t *testing.T) {
	s := testServer(t)
	var nyaaRequests atomic.Int32
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "archive.org":
			return searchHTTPResponse(`{"response":{"numFound":40,"docs":[{"identifier":"archive","title":"Archive result"}]}}`), nil
		case "nyaa.si":
			nyaaRequests.Add(1)
			failed := searchHTTPResponse("unavailable")
			failed.StatusCode = http.StatusBadGateway
			return failed, nil
		case "movies-api.accel.li":
			return searchHTTPResponse(`{"status":"error","status_message":"maintenance"}`), nil
		default:
			return nil, context.Canceled
		}
	})}
	w := request(s, "GET", "/api/search?q=example&page=2", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"provider":"Internet Archive"`) ||
		!strings.Contains(w.Body.String(), `"YTS search is unavailable"`) {
		t.Fatalf("search did not fall back: %d %s", w.Code, w.Body)
	}
	if nyaaRequests.Load() != 0 {
		t.Fatal("Nyaa RSS was requested for a page it cannot support")
	}
}

func TestKnabenCachesRepeatedQueries(t *testing.T) {
	s := testServer(t)
	var requests atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if requests.Add(1) == 1 {
			close(started)
		}
		<-release
		return searchHTTPResponse(`{"total":{"value":1},"hits":[{
			"title":"Cached","bytes":1,"hash":"4444444444444444444444444444444444444444",
			"magnetUrl":"magnet:?xt=urn:btih:4444444444444444444444444444444444444444",
			"seeders":1,"peers":0}]}`), nil
	})}
	errs := make(chan error, 5)
	for range 5 {
		go func() {
			results, _, err := s.searchKnaben(context.Background(), "cached", 1)
			if err == nil && len(results) != 1 {
				err = errors.New("unexpected Knaben result count")
			}
			errs <- err
		}()
	}
	<-started
	close(release)
	for range 5 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("repeated Knaben query made %d requests", requests.Load())
	}
}

func TestKnabenCoalescedRequestSurvivesFirstCallerCancellation(t *testing.T) {
	s := testServer(t)
	var requests atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	requestCanceled := make(chan struct{})
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if requests.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
		case <-r.Context().Done():
			close(requestCanceled)
			return nil, r.Context().Err()
		}
		return searchHTTPResponse(`{"total":{"value":1},"hits":[{
			"title":"Shared","hash":"6666666666666666666666666666666666666666",
			"magnetUrl":"magnet:?xt=urn:btih:6666666666666666666666666666666666666666"}]}`), nil
	})}
	firstCtx, cancelFirst := context.WithCancel(context.Background())
	firstDone := make(chan error, 1)
	go func() {
		_, _, err := s.searchKnaben(firstCtx, "shared", 1)
		firstDone <- err
	}()
	<-started
	secondDone := make(chan error, 1)
	go func() {
		results, _, err := s.searchKnaben(context.Background(), "shared", 1)
		if err == nil && len(results) != 1 {
			err = errors.New("unexpected shared Knaben result count")
		}
		secondDone <- err
	}()
	cancelFirst()
	if err := <-firstDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("first caller did not observe cancellation: %v", err)
	}
	select {
	case <-requestCanceled:
		t.Fatal("first caller canceled the shared Knaben request")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-secondDone; err != nil {
		t.Fatalf("second caller inherited cancellation: %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("coalesced callers made %d requests", requests.Load())
	}
}

func TestBuiltInSearchFailsOnlyWhenEveryProviderFails(t *testing.T) {
	s := testServer(t)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	})}
	w := request(s, "GET", "/api/search?q=example&page=1", "")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("all-provider failure returned %d: %s", w.Code, w.Body)
	}
	w = request(s, "GET", "/api/search?q=a&page=1", "")
	if w.Code != http.StatusBadRequest {
		t.Fatal("short search accepted")
	}
	w = request(s, "GET", "/api/search?q=example&page=6", "")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("skipped providers masked aggregate failure: %d %s", w.Code, w.Body)
	}
}

func TestNyaaFeedBoundsAndHashFallback(t *testing.T) {
	deep := strings.Repeat("<x>", maxSearchXMLDepth+1) + strings.Repeat("</x>", maxSearchXMLDepth+1)
	if _, err := parseNyaaFeed(strings.NewReader(deep), 20); err == nil {
		t.Fatal("deeply nested XML accepted")
	}
	feed := `<rss xmlns:nyaa="https://nyaa.si/xmlns/nyaa"><channel><item>
	<title>Hash only</title><guid>https://nyaa.si/view/1</guid>
	<nyaa:infoHash>ABCDEF0123456789ABCDEF0123456789ABCDEF01</nyaa:infoHash>
	<nyaa:size>624.0 MiB</nyaa:size>
	</item></channel></rss>`
	items, err := parseNyaaFeed(strings.NewReader(feed), 20)
	if err != nil || len(items) != 1 {
		t.Fatalf("Nyaa feed: %+v %v", items, err)
	}
	if magnet := magnetFromHash(items[0].infoHash, items[0].title); !strings.HasPrefix(magnet, "magnet:?xt=urn:btih:abcdef") {
		t.Fatalf("invalid hash fallback: %s", magnet)
	}
	if size := parseHumanSize(items[0].size); size != 654311424 {
		t.Fatalf("unexpected parsed size: %d", size)
	}
}

func TestSearchDeduplicatesMatchingInfoHashes(t *testing.T) {
	results := deduplicateSearchResults([]searchResult{
		{Name: "First", Magnet: "magnet:?xt=urn:btih:5ca3bc04a2fd482ed7ac7e33151b0f087dcaaa15"},
		{Name: "Second", Magnet: "magnet:?dn=other&xt=urn:btih:LSR3YBFC7VEC5V5MPYZRKGYPBB64VKQV"},
	})
	if len(results) != 1 {
		t.Fatalf("matching info hashes were not deduplicated: %+v", results)
	}
}

func TestSearchGraceDeadlineCancelsHangingProvidersAfterFastResults(t *testing.T) {
	previous := searchSlowProviderGrace
	searchSlowProviderGrace = 60 * time.Millisecond
	t.Cleanup(func() { searchSlowProviderGrace = previous })

	s := testServer(t)
	var canceled atomic.Bool
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "archive.org" {
			return searchHTTPResponse(`{"response":{"numFound":1,"docs":[{"identifier":"fast","title":"Fast result"}]}}`), nil
		}
		<-r.Context().Done()
		canceled.Store(true)
		return nil, r.Context().Err()
	})}
	start := time.Now()
	w := request(s, "GET", "/api/search?q=example&page=1&provider=archive&provider=nyaa", "")
	elapsed := time.Since(start)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"Fast result"`) ||
		!strings.Contains(w.Body.String(), `"Nyaa search is unavailable"`) {
		t.Fatalf("fast provider results or slow warning missing: %d %s", w.Code, w.Body)
	}
	if !canceled.Load() || elapsed > 2*time.Second {
		t.Fatalf("hanging provider was not canceled by grace deadline: canceled=%v elapsed=%s", canceled.Load(), elapsed)
	}
	if len(s.providerSlots) != 0 || len(s.searchSlots) != 0 {
		t.Fatalf("slots leaked after grace cancellation: provider=%d search=%d", len(s.providerSlots), len(s.searchSlots))
	}
}

func TestProviderResultValidation(t *testing.T) {
	if validMagnet("magnet:?dn=missing-hash") != "" ||
		validHTTPSource("https://user:secret@example.com/file.torrent") != "" ||
		validHTTPSource("file:///tmp/file.torrent") != "" ||
		validProviderURL("https://yourbittorrent.com.evil.example/file", "yourbittorrent.com") != "" ||
		validProviderURL("https://cdn.yourbittorrent.com/file", "yourbittorrent.com") == "" {
		t.Fatal("unsafe provider source accepted")
	}
	if !exactProviderURL("https://yourbittorrent.com/file", "yourbittorrent.com") ||
		exactProviderURL("http://yourbittorrent.com/file", "yourbittorrent.com") ||
		exactProviderURL("https://cdn.yourbittorrent.com/file", "yourbittorrent.com") ||
		exactProviderURL("https://yourbittorrent.com:443/file", "yourbittorrent.com") {
		t.Fatal("exact provider URL validation failed")
	}
	if validSlug("../show") != "" || validSlug("show?admin=true") != "" || validSlug("valid-show-2") != "valid-show-2" {
		t.Fatal("invalid SubsPlease slug validation")
	}
	if size := magnetSize("magnet:?xt=urn:btih:5555555555555555555555555555555555555555&xl=12345"); size != 12345 {
		t.Fatalf("unexpected magnet size: %d", size)
	}
}

func TestProviderSearchCachesRepeatedQueries(t *testing.T) {
	s := testServer(t)
	var requests atomic.Int32
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		return searchHTTPResponse(`{"status":"ok","count":1,"total_found":1,"results":[{
			"name":"Cached","magnet":"magnet:?xt=urn:btih:8888888888888888888888888888888888888888"}]}`), nil
	})}
	for range 2 {
		results, _, err := s.searchYourBittorrent(context.Background(), "cached", 1)
		if err != nil || len(results) != 1 {
			t.Fatalf("cached provider search: %+v %v", results, err)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("cached provider search made %d requests", requests.Load())
	}
}

func TestYourBittorrentStopsAtProviderPageLimit(t *testing.T) {
	s := testServer(t)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("page") != strconv.Itoa(yourBittorrentPageLimit) {
			t.Fatalf("unexpected provider page: %s", r.URL)
		}
		return searchHTTPResponse(`{"status":"ok","count":1,"total_found":1008,"results":[{
			"name":"Last page","magnet":"magnet:?xt=urn:btih:9999999999999999999999999999999999999999"}]}`), nil
	})}
	results, more, err := s.searchYourBittorrent(context.Background(), "ubuntu", yourBittorrentPageLimit)
	if err != nil || len(results) != 1 || more {
		t.Fatalf("provider page limit: %+v %v %v", results, more, err)
	}
}

func TestKnabenProviderSlotOutlivesCanceledWaiter(t *testing.T) {
	started := make(chan struct{})
	proceed := make(chan struct{})
	released := make(chan struct{})
	provider := &knabenProvider{
		limiter:  rate.NewLimiter(rate.Inf, 1),
		cache:    make(map[string]knabenCacheEntry),
		inflight: make(map[string]*knabenCall),
		acquire: func(context.Context) error {
			close(started)
			return nil
		},
		release: func() {
			close(released)
		},
	}
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		<-proceed
		return searchHTTPResponse(`{"total":{"value":0},"hits":[]}`), nil
	})}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, _, err := provider.search(ctx, client, "example", 1)
		result <- err
	}()
	<-started
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter returned %v", err)
	}
	select {
	case <-released:
		t.Fatal("provider slot was released while the Knaben request was still running")
	default:
	}
	close(proceed)
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("provider slot was not released after the Knaben request finished")
	}
}

func TestProviderSearchBoundsResultsAndInflightCalls(t *testing.T) {
	s := testServer(t)
	var response strings.Builder
	response.WriteString(`{"status":"ok","count":21,"total_found":21,"results":[`)
	for index := range 21 {
		if index != 0 {
			response.WriteByte(',')
		}
		fmt.Fprintf(&response, `{"name":"Result %d","magnet":"magnet:?xt=urn:btih:%040x"}`, index, index+1)
	}
	response.WriteString(`]}`)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return searchHTTPResponse(response.String()), nil
	})}
	results, _, err := s.searchYourBittorrent(context.Background(), "bounded", 1)
	if err != nil || len(results) != searchPageSize {
		t.Fatalf("provider result bound: %d %v", len(results), err)
	}

	cache := &providerSearchCache{
		entries:  make(map[string]providerSearchCacheEntry),
		inflight: make(map[string]*providerSearchCall),
		ttl:      time.Minute,
	}
	for index := range providerSearchInflightMax {
		cache.inflight[strconv.Itoa(index)] = &providerSearchCall{done: make(chan struct{})}
	}
	if _, _, err := cache.get(context.Background(), "overflow", func(context.Context) ([]searchResult, bool, error) {
		t.Fatal("busy cache started another provider request")
		return nil, false, nil
	}); err == nil {
		t.Fatal("provider in-flight limit was not enforced")
	}

	knaben := &knabenProvider{
		cache: make(map[string]knabenCacheEntry), inflight: make(map[string]*knabenCall),
	}
	for index := range knabenInflightMax {
		knaben.inflight[strconv.Itoa(index)] = &knabenCall{done: make(chan struct{})}
	}
	if _, _, err := knaben.search(context.Background(), s.remote, "overflow", 1); err == nil {
		t.Fatal("Knaben in-flight limit was not enforced")
	}
}

func TestHTMLProviderRejectsChallengePage(t *testing.T) {
	s := testServer(t)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		response := searchHTTPResponse(`<html><head><title>Just a moment...</title></head>
			<body>Enable JavaScript and cookies to continue</body></html>`)
		response.StatusCode = http.StatusForbidden
		response.Header.Set("CF-Mitigated", "challenge")
		return response, nil
	})}
	if _, _, err := s.search1337x(context.Background(), "example", 1); err == nil {
		t.Fatal("interactive challenge page was accepted")
	}
}

func TestSearchED2KAndKADMergeByMD4(t *testing.T) {
	s := testServer(t)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "ed2k-index.local":
			return searchHTTPResponse(`{"files":[{"ed2k":"ed2k://|file|Shared.Movie.2026.2160p.mkv|4294967296|31D6CFE0D16AE931B73C59D7E0C089C0|/","fileType":"Video","sources":12,"completeSources":5}]}`), nil
		case "kad-index.local":
			return searchHTTPResponse(`{"files":[
				{"ed2k":"ed2k://|file|Shared.Movie.2026.2160p.mkv|4294967296|31D6CFE0D16AE931B73C59D7E0C089C0|/","fileType":"Video","sources":28,"completeSources":19},
				{"ed2k":"ed2k://|file|KAD.Only.Movie.2026.1080p.mkv|2147483648|41D6CFE0D16AE931B73C59D7E0C089C1|/","fileType":"Video","sources":9,"completeSources":4}
			]}`), nil
		default:
			t.Errorf("unexpected host: %s", r.URL.Host)
			return searchHTTPResponse(""), nil
		}
	})}
	w := request(s, "GET", "/api/search?q=Movie&page=1&provider=ed2k&provider=kad", "")
	if w.Code != http.StatusOK {
		t.Fatalf("search failed: %d %s", w.Code, w.Body)
	}
	var resp searchResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 2 {
		t.Fatalf("expected 2 merged results (1 shared eD2K+KAD, 1 KAD-only), got %d: %+v", len(resp.Results), resp.Results)
	}
	var shared, kadOnly *searchResult
	for i := range resp.Results {
		if strings.Contains(resp.Results[i].Name, "Shared.Movie") {
			shared = &resp.Results[i]
		} else if strings.Contains(resp.Results[i].Name, "KAD.Only") {
			kadOnly = &resp.Results[i]
		}
	}
	if shared == nil || kadOnly == nil {
		t.Fatalf("missing expected results: %+v", resp.Results)
	}
	if len(shared.Protocols) != 2 || shared.Sources == nil || *shared.Sources != 28 || shared.CompleteSources == nil || *shared.CompleteSources != 19 {
		t.Fatalf("expected merged eD2K+KAD result with max sources=28 complete=19, got %+v", *shared)
	}
	if kadOnly.Protocol != "kad" || len(kadOnly.Protocols) != 1 || kadOnly.Protocols[0] != "kad" {
		t.Fatalf("expected KAD-only protocol metadata, got %+v", *kadOnly)
	}
}

func TestHTMLProviderKeepsCategoriesAndRejectsExternalRows(t *testing.T) {
	document, err := html.Parse(strings.NewReader(`<html><table>
		<tr><td><a href="https://ads.example/search">Advertisement</a></td></tr>
		<tr><td class="coll-1"><a href="/sub/48/">XXX</a><a href="/torrent/1/adult/">Adult</a></td></tr>
		<tr><td class="coll-1"><a href="/sub/1/">Movies</a><a href="/torrent/2/safe/">Safe</a></td>
		<td class="coll-2">3</td><td class="coll-3">1</td><td class="coll-4">2 MiB</td></tr>
	</table></html>`))
	if err != nil {
		t.Fatal(err)
	}
	results := parse1337xResults(document)
	if len(results) != 2 || results[0].result.Name != "Adult" || results[1].result.Name != "Safe" {
		t.Fatalf("categories were excluded or external rows retained: %+v", results)
	}

	document, err = html.Parse(strings.NewReader(`<html><table>
		<tr><td><a href="/safe-torrent-1.html">Safe</a></td><td>Today - in Movies</td><td>1 MiB</td></tr>
		<tr><td><a href="/other-torrent-2.html">Other</a></td><td>Today - in Other</td><td>1 MiB</td></tr>
		<tr><td><a href="/unknown-torrent-3.html">Unknown</a></td><td>Today</td><td>1 MiB</td></tr>
		<tr><td><a href="/deceptive-torrent-4.html">Title - in Movies</a></td><td>Today - in XXX</td><td>1 MiB</td></tr>
	</table></html>`))
	if err != nil {
		t.Fatal(err)
	}
	results = parseLimeTorrentsResults(document)
	if len(results) != 4 || results[0].result.Name != "Safe" || len(results[2].result.Categories) != 0 {
		t.Fatalf("LimeTorrents lost categories or invented unknown metadata: %+v", results)
	}
}

func TestTorrentDownloadsReadsOwnCategory(t *testing.T) {
	document, err := html.Parse(strings.NewReader(`<html>
		<h1 class="movies"><img src="/icons/menu_icon9.png"/><span>Other</span></h1>
		<div class="grey_bar3"><p><img src="/icons/menu_icon7.png"/>
			<a href="/torrent/1/safe">Safe</a></p></div>
		<div class="grey_bar3"><p><img src="/icons/menu_icon9.png"/>
			<a href="/torrent/2/other">Other</a></p></div>
		<div class="grey_bar3"><p><a href="https://ads.example/">Advertisement</a></p></div>
	</html>`))
	if err != nil {
		t.Fatal(err)
	}
	category, known := parseTorrentDownloadsCategory(document)
	if !known || category != 9 {
		t.Fatalf("related safe torrents overrode the detail category: %d %v", category, known)
	}
}

func TestHTMLProviderPaginationMapsWithoutGaps(t *testing.T) {
	for _, test := range []struct {
		page, upstreamSize, wantUpstream, wantStart int
	}{
		{page: 1, upstreamSize: 20, wantUpstream: 1, wantStart: 0},
		{page: 2, upstreamSize: 20, wantUpstream: 1, wantStart: 10},
		{page: 3, upstreamSize: 20, wantUpstream: 2, wantStart: 0},
		{page: 4, upstreamSize: 40, wantUpstream: 1, wantStart: 30},
		{page: 5, upstreamSize: 40, wantUpstream: 2, wantStart: 0},
		{page: 5, upstreamSize: 50, wantUpstream: 1, wantStart: 40},
		{page: 6, upstreamSize: 50, wantUpstream: 2, wantStart: 0},
	} {
		upstream, start := htmlProviderPage(test.page, test.upstreamSize)
		if upstream != test.wantUpstream || start != test.wantStart {
			t.Fatalf("page %d/%d mapped to %d/%d", test.page, test.upstreamSize, upstream, start)
		}
	}
}

func TestHTMLProviderPaginationUsesUnfilteredRows(t *testing.T) {
	var body strings.Builder
	body.WriteString(`<html><a href="/search/example/2/">Next</a><table>`)
	for index := range 20 {
		category := 1
		if index == 0 {
			category = 48
		}
		fmt.Fprintf(&body, `<tr><td><a href="/sub/%d/">Category</a><a href="/torrent/%d/item/">Item</a></td></tr>`,
			category, index)
	}
	body.WriteString(`</table></html>`)
	document, err := html.Parse(strings.NewReader(body.String()))
	if err != nil {
		t.Fatal(err)
	}
	candidates := parse1337xResults(document)
	found, hasNext := htmlPaginationHasNext(document, 1, func(href string) (int, bool) {
		return pathPageNumber(href, "/search/")
	})
	selected, more := selectHTMLCandidates(candidates, 10, found && hasNext)
	if !found || !hasNext || len(candidates) != 20 || len(selected) != 10 || !more {
		t.Fatalf("filtered pagination ended early: found=%v next=%v candidates=%d selected=%d more=%v",
			found, hasNext, len(candidates), len(selected), more)
	}
}

func TestHTMLProviderContinuesAfterFullyFilteredPage(t *testing.T) {
	s := testServer(t)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body strings.Builder
		body.WriteString(`<html><a href="/search/example/2/">Next</a><table>`)
		for index := range 20 {
			fmt.Fprintf(&body, `<tr><td><a href="/sub/48/">XXX</a>`+
				`<a href="/torrent/%d/adult/">Adult</a></td></tr>`, index)
		}
		body.WriteString(`</table></html>`)
		return searchHTTPResponse(body.String()), nil
	})}
	ctx := context.WithValue(context.Background(), searchCategoriesContextKey{}, []int{2000})
	results, more, err := s.search1337x(ctx, "example", 1)
	if err != nil || len(results) != 0 || !more {
		t.Fatalf("fully filtered page: results=%d more=%v err=%v", len(results), more, err)
	}
}

func TestAPIBayCachesFullResultSetForLocalPagination(t *testing.T) {
	s := testServer(t)
	var requests atomic.Int32
	var payload strings.Builder
	payload.WriteByte('[')
	for index := range 45 {
		if index > 0 {
			payload.WriteByte(',')
		}
		fmt.Fprintf(&payload, `{"id":"%d","name":"Item %02d","info_hash":"%040x","category":"300","size":"1","seeders":"1","leechers":"0","added":"1"}`,
			index+1, index, index+1)
	}
	payload.WriteByte(']')
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		return searchHTTPResponse(payload.String()), nil
	})}
	for page, expected := range map[int]int{1: 20, 2: 20, 3: 5} {
		results, more, err := s.searchAPIBay(context.Background(), "example", page)
		if err != nil || len(results) != expected || more != (page < 3) {
			t.Fatalf("APIBay page %d: results=%d more=%v err=%v", page, len(results), more, err)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("APIBay fetched its one-page API %d times", requests.Load())
	}
}

func TestTorrentDownloadsCachesAndPaginatesClassifiedFeed(t *testing.T) {
	s := testServer(t)
	var requests atomic.Int32
	var feed strings.Builder
	feed.WriteString(`<rss><channel>`)
	for index := range 47 {
		fmt.Fprintf(&feed, `<item><title>Item %02d</title><link>/torrent/%d/item</link><size>1</size>`+
			`<seeders>1</seeders><leechers>0</leechers><info_hash>%040x</info_hash></item>`,
			index, index, index+1)
	}
	feed.WriteString(`</channel></rss>`)
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		if r.URL.Path == "/rss.xml" {
			return searchHTTPResponse(feed.String()), nil
		}
		index, err := strconv.Atoi(strings.Split(r.URL.Path, "/")[2])
		if err != nil || !strings.HasPrefix(r.URL.Path, "/torrent/") {
			t.Errorf("unexpected TorrentDownloads request: %s", r.URL)
		}
		category := 7
		if index%10 == 0 {
			category = 9
		}
		return searchHTTPResponse(fmt.Sprintf(`<h1 class="movies"><img src="/icons/menu_icon%d.png"/></h1>`, category)), nil
	})}
	for applicationPage := 1; applicationPage <= 5; applicationPage++ {
		expected := 10
		if applicationPage == 5 {
			expected = 7
		}
		results, more, err := s.searchTorrentDownloads(context.Background(), "example", applicationPage)
		if err != nil || len(results) != expected || more != (applicationPage < 5) {
			t.Fatalf("TorrentDownloads page %d: results=%d more=%v err=%v",
				applicationPage, len(results), more, err)
		}
		for _, result := range results {
			index, _ := strconv.Atoi(strings.TrimPrefix(result.Name, "Item "))
			if index%10 == 0 && !matchesSearchCategories(result.Categories, []int{8000}) {
				t.Fatalf("TorrentDownloads lost Other category metadata: %+v", result)
			}
		}
	}
	for applicationPage := 1; applicationPage <= 5; applicationPage++ {
		if _, _, err := s.searchTorrentDownloads(context.Background(), "example", applicationPage); err != nil {
			t.Fatal(err)
		}
	}
	if requests.Load() != 48 {
		t.Fatalf("TorrentDownloads did not cache the feed and classified pages: %d requests", requests.Load())
	}
}

func TestBitSearchQuotaHeadersStopRequestsUntilReset(t *testing.T) {
	s := testServer(t)
	var requests atomic.Int32
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		return searchHTTPResponse(`{"success":true,"results":[],"pagination":{"page":1,"hasNext":false}}`), nil
	})}
	headers := make(http.Header)
	headers.Set("X-RateLimit-Limit", "200")
	headers.Set("X-RateLimit-Remaining", strconv.Itoa(bitSearchQuotaReserve))
	headers.Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
	s.updateBitSearchQuota(headers, http.StatusOK)
	if _, _, err := s.searchBitSearch(context.Background(), "blocked", 1); err == nil {
		t.Fatal("BitSearch request was allowed after reaching the quota reserve")
	}
	if requests.Load() != 0 || s.bitSearchLimit != 200 {
		t.Fatalf("BitSearch quota was not enforced: requests=%d limit=%d", requests.Load(), s.bitSearchLimit)
	}
	s.bitSearchMu.Lock()
	s.bitSearchReset = time.Now().Add(-time.Second)
	s.bitSearchMu.Unlock()
	s.bitSearchLimiter = rate.NewLimiter(rate.Inf, 1)
	results, more, err := s.searchBitSearch(context.Background(), "blocked", 1)
	if err != nil || len(results) != 0 || more || requests.Load() != 1 {
		t.Fatalf("BitSearch quota did not reopen after reset: results=%d more=%v requests=%d err=%v",
			len(results), more, requests.Load(), err)
	}
}

func TestBitSearchQuotaRemainingIsMonotonicWithinResetWindow(t *testing.T) {
	s := testServer(t)
	reset := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	headers := make(http.Header)
	headers.Set("X-RateLimit-Limit", "200")
	headers.Set("X-RateLimit-Reset", reset)
	headers.Set("X-RateLimit-Remaining", "8")
	s.updateBitSearchQuota(headers, http.StatusOK)
	if !s.reserveBitSearchQuota() {
		t.Fatal("initial BitSearch reservation failed")
	}
	headers.Set("X-RateLimit-Remaining", "6")
	s.updateBitSearchQuota(headers, http.StatusOK)
	headers.Set("X-RateLimit-Remaining", "7")
	s.updateBitSearchQuota(headers, http.StatusOK)
	if s.bitSearchRemaining != 6 {
		t.Fatalf("stale BitSearch response raised remaining quota to %d", s.bitSearchRemaining)
	}
}

func TestHTMLMagnetSurvivesLaterLinks(t *testing.T) {
	document, err := html.Parse(strings.NewReader(`<html>
		<a href="magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567">Magnet</a>
		<a href="/advertisement">Advertisement</a></html>`))
	if err != nil {
		t.Fatal(err)
	}
	if magnet := firstHTMLMagnet(document); magnet == "" {
		t.Fatal("valid magnet was cleared by a later link")
	}
}

func TestTorrentDownloadsEscapesBareAmpersands(t *testing.T) {
	data := escapeBareXMLAmpersands([]byte(`<rss><channel><item><title>A & B &amp; C</title></item></channel></rss>`))
	items, err := parseCatalogXML(bytes.NewReader(data))
	if err != nil || len(items) != 1 || items[0].title != "A & B & C" {
		t.Fatalf("escaped feed: %+v %v", items, err)
	}
}

func TestSubsPleaseTerminalResponses(t *testing.T) {
	s := testServer(t)
	for _, body := range []string{`[]`, `{"error":"limit_reached"}`} {
		s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return searchHTTPResponse(body), nil
		})}
		results, more, err := s.searchSubsPlease(context.Background(), "missing", 1)
		if err != nil || len(results) != 0 || more {
			t.Fatalf("terminal SubsPlease response %s: %+v %v %v", body, results, more, err)
		}
	}
}

func TestSubsPleaseUsesZeroBasedProviderPages(t *testing.T) {
	s := testServer(t)
	var providerPage string
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		providerPage = r.URL.Query().Get("p")
		return searchHTTPResponse(`[]`), nil
	})}
	for applicationPage, expectedProviderPage := range map[int]string{1: "0", 2: "1"} {
		if _, _, err := s.searchSubsPlease(context.Background(), "example", applicationPage); err != nil {
			t.Fatal(err)
		}
		if providerPage != expectedProviderPage {
			t.Fatalf("application page %d requested provider page %q", applicationPage, providerPage)
		}
	}
}

func TestCatalogSearchCachesAndPaginates(t *testing.T) {
	s := testServer(t)
	var requests atomic.Int32
	var feed strings.Builder
	feed.WriteString("<rss><channel>")
	for index := range 21 {
		fmt.Fprintf(&feed, `<item><title>Linux example %02d</title>
			<link>https://fosstorrents.com/direct-files/example-%02d.torrent</link></item>`, index, index)
	}
	feed.WriteString("</channel></rss>")
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		return searchHTTPResponse(feed.String()), nil
	})}
	first, more, err := s.searchFOSSTorrents(context.Background(), "linux example", 1)
	if err != nil || len(first) != searchPageSize || !more {
		t.Fatalf("first catalog page: %d %v %v", len(first), more, err)
	}
	second, more, err := s.searchFOSSTorrents(context.Background(), "linux example", 2)
	if err != nil || len(second) != 1 || more {
		t.Fatalf("second catalog page: %d %v %v", len(second), more, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("cached catalog made %d requests", requests.Load())
	}
}

func TestCatalogParserKeepsFirstItemLink(t *testing.T) {
	items, err := parseCatalogXML(strings.NewReader(`<rss><channel><item>
		<link>https://mikanani.me/Home/Episode/1</link>
		<torrent xmlns="https://mikanani.me/0.1/"><link>https://mikanani.me/Home/Episode/2</link></torrent>
	</item></channel></rss>`))
	if err != nil || len(items) != 1 || items[0].link != "https://mikanani.me/Home/Episode/1" {
		t.Fatalf("catalog item link: %+v %v", items, err)
	}
}

func TestCatalogLoadSurvivesCallerCancellation(t *testing.T) {
	s := testServer(t)
	var requests atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	s.remote = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		close(started)
		select {
		case <-release:
			return searchHTTPResponse(`<rss><channel><item><title>Linux example</title>
				<link>https://fosstorrents.com/direct-files/example.torrent</link></item></channel></rss>`), nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})}
	firstCtx, cancelFirst := context.WithCancel(context.Background())
	firstDone := make(chan error, 1)
	go func() {
		_, _, err := s.searchFOSSTorrents(firstCtx, "linux", 1)
		firstDone <- err
	}()
	<-started
	secondDone := make(chan error, 1)
	go func() {
		results, _, err := s.searchFOSSTorrents(context.Background(), "linux", 1)
		if err == nil && len(results) != 1 {
			err = errors.New("unexpected shared catalog result count")
		}
		secondDone <- err
	}()
	cancelFirst()
	if err := <-firstDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("first catalog caller did not observe cancellation: %v", err)
	}
	close(release)
	if err := <-secondDone; err != nil {
		t.Fatalf("second catalog caller inherited cancellation: %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("shared catalog load made %d requests", requests.Load())
	}
}

func TestExpiredCatalogReturnsStaleDuringRefresh(t *testing.T) {
	release := make(chan struct{})
	provider := &catalogProvider{
		entries: []catalogEntry{{result: searchResult{Name: "Stale"}, text: "stale"}},
		expires: time.Now().Add(-time.Minute),
		loaded:  true,
		ttl:     time.Hour,
		load: func(context.Context) ([]catalogEntry, error) {
			<-release
			return nil, errors.New("offline")
		},
	}
	entries, err := provider.get(context.Background())
	if err != nil || len(entries) != 1 || entries[0].result.Name != "Stale" {
		t.Fatalf("expired catalog did not return stale data: %+v %v", entries, err)
	}
	close(release)
	deadline := time.Now().Add(time.Second)
	for {
		provider.mu.Lock()
		loading, expires := provider.loading, provider.expires
		provider.mu.Unlock()
		if loading == nil {
			if !expires.After(time.Now()) {
				t.Fatal("failed catalog refresh did not set retry backoff")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("catalog refresh did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestEmptyCatalogIsCached(t *testing.T) {
	var loads atomic.Int32
	provider := &catalogProvider{
		ttl: time.Hour,
		load: func(context.Context) ([]catalogEntry, error) {
			loads.Add(1)
			return []catalogEntry{}, nil
		},
	}
	for range 2 {
		entries, err := provider.get(context.Background())
		if err != nil || len(entries) != 0 {
			t.Fatalf("empty catalog load: %+v %v", entries, err)
		}
	}
	if loads.Load() != 1 {
		t.Fatalf("empty catalog loaded %d times", loads.Load())
	}
}

func searchHTTPResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}
