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

	"golang.org/x/text/encoding/charmap"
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
	assAlignPattern      = regexp.MustCompile(`(?i)\{[^}]*\\an([1-9])\b[^}]*\}`)
	assTopAlignPattern   = regexp.MustCompile(`(?i)\{[^}]*\\an[789]\b[^}]*\}`)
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
	case ".sup":
		return "sup"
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
	if len(raw) >= 8 && len(raw)%2 == 0 {
		sampleLen := min(len(raw), 512)
		pairs := sampleLen / 2
		evenNulls, oddNulls := 0, 0
		for i := 0; i+1 < sampleLen; i += 2 {
			if raw[i] == 0 {
				evenNulls++
			}
			if raw[i+1] == 0 {
				oddNulls++
			}
		}
		if oddNulls >= max(2, pairs/3) && evenNulls == 0 {
			if decoded, err := unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewDecoder().Bytes(raw); err == nil {
				return string(decoded)
			}
		}
		if evenNulls >= max(2, pairs/3) && oddNulls == 0 {
			if decoded, err := unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM).NewDecoder().Bytes(raw); err == nil {
				return string(decoded)
			}
		}
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	return bestLegacySubtitleDecode(raw)
}

const commonChineseSubtitleRunes = "的一是在不了有和人这中大为上个国我以要他时来用们生到作地于出就分对成会可主发年动同工也能下过子说产种面而方后多定行学法所民得经十三之进着等部度家电力里如水化高自二理起小物现实加量都两体制机当使点从业本去把性好应开它合还因由其些然前外天政四日那社义事平形相全表间样与关各重新线内数正心反你明看原又么利比或但质气第向道命此变条只没结解问意建月公无系军很情者最立代想已通并提直题程展五果料象员位入常文总次品式活设及管特件长求老头基资边流路级少图山统接知较将组见计别她手角期根论运指几九区强放决西被干做必战先回则任取据处队南给色光门即保治北造百规热领七海口东导器压志世金增争阶油思术极交受联什认六共权收证改清己美再转更单风切打白教速花带安场身车例真务具万每目至达走积示议声报完类离华名确才科张信马节话整空元况今集温传土许步群广石记需段研界拉林叫且观越装影算低持音众书布复容儿须际商非验连断深难近千周素技备半办青省列习响约支般史感便团往历市克何除消构称太准精值号率族维选标写存候亲快效院查江型眼王按格养易置派层片始却专状育厂京识适属圆包火住调满照参红细引听该铁价严" +
	"這為國們來對時會過學後麼動還發當無開見經頭長樣現將與進實點種聲話兒問機給幾業間變條結意體電門東聽氣關並內卻軍產萬總場師書員難數車應常愛讓認算論義繁體測試電影粵語雙語字幕翻譯壓製時間軸校對說著裡於沒開見經頭兩長樣現將與進實回點種聲話兒問機給幾業間新開讓認說請謝謝對不起怎麼為什麼覺得喜歡開始結束問題時間地方東西沒有已經現在時候知道看見聽見"

func isCommonChineseSubtitleRune(r rune) bool {
	return strings.ContainsRune(commonChineseSubtitleRunes, r)
}

