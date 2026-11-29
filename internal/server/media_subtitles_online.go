package server

import (
	"archive/zip"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	openSubtitlesRESTBase  = "https://rest.opensubtitles.org/search"
	defaultOpenSubtitlesUA = "TemporaryUserAgent"
	subtitleTokenCacheMax  = 512
	subtitleTokenCacheTTL  = 30 * time.Minute
)

type onlineSubtitleResult struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Language    string  `json:"language"`
	LangCode    string  `json:"langCode"`
	Format      string  `json:"format"`
	Downloads   int     `json:"downloads,omitempty"`
	Rating      float64 `json:"rating,omitempty"`
	HashMatched bool    `json:"hashMatched,omitempty"`
	Provider    string  `json:"provider"`
}

type cachedSubtitleDownload struct {
	downloadURL string
	format      string
	allowedHost string
	expires     time.Time
}

func (s *Server) serveSubtitlesAPI(w http.ResponseWriter, r *http.Request, action string) {
	switch action {
	case "search":
		s.serveOnlineSubtitleSearch(w, r)
	case "download":
		s.serveOnlineSubtitleDownload(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) serveOnlineSubtitleSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}

	mediaPath := strings.TrimSpace(r.URL.Query().Get("path"))
	itemID := strings.TrimSpace(r.URL.Query().Get("itemId"))
	queryText := strings.TrimSpace(r.URL.Query().Get("query"))
	imdbID := canonicalCatalogIMDb(r.URL.Query().Get("imdbId"))
	season, _ := strconv.Atoi(r.URL.Query().Get("season"))
	episode, _ := strconv.Atoi(r.URL.Query().Get("episode"))

	var movieHash string
	var movieByteSize int64

	if itemID != "" || mediaPath != "" {
		s.opMu.Lock()
		directory := s.engine.Config().DownloadDirectory
		resolvedPath := mediaPath
		if itemID != "" && s.mediaLibrary != nil {
			if item, ok := s.mediaLibrary.playbackItem(itemID); ok {
				resolvedPath = item.Path
				directory = item.DownloadDirectory
				if imdbID == "" {
					imdb, _, _ := strings.Cut(item.Catalog.ID, ":")
					imdbID = canonicalCatalogIMDb(imdb)
				}
				if season == 0 && item.Catalog.Season > 0 {
					season = item.Catalog.Season
				}
				if episode == 0 && item.Catalog.Episode > 0 {
					episode = item.Catalog.Episode
				}
				if queryText == "" && item.Catalog.Name != "" {
					if item.Catalog.Kind == "series" && (season > 0 || episode > 0) {
						queryText = strings.TrimSpace(item.Catalog.Name + " S" + fmtEpisodeNumber(season) + "E" + fmtEpisodeNumber(episode))
					} else if item.Catalog.Year > 0 {
						queryText = strings.TrimSpace(item.Catalog.Name + " " + strconv.Itoa(item.Catalog.Year))
					} else {
						queryText = item.Catalog.Name
					}
				}
			}
		}
		if validDownloadPath(resolvedPath) {
			if root, err := openDownloadRoot(directory, resolvedPath); err == nil {
				if file, openErr := root.Open(resolvedPath); openErr == nil {
					if stat, statErr := file.Stat(); statErr == nil && stat.Mode().IsRegular() {
						movieByteSize = stat.Size()
						movieHash, _ = computeOpenSubtitlesHash(file, movieByteSize)
					}
					file.Close()
				}
				root.Close()
			}
			if queryText == "" {
				stem := strings.TrimSuffix(path.Base(resolvedPath), path.Ext(resolvedPath))
				if showTitle, sNum, eNum, ok := parseTorrentEpisodeTitle(stem); ok {
					if season == 0 {
						season = sNum
					}
					if episode == 0 {
						episode = eNum
					}
					queryText = strings.TrimSpace(showTitle + " S" + fmtEpisodeNumber(season) + "E" + fmtEpisodeNumber(episode))
				} else if title, yr := parseTorrentMovieTitle(stem); title != "" {
					if yr > 0 {
						queryText = title + " " + strconv.Itoa(yr)
					} else {
						queryText = title
					}
				} else {
					queryText = strings.NewReplacer(".", " ", "_", " ").Replace(stem)
				}
			}
		}
		s.opMu.Unlock()
	}

	if movieHash == "" && imdbID == "" && len([]rune(strings.TrimSpace(queryText))) < 2 {
		http.Error(w, "Provide path, itemId, imdbId, or a search query", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	results, err := s.searchOnlineSubtitles(ctx, movieHash, movieByteSize, imdbID, season, episode, queryText)
	if err != nil && len(results) == 0 {
		http.Error(w, "Online subtitle search is temporarily unavailable", http.StatusBadGateway)
		return
	}
	if results == nil {
		results = []onlineSubtitleResult{}
	}
	writeJSON(w, struct {
		Results []onlineSubtitleResult `json:"results"`
		Query   string                 `json:"query"`
	}{
		Results: results,
		Query:   queryText,
	})
}

func (s *Server) serveOnlineSubtitleDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		http.Error(w, "Missing subtitle id", http.StatusBadRequest)
		return
	}
	entry, ok := s.lookupSubtitleDownloadToken(id)
	if !ok {
		http.Error(w, "Subtitle token expired; search subtitles again", http.StatusNotFound)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	raw, err := s.fetchOpenSubtitlesRaw(ctx, entry.downloadURL, maxSubtitleBytes, entry.allowedHost)
	if err != nil {
		http.Error(w, "Unable to download online subtitle", http.StatusBadGateway)
		return
	}
	unpacked, format, err := unpackOnlineSubtitleArchive(raw, entry.format)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	vtt, err := convertSubtitleToWebVTT(unpacked, format)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=600")
	w.Write(vtt)
}

func unpackOnlineSubtitleArchive(data []byte, fallbackFormat string) ([]byte, string, error) {
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, "", errors.New("corrupt gzip subtitle payload")
		}
		defer gz.Close()
		out, err := io.ReadAll(io.LimitReader(gz, maxSubtitleBytes+1))
		if err != nil || len(out) > maxSubtitleBytes {
			return nil, "", errors.New("decompressed subtitle exceeds 5 MB")
		}
		return out, fallbackFormat, nil
	}
	if len(data) >= 4 && bytes.Equal(data[:4], []byte("PK\x03\x04")) {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, "", errors.New("corrupt zip subtitle archive")
		}
		for _, f := range zr.File {
			ext := supportedSidecarExt(f.Name)
			if ext == "" || f.UncompressedSize64 > maxSubtitleBytes {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				continue
			}
			out, readErr := io.ReadAll(io.LimitReader(rc, maxSubtitleBytes+1))
			rc.Close()
			if readErr == nil && len(out) <= maxSubtitleBytes && len(out) > 0 {
				return out, ext, nil
			}
		}
		return nil, "", errors.New("zip archive contained no supported subtitle file")
	}
	return data, fallbackFormat, nil
}

