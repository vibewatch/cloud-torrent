package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

const (
	maxSubscriptionRules      = 100
	maxSubscriptionGrabbed    = 200
	maxSubscriptionFeedBytes  = 2 << 20
	defaultSubscriptionMinInt = 60
)

type flexibleKeywords string

func (k *flexibleKeywords) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*k = ""
		return nil
	}
	if trimmed[0] == '[' {
		var list []string
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		var cleaned []string
		for _, item := range list {
			if item = strings.TrimSpace(item); item != "" {
				cleaned = append(cleaned, item)
			}
		}
		*k = flexibleKeywords(strings.Join(cleaned, ", "))
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return err
	}
	*k = flexibleKeywords(s)
	return nil
}

func boolPtr(v bool) *bool { return &v }

func isP2PProviderID(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "ed2k", "kad":
		return true
	default:
		return false
	}
}

type subscriptionRule struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Kind             string   `json:"kind"` // "rss" | "search"
	FeedURL          string   `json:"feedUrl,omitempty"`
	Query            string   `json:"query,omitempty"`
	Protocol         string   `json:"protocol,omitempty"` // "all" | "bt" | "p2p"
	Providers        []string `json:"providers,omitempty"`
	IncludeKeywords  string   `json:"includeKeywords,omitempty"`
	ExcludeKeywords  string   `json:"excludeKeywords,omitempty"`
	MinQuality       string   `json:"minQuality,omitempty"` // "any"|"720p"|"1080p"|"2160p"
	MinSizeMB        int64    `json:"minSizeMb,omitempty"`
	MaxSizeMB        int64    `json:"maxSizeMb,omitempty"`
	PreferChineseSub bool     `json:"preferChineseSub,omitempty"`
	Enabled          bool     `json:"enabled"`
	AutoDownload     *bool    `json:"autoDownload,omitempty"`
	IntervalMinutes  int      `json:"intervalMinutes,omitempty"`
	GrabbedHashes    []string `json:"grabbedHashes,omitempty"`
	LastRunAt        string   `json:"lastRunAt,omitempty"`
	LastMatchTitle   string   `json:"lastMatchTitle,omitempty"`
	LastMatchCount   int      `json:"lastMatchCount,omitempty"`
	LastError        string   `json:"lastError,omitempty"`
	CreatedAt        string   `json:"createdAt"`
	UpdatedAt        string   `json:"updatedAt"`
}

func (r subscriptionRule) autoDownloadEnabled() bool {
	return r.AutoDownload == nil || *r.AutoDownload
}

type subscriptionCandidate struct {
	Title       string
	Magnet      string
	ED2K        string
	TorrentURL  string
	SizeBytes   int64
	Quality     string
	Subtitles   string
	Seeders     int
	InfoHashKey string
}

type subscriptionRunOutcome struct {
	RuleID   string `json:"ruleId"`
	Name     string `json:"name"`
	Matched  int    `json:"matched"`
	Added    int    `json:"added"`
	LastHit  string `json:"lastHit,omitempty"`
	Error    string `json:"error,omitempty"`
}

func (s *Server) subscriptionsStatePath() string {
	dir := stateDirectory(s.ConfigPath)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "subscriptions.json")
}

