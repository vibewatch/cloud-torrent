package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const setupTokenTTL = 15 * time.Minute

func (s *Server) authProxyEnabled() bool {
	return strings.TrimSpace(s.AuthProxyHeader) != "" ||
		(strings.TrimSpace(s.CFAccessTeamDomain) != "" && strings.TrimSpace(s.CFAccessAudience) != "")
}

func (s *Server) validateAuthProxyConfig() error {
	cfDomain := strings.TrimSpace(s.CFAccessTeamDomain)
	cfAud := strings.TrimSpace(s.CFAccessAudience)
	if (cfDomain == "") != (cfAud == "") {
		return errors.New("provide both --cf-access-team-domain and --cf-access-audience for Cloudflare Access JWT verification")
	}
	if strings.TrimSpace(s.AuthProxyHeader) != "" && cfDomain == "" {
		prefixes := s.trustedProxyPrefixes()
		if len(prefixes) == 0 {
			return errors.New("--auth-proxy-header requires --trusted-proxies (cannot be 'none') unless Cloudflare Access JWT verification is enabled")
		}
		if strings.TrimSpace(s.AuthProxySecret) == "" {
			for _, p := range prefixes {
				if p.Bits() == 0 {
					return errors.New("refusing to enable --auth-proxy-header with wildcard --trusted-proxies without --auth-proxy-secret")
				}
			}
		}
	}
	return nil
}

func splitCSVLower(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if v := strings.ToLower(strings.TrimSpace(part)); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// resolveExternalRole maps an external identity (email + group claims) to a
// Cloud Torrent RBAC role. When strictAllowlist is true (OIDC/OAuth), identities
// that do not match any configured email, domain, or group rule are denied.
func (s *Server) resolveExternalRole(email string, groups []string, strictAllowlist bool) (string, bool) {
	email = strings.ToLower(strings.TrimSpace(email))
	lowerGroups := make([]string, 0, len(groups))
	for _, g := range groups {
		if trimmed := strings.ToLower(strings.TrimSpace(g)); trimmed != "" {
			lowerGroups = append(lowerGroups, trimmed)
		}
	}

	adminGroups := splitCSVLower(s.OIDCAdminGroups)
	memberGroups := splitCSVLower(s.OIDCMemberGroups)
	viewerGroups := splitCSVLower(s.OIDCViewerGroups)
	allowedEmails := splitCSVLower(s.OIDCAllowedEmails)
	allowedDomains := splitCSVLower(s.OIDCAllowedDomains)

	// 1. Check explicit email allowlist (supports "email" or "email:role").
	for _, entry := range allowedEmails {
		targetEmail, explicitRole, hasRole := strings.Cut(entry, ":")
		if email != "" && email == strings.TrimSpace(targetEmail) {
			if hasRole {
				if r := normalizeAuthRole(explicitRole); r != "" {
					return r, true
				}
			}
			// Solo self-hoster specifying OIDC_ALLOWED_EMAILS=me@example.com without
			// group mapping gets admin; when group mapping is configured, check groups first.
			if len(adminGroups) == 0 && len(memberGroups) == 0 {
				return roleAdmin, true
			}
			for _, g := range lowerGroups {
				if slices.Contains(adminGroups, g) {
					return roleAdmin, true
				}
			}
			for _, g := range lowerGroups {
				if slices.Contains(memberGroups, g) {
					return roleMember, true
				}
			}
			return roleViewer, true
		}
	}

	// 2. Check group-to-role mapping (highest privilege first).
	for _, g := range lowerGroups {
		if slices.Contains(adminGroups, g) {
			return roleAdmin, true
		}
	}
	for _, g := range lowerGroups {
		if slices.Contains(memberGroups, g) {
			return roleMember, true
		}
	}
	for _, g := range lowerGroups {
		if slices.Contains(viewerGroups, g) {
			return roleViewer, true
		}
	}

	// 3. Check allowed email domains (defaults to least-privilege viewer role).
	if email != "" && len(allowedDomains) > 0 {
		if _, domain, ok := strings.Cut(email, "@"); ok {
			for _, allowed := range allowedDomains {
				allowed = strings.TrimPrefix(allowed, "@")
				if domain == allowed {
					return roleViewer, true
				}
			}
		}
	}

	if strictAllowlist {
		return "", false
	}
	// Trusted reverse-proxy Forward-Auth with no explicit group/email filters:
	// first provisioned user becomes admin when no other admin exists; subsequent users become members.
	if !s.hasStoredUsers() && s.Auth == "" {
		return roleAdmin, true
	}
	return roleMember, true
}

func cfAccessIssuerAndJWKS(teamDomain string) (issuer, jwksURL string) {
	trimmed := strings.TrimSpace(teamDomain)
	if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
		trimmed = "https://" + trimmed
	}
	trimmed = strings.TrimRight(trimmed, "/")
	return trimmed, trimmed + "/cdn-cgi/access/certs"
}

