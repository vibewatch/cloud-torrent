package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	pairingCodeTTL         = 60 * time.Second
	pairingCodeMaxPending  = 64
	signedMediaDefaultTTL  = 6 * time.Hour
	signedMediaCastTTL     = 4 * time.Hour
	maxStoredAuthTokens    = 256
)

type authTokenRecord struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"` // "device" | "api" | "fleet" | "metrics"
	Name       string   `json:"name"`
	Prefix     string   `json:"prefix"`
	Hash       string   `json:"hash"`
	UserID     string   `json:"userId"`
	Username   string   `json:"username"`
	Role       string   `json:"role"`
	Scopes     []string `json:"scopes"`
	CreatedAt  int64    `json:"createdAt"`
	ExpiresAt  int64    `json:"expiresAt,omitempty"`
	LastUsedAt int64    `json:"lastUsedAt,omitempty"`
	LastIP     string   `json:"lastIp,omitempty"`
	Revoked    bool     `json:"revoked,omitempty"`
}

type publicAuthToken struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Name       string   `json:"name"`
	Prefix     string   `json:"prefix"`
	UserID     string   `json:"userId"`
	Username   string   `json:"username"`
	Role       string   `json:"role"`
	Scopes     []string `json:"scopes"`
	CreatedAt  int64    `json:"createdAt"`
	ExpiresAt  int64    `json:"expiresAt,omitempty"`
	LastUsedAt int64    `json:"lastUsedAt,omitempty"`
	LastIP     string   `json:"lastIp,omitempty"`
}

func (t authTokenRecord) toPublic() publicAuthToken {
	return publicAuthToken{
		ID:         t.ID,
		Kind:       t.Kind,
		Name:       t.Name,
		Prefix:     t.Prefix,
		UserID:     t.UserID,
		Username:   t.Username,
		Role:       t.Role,
		Scopes:     append([]string(nil), t.Scopes...),
		CreatedAt:  t.CreatedAt,
		ExpiresAt:  t.ExpiresAt,
		LastUsedAt: t.LastUsedAt,
		LastIP:     t.LastIP,
	}
}

type pendingDevicePairing struct {
	CodeHash  string
	UserID    string
	Username  string
	Role      string
	ExpiresAt time.Time
}

func (s *Server) tokensFilePath() string {
	return s.stateFilePath("tokens.json")
}

func (s *Server) ensureTokensLoadedLocked() {
	if s.tokensLoaded {
		return
	}
	s.tokensLoaded = true
	s.authTokens = make(map[string]authTokenRecord)
	p := s.tokensFilePath()
	if p == "" {
		return
	}
	var list []authTokenRecord
	if s.readEncryptedStateJSON(p, &list) == nil {
		for _, rec := range list {
			if rec.ID != "" && rec.Hash != "" && !rec.Revoked {
				s.authTokens[rec.ID] = rec
			}
		}
	}
}

func (s *Server) saveTokensLocked() error {
	p := s.tokensFilePath()
	if p == "" {
		return nil
	}
	now := time.Now().Unix()
	list := make([]authTokenRecord, 0, len(s.authTokens))
	for id, rec := range s.authTokens {
		if rec.Revoked || (rec.ExpiresAt > 0 && rec.ExpiresAt <= now) {
			delete(s.authTokens, id)
			continue
		}
		list = append(list, rec)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt > list[j].CreatedAt })
	return s.writeEncryptedStateJSON(p, list)
}

func tokenKindPrefix(kind string) string {
	switch kind {
	case "device":
		return "ct_dev_"
	case "fleet":
		return "ct_node_"
	case "metrics":
		return "ct_met_"
	default:
		return "ct_api_"
	}
}

func defaultScopesForKind(kind string) []string {
	switch kind {
	case "device":
		return []string{"mobile:full"}
	case "fleet":
		return []string{"fleet:read", "media:share"}
	case "metrics":
		return []string{"metrics:read"}
	default:
		return []string{"media:read"}
	}
}

