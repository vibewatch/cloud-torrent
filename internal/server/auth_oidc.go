package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	oauthStateCookieName = "ct_oauth_state"
	oauthTransactionTTL  = 5 * time.Minute
	oauthMaxPending      = 128
	oidcDiscoveryTTL     = time.Hour
)

type oidcDiscoveryDoc struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

type oauthPendingState struct {
	State        string
	Nonce        string
	CodeVerifier string
	ExpiresAt    time.Time
}

func (s *Server) oidcEnabled() bool {
	if strings.TrimSpace(s.OIDCClientID) == "" {
		return false
	}
	provider := strings.ToLower(strings.TrimSpace(s.OIDCProvider))
	if provider == "github" || provider == "google" {
		return true
	}
	return strings.TrimSpace(s.OIDCIssuer) != ""
}

func (s *Server) effectiveOIDCProviderName() string {
	p := strings.ToLower(strings.TrimSpace(s.OIDCProvider))
	switch p {
	case "github":
		return "GitHub"
	case "google":
		return "Google"
	default:
		if iss := strings.TrimSpace(s.OIDCIssuer); iss != "" {
			if u, err := url.Parse(iss); err == nil && u.Host != "" {
				return u.Host
			}
		}
		return "SSO / OIDC"
	}
}

func (s *Server) canonicalPublicBaseURL(r *http.Request) string {
	if raw := strings.TrimSpace(s.PublicURL); raw != "" {
		if u, err := url.Parse(raw); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil {
			return strings.TrimRight(strings.ToLower(u.Scheme)+"://"+u.Host+u.Path, "/")
		}
	}
	return s.requestOriginBaseURL(r)
}

func (s *Server) oauthRedirectURI(r *http.Request) string {
	return s.canonicalPublicBaseURL(r) + "/api/auth/oauth/callback"
}

