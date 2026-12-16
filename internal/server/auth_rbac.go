package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
)

const (
	roleAdmin  = "admin"
	roleMember = "member"
	roleViewer = "viewer"
	roleKid    = "kid"
)

type authCap string

const (
	capMediaRead    authCap = "media:read"
	capTransfersAdd authCap = "transfers:add"
	capMediaShare   authCap = "media:share"
	capMediaManage  authCap = "media:manage"
	capFilesDelete  authCap = "files:delete"
	capMetricsRead  authCap = "metrics:read"
	capFleetRead    authCap = "fleet:read"
	capSystemAdmin  authCap = "system:admin"
)

type authPrincipal struct {
	UserID           string   `json:"userId"`
	Subject          string   `json:"subject,omitempty"`
	Username         string   `json:"username"`
	DisplayName      string   `json:"displayName,omitempty"`
	Role             string   `json:"role"`
	Scopes           []string `json:"scopes,omitempty"`
	AllowedLocations []string `json:"allowedLocations,omitempty"`
	AuthMethod       string   `json:"authMethod"` // "none" | "session" | "basic" | "token" | "proxy" | "oidc" | "signed_url"
	TokenID          string   `json:"tokenId,omitempty"`
	SessionJTI       string   `json:"sessionJti,omitempty"`
}

type authPrincipalCtxKey struct{}

func withPrincipal(ctx context.Context, p authPrincipal) context.Context {
	return context.WithValue(ctx, authPrincipalCtxKey{}, p)
}

func principalFromRequest(r *http.Request) (authPrincipal, bool) {
	if r == nil {
		return authPrincipal{}, false
	}
	p, ok := r.Context().Value(authPrincipalCtxKey{}).(authPrincipal)
	return p, ok
}

func normalizeAuthRole(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case roleAdmin:
		return roleAdmin
	case roleMember:
		return roleMember
	case roleViewer:
		return roleViewer
	case roleKid:
		return roleKid
	default:
		return ""
	}
}

func roleHasCap(role string, cap authCap) bool {
	switch normalizeAuthRole(role) {
	case roleAdmin:
		return true
	case roleMember:
		switch cap {
		case capMediaRead, capTransfersAdd, capMediaShare:
			return true
		}
		return false
	case roleViewer, roleKid:
		return cap == capMediaRead
	default:
		return false
	}
}

func scopeGrantsCap(scopes []string, cap authCap) bool {
	for _, raw := range scopes {
		sc := strings.ToLower(strings.TrimSpace(raw))
		switch sc {
		case "*", "all", "admin", "mobile:full":
			return true
		case string(cap):
			return true
		case "fleet:read":
			if cap == capFleetRead || cap == capMediaRead {
				return true
			}
		case "media:stream":
			if cap == capMediaRead {
				return true
			}
		}
	}
	return false
}

func (p authPrincipal) hasCap(cap authCap) bool {
	// Tokens with explicit scopes require BOTH role authorization (or explicit
	// service scope like metrics:read/fleet:read) AND scope inclusion.
	if len(p.Scopes) > 0 {
		if !scopeGrantsCap(p.Scopes, cap) {
			return false
		}
		// Dedicated service scopes (metrics:read / fleet:read) may be granted on
		// dedicated service tokens without requiring full admin role.
		if cap == capMetricsRead || cap == capFleetRead {
			return true
		}
	}
	return roleHasCap(p.Role, cap)
}

func (p authPrincipal) isAdmin() bool {
	return p.hasCap(capSystemAdmin)
}

func (p authPrincipal) canAccessLocation(locationID string) bool {
	if len(p.AllowedLocations) == 0 || p.isAdmin() {
		return true
	}
	if locationID == "" {
		return false
	}
	return slices.Contains(p.AllowedLocations, locationID)
}

