package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/jpillora/cloud-torrent/internal/ed2k"
	"github.com/jpillora/cloud-torrent/internal/engine"
)

const (
	urlProbePrefixBytes  = 1024
	maxBatchTransferURLs = 64
)

func (s *Server) setNetworkDialer(dial func(ctx context.Context, network, addr string) (net.Conn, error)) {
	s.ed2kDialer = dial
	if s.engine != nil {
		s.engine.SetNetworkDialer(dial)
	}
	if s.remote != nil {
		if tr, ok := s.remote.Transport.(*http.Transport); ok {
			cloned := tr.Clone()
			cloned.DialContext = dial
			s.remote.Transport = cloned
		}
	}
}

func parseED2KFileLink(raw string) (*ed2k.Link, error) {
	parsed, err := ed2k.ParseLink(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	if parsed.Kind != ed2k.KindFile {
		return nil, errors.New("expected ed2k://|file| link")
	}
	return parsed, nil
}

func validED2KLink(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || len(trimmed) > maxSearchURLLength {
		return ""
	}
	parsed, err := parseED2KFileLink(trimmed)
	if err != nil {
		return ""
	}
	return parsed.String()
}

func looksExplicitlyLikeTorrent(origURL, finalURL *url.URL, contentType, contentDisp string) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "application/x-bittorrent") || strings.Contains(ct, "application/bittorrent") {
		return true
	}
	if cdName := parseDispositionFilename(contentDisp); strings.HasSuffix(strings.ToLower(cdName), ".torrent") {
		return true
	}
	for _, u := range []*url.URL{finalURL, origURL} {
		if u != nil && strings.HasSuffix(strings.ToLower(u.Path), ".torrent") {
			return true
		}
	}
	return false
}

func looksLikeHTMLPage(origURL, finalURL *url.URL, contentType, contentDisp string, prefix []byte) bool {
	if strings.Contains(strings.ToLower(contentDisp), "attachment") {
		return false
	}
	mediaType, _, _ := mime.ParseMediaType(contentType)
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	isHTMLType := mediaType == "text/html" || mediaType == "application/xhtml+xml"
	trimmed := bytes.TrimSpace(prefix)
	lowerPrefix := bytes.ToLower(trimmed)
	isHTMLBody := bytes.HasPrefix(lowerPrefix, []byte("<!doctype html")) ||
		bytes.HasPrefix(lowerPrefix, []byte("<html"))
	if !isHTMLType && !isHTMLBody {
		return false
	}
	// Check whether the URL explicitly names a non-HTML file artifact.
	for _, u := range []*url.URL{finalURL, origURL} {
		if u == nil {
			continue
		}
		ext := strings.ToLower(path.Ext(u.Path))
		switch ext {
		case "", ".html", ".htm", ".php", ".asp", ".aspx", ".jsp":
			continue
		default:
			if !isHTMLType {
				return false
			}
		}
	}
	return true
}

func parseDispositionFilename(headerVal string) string {
	if strings.TrimSpace(headerVal) == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(headerVal)
	if err != nil {
		return ""
	}
	for _, key := range []string{"filename*", "filename"} {
		if v := strings.TrimSpace(params[key]); v != "" {
			if key == "filename*" {
				if q1 := strings.IndexByte(v, '\''); q1 >= 0 {
					if q2 := strings.IndexByte(v[q1+1:], '\''); q2 >= 0 {
						v = v[q1+1+q2+1:]
					}
				}
			}
			if decoded, err := url.PathUnescape(v); err == nil && decoded != "" {
				v = decoded
			}
			return path.Base(strings.ReplaceAll(v, "\\", "/"))
		}
	}
	return ""
}

func specPrimaryHash(spec *torrent.TorrentSpec) string {
	if spec == nil {
		return ""
	}
	if spec.InfoHash != (metainfo.Hash{}) {
		return spec.InfoHash.HexString()
	}
	if spec.InfoHashV2.Ok {
		return spec.InfoHashV2.Value.HexString()
	}
	return ""
}

