package server

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type jwksCacheEntry struct {
	keys      map[string]crypto.PublicKey
	fetchedAt time.Time
}

type jwksStore struct {
	mu      sync.Mutex
	entries map[string]jwksCacheEntry
}

type jwkDocument struct {
	Keys []jwkKey `json:"keys"`
}

type jwkKey struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func parseJWKPublicKey(k jwkKey) (crypto.PublicKey, error) {
	switch k.Kty {
	case "RSA":
		nBytes, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil || len(nBytes) < 128 {
			return nil, errors.New("invalid RSA modulus in JWK")
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil || len(eBytes) == 0 || len(eBytes) > 8 {
			return nil, errors.New("invalid RSA exponent in JWK")
		}
		var eVal int
		for _, b := range eBytes {
			eVal = (eVal << 8) | int(b)
		}
		if eVal < 3 {
			return nil, errors.New("invalid RSA exponent value")
		}
		return &rsa.PublicKey{
			N: new(big.Int).SetBytes(nBytes),
			E: eVal,
		}, nil
	case "EC":
		var curve elliptic.Curve
		switch k.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		case "P-521":
			curve = elliptic.P521()
		default:
			return nil, fmt.Errorf("unsupported EC curve %q", k.Crv)
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil {
			return nil, errors.New("invalid EC X coordinate")
		}
		yBytes, err := base64.RawURLEncoding.DecodeString(k.Y)
		if err != nil {
			return nil, errors.New("invalid EC Y coordinate")
		}
		x := new(big.Int).SetBytes(xBytes)
		y := new(big.Int).SetBytes(yBytes)
		if !curve.IsOnCurve(x, y) {
			return nil, errors.New("EC JWK point is not on curve")
		}
		return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
	default:
		return nil, fmt.Errorf("unsupported JWK key type %q", k.Kty)
	}
}

func (s *Server) authHTTPClient() *http.Client {
	if s.authOutboundClient != nil {
		return s.authOutboundClient
	}
	return s.httpClient()
}

func (s *Server) fetchJWKSKey(ctx context.Context, jwksURL, kid string) (crypto.PublicKey, error) {
	const jwksTTL = 15 * time.Minute
	now := time.Now()
	s.jwks.mu.Lock()
	if s.jwks.entries == nil {
		s.jwks.entries = make(map[string]jwksCacheEntry)
	}
	if entry, ok := s.jwks.entries[jwksURL]; ok && now.Sub(entry.fetchedAt) < jwksTTL {
		if key, found := selectJWK(entry.keys, kid); found {
			s.jwks.mu.Unlock()
			return key, nil
		}
	}
	s.jwks.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.authHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch JWKS: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("JWKS endpoint returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return nil, err
	}
	var doc jwkDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("decode JWKS: %w", err)
	}
	parsed := make(map[string]crypto.PublicKey, len(doc.Keys))
	for i, k := range doc.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		pub, err := parseJWKPublicKey(k)
		if err != nil {
			continue
		}
		keyID := k.Kid
		if keyID == "" {
			keyID = fmt.Sprintf("_idx_%d", i)
		}
		parsed[keyID] = pub
	}
	if len(parsed) == 0 {
		return nil, errors.New("JWKS contained no usable signing keys")
	}

	s.jwks.mu.Lock()
	s.jwks.entries[jwksURL] = jwksCacheEntry{keys: parsed, fetchedAt: now}
	s.jwks.mu.Unlock()

	key, found := selectJWK(parsed, kid)
	if !found {
		return nil, fmt.Errorf("signing key %q not found in JWKS", kid)
	}
	return key, nil
}

func selectJWK(keys map[string]crypto.PublicKey, kid string) (crypto.PublicKey, bool) {
	if kid != "" {
		k, ok := keys[kid]
		return k, ok
	}
	if len(keys) == 1 {
		for _, k := range keys {
			return k, true
		}
	}
	return nil, false
}

type verifiedJWTClaims struct {
	Issuer   string
	Subject  string
	Email    string
	Name     string
	Nonce    string
	Audience []string
	Groups   []string
	Exp      int64
	Nbf      int64
	Raw      map[string]any
}