// authUser represents a persisted local, OIDC, or reverse-proxy account.
type authUser struct {
	ID               string   `json:"id"`
	Subject          string   `json:"subject,omitempty"` // e.g. "local:admin", "oidc:<iss>:<sub>", "proxy:<user>"
	Username         string   `json:"username"`
	Email            string   `json:"email,omitempty"`
	DisplayName      string   `json:"displayName,omitempty"`
	Role             string   `json:"role"` // admin | member | viewer | kid
	Status           string   `json:"status,omitempty"` // "active" | "invited"
	PasswordHash     string   `json:"passwordHash,omitempty"`
	InviteTokenHash  string   `json:"inviteTokenHash,omitempty"`
	InviteExpiresAt  int64    `json:"inviteExpiresAt,omitempty"`
	AllowedLocations []string `json:"allowedLocations,omitempty"`
	Disabled         bool     `json:"disabled,omitempty"`
	CreatedAt        int64    `json:"createdAt"`
	UpdatedAt        int64    `json:"updatedAt"`
}

type publicAuthUser struct {
	ID               string   `json:"id"`
	Subject          string   `json:"subject,omitempty"`
	Username         string   `json:"username"`
	Email            string   `json:"email,omitempty"`
	DisplayName      string   `json:"displayName,omitempty"`
	Role             string   `json:"role"`
	Status           string   `json:"status"`
	HasPassword      bool     `json:"hasPassword"`
	InvitePending    bool     `json:"invitePending"`
	InviteExpiresAt  int64    `json:"inviteExpiresAt,omitempty"`
	AllowedLocations []string `json:"allowedLocations,omitempty"`
	Disabled         bool     `json:"disabled"`
	CreatedAt        int64    `json:"createdAt"`
	UpdatedAt        int64    `json:"updatedAt"`
}

func (u authUser) effectiveStatus() string {
	if u.Status == "invited" {
		return "invited"
	}
	return "active"
}

func (u authUser) toPublic() publicAuthUser {
	status := u.effectiveStatus()
	now := time.Now().Unix()
	pending := status == "invited" && u.InviteTokenHash != "" && (u.InviteExpiresAt == 0 || u.InviteExpiresAt > now)
	return publicAuthUser{
		ID:               u.ID,
		Subject:          u.Subject,
		Username:         u.Username,
		Email:            u.Email,
		DisplayName:      u.DisplayName,
		Role:             u.Role,
		Status:           status,
		HasPassword:      u.PasswordHash != "",
		InvitePending:    pending,
		InviteExpiresAt:  u.InviteExpiresAt,
		AllowedLocations: slices.Clone(u.AllowedLocations),
		Disabled:         u.Disabled,
		CreatedAt:        u.CreatedAt,
		UpdatedAt:        u.UpdatedAt,
	}
}

func (u authUser) toPrincipal(method string) authPrincipal {
	name := u.DisplayName
	if name == "" {
		name = u.Username
	}
	return authPrincipal{
		UserID:           u.ID,
		Subject:          u.Subject,
		Username:         u.Username,
		DisplayName:      name,
		Role:             u.Role,
		AllowedLocations: slices.Clone(u.AllowedLocations),
		AuthMethod:       method,
	}
}

type authSessionRecord struct {
	JTI        string `json:"jti"`
	UserID     string `json:"userId"`
	Username   string `json:"username"`
	Role       string `json:"role"`
	AuthMethod string `json:"authMethod"`
	IP         string `json:"ip,omitempty"`
	UserAgent  string `json:"userAgent,omitempty"`
	CreatedAt  int64  `json:"createdAt"`
	ExpiresAt  int64  `json:"expiresAt"`
	LastSeenAt int64  `json:"lastSeenAt"`
}

func (s *Server) usersFilePath() string {
	return s.stateFilePath("users.json")
}

func (s *Server) sessionsFilePath() string {
	return s.stateFilePath("sessions.json")
}

