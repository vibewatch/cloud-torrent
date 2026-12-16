package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"time"
)

const (
	defaultShareTTLSeconds     = 24 * 3600
	minShareTTLSeconds         = 60
	maxShareTTLSeconds         = 30 * 24 * 3600
	shareRateWindow            = time.Minute
	shareMaxRequestsPerMin     = 120
	shareInvalidWindow         = 5 * time.Minute
	shareMaxInvalidPerWindow   = 20
	shareViewLeaseWindow       = 10 * time.Minute
	shareRateMaxTrackedEntries = 4096
)

func (s *Server) allowShareRequest(ip string, now time.Time) (bool, int) {
	s.shareRateMu.Lock()
	defer s.shareRateMu.Unlock()
	if s.shareInvalidByIP != nil {
		invCutoff := now.Add(-shareInvalidWindow)
		inv := s.shareInvalidByIP[ip]
		keptInv := inv[:0]
		for _, ts := range inv {
			if ts.After(invCutoff) {
				keptInv = append(keptInv, ts)
			}
		}
		if len(keptInv) == 0 {
			delete(s.shareInvalidByIP, ip)
		} else {
			s.shareInvalidByIP[ip] = keptInv
			if len(keptInv) >= shareMaxInvalidPerWindow {
				retry := int(keptInv[0].Add(shareInvalidWindow).Sub(now).Seconds())
				if retry < 1 {
					retry = 1
				}
				return false, retry
			}
		}
	}
	if s.shareRateByIP == nil {
		s.shareRateByIP = make(map[string][]time.Time)
	}
	cutoff := now.Add(-shareRateWindow)
	if len(s.shareRateByIP) >= shareRateMaxTrackedEntries {
		for k, list := range s.shareRateByIP {
			if len(list) == 0 || !list[len(list)-1].After(cutoff) {
				delete(s.shareRateByIP, k)
			}
		}
	}
	entries := s.shareRateByIP[ip]
	kept := entries[:0]
	for _, ts := range entries {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= shareMaxRequestsPerMin {
		s.shareRateByIP[ip] = kept
		retry := int(kept[0].Add(shareRateWindow).Sub(now).Seconds())
		if retry < 1 {
			retry = 1
		}
		return false, retry
	}
	kept = append(kept, now)
	s.shareRateByIP[ip] = kept
	return true, 0
}

func (s *Server) recordShareInvalidToken(ip string, now time.Time) {
	s.shareRateMu.Lock()
	defer s.shareRateMu.Unlock()
	if s.shareInvalidByIP == nil {
		s.shareInvalidByIP = make(map[string][]time.Time)
	}
	cutoff := now.Add(-shareInvalidWindow)
	if len(s.shareInvalidByIP) >= shareRateMaxTrackedEntries {
		for k, list := range s.shareInvalidByIP {
			if len(list) == 0 || !list[len(list)-1].After(cutoff) {
				delete(s.shareInvalidByIP, k)
			}
		}
	}
	entries := s.shareInvalidByIP[ip]
	kept := entries[:0]
	for _, ts := range entries {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	s.shareInvalidByIP[ip] = kept
}

func (s *Server) lookupShareForStream(token, ip, rangeHeader string, now time.Time) (mediaShareLink, bool) {
	token = strings.TrimSpace(token)
	if len(token) < 16 {
		return mediaShareLink{}, false
	}
	nowUnix := now.Unix()
	s.shareLinksMu.Lock()
	defer s.shareLinksMu.Unlock()
	s.ensureShareLinksLoadedLocked()
	var matchedID string
	var matched mediaShareLink
	for id, item := range s.shareLinks {
		if len(item.Token) == len(token) && subtle.ConstantTimeCompare([]byte(item.Token), []byte(token)) == 1 {
			matchedID = id
			matched = item
			break
		}
	}
	if matchedID == "" || matched.isExpired(nowUnix) {
		return mediaShareLink{}, false
	}
	isStartRange := rangeHeader == "" || strings.HasPrefix(rangeHeader, "bytes=0-")
	leaseKey := matchedID + "|" + ip

	s.shareRateMu.Lock()
	if s.shareViewLeases == nil {
		s.shareViewLeases = make(map[string]time.Time)
	}
	leaseExp, hasLease := s.shareViewLeases[leaseKey]
	if hasLease && !leaseExp.After(now) {
		delete(s.shareViewLeases, leaseKey)
		hasLease = false
	}
	// Count every byte-0/full download AND any non-zero Range request from a client
	// without an active playback lease, closing the Range: bytes=1- MaxViews bypass.
	shouldCount := isStartRange || !hasLease
	if shouldCount {
		if len(s.shareViewLeases) >= shareRateMaxTrackedEntries {
			for k, exp := range s.shareViewLeases {
				if !exp.After(now) {
					delete(s.shareViewLeases, k)
				}
			}
		}
		s.shareViewLeases[leaseKey] = now.Add(shareViewLeaseWindow)
	}
	s.shareRateMu.Unlock()

	if shouldCount {
		matched.Views++
		s.shareLinks[matchedID] = matched
		_ = s.saveShareLinksLocked()
	}
	return matched, true
}

type mediaShareLink struct {
	ID        string `json:"id"`
	Token     string `json:"token"`
	ItemID    string `json:"itemId"`
	Title     string `json:"title"`
	FileName  string `json:"fileName"`
	CreatedBy string `json:"createdBy,omitempty"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
	MaxViews  int    `json:"maxViews,omitempty"`
	Views     int    `json:"views"`
	Revoked   bool   `json:"revoked,omitempty"`
}

func (l mediaShareLink) isExpired(now int64) bool {
	return l.Revoked || (l.ExpiresAt > 0 && now >= l.ExpiresAt) || (l.MaxViews > 0 && l.Views >= l.MaxViews)
}

func (s *Server) shareLinksPath() string {
	return s.stateFilePath("share_links.json")
}

func (s *Server) ensureShareLinksLoadedLocked() {
	if s.shareLinksLoaded {
		return
	}
	s.shareLinksLoaded = true
	s.shareLinks = make(map[string]mediaShareLink)
	p := s.shareLinksPath()
	if p == "" {
		return
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var list []mediaShareLink
	if err := json.Unmarshal(data, &list); err != nil {
		return
	}
	now := time.Now().Unix()
	for _, item := range list {
		if item.ID != "" && item.Token != "" && !item.isExpired(now) {
			s.shareLinks[item.ID] = item
		}
	}
}

func (s *Server) saveShareLinksLocked() error {
	p := s.shareLinksPath()
	if p == "" {
		return nil
	}
	now := time.Now().Unix()
	list := make([]mediaShareLink, 0, len(s.shareLinks))
	for id, item := range s.shareLinks {
		if item.isExpired(now) {
			delete(s.shareLinks, id)
			continue
		}
		list = append(list, item)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt > list[j].CreatedAt })
	return writeAtomicStateJSON(p, list)
}

func randomShareSecret(byteLen int) (string, error) {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (s *Server) createMediaShareLink(itemID string, ttlSeconds int64, maxViews int) (mediaShareLink, error) {
	if s.mediaLibrary == nil {
		return mediaShareLink{}, errors.New("media library is unavailable")
	}
	item, ok := s.mediaLibrary.playbackItem(strings.TrimSpace(itemID))
	if !ok {
		return mediaShareLink{}, os.ErrNotExist
	}
	if ttlSeconds <= 0 {
		ttlSeconds = defaultShareTTLSeconds
	}
	if ttlSeconds < minShareTTLSeconds {
		ttlSeconds = minShareTTLSeconds
	}
	if ttlSeconds > maxShareTTLSeconds {
		ttlSeconds = maxShareTTLSeconds
	}
	if maxViews < 0 {
		maxViews = 0
	}
	id, err := randomShareSecret(9)
	if err != nil {
		return mediaShareLink{}, err
	}
	token, err := randomShareSecret(24)
	if err != nil {
		return mediaShareLink{}, err
	}
	now := time.Now().Unix()
	title := strings.TrimSpace(item.LibraryTitle)
	if title == "" {
		title = strings.TrimSpace(item.Catalog.Name)
	}
	if title == "" {
		title = path.Base(item.Path)
	}
	link := mediaShareLink{
		ID:        id,
		Token:     token,
		ItemID:    item.ID,
		Title:     title,
		FileName:  path.Base(item.Path),
		CreatedAt: now,
		ExpiresAt: now + ttlSeconds,
		MaxViews:  maxViews,
		Views:     0,
	}
	s.shareLinksMu.Lock()
	defer s.shareLinksMu.Unlock()
	s.ensureShareLinksLoadedLocked()
	s.shareLinks[link.ID] = link
	if err := s.saveShareLinksLocked(); err != nil {
		return mediaShareLink{}, err
	}
	return link, nil
}

func (s *Server) lookupShareByToken(token string, countView bool) (mediaShareLink, bool) {
	token = strings.TrimSpace(token)
	if len(token) < 16 {
		return mediaShareLink{}, false
	}
	now := time.Now().Unix()
	s.shareLinksMu.Lock()
	defer s.shareLinksMu.Unlock()
	s.ensureShareLinksLoadedLocked()
	var matchedID string
	var matched mediaShareLink
	for id, item := range s.shareLinks {
		if len(item.Token) == len(token) && subtle.ConstantTimeCompare([]byte(item.Token), []byte(token)) == 1 {
			matchedID = id
			matched = item
			break
		}
	}
	if matchedID == "" || matched.isExpired(now) {
		return mediaShareLink{}, false
	}
	if countView {
		matched.Views++
		s.shareLinks[matchedID] = matched
		_ = s.saveShareLinksLocked()
	}
	return matched, true
}

func (s *Server) serveMediaShareAPI(w http.ResponseWriter, r *http.Request, sub string) {
	switch {
	case sub == "" || sub == "share":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		if !s.enforceCapability(w, r, capMediaShare) {
			return
		}
		var req struct {
			ItemID     string `json:"itemId"`
			TTLSeconds int64  `json:"ttlSeconds"`
			MaxViews   int    `json:"maxViews"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
			return
		}
		link, err := s.createMediaShareLink(req.ItemID, req.TTLSeconds, req.MaxViews)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				http.Error(w, "Media item not found", http.StatusNotFound)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if owner := s.effectivePrincipal(r).UserID; owner != "" {
			s.shareLinksMu.Lock()
			if stored, exists := s.shareLinks[link.ID]; exists {
				stored.CreatedBy = owner
				s.shareLinks[link.ID] = stored
				link = stored
				_ = s.saveShareLinksLocked()
			}
			s.shareLinksMu.Unlock()
		}
		writeJSON(w, map[string]any{
			"share":      link,
			"sharePath":  "/share/" + link.Token,
			"streamPath": "/api/share/" + link.Token + "/stream",
		})
	case sub == "shares":
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		p := s.effectivePrincipal(r)
		filterItem := strings.TrimSpace(r.URL.Query().Get("itemId"))
		now := time.Now().Unix()
		s.shareLinksMu.Lock()
		s.ensureShareLinksLoadedLocked()
		items := make([]mediaShareLink, 0, len(s.shareLinks))
		for _, item := range s.shareLinks {
			if item.isExpired(now) {
				continue
			}
			if !p.isAdmin() && item.CreatedBy != p.UserID {
				continue
			}
			if filterItem != "" && item.ItemID != filterItem {
				continue
			}
			items = append(items, item)
		}
		s.shareLinksMu.Unlock()
		sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt > items[j].CreatedAt })
		writeJSON(w, map[string]any{"items": items})
	case strings.HasPrefix(sub, "shares/"):
		if r.Method != http.MethodDelete {
			methodError(w, "DELETE")
			return
		}
		if !s.enforceCapability(w, r, capMediaShare) {
			return
		}
		p := s.effectivePrincipal(r)
		id := strings.TrimPrefix(sub, "shares/")
		s.shareLinksMu.Lock()
		s.ensureShareLinksLoadedLocked()
		existing, ok := s.shareLinks[id]
		if !ok {
			s.shareLinksMu.Unlock()
			http.NotFound(w, r)
			return
		}
		if !p.isAdmin() && existing.CreatedBy != p.UserID {
			s.shareLinksMu.Unlock()
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		delete(s.shareLinks, id)
		_ = s.saveShareLinksLocked()
		s.shareLinksMu.Unlock()
		writeJSON(w, map[string]any{"deleted": id})
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) servePublicSharePage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	now := time.Now()
	ip := s.clientIP(r)
	if ok, retryAfter := s.allowShareRequest(ip, now); !ok {
		w.Header().Set("Retry-After", fmt.Sprintf("%d", retryAfter))
		http.Error(w, "Too many share link requests; try again later", http.StatusTooManyRequests)
		return
	}
	token := strings.Trim(strings.TrimPrefix(r.URL.Path, "/share/"), "/")
	if token == "" || strings.Contains(token, "/") {
		http.NotFound(w, r)
		return
	}
	link, ok := s.lookupShareByToken(token, false)
	if !ok {
		s.recordShareInvalidToken(ip, now)
		http.Error(w, "This share link is invalid or has expired.", http.StatusNotFound)
		return
	}
	var sidecars []sidecarSubtitle
	if s.mediaLibrary != nil {
		if item, found := s.mediaLibrary.playbackItem(link.ItemID); found {
			s.opMu.Lock()
			if s.mediaFileReady(item.DownloadDirectory, item.Path) {
				sidecars = discoverSidecarSubtitles(item.DownloadDirectory, item.Path)
			}
			s.opMu.Unlock()
		}
	}
	var tracks strings.Builder
	for i, sc := range sidecars {
		def := ""
		if i == 0 {
			def = " default"
		}
		lang := sc.Language
		if lang == "" {
			lang = "en"
		}
		label := sc.Label
		if label == "" {
			label = path.Base(sc.ID)
		}
		tracks.WriteString(fmt.Sprintf(
			`<track kind="subtitles" srclang="%s" label="%s" src="/api/share/%s/sidecar?name=%s"%s>`,
			html.EscapeString(lang),
			html.EscapeString(label),
			html.EscapeString(link.Token),
			url.QueryEscape(path.Base(sc.ID)),
			def,
		))
	}
	expiresText := time.Unix(link.ExpiresAt, 0).UTC().Format("2006-01-02 15:04 UTC")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s · Cloud Torrent Share</title>