type openSubtitleItem struct {
	IDSubtitleFile   string `json:"IDSubtitleFile"`
	SubFileName      string `json:"SubFileName"`
	MovieReleaseName string `json:"MovieReleaseName"`
	MovieName        string `json:"MovieName"`
	SubLanguageID    string `json:"SubLanguageID"`
	LanguageName     string `json:"LanguageName"`
	SubFormat        string `json:"SubFormat"`
	SubDownloadsCnt  string `json:"SubDownloadsCnt"`
	SubRating        string `json:"SubRating"`
	MatchedBy        string `json:"MatchedBy"`
	SubDownloadLink  string `json:"SubDownloadLink"`
}

func (s *Server) searchOnlineSubtitles(
	ctx context.Context,
	movieHash string,
	movieByteSize int64,
	imdbID string,
	season int,
	episode int,
	queryText string,
) ([]onlineSubtitleResult, error) {
	langs := []string{"chi", "zht", "eng"}
	var endpoints []string
	imdbDigits := strings.TrimLeft(strings.TrimPrefix(imdbID, "tt"), "0")

	for _, lang := range langs {
		if movieHash != "" && movieByteSize > 0 {
			endpoints = append(endpoints, openSubtitlesRESTBase+
				"/moviebytesize-"+strconv.FormatInt(movieByteSize, 10)+
				"/moviehash-"+movieHash+
				"/sublanguageid-"+lang)
		}
		if imdbDigits != "" {
			if season > 0 && episode > 0 {
				endpoints = append(endpoints, openSubtitlesRESTBase+
					"/episode-"+strconv.Itoa(episode)+
					"/imdbid-"+imdbDigits+
					"/season-"+strconv.Itoa(season)+
					"/sublanguageid-"+lang)
			} else {
				endpoints = append(endpoints, openSubtitlesRESTBase+
					"/imdbid-"+imdbDigits+
					"/sublanguageid-"+lang)
			}
		} else if q := strings.ToLower(strings.TrimSpace(queryText)); len([]rune(q)) >= 2 {
			endpoints = append(endpoints, openSubtitlesRESTBase+
				"/query-"+url.PathEscape(q)+
				"/sublanguageid-"+lang)
		}
	}

	type rawHit struct {
		result      onlineSubtitleResult
		downloadURL string
		allowedHost string
		prio        int
	}

	var mu sync.Mutex
	var hits []rawHit
	var errs []error
	var wg sync.WaitGroup

	for _, endpoint := range endpoints {
		wg.Go(func() {
			items, err := s.fetchOpenSubtitlesList(ctx, endpoint)
			if err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
				return
			}
			var batch []rawHit
			for _, item := range items {
				format := strings.ToLower(strings.TrimSpace(item.SubFormat))
				if format != "srt" && format != "ass" && format != "ssa" && format != "vtt" {
					continue
				}
				dlURL := validProviderURL(item.SubDownloadLink, "dl.opensubtitles.org")
				if dlURL == "" && item.IDSubtitleFile != "" {
					if _, numErr := strconv.ParseUint(item.IDSubtitleFile, 10, 64); numErr == nil {
						dlURL = "https://dl.opensubtitles.org/en/download/file/" + item.IDSubtitleFile + ".gz"
					}
				}
				if dlURL == "" {
					continue
				}
				langCode, langLabel, prio := mapOpenSubtitlesLanguage(item.SubLanguageID, item.SubFileName)
				downloads, _ := strconv.Atoi(item.SubDownloadsCnt)
				rating, _ := strconv.ParseFloat(item.SubRating, 64)
				hashMatched := strings.EqualFold(item.MatchedBy, "moviehash")
				if hashMatched {
					prio -= 5
				}
				displayName := strings.TrimSpace(item.SubFileName)
				if displayName == "" {
					displayName = strings.TrimSpace(item.MovieReleaseName)
				}
				if displayName == "" {
					displayName = strings.TrimSpace(item.MovieName)
				}
				token := s.registerSubtitleDownloadToken(dlURL, format, "dl.opensubtitles.org")
				batch = append(batch, rawHit{
					result: onlineSubtitleResult{
						ID:          token,
						Name:        boundedSearchValue(displayName, 160),
						Language:    langLabel,
						LangCode:    langCode,
						Format:      format,
						Downloads:   max(downloads, 0),
						Rating:      rating,
						HashMatched: hashMatched,
						Provider:    "OpenSubtitles",
					},
					downloadURL: dlURL,
					allowedHost: "dl.opensubtitles.org",
					prio:        prio,
				})
			}
			if len(batch) > 0 {
				mu.Lock()
				hits = append(hits, batch...)
				mu.Unlock()
			}
		})
	}

	// If hash/IMDb yielded nothing and a text query is available, run text fallback.
	wg.Wait()
	if len(hits) == 0 && (movieHash != "" || imdbDigits != "") && len([]rune(strings.TrimSpace(queryText))) >= 2 {
		q := strings.ToLower(strings.TrimSpace(queryText))
		for _, lang := range langs {
			wg.Go(func() {
				endpoint := openSubtitlesRESTBase + "/query-" + url.PathEscape(q) + "/sublanguageid-" + lang
				items, err := s.fetchOpenSubtitlesList(ctx, endpoint)
				if err != nil {
					return
				}
				var batch []rawHit
				for _, item := range items {
					format := strings.ToLower(strings.TrimSpace(item.SubFormat))
					if format != "srt" && format != "ass" && format != "ssa" && format != "vtt" {
						continue
					}
					dlURL := validProviderURL(item.SubDownloadLink, "dl.opensubtitles.org")
					if dlURL == "" {
						continue
					}
					langCode, langLabel, prio := mapOpenSubtitlesLanguage(item.SubLanguageID, item.SubFileName)
					downloads, _ := strconv.Atoi(item.SubDownloadsCnt)
					rating, _ := strconv.ParseFloat(item.SubRating, 64)
					displayName := boundedSearchValue(cmp.Or(strings.TrimSpace(item.SubFileName), strings.TrimSpace(item.MovieReleaseName)), 160)
					token := s.registerSubtitleDownloadToken(dlURL, format, "dl.opensubtitles.org")
					batch = append(batch, rawHit{
						result: onlineSubtitleResult{
							ID:        token,
							Name:      displayName,
							Language:  langLabel,
							LangCode:  langCode,
							Format:    format,
							Downloads: max(downloads, 0),
							Rating:    rating,
							Provider:  "OpenSubtitles",
						},
						downloadURL: dlURL,
						allowedHost: "dl.opensubtitles.org",
						prio:        prio,
					})
				}
				if len(batch) > 0 {
					mu.Lock()
					hits = append(hits, batch...)
					mu.Unlock()
				}
			})
		}
		wg.Wait()
	}

	if len(hits) == 0 && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	// Deduplicate by token (canonical download URL + format)
	seen := make(map[string]int, len(hits))
	dedup := make([]rawHit, 0, len(hits))
	for _, h := range hits {
		if idx, exists := seen[h.result.ID]; exists {
			if h.result.HashMatched && !dedup[idx].result.HashMatched {
				dedup[idx] = h
			}
			continue
		}
		seen[h.result.ID] = len(dedup)
		dedup = append(dedup, h)
	}

	slices.SortStableFunc(dedup, func(a, b rawHit) int {
		if a.prio != b.prio {
			return cmp.Compare(a.prio, b.prio)
		}
		if a.result.Downloads != b.result.Downloads {
			return cmp.Compare(b.result.Downloads, a.result.Downloads)
		}
		return cmp.Compare(b.result.Rating, a.result.Rating)
	})

	if len(dedup) > 24 {
		dedup = dedup[:24]
	}
	results := make([]onlineSubtitleResult, len(dedup))
	for i, h := range dedup {
		results[i] = h.result
	}
	return results, nil
}