func isASCIIAlpha(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func scoreLegacySubtitleCandidate(s string, isWin1252 bool) int {
	runes := []rune(s)
	score := 0
	consecutiveLatinHigh := 0
	for i, r := range runes {
		if r == '\uFFFD' {
			score -= 40
			consecutiveLatinHigh = 0
			continue
		}
		if (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || (r >= 0x7F && r <= 0x9F) || (r >= 0xE000 && r <= 0xF8FF) {
			score -= 25
			consecutiveLatinHigh = 0
			continue
		}
		if isWin1252 {
			if r >= 0x00A1 && r <= 0x00FF {
				consecutiveLatinHigh++
				if consecutiveLatinHigh >= 2 {
					score -= 6
				} else {
					score += 3
				}
			} else {
				consecutiveLatinHigh = 0
				if (r >= 0x2013 && r <= 0x2026) || r == 0x20AC || r == 0x2122 {
					score += 3
				}
			}
			continue
		}
		if r >= 0x4E00 && r <= 0x9FFF {
			if i > 0 && i+1 < len(runes) && isASCIIAlpha(runes[i-1]) && isASCIIAlpha(runes[i+1]) {
				score -= 20
				continue
			}
			if isCommonChineseSubtitleRune(r) {
				score += 6
			} else {
				score += 1
			}
		} else if (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF01 && r <= 0xFF5E) {
			score += 2
		}
	}
	return score
}

func bestLegacySubtitleDecode(raw []byte) string {
	type candidate struct {
		text  string
		score int
	}
	var best candidate
	hasBest := false
	tryCandidate := func(decoded []byte, err error, isWin1252 bool) {
		if err != nil || !utf8.Valid(decoded) {
			return
		}
		s := string(decoded)
		sc := scoreLegacySubtitleCandidate(s, isWin1252)
		if !hasBest || sc > best.score {
			best = candidate{text: s, score: sc}
			hasBest = true
		}
	}
	gb, gbErr := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
	tryCandidate(gb, gbErr, false)
	b5, b5Err := traditionalchinese.Big5.NewDecoder().Bytes(raw)
	tryCandidate(b5, b5Err, false)
	win, winErr := charmap.Windows1252.NewDecoder().Bytes(raw)
	tryCandidate(win, winErr, true)
	if hasBest {
		return best.text
	}
	return strings.ToValidUTF8(string(raw), "\uFFFD")
}

func convertSubtitleToWebVTT(raw []byte, formatHint string) ([]byte, error) {
	if len(raw) > maxSubtitleBytes {
		return nil, errors.New("subtitles exceed the 5 MB limit")
	}
	text := strings.TrimPrefix(decodeSubtitleBytes(raw), "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, errors.New("subtitle file is empty")
	}

	hint := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(formatHint), "."))
	if strings.HasPrefix(trimmed, "WEBVTT") {
		return []byte(trimmed + "\n"), nil
	}
	if hint == "ass" || hint == "ssa" || looksLikeASSSubtitle(trimmed) {
		return convertASSToWebVTT(text)
	}
	if hint == "vtt" {
		if cues, err := convertSRTToWebVTT(text); err == nil {
			return cues, nil
		}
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
		isTop := false
		for i+1 < len(lines) {
			i++
			cueLine := strings.TrimRight(lines[i], " \t")
			if strings.TrimSpace(cueLine) == "" {
				break
			}
			if assTopAlignPattern.MatchString(cueLine) {
				isTop = true
			}
			cleaned := strings.TrimSpace(assOverridePattern.ReplaceAllString(cueLine, ""))
			cleaned = strings.ReplaceAll(cleaned, "-->", "-- >")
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
		if isTop {
			out.WriteString(" line:8%")
		}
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

func parseASSTimestamp(raw string) (string, int64, bool) {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, ":")
	if len(parts) != 3 {
		return "", 0, false
	}
	hours, errH := strconv.Atoi(parts[0])
	mins, errM := strconv.Atoi(parts[1])
	secParts := strings.SplitN(parts[2], ".", 2)
	if errH != nil || errM != nil || hours < 0 || len(secParts) != 2 {
		return "", 0, false
	}
	secs, errS := strconv.Atoi(secParts[0])
	fracStr := secParts[1]
	if errS != nil || mins < 0 || mins >= 60 || secs < 0 || secs >= 60 {
		return "", 0, false
	}
	for len(fracStr) < 3 {
		if len(fracStr) == 2 {
			// Centiseconds -> milliseconds
			cs, err := strconv.Atoi(fracStr)
			if err != nil || cs < 0 {
				return "", 0, false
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
	if errMS != nil || ms < 0 {
		return "", 0, false
	}
	totalMS := int64(hours)*3_600_000 + int64(mins)*60_000 + int64(secs)*1_000 + int64(ms)
	return fmt.Sprintf("%02d:%02d:%02d.%03d", hours, mins, secs, ms), totalMS, true
}

func parseASSInlineBlock(block string, wantI, wantB, wantU *bool) {
	for p := 0; p < len(block); p++ {
		if block[p] != '\\' || p+1 >= len(block) {
			continue
		}
		tag := block[p+1]
		switch tag {
		case 'r':
			if p+2 >= len(block) || block[p+2] == '\\' || block[p+2] == ' ' {
				*wantI, *wantB, *wantU = false, false, false
			}
		case 'i', 'u', 'b':
			j := p + 2
			for j < len(block) && block[j] >= '0' && block[j] <= '9' {
				j++
			}
			if j > p+2 {
				val, err := strconv.Atoi(block[p+2 : j])
				if err == nil {
					switch tag {
					case 'i':
						*wantI = val == 1
					case 'u':
						*wantU = val == 1
					case 'b':
						*wantB = val == 1 || val >= 600
					}
				}
				p = j - 1
			}
		}
	}
}

func formatASSLineWithInlineTags(line string, wantI, wantB, wantU *bool) string {
	var out strings.Builder
	var stack []byte
	closeAll := func() {
		for idx := len(stack) - 1; idx >= 0; idx-- {
			out.WriteString("</")
			out.WriteByte(stack[idx])
			out.WriteByte('>')
		}
		stack = stack[:0]
	}
	hasTag := func(t byte) bool {
		for _, s := range stack {
			if s == t {
				return true
			}
		}
		return false
	}
	syncTags := func() {
		desired := map[byte]bool{'i': *wantI, 'b': *wantB, 'u': *wantU}
		for i := 0; i < len(stack); i++ {
			if !desired[stack[i]] {
				for idx := len(stack) - 1; idx >= i; idx-- {
					out.WriteString("</")
					out.WriteByte(stack[idx])
					out.WriteByte('>')
				}
				stack = stack[:i]
				break
			}
		}
		for _, t := range []byte{'i', 'b', 'u'} {
			if desired[t] && !hasTag(t) {
				out.WriteByte('<')
				out.WriteByte(t)
				out.WriteByte('>')
				stack = append(stack, t)
			}
		}
	}

	var plain strings.Builder
	flushPlain := func(raw string) {
		if raw == "" {
			return
		}
		syncTags()
		escaped := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(raw)
		escaped = strings.ReplaceAll(escaped, "-->", "-- >")
		out.WriteString(escaped)
		plain.WriteString(raw)
	}

	segStart := 0
	for i := 0; i < len(line); i++ {
		if line[i] == '{' {
			if end := strings.IndexByte(line[i+1:], '}'); end >= 0 {
				flushPlain(line[segStart:i])
				parseASSInlineBlock(line[i+1:i+1+end], wantI, wantB, wantU)
				i += end + 1
				segStart = i + 1
			}
		}
	}
	if segStart < len(line) {
		flushPlain(line[segStart:])
	}
	closeAll()
	if strings.TrimSpace(plain.String()) == "" {
		return ""
	}
	return strings.TrimSpace(out.String())
}

func cleanASSText(raw string) string {
	if assDrawingPattern.MatchString(raw) {
		return ""
	}
	normalized := strings.ReplaceAll(raw, `\N`, "\n")
	normalized = strings.ReplaceAll(normalized, `\n`, "\n")
	normalized = strings.ReplaceAll(normalized, `\h`, "\u00A0")
	lines := strings.Split(normalized, "\n")
	var kept []string
	var wantI, wantB, wantU bool
	for _, line := range lines {
		formatted := formatASSLineWithInlineTags(strings.TrimSpace(line), &wantI, &wantB, &wantU)
		if formatted != "" {
			kept = append(kept, formatted)
		}
	}
	return strings.Join(kept, "\n")
}

func convertASSToWebVTT(text string) ([]byte, error) {
	lines := strings.Split(text, "\n")
	section := ""
	styleNameIdx, styleAlignIdx := 0, -1
	topAlignedStyles := make(map[string]bool)
	startIdx, endIdx, styleIdx, textIdx, fieldCount := 1, 2, 3, 9, 10

	var out strings.Builder
	out.WriteString("WEBVTT\n\n")
	cues := 0

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			lowerSec := strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			switch lowerSec {
			case "events":
				section = "events"
			case "v4+ styles":
				section = "styles-v4p"
				styleNameIdx, styleAlignIdx = 0, -1
			case "v4 styles":
				section = "styles-v4"
				styleNameIdx, styleAlignIdx = 0, -1
			default:
				section = ""
			}
			continue
		}
		if section == "styles-v4p" || section == "styles-v4" {
			if len(line) > 7 && strings.EqualFold(line[:7], "Format:") {
				cols := strings.Split(line[7:], ",")
				for idx, col := range cols {
					switch strings.ToLower(strings.TrimSpace(col)) {
					case "name":
						styleNameIdx = idx
					case "alignment":
						styleAlignIdx = idx
					}
				}
				continue
			}
			if len(line) > 6 && strings.EqualFold(line[:6], "Style:") && styleAlignIdx >= 0 {
				cols := strings.Split(strings.TrimLeft(line[6:], " \t"), ",")
				if len(cols) > max(styleNameIdx, styleAlignIdx) {
					name := strings.ToLower(strings.TrimSpace(cols[styleNameIdx]))
					align, err := strconv.Atoi(strings.TrimSpace(cols[styleAlignIdx]))
					if err == nil && name != "" {
						isTopStyle := (section == "styles-v4p" && (align == 7 || align == 8 || align == 9)) ||
							(section == "styles-v4" && (align == 5 || align == 6 || align == 7))
						if isTopStyle {
							topAlignedStyles[name] = true
						}
					}
				}
			}
			continue
		}
		if section != "events" {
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
					case "style":
						styleIdx = idx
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
		start, startMS, okStart := parseASSTimestamp(parts[startIdx])
		end, endMS, okEnd := parseASSTimestamp(parts[endIdx])
		if !okStart || !okEnd || startMS >= endMS {
			continue
		}
		isTop := false
		if m := assAlignPattern.FindStringSubmatch(parts[textIdx]); len(m) == 2 {
			isTop = m[1] == "7" || m[1] == "8" || m[1] == "9"
		} else if styleIdx < len(parts) {
			isTop = topAlignedStyles[strings.ToLower(strings.TrimSpace(parts[styleIdx]))]
		}
		cueText := cleanASSText(parts[textIdx])
		if cueText == "" {
			continue
		}
		out.WriteString(start)
		out.WriteString(" --> ")
		out.WriteString(end)
		if isTop {
			out.WriteString(" line:8%")
		}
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
			maxSidecar := int64(maxSubtitleBytes)
			if format == "sup" {
				maxSidecar = maxBitmapSubtitleBytes
			}
			info, statErr := root.Lstat(relPath)
			if statErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxSidecar {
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

func readSidecarSubtitle(directory, mediaRelPath, sidecarRelPath string) ([]byte, string, string, error) {
	allowed := discoverSidecarSubtitles(directory, mediaRelPath)
	var matched *sidecarSubtitle
	for i := range allowed {
		if allowed[i].ID == sidecarRelPath {
			matched = &allowed[i]
			break
		}
	}
	if matched == nil {
		return nil, "", "", os.ErrNotExist
	}
	root, err := openDownloadRoot(directory, sidecarRelPath)
	if err != nil {
		return nil, "", "", err
	}
	defer root.Close()
	f, err := root.Open(sidecarRelPath)
	if err != nil {
		return nil, "", "", err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return nil, "", "", os.ErrNotExist
	}
	if matched.Format == "sup" {
		raw, err := io.ReadAll(io.LimitReader(f, maxBitmapSubtitleBytes+1))
		if err != nil {
			return nil, "", "", err
		}
		if len(raw) > maxBitmapSubtitleBytes {
			return nil, "", "", errors.New("subtitles exceed the 32 MB limit")
		}
		if !validPGSPayload(raw) {
			return nil, "", "", errors.New("sidecar SUP file is not a valid Blu-ray PGS bitstream")
		}
		return raw, "application/x-pgs-sup", "pgs", nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxSubtitleBytes+1))
	if err != nil {
		return nil, "", "", err
	}
	if len(raw) > maxSubtitleBytes {
		return nil, "", "", errors.New("subtitles exceed the 5 MB limit")
	}
	vtt, err := convertSubtitleToWebVTT(raw, matched.Format)
	if err != nil {
		return nil, "", "", err
	}
	return vtt, "text/vtt; charset=utf-8", "vtt", nil
}

func readSidecarSubtitleWebVTT(directory, mediaRelPath, sidecarRelPath string) ([]byte, error) {
	data, _, format, err := readSidecarSubtitle(directory, mediaRelPath, sidecarRelPath)
	if err != nil {
		return nil, err
	}
	if format != "vtt" {
		return nil, errors.New("bitmap SUP sidecar cannot be converted to WebVTT")
	}
	return data, nil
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