func (s *Server) authenticateForwardProxy(r *http.Request) (authPrincipal, bool) {
	if !s.authProxyEnabled() {
		return authPrincipal{}, false
	}

	// Mode A: Cryptographically verified Cloudflare Access JWT.
	if cfDomain := strings.TrimSpace(s.CFAccessTeamDomain); cfDomain != "" && strings.TrimSpace(s.CFAccessAudience) != "" {
		jwtToken := strings.TrimSpace(r.Header.Get("Cf-Access-Jwt-Assertion"))
		if jwtToken == "" {
			if c, err := r.Cookie("CF_Authorization"); err == nil && c != nil {
				jwtToken = strings.TrimSpace(c.Value)
			}
		}
		if jwtToken == "" {
			return authPrincipal{}, false
		}
		iss, jwksURL := cfAccessIssuerAndJWKS(cfDomain)
		claims, err := s.verifyJWTWithJWKS(r.Context(), jwtToken, jwksURL, iss, strings.TrimSpace(s.CFAccessAudience))
		if err != nil {
			return authPrincipal{}, false
		}
		identity := claims.Email
		if identity == "" {
			identity = claims.Subject
		}
		if identity == "" {
			return authPrincipal{}, false
		}
		var groups []string
		groups = append(groups, claims.Groups...)
		if hdr := strings.TrimSpace(s.AuthProxyGroupsHeader); hdr != "" && s.isTrustedProxy(r) {
			groups = append(groups, splitCSVLower(r.Header.Get(hdr))...)
		}
		hasAllowlist := strings.TrimSpace(s.OIDCAllowedEmails) != "" ||
			strings.TrimSpace(s.OIDCAllowedDomains) != "" ||
			strings.TrimSpace(s.OIDCAdminGroups) != "" ||
			strings.TrimSpace(s.OIDCMemberGroups) != "" ||
			strings.TrimSpace(s.OIDCViewerGroups) != ""
		var role string
		var allowed bool
		if invited, ok := s.lookupAuthorizedUserByEmail(claims.Email); ok {
			role = invited.Role
			allowed = true
		} else {
			role, allowed = s.resolveExternalRole(claims.Email, groups, hasAllowlist)
		}
		if !allowed {
			return authPrincipal{}, false
		}
		u, err := s.upsertExternalUser("cfaccess:"+claims.Subject, identity, claims.Email, claims.Name, role)
		if err != nil {
			return authPrincipal{}, false
		}
		return u.toPrincipal("proxy"), true
	}

	// Mode B: Trusted reverse-proxy identity header (+ optional X-Proxy-Secret).
	if !s.isTrustedProxy(r) {
		return authPrincipal{}, false
	}
	if secret := strings.TrimSpace(s.AuthProxySecret); secret != "" {
		got := strings.TrimSpace(r.Header.Get("X-Proxy-Secret"))
		if len(got) != len(secret) || subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
			return authPrincipal{}, false
		}
	}
	userHeader := strings.TrimSpace(s.AuthProxyHeader)
	rawUser := strings.TrimSpace(r.Header.Get(userHeader))
	if rawUser == "" || len(rawUser) > 160 || strings.ContainsAny(rawUser, "\r\n") {
		return authPrincipal{}, false
	}
	var groups []string
	if gh := strings.TrimSpace(s.AuthProxyGroupsHeader); gh != "" {
		for _, part := range strings.Split(r.Header.Get(gh), ",") {
			if g := strings.TrimSpace(part); g != "" {
				groups = append(groups, g)
			}
		}
	}
	email := ""
	if strings.Contains(rawUser, "@") {
		email = strings.ToLower(rawUser)
	}
	hasAllowlist := strings.TrimSpace(s.OIDCAllowedEmails) != "" ||
		strings.TrimSpace(s.OIDCAllowedDomains) != "" ||
		strings.TrimSpace(s.OIDCAdminGroups) != "" ||
		strings.TrimSpace(s.OIDCMemberGroups) != "" ||
		strings.TrimSpace(s.OIDCViewerGroups) != ""
	var role string
	var allowed bool
	if invited, ok := s.lookupAuthorizedUserByEmail(email); ok {
		role = invited.Role
		allowed = true
	} else {
		role, allowed = s.resolveExternalRole(email, groups, hasAllowlist)
	}
	if !allowed {
		return authPrincipal{}, false
	}
	u, err := s.upsertExternalUser("proxy:"+strings.ToLower(rawUser), rawUser, email, rawUser, role)
	if err != nil {
		return authPrincipal{}, false
	}
	return u.toPrincipal("proxy"), true
}