func (s *Server) ensureSubscriptionsLoadedLocked() {
	if s.subscriptionsLoaded {
		return
	}
	s.subscriptionsLoaded = true
	s.subscriptions = make(map[string]subscriptionRule)
	p := s.subscriptionsStatePath()
	if p == "" {
		return
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("Load subscriptions state: %v", err)
		}
		return
	}
	var saved struct {
		Items []subscriptionRule `json:"items"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		log.Printf("Decode subscriptions state: %v", err)
		return
	}
	for _, rule := range saved.Items {
		if rule.ID != "" && (rule.Kind == "rss" || rule.Kind == "search") {
			if rule.AutoDownload == nil {
				rule.AutoDownload = boolPtr(true)
			}
			if rule.Kind == "search" && rule.Protocol == "" {
				rule.Protocol = "all"
			}
			s.subscriptions[rule.ID] = rule
		}
	}
}

func (s *Server) sortedSubscriptionsLocked() []subscriptionRule {
	items := make([]subscriptionRule, 0, len(s.subscriptions))
	for _, r := range s.subscriptions {
		items = append(items, r)
	}
	slices.SortStableFunc(items, func(a, b subscriptionRule) int {
		if a.UpdatedAt != b.UpdatedAt {
			return cmp.Compare(b.UpdatedAt, a.UpdatedAt)
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return items
}

func (s *Server) saveSubscriptionsLocked() error {
	p := s.subscriptionsStatePath()
	if p == "" {
		return nil
	}
	data, err := json.MarshalIndent(struct {
		Version int                `json:"version"`
		Items   []subscriptionRule `json:"items"`
	}{
		Version: 1,
		Items:   s.sortedSubscriptionsLocked(),
	}, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicStateFile(p, data)
}

func newSubscriptionID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "sub_" + hex.EncodeToString(b[:])
}

func validateSubscriptionFeedURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 512 {
		return "", errors.New("feedUrl must be a non-empty http:// or https:// URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("feedUrl must be a valid http:// or https:// URL")
	}
	if u.User != nil {
		return "", errors.New("feedUrl must not contain embedded credentials")
	}
	return u.String(), nil
}

func (s *Server) serveSubscriptions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.subscriptionsMu.Lock()
		s.ensureSubscriptionsLoadedLocked()
		items := s.sortedSubscriptionsLocked()
		s.subscriptionsMu.Unlock()
		writeJSONResponse(w, http.StatusOK, map[string]any{"items": items})

	case http.MethodPost:
		if !s.enforceAdminProfile(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		defer r.Body.Close()
		var req struct {
			ID               string           `json:"id"`
			Name             string           `json:"name"`
			Kind             string           `json:"kind"`
			FeedURL          string           `json:"feedUrl"`
			URL              string           `json:"url"`
			Query            string           `json:"query"`
			Protocol         string           `json:"protocol"`
			Providers        []string         `json:"providers"`
			IncludeKeywords  flexibleKeywords `json:"includeKeywords"`
			ExcludeKeywords  flexibleKeywords `json:"excludeKeywords"`
			MinQuality       string           `json:"minQuality"`
			MinSizeMB        int64            `json:"minSizeMb"`
			MaxSizeMB        int64            `json:"maxSizeMb"`
			PreferChineseSub bool             `json:"preferChineseSub"`
			Enabled          *bool            `json:"enabled"`
			AutoDownload     *bool            `json:"autoDownload"`
			IntervalMinutes  int              `json:"intervalMinutes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid subscription JSON", http.StatusBadRequest)
			return
		}
		kind := strings.ToLower(strings.TrimSpace(req.Kind))
		if kind != "rss" && kind != "search" {
			http.Error(w, "kind must be 'rss' or 'search'", http.StatusBadRequest)
			return
		}
		name := boundedSearchValue(strings.TrimSpace(req.Name), 120)
		if name == "" {
			http.Error(w, "name is required", http.StatusBadRequest)
			return
		}
		var feedURL, query, protocol string
		if kind == "rss" {
			var err error
			feedURL, err = validateSubscriptionFeedURL(cmp.Or(req.FeedURL, req.URL))
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		} else {
			query = boundedSearchValue(strings.TrimSpace(req.Query), 160)
			if len([]rune(query)) < 2 {
				http.Error(w, "query must be at least 2 characters", http.StatusBadRequest)
				return
			}
			protocol = strings.ToLower(strings.TrimSpace(req.Protocol))
			switch protocol {
			case "", "all":
				protocol = "all"
			case "bt", "p2p":
			default:
				http.Error(w, "protocol must be all, bt, or p2p", http.StatusBadRequest)
				return
			}
		}
		minQuality := normalizeWatchlistQuality(cmp.Or(req.MinQuality, "any"))
		if minQuality == "" {
			http.Error(w, "minQuality must be any, 720p, 1080p, or 2160p", http.StatusBadRequest)
			return
		}
		if req.MinSizeMB < 0 || req.MaxSizeMB < 0 || (req.MaxSizeMB > 0 && req.MinSizeMB > req.MaxSizeMB) {
			http.Error(w, "invalid minSizeMb / maxSizeMb range", http.StatusBadRequest)
			return
		}
		interval := req.IntervalMinutes
		if interval <= 0 {
			interval = defaultSubscriptionMinInt
		}
		interval = min(max(interval, 15), 1440)
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		autoDownload := true
		if req.AutoDownload != nil {
			autoDownload = *req.AutoDownload
		}
		var providers []string
		for _, p := range req.Providers {
			if p = strings.TrimSpace(p); p != "" && len(providers) < 16 {
				providers = append(providers, p)
			}
		}

		now := time.Now().UTC().Format(time.RFC3339)
		s.subscriptionsMu.Lock()
		s.ensureSubscriptionsLoadedLocked()
		id := strings.TrimSpace(req.ID)
		prev, existed := s.subscriptions[id]
		if !existed {
			if len(s.subscriptions) >= maxSubscriptionRules {
				s.subscriptionsMu.Unlock()
				http.Error(w, "Maximum number of subscription rules reached", http.StatusBadRequest)
				return
			}
			id = newSubscriptionID()
		}
		rule := subscriptionRule{
			ID:               id,
			Name:             name,
			Kind:             kind,
			FeedURL:          feedURL,
			Query:            query,
			Protocol:         protocol,
			Providers:        providers,
			IncludeKeywords:  boundedSearchValue(strings.TrimSpace(string(req.IncludeKeywords)), 240),
			ExcludeKeywords:  boundedSearchValue(strings.TrimSpace(string(req.ExcludeKeywords)), 240),
			MinQuality:       minQuality,
			MinSizeMB:        req.MinSizeMB,
			MaxSizeMB:        req.MaxSizeMB,
			PreferChineseSub: req.PreferChineseSub,
			Enabled:          enabled,
			AutoDownload:     boolPtr(autoDownload),
			IntervalMinutes:  interval,
			GrabbedHashes:    prev.GrabbedHashes,
			LastRunAt:        prev.LastRunAt,
			LastMatchTitle:   prev.LastMatchTitle,
			LastMatchCount:   prev.LastMatchCount,
			LastError:        prev.LastError,
			CreatedAt:        cmp.Or(prev.CreatedAt, now),
			UpdatedAt:        now,
		}
		s.subscriptions[id] = rule
		if err := s.saveSubscriptionsLocked(); err != nil {
			if existed {
				s.subscriptions[id] = prev
			} else {
				delete(s.subscriptions, id)
			}
			s.subscriptionsMu.Unlock()
			http.Error(w, "Unable to save subscription", http.StatusInternalServerError)
			return
		}
		s.subscriptionsMu.Unlock()
		writeJSONResponse(w, http.StatusOK, rule)

	case http.MethodDelete:
		if !s.enforceAdminProfile(w, r) {
			return
		}
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			http.Error(w, "Missing id", http.StatusBadRequest)
			return
		}
		s.subscriptionsMu.Lock()
		s.ensureSubscriptionsLoadedLocked()
		prev, ok := s.subscriptions[id]
		if !ok {
			s.subscriptionsMu.Unlock()
			http.NotFound(w, r)
			return
		}
		delete(s.subscriptions, id)
		if err := s.saveSubscriptionsLocked(); err != nil {
			s.subscriptions[id] = prev
			s.subscriptionsMu.Unlock()
			http.Error(w, "Unable to delete subscription", http.StatusInternalServerError)
			return
		}
		s.subscriptionsMu.Unlock()
		w.WriteHeader(http.StatusNoContent)

	default:
		methodError(w, "GET, POST, DELETE")
	}
}