type probedURLResult struct {
	kind        string // "torrent", "servermet", "http"
	torrentSpec *torrent.TorrentSpec
	infoHash    string
	serverMet   []byte
	httpOpts    engine.HTTPAddOptions
}

func (s *Server) probeURLSubmission(ctx context.Context, rawURL string, allowDirectHTTP bool) (probedURLResult, error) {
	trimmed := strings.TrimSpace(rawURL)
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return probedURLResult{}, errors.New("use a public HTTP or HTTPS URL without credentials")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return probedURLResult{}, errors.New("invalid URL")
	}
	req.Header.Set("User-Agent", "Cloud-Torrent")
	req.Header.Set("Accept-Encoding", "identity")
	client := s.remote
	if client == nil {
		client = remoteClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		return probedURLResult{}, errors.New("remote request failed (only public internet addresses are allowed)")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return probedURLResult{}, fmt.Errorf("remote server returned HTTP %d", resp.StatusCode)
	}

	finalURL := u
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL
	}
	ct := resp.Header.Get("Content-Type")
	cd := resp.Header.Get("Content-Disposition")
	explicitTorrent := looksExplicitlyLikeTorrent(u, finalURL, ct, cd)

	prefix := make([]byte, urlProbePrefixBytes)
	n, readErr := io.ReadFull(resp.Body, prefix)
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return probedURLResult{}, errors.New("unable to read remote response")
	}
	prefix = prefix[:n]

	// 1. Check bencoded .torrent payload.
	if len(prefix) > 0 && prefix[0] == 'd' && (resp.ContentLength < 0 || resp.ContentLength <= maxRequestBytes) {
		restLimit := int64(maxRequestBytes) - int64(len(prefix)) + 1
		rest, err := io.ReadAll(io.LimitReader(resp.Body, restLimit))
		if err == nil && int64(len(prefix)+len(rest)) <= maxRequestBytes {
			full := append(append([]byte(nil), prefix...), rest...)
			if meta, mErr := metainfo.Load(bytes.NewReader(full)); mErr == nil {
				spec, sErr := torrent.TorrentSpecFromMetaInfoErr(meta)
				if sErr != nil {
					return probedURLResult{}, fmt.Errorf("invalid torrent metadata: %w", sErr)
				}
				return probedURLResult{
					kind:        "torrent",
					torrentSpec: spec,
					infoHash:    specPrimaryHash(spec),
				}, nil
			}
		}
	}

	if explicitTorrent || !allowDirectHTTP {
		if resp.ContentLength > maxRequestBytes {
			return probedURLResult{}, errors.New("remote response exceeds size limit")
		}
		return probedURLResult{}, errors.New("invalid torrent file")
	}

	// 2. Check eMule server.met / server.met.gz list.
	lowerPath := strings.ToLower(finalURL.Path)
	isMetExt := strings.HasSuffix(lowerPath, ".met") || strings.HasSuffix(lowerPath, ".met.gz")
	isMetMagic := len(prefix) > 0 && (prefix[0] == 0x0E || prefix[0] == 0xE0 || (len(prefix) > 1 && prefix[0] == 0x1f && prefix[1] == 0x8b))
	if isMetExt && isMetMagic && (resp.ContentLength < 0 || resp.ContentLength <= maxRequestBytes) {
		restLimit := int64(maxRequestBytes) - int64(len(prefix)) + 1
		rest, err := io.ReadAll(io.LimitReader(resp.Body, restLimit))
		if err == nil && int64(len(prefix)+len(rest)) <= maxRequestBytes {
			full := append(append([]byte(nil), prefix...), rest...)
			if entries, mErr := ed2k.ParseServerMet(full); mErr == nil && len(entries) > 0 {
				return probedURLResult{
					kind:      "servermet",
					serverMet: full,
				}, nil
			}
		}
	}

	// 3. Guard against saving arbitrary HTML web pages when submitting generic URLs.
	if looksLikeHTMLPage(u, finalURL, ct, cd, prefix) {
		return probedURLResult{}, errors.New("URL points to a web page rather than a downloadable file or .torrent")
	}

	filename := parseDispositionFilename(cd)
	if filename == "" && finalURL != nil {
		if base := path.Base(finalURL.Path); base != "" && base != "." && base != "/" {
			if decoded, uErr := url.PathUnescape(base); uErr == nil && decoded != "" {
				filename = decoded
			} else {
				filename = base
			}
		}
	}

	httpID, _, _, normErr := engine.NormalizeHTTPURL(trimmed)
	if normErr != nil {
		return probedURLResult{}, normErr
	}
	acceptRanges := strings.EqualFold(strings.TrimSpace(resp.Header.Get("Accept-Ranges")), "bytes")
	return probedURLResult{
		kind:     "http",
		infoHash: httpID,
		httpOpts: engine.HTTPAddOptions{
			FinalURL:     finalURL.String(),
			Filename:     filename,
			ContentType:  ct,
			Size:         max(resp.ContentLength, 0),
			AcceptRanges: acceptRanges,
			ETag:         normalizeStrongETag(resp.Header.Get("ETag")),
			// If a large or unknown-length file did not advertise Accept-Ranges on a plain GET,
			// let runHTTPTransfer send a 1-byte Range probe before falling back to single-stream.
			MetadataKnown: acceptRanges || (resp.ContentLength > 0 && resp.ContentLength <= 4<<20),
		},
	}, nil
}