func sanitizeTokenScopes(kind string, requested []string, role string) []string {
	if len(requested) == 0 {
		requested = defaultScopesForKind(kind)
	}
	allowed := map[string]bool{
		"mobile:full":   true,
		"media:read":    true,
		"media:stream":  true,
		"transfers:add": true,
		"media:share":   true,
		"media:manage":  true,
		"files:delete":  true,
		"fleet:read":    true,
		"metrics:read":  true,
		"system:admin":  true,
	}
	var out []string
	seen := make(map[string]bool)
	for _, raw := range requested {
		sc := strings.ToLower(strings.TrimSpace(raw))
		if !allowed[sc] || seen[sc] {
			continue
		}
		// Non-admin callers may only mint scopes permitted by their own role.
		if role != roleAdmin {
			if sc == "system:admin" || sc == "files:delete" || sc == "media:manage" || sc == "metrics:read" || sc == "fleet:read" {
				continue
			}
			if role != roleMember && (sc == "transfers:add" || sc == "media:share") {
				continue
			}
		}
		seen[sc] = true
		out = append(out, sc)
	}
	if len(out) == 0 {
		out = []string{"media:read"}
	}
	return out
}

func hashTokenSecret(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

func (s *Server) mintAuthToken(kind, name string, owner authPrincipal, scopes []string, ttlSeconds int64) (string, authTokenRecord, error) {
	switch kind {
	case "device", "api", "fleet", "metrics":
	default:
		return "", authTokenRecord{}, errors.New("token kind must be device, api, fleet, or metrics")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = kind + "-token"
	}
	if len(name) > 80 {
		name = name[:80]
	}
	var idBuf [6]byte
	var prefixBuf [4]byte
	var secretBuf [24]byte
	if _, err := rand.Read(idBuf[:]); err != nil {
		return "", authTokenRecord{}, err
	}
	if _, err := rand.Read(prefixBuf[:]); err != nil {
		return "", authTokenRecord{}, err
	}
	if _, err := rand.Read(secretBuf[:]); err != nil {
		return "", authTokenRecord{}, err
	}
	prefix := tokenKindPrefix(kind) + hex.EncodeToString(prefixBuf[:])
	rawToken := prefix + "." + hex.EncodeToString(secretBuf[:])
	now := time.Now().Unix()
	var exp int64
	if ttlSeconds > 0 {
		exp = now + ttlSeconds
	}
	role := normalizeAuthRole(owner.Role)
	if role == "" {
		role = roleViewer
	}
	if kind == "metrics" {
		scopes = []string{"metrics:read"}
	}
	cleanScopes := sanitizeTokenScopes(kind, scopes, role)

	rec := authTokenRecord{
		ID:        "tok_" + hex.EncodeToString(idBuf[:]),
		Kind:      kind,
		Name:      name,
		Prefix:    prefix,
		Hash:      hashTokenSecret(rawToken),
		UserID:    owner.UserID,
		Username:  owner.Username,
		Role:      role,
		Scopes:    cleanScopes,
		CreatedAt: now,
		ExpiresAt: exp,
	}

	s.tokensMu.Lock()
	defer s.tokensMu.Unlock()
	s.ensureTokensLoadedLocked()
	if len(s.authTokens) >= maxStoredAuthTokens {
		return "", authTokenRecord{}, errors.New("maximum number of active tokens reached; revoke unused tokens first")
	}
	s.authTokens[rec.ID] = rec
	if err := s.saveTokensLocked(); err != nil {
		delete(s.authTokens, rec.ID)
		return "", authTokenRecord{}, err
	}
	return rawToken, rec, nil
}

func (s *Server) authenticateBearerToken(r *http.Request) (authPrincipal, bool) {
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authz) < 8 || !strings.EqualFold(authz[:7], "Bearer ") {
		return authPrincipal{}, false
	}
	raw := strings.TrimSpace(authz[7:])
	if !strings.HasPrefix(raw, "ct_") || len(raw) < 24 {
		return authPrincipal{}, false
	}
	gotHash := hashTokenSecret(raw)
	now := time.Now().Unix()

	s.tokensMu.Lock()
	s.ensureTokensLoadedLocked()
	var matched authTokenRecord
	found := false
	for id, rec := range s.authTokens {
		if rec.Revoked || (rec.ExpiresAt > 0 && rec.ExpiresAt <= now) {
			continue
		}
		if len(rec.Hash) == len(gotHash) && subtle.ConstantTimeCompare([]byte(rec.Hash), []byte(gotHash)) == 1 {
			matched = rec
			found = true
			// Update last-used telemetry in memory (throttled disk save every 10 minutes).
			ip := s.clientIP(r)
			shouldSave := now-rec.LastUsedAt >= 600 || rec.LastIP != ip
			rec.LastUsedAt = now
			rec.LastIP = ip
			s.authTokens[id] = rec
			if shouldSave {
				_ = s.saveTokensLocked()
			}
			break
		}
	}
	s.tokensMu.Unlock()
	if !found {
		return authPrincipal{}, false
	}

	// Re-check persisted user status/role if bound to a stored user so disabling
	// or demoting a user immediately propagates to their device tokens.
	role := matched.Role
	var allowedLocs []string
	displayName := matched.Username
	if u, ok := s.lookupUserByID(matched.UserID); ok {
		if u.Disabled {
			return authPrincipal{}, false
		}
		role = u.Role
		allowedLocs = u.AllowedLocations
		if u.DisplayName != "" {
			displayName = u.DisplayName
		}
	}
	return authPrincipal{
		UserID:           matched.UserID,
		Username:         matched.Username,
		DisplayName:      displayName,
		Role:             role,
		Scopes:           append([]string(nil), matched.Scopes...),
		AllowedLocations: append([]string(nil), allowedLocs...),
		AuthMethod:       "token",
		TokenID:          matched.ID,
	}, true
}

