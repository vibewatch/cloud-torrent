package ed2k

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	KindFile       = "file"
	KindServer     = "server"
	KindServerList = "serverlist"

	// MaxFileSize matches official eMule MAX_EMULE_FILE_SIZE (256 GiB = 28,257 parts),
	// keeping wire uint16 part counts well below 65,535 and bounding part-table memory.
	maxED2KFileSize = 256 << 30
)

// Link represents a parsed ed2k:// URI (file, server, or serverlist).
type Link struct {
	Kind          string
	Name          string
	Size          int64
	Hash          [16]byte
	AICHHash      string
	PartHashes    [][16]byte
	WebSeeds      []string
	Sources       []string
	ServerAddr    string
	ServerListURL string
}

// HashHex returns the lowercase 32-character hexadecimal MD4 file hash.
func (l *Link) HashHex() string {
	return hex.EncodeToString(l.Hash[:])
}

// TransferID returns a deterministic 40-character lowercase hex identifier
// compatible with Engine transfer indexing.
func (l *Link) TransferID() string {
	sum := sha1.Sum([]byte("ed2k-file\x00" + l.HashHex() + "\x00" + strconv.FormatInt(l.Size, 10)))
	return hex.EncodeToString(sum[:])
}

// String formats the canonical ed2k:// URI.
func (l *Link) String() string {
	switch l.Kind {
	case KindServer:
		host, port, err := net.SplitHostPort(l.ServerAddr)
		if err != nil {
			return ""
		}
		return fmt.Sprintf("ed2k://|server|%s|%s|/", host, port)
	case KindServerList:
		return fmt.Sprintf("ed2k://|serverlist|%s|/", l.ServerListURL)
	case KindFile:
		var b strings.Builder
		b.WriteString("ed2k://|file|")
		b.WriteString(escapeED2KName(l.Name))
		b.WriteByte('|')
		b.WriteString(strconv.FormatInt(l.Size, 10))
		b.WriteByte('|')
		b.WriteString(strings.ToUpper(l.HashHex()))
		b.WriteByte('|')
		if l.AICHHash != "" {
			b.WriteString("h=")
			b.WriteString(l.AICHHash)
			b.WriteByte('|')
		}
		if len(l.PartHashes) > 0 {
			b.WriteString("p=")
			for i, h := range l.PartHashes {
				if i > 0 {
					b.WriteByte(':')
				}
				b.WriteString(strings.ToUpper(hex.EncodeToString(h[:])))
			}
			b.WriteByte('|')
		}
		for _, ws := range l.WebSeeds {
			b.WriteString("s=")
			b.WriteString(ws)
			b.WriteByte('|')
		}
		if len(l.Sources) > 0 {
			b.WriteString("sources")
			for _, src := range l.Sources {
				b.WriteByte(',')
				b.WriteString(src)
			}
			b.WriteByte('|')
		}
		b.WriteByte('/')
		return b.String()
	default:
		return ""
	}
}

func escapeED2KName(name string) string {
	escaped := url.PathEscape(name)
	return strings.ReplaceAll(escaped, "|", "%7C")
}

func decodeED2KName(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	unescaped, err := unescapePercentBytes(raw)
	if err != nil {
		unescaped = []byte(raw)
	}
	var decoded string
	if utf8.Valid(unescaped) {
		decoded = string(unescaped)
	} else if gb, gbErr := simplifiedchinese.GB18030.NewDecoder().Bytes(unescaped); gbErr == nil && utf8.Valid(gb) {
		decoded = string(gb)
	} else {
		decoded = strings.ToValidUTF8(string(unescaped), "\uFFFD")
	}
	var clean strings.Builder
	for _, r := range decoded {
		if unicode.IsControl(r) || r == '/' || r == '\\' || r == ':' || r == 0 {
			clean.WriteByte('_')
			continue
		}
		clean.WriteRune(r)
	}
	res := strings.Trim(clean.String(), " .")
	if res == "." || res == ".." {
		return ""
	}
	return truncateFilenameUTF8(res, 240)
}

func truncateFilenameUTF8(name string, maxBytes int) string {
	if len(name) <= maxBytes {
		return name
	}
	ext := filepath.Ext(name)
	if len(ext) > 16 {
		ext = ""
	}
	stem := strings.TrimSuffix(name, ext)
	budget := maxBytes - len(ext)
	if budget < 1 {
		budget = maxBytes
		ext = ""
	}
	cut := 0
	for i := range stem {
		if i > budget {
			break
		}
		cut = i
	}
	if cut == 0 && len(stem) > budget {
		for cut < len(stem) && cut < budget {
			_, size := utf8.DecodeRuneInString(stem[cut:])
			if cut+size > budget {
				break
			}
			cut += size
		}
	}
	return strings.TrimSpace(stem[:cut]) + ext
}