// First-run Setup Mode onboarding (creates initial admin in state/users.json).
func (s *Server) initSetupMode() string {
	if !s.SetupMode || s.Auth != "" || s.hasStoredUsers() {
		return ""
	}
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	tok := hex.EncodeToString(raw[:])
	s.setupMu.Lock()
	s.setupTokenHash = hashTokenSecret(tok)
	s.setupExpiresAt = time.Now().Add(setupTokenTTL)
	s.setupMu.Unlock()
	log.Printf("[auth-setup] First-run setup mode active for 15m. Open /login and enter setup token: %s", tok)
	return tok
}

func (s *Server) isSetupModeActive() bool {
	if !s.SetupMode || s.Auth != "" || s.hasStoredUsers() {
		return false
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	return s.setupTokenHash != "" && time.Now().Before(s.setupExpiresAt)
}

func (s *Server) serveAuthSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	if !s.isSetupModeActive() {
		http.Error(w, "First-run setup is not active or has already completed", http.StatusConflict)
		return
	}
	ip := s.clientIP(r)
	now := time.Now()
	if blocked, retryAfter := s.isAuthRateLimited(ip, now); blocked {
		w.Header().Set("Retry-After", fmt.Sprintf("%d", retryAfter))
		http.Error(w, "Too many setup attempts; try again later", http.StatusTooManyRequests)
		return
	}
	var req struct {
		SetupToken string `json:"setupToken"`
		Username   string `json:"username"`
		Email      string `json:"email"`
		Password   string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
		http.Error(w, "Invalid setup payload", http.StatusBadRequest)
		return
	}
	gotHash := hashTokenSecret(strings.TrimSpace(req.SetupToken))
	s.setupMu.Lock()
	wantHash := s.setupTokenHash
	exp := s.setupExpiresAt
	s.setupMu.Unlock()
	if wantHash == "" || !now.Before(exp) || len(gotHash) != len(wantHash) || subtle.ConstantTimeCompare([]byte(gotHash), []byte(wantHash)) != 1 {
		s.recordAuthFailure(ip, now)
		http.Error(w, "Invalid or expired setup token", http.StatusUnauthorized)
		return
	}
	username := strings.TrimSpace(req.Username)
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" && strings.Contains(username, "@") {
		email = strings.ToLower(username)
	}
	if username == "" && email != "" {
		username = email
	}
	if username == "" || len(username) > 64 || strings.ContainsAny(username, " \t\r\n|:") {
		http.Error(w, "Username must be 1-64 characters without spaces or colons", http.StatusBadRequest)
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

	var idBuf [8]byte
	_, _ = rand.Read(idBuf[:])
	ts := now.Unix()
	u := authUser{
		ID:           "u_" + hex.EncodeToString(idBuf[:]),
		Subject:      "local:" + strings.ToLower(username),
		Username:     username,
		Email:        email,
		DisplayName:  username,
		Role:         roleAdmin,
		Status:       "active",
		PasswordHash: hashed,
		CreatedAt:    ts,
		UpdatedAt:    ts,
	}
	s.usersMu.Lock()
	s.ensureUsersLoadedLocked()
	if len(s.users) > 0 {
		s.usersMu.Unlock()
		http.Error(w, "Initial admin account already exists", http.StatusConflict)
		return
	}
	s.users[u.ID] = u
	saveErr := s.saveUsersLocked()
	s.usersMu.Unlock()
	if saveErr != nil {
		http.Error(w, saveErr.Error(), http.StatusInternalServerError)
		return
	}

	s.setupMu.Lock()
	s.setupTokenHash = ""
	s.setupExpiresAt = time.Time{}
	s.setupMu.Unlock()
	s.clearAuthFailures(ip)

	p := u.toPrincipal("local")
	cookieExp := now.Add(authSessionTTL)
	token := s.signPrincipalSessionToken(p, cookieExp.Unix(), ip, r.UserAgent())
	http.SetCookie(w, &http.Cookie{
		Name:     authSessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  cookieExp,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.isRequestHTTPS(r),
	})
	s.recordAudit(r, "auth_setup_completed", map[string]any{"userId": u.ID, "username": u.Username})
	writeJSON(w, map[string]any{"ok": true, "user": u.toPublic()})
}