func (s *Server) verifyJWTWithJWKS(
	ctx context.Context,
	token string,
	jwksURL string,
	expectedIssuer string,
	expectedAudience string,
) (verifiedJWTClaims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return verifiedJWTClaims{}, errors.New("malformed JWT")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return verifiedJWTClaims{}, errors.New("invalid JWT header encoding")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return verifiedJWTClaims{}, errors.New("invalid JWT header JSON")
	}
	if header.Alg == "" || strings.EqualFold(header.Alg, "none") {
		return verifiedJWTClaims{}, errors.New("unsupported JWT algorithm")
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return verifiedJWTClaims{}, errors.New("invalid JWT signature encoding")
	}
	pub, err := s.fetchJWKSKey(ctx, jwksURL, header.Kid)
	if err != nil {
		return verifiedJWTClaims{}, err
	}
	signingInput := []byte(parts[0] + "." + parts[1])
	if err := verifyJWTSignature(header.Alg, pub, signingInput, sigBytes); err != nil {
		return verifiedJWTClaims{}, err
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return verifiedJWTClaims{}, errors.New("invalid JWT payload encoding")
	}
	var raw map[string]any
	if err := json.Unmarshal(payloadBytes, &raw); err != nil {
		return verifiedJWTClaims{}, errors.New("invalid JWT claims JSON")
	}
	claims := parseJWTClaimsMap(raw)
	now := time.Now().Unix()
	const clockSkew = 60
	if claims.Exp <= 0 || now-clockSkew >= claims.Exp {
		return verifiedJWTClaims{}, errors.New("JWT has expired")
	}
	if claims.Nbf > 0 && now+clockSkew < claims.Nbf {
		return verifiedJWTClaims{}, errors.New("JWT is not valid yet")
	}
	if expectedIssuer != "" {
		gotIss := strings.TrimRight(claims.Issuer, "/")
		wantIss := strings.TrimRight(expectedIssuer, "/")
		if gotIss != wantIss {
			return verifiedJWTClaims{}, fmt.Errorf("JWT issuer mismatch: got %q", claims.Issuer)
		}
	}
	if expectedAudience != "" && !slices.Contains(claims.Audience, expectedAudience) {
		return verifiedJWTClaims{}, errors.New("JWT audience mismatch")
	}
	return claims, nil
}

func verifyJWTSignature(alg string, pub crypto.PublicKey, signingInput, sig []byte) error {
	var hashAlg crypto.Hash
	var newHasher func() hash.Hash
	switch alg {
	case "RS256", "ES256":
		hashAlg, newHasher = crypto.SHA256, sha256.New
	case "RS384", "ES384":
		hashAlg, newHasher = crypto.SHA384, sha512.New384
	case "RS512", "ES512":
		hashAlg, newHasher = crypto.SHA512, sha512.New
	default:
		return fmt.Errorf("unsupported JWT algorithm %q", alg)
	}
	h := newHasher()
	_, _ = h.Write(signingInput)
	digest := h.Sum(nil)

	if strings.HasPrefix(alg, "RS") {
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return errors.New("JWT algorithm requires an RSA public key")
		}
		return rsa.VerifyPKCS1v15(rsaPub, hashAlg, digest, sig)
	}
	ecPub, ok := pub.(*ecdsa.PublicKey)
	if !ok {
		return errors.New("JWT algorithm requires an ECDSA public key")
	}
	keySize := (ecPub.Curve.Params().BitSize + 7) / 8
	if len(sig) != 2*keySize {
		return errors.New("invalid ECDSA JWT signature length")
	}
	r := new(big.Int).SetBytes(sig[:keySize])
	sVal := new(big.Int).SetBytes(sig[keySize:])
	if !ecdsa.Verify(ecPub, digest, r, sVal) {
		return errors.New("ECDSA JWT signature verification failed")
	}
	return nil
}

func parseJWTClaimsMap(raw map[string]any) verifiedJWTClaims {
	str := func(k string) string {
		if v, ok := raw[k].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	num := func(k string) int64 {
		switch v := raw[k].(type) {
		case float64:
			return int64(v)
		case int64:
			return v
		default:
			return 0
		}
	}
	var aud []string
	switch v := raw["aud"].(type) {
	case string:
		if v != "" {
			aud = []string{v}
		}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				aud = append(aud, s)
			}
		}
	}
	var groups []string
	for _, field := range []string{"groups", "roles"} {
		switch v := raw[field].(type) {
		case []any:
			for _, item := range v {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					groups = append(groups, strings.TrimSpace(s))
				}
			}
		case string:
			for _, part := range strings.Split(v, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					groups = append(groups, trimmed)
				}
			}
		}
	}
	name := str("name")
	if name == "" {
		name = str("preferred_username")
	}
	return verifiedJWTClaims{
		Issuer:   str("iss"),
		Subject:  str("sub"),
		Email:    strings.ToLower(str("email")),
		Name:     name,
		Nonce:    str("nonce"),
		Audience: aud,
		Groups:   groups,
		Exp:      num("exp"),
		Nbf:      num("nbf"),
		Raw:      raw,
	}
}
