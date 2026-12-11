package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const (
	maxSearchHTMLBytes       = 2 << 20
	htmlProviderResultLimit  = 10
	maxHTMLSearchCandidates  = 50
	providerUserAgent        = "Cloud-Torrent/0.1 (+https://github.com/vibewatch/cloud-torrent)"
	providerFailureThreshold = 3
	providerCooldownDuration = 2 * time.Minute
	providerCooldownMax      = 6 * time.Hour
)

type bypassProviderCooldownKey struct{}

func withBypassProviderCooldown(ctx context.Context) context.Context {
	return context.WithValue(ctx, bypassProviderCooldownKey{}, true)
}

func providerCooldownForFailures(consecutiveFailures int) time.Duration {
	if consecutiveFailures <= providerFailureThreshold {
		return providerCooldownDuration
	}
	shift := min(consecutiveFailures-providerFailureThreshold, 8)
	return min(providerCooldownDuration<<shift, providerCooldownMax)
}

type providerCooldownError struct{}

func (providerCooldownError) Error() string { return "provider host cooling down" }
func (providerCooldownError) Unwrap() error { return errProviderTransport }

var (
	errProviderTransport       = errors.New("provider request failed")
	errProviderCooldown  error = providerCooldownError{}
	errInvalidProviderRedirect = errors.New("invalid provider redirect")
)

type providerHostHealth struct {
	consecutiveFailures int
	cooldownUntil       time.Time
	reliability         float64
	latencyMs           float64
	samples             int
}

type htmlSearchCandidate struct {
	result searchResult
	detail string
}

func (s *Server) fetchProviderHTML(ctx context.Context, address string, hosts ...string) (*html.Node, error) {
	data, headers, status, err := s.fetchProviderData(ctx, address, maxSearchHTMLBytes, hosts...)
	if err != nil {
		return nil, err
	}
	response := &http.Response{StatusCode: status, Header: headers}
	if status != http.StatusOK || isChallengeResponse(response, data) {
		return nil, errors.New("provider is unavailable or requires an interactive challenge")
	}
	document, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("invalid provider HTML")
	}
	return document, nil
}

func (s *Server) fetchProviderBytes(ctx context.Context, address string, limit int64, hosts ...string) ([]byte, error) {
	data, _, status, err := s.fetchProviderData(ctx, address, limit, hosts...)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, errors.New("provider request failed")
	}
	return data, nil
}

func (s *Server) providerHostCoolingDown(host string) bool {
	if host == "" {
		return false
	}
	now := time.Now()
	s.providerHealthMu.Lock()
	defer s.providerHealthMu.Unlock()
	state, ok := s.providerHealth[host]
	if !ok {
		return false
	}
	if !state.cooldownUntil.IsZero() && now.Before(state.cooldownUntil) {
		return true
	}
	return false
}

func (s *Server) recordProviderHostFailure(host string) {
	if host == "" {
		return
	}
	now := time.Now()
	s.providerHealthMu.Lock()
	if s.providerHealth == nil {
		s.providerHealth = make(map[string]providerHostHealth)
	}
	state := s.providerHealth[host]
	if state.samples == 0 {
		state.reliability = 0.25
	} else {
		state.reliability = clampFloat(0.70*state.reliability, 0.05, 1.0)
	}
	state.samples++
	state.consecutiveFailures++
	entered := false
	cooldown := providerCooldownDuration
	if state.consecutiveFailures >= providerFailureThreshold && now.After(state.cooldownUntil) {
		cooldown = providerCooldownForFailures(state.consecutiveFailures)
		state.cooldownUntil = now.Add(cooldown)
		entered = true
	}
	failures := state.consecutiveFailures
	s.providerHealth[host] = state
	s.providerHealthMu.Unlock()
	if entered && (failures == providerFailureThreshold || failures == providerFailureThreshold+3 || failures%50 == 0) {
		log.Printf("Provider host %s entered %s cooldown after %d consecutive transport failures", host, cooldown, failures)
	}
}