// RunAuthCLI provides local break-glass administration commands:
//   - cloud-torrent auth hash-password [password]
//   - cloud-torrent auth reset-admin --config-path <path> [--username admin] [--password <pw>]
func RunAuthCLI(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: cloud-torrent auth <hash-password|reset-admin> [flags]")
	}
	switch args[0] {
	case "hash-password":
		var pw string
		if len(args) >= 2 {
			pw = args[1]
		} else {
			raw, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
			if err != nil {
				return err
			}
			pw = strings.TrimSpace(string(raw))
		}
		if len(pw) < 8 {
			return errors.New("password must be at least 8 characters")
		}
		hashed, err := HashPasswordPBKDF2(pw)
		if err != nil {
			return err
		}
		fmt.Println(hashed)
		return nil
	case "reset-admin":
		fs := flag.NewFlagSet("reset-admin", flag.ContinueOnError)
		cfgPath := fs.String("config-path", filepath.Join("config", "cloud-torrent.json"), "Configuration file path")
		username := fs.String("username", "admin", "Admin username or email")
		emailFlag := fs.String("email", "", "Optional admin email (also enables matching OAuth social sign-in)")
		password := fs.String("password", "", "New admin password (min 8 chars; random if omitted)")
		stateKeyFile := fs.String("state-key-file", "", "Optional state encryption key file")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		absCfg, err := filepath.Abs(*cfgPath)
		if err != nil {
			return err
		}
		pw := strings.TrimSpace(*password)
		generated := false
		if pw == "" {
			var buf [12]byte
			if _, err := rand.Read(buf[:]); err != nil {
				return err
			}
			pw = hex.EncodeToString(buf[:])
			generated = true
		}
		if len(pw) < 8 {
			return errors.New("password must be at least 8 characters")
		}
		hashed, err := HashPasswordPBKDF2(pw)
		if err != nil {
			return err
		}
		cleanEmail := strings.ToLower(strings.TrimSpace(*emailFlag))
		if cleanEmail == "" && strings.Contains(*username, "@") {
			cleanEmail = strings.ToLower(strings.TrimSpace(*username))
		}
		srv := &Server{ConfigPath: absCfg, StateKeyFile: *stateKeyFile}
		srv.usersMu.Lock()
		srv.ensureUsersLoadedLocked()
		now := time.Now().Unix()
		var target authUser
		found := false
		for _, u := range srv.users {
			if strings.EqualFold(u.Username, *username) || (cleanEmail != "" && strings.EqualFold(u.Email, cleanEmail)) {
				target = u
				found = true
				break
			}
		}
		if !found {
			var idBuf [8]byte
			_, _ = rand.Read(idBuf[:])
			target = authUser{
				ID:          "u_" + hex.EncodeToString(idBuf[:]),
				Subject:     "local:" + strings.ToLower(*username),
				Username:    *username,
				DisplayName: *username,
				CreatedAt:   now,
			}
		}
		if cleanEmail != "" {
			target.Email = cleanEmail
		}
		target.Role = roleAdmin
		target.Status = "active"
		target.Disabled = false
		target.PasswordHash = hashed
		target.UpdatedAt = now
		srv.users[target.ID] = target
		saveErr := srv.saveUsersLocked()
		srv.usersMu.Unlock()
		if saveErr != nil {
			return saveErr
		}
		// Revoke existing sessions for this admin so stolen cookies cannot survive reset.
		srv.revokeSessionsForUser(target.ID)
		if generated {
			fmt.Printf("Reset admin %q in %s\nGenerated password: %s\n", target.Username, srv.usersFilePath(), pw)
		} else {
			fmt.Printf("Reset admin %q in %s\n", target.Username, srv.usersFilePath())
		}
		return nil
	default:
		return fmt.Errorf("unknown auth subcommand %q (expected hash-password or reset-admin)", args[0])
	}
}

// Ensure netip import stays cleanly used if extended; validate CIDR prefix helper.
var _ = netip.Prefix{}