func (s *Server) revokeTokensForUser(userID string) {
	s.tokensMu.Lock()
	defer s.tokensMu.Unlock()
	s.ensureTokensLoadedLocked()
	changed := false
	for id, rec := range s.authTokens {
		if rec.UserID == userID {
			delete(s.authTokens, id)
			changed = true
		}
	}
	if changed {
		_ = s.saveTokensLocked()
	}
}

func (s *Server) serveAuthTokensAPI(w http.ResponseWriter, r *http.Request, rest string) {
	p := s.effectivePrincipal(r)
	rest = strings.Trim(rest, "/")
	if rest == "" {
		switch r.Method {
		case http.MethodGet:
			now := time.Now().Unix()
			s.tokensMu.Lock()
			s.ensureTokensLoadedLocked()
			items := make([]publicAuthToken, 0, len(s.authTokens))
			for _, rec := range s.authTokens {
				if rec.Revoked || (rec.ExpiresAt > 0 && rec.ExpiresAt <= now) {
					continue
				}
				if !p.isAdmin() && rec.UserID != p.UserID {
					continue
				}
				items = append(items, rec.toPublic())
			}
			s.tokensMu.Unlock()
			sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt > items[j].CreatedAt })
			writeJSON(w, map[string]any{"items": items})
		case http.MethodPost:
			var req struct {
				Kind       string   `json:"kind"`
				Name       string   `json:"name"`
				Scopes     []string `json:"scopes"`
				TTLSeconds int64    `json:"ttlSeconds"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
				http.Error(w, "Invalid token payload", http.StatusBadRequest)
				return
			}
			kind := strings.ToLower(strings.TrimSpace(req.Kind))
			if kind == "" {
				kind = "api"
			}
			if (kind == "fleet" || kind == "metrics") && !p.isAdmin() {
				http.Error(w, "Only administrators can create fleet or metrics service tokens", http.StatusForbidden)
				return
			}
			rawToken, rec, err := s.mintAuthToken(kind, req.Name, p, req.Scopes, req.TTLSeconds)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			s.recordAudit(r, "auth_token_created", map[string]any{"tokenId": rec.ID, "kind": rec.Kind, "name": rec.Name})
			writeJSON(w, map[string]any{
				"token":  rawToken,
				"record": rec.toPublic(),
			})
		default:
			methodError(w, "GET, POST")
		}
		return
	}

	if r.Method != http.MethodDelete {
		methodError(w, "DELETE")
		return
	}
	id := rest
	s.tokensMu.Lock()
	s.ensureTokensLoadedLocked()
	rec, ok := s.authTokens[id]
	if !ok {
		s.tokensMu.Unlock()
		http.NotFound(w, r)
		return
	}
	if !p.isAdmin() && rec.UserID != p.UserID {
		s.tokensMu.Unlock()
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	delete(s.authTokens, id)
	_ = s.saveTokensLocked()
	s.tokensMu.Unlock()
	s.recordAudit(r, "auth_token_revoked", map[string]any{"tokenId": id, "name": rec.Name})
	writeJSON(w, map[string]any{"deleted": id})
}

func (s *Server) createOneTimePairingCode(owner authPrincipal) (string, time.Time, error) {
	var rawBuf [24]byte
	if _, err := rand.Read(rawBuf[:]); err != nil {
		return "", time.Time{}, err
	}
	code := hex.EncodeToString(rawBuf[:])
	now := time.Now()
	exp := now.Add(pairingCodeTTL)

	s.pairingMu.Lock()
	defer s.pairingMu.Unlock()
	if s.pendingPairings == nil {
		s.pendingPairings = make(map[string]pendingDevicePairing)
	}
	for k, v := range s.pendingPairings {
		if !v.ExpiresAt.After(now) {
			delete(s.pendingPairings, k)
		}
	}
	if len(s.pendingPairings) >= pairingCodeMaxPending {
		return "", time.Time{}, errors.New("too many pending device pairings; wait a minute and retry")
	}
	hash := hashTokenSecret(code)
	s.pendingPairings[hash] = pendingDevicePairing{
		CodeHash:  hash,
		UserID:    owner.UserID,
		Username:  owner.Username,
		Role:      owner.Role,
		ExpiresAt: exp,
	}
	return code, exp, nil
}

func (s *Server) serveAuthDevicePair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	var req struct {
		LanURL string `json:"lanUrl"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req)
	}
	p := s.effectivePrincipal(r)
	code, exp, err := s.createOneTimePairingCode(p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	base := s.canonicalPublicBaseURL(r)
	title := strings.TrimSpace(s.Title)
	if title == "" {
		title = "Cloud Torrent"
	}
	q := url.Values{}
	q.Set("url", base)
	if lan := strings.TrimSpace(req.LanURL); lan != "" {
		q.Set("lan", lan)
	}
	q.Set("name", title)
	q.Set("code", code)
	pairingURI := "cloudtorrent://connect?" + q.Encode()
	s.recordAudit(r, "device_pairing_code_created", map[string]any{"userId": p.UserID, "role": p.Role})
	writeJSON(w, map[string]any{
		"code":       code,
		"expiresAt":  exp.Unix(),
		"pairingUri": pairingURI,
	})
}

