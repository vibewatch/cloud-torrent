package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
)

type sidecarSubtitle struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Language string `json:"language,omitempty"`
	Format   string `json:"format"`
}

var (
	srtTimingLinePattern = regexp.MustCompile(`^\s*(\d{1,2}:\d{2}:\d{2}[,.]\d{1,3})\s*-->\s*(\d{1,2}:\d{2}:\d{2}[,.]\d{1,3})(.*)$`)
	assOverridePattern   = regexp.MustCompile(`\{[^}]*\}`)
	assDrawingPattern    = regexp.MustCompile(`(?i)\{[^}]*\\p[1-9][^}]*\}`)
	sidecarSubFolders    = []string{"subs", "subtitles", "sub", "字幕"}
)

func supportedSidecarExt(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".srt":
		return "srt"
	case ".vtt":
		return "vtt"
	case ".ass":
		return "ass"
	case ".ssa":
		return "ssa"
	default:
		return ""
	}
}

func decodeSubtitleBytes(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		raw = raw[3:]
	}
	if bytes.HasPrefix(raw, []byte{0xFF, 0xFE}) {
		if decoded, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Bytes(raw); err == nil {
			return string(decoded)
		}
	}
	if bytes.HasPrefix(raw, []byte{0xFE, 0xFF}) {
		if decoded, err := unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewDecoder().Bytes(raw); err == nil {
			return string(decoded)
		}
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	if decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw); err == nil && utf8.Valid(decoded) {
		return string(decoded)
	}
	if decoded, err := traditionalchinese.Big5.NewDecoder().Bytes(raw); err == nil && utf8.Valid(decoded) {
		return string(decoded)
	}
	return strings.ToValidUTF8(string(raw), "\uFFFD")
}

func convertSubtitleToWebVTT(raw []byte, formatHint string) ([]byte, error) {
	if len(raw) > maxSubtitleBytes {
		return nil, errors.New("subtitles exceed the 5 MB limit")
	}
	text := strings.ReplaceAll(decodeSubtitleBytes(raw), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, errors.New("subtitle file is empty")
	}

	hint := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(formatHint), "."))
	if strings.HasPrefix(trimmed, "WEBVTT") {
		return []byte(text), nil
	}
	if hint == "ass" || hint == "ssa" || looksLikeASSSubtitle(trimmed) {
		return convertASSToWebVTT(text)
	}
	if hint == "vtt" {
		return []byte("WEBVTT\n\n" + trimmed + "\n"), nil
	}
	return convertSRTToWebVTT(text)
}

func looksLikeASSSubtitle(trimmed string) bool {
	head := trimmed
	if len(head) > 4096 {
		head = head[:4096]
	}
	lower := strings.ToLower(head)
	return strings.Contains(lower, "[script info]") ||
		(strings.Contains(lower, "[events]") && strings.Contains(lower, "dialogue:"))
}

func normalizeSRTTimestamp(ts string) string {
	ts = strings.TrimSpace(strings.ReplaceAll(ts, ",", "."))
	parts := strings.Split(ts, ":")
	if len(parts) == 3 && len(parts[0]) == 1 {
		parts[0] = "0" + parts[0]
	}
	secParts := strings.SplitN(parts[len(parts)-1], ".", 2)
	if len(secParts) == 2 {
		frac := secParts[1]
		for len(frac) < 3 {
			frac += "0"
		}
		if len(frac) > 3 {
			frac = frac[:3]
		}
		parts[len(parts)-1] = secParts[0] + "." + frac
	}
	return strings.Join(parts, ":")
}