<style>
  *{box-sizing:border-box}
  body{margin:0;background:#0a0b0f;color:#f3f4f6;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;min-height:100vh;display:flex;flex-direction:column}
  header{padding:14px 20px;display:flex;align-items:center;justify-content:space-between;gap:12px;border-bottom:1px solid rgba(255,255,255,.08);background:#11131b}
  .title{font-size:16px;font-weight:700;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
  .meta{font-size:12px;color:#9ca3af;white-space:nowrap}
  main{flex:1;display:flex;align-items:center;justify-content:center;padding:16px}
  video{width:100%%;max-width:1280px;max-height:78vh;background:#000;border-radius:12px;box-shadow:0 20px 60px rgba(0,0,0,.6)}
  footer{padding:12px 20px;display:flex;align-items:center;justify-content:space-between;gap:12px;font-size:12.5px;color:#9ca3af;border-top:1px solid rgba(255,255,255,.08)}
  a.btn{color:#fff;background:#e50914;text-decoration:none;padding:7px 14px;border-radius:8px;font-weight:600}
</style>
</head>
<body>
  <header>
    <div class="title">%s</div>
    <div class="meta">Expires %s</div>
  </header>
  <main>
    <video controls playsinline preload="metadata" src="/api/share/%s/stream">%s</video>
  </main>
  <footer>
    <span>%s</span>
    <a class="btn" href="/api/share/%s/stream" download="%s">Download</a>
  </footer>
</body>
</html>`,
		html.EscapeString(link.Title),
		html.EscapeString(link.Title),
		html.EscapeString(expiresText),
		html.EscapeString(link.Token),
		tracks.String(),
		html.EscapeString(link.FileName),
		html.EscapeString(link.Token),
		html.EscapeString(link.FileName),
	)
}

func (s *Server) servePublicShareAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodError(w, "GET, HEAD")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	now := time.Now()
	ip := s.clientIP(r)
	if ok, retryAfter := s.allowShareRequest(ip, now); !ok {
		w.Header().Set("Retry-After", fmt.Sprintf("%d", retryAfter))
		http.Error(w, "Too many share link requests; try again later", http.StatusTooManyRequests)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/share/")
	token, action, ok := strings.Cut(rest, "/")
	if !ok || token == "" {
		http.NotFound(w, r)
		return
	}
	var link mediaShareLink
	var valid bool
	if action == "stream" && r.Method == http.MethodGet {
		link, valid = s.lookupShareForStream(token, ip, r.Header.Get("Range"), now)
	} else {
		link, valid = s.lookupShareByToken(token, false)
	}
	if !valid {
		s.recordShareInvalidToken(ip, now)
		http.Error(w, "Share link expired or invalid", http.StatusNotFound)
		return
	}
	switch action {
	case "info":
		var size int64
		var sidecars []sidecarSubtitle
		if s.mediaLibrary != nil {
			if item, found := s.mediaLibrary.playbackItem(link.ItemID); found {
				size = item.Size
				s.opMu.Lock()
				if s.mediaFileReady(item.DownloadDirectory, item.Path) {
					sidecars = discoverSidecarSubtitles(item.DownloadDirectory, item.Path)
				}
				s.opMu.Unlock()
			}
		}
		publicSubs := make([]map[string]string, 0, len(sidecars))
		for _, sc := range sidecars {
			publicSubs = append(publicSubs, map[string]string{
				"name":     path.Base(sc.ID),
				"label":    sc.Label,
				"language": sc.Language,
				"format":   sc.Format,
			})
		}
		writeJSON(w, map[string]any{
			"title":     link.Title,
			"fileName":  link.FileName,
			"size":      size,
			"expiresAt": link.ExpiresAt,
			"sidecars":  publicSubs,
		})
	case "stream":
		s.serveDownload(w, r, "", link.ItemID)
	case "sidecar":
		wantName := strings.TrimSpace(r.URL.Query().Get("name"))
		if wantName == "" || strings.ContainsAny(wantName, `/\`) {
			http.Error(w, "Invalid subtitle name", http.StatusBadRequest)
			return
		}
		if s.mediaLibrary == nil {
			http.NotFound(w, r)
			return
		}
		item, found := s.mediaLibrary.playbackItem(link.ItemID)
		if !found {
			http.NotFound(w, r)
			return
		}
		s.opMu.Lock()
		sidecars := discoverSidecarSubtitles(item.DownloadDirectory, item.Path)
		s.opMu.Unlock()
		var matched *sidecarSubtitle
		for i := range sidecars {
			if path.Base(sidecars[i].ID) == wantName {
				matched = &sidecars[i]
				break
			}
		}
		if matched == nil {
			http.NotFound(w, r)
			return
		}
		payload, contentType, _, err := readSidecarSubtitle(item.DownloadDirectory, item.Path, matched.ID)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		if r.Method != http.MethodHead {
			_, _ = w.Write(payload)
		}
	default:
		http.NotFound(w, r)
	}
}