func mapOpenSubtitlesLanguage(subLangID, fileName string) (code, label string, prio int) {
	lowerID := strings.ToLower(strings.TrimSpace(subLangID))
	lowerName := strings.ToLower(fileName)
	switch lowerID {
	case "chi", "zho":
		if strings.Contains(lowerName, "cht") || strings.Contains(lowerName, "繁") || strings.Contains(lowerName, "big5") {
			return "zh-TW", "繁體中文", 2
		}
		return "zh-CN", "简体中文", 1
	case "zht":
		return "zh-TW", "繁體中文", 2
	case "zhe":
		return "zh", "简英双语", 0
	case "eng":
		return "en", "English", 10
	default:
		return lowerID, cmp.Or(strings.ToUpper(lowerID), "Subtitle"), 20
	}
}

func openSubtitlesUserAgent() string {
	if ua := strings.TrimSpace(os.Getenv("OPENSUBTITLES_USER_AGENT")); ua != "" {
		return ua
	}
	return defaultOpenSubtitlesUA
}

func (s *Server) fetchOpenSubtitlesList(ctx context.Context, endpoint string) ([]openSubtitleItem, error) {
	data, err := s.fetchOpenSubtitlesRaw(ctx, endpoint, maxSearchResponseBytes, "rest.opensubtitles.org")
	if err != nil {
		return nil, err
	}
	var items []openSubtitleItem
	if json.Unmarshal(data, &items) != nil {
		return nil, errors.New("invalid OpenSubtitles response")
	}
	return items, nil
}