func convertSRTToWebVTT(text string) ([]byte, error) {
	lines := strings.Split(text, "\n")
	var out strings.Builder
	out.WriteString("WEBVTT\n\n")
	cues := 0

	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		match := srtTimingLinePattern.FindStringSubmatch(line)
		if match == nil && i+1 < len(lines) {
			if _, err := strconv.Atoi(line); err == nil {
				if nextMatch := srtTimingLinePattern.FindStringSubmatch(strings.TrimSpace(lines[i+1])); nextMatch != nil {
					i++
					match = nextMatch
				}
			}
		}
		if match == nil {
			continue
		}
		start := normalizeSRTTimestamp(match[1])
		end := normalizeSRTTimestamp(match[2])
		var payload []string
		for i+1 < len(lines) {
			i++
			cueLine := strings.TrimRight(lines[i], " \t")
			if strings.TrimSpace(cueLine) == "" {
				break
			}
			cleaned := strings.TrimSpace(assOverridePattern.ReplaceAllString(cueLine, ""))
			if cleaned != "" {
				payload = append(payload, cleaned)
			}
		}
		if len(payload) == 0 {
			continue
		}
		out.WriteString(start)
		out.WriteString(" --> ")
		out.WriteString(end)
		out.WriteByte('\n')
		out.WriteString(strings.Join(payload, "\n"))
		out.WriteString("\n\n")
		cues++
	}
	if cues == 0 {
		return nil, errors.New("subtitle file contained no readable timed cues")
	}
	return []byte(out.String()), nil
}

func parseASSTimestamp(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, ":")
	if len(parts) != 3 {
		return "", false
	}
	hours, errH := strconv.Atoi(parts[0])
	mins, errM := strconv.Atoi(parts[1])
	secParts := strings.SplitN(parts[2], ".", 2)
	if errH != nil || errM != nil || len(secParts) != 2 {
		return "", false
	}
	secs, errS := strconv.Atoi(secParts[0])
	fracStr := secParts[1]
	if errS != nil || mins < 0 || mins >= 60 || secs < 0 || secs >= 60 {
		return "", false
	}
	for len(fracStr) < 3 {
		if len(fracStr) == 2 {
			// Centiseconds -> milliseconds
			cs, err := strconv.Atoi(fracStr)
			if err != nil {
				return "", false
			}
			fracStr = fmt.Sprintf("%03d", cs*10)
			break
		}
		fracStr += "0"
	}
	if len(fracStr) > 3 {
		fracStr = fracStr[:3]
	}
	ms, errMS := strconv.Atoi(fracStr)
	if errMS != nil {
		return "", false
	}
	return fmt.Sprintf("%02d:%02d:%02d.%03d", hours, mins, secs, ms), true
}

func cleanASSText(raw string) string {
	if assDrawingPattern.MatchString(raw) {
		return ""
	}
	cleaned := assOverridePattern.ReplaceAllString(raw, "")
	cleaned = strings.ReplaceAll(cleaned, `\N`, "\n")
	cleaned = strings.ReplaceAll(cleaned, `\n`, "\n")
	cleaned = strings.ReplaceAll(cleaned, `\h`, "\u00A0")
	lines := strings.Split(cleaned, "\n")
	kept := lines[:0]
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			line = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(line)
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

func convertASSToWebVTT(text string) ([]byte, error) {
	lines := strings.Split(text, "\n")
	inEvents := false
	startIdx, endIdx, textIdx, fieldCount := 1, 2, 9, 10

	var out strings.Builder
	out.WriteString("WEBVTT\n\n")
	cues := 0

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inEvents = strings.EqualFold(line, "[Events]")
			continue
		}
		if !inEvents {
			continue
		}
		if len(line) > 7 && strings.EqualFold(line[:7], "Format:") {
			cols := strings.Split(line[7:], ",")
			if len(cols) >= 3 {
				fieldCount = len(cols)
				for idx, col := range cols {
					switch strings.ToLower(strings.TrimSpace(col)) {
					case "start":
						startIdx = idx
					case "end":
						endIdx = idx
					case "text":
						textIdx = idx
					}
				}
			}
			continue
		}
		if len(line) <= 9 || !strings.EqualFold(line[:9], "Dialogue:") {
			continue
		}
		body := strings.TrimLeft(line[9:], " \t")
		parts := strings.SplitN(body, ",", fieldCount)
		if len(parts) <= max(startIdx, max(endIdx, textIdx)) {
			continue
		}
		start, okStart := parseASSTimestamp(parts[startIdx])
		end, okEnd := parseASSTimestamp(parts[endIdx])
		if !okStart || !okEnd || start >= end {
			continue
		}
		cueText := cleanASSText(parts[textIdx])
		if cueText == "" {
			continue
		}
		out.WriteString(start)
		out.WriteString(" --> ")
		out.WriteString(end)
		out.WriteByte('\n')
		out.WriteString(cueText)
		out.WriteString("\n\n")
		cues++
	}
	if cues == 0 {
		return nil, errors.New("ASS/SSA subtitle file contained no readable dialogue cues")
	}
	return []byte(out.String()), nil
}