func (s *Server) ensureUsersLoadedLocked() {
	if s.usersLoaded {
		return
	}
	s.usersLoaded = true
	s.users = make(map[string]authUser)
	p := s.usersFilePath()
	if p == "" {
		return
	}
	var list []authUser
	if s.readEncryptedStateJSON(p, &list) == nil {
		for _, u := range list {
			if u.ID != "" && u.Username != "" {
				if normalizeAuthRole(u.Role) == "" {
					u.Role = roleViewer
				}
				s.users[u.ID] = u
			}
		}
	}
}

func (s *Server) saveUsersLocked() error {
	p := s.usersFilePath()
	if p == "" {
		return nil
	}
	list := make([]authUser, 0, len(s.users))
	for _, u := range s.users {
		list = append(list, u)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt < list[j].CreatedAt })
	return s.writeEncryptedStateJSON(p, list)
}

func (s *Server) hasStoredUsers() bool {
	s.usersMu.Lock()
	defer s.usersMu.Unlock()
	s.ensureUsersLoadedLocked()
	for _, u := range s.users {
		if !u.Disabled {
			return true
		}
	}
	return false
}

func (s *Server) authRequired() bool {
	return s.Auth != "" || s.hasStoredUsers() || s.authProxyEnabled() || s.oidcEnabled() || s.isSetupModeActive()
}

func (s *Server) authenticateLocalCredentials(username, password string) (authPrincipal, bool) {
	if s.DisableLocalAuth {
		return authPrincipal{}, false
	}
	user := strings.TrimSpace(username)
	if user == "" || password == "" {
		return authPrincipal{}, false
	}
	// 1. Check persisted multi-user accounts first.
	s.usersMu.Lock()
	s.ensureUsersLoadedLocked()
	var matched *authUser
	for _, u := range s.users {
		if u.Disabled || u.PasswordHash == "" {
			continue
		}
		if strings.EqualFold(u.Username, user) || (u.Email != "" && strings.EqualFold(u.Email, user)) {
			cp := u
			matched = &cp
			break
		}
	}
	s.usersMu.Unlock()
	if matched != nil {
		if verifyPasswordSecret(matched.PasswordHash, password) {
			return matched.toPrincipal("local"), true
		}
		return authPrincipal{}, false
	}
	// 2. Fallback to legacy --auth / --auth-file single admin credential.
	if s.Auth != "" {
		wantUser, wantPass, _ := strings.Cut(s.Auth, ":")
		a, b := sha256.Sum256([]byte(wantUser)), sha256.Sum256([]byte(user))
		if subtle.ConstantTimeCompare(a[:], b[:]) == 1 && verifyPasswordSecret(wantPass, password) {
			return authPrincipal{
				UserID:      "local:root",
				Subject:     "local:" + wantUser,
				Username:    wantUser,
				DisplayName: wantUser,
				Role:        roleAdmin,
				AuthMethod:  "local",
			}, true
		}
	}
	return authPrincipal{}, false
}

func (s *Server) lookupUserByID(id string) (authUser, bool) {
	if id == "" {
		return authUser{}, false
	}
	s.usersMu.Lock()
	defer s.usersMu.Unlock()
	s.ensureUsersLoadedLocked()
	u, ok := s.users[id]
	return u, ok
}

