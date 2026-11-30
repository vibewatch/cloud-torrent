package server

import (
	"math"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
)

var (
	releaseRes2160Pattern = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:2160p|4k|uhd)(?:$|[\s._\-\[\]()])`)
	releaseRes1080Pattern = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:1080p|1080i|fhd)(?:$|[\s._\-\[\]()])`)
	releaseRes720Pattern  = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])720p(?:$|[\s._\-\[\]()])`)
	releaseRes480Pattern  = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:480p|576p|sd)(?:$|[\s._\-\[\]()])`)

	releaseCamPattern = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:hdcam|camrip|cam-rip|cam|hdts|telesync|telecine|hdtc|pdvd|workprint|dvdscr|dvd-scr|screener)(?:$|[\s._\-\[\]()])`)
	releaseKorHC      = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:korsub|kor\.sub)(?:$|[\s._\-\[\]()])`)

	releaseRemuxPattern  = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:bdremux|uhd[\s._\-]?remux|remux)(?:$|[\s._\-\[\]()])`)
	releaseBluRayPattern = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:blu[\s._\-]?ray|bdmv|uhd[\s._\-]?bluray)(?:$|[\s._\-\[\]()])`)
	releaseBDRipPattern  = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:bdrip|brrip)(?:$|[\s._\-\[\]()])`)
	releaseWebDLPattern  = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:web[\s._\-]?dl)(?:$|[\s._\-\[\]()])`)
	releaseWebRipPattern = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:web[\s._\-]?rip|web)(?:$|[\s._\-\[\]()])`)
	releaseHDTVPattern   = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:hdtv|pdtv)(?:$|[\s._\-\[\]()])`)
	releaseDVDRipPattern = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:dvdrip|dvd[\s._\-]?r)(?:$|[\s._\-\[\]()])`)

	releaseAV1Pattern  = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])av1(?:$|[\s._\-\[\]()])`)
	releaseHEVCPattern = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:hevc|[xh][\s._\-]?265|10bit[\s._\-]?hevc)(?:$|[\s._\-\[\]()])`)
	releaseH264Pattern = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:avc|[xh][\s._\-]?264)(?:$|[\s._\-\[\]()])`)
	releaseXvidPattern = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:xvid|divx)(?:$|[\s._\-\[\]()])`)

	releaseDVPattern      = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:dovi|dolby[\s._\-]?vision|dv)(?:$|[\s._\-\[\]()])`)
	releaseHDR10PlusRegex = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:hdr10\+|hdr10plus)(?:$|[\s._\-\[\]()])`)
	releaseHDRPattern     = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:hdr10|hdr|hlg)(?:$|[\s._\-\[\]()])`)

	releaseAtmosPattern  = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])atmos(?:$|[\s._\-\[\]()])`)
	releaseTrueHDPattern = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])truehd(?:$|[\s._\-\[\]()])`)
	releaseDTSHDPattern  = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])dts[\s._\-]?(?:hd|x)(?:$|[\s._\-\[\]()])`)
	releaseDTSPattern    = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])dts(?:$|[\s._\-\[\]()])`)
	releaseDDPPattern    = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:ddp|eac3|dd\+)(?:[\s._\-]?(?:5[\s._]?1|7[\s._]?1))?(?:$|[\s._\-\[\]()])`)
	releaseAC3Pattern    = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:ac3|dd5[\s._]?1)(?:$|[\s._\-\[\]()])`)
	releaseFLACPattern   = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])flac(?:$|[\s._\-\[\]()])`)
	releaseAACPattern    = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])aac(?:[\s._\-]?2[\s._]?0|5[\s._]?1)?(?:$|[\s._\-\[\]()])`)

	releaseChineseDualSubPattern = regexp.MustCompile(`(?i)(?:简繁|简日|繁日|中英双语|中英字幕|chs[\s._\-+&/]+cht|cht[\s._\-+&/]+chs)`)
	releaseChineseSubPattern     = regexp.MustCompile(`(?i)(?:中文字幕|中字|简中|繁中|简体|繁体|国粤|(?:^|[\s._\-\[\]()])(?:chs|cht|chi|zho|zh-cn|zh-tw|zh-hans|zh-hant)(?:$|[\s._\-\[\]()]))`)
	releaseMultiSubPattern       = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\]()])(?:multi[\s._\-]?subs?|multisub|subbed)(?:$|[\s._\-\[\]()])`)
)

func enrichMovieTorrent(item movieTorrent, extraHints ...string) movieTorrent {
	combined := strings.TrimSpace(strings.Join(append([]string{
		item.Name, item.Quality, item.Type, item.Codec, item.HDR, item.Audio, item.Subtitles,
	}, extraHints...), " "))

	if normalized := normalizeQualityLabel(item.Quality); normalized != "" {
		item.Quality = normalized
	} else {
		item.Quality = detectReleaseResolution(combined)
	}

	isCam := item.Cam || releaseCamPattern.MatchString(combined) || releaseKorHC.MatchString(combined)
	item.Cam = isCam

	if isCam {
		item.Type = "CAM"
	} else if normalized := normalizeReleaseType(item.Type); normalized != "" {
		item.Type = normalized
	} else {
		item.Type = detectReleaseType(combined)
	}

	if normalized := normalizeCodecLabel(item.Codec); normalized != "" {
		item.Codec = normalized
	} else {
		item.Codec = detectReleaseCodec(combined)
	}

	if item.HDR == "" {
		item.HDR = detectReleaseHDR(combined)
	}
	if item.Audio == "" {
		item.Audio = detectReleaseAudio(combined)
	}
	if item.Subtitles == "" {
		item.Subtitles = detectReleaseSubtitles(combined)
	}

	if item.Name == "" || item.Name == "Torrent" || item.Name == "Episode torrent" ||
		strings.EqualFold(item.Name, item.Quality) {
		item.Name = movieTorrentName(item.Quality, item.Type, item.HDR, item.Codec, item.Audio, item.Subtitles)
	}
	return item
}

func normalizeQualityLabel(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "2160p", "4k", "uhd":
		return "2160p"
	case "1080p", "1080i", "fhd":
		return "1080p"
	case "720p":
		return "720p"
	case "480p", "576p", "sd":
		return "480p"
	default:
		return ""
	}
}

func detectReleaseResolution(text string) string {
	switch {
	case releaseRes2160Pattern.MatchString(text):
		return "2160p"
	case releaseRes1080Pattern.MatchString(text):
		return "1080p"
	case releaseRes720Pattern.MatchString(text):
		return "720p"
	case releaseRes480Pattern.MatchString(text):
		return "480p"
	default:
		return ""
	}
}

func normalizeReleaseType(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "remux":
		return "REMUX"
	case "bluray", "blu-ray":
		return "BluRay"
	case "web-dl", "webdl":
		return "WEB-DL"
	case "web", "webrip", "web-rip":
		return "WEBRip"
	case "bdrip", "brrip":
		return "BDRip"
	case "hdtv", "pdtv":
		return "HDTV"
	case "dvdrip":
		return "DVDRip"
	case "cam", "hdcam", "ts", "hdts", "telesync":
		return "CAM"
	default:
		return ""
	}
}

func detectReleaseType(text string) string {
	switch {
	case releaseCamPattern.MatchString(text) || releaseKorHC.MatchString(text):
		return "CAM"
	case releaseRemuxPattern.MatchString(text):
		return "REMUX"
	case releaseBluRayPattern.MatchString(text):
		return "BluRay"
	case releaseWebDLPattern.MatchString(text):
		return "WEB-DL"
	case releaseBDRipPattern.MatchString(text):
		return "BDRip"
	case releaseWebRipPattern.MatchString(text):
		return "WEBRip"
	case releaseHDTVPattern.MatchString(text):
		return "HDTV"
	case releaseDVDRipPattern.MatchString(text):
		return "DVDRip"
	default:
		return ""
	}
}

func normalizeCodecLabel(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "av1":
		return "AV1"
	case "x265", "h265", "h.265", "hevc":
		return "HEVC"
	case "x264", "h264", "h.264", "avc":
		return "H.264"
	case "xvid", "divx":
		return "XviD"
	default:
		return ""
	}
}

func detectReleaseCodec(text string) string {
	switch {
	case releaseAV1Pattern.MatchString(text):
		return "AV1"
	case releaseHEVCPattern.MatchString(text):
		return "HEVC"
	case releaseH264Pattern.MatchString(text):
		return "H.264"
	case releaseXvidPattern.MatchString(text):
		return "XviD"
	default:
		return ""
	}
}

func detectReleaseHDR(text string) string {
	hasDV := releaseDVPattern.MatchString(text)
	hasHDR10Plus := releaseHDR10PlusRegex.MatchString(text)
	hasHDR := releaseHDRPattern.MatchString(text)
	switch {
	case hasDV && (hasHDR10Plus || hasHDR):
		return "DV · HDR"
	case hasDV:
		return "DV"
	case hasHDR10Plus:
		return "HDR10+"
	case hasHDR:
		return "HDR"
	default:
		return ""
	}
}

func detectReleaseAudio(text string) string {
	switch {
	case releaseAtmosPattern.MatchString(text):
		return "Atmos"
	case releaseTrueHDPattern.MatchString(text):
		return "TrueHD"
	case releaseDTSHDPattern.MatchString(text):
		return "DTS-HD"
	case releaseDTSPattern.MatchString(text):
		return "DTS"
	case releaseDDPPattern.MatchString(text):
		return "DDP"
	case releaseFLACPattern.MatchString(text):
		return "FLAC"
	case releaseAC3Pattern.MatchString(text):
		return "AC3"
	case releaseAACPattern.MatchString(text):
		return "AAC"
	default:
		return ""
	}
}

func detectReleaseSubtitles(text string) string {
	switch {
	case releaseChineseDualSubPattern.MatchString(text):
		return "简繁中字"
	case releaseChineseSubPattern.MatchString(text):
		return "中字"
	case releaseMultiSubPattern.MatchString(text):
		return "Multi-Sub"
	default:
		return ""
	}
}

func movieTorrentDedupKey(item movieTorrent) string {
	if hashes := magnetHashes(item.Magnet); len(hashes) > 0 {
		return "hash:" + hashes[0]
	}
	if item.Magnet != "" {
		return "magnet:" + item.Magnet
	}
	if strings.TrimSpace(item.ED2K) != "" {
		if link, err := parseED2KFileLink(item.ED2K); err == nil {
			return "ed2k:" + link.TransferID()
		}
		return "ed2k:" + strings.TrimSpace(item.ED2K)
	}
	if item.Torrent != "" {
		return "torrent:" + item.Torrent
	}
	return ""
}

func mergeMovieTorrentPair(primary, secondary movieTorrent) movieTorrent {
	primary = enrichMovieTorrent(primary)
	secondary = enrichMovieTorrent(secondary)
	if primary.Magnet != "" && secondary.Magnet != "" {
		primary.Magnet = mergeMagnetTrackers(primary.Magnet, secondary.Magnet)
	} else if primary.Magnet == "" {
		primary.Magnet = secondary.Magnet
	}
	if primary.ED2K != "" && secondary.ED2K != "" {
		if pLink, pErr := parseED2KFileLink(primary.ED2K); pErr == nil {
			if sLink, sErr := parseED2KFileLink(secondary.ED2K); sErr == nil && pLink.Hash == sLink.Hash {
				for _, src := range sLink.Sources {
					if !slices.Contains(pLink.Sources, src) {
						pLink.Sources = append(pLink.Sources, src)
					}
				}
				primary.ED2K = pLink.String()
			}
		}
	} else if primary.ED2K == "" {
		primary.ED2K = secondary.ED2K
	}
	if primary.Torrent == "" {
		primary.Torrent = secondary.Torrent
	}
	if secondary.Seeders > primary.Seeders {
		primary.Seeders = secondary.Seeders
	}
	if secondary.Leechers > primary.Leechers {
		primary.Leechers = secondary.Leechers
	}
	if primary.Size <= 0 && secondary.Size > 0 {
		primary.Size = secondary.Size
	}
	if secondary.Published > primary.Published {
		primary.Published = secondary.Published
	}
	if primary.Quality == "" {
		primary.Quality = secondary.Quality
	}
	if primary.Type == "" {
		primary.Type = secondary.Type
	}
	if primary.Codec == "" {
		primary.Codec = secondary.Codec
	}
	if primary.HDR == "" {
		primary.HDR = secondary.HDR
	}
	if primary.Audio == "" {
		primary.Audio = secondary.Audio
	}
	if primary.Subtitles == "" {
		primary.Subtitles = secondary.Subtitles
	}
	primary.Cam = primary.Cam || secondary.Cam
	if len(secondary.Name) > len(primary.Name) &&
		(primary.Name == "" || strings.Contains(primary.Name, " · ") && !strings.Contains(secondary.Name, " · ")) {
		primary.Name = secondary.Name
	}
	primary.Provider = mergeProviderLabel(primary.Provider, secondary.Provider)
	return primary
}

func mergeProviderLabel(a, b string) string {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" {
		return b
	}
	if b == "" || strings.EqualFold(a, b) {
		return a
	}
	parts := strings.Split(a, " + ")
	for _, part := range strings.Split(b, " + ") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		exists := slices.ContainsFunc(parts, func(existing string) bool {
			return strings.EqualFold(strings.TrimSpace(existing), part)
		})
		if !exists && len(parts) < 3 {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " + ")
}

func releaseQualityRank(quality string) int {
	switch normalizeQualityLabel(quality) {
	case "2160p":
		return 4
	case "1080p":
		return 3
	case "720p":
		return 2
	case "480p":
		return 1
	default:
		return 0
	}
}

func movieTorrentScore(item movieTorrent, hasHealthyNonCam bool) float64 {
	score := 0.0
	switch normalizeQualityLabel(item.Quality) {
	case "2160p":
		score += 38
	case "1080p":
		score += 34
	case "720p":
		score += 20
	case "480p":
		score += 8
	}

	switch item.Type {
	case "REMUX":
		score += 24
	case "BluRay":
		score += 22
	case "WEB-DL":
		score += 20
	case "WEBRip", "BDRip":
		score += 16
	case "HDTV":
		score += 12
	case "DVDRip":
		score += 6
	}

	switch item.HDR {
	case "DV · HDR":
		score += 12
	case "DV", "HDR10+":
		score += 10
	case "HDR":
		score += 8
	}

	switch item.Audio {
	case "Atmos", "TrueHD", "DTS-HD":
		score += 5
	case "DTS", "DDP", "FLAC":
		score += 3
	}

	switch item.Subtitles {
	case "简繁中字", "中字":
		score += 14
	case "Multi-Sub":
		score += 5
	}

	switch item.Codec {
	case "HEVC", "AV1":
		score += 4
	case "H.264":
		score += 2
	}

	if item.Seeders > 0 {
		score += math.Log1p(float64(item.Seeders)) * 14.0
	} else if hasHealthyNonCam {
		score -= 48
	}

	if item.Cam {
		score -= 180
	}
	return score
}

func deduplicateAndRankMovieTorrents(torrents []movieTorrent, limit int) []movieTorrent {
	if len(torrents) == 0 || limit <= 0 {
		return nil
	}
	indexByKey := make(map[string]int, len(torrents))
	unique := make([]movieTorrent, 0, len(torrents))
	for _, raw := range torrents {
		key := movieTorrentDedupKey(raw)
		if key == "" {
			continue
		}
		enriched := enrichMovieTorrent(raw)
		if idx, exists := indexByKey[key]; exists {
			unique[idx] = mergeMovieTorrentPair(unique[idx], enriched)
			continue
		}
		indexByKey[key] = len(unique)
		unique = append(unique, enriched)
	}
	if len(unique) == 0 {
		return nil
	}

	hasHealthyNonCam := slices.ContainsFunc(unique, func(item movieTorrent) bool {
		return !item.Cam && item.Seeders > 0
	})

	sort.SliceStable(unique, func(i, j int) bool {
		si := movieTorrentScore(unique[i], hasHealthyNonCam)
		sj := movieTorrentScore(unique[j], hasHealthyNonCam)
		if math.Abs(si-sj) > 0.05 {
			return si > sj
		}
		if unique[i].Seeders != unique[j].Seeders {
			return unique[i].Seeders > unique[j].Seeders
		}
		if unique[i].Size != unique[j].Size {
			return unique[i].Size > unique[j].Size
		}
		return unique[i].Published > unique[j].Published
	})

	if len(unique) <= limit || limit < 4 {
		return unique[:min(len(unique), limit)]
	}

	selected := make([]bool, len(unique))
	result := make([]movieTorrent, 0, limit)
	pickFirst := func(match func(movieTorrent) bool) {
		if len(result) >= limit {
			return
		}
		for idx, item := range unique {
			if !selected[idx] && match(item) {
				selected[idx] = true
				result = append(result, item)
				return
			}
		}
	}

	// Reserve diverse high-value slots when seeded clean variants exist.
	pickFirst(func(t movieTorrent) bool { return !t.Cam && t.Seeders > 0 && t.Quality == "2160p" })
	pickFirst(func(t movieTorrent) bool {
		return !t.Cam && t.Seeders > 0 && (t.Subtitles == "简繁中字" || t.Subtitles == "中字")
	})
	pickFirst(func(t movieTorrent) bool {
		return !t.Cam && t.Seeders > 0 && t.Quality == "1080p" &&
			(t.Type == "REMUX" || t.Type == "BluRay" || t.Type == "WEB-DL")
	})
	pickFirst(func(t movieTorrent) bool {
		return !t.Cam && t.Seeders > 0 && (t.Quality == "1080p" || t.Quality == "720p") &&
			t.Size > 0 && t.Size <= (3200<<20)
	})

	for idx, item := range unique {
		if len(result) >= limit {
			break
		}
		if !selected[idx] {
			selected[idx] = true
			result = append(result, item)
		}
	}

	sort.SliceStable(result, func(i, j int) bool {
		si := movieTorrentScore(result[i], hasHealthyNonCam)
		sj := movieTorrentScore(result[j], hasHealthyNonCam)
		if math.Abs(si-sj) > 0.05 {
			return si > sj
		}
		return result[i].Seeders > result[j].Seeders
	})
	return result
}

func injectMagnetTrackers(magnet string, trackers []string) string {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(magnet)), "magnet:?") || len(trackers) == 0 {
		return magnet
	}
	if len(magnetHashes(magnet)) == 0 {
		return magnet
	}
	var existing map[string]struct{}
	if _, rawQuery, ok := strings.Cut(magnet, "?"); ok {
		if parsed, err := url.ParseQuery(rawQuery); err == nil {
			existing = make(map[string]struct{}, len(parsed["tr"]))
			for _, tr := range parsed["tr"] {
				existing[strings.TrimSpace(tr)] = struct{}{}
			}
		}
	}
	var out strings.Builder
	out.WriteString(magnet)
	added := 0
	for _, tr := range trackers {
		tr = strings.TrimSpace(tr)
		if tr == "" {
			continue
		}
		if existing != nil {
			if _, ok := existing[tr]; ok {
				continue
			}
		}
		out.WriteString("&tr=")
		out.WriteString(url.QueryEscape(tr))
		added++
		if added >= 6 {
			break
		}
	}
	return out.String()
}

func (s *Server) enrichCatalogDownloadTrackers(items []movieTorrent) []movieTorrent {
	if len(items) == 0 {
		return items
	}
	trackers := s.rankedHealthyTrackers()
	out := make([]movieTorrent, len(items))
	for i, item := range items {
		item = enrichMovieTorrent(item)
		if len(trackers) > 0 && item.Magnet != "" {
			item.Magnet = injectMagnetTrackers(item.Magnet, trackers)
		}
		out[i] = item
	}
	return out
}