func inferSidecarLanguage(fileName, videoStem string) (langCode, langLabel string, priority int) {
	base := fileName
	if ext := path.Ext(base); ext != "" {
		base = base[:len(base)-len(ext)]
	}
	suffix := base
	if len(base) >= len(videoStem) && strings.EqualFold(base[:len(videoStem)], videoStem) {
		suffix = base[len(videoStem):]
	}
	lower := strings.ToLower(suffix + " " + base)

	switch {
	case strings.Contains(lower, "简繁") || strings.Contains(lower, "双语") ||
		(strings.Contains(lower, "chs") && strings.Contains(lower, "cht")):
		return "zh", "简繁双语", 0
	case strings.Contains(lower, "chs") || strings.Contains(lower, "zh-cn") || strings.Contains(lower, "zh_cn") ||
		strings.Contains(lower, "zh-hans") || strings.Contains(lower, "sc") && strings.Contains(lower, "zh") ||
		strings.Contains(lower, "简"):
		return "zh-CN", "简体中文", 1
	case strings.Contains(lower, "cht") || strings.Contains(lower, "zh-tw") || strings.Contains(lower, "zh_tw") ||
		strings.Contains(lower, "zh-hant") || strings.Contains(lower, "zh-hk") || strings.Contains(lower, "繁"):
		return "zh-TW", "繁體中文", 2
	case strings.Contains(lower, ".zh") || strings.Contains(lower, "_zh") || strings.Contains(lower, "-zh") ||
		strings.Contains(lower, "chi") || strings.Contains(lower, "zho") || strings.Contains(lower, "中文") ||
		strings.Contains(lower, "中字"):
		return "zh", "中文", 3
	case strings.Contains(lower, ".en") || strings.Contains(lower, "_en") || strings.Contains(lower, "-en") ||
		strings.Contains(lower, "eng") || strings.Contains(lower, "english"):
		return "en", "English", 10
	case strings.Contains(lower, "jpn") || strings.Contains(lower, ".ja") || strings.Contains(lower, "日"):
		return "ja", "日本語", 20
	case strings.Contains(lower, "kor") || strings.Contains(lower, ".ko") || strings.Contains(lower, "韩"):
		return "ko", "한국어", 21
	default:
		return "", "", 50
	}
}