func (s *Server) serveSubscriptionsRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	if !s.enforceAdminProfile(w, r) {
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()

	s.subscriptionsMu.Lock()
	s.ensureSubscriptionsLoadedLocked()
	var targets []subscriptionRule
	if id := strings.TrimSpace(req.ID); id != "" {
		rule, ok := s.subscriptions[id]
		if !ok {
			s.subscriptionsMu.Unlock()
			http.NotFound(w, r)
			return
		}
		targets = []subscriptionRule{rule}
	} else {
		for _, rule := range s.sortedSubscriptionsLocked() {
			if rule.Enabled {
				targets = append(targets, rule)
			}
		}
	}
	s.subscriptionsMu.Unlock()

	outcomes := make([]subscriptionRunOutcome, 0, len(targets))
	totalMatched := 0
	totalAdded := 0
	for _, rule := range targets {
		outcome := s.evaluateSubscriptionRule(ctx, rule)
		totalMatched += outcome.Matched
		totalAdded += outcome.Added
		outcomes = append(outcomes, outcome)
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"checked": len(outcomes),
		"matched": totalMatched,
		"added":   totalAdded,
		"results": outcomes,
	})
}

func (s *Server) runSubscriptionsWorker(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runDueSubscriptions(ctx)
		}
	}
}

