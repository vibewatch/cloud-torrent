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
	case "save":
		s.serveOnlineSubtitleSave(w, r)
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
	var shooterHash string
	var movieByteSize int64
	var resolvedFileName string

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
		s.opMu.Unlock()

		if validDownloadPath(resolvedPath) {
			resolvedFileName = path.Base(resolvedPath)
			if root, err := openDownloadRoot(directory, resolvedPath); err == nil {
				if file, openErr := root.Open(resolvedPath); openErr == nil {
					if stat, statErr := file.Stat(); statErr == nil && stat.Mode().IsRegular() {
						movieByteSize = stat.Size()
						movieHash, _ = computeOpenSubtitlesHash(file, movieByteSize)
						shooterHash, _ = computeShooterHash(file, movieByteSize)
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
	}

	if movieHash == "" && imdbID == "" && len([]rune(strings.TrimSpace(queryText))) < 2 {
		http.Error(w, "Provide path, itemId, imdbId, or a search query", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	results, err := s.searchOnlineSubtitlesWithShooter(ctx, movieHash, shooterHash, resolvedFileName, movieByteSize, imdbID, season, episode, queryText)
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

func (s *Server) downloadAndUnpackOnlineSubtitle(ctx context.Context, entry cachedSubtitleDownload) ([]byte, string, error) {
	var raw []byte
	var err error
	fallbackFmt := entry.format
	if fileIDStr, isV1 := strings.CutPrefix(entry.downloadURL, "osv1:"); isV1 {
		raw, err = s.downloadOpenSubtitlesV1(ctx, fileIDStr)
	} else if subIDStr, isASSRT := strings.CutPrefix(entry.downloadURL, "assrt:"); isASSRT {
		var detectedExt string
		raw, detectedExt, err = s.downloadASSRTSubtitle(ctx, subIDStr)
		if detectedExt != "" {
			fallbackFmt = detectedExt
		}
	} else {
		raw, err = s.fetchOpenSubtitlesRaw(ctx, entry.downloadURL, maxSubtitleBytes, entry.allowedHost)
	}
	if err != nil {
		return nil, "", err
	}
	return unpackOnlineSubtitleArchive(raw, fallbackFmt)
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

	unpacked, format, err := s.downloadAndUnpackOnlineSubtitle(ctx, entry)
	if err != nil {
		if strings.Contains(err.Error(), "archive") || strings.Contains(err.Error(), "gzip") || strings.Contains(err.Error(), "5 MB") {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		} else {
			http.Error(w, "Unable to download online subtitle", http.StatusBadGateway)
		}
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

func sanitizeSavedSubtitleLang(raw string) string {
	clean := strings.TrimSpace(raw)
	switch strings.ToLower(clean) {
	case "zh-cn", "zh_cn", "zh-hans", "chs", "sc", "chi", "zho":
		return "zh-CN"
	case "zh-tw", "zh_tw", "zh-hk", "zh-hant", "cht", "tc":
		return "zh-TW"
	case "zh", "zhe":
		return "zh"
	case "en", "eng", "en-us", "en-gb":
		return "en"
	}
	var b strings.Builder
	for _, r := range clean {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
		if b.Len() >= 12 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "sub"
	}
	return out
}

func inferSavedSubtitleExt(formatHint, decodedText string) string {
	trimmed := strings.TrimSpace(decodedText)
	if strings.HasPrefix(trimmed, "WEBVTT") {
		return "vtt"
	}
	if looksLikeASSSubtitle(trimmed) {
		if strings.EqualFold(formatHint, "ssa") {
			return "ssa"
		}
		return "ass"
	}
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(formatHint), ".")) {
	case "srt", "ass", "ssa", "vtt":
		return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(formatHint), "."))
	default:
		return "srt"
	}
}

func (s *Server) serveOnlineSubtitleSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	var req struct {
		ID       string `json:"id"`
		ItemID   string `json:"itemId"`
		Path     string `json:"path"`
		LangCode string `json:"langCode"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		http.Error(w, "Missing subtitle id", http.StatusBadRequest)
		return
	}
	entry, ok := s.lookupSubtitleDownloadToken(id)
	if !ok {
		http.Error(w, "Subtitle token expired; search subtitles again", http.StatusNotFound)
		return
	}

	var directory, relVideoPath string
	itemID := strings.TrimSpace(req.ItemID)
	mediaPath := strings.TrimSpace(req.Path)
	s.opMu.Lock()
	if itemID != "" && s.mediaLibrary != nil {
		if item, found := s.mediaLibrary.playbackItem(itemID); found {
			directory = item.DownloadDirectory
			relVideoPath = item.Path
		}
	}
	if relVideoPath == "" && mediaPath != "" {
		directory = s.engine.Config().DownloadDirectory
		relVideoPath = mediaPath
	}
	s.opMu.Unlock()

	if directory == "" || !validDownloadPath(relVideoPath) {
		http.Error(w, "Valid media target is required to save subtitles", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	unpacked, format, err := s.downloadAndUnpackOnlineSubtitle(ctx, entry)
	if err != nil {
		http.Error(w, "Unable to download online subtitle", http.StatusBadGateway)
		return
	}
	if _, err := convertSubtitleToWebVTT(unpacked, format); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	decoded := strings.TrimPrefix(decodeSubtitleBytes(unpacked), "\uFEFF")
	decoded = strings.ReplaceAll(decoded, "\r\n", "\n")
	saveExt := inferSavedSubtitleExt(format, decoded)
	langTag := sanitizeSavedSubtitleLang(req.LangCode)

	root, err := os.OpenRoot(directory)
	if err != nil {
		http.Error(w, "Unable to access media directory", http.StatusInternalServerError)
		return
	}
	defer root.Close()
	videoInfo, err := root.Lstat(relVideoPath)
	if err != nil || videoInfo.IsDir() || videoInfo.Mode()&os.ModeSymlink != 0 {
		http.Error(w, "Target media file not found", http.StatusNotFound)
		return
	}
	if parent := path.Dir(relVideoPath); parent != "." {
		checked, err := openDownloadRoot(directory, parent)
		if err != nil {
			http.Error(w, "Target directory unavailable", http.StatusForbidden)
			return
		}
		checked.Close()
	}

	stem := strings.TrimSuffix(relVideoPath, path.Ext(relVideoPath))
	var sidecarRel string
	for attempt := 1; attempt <= 50; attempt++ {
		candidate := stem + "." + langTag + "." + saveExt
		if attempt > 1 {
			candidate = stem + "." + langTag + "." + strconv.Itoa(attempt) + "." + saveExt
		}
		if !validDownloadPath(candidate) {
			http.Error(w, "Invalid subtitle path", http.StatusBadRequest)
			return
		}
		if _, statErr := root.Lstat(candidate); errors.Is(statErr, os.ErrNotExist) {
			sidecarRel = candidate
			break
		}
	}
	if sidecarRel == "" {
		http.Error(w, "Too many saved subtitle files for this video", http.StatusConflict)
		return
	}

	tmpRel := sidecarRel + ".ct-sub-" + strconv.FormatInt(time.Now().UnixNano(), 36) + ".tmp"
	out, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		http.Error(w, "Unable to write subtitle file", http.StatusInternalServerError)
		return
	}
	if _, err := io.WriteString(out, decoded); err != nil {
		out.Close()
		_ = root.Remove(tmpRel)
		http.Error(w, "Unable to write subtitle file", http.StatusInternalServerError)
		return
	}
	if err := out.Close(); err != nil {
		_ = root.Remove(tmpRel)
		http.Error(w, "Unable to finalize subtitle file", http.StatusInternalServerError)
		return
	}
	if err := root.Rename(tmpRel, sidecarRel); err != nil {
		_ = root.Remove(tmpRel)
		http.Error(w, "Unable to save subtitle file", http.StatusInternalServerError)
		return
	}

	writeJSON(w, struct {
		SavedPath string `json:"savedPath"`
		FileName  string `json:"fileName"`
		Format    string `json:"format"`
		LangCode  string `json:"langCode"`
	}{
		SavedPath: sidecarRel,
		FileName:  path.Base(sidecarRel),
		Format:    saveExt,
		LangCode:  langTag,
	})
}

func scoreSubtitleCandidateName(name, ext string) int {
	lower := strings.ToLower(strings.ReplaceAll(name, "\\", "/"))
	base := path.Base(lower)
	score := 0

	// Strongly prefer Simplified Chinese / Bilingual tracks in multi-subtitle archives.
	bilingualHints := []string{"简英", "简中英", "双语", "中英", "chs&eng", "eng&chs", "chs.eng", "eng.chs", "chs_eng", "sc&en", "sc_en", "gb_eng", "gb&eng", "bilingual"}
	for _, h := range bilingualHints {
		if strings.Contains(base, h) {
			score += 100
			break
		}
	}
	if score == 0 {
		chsHints := []string{"简体", "简中", ".chs", "_chs", "-chs", "chs.", ".sc.", "_sc.", "-sc.", "zh-cn", "zh_cn", "zh-hans", "hans", ".gb.", "_gb.", "gbk"}
		for _, h := range chsHints {
			if strings.Contains(base, h) {
				score += 75
				break
			}
		}
	}
	if score == 0 {
		cnGeneric := []string{"中文", "中字", ".zh.", "_zh.", ".chi.", ".cn."}
		for _, h := range cnGeneric {
			if strings.Contains(base, h) {
				score += 55
				break
			}
		}
	}
	if score == 0 {
		chtHints := []string{"繁体", "繁體", "繁英", "繁中", ".cht", "_cht", "-cht", "cht.", ".tc.", "_tc.", "zh-tw", "zh-hk", "zh-hant", "hant", "big5"}
		for _, h := range chtHints {
			if strings.Contains(base, h) {
				score += 45
				break
			}
		}
	}

	switch strings.ToLower(ext) {
	case "ass":
		score += 8
	case "srt":
		score += 6
	case "vtt":
		score += 4
	case "ssa":
		score += 3
	}

	penalties := []string{"forced", "commentary", "trailer", "sample", "readme"}
	for _, p := range penalties {
		if strings.Contains(base, p) {
			score -= 40
		}
	}
	return score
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
		type zipCandidate struct {
			file  *zip.File
			ext   string
			score int
			index int
		}
		var candidates []zipCandidate
		for idx, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			cleanName := strings.ReplaceAll(f.Name, "\\", "/")
			baseName := path.Base(cleanName)
			if strings.HasPrefix(cleanName, "__MACOSX/") || strings.Contains(cleanName, "/__MACOSX/") || strings.HasPrefix(baseName, "._") {
				continue
			}
			ext := supportedSidecarExt(cleanName)
			if ext == "" || ext == "sup" || f.UncompressedSize64 > maxSubtitleBytes {
				continue
			}
			candidates = append(candidates, zipCandidate{
				file:  f,
				ext:   ext,
				score: scoreSubtitleCandidateName(cleanName, ext),
				index: idx,
			})
		}
		slices.SortStableFunc(candidates, func(a, b zipCandidate) int {
			if a.score != b.score {
				return cmp.Compare(b.score, a.score)
			}
			return cmp.Compare(a.index, b.index)
		})
		for _, c := range candidates {
			rc, err := c.file.Open()
			if err != nil {
				continue
			}
			out, readErr := io.ReadAll(io.LimitReader(rc, maxSubtitleBytes+1))
			rc.Close()
			if readErr == nil && len(out) <= maxSubtitleBytes && len(out) > 0 {
				return out, c.ext, nil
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
	return s.searchOnlineSubtitlesWithShooter(ctx, movieHash, "", "", movieByteSize, imdbID, season, episode, queryText)
}

func (s *Server) searchOnlineSubtitlesWithShooter(
	ctx context.Context,
	movieHash string,
	shooterHash string,
	fileName string,
	movieByteSize int64,
	imdbID string,
	season int,
	episode int,
	queryText string,
) ([]onlineSubtitleResult, error) {
	var extraMu sync.Mutex
	var cnHits []onlineSubtitleResult
	var cnWG sync.WaitGroup
	if shooterHash != "" {
		cnWG.Go(func() {
			if items, err := s.searchShooterSubtitles(ctx, shooterHash, fileName); err == nil && len(items) > 0 {
				extraMu.Lock()
				cnHits = append(cnHits, items...)
				extraMu.Unlock()
			}
		})
	}
	if s.assrtAPIToken() != "" && len([]rune(strings.TrimSpace(queryText))) >= 2 {
		cnWG.Go(func() {
			if items, err := s.searchASSRTSubtitles(ctx, queryText); err == nil && len(items) > 0 {
				extraMu.Lock()
				cnHits = append(cnHits, items...)
				extraMu.Unlock()
			}
		})
	}

	mergeWithCN := func(base []onlineSubtitleResult) []onlineSubtitleResult {
		cnWG.Wait()
		if len(cnHits) == 0 {
			return base
		}
		seen := make(map[string]struct{}, len(base)+len(cnHits))
		merged := make([]onlineSubtitleResult, 0, len(base)+len(cnHits))
		// Place hash-matched Chinese subtitles first, then ASSRT, then OpenSubtitles.
		for _, h := range cnHits {
			if h.HashMatched {
				if _, ok := seen[h.ID]; !ok {
					seen[h.ID] = struct{}{}
					merged = append(merged, h)
				}
			}
		}
		for _, h := range base {
			if h.HashMatched && strings.HasPrefix(strings.ToLower(h.LangCode), "zh") {
				if _, ok := seen[h.ID]; !ok {
					seen[h.ID] = struct{}{}
					merged = append(merged, h)
				}
			}
		}
		for _, h := range cnHits {
			if _, ok := seen[h.ID]; !ok {
				seen[h.ID] = struct{}{}
				merged = append(merged, h)
			}
		}
		for _, h := range base {
			if _, ok := seen[h.ID]; !ok {
				seen[h.ID] = struct{}{}
				merged = append(merged, h)
			}
		}
		if len(merged) > 28 {
			merged = merged[:28]
		}
		return merged
	}

	if apiKey := s.openSubtitlesAPIKey(); apiKey != "" {
		if v1Results, err := s.searchOpenSubtitlesV1(ctx, apiKey, movieHash, imdbID, season, episode, queryText); err == nil && len(v1Results) > 0 {
			return mergeWithCN(v1Results), nil
		}
	}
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
					displayName := boundedSearchValue(cmp.Or(
						strings.TrimSpace(item.SubFileName),
						strings.TrimSpace(item.MovieReleaseName),
						strings.TrimSpace(item.MovieName),
					), 160)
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
		merged := mergeWithCN(nil)
		if len(merged) > 0 {
			return merged, nil
		}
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
	return mergeWithCN(results), nil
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
	host := strings.ToLower(strings.TrimSpace(allowedHost))
	bypassCooldown, _ := ctx.Value(bypassProviderCooldownKey{}).(bool)
	if !bypassCooldown && s.providerHostCoolingDown(host) {
		return nil, errProviderCooldown
	}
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
	req.Header.Set("X-User-Agent", s.effectiveOpenSubtitlesUA())

	started := time.Now()
	resp, err := providerHTTPClient(s.httpClient(), allowedHost).Do(req)
	rtt := time.Since(started)
	if err != nil {
		if !errors.Is(err, errInvalidProviderRedirect) && shouldRecordProviderTransportFailure(ctx, rtt) {
			s.recordProviderHostFailure(host)
		}
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("online subtitle response exceeded size limit")
	}
	if resp.StatusCode != http.StatusOK {
		if isProviderHostFailureStatus(resp, data) {
			s.recordProviderHostFailure(host)
		}
		return nil, errors.New("online subtitle upstream rejected request")
	}
	s.recordProviderHostSuccess(host, rtt)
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

type scoredOpenSubtitlesV1 struct {
	fileID int64
	res    onlineSubtitleResult
	prio   int
}

func (s *Server) fetchOpenSubtitlesV1Query(
	ctx context.Context,
	apiKey string,
	params url.Values,
	viaHash bool,
) ([]scoredOpenSubtitlesV1, error) {
	bypassCooldown, _ := ctx.Value(bypassProviderCooldownKey{}).(bool)
	if !bypassCooldown && s.providerHostCoolingDown("api.opensubtitles.com") {
		return nil, errProviderCooldown
	}
	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.opensubtitles.com/api/v1/subtitles?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Api-Key", apiKey)
	req.Header.Set("User-Agent", s.effectiveOpenSubtitlesUA())
	req.Header.Set("Accept", "application/json")

	started := time.Now()
	resp, err := providerHTTPClient(s.httpClient(), "api.opensubtitles.com").Do(req)
	rtt := time.Since(started)
	if err != nil {
		if !errors.Is(err, errInvalidProviderRedirect) && shouldRecordProviderTransportFailure(ctx, rtt) {
			s.recordProviderHostFailure("api.opensubtitles.com")
		}
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSearchResponseBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		if isProviderHostFailureStatus(resp, body) {
			s.recordProviderHostFailure("api.opensubtitles.com")
		}
		return nil, errors.New("OpenSubtitles REST v1 returned non-200")
	}
	s.recordProviderHostSuccess("api.opensubtitles.com", rtt)

	var parsed struct {
		Data []struct {
			Attributes struct {
				Language       string  `json:"language"`
				DownloadCount  int     `json:"download_count"`
				Ratings        float64 `json:"ratings"`
				MoviehashMatch bool    `json:"moviehash_match"`
				Release        string  `json:"release"`
				Files          []struct {
					FileID   int64  `json:"file_id"`
					FileName string `json:"file_name"`
				} `json:"files"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return nil, errors.New("invalid OpenSubtitles REST v1 payload")
	}

	var list []scoredOpenSubtitlesV1
	for _, item := range parsed.Data {
		attr := item.Attributes
		if len(attr.Files) == 0 || attr.Files[0].FileID <= 0 {
			continue
		}
		fileID := attr.Files[0].FileID
		fileName := strings.TrimSpace(attr.Files[0].FileName)
		format := strings.TrimPrefix(strings.ToLower(path.Ext(fileName)), ".")
		if format != "srt" && format != "ass" && format != "ssa" && format != "vtt" {
			format = "srt"
		}
		langLower := strings.ToLower(strings.TrimSpace(attr.Language))
		langCode, langLabel, prio := "en", "English", 10
		switch {
		case strings.Contains(langLower, "zh-ze") || strings.Contains(langLower, "bilingual"):
			langCode, langLabel, prio = "zh", "简英双语", 0
		case strings.Contains(langLower, "zh-cn") || langLower == "zh":
			langCode, langLabel, prio = "zh-CN", "简体中文", 1
		case strings.Contains(langLower, "zh-tw") || strings.Contains(langLower, "zh-hk"):
			langCode, langLabel, prio = "zh-TW", "繁體中文", 2
		case strings.HasPrefix(langLower, "en"):
			langCode, langLabel, prio = "en", "English", 10
		default:
			langCode, langLabel, prio = langLower, strings.ToUpper(langLower), 20
		}
		hashMatched := viaHash || attr.MoviehashMatch
		if hashMatched {
			prio -= 5
		}
		display := boundedSearchValue(cmp.Or(fileName, strings.TrimSpace(attr.Release), "Subtitle"), 160)
		token := s.registerSubtitleDownloadToken("osv1:"+strconv.FormatInt(fileID, 10), format, "api.opensubtitles.com")
		list = append(list, scoredOpenSubtitlesV1{
			fileID: fileID,
			res: onlineSubtitleResult{
				ID:          token,
				Name:        display,
				Language:    langLabel,
				LangCode:    langCode,
				Format:      format,
				Downloads:   max(attr.DownloadCount, 0),
				Rating:      attr.Ratings,
				HashMatched: hashMatched,
				Provider:    "OpenSubtitles v1",
			},
			prio: prio,
		})
	}
	return list, nil
}

func (s *Server) searchOpenSubtitlesV1(
	ctx context.Context,
	apiKey string,
	movieHash string,
	imdbID string,
	season int,
	episode int,
	queryText string,
) ([]onlineSubtitleResult, error) {
	baseParams := func() url.Values {
		params := url.Values{}
		params.Set("languages", "zh-cn,zh-tw,zh-ze,en")
		params.Set("order_by", "download_count")
		params.Set("order_direction", "desc")
		if season > 0 {
			params.Set("season_number", strconv.Itoa(season))
		}
		if episode > 0 {
			params.Set("episode_number", strconv.Itoa(episode))
		}
		return params
	}

	var imdbNumeric string
	if imdbDigits := strings.TrimPrefix(strings.ToLower(imdbID), "tt"); imdbDigits != "" {
		if num, err := strconv.ParseInt(imdbDigits, 10, 64); err == nil && num > 0 {
			imdbNumeric = strconv.FormatInt(num, 10)
		}
	}
	trimmedQuery := strings.TrimSpace(queryText)

	var list []scoredOpenSubtitlesV1
	seenFileIDs := make(map[int64]struct{})
	hasChinese := false
	var lastErr error

	appendUnique := func(items []scoredOpenSubtitlesV1) {
		for _, item := range items {
			if _, exists := seenFileIDs[item.fileID]; exists {
				continue
			}
			seenFileIDs[item.fileID] = struct{}{}
			if strings.HasPrefix(strings.ToLower(item.res.LangCode), "zh") {
				hasChinese = true
			}
			list = append(list, item)
		}
	}

	// Query moviehash separately so local re-encodes with a different hash do not
	// intersect with imdb_id and return zero results.
	if movieHash != "" {
		params := url.Values{}
		params.Set("languages", "zh-cn,zh-tw,zh-ze,en")
		params.Set("order_by", "download_count")
		params.Set("order_direction", "desc")
		params.Set("moviehash", movieHash)
		if items, err := s.fetchOpenSubtitlesV1Query(ctx, apiKey, params, true); err != nil {
			lastErr = err
		} else {
			appendUnique(items)
		}
	}

	if !hasChinese && imdbNumeric != "" {
		params := baseParams()
		params.Set("imdb_id", imdbNumeric)
		if items, err := s.fetchOpenSubtitlesV1Query(ctx, apiKey, params, false); err != nil {
			lastErr = err
		} else {
			appendUnique(items)
		}
	}

	if len(list) == 0 && trimmedQuery != "" {
		params := baseParams()
		params.Set("query", trimmedQuery)
		if items, err := s.fetchOpenSubtitlesV1Query(ctx, apiKey, params, false); err != nil {
			lastErr = err
		} else {
			appendUnique(items)
		}
	}

	if len(list) == 0 && lastErr != nil {
		return nil, lastErr
	}

	slices.SortStableFunc(list, func(a, b scoredOpenSubtitlesV1) int {
		if a.prio != b.prio {
			return cmp.Compare(a.prio, b.prio)
		}
		return cmp.Compare(b.res.Downloads, a.res.Downloads)
	})
	if len(list) > 24 {
		list = list[:24]
	}
	out := make([]onlineSubtitleResult, len(list))
	for i, s := range list {
		out[i] = s.res
	}
	return out, nil
}

func allowedOpenSubtitlesDownloadURL(raw string) (*url.URL, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" {
		return nil, false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "opensubtitles.com" || strings.HasSuffix(host, ".opensubtitles.com") ||
		host == "opensubtitles.org" || strings.HasSuffix(host, ".opensubtitles.org") {
		return parsed, true
	}
	return nil, false
}

func (s *Server) downloadOpenSubtitlesV1(ctx context.Context, fileIDStr string) ([]byte, error) {
	apiKey := s.openSubtitlesAPIKey()
	if apiKey == "" {
		return nil, errors.New("OpenSubtitles API key not configured")
	}
	fileID, err := strconv.ParseInt(strings.TrimSpace(fileIDStr), 10, 64)
	if err != nil || fileID <= 0 {
		return nil, errors.New("invalid file_id")
	}
	bypassCooldown, _ := ctx.Value(bypassProviderCooldownKey{}).(bool)
	if !bypassCooldown && s.providerHostCoolingDown("api.opensubtitles.com") {
		return nil, errProviderCooldown
	}
	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	payload, _ := json.Marshal(struct {
		FileID int64 `json:"file_id"`
	}{FileID: fileID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.opensubtitles.com/api/v1/download", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Api-Key", apiKey)
	req.Header.Set("User-Agent", s.effectiveOpenSubtitlesUA())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	started := time.Now()
	resp, err := providerHTTPClient(s.httpClient(), "api.opensubtitles.com").Do(req)
	rtt := time.Since(started)
	if err != nil {
		if !errors.Is(err, errInvalidProviderRedirect) && shouldRecordProviderTransportFailure(ctx, rtt) {
			s.recordProviderHostFailure("api.opensubtitles.com")
		}
		return nil, err
	}
	defer resp.Body.Close()
	linkBody, err := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		if isProviderHostFailureStatus(resp, linkBody) {
			s.recordProviderHostFailure("api.opensubtitles.com")
		}
		return nil, errors.New("OpenSubtitles v1 download link request failed")
	}
	s.recordProviderHostSuccess("api.opensubtitles.com", rtt)
	var dlResp struct {
		Link string `json:"link"`
	}
	if json.Unmarshal(linkBody, &dlResp) != nil || dlResp.Link == "" {
		return nil, errors.New("invalid OpenSubtitles v1 download response")
	}
	parsedLink, ok := allowedOpenSubtitlesDownloadURL(dlResp.Link)
	if !ok {
		return nil, errors.New("disallowed OpenSubtitles download host")
	}
	dlHost := strings.ToLower(parsedLink.Hostname())
	if !bypassCooldown && s.providerHostCoolingDown(dlHost) {
		return nil, errProviderCooldown
	}

	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, dlResp.Link, nil)
	if err != nil {
		return nil, err
	}
	dlReq.Header.Set("User-Agent", s.effectiveOpenSubtitlesUA())
	dlStarted := time.Now()
	dlFileResp, err := providerHTTPClient(s.httpClient(), parsedLink.Hostname()).Do(dlReq)
	dlRTT := time.Since(dlStarted)
	if err != nil {
		if !errors.Is(err, errInvalidProviderRedirect) && shouldRecordProviderTransportFailure(ctx, dlRTT) {
			s.recordProviderHostFailure(dlHost)
		}
		return nil, err
	}
	defer dlFileResp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(dlFileResp.Body, maxSubtitleBytes+1))
	if err != nil || int64(len(data)) > maxSubtitleBytes {
		return nil, errors.New("subtitle file exceeded size limit")
	}
	if dlFileResp.StatusCode != http.StatusOK {
		if isProviderHostFailureStatus(dlFileResp, data) {
			s.recordProviderHostFailure(dlHost)
		}
		return nil, errors.New("OpenSubtitles subtitle file download failed")
	}
	s.recordProviderHostSuccess(dlHost, dlRTT)
	return data, nil
}