func (s *Server) upsertExternalUser(subject, username, email, displayName, role string) (authUser, error) {
	subject = strings.TrimSpace(subject)
	username = strings.TrimSpace(username)
	email = strings.TrimSpace(strings.ToLower(email))
	displayName = strings.TrimSpace(displayName)
	role = normalizeAuthRole(role)
	if role == "" {
		role = roleViewer
	}
	if username == "" {
		username = email
	}
	if username == "" {
		username = subject
	}
	if displayName == "" {
		displayName = username
	}
	now := time.Now().Unix()

	s.usersMu.Lock()
	defer s.usersMu.Unlock()
	s.ensureUsersLoadedLocked()
	for id, existing := range s.users {
		if (subject != "" && existing.Subject == subject) || (email != "" && existing.Email != "" && strings.EqualFold(existing.Email, email)) {
			if existing.Disabled {
				return authUser{}, errors.New("this user account is disabled")
			}
			changed := false
			if subject != "" && (existing.Subject == "" || strings.HasPrefix(existing.Subject, "invite:")) {
				existing.Subject = subject
				changed = true
			}
			if existing.Status == "invited" {
				existing.Status = "active"
				existing.InviteTokenHash = ""
				existing.InviteExpiresAt = 0
				changed = true
			}
			if existing.DisplayName == "" && displayName != "" {
				existing.DisplayName = displayName
				changed = true
			}
			if existing.Email == "" && email != "" {
				existing.Email = email
				changed = true
			}
			if changed {
				existing.UpdatedAt = now
				s.users[id] = existing
				_ = s.saveUsersLocked()
			}
			return existing, nil
		}
	}

	var idBuf [8]byte
	_, _ = rand.Read(idBuf[:])
	u := authUser{
		ID:          "u_" + hex.EncodeToString(idBuf[:]),
		Subject:     subject,
		Username:    username,
		Email:       email,
		DisplayName: displayName,
		Role:        role,
		Status:      "active",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	s.users[u.ID] = u
	if err := s.saveUsersLocked(); err != nil {
		return authUser{}, err
	}
	return u, nil
}

// lookupAuthorizedUserByEmail checks whether an admin has already created or
// invited an enabled user with this verified email address.
func (s *Server) lookupAuthorizedUserByEmail(email string) (authUser, bool) {
	clean := strings.ToLower(strings.TrimSpace(email))
	if clean == "" || !strings.Contains(clean, "@") {
		return authUser{}, false
	}
	s.usersMu.Lock()
	defer s.usersMu.Unlock()
	s.ensureUsersLoadedLocked()
	for _, u := range s.users {
		if !u.Disabled && u.Email != "" && strings.EqualFold(u.Email, clean) {
			return u, true
		}
	}
	return authUser{}, false
}

const defaultInviteTTLSeconds = 7 * 24 * 3600

func (s *Server) serveAuthInviteCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	if !s.enforceCapability(w, r, capSystemAdmin) {
		return
	}
	var req struct {
		Email            string   `json:"email"`
		DisplayName      string   `json:"displayName"`
		Role             string   `json:"role"`
		AllowedLocations []string `json:"allowedLocations"`
		TTLSeconds       int64    `json:"ttlSeconds"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, "Invalid invite payload", http.StatusBadRequest)
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	at := strings.IndexByte(email, '@')
	if email == "" || len(email) > 160 || at <= 0 || at == len(email)-1 || strings.ContainsAny(email, " \t\r\n|:") {
		http.Error(w, "Provide a valid email address", http.StatusBadRequest)
		return
	}
	role := normalizeAuthRole(req.Role)
	if role == "" {
		role = roleViewer
	}
	ttl := req.TTLSeconds
	if ttl <= 0 {
		ttl = defaultInviteTTLSeconds
	}
	if ttl > 30*24*3600 {
		ttl = 30 * 24 * 3600
	}
	rawToken, err := randomURLSafeString(24)
	if err != nil {
		http.Error(w, "Unable to generate invite token", http.StatusInternalServerError)
		return
	}
	now := time.Now().Unix()
	exp := now + ttl
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		displayName = email[:at]
	}

	s.usersMu.Lock()
	s.ensureUsersLoadedLocked()
	var u authUser
	found := false
	for _, existing := range s.users {
		if strings.EqualFold(existing.Email, email) {
			u = existing
			found = true
			break
		}
	}
	if !found {
		var idBuf [8]byte
		_, _ = rand.Read(idBuf[:])
		u = authUser{
			ID:        "u_" + hex.EncodeToString(idBuf[:]),
			Subject:   "invite:" + email,
			Username:  email,
			Email:     email,
			Status:    "invited",
			CreatedAt: now,
		}
	}
	if u.DisplayName == "" || req.DisplayName != "" {
		u.DisplayName = displayName
	}
	u.Role = role
	u.Disabled = false
	if req.AllowedLocations != nil {
		u.AllowedLocations = cleanStringSlice(req.AllowedLocations, 32)
	}
	u.InviteTokenHash = hashTokenSecret(rawToken)
	u.InviteExpiresAt = exp
	if u.Status == "" {
		u.Status = "invited"
	}
	u.UpdatedAt = now
	s.users[u.ID] = u
	saveErr := s.saveUsersLocked()
	s.usersMu.Unlock()
	if saveErr != nil {
		http.Error(w, saveErr.Error(), http.StatusInternalServerError)
		return
	}
	invitePath := "/login?invite=" + rawToken
	inviteURL := s.canonicalPublicBaseURL(r) + invitePath
	s.recordAudit(r, "auth_user_invited", map[string]any{"userId": u.ID, "email": email, "role": role})
	writeJSON(w, map[string]any{
		"user":       u.toPublic(),
		"invitePath": invitePath,
		"inviteUrl":  inviteURL,
		"expiresAt":  exp,
	})
}

func (s *Server) lookupInviteByTokenLocked(rawToken string, now int64) (authUser, bool) {
	trimmed := strings.TrimSpace(rawToken)
	if len(trimmed) < 16 {
		return authUser{}, false
	}
	wantHash := hashTokenSecret(trimmed)
	for _, u := range s.users {
		if u.Disabled || u.InviteTokenHash == "" {
			continue
		}
		if u.InviteExpiresAt > 0 && now >= u.InviteExpiresAt {
			continue
		}
		if len(u.InviteTokenHash) == len(wantHash) && subtle.ConstantTimeCompare([]byte(u.InviteTokenHash), []byte(wantHash)) == 1 {
			return u, true
		}
	}
	return authUser{}, false
}

func (s *Server) serveAuthInviteInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	s.usersMu.Lock()
	s.ensureUsersLoadedLocked()
	u, ok := s.lookupInviteByTokenLocked(token, time.Now().Unix())
	s.usersMu.Unlock()
	if !ok {
		http.Error(w, "Invite link is invalid or has expired", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{
		"email":       u.Email,
		"displayName": u.DisplayName,
		"role":        u.Role,
		"expiresAt":   u.InviteExpiresAt,
		"oidcEnabled": s.oidcEnabled(),
		"oidcName":    s.effectiveOIDCProviderName(),
	})
}

func (s *Server) serveAuthInviteAccept(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	ip := s.clientIP(r)
	now := time.Now()
	if blocked, retryAfter := s.isAuthRateLimited(ip, now); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		http.Error(w, "Too many failed attempts; try again later", http.StatusTooManyRequests)
		return
	}
	var req struct {
		Token       string `json:"token"`
		Password    string `json:"password"`
		DisplayName string `json:"displayName"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
		http.Error(w, "Invalid invite activation payload", http.StatusBadRequest)
		return
	}
	if len(req.Password) < 8 {
		http.Error(w, "Password must be at least 8 characters", http.StatusBadRequest)
		return
	}
	hashed, err := HashPasswordPBKDF2(req.Password)
	if err != nil {
		http.Error(w, "Unable to hash password", http.StatusInternalServerError)
		return
	}
	nowUnix := now.Unix()
	s.usersMu.Lock()
	s.ensureUsersLoadedLocked()
	u, ok := s.lookupInviteByTokenLocked(req.Token, nowUnix)
	if !ok {
		s.usersMu.Unlock()
		s.recordAuthFailure(ip, now)
		http.Error(w, "Invite link is invalid or has expired", http.StatusUnauthorized)
		return
	}
	u.PasswordHash = hashed
	u.Status = "active"
	u.InviteTokenHash = ""
	u.InviteExpiresAt = 0
	if strings.HasPrefix(u.Subject, "invite:") {
		u.Subject = "local:" + strings.ToLower(u.Email)
	}
	if name := strings.TrimSpace(req.DisplayName); name != "" && len(name) <= 64 {
		u.DisplayName = name
	}
	u.UpdatedAt = nowUnix
	s.users[u.ID] = u
	saveErr := s.saveUsersLocked()
	s.usersMu.Unlock()
	if saveErr != nil {
		http.Error(w, saveErr.Error(), http.StatusInternalServerError)
		return
	}
	s.clearAuthFailures(ip)
	p := u.toPrincipal("local")
	cookieExp := now.Add(authSessionTTL)
	sessionToken := s.signPrincipalSessionToken(p, cookieExp.Unix(), ip, r.UserAgent())
	http.SetCookie(w, &http.Cookie{
		Name:     authSessionCookieName,
		Value:    sessionToken,
		Path:     "/",
		Expires:  cookieExp,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.isRequestHTTPS(r),
	})
	s.recordAudit(r, "auth_invite_accepted", map[string]any{"userId": u.ID, "email": u.Email, "role": u.Role})
	writeJSON(w, map[string]any{"ok": true, "user": u.toPublic()})
}