func unescapePercentBytes(s string) ([]byte, error) {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			hi, ok1 := fromHexChar(s[i+1])
			lo, ok2 := fromHexChar(s[i+2])
			if ok1 && ok2 {
				out = append(out, (hi<<4)|lo)
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return out, nil
}

func fromHexChar(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

// ParseLink parses an ed2k://|file|...|, ed2k://|server|...|, or ed2k://|serverlist|...| URI.
func ParseLink(raw string) (*Link, error) {
	s := strings.TrimSpace(raw)
	if len(s) < 8 || !strings.EqualFold(s[:7], "ed2k://") {
		return nil, errors.New("invalid ed2k link: must start with ed2k://")
	}
	body := s[7:]
	if !strings.HasPrefix(body, "|") {
		return nil, errors.New("invalid ed2k link: missing leading pipe delimiter")
	}
	parts := strings.Split(body[1:], "|")
	if len(parts) < 2 {
		return nil, errors.New("invalid ed2k link structure")
	}
	kind := strings.ToLower(strings.TrimSpace(parts[0]))
	switch kind {
	case KindFile:
		return parseFileLink(parts[1:])
	case KindServer:
		return parseServerLink(parts[1:])
	case KindServerList:
		return parseServerListLink(parts[1:])
	default:
		return nil, fmt.Errorf("unsupported ed2k link type %q", kind)
	}
}

func parseServerLink(parts []string) (*Link, error) {
	if len(parts) < 2 {
		return nil, errors.New("invalid ed2k server link: missing host or port")
	}
	host := strings.TrimSpace(parts[0])
	portNum, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil || host == "" || portNum < 1 || portNum > 65535 {
		return nil, errors.New("invalid ed2k server host or port")
	}
	if strings.ContainsAny(host, " /\\@") {
		return nil, errors.New("invalid ed2k server host")
	}
	return &Link{
		Kind:       KindServer,
		ServerAddr: net.JoinHostPort(host, strconv.Itoa(portNum)),
	}, nil
}

func parseServerListLink(parts []string) (*Link, error) {
	if len(parts) < 1 {
		return nil, errors.New("invalid ed2k serverlist link: missing URL")
	}
	u, err := validateHTTPURL(parts[0])
	if err != nil {
		return nil, fmt.Errorf("invalid ed2k serverlist URL: %w", err)
	}
	return &Link{
		Kind:          KindServerList,
		ServerListURL: u,
	}, nil
}

func parseFileLink(parts []string) (*Link, error) {
	if len(parts) < 3 {
		return nil, errors.New("invalid ed2k file link: expected name, size, and MD4 hash")
	}
	name := decodeED2KName(parts[0])
	if name == "" {
		return nil, errors.New("invalid ed2k file link: filename must not be empty")
	}
	size, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err != nil || size <= 0 || size > maxED2KFileSize {
		return nil, errors.New("invalid ed2k file link: size must be a positive byte count")
	}
	hashStr := strings.TrimSpace(parts[2])
	if len(hashStr) != 32 {
		return nil, errors.New("invalid ed2k file link: hash must be 32 hexadecimal characters")
	}
	decodedHash, err := hex.DecodeString(hashStr)
	if err != nil || len(decodedHash) != 16 {
		return nil, errors.New("invalid ed2k file link: malformed MD4 hash")
	}
	var fileHash [16]byte
	copy(fileHash[:], decodedHash)

	link := &Link{
		Kind: KindFile,
		Name: name,
		Size: size,
		Hash: fileHash,
	}
	seenSeeds := make(map[string]bool)
	seenSources := make(map[string]bool)

	for _, rawToken := range parts[3:] {
		token := strings.TrimSpace(rawToken)
		if token == "" || strings.Trim(token, "/") == "" {
			continue
		}
		lower := strings.ToLower(token)
		switch {
		case strings.HasPrefix(lower, "h="):
			val := strings.TrimSpace(token[2:])
			if len(val) == 32 && isAlphaNum(val) {
				link.AICHHash = strings.ToUpper(val)
			}
		case strings.HasPrefix(lower, "s="):
			if len(link.WebSeeds) < 32 {
				if cleanURL, err := validateHTTPURL(token[2:]); err == nil && !seenSeeds[cleanURL] {
					seenSeeds[cleanURL] = true
					link.WebSeeds = append(link.WebSeeds, cleanURL)
				}
			}
		case strings.HasPrefix(lower, "p="):
			rawHashes := strings.Split(strings.TrimSpace(token[2:]), ":")
			parsed := make([][16]byte, 0, len(rawHashes))
			validAll := len(rawHashes) > 0
			for _, rh := range rawHashes {
				b, hErr := hex.DecodeString(strings.TrimSpace(rh))
				if hErr != nil || len(b) != 16 {
					validAll = false
					break
				}
				var ph [16]byte
				copy(ph[:], b)
				parsed = append(parsed, ph)
			}
			if validAll {
				if verified, vErr := VerifyHashSet(size, fileHash, parsed); vErr == nil {
					link.PartHashes = verified
				}
			}
		case strings.HasPrefix(lower, "sources,") || strings.HasPrefix(lower, "sources:"):
			entries := strings.Split(token[8:], ",")
			for _, entry := range entries {
				if len(link.Sources) >= 256 {
					break
				}
				addr, aErr := parsePeerAddress(entry)
				if aErr == nil && !seenSources[addr] {
					seenSources[addr] = true
					link.Sources = append(link.Sources, addr)
				}
			}
		}
	}
	return link, nil
}

func parsePeerAddress(raw string) (string, error) {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || host == "" || port < 1 || port > 65535 || strings.ContainsAny(host, " /\\@") {
		return "", errors.New("invalid peer address")
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}

func validateHTTPURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", errors.New("expected HTTP(S) URL without credentials")
	}
	return u.String(), nil
}

func isAlphaNum(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

// ExtractLinks scans text (such as HTML attributes or plain text) for valid ed2k:// file links.
func ExtractLinks(r io.Reader, limit int) []*Link {
	all := ExtractAllLinks(r, limit, true)
	return all
}

// ExtractAllLinks scans text for valid ed2k:// links (file-only when filesOnly is true,
// or file/server/serverlist when filesOnly is false), preserving unencoded spaces inside
// the |file|<name>| segment.
func ExtractAllLinks(r io.Reader, limit int, filesOnly bool) []*Link {
	if limit <= 0 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(r, 4<<20))
	if err != nil {
		return nil
	}
	text := string(data)
	lowerBytes := make([]byte, len(data))
	for i, b := range data {
		if b >= 'A' && b <= 'Z' {
			lowerBytes[i] = b + ('a' - 'A')
		} else {
			lowerBytes[i] = b
		}
	}
	lower := string(lowerBytes)
	needle := "ed2k://|"
	if filesOnly {
		needle = "ed2k://|file|"
	}
	var out []*Link
	seen := make(map[string]bool)
	offset := 0
	for len(out) < limit && offset < len(lower) {
		idx := strings.Index(lower[offset:], needle)
		if idx < 0 {
			break
		}
		start := offset + idx
		isFile := strings.HasPrefix(lower[start:], "ed2k://|file|")
		end := start + len(needle)
		if !filesOnly && isFile {
			end = start + len("ed2k://|file|")
		}
		seenNamePipe := !isFile
		for end < len(text) {
			ch := text[end]
			if ch == '|' && !seenNamePipe {
				seenNamePipe = true
				end++
				continue
			}
			if ch == '"' || ch == '\'' || ch == '<' || ch == '>' || ch == '\r' || ch == '\n' {
				break
			}
			if (ch == ' ' || ch == '\t') && seenNamePipe {
				break
			}
			if seenNamePipe && strings.HasPrefix(lower[end:], "ed2k://") {
				break
			}
			end++
		}
		candidate := html.UnescapeString(text[start:end])
		slashEnd := -1
		if slashIdx := strings.LastIndex(candidate, "|/"); slashIdx >= 0 {
			slashEnd = slashIdx + 2
		}
		pipeEnd := -1
		if pipeIdx := strings.LastIndexByte(candidate, '|'); pipeIdx >= 0 {
			pipeEnd = pipeIdx + 1
		}
		if trimEnd := max(slashEnd, pipeEnd); trimEnd > 0 && trimEnd < len(candidate) {
			candidate = candidate[:trimEnd]
		}
		if link, err := ParseLink(candidate); err == nil && (!filesOnly || link.Kind == KindFile) {
			dedupKey := link.String()
			if link.Kind == KindFile {
				dedupKey = link.TransferID()
			}
			if !seen[dedupKey] {
				seen[dedupKey] = true
				out = append(out, link)
			}
			offset = end
		} else {
			offset = start + len(needle)
		}
	}
	return out
}