func (s *Server) recordProviderHostSuccess(host string, rtt time.Duration) {
	if host == "" {
		return
	}
	ms := float64(max(rtt.Milliseconds(), 1))
	s.providerHealthMu.Lock()
	if s.providerHealth == nil {
		s.providerHealth = make(map[string]providerHostHealth)
	}
	state := s.providerHealth[host]
	prevFailures := state.consecutiveFailures
	if state.samples == 0 {
		state.reliability = 0.94
		state.latencyMs = ms
	} else {
		state.reliability = clampFloat(0.72*state.reliability+0.28, 0.05, 1.0)
		if state.latencyMs <= 0 {
			state.latencyMs = ms
		} else {
			state.latencyMs = 0.70*state.latencyMs + 0.30*ms
		}
	}
	state.samples++
	state.consecutiveFailures = 0
	state.cooldownUntil = time.Time{}
	s.providerHealth[host] = state
	s.providerHealthMu.Unlock()
	if prevFailures >= providerFailureThreshold {
		log.Printf("Provider host %s recovered after %d consecutive failures", host, prevFailures)
	}
}

func shouldRecordProviderTransportFailure(ctx context.Context, rtt time.Duration) bool {
	if errors.Is(ctx.Err(), context.Canceled) {
		return false
	}
	// Do not penalize a healthy host when a caller's shared deadline expired before the host had a fair chance to respond.
	if errors.Is(ctx.Err(), context.DeadlineExceeded) && rtt < 3*time.Second {
		return false
	}
	return true
}

func isProviderHostFailureStatus(response *http.Response, data []byte) bool {
	if response == nil {
		return false
	}
	return isChallengeResponse(response, data) ||
		response.StatusCode == http.StatusGone ||
		response.StatusCode == http.StatusTooManyRequests ||
		response.StatusCode >= http.StatusInternalServerError
}

func (s *Server) fetchProviderData(
	ctx context.Context,
	address string,
	limit int64,
	hosts ...string,
) ([]byte, http.Header, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, 0, err
	}
	if !exactProviderURL(address, hosts...) {
		return nil, nil, 0, errors.New("invalid provider URL")
	}
	parsed, _ := url.Parse(address)
	host := ""
	if parsed != nil {
		host = strings.ToLower(parsed.Hostname())
	}
	bypassCooldown, _ := ctx.Value(bypassProviderCooldownKey{}).(bool)
	if !bypassCooldown && s.providerHostCoolingDown(host) {
		return nil, nil, 0, errProviderCooldown
	}
	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	defer release()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, 0, errors.New("invalid provider request")
	}
	request.Header.Set("User-Agent", providerUserAgent)
	switch {
	case host == "m.douban.com":
		request.Header.Set("Referer", "https://m.douban.com/movie/")
	case host == "movie.douban.com" || strings.HasSuffix(host, ".doubanio.com"):
		request.Header.Set("Referer", "https://movie.douban.com/")
	}
	client := providerHTTPClient(s.httpClient(), hosts...)
	started := time.Now()
	response, err := client.Do(request)
	rtt := time.Since(started)
	if err != nil {
		if errors.Is(err, errInvalidProviderRedirect) {
			return nil, nil, 0, errInvalidProviderRedirect
		}
		if shouldRecordProviderTransportFailure(ctx, rtt) {
			s.recordProviderHostFailure(host)
		}
		return nil, nil, 0, errProviderTransport
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, response.Header, response.StatusCode, errors.New("invalid provider response size")
	}
	if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices && !isChallengeResponse(response, data) {
		s.recordProviderHostSuccess(host, rtt)
	} else if isProviderHostFailureStatus(response, data) {
		s.recordProviderHostFailure(host)
	}
	return data, response.Header, response.StatusCode, nil
}