func (s *Server) ensureSessionsLoadedLocked() {
	if s.sessionsLoaded {
		return
	}
	s.sessionsLoaded = true
	if s.sessionRecords == nil {
		s.sessionRecords = make(map[string]authSessionRecord)
	}
	if s.activeSessions == nil {
		s.activeSessions = make(map[string]int64)
	}
	p := s.sessionsFilePath()
	if p == "" {
		return
	}
	var list []authSessionRecord
	if s.readEncryptedStateJSON(p, &list) == nil {
		now := time.Now().Unix()
		for _, rec := range list {
			if rec.JTI != "" && rec.ExpiresAt > now {
				s.sessionRecords[rec.JTI] = rec
				s.activeSessions[rec.JTI] = rec.ExpiresAt
			}
		}
	}
}

func (s *Server) saveSessionsLocked() error {
	p := s.sessionsFilePath()
	if p == "" {
		return nil
	}
	now := time.Now().Unix()
	list := make([]authSessionRecord, 0, len(s.sessionRecords))
	for jti, rec := range s.sessionRecords {
		if rec.ExpiresAt <= now {
			delete(s.sessionRecords, jti)
			delete(s.activeSessions, jti)
			continue
		}
		list = append(list, rec)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt > list[j].CreatedAt })
	return s.writeEncryptedStateJSON(p, list)
}