func (s *Server) fetchOpenSubtitlesRaw(ctx context.Context, address string, limit int64, allowedHost string) ([]byte, error) {
	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", providerUserAgent)
	req.Header.Set("X-User-Agent", openSubtitlesUserAgent())

	resp, err := providerHTTPClient(s.remote, allowedHost).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("online subtitle upstream rejected request")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("online subtitle response exceeded size limit")
	}
	return data, nil
}

func (s *Server) registerSubtitleDownloadToken(downloadURL, format, allowedHost string) string {
	sum := sha256.Sum256([]byte(downloadURL + "\x00" + format))
	token := hex.EncodeToString(sum[:12])

	now := time.Now()
	s.subtitleCacheMu.Lock()
	defer s.subtitleCacheMu.Unlock()
	if s.subtitleSearchCache == nil {
		s.subtitleSearchCache = make(map[string]cachedSubtitleDownload)
	}
	if len(s.subtitleSearchCache) >= subtitleTokenCacheMax {
		for k, v := range s.subtitleSearchCache {
			if now.After(v.expires) {
				delete(s.subtitleSearchCache, k)
			}
		}
		if len(s.subtitleSearchCache) >= subtitleTokenCacheMax {
			clear(s.subtitleSearchCache)
		}
	}
	s.subtitleSearchCache[token] = cachedSubtitleDownload{
		downloadURL: downloadURL,
		format:      format,
		allowedHost: allowedHost,
		expires:     now.Add(subtitleTokenCacheTTL),
	}
	return token
}

func (s *Server) lookupSubtitleDownloadToken(token string) (cachedSubtitleDownload, bool) {
	s.subtitleCacheMu.Lock()
	defer s.subtitleCacheMu.Unlock()
	entry, ok := s.subtitleSearchCache[token]
	if !ok || time.Now().After(entry.expires) {
		if ok {
			delete(s.subtitleSearchCache, token)
		}
		return cachedSubtitleDownload{}, false
	}
	return entry, true
}
