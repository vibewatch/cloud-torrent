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
	"strings"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/jpillora/cloud-torrent/internal/ed2k"
	"github.com/jpillora/cloud-torrent/internal/engine"
)

const urlProbePrefixBytes = 1024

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
			v = strings.TrimPrefix(v, "UTF-8''")
			v = strings.TrimPrefix(v, "utf-8''")
			if decoded, err := url.PathUnescape(v); err == nil && decoded != "" {
				v = decoded
			}
			return path.Base(strings.ReplaceAll(v, "\\", "/"))
		}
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
					infoHash:    meta.HashInfoBytes().HexString(),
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

	// 2. Check eMule server.met list when URL ends with .met.
	if strings.HasSuffix(strings.ToLower(finalURL.Path), ".met") && len(prefix) > 0 &&
		(prefix[0] == 0x0E || prefix[0] == 0xE0) &&
		(resp.ContentLength < 0 || resp.ContentLength <= maxRequestBytes) {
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
	return probedURLResult{
		kind:     "http",
		infoHash: httpID,
		httpOpts: engine.HTTPAddOptions{
			FinalURL:      finalURL.String(),
			Filename:      filename,
			ContentType:   ct,
			Size:          resp.ContentLength,
			AcceptRanges:  strings.EqualFold(strings.TrimSpace(resp.Header.Get("Accept-Ranges")), "bytes"),
			ETag:          strings.TrimSpace(resp.Header.Get("ETag")),
			MetadataKnown: true,
		},
	}, nil
}

func (s *Server) addSmartURL(ctx context.Context, rawURL string, review bool) (string, error) {
	probed, err := s.probeURLSubmission(ctx, rawURL, true)
	if err != nil {
		return "", fmt.Errorf("Download URL: %w", err)
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	switch probed.kind {
	case "torrent":
		if err := s.engine.NewTorrentWithOptions(probed.torrentSpec, engine.AddOptions{Review: review}); err != nil {
			return "", err
		}
		return engine.ProtocolBitTorrent, nil
	case "servermet":
		if err := s.engine.ImportED2KServerMet(probed.serverMet); err != nil {
			return "", err
		}
		return engine.ProtocolED2K, nil
	case "http":
		opts := probed.httpOpts
		opts.Review = review
		if _, err := s.engine.NewHTTPWithOptions(strings.TrimSpace(rawURL), opts); err != nil {
			return "", err
		}
		return engine.ProtocolHTTP, nil
	default:
		return "", errors.New("unsupported URL target")
	}
}

func (s *Server) addExplicitHTTP(ctx context.Context, rawURL string, review bool) error {
	trimmed := strings.TrimSpace(rawURL)
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("use a public HTTP or HTTPS URL without credentials")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return errors.New("invalid HTTP URL")
	}
	req.Header.Set("User-Agent", "Cloud-Torrent")
	client := s.remote
	if client == nil {
		client = remoteClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("remote request failed (only public internet addresses are allowed)")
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
	opts := engine.HTTPAddOptions{
		AddOptions:    engine.AddOptions{Review: review},
		FinalURL:      finalURL.String(),
		Filename:      filename,
		ContentType:   resp.Header.Get("Content-Type"),
		Size:          resp.ContentLength,
		AcceptRanges:  strings.EqualFold(strings.TrimSpace(resp.Header.Get("Accept-Ranges")), "bytes"),
		ETag:          strings.TrimSpace(resp.Header.Get("ETag")),
		MetadataKnown: true,
	}
	resp.Body.Close()
	if statusCode != http.StatusOK {
		return fmt.Errorf("remote server returned HTTP %d", statusCode)
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	_, err = s.engine.NewHTTPWithOptions(trimmed, opts)
	return err
}

func (s *Server) addED2KPayload(ctx context.Context, payload string, review bool) error {
	trimmed := strings.TrimSpace(payload)
	if trimmed == "" {
		return errors.New("provide an ed2k:// link")
	}
	extracted := ed2k.ExtractLinks(strings.NewReader(trimmed), 64)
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
func (s *Server) prepareAcquisitionSource(ctx context.Context, rawSource string, review bool) (string, func() error, error) {
	source := strings.TrimSpace(rawSource)
	if source == "" {
		return "", nil, errors.New("empty download source")
	}
	if validMagnet(source) != "" {
		hash := magnetHash(source)
		if hash == "" {
			return "", nil, errors.New("torrent identity is unavailable")
		}
		return hash, func() error {
			return s.engine.NewMagnetWithOptions(source, engine.AddOptions{Review: review})
		}, nil
	}
	if strings.HasPrefix(strings.ToLower(source), "ed2k://") {
		link, err := parseED2KFileLink(source)
		if err != nil {
			return "", nil, fmt.Errorf("invalid ed2k link: %w", err)
		}
		return link.TransferID(), func() error {
			_, addErr := s.engine.NewED2KWithOptions(link.String(), engine.AddOptions{Review: review})
			return addErr
		}, nil
	}
	probed, err := s.probeURLSubmission(ctx, source, true)
	if err != nil {
		return "", nil, fmt.Errorf("Download torrent: %w", err)
	}
	switch probed.kind {
	case "torrent":
		if probed.infoHash == "" {
			return "", nil, errors.New("torrent identity is unavailable")
		}
		return probed.infoHash, func() error {
			return s.engine.NewTorrentWithOptions(probed.torrentSpec, engine.AddOptions{Review: review})
		}, nil
	case "http":
		opts := probed.httpOpts
		opts.Review = review
		return probed.infoHash, func() error {
			_, addErr := s.engine.NewHTTPWithOptions(source, opts)
			return addErr
		}, nil
	default:
		return "", nil, errors.New("unsupported acquisition source")
	}
}