// effectivePrincipal resolves the caller's unified Principal, combining any
// authenticated identity (session/token/proxy/oidc/basic) with active family
// profile downgrading (profiles can only restrict, never elevate beyond the
// authenticated user's role!).
func (s *Server) effectivePrincipal(r *http.Request) authPrincipal {
	p, ok := principalFromRequest(r)
	if !ok {
		// Unauthenticated mode (no auth configured): apply legacy profile RBAC.
		role := s.activeProfileRole(r)
		return authPrincipal{
			UserID:      defaultProfileID,
			Username:    defaultProfileID,
			DisplayName: "Admin",
			Role:        role,
			AuthMethod:  "none",
		}
	}
	// If authenticated as admin/member and a restricted family profile (viewer/kid)
	// is active on this request, downgrade to the profile's lower role.
	if p.Role == roleAdmin || p.Role == roleMember {
		profRole := s.activeProfileRole(r)
		if profRole == roleKid || profRole == roleViewer {
			p.Role = profRole
		}
	}
	return p
}

func (s *Server) enforceCapability(w http.ResponseWriter, r *http.Request, cap authCap) bool {
	p := s.effectivePrincipal(r)
	if p.hasCap(cap) {
		return true
	}
	http.Error(w, "This account or profile does not have permission for this action", http.StatusForbidden)
	return false
}

// redactStateConfigForViewer removes host filesystem paths from /api/state when
// accessed by non-admin accounts (member, viewer, kid).
func redactStateConfigForViewer(cfg engine.Config) engine.Config {
	cfg.DownloadDirectory = ""
	cfg.StateDirectory = ""
	cfg.DefaultMediaDirectory = ""
	if len(cfg.MediaDirectories) > 0 {
		redacted := make([]engine.MediaDirectory, len(cfg.MediaDirectories))
		for i, md := range cfg.MediaDirectories {
			redacted[i] = engine.MediaDirectory{Name: md.Name}
		}
		cfg.MediaDirectories = redacted
	}
	return cfg
}