func (s *Server) runDueSubscriptions(ctx context.Context) {
	now := time.Now().UTC()
	s.subscriptionsMu.Lock()
	s.ensureSubscriptionsLoadedLocked()
	var due []subscriptionRule
	for _, rule := range s.sortedSubscriptionsLocked() {
		if !rule.Enabled {
			continue
		}
		interval := time.Duration(max(rule.IntervalMinutes, 15)) * time.Minute
		if rule.LastRunAt != "" {
			if parsed, err := time.Parse(time.RFC3339, rule.LastRunAt); err == nil && now.Sub(parsed) < interval {
				continue
			}
		}
		due = append(due, rule)
	}
	s.subscriptionsMu.Unlock()

	for _, rule := range due {
		if ctx.Err() != nil {
			return
		}
		runCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		_ = s.evaluateSubscriptionRule(runCtx, rule)
		cancel()
	}
}

func parseKeywordsList(raw string) []string {
	parts := strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '\n'
	})
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func candidateMatchesRule(c subscriptionCandidate, rule subscriptionRule) bool {
	lowerTitle := strings.ToLower(c.Title)
	for _, inc := range parseKeywordsList(rule.IncludeKeywords) {
		if !strings.Contains(lowerTitle, inc) {
			return false
		}
	}
	for _, exc := range parseKeywordsList(rule.ExcludeKeywords) {
		if strings.Contains(lowerTitle, exc) {
			return false
		}
	}
	if minRank := releaseQualityRank(rule.MinQuality); minRank > 0 {
		if releaseQualityRank(c.Quality) < minRank {
			return false
		}
	}
	if rule.MinSizeMB > 0 && c.SizeBytes > 0 && c.SizeBytes < rule.MinSizeMB*(1<<20) {
		return false
	}
	if rule.MaxSizeMB > 0 && c.SizeBytes > 0 && c.SizeBytes > rule.MaxSizeMB*(1<<20) {
		return false
	}
	if rule.PreferChineseSub && !hasChineseSubLabel(c.Subtitles) {
		return false
	}
	return true
}

func subscriptionCandidateKey(c subscriptionCandidate) string {
	raw := cmp.Or(strings.TrimSpace(c.InfoHashKey), strings.TrimSpace(c.Magnet), strings.TrimSpace(c.ED2K), strings.TrimSpace(c.TorrentURL), strings.TrimSpace(c.Title))
	sum := sha256.Sum256([]byte(strings.ToLower(raw)))
	return hex.EncodeToString(sum[:12])
}