func (s *Server) serveAuthDeviceExchange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	ip := s.clientIP(r)
	now := time.Now()
	if blocked, retryAfter := s.isAuthRateLimited(ip, now); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		http.Error(w, "Too many failed pairing attempts; try again later", http.StatusTooManyRequests)
		return
	}
	var req struct {
		Code       string `json:"code"`
		DeviceName string `json:"deviceName"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
		http.Error(w, "Invalid pairing payload", http.StatusBadRequest)
		return
	}
	code := strings.TrimSpace(req.Code)
	if len(code) < 16 {
		s.recordAuthFailure(ip, now)
		http.Error(w, "Invalid or expired pairing code", http.StatusUnauthorized)
		return
	}
	hash := hashTokenSecret(code)
	s.pairingMu.Lock()
	pending, ok := s.pendingPairings[hash]
	if ok {
		delete(s.pendingPairings, hash)
	}
	s.pairingMu.Unlock()
	if !ok || !pending.ExpiresAt.After(now) {
		s.recordAuthFailure(ip, now)
		s.recordAudit(r, "device_pairing_failed", nil)
		http.Error(w, "Invalid or expired pairing code", http.StatusUnauthorized)
		return
	}
	s.clearAuthFailures(ip)
	devName := strings.TrimSpace(req.DeviceName)
	if devName == "" {
		devName = "Mobile Device"
	}
	owner := authPrincipal{
		UserID:   pending.UserID,
		Username: pending.Username,
		Role:     pending.Role,
	}
	rawToken, rec, err := s.mintAuthToken("device", devName, owner, []string{"mobile:full"}, 0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.recordAudit(r, "device_paired", map[string]any{"tokenId": rec.ID, "deviceName": rec.Name, "userId": rec.UserID})
	s.enqueueNotification(notificationEvent{
		Event:     "security_device_paired",
		Title:     "New mobile device paired",
		Message:   rec.Name + " (" + rec.Username + ") paired from " + ip,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
	writeJSON(w, map[string]any{
		"ok":       true,
		"token":    rawToken,
		"tokenId":  rec.ID,
		"username": rec.Username,
		"role":     rec.Role,
		"scopes":   rec.Scopes,
	})
}

// Short-lived single-resource HMAC signed media URLs for external players
// (VLC, IINA, Infuse, PotPlayer M3U playlists) without exposing main credentials.
func (s *Server) signMediaStreamParams(itemID, userID string, ttl time.Duration) (exp int64, sig string) {
	if ttl <= 0 {
		ttl = signedMediaDefaultTTL
	}
	exp = time.Now().Add(ttl).Unix()
	payload := "stream|" + itemID + "|" + userID + "|" + strconv.FormatInt(exp, 10)
	mac := hmac.New(sha256.New, s.sessionSecret())
	mac.Write([]byte(payload))
	sig = hex.EncodeToString(mac.Sum(nil))
	return exp, sig
}

func (s *Server) appendSignedMediaQuery(rawURL, itemID, userID string, ttl time.Duration) string {
	exp, sig := s.signMediaStreamParams(itemID, userID, ttl)
	sep := "?"
	if strings.Contains(rawURL, "?") {
		sep = "&"
	}
	q := url.Values{}
	q.Set("exp", strconv.FormatInt(exp, 10))
	q.Set("sig", sig)
	if userID != "" {
		q.Set("uid", userID)
	}
	return rawURL + sep + q.Encode()
}

func (s *Server) verifySignedMediaRequest(r *http.Request, itemID string) (authPrincipal, bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return authPrincipal{}, false
	}
	if itemID == "" {
		return authPrincipal{}, false
	}
	sig := strings.TrimSpace(r.URL.Query().Get("sig"))
	expStr := strings.TrimSpace(r.URL.Query().Get("exp"))
	uid := strings.TrimSpace(r.URL.Query().Get("uid"))
	if sig == "" || expStr == "" {
		return authPrincipal{}, false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() >= exp {
		return authPrincipal{}, false
	}
	payload := "stream|" + itemID + "|" + uid + "|" + expStr
	mac := hmac.New(sha256.New, s.sessionSecret())
	mac.Write([]byte(payload))
	want := hex.EncodeToString(mac.Sum(nil))
	if len(sig) != len(want) || subtle.ConstantTimeCompare([]byte(sig), []byte(want)) != 1 {
		return authPrincipal{}, false
	}
	// If bound to a stored user, ensure the account hasn't been disabled.
	var allowedLocs []string
	if u, ok := s.lookupUserByID(uid); ok {
		if u.Disabled {
			return authPrincipal{}, false
		}
		allowedLocs = u.AllowedLocations
	}
	return authPrincipal{
		UserID:           uid,
		Username:         uid,
		Role:             roleViewer,
		Scopes:           []string{"media:stream"},
		AllowedLocations: allowedLocs,
		AuthMethod:       "signed_url",
	}, true
}