func (s *Server) serveAuthUsersAPI(w http.ResponseWriter, r *http.Request, rest string) {
	if !s.enforceCapability(w, r, capSystemAdmin) {
		return
	}
	rest = strings.Trim(rest, "/")
	if rest == "" {
		switch r.Method {
		case http.MethodGet:
			s.usersMu.Lock()
			s.ensureUsersLoadedLocked()
			items := make([]publicAuthUser, 0, len(s.users))
			for _, u := range s.users {
				items = append(items, u.toPublic())
			}
			s.usersMu.Unlock()
			sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt < items[j].CreatedAt })
			writeJSON(w, map[string]any{"items": items})
		case http.MethodPost:
			var req struct {
				ID               string   `json:"id"`
				Username         string   `json:"username"`
				Email            string   `json:"email"`
				DisplayName      string   `json:"displayName"`
				Role             string   `json:"role"`
				Password         string   `json:"password"`
				AllowedLocations []string `json:"allowedLocations"`
				Disabled         *bool    `json:"disabled"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&req); err != nil {
				http.Error(w, "Invalid user payload", http.StatusBadRequest)
				return
			}
			username := strings.TrimSpace(req.Username)
			if username == "" || len(username) > 64 || strings.ContainsAny(username, " \t\r\n|:") {
				http.Error(w, "Username must be 1-64 characters without spaces or colons", http.StatusBadRequest)
				return
			}
			role := normalizeAuthRole(req.Role)
			if role == "" {
				role = roleViewer
			}
			now := time.Now().Unix()

			s.usersMu.Lock()
			s.ensureUsersLoadedLocked()
			var u authUser
			isUpdate := false
			if req.ID != "" {
				existing, ok := s.users[req.ID]
				if !ok {
					s.usersMu.Unlock()
					http.NotFound(w, r)
					return
				}
				u = existing
				isUpdate = true
			} else {
				for _, other := range s.users {
					if strings.EqualFold(other.Username, username) {
						s.usersMu.Unlock()
						http.Error(w, "A user with that username already exists", http.StatusConflict)
						return
					}
				}
				var idBuf [8]byte
				_, _ = rand.Read(idBuf[:])
				u.ID = "u_" + hex.EncodeToString(idBuf[:])
				u.Subject = "local:" + strings.ToLower(username)
				u.CreatedAt = now
			}
			u.Username = username
			u.Email = strings.TrimSpace(strings.ToLower(req.Email))
			u.DisplayName = strings.TrimSpace(req.DisplayName)
			if u.DisplayName == "" {
				u.DisplayName = username
			}
			u.Role = role
			u.AllowedLocations = cleanStringSlice(req.AllowedLocations, 32)
			if req.Disabled != nil {
				u.Disabled = *req.Disabled
			}
			if strings.TrimSpace(req.Password) != "" {
				if len(req.Password) < 8 {
					s.usersMu.Unlock()
					http.Error(w, "Password must be at least 8 characters", http.StatusBadRequest)
					return
				}
				hashed, err := HashPasswordPBKDF2(req.Password)
				if err != nil {
					s.usersMu.Unlock()
					http.Error(w, "Unable to hash password", http.StatusInternalServerError)
					return
				}
				u.PasswordHash = hashed
			} else if !isUpdate && u.Subject == "local:"+strings.ToLower(username) {
				s.usersMu.Unlock()
				http.Error(w, "Password (min 8 characters) is required for a new local user", http.StatusBadRequest)
				return
			}
			// Prevent disabling or demoting the last active admin when no --auth fallback exists.
			if isUpdate && s.Auth == "" && (u.Disabled || u.Role != roleAdmin) {
				otherAdmins := 0
				for id, other := range s.users {
					if id != u.ID && !other.Disabled && other.Role == roleAdmin {
						otherAdmins++
					}
				}
				if otherAdmins == 0 {
					s.usersMu.Unlock()
					http.Error(w, "Cannot demote or disable the last active admin account", http.StatusConflict)
					return
				}
			}
			u.UpdatedAt = now
			s.users[u.ID] = u
			err := s.saveUsersLocked()
			s.usersMu.Unlock()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			s.recordAudit(r, "auth_user_saved", map[string]any{"userId": u.ID, "username": u.Username, "role": u.Role, "disabled": u.Disabled})
			writeJSON(w, map[string]any{"user": u.toPublic()})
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
	s.usersMu.Lock()
	s.ensureUsersLoadedLocked()
	target, ok := s.users[id]
	if !ok {
		s.usersMu.Unlock()
		http.NotFound(w, r)
		return
	}
	if s.Auth == "" && !target.Disabled && target.Role == roleAdmin {
		otherAdmins := 0
		for oid, other := range s.users {
			if oid != id && !other.Disabled && other.Role == roleAdmin {
				otherAdmins++
			}
		}
		if otherAdmins == 0 {
			s.usersMu.Unlock()
			http.Error(w, "Cannot delete the last active admin account", http.StatusConflict)
			return
		}
	}
	delete(s.users, id)
	_ = s.saveUsersLocked()
	s.usersMu.Unlock()
	s.revokeSessionsForUser(id)
	s.revokeTokensForUser(id)
	s.recordAudit(r, "auth_user_deleted", map[string]any{"userId": id, "username": target.Username})
	writeJSON(w, map[string]any{"deleted": id})
}

func (s *Server) revokeSessionsForUser(userID string) {
	s.authSecMu.Lock()
	defer s.authSecMu.Unlock()
	s.ensureSessionsLoadedLocked()
	changed := false
	for jti, rec := range s.sessionRecords {
		if rec.UserID == userID {
			delete(s.sessionRecords, jti)
			delete(s.activeSessions, jti)
			changed = true
		}
	}
	if changed {
		_ = s.saveSessionsLocked()
	}
}

func (s *Server) serveAuthSessionsAPI(w http.ResponseWriter, r *http.Request, rest string) {
	p := s.effectivePrincipal(r)
	rest = strings.Trim(rest, "/")
	if rest == "" {
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		now := time.Now().Unix()
		s.authSecMu.Lock()
		s.ensureSessionsLoadedLocked()
		items := make([]authSessionRecord, 0, len(s.sessionRecords))
		for _, rec := range s.sessionRecords {
			if rec.ExpiresAt <= now {
				continue
			}
			if !p.isAdmin() && rec.UserID != p.UserID {
				continue
			}
			items = append(items, rec)
		}
		s.authSecMu.Unlock()
		sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt > items[j].CreatedAt })
		writeJSON(w, map[string]any{"items": items, "currentJti": p.SessionJTI})
		return
	}
	if r.Method != http.MethodDelete {
		methodError(w, "DELETE")
		return
	}
	jti := rest
	s.authSecMu.Lock()
	s.ensureSessionsLoadedLocked()
	rec, ok := s.sessionRecords[jti]
	if !ok {
		s.authSecMu.Unlock()
		http.NotFound(w, r)
		return
	}
	if !p.isAdmin() && rec.UserID != p.UserID {
		s.authSecMu.Unlock()
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	delete(s.sessionRecords, jti)
	delete(s.activeSessions, jti)
	_ = s.saveSessionsLocked()
	s.authSecMu.Unlock()
	s.recordAudit(r, "auth_session_revoked", map[string]any{"jti": jti[:min(8, len(jti))], "userId": rec.UserID})
	writeJSON(w, map[string]any{"deleted": jti})
}

func cleanStringSlice(in []string, maxLen int) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(in), maxLen))
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
		if len(out) >= maxLen {
			break
		}
	}
	return out
}