func discoverSidecarSubtitles(directory, mediaRelPath string) []sidecarSubtitle {
	if directory == "" || !validDownloadPath(mediaRelPath) {
		return nil
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil
	}
	defer root.Close()

	parentDir := path.Dir(mediaRelPath)
	videoBase := path.Base(mediaRelPath)
	videoExt := path.Ext(videoBase)
	videoStem := strings.TrimSuffix(videoBase, videoExt)
	videoStemLower := strings.ToLower(videoStem)
	_, epSeason, epNum, isEpisode := parseTorrentEpisodeTitle(videoStem)

	parentEntries, err := readRootDirEntries(root, parentDir)
	if err != nil {
		return nil
	}

	videoSiblings := 0
	for _, entry := range parentEntries {
		if !entry.IsDir() && isVideoPath(entry.Name()) {
			videoSiblings++
		}
	}
	dedicatedFolder := parentDir != "." && videoSiblings <= 1

	matchesVideo := func(subName string) bool {
		lower := strings.ToLower(subName)
		if strings.HasPrefix(lower, videoStemLower) {
			rest := lower[len(videoStemLower):]
			if rest == "" || rest[0] == '.' || rest[0] == '_' || rest[0] == '-' || rest[0] == ' ' || rest[0] == '[' || rest[0] == '(' {
				return true
			}
		}
		if dedicatedFolder {
			return true
		}
		if isEpisode {
			if _, s, e, ok := parseTorrentEpisodeTitle(subName); ok && s == epSeason && e == epNum {
				return true
			}
		}
		return false
	}

	type candidate struct {
		item     sidecarSubtitle
		priority int
	}
	var collected []candidate
	seen := make(map[string]struct{})

	collectFromDir := func(relDir string, entries []os.DirEntry) {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			format := supportedSidecarExt(entry.Name())
			if format == "" || !matchesVideo(entry.Name()) {
				continue
			}
			relPath := entry.Name()
			if relDir != "." {
				relPath = relDir + "/" + entry.Name()
			}
			if !validDownloadPath(relPath) {
				continue
			}
			if _, dup := seen[relPath]; dup {
				continue
			}
			info, statErr := root.Stat(relPath)
			if statErr != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxSubtitleBytes {
				continue
			}
			seen[relPath] = struct{}{}
			langCode, langLabel, prio := inferSidecarLanguage(entry.Name(), videoStem)
			formatTag := strings.ToUpper(format)
			labelParts := make([]string, 0, 3)
			if langLabel != "" {
				labelParts = append(labelParts, langLabel)
			} else {
				shortName := strings.TrimSuffix(entry.Name(), path.Ext(entry.Name()))
				if len(shortName) > len(videoStem) && strings.EqualFold(shortName[:len(videoStem)], videoStem) {
					shortName = strings.Trim(shortName[len(videoStem):], " ._-[]()")
				}
				if shortName != "" {
					labelParts = append(labelParts, boundedSearchValue(shortName, 48))
				} else {
					labelParts = append(labelParts, entry.Name())
				}
			}
			labelParts = append(labelParts, formatTag)
			collected = append(collected, candidate{
				item: sidecarSubtitle{
					ID:       relPath,
					Label:    strings.Join(labelParts, " · "),
					Language: langCode,
					Format:   format,
				},
				priority: prio,
			})
		}
	}

	collectFromDir(parentDir, parentEntries)

	for _, entry := range parentEntries {
		if !entry.IsDir() {
			continue
		}
		if !slices.Contains(sidecarSubFolders, strings.ToLower(entry.Name())) {
			continue
		}
		subDir := entry.Name()
		if parentDir != "." {
			subDir = parentDir + "/" + entry.Name()
		}
		if subEntries, subErr := readRootDirEntries(root, subDir); subErr == nil {
			collectFromDir(subDir, subEntries)
		}
	}

	slices.SortStableFunc(collected, func(a, b candidate) int {
		if a.priority != b.priority {
			return a.priority - b.priority
		}
		return strings.Compare(a.item.ID, b.item.ID)
	})

	if len(collected) == 0 {
		return nil
	}
	if len(collected) > 24 {
		collected = collected[:24]
	}
	out := make([]sidecarSubtitle, len(collected))
	for i, c := range collected {
		out[i] = c.item
	}
	return out
}

func readRootDirEntries(root *os.Root, relDir string) ([]os.DirEntry, error) {
	f, err := root.Open(relDir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(256)
}

func readSidecarSubtitleWebVTT(directory, mediaRelPath, sidecarRelPath string) ([]byte, error) {
	allowed := discoverSidecarSubtitles(directory, mediaRelPath)
	var matched *sidecarSubtitle
	for i := range allowed {
		if allowed[i].ID == sidecarRelPath {
			matched = &allowed[i]
			break
		}
	}
	if matched == nil {
		return nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(sidecarRelPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxSubtitleBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxSubtitleBytes {
		return nil, errors.New("subtitles exceed the 5 MB limit")
	}
	return convertSubtitleToWebVTT(raw, matched.Format)
}

func computeOpenSubtitlesHash(file *os.File, size int64) (string, bool) {
	const chunkSize = 64 * 1024
	if file == nil || size < 2*chunkSize {
		return "", false
	}
	buf := make([]byte, chunkSize)
	hash := uint64(size)
	for _, offset := range []int64{0, size - chunkSize} {
		if _, err := file.ReadAt(buf, offset); err != nil {
			return "", false
		}
		for i := 0; i < chunkSize; i += 8 {
			hash += binary.LittleEndian.Uint64(buf[i : i+8])
		}
	}
	return fmt.Sprintf("%016x", hash), true
}