func (s *Server) evaluateSubscriptionRule(ctx context.Context, rule subscriptionRule) subscriptionRunOutcome {
	outcome := subscriptionRunOutcome{RuleID: rule.ID, Name: rule.Name}
	var candidates []subscriptionCandidate
	var err error
	if rule.Kind == "rss" {
		candidates, err = s.fetchRSSSubscriptionCandidates(ctx, rule.FeedURL)
	} else {
		candidates, err = s.fetchSearchSubscriptionCandidates(ctx, rule.Query, rule.Protocol, rule.Providers)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if err != nil {
		outcome.Error = err.Error()
		s.subscriptionsMu.Lock()
		if cur, ok := s.subscriptions[rule.ID]; ok {
			cur.LastRunAt = now
			cur.LastError = boundedSearchValue(err.Error(), 240)
			cur.UpdatedAt = now
			s.subscriptions[rule.ID] = cur
			_ = s.saveSubscriptionsLocked()
		}
		s.subscriptionsMu.Unlock()
		return outcome
	}

	grabbedSet := make(map[string]struct{}, len(rule.GrabbedHashes))
	for _, h := range rule.GrabbedHashes {
		grabbedSet[h] = struct{}{}
	}

	var newlyGrabbed []string
	var lastHit string
	autoDownload := rule.autoDownloadEnabled()
	for _, cand := range candidates {
		if !candidateMatchesRule(cand, rule) {
			continue
		}
		outcome.Matched++
		key := subscriptionCandidateKey(cand)
		if _, already := grabbedSet[key]; already {
			continue
		}
		if len(newlyGrabbed) >= 5 {
			break // Cap per-run grabs to avoid flooding the queue on a brand-new broad feed.
		}
		if autoDownload {
			if err := s.enqueueSubscriptionCandidate(ctx, cand); err != nil {
				log.Printf("[subscription] rule=%s enqueue %q failed: %v", rule.Name, cand.Title, err)
				continue
			}
			outcome.Added++
		}
		grabbedSet[key] = struct{}{}
		newlyGrabbed = append(newlyGrabbed, key)
		lastHit = cand.Title
		s.notifyWatchlistMatch("subscription_match", rule.Name, cand.Title)
	}
	outcome.LastHit = lastHit

	s.subscriptionsMu.Lock()
	if cur, ok := s.subscriptions[rule.ID]; ok {
		cur.LastRunAt = now
		cur.LastError = ""
		cur.LastMatchCount = outcome.Matched
		if lastHit != "" {
			cur.LastMatchTitle = boundedSearchValue(lastHit, 160)
		}
		if len(newlyGrabbed) > 0 {
			cur.GrabbedHashes = append(cur.GrabbedHashes, newlyGrabbed...)
			if len(cur.GrabbedHashes) > maxSubscriptionGrabbed {
				cur.GrabbedHashes = cur.GrabbedHashes[len(cur.GrabbedHashes)-maxSubscriptionGrabbed:]
			}
		}
		cur.UpdatedAt = now
		s.subscriptions[rule.ID] = cur
		_ = s.saveSubscriptionsLocked()
	}
	s.subscriptionsMu.Unlock()
	return outcome
}

func (s *Server) enqueueSubscriptionCandidate(ctx context.Context, cand subscriptionCandidate) error {
	if s.engine == nil {
		return errors.New("engine not ready")
	}
	if cand.Magnet != "" {
		return s.engine.NewMagnet(cand.Magnet)
	}
	if cand.ED2K != "" {
		_, err := s.engine.NewED2K(cand.ED2K)
		return err
	}
	if cand.TorrentURL != "" {
		return s.addRemoteTorrentURL(ctx, cand.TorrentURL)
	}
	return errors.New("candidate has no downloadable URI")
}

func (s *Server) addRemoteTorrentURL(ctx context.Context, rawURL string) error {
	cleanURL, err := validateSubscriptionFeedURL(rawURL)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cleanURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "CloudTorrent-RSS/1.0")
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d fetching torrent", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRequestBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxRequestBytes {
		return errors.New("remote torrent exceeds max size")
	}
	mi, err := metainfo.Load(bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("invalid torrent metadata: %w", err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		return err
	}
	return s.engine.NewTorrent(spec)
}