func (s *Server) postProviderJSON(
	ctx context.Context,
	address string,
	body []byte,
	limit int64,
	hosts ...string,
) ([]byte, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if !exactProviderURL(address, hosts...) {
		return nil, 0, errors.New("invalid provider URL")
	}
	parsed, _ := url.Parse(address)
	host := ""
	if parsed != nil {
		host = strings.ToLower(parsed.Hostname())
	}
	bypassCooldown, _ := ctx.Value(bypassProviderCooldownKey{}).(bool)
	if !bypassCooldown && s.providerHostCoolingDown(host) {
		return nil, 0, errProviderCooldown
	}
	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer release()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil, 0, errors.New("invalid provider request")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", providerUserAgent)
	client := providerHTTPClient(s.httpClient(), hosts...)
	started := time.Now()
	response, err := client.Do(request)
	rtt := time.Since(started)
	if err != nil {
		if errors.Is(err, errInvalidProviderRedirect) {
			return nil, 0, errInvalidProviderRedirect
		}
		if shouldRecordProviderTransportFailure(ctx, rtt) {
			s.recordProviderHostFailure(host)
		}
		return nil, 0, errProviderTransport
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, response.StatusCode, errors.New("invalid provider response size")
	}
	if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices && !isChallengeResponse(response, data) {
		s.recordProviderHostSuccess(host, rtt)
	} else if isProviderHostFailureStatus(response, data) {
		s.recordProviderHostFailure(host)
	}
	return data, response.StatusCode, nil
}

func providerHTTPClient(base *http.Client, hosts ...string) *http.Client {
	if base == nil {
		base = remoteClient()
	}
	client := *base
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !exactProviderURL(next.URL.String(), hosts...) {
			return errInvalidProviderRedirect
		}
		return nil
	}
	return &client
}

func exactProviderURL(address string, hosts ...string) bool {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Host == "" ||
		parsed.Host != parsed.Hostname() {
		return false
	}
	for _, host := range hosts {
		if strings.EqualFold(parsed.Hostname(), host) {
			return true
		}
	}
	return false
}

func isChallengeResponse(response *http.Response, data []byte) bool {
	if strings.EqualFold(response.Header.Get("CF-Mitigated"), "challenge") {
		return true
	}
	lower := strings.ToLower(string(data[:min(len(data), 65536)]))
	for _, marker := range []string{
		"<title>just a moment", "challenge-error-text",
		"enable javascript and cookies to continue", "_cf_chl_opt", "/orchestrate/chl_page/",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func (s *Server) resolveHTMLCandidates(
	ctx context.Context,
	candidates []htmlSearchCandidate,
	hosts ...string,
) ([]searchResult, error) {
	if len(candidates) > htmlProviderResultLimit {
		candidates = candidates[:htmlProviderResultLimit]
	}
	results := make([]searchResult, 0, len(candidates))
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			break
		}
		document, err := s.fetchProviderHTML(ctx, candidate.detail, hosts...)
		if err != nil {
			continue
		}
		if magnet := firstHTMLMagnet(document); magnet != "" {
			candidate.result.Magnet = magnet
			candidate.result.URL = candidate.detail
			results = append(results, candidate.result)
		}
	}
	if len(candidates) != 0 && len(results) == 0 {
		return nil, errors.New("provider detail pages were unavailable")
	}
	return results, nil
}

func firstHTMLMagnet(root *html.Node) string {
	var magnet string
	walkHTML(root, func(node *html.Node) bool {
		if magnet != "" {
			return false
		}
		if node.Type == html.ElementNode && node.Data == "a" {
			if value, ok := htmlAttr(node, "href"); ok {
				if candidate := validMagnet(value); candidate != "" {
					magnet = candidate
					return false
				}
			}
		}
		return true
	})
	return magnet
}

func walkHTML(node *html.Node, visit func(*html.Node) bool) {
	if !visit(node) {
		return
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		walkHTML(child, visit)
	}
}

func htmlAttr(node *html.Node, name string) (string, bool) {
	for _, attribute := range node.Attr {
		if strings.EqualFold(attribute.Key, name) {
			return attribute.Val, true
		}
	}
	return "", false
}