func (s *Server) resolveOIDCConfig(ctx context.Context) (oidcDiscoveryDoc, bool, error) {
	provider := strings.ToLower(strings.TrimSpace(s.OIDCProvider))
	if provider == "github" {
		return oidcDiscoveryDoc{
			Issuer:                "https://github.com",
			AuthorizationEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:         "https://github.com/login/oauth/access_token",
			UserinfoEndpoint:      "https://api.github.com/user",
		}, true, nil
	}

	issuer := strings.TrimRight(strings.TrimSpace(s.OIDCIssuer), "/")
	if issuer == "" && provider == "google" {
		issuer = "https://accounts.google.com"
	}
	if issuer == "" {
		return oidcDiscoveryDoc{}, false, errors.New("OIDC issuer is not configured")
	}

	s.oidcMu.Lock()
	if s.oidcDocIssuer == issuer && time.Since(s.oidcDocFetchedAt) < oidcDiscoveryTTL && s.oidcDoc.AuthorizationEndpoint != "" {
		doc := s.oidcDoc
		s.oidcMu.Unlock()
		return doc, false, nil
	}
	s.oidcMu.Unlock()

	wellKnown := issuer + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, wellKnown, nil)
	if err != nil {
		return oidcDiscoveryDoc{}, false, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.authHTTPClient().Do(req)
	if err != nil {
		return oidcDiscoveryDoc{}, false, fmt.Errorf("OIDC discovery failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return oidcDiscoveryDoc{}, false, fmt.Errorf("OIDC discovery returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if err != nil {
		return oidcDiscoveryDoc{}, false, err
	}
	var doc oidcDiscoveryDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return oidcDiscoveryDoc{}, false, fmt.Errorf("decode OIDC discovery: %w", err)
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" || doc.JWKSURI == "" {
		return oidcDiscoveryDoc{}, false, errors.New("OIDC discovery document missing required endpoints")
	}
	if doc.Issuer == "" {
		doc.Issuer = issuer
	}

	s.oidcMu.Lock()
	s.oidcDoc = doc
	s.oidcDocIssuer = issuer
	s.oidcDocFetchedAt = time.Now()
	s.oidcMu.Unlock()
	return doc, false, nil
}

func randomURLSafeString(byteLen int) (string, error) {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func pkceS256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (s *Server) signOAuthStateCookie(state string) string {
	mac := hmac.New(sha256.New, s.sessionSecret())
	mac.Write([]byte("oauth_state|" + state))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) serveOAuthStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	if !s.oidcEnabled() {
		http.Error(w, "OAuth / OIDC login is not configured", http.StatusNotFound)
		return
	}
	doc, isGitHub, err := s.resolveOIDCConfig(r.Context())
	if err != nil {
		http.Error(w, "Unable to initialize OAuth provider: "+err.Error(), http.StatusBadGateway)
		return
	}
	state, err := randomURLSafeString(32)
	if err != nil {
		http.Error(w, "Unable to generate OAuth state", http.StatusInternalServerError)
		return
	}
	nonce, err := randomURLSafeString(32)
	if err != nil {
		http.Error(w, "Unable to generate OAuth nonce", http.StatusInternalServerError)
		return
	}
	verifier, err := randomURLSafeString(32)
	if err != nil {
		http.Error(w, "Unable to generate PKCE verifier", http.StatusInternalServerError)
		return
	}
	now := time.Now()
	exp := now.Add(oauthTransactionTTL)

	s.oidcMu.Lock()
	if s.oauthPending == nil {
		s.oauthPending = make(map[string]oauthPendingState)
	}
	for k, v := range s.oauthPending {
		if !v.ExpiresAt.After(now) {
			delete(s.oauthPending, k)
		}
	}
	if len(s.oauthPending) >= oauthMaxPending {
		s.oidcMu.Unlock()
		http.Error(w, "Too many pending OAuth logins; retry shortly", http.StatusTooManyRequests)
		return
	}
	s.oauthPending[hashTokenSecret(state)] = oauthPendingState{
		State:        state,
		Nonce:        nonce,
		CodeVerifier: verifier,
		ExpiresAt:    exp,
	}
	s.oidcMu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookieName,
		Value:    s.signOAuthStateCookie(state),
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode, // Required for top-level cross-site OAuth redirect callbacks.
		Secure:   s.isRequestHTTPS(r),
	})

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", strings.TrimSpace(s.OIDCClientID))
	q.Set("redirect_uri", s.oauthRedirectURI(r))
	q.Set("state", state)
	q.Set("code_challenge", pkceS256Challenge(verifier))
	q.Set("code_challenge_method", "S256")
	if isGitHub {
		q.Set("scope", "read:user user:email")
	} else {
		q.Set("scope", "openid email profile")
		q.Set("nonce", nonce)
	}

	target := doc.AuthorizationEndpoint
	if strings.Contains(target, "?") {
		target += "&" + q.Encode()
	} else {
		target += "?" + q.Encode()
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *Server) serveOAuthCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	if !s.oidcEnabled() {
		http.NotFound(w, r)
		return
	}
	clearStateCookie := func() {
		http.SetCookie(w, &http.Cookie{
			Name:     oauthStateCookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   s.isRequestHTTPS(r),
		})
	}
	defer clearStateCookie()

	if errParam := strings.TrimSpace(r.URL.Query().Get("error")); errParam != "" {
		http.Error(w, "OAuth sign-in cancelled or failed: "+errParam, http.StatusUnauthorized)
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	if code == "" || state == "" {
		http.Error(w, "Missing OAuth code or state", http.StatusBadRequest)
		return
	}
	stateCookie, err := r.Cookie(oauthStateCookieName)
	if err != nil || stateCookie == nil {
		http.Error(w, "Missing OAuth state cookie", http.StatusUnauthorized)
		return
	}
	wantCookie := s.signOAuthStateCookie(state)
	if len(stateCookie.Value) != len(wantCookie) || subtle.ConstantTimeCompare([]byte(stateCookie.Value), []byte(wantCookie)) != 1 {
		http.Error(w, "Invalid OAuth state", http.StatusUnauthorized)
		return
	}

	stateKey := hashTokenSecret(state)
	s.oidcMu.Lock()
	pending, ok := s.oauthPending[stateKey]
	if ok {
		delete(s.oauthPending, stateKey)
	}
	s.oidcMu.Unlock()
	if !ok || !pending.ExpiresAt.After(time.Now()) {
		http.Error(w, "OAuth login state expired; please retry", http.StatusUnauthorized)
		return
	}

	doc, isGitHub, err := s.resolveOIDCConfig(r.Context())
	if err != nil {
		http.Error(w, "OAuth provider discovery failed", http.StatusBadGateway)
		return
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", s.oauthRedirectURI(r))
	form.Set("client_id", strings.TrimSpace(s.OIDCClientID))
	form.Set("code_verifier", pending.CodeVerifier)
	if secret := strings.TrimSpace(s.OIDCClientSecret); secret != "" {
		form.Set("client_secret", secret)
	}
	tokReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, doc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		http.Error(w, "Invalid token exchange request", http.StatusInternalServerError)
		return
	}
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokReq.Header.Set("Accept", "application/json")
	tokResp, err := s.authHTTPClient().Do(tokReq)
	if err != nil {
		http.Error(w, "OAuth token exchange failed", http.StatusBadGateway)
		return
	}
	tokData, _ := io.ReadAll(io.LimitReader(tokResp.Body, 128<<10))
	tokResp.Body.Close()
	if tokResp.StatusCode != http.StatusOK {
		http.Error(w, fmt.Sprintf("OAuth token endpoint returned HTTP %d", tokResp.StatusCode), http.StatusUnauthorized)
		return
	}
	var tokenPayload struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
		TokenType   string `json:"token_type"`
	}
	if err := json.Unmarshal(tokData, &tokenPayload); err != nil {
		http.Error(w, "Invalid OAuth token response", http.StatusBadGateway)
		return
	}

	var subject, username, email, displayName string
	var emailVerified bool
	var groups []string
	if isGitHub {
		if tokenPayload.AccessToken == "" {
			http.Error(w, "GitHub OAuth did not return an access token", http.StatusUnauthorized)
			return
		}
		var ghErr error
		subject, username, email, displayName, emailVerified, ghErr = s.fetchGitHubIdentity(r.Context(), tokenPayload.AccessToken)
		if ghErr != nil {
			http.Error(w, "Unable to verify GitHub profile: "+ghErr.Error(), http.StatusBadGateway)
			return
		}
	} else {
		if tokenPayload.IDToken == "" {
			http.Error(w, "OIDC provider did not return an id_token", http.StatusUnauthorized)
			return
		}
		claims, verifyErr := s.verifyJWTWithJWKS(r.Context(), tokenPayload.IDToken, doc.JWKSURI, doc.Issuer, strings.TrimSpace(s.OIDCClientID))
		if verifyErr != nil {
			s.recordAudit(r, "auth_oauth_invalid_token", map[string]any{"error": verifyErr.Error()})
			http.Error(w, "ID token verification failed: "+verifyErr.Error(), http.StatusUnauthorized)
			return
		}
		if claims.Nonce == "" || subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(pending.Nonce)) != 1 {
			http.Error(w, "ID token nonce mismatch", http.StatusUnauthorized)
			return
		}
		if claims.Subject == "" {
			http.Error(w, "ID token missing subject claim", http.StatusUnauthorized)
			return
		}
		subject = "oidc:" + strings.TrimRight(doc.Issuer, "/") + ":" + claims.Subject
		email = claims.Email
		// Treat email_verified as true if explicitly true, or if the provider does not
		// emit the email_verified claim at all (some self-hosted IdPs omit it); reject explicit false!
		if rawVerified, hasClaim := claims.Raw["email_verified"]; hasClaim {
			emailVerified, _ = rawVerified.(bool)
		} else {
			emailVerified = email != ""
		}
		displayName = claims.Name
		username = email
		if username == "" {
			username = claims.Name
		}
		if username == "" {
			username = claims.Subject
		}
		groups = claims.Groups
	}

	// Admission order:
	// 1. Admin-invited or pre-existing user matching verified email (auto-claims invite!)
	// 2. Explicit OIDC email/domain/group allowlist (default-deny otherwise!)
	var role string
	var allowed bool
	if emailVerified {
		if invitedUser, ok := s.lookupAuthorizedUserByEmail(email); ok {
			role = invitedUser.Role
			allowed = true
		}
	}
	if !allowed {
		role, allowed = s.resolveExternalRole(email, groups, true)
	}
	if !allowed {
		s.recordMetricEvent("auth_login_failed")
		s.recordAudit(r, "auth_oauth_denied", map[string]any{"email": email, "username": username})
		http.Error(w, "This account is not authorized to access this Cloud Torrent server", http.StatusForbidden)
		return
	}

	userRec, err := s.upsertExternalUser(subject, username, email, displayName, role)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	p := userRec.toPrincipal("oidc")
	exp := time.Now().Add(authSessionTTL)
	sessionToken := s.signPrincipalSessionToken(p, exp.Unix(), s.clientIP(r), r.UserAgent())
	http.SetCookie(w, &http.Cookie{
		Name:     authSessionCookieName,
		Value:    sessionToken,
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.isRequestHTTPS(r),
	})
	s.recordMetricEvent("auth_login_ok")
	s.recordAudit(r, "auth_oauth_success", map[string]any{"userId": userRec.ID, "username": userRec.Username, "role": userRec.Role})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) fetchGitHubIdentity(ctx context.Context, accessToken string) (subject, username, email, displayName string, emailVerified bool, err error) {
	client := s.authHTTPClient()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user", nil)
	if err != nil {
		return "", "", "", "", false, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Cloud-Torrent")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", "", "", false, err
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", "", "", false, fmt.Errorf("GitHub user API returned HTTP %d", resp.StatusCode)
	}
	var ghUser struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if err := json.Unmarshal(data, &ghUser); err != nil || ghUser.ID == 0 {
		return "", "", "", "", false, errors.New("invalid GitHub user profile")
	}
	// Always query /user/emails to obtain a cryptographically verified email.
	eReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user/emails", nil)
	eReq.Header.Set("Authorization", "Bearer "+accessToken)
	eReq.Header.Set("Accept", "application/vnd.github+json")
	eReq.Header.Set("User-Agent", "Cloud-Torrent")
	if eResp, eErr := client.Do(eReq); eErr == nil {
		eData, _ := io.ReadAll(io.LimitReader(eResp.Body, 64<<10))
		eResp.Body.Close()
		var emails []struct {
			Email    string `json:"email"`
			Primary  bool   `json:"primary"`
			Verified bool   `json:"verified"`
		}
		if json.Unmarshal(eData, &emails) == nil {
			for _, item := range emails {
				if item.Verified && item.Primary {
					email = strings.ToLower(strings.TrimSpace(item.Email))
					emailVerified = true
					break
				}
			}
			if email == "" {
				for _, item := range emails {
					if item.Verified {
						email = strings.ToLower(strings.TrimSpace(item.Email))
						emailVerified = true
						break
					}
				}
			}
		}
	}
	if email == "" {
		email = strings.ToLower(strings.TrimSpace(ghUser.Email))
	}
	subject = "oidc:https://github.com:" + strconv.FormatInt(ghUser.ID, 10)
	username = ghUser.Login
	displayName = ghUser.Name
	if displayName == "" {
		displayName = ghUser.Login
	}
	return subject, username, email, displayName, emailVerified, nil
}