func (s *Server) fetchRSSSubscriptionCandidates(ctx context.Context, feedURL string) ([]subscriptionCandidate, error) {
	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "CloudTorrent-RSS/1.0")
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml;q=0.9, */*;q=0.8")
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("RSS feed returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxSubscriptionFeedBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxSubscriptionFeedBytes {
		return nil, errors.New("RSS feed exceeds 2 MiB limit")
	}
	return parseSubscriptionFeedXML(raw)
}

func parseSubscriptionFeedXML(raw []byte) ([]subscriptionCandidate, error) {
	type rssEnclosure struct {
		URL    string `xml:"url,attr"`
		Length int64  `xml:"length,attr"`
		Type   string `xml:"type,attr"`
	}
	type torznabAttr struct {
		Name  string `xml:"name,attr"`
		Value string `xml:"value,attr"`
	}
	type rssItem struct {
		Title      string         `xml:"title"`
		Link       string         `xml:"link"`
		GUID       string         `xml:"guid"`
		MagnetURI  string         `xml:"magnetURI"`
		InfoHash   string         `xml:"infoHash"`
		Size       int64          `xml:"size"`
		Enclosures []rssEnclosure `xml:"enclosure"`
		Attrs      []torznabAttr  `xml:"attr"`
	}
	type rssDoc struct {
		Items []rssItem `xml:"channel>item"`
	}
	type atomLink struct {
		Href string `xml:"href,attr"`
		Rel  string `xml:"rel,attr"`
	}
	type atomEntry struct {
		Title string     `xml:"title"`
		ID    string     `xml:"id"`
		Links []atomLink `xml:"link"`
	}
	type atomDoc struct {
		Entries []atomEntry `xml:"entry"`
	}

	var out []subscriptionCandidate
	var rss rssDoc
	if err := xml.Unmarshal(raw, &rss); err == nil && len(rss.Items) > 0 {
		for _, it := range rss.Items {
			title := strings.TrimSpace(it.Title)
			if title == "" {
				continue
			}
			c := subscriptionCandidate{Title: title, SizeBytes: max(it.Size, 0)}
			if it.InfoHash != "" {
				c.InfoHashKey = strings.TrimSpace(it.InfoHash)
			}
			assignLink := func(href string) {
				href = strings.TrimSpace(href)
				if href == "" {
					return
				}
				lower := strings.ToLower(href)
				switch {
				case strings.HasPrefix(lower, "magnet:?"):
					if c.Magnet == "" {
						c.Magnet = href
					}
				case strings.HasPrefix(lower, "ed2k://"):
					if c.ED2K == "" {
						c.ED2K = href
					}
				case strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"):
					if c.TorrentURL == "" {
						c.TorrentURL = href
					}
				}
			}
			assignLink(it.MagnetURI)
			for _, enc := range it.Enclosures {
				if enc.Length > 0 && c.SizeBytes == 0 {
					c.SizeBytes = enc.Length
				}
				assignLink(enc.URL)
			}
			for _, attr := range it.Attrs {
				switch strings.ToLower(attr.Name) {
				case "magneturl":
					assignLink(attr.Value)
				case "infohash":
					if c.InfoHashKey == "" {
						c.InfoHashKey = strings.TrimSpace(attr.Value)
					}
				case "size":
					if n, err := strconv.ParseInt(strings.TrimSpace(attr.Value), 10, 64); err == nil && n > 0 && c.SizeBytes == 0 {
						c.SizeBytes = n
					}
				case "seeders":
					if n, err := strconv.Atoi(strings.TrimSpace(attr.Value)); err == nil {
						c.Seeders = n
					}
				}
			}
			assignLink(it.Link)
			if c.Magnet == "" && c.ED2K == "" && c.TorrentURL == "" {
				continue
			}
			enriched := enrichMovieTorrent(movieTorrent{Name: c.Title})
			c.Quality = enriched.Quality
			c.Subtitles = enriched.Subtitles
			out = append(out, c)
		}
		return out, nil
	}

	var atom atomDoc
	if err := xml.Unmarshal(raw, &atom); err == nil && len(atom.Entries) > 0 {
		for _, entry := range atom.Entries {
			title := strings.TrimSpace(entry.Title)
			if title == "" {
				continue
			}
			c := subscriptionCandidate{Title: title, InfoHashKey: strings.TrimSpace(entry.ID)}
			for _, l := range entry.Links {
				href := strings.TrimSpace(l.Href)
				lower := strings.ToLower(href)
				switch {
				case strings.HasPrefix(lower, "magnet:?"):
					if c.Magnet == "" {
						c.Magnet = href
					}
				case strings.HasPrefix(lower, "ed2k://"):
					if c.ED2K == "" {
						c.ED2K = href
					}
				case (strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")) && (l.Rel == "enclosure" || strings.HasSuffix(lower, ".torrent")):
					if c.TorrentURL == "" {
						c.TorrentURL = href
					}
				}
			}
			if c.Magnet == "" && c.ED2K == "" && c.TorrentURL == "" {
				continue
			}
			enriched := enrichMovieTorrent(movieTorrent{Name: c.Title})
			c.Quality = enriched.Quality
			c.Subtitles = enriched.Subtitles
			out = append(out, c)
		}
		return out, nil
	}
	return nil, errors.New("unsupported or empty RSS/Atom feed")
}

func (s *Server) fetchSearchSubscriptionCandidates(ctx context.Context, query, protocol string, providerFilter []string) ([]subscriptionCandidate, error) {
	allProviders := s.searchProviders()
	var selected []searchProvider
	if len(providerFilter) > 0 {
		want := make(map[string]struct{}, len(providerFilter))
		for _, id := range providerFilter {
			want[strings.ToLower(strings.TrimSpace(id))] = struct{}{}
		}
		for _, p := range allProviders {
			if _, ok := want[strings.ToLower(p.id)]; ok {
				selected = append(selected, p)
			}
		}
	} else if proto := strings.ToLower(strings.TrimSpace(protocol)); proto == "p2p" || proto == "bt" {
		for _, p := range allProviders {
			if proto == "p2p" && isP2PProviderID(p.id) {
				selected = append(selected, p)
			} else if proto == "bt" && !isP2PProviderID(p.id) {
				selected = append(selected, p)
			}
		}
	}
	if len(selected) == 0 {
		selected = allProviders
	}

	searchCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	type res struct {
		items []searchResult
		err   error
	}
	ch := make(chan res, len(selected))
	for _, p := range selected {
		go func(prov searchProvider) {
			items, _, err := prov.search(searchCtx, query, 1)
			ch <- res{items: items, err: err}
		}(p)
	}
	var merged []searchResult
	successes := 0
	for range selected {
		r := <-ch
		if r.err == nil {
			successes++
			merged = append(merged, r.items...)
		}
	}
	if successes == 0 && len(merged) == 0 {
		return nil, errors.New("all search providers unavailable")
	}
	merged = deduplicateSearchResults(merged)
	out := make([]subscriptionCandidate, 0, len(merged))
	for _, item := range merged {
		if item.Magnet == "" && item.ED2K == "" && item.Torrent == "" {
			continue
		}
		enriched := enrichMovieTorrent(movieTorrent{Name: item.Name})
		seeders := 0
		if item.Seeders != nil {
			seeders = *item.Seeders
		}
		out = append(out, subscriptionCandidate{
			Title:       item.Name,
			Magnet:      item.Magnet,
			ED2K:        item.ED2K,
			TorrentURL:  item.Torrent,
			SizeBytes:   item.Size,
			Quality:     enriched.Quality,
			Subtitles:   enriched.Subtitles,
			Seeders:     seeders,
			InfoHashKey: item.infoHash,
		})
	}
	return out, nil
}