func htmlHasClass(node *html.Node, class string) bool {
	value, ok := htmlAttr(node, "class")
	if !ok {
		return false
	}
	for _, current := range strings.Fields(value) {
		if current == class {
			return true
		}
	}
	return false
}

func htmlClassPrefix(node *html.Node, prefix string) bool {
	value, ok := htmlAttr(node, "class")
	if !ok {
		return false
	}
	for _, current := range strings.Fields(value) {
		if strings.HasPrefix(current, prefix) {
			return true
		}
	}
	return false
}

func htmlText(node *html.Node) string {
	var builder strings.Builder
	walkHTML(node, func(current *html.Node) bool {
		if current.Type == html.TextNode && builder.Len() < maxSearchTextLength {
			if builder.Len() != 0 {
				builder.WriteByte(' ')
			}
			builder.WriteString(current.Data)
		}
		return true
	})
	return strings.Join(strings.Fields(builder.String()), " ")
}

func htmlDescendants(node *html.Node, match func(*html.Node) bool) []*html.Node {
	nodes := make([]*html.Node, 0, 8)
	walkHTML(node, func(current *html.Node) bool {
		if match(current) {
			nodes = append(nodes, current)
		}
		return true
	})
	return nodes
}

func htmlFirst(node *html.Node, match func(*html.Node) bool) *html.Node {
	var found *html.Node
	walkHTML(node, func(current *html.Node) bool {
		if found == nil && match(current) {
			found = current
		}
		return found == nil
	})
	return found
}

func parseHTMLInt(node *html.Node) int {
	value, err := strconv.Atoi(strings.TrimSpace(htmlText(node)))
	if err != nil || value < 0 {
		return 0
	}
	return value
}

func validateHTMLCandidates(document *html.Node, candidates []htmlSearchCandidate, rawRows int) error {
	if len(candidates) != 0 || rawRows != 0 {
		return nil
	}
	text := strings.ToLower(htmlText(document))
	for _, marker := range []string{"no results", "nothing found", "0 torrents found"} {
		if strings.Contains(text, marker) {
			return nil
		}
	}
	return errors.New("provider HTML layout is unsupported")
}

func htmlProviderPage(page, upstreamPageSize int) (int, int) {
	offset := (page - 1) * htmlProviderResultLimit
	return offset/upstreamPageSize + 1, offset % upstreamPageSize
}

func selectHTMLCandidates(candidates []htmlSearchCandidate, start int, upstreamHasMore bool) ([]htmlSearchCandidate, bool) {
	if start >= len(candidates) {
		return []htmlSearchCandidate{}, upstreamHasMore
	}
	end := min(start+htmlProviderResultLimit, len(candidates))
	more := end < len(candidates) || upstreamHasMore
	return candidates[start:end], more
}

func htmlPaginationHasNext(document *html.Node, currentPage int, pageFromHref func(string) (int, bool)) (bool, bool) {
	found := false
	hasNext := false
	walkHTML(document, func(node *html.Node) bool {
		if node.Type != html.ElementNode || node.Data != "a" {
			return true
		}
		href, _ := htmlAttr(node, "href")
		page, ok := pageFromHref(href)
		if !ok {
			return true
		}
		found = true
		if page > currentPage {
			hasNext = true
		}
		return !hasNext
	})
	return found, hasNext
}

func pathPageNumber(href, marker string) (int, bool) {
	parsed, err := url.Parse(href)
	if err != nil || !strings.Contains(parsed.Path, marker) {
		return 0, false
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) == 0 {
		return 0, false
	}
	page, err := strconv.Atoi(parts[len(parts)-1])
	return page, err == nil && page > 0
}

func queryPageNumber(href string) (int, bool) {
	parsed, err := url.Parse(href)
	if err != nil {
		return 0, false
	}
	page, err := strconv.Atoi(parsed.Query().Get("page"))
	return page, err == nil && page > 0
}