func normalizeStrongETag(v string) string {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "W/") || strings.HasPrefix(v, "w/") {
		return ""
	}
	return v
}

func parseTotalFromContentRange(cr string) (int64, bool) {
	slash := strings.LastIndexByte(cr, '/')
	if slash < 0 {
		return 0, false
	}
	totalStr := strings.TrimSpace(cr[slash+1:])
	if totalStr == "" || totalStr == "*" {
		return 0, false
	}
	sz, err := strconv.ParseInt(totalStr, 10, 64)
	if err != nil || sz <= 0 {
		return 0, false
	}
	return sz, true
}

func (s *Server) addSmartURL(ctx context.Context, rawPayload string, review bool) (string, error) {
	var lines []string
	for _, line := range strings.Split(rawPayload, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	if len(lines) == 0 {
		return "", errors.New("Download URL: provide a valid URL")
	}
	if len(lines) > maxBatchTransferURLs {
		return "", fmt.Errorf("Download URL: batch submission cannot exceed %d URLs", maxBatchTransferURLs)
	}
	lastProto := ""
	for _, rawURL := range lines {
		lower := strings.ToLower(rawURL)
		if strings.HasPrefix(lower, "magnet:") {
			s.opMu.Lock()
			mErr := s.engine.NewMagnetWithOptions(rawURL, engine.AddOptions{Review: review})
			s.opMu.Unlock()
			if mErr != nil {
				return "", mErr
			}
			lastProto = engine.ProtocolBitTorrent
			continue
		}
		if strings.HasPrefix(lower, "ed2k://") {
			if err := s.addED2KPayload(ctx, rawURL, review); err != nil {
				return "", err
			}
			lastProto = engine.ProtocolED2K
			continue
		}
		probed, err := s.probeURLSubmission(ctx, rawURL, true)
		if err != nil {
			return "", fmt.Errorf("Download URL: %w", err)
		}
		s.opMu.Lock()
		switch probed.kind {
		case "torrent":
			err = s.engine.NewTorrentWithOptions(probed.torrentSpec, engine.AddOptions{Review: review})
			lastProto = engine.ProtocolBitTorrent
		case "servermet":
			err = s.engine.ImportED2KServerMet(probed.serverMet)
			lastProto = engine.ProtocolED2K
		case "http":
			opts := probed.httpOpts
			opts.Review = review
			if review {
				opts.MetadataKnown = true
			}
			_, err = s.engine.NewHTTPWithOptions(rawURL, opts)
			lastProto = engine.ProtocolHTTP
		default:
			err = errors.New("unsupported URL target")
		}
		s.opMu.Unlock()
		if err != nil {
			return "", err
		}
	}
	return lastProto, nil
}

func (s *Server) addExplicitHTTP(ctx context.Context, rawPayload string, review bool) error {
	var urls []string
	for _, line := range strings.Split(rawPayload, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			urls = append(urls, trimmed)
		}
	}
	if len(urls) == 0 {
		return errors.New("use a public HTTP or HTTPS URL without credentials")
	}
	if len(urls) > maxBatchTransferURLs {
		return fmt.Errorf("batch HTTP submission cannot exceed %d URLs", maxBatchTransferURLs)
	}
	client := s.remote
	if client == nil {
		client = remoteClient()
	}

	var prepared []struct {
		raw  string
		opts engine.HTTPAddOptions
	}
	for _, trimmed := range urls {
		u, err := url.Parse(trimmed)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return errors.New("use a public HTTP or HTTPS URL without credentials")
		}
		doProbe := func(withRange bool) (*http.Response, error) {
			req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
			if rErr != nil {
				return nil, errors.New("invalid HTTP URL")
			}
			req.Header.Set("User-Agent", "Cloud-Torrent")
			req.Header.Set("Accept-Encoding", "identity")
			if withRange {
				req.Header.Set("Range", "bytes=0-0")
			}
			return client.Do(req)
		}
		resp, err := doProbe(true)
		if err != nil {
			return errors.New("remote request failed (only public internet addresses are allowed)")
		}
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable ||
			resp.StatusCode == http.StatusBadRequest ||
			resp.StatusCode == http.StatusMethodNotAllowed ||
			resp.StatusCode == http.StatusNotImplemented {
			resp.Body.Close()
			resp, err = doProbe(false)
			if err != nil {
				return errors.New("remote request failed (only public internet addresses are allowed)")
			}
		}

		finalURL := u
		if resp.Request != nil && resp.Request.URL != nil {
			finalURL = resp.Request.URL
		}
		filename := parseDispositionFilename(resp.Header.Get("Content-Disposition"))
		if filename == "" && finalURL != nil {
			if base := path.Base(finalURL.Path); base != "" && base != "." && base != "/" {
				if decoded, uErr := url.PathUnescape(base); uErr == nil && decoded != "" {
					filename = decoded
				} else {
					filename = base
				}
			}
		}
		statusCode := resp.StatusCode
		var totalSize int64
		acceptRanges := false
		if statusCode == http.StatusPartialContent {
			if sz, ok := parseTotalFromContentRange(resp.Header.Get("Content-Range")); ok {
				totalSize = sz
				acceptRanges = true
			}
			_, _ = io.CopyN(io.Discard, resp.Body, 1)
		} else if resp.ContentLength >= 0 {
			totalSize = resp.ContentLength
			acceptRanges = totalSize > 0 && strings.EqualFold(strings.TrimSpace(resp.Header.Get("Accept-Ranges")), "bytes")
		}
		opts := engine.HTTPAddOptions{
			AddOptions:    engine.AddOptions{Review: review},
			FinalURL:      finalURL.String(),
			Filename:      filename,
			ContentType:   resp.Header.Get("Content-Type"),
			Size:          totalSize,
			AcceptRanges:  acceptRanges,
			ETag:          normalizeStrongETag(resp.Header.Get("ETag")),
			MetadataKnown: true,
		}
		resp.Body.Close()
		if statusCode != http.StatusOK && statusCode != http.StatusPartialContent {
			return fmt.Errorf("remote server returned HTTP %d", statusCode)
		}
		prepared = append(prepared, struct {
			raw  string
			opts engine.HTTPAddOptions
		}{raw: trimmed, opts: opts})
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()
	for _, item := range prepared {
		if _, err := s.engine.NewHTTPWithOptions(item.raw, item.opts); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) addED2KPayload(ctx context.Context, payload string, review bool) error {
	trimmed := strings.TrimSpace(payload)
	if trimmed == "" {
		return errors.New("provide an ed2k:// link")
	}
	extracted := ed2k.ExtractAllLinks(strings.NewReader(trimmed), 64, false)
	var candidates []string
	for _, lnk := range extracted {
		candidates = append(candidates, lnk.String())
	}
	if len(candidates) == 0 {
		for _, line := range strings.Split(trimmed, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				candidates = append(candidates, line)
			}
		}
	}

	type parsedAction struct {
		raw       string
		link      *ed2k.Link
		serverMet []byte
	}
	var actions []parsedAction
	for _, raw := range candidates {
		link, err := ed2k.ParseLink(raw)
		if err != nil {
			if len(candidates) == 1 {
				return fmt.Errorf("invalid ed2k link: %w", err)
			}
			continue
		}
		act := parsedAction{raw: raw, link: link}
		if link.Kind == ed2k.KindServerList {
			metBytes, err := s.fetchRemote(ctx, link.ServerListURL, maxRequestBytes)
			if err != nil {
				return fmt.Errorf("download server.met: %w", err)
			}
			act.serverMet = metBytes
		}
		actions = append(actions, act)
	}
	if len(actions) == 0 {
		return errors.New("no valid ed2k:// links found")
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()
	for _, act := range actions {
		switch act.link.Kind {
		case ed2k.KindServerList:
			if err := s.engine.ImportED2KServerMet(act.serverMet); err != nil {
				return err
			}
		default:
			if _, err := s.engine.NewED2KWithOptions(act.raw, engine.AddOptions{Review: review}); err != nil {
				return err
			}
		}
	}
	return nil
}

// prepareAcquisitionSource validates and resolves magnet, ed2k://, .torrent URL,
// or direct HTTP(S) media URL sources for catalog acquisitions and watchlist rules.
func (s *Server) prepareAcquisitionSource(ctx context.Context, rawSource string, review bool) (string, string, func() error, error) {
	source := strings.TrimSpace(rawSource)
	if source == "" {
		return "", "", nil, errors.New("empty download source")
	}
	if validMagnet(source) != "" {
		hash := magnetHash(source)
		if hash == "" {
			return "", "", nil, errors.New("torrent identity is unavailable")
		}
		return hash, engine.ProtocolBitTorrent, func() error {
			return s.engine.NewMagnetWithOptions(source, engine.AddOptions{Review: review})
		}, nil
	}
	if strings.HasPrefix(strings.ToLower(source), "ed2k://") {
		link, err := parseED2KFileLink(source)
		if err != nil {
			return "", "", nil, fmt.Errorf("invalid ed2k link: %w", err)
		}
		return link.TransferID(), engine.ProtocolED2K, func() error {
			_, addErr := s.engine.NewED2KWithOptions(link.String(), engine.AddOptions{Review: review})
			return addErr
		}, nil
	}
	probed, err := s.probeURLSubmission(ctx, source, true)
	if err != nil {
		return "", "", nil, fmt.Errorf("Download torrent: %w", err)
	}
	switch probed.kind {
	case "torrent":
		if probed.infoHash == "" {
			return "", "", nil, errors.New("torrent identity is unavailable")
		}
		return probed.infoHash, engine.ProtocolBitTorrent, func() error {
			return s.engine.NewTorrentWithOptions(probed.torrentSpec, engine.AddOptions{Review: review})
		}, nil
	case "http":
		opts := probed.httpOpts
		opts.Review = review
		if review {
			opts.MetadataKnown = true
		}
		return probed.infoHash, engine.ProtocolHTTP, func() error {
			_, addErr := s.engine.NewHTTPWithOptions(source, opts)
			return addErr
		}, nil
	default:
		return "", "", nil, errors.New("unsupported acquisition source")
	}
}
