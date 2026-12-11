package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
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
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// OIDCConfig configures Authorization Code + PKCE login and claim mapping.
type OIDCConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       string
	GroupClaim   string
	AppClaim     string
	RoleMap      map[string]string
	AppRoleMap   map[string][]string
}

// Enabled reports whether enough OIDC settings are configured to perform SSO login.
func (c OIDCConfig) Enabled() bool {
	return strings.TrimSpace(c.Issuer) != "" &&
		strings.TrimSpace(c.ClientID) != "" &&
		strings.TrimSpace(c.RedirectURL) != ""
}

// LoadOIDCConfigFromEnv parses GW_OIDC_* environment variables.
func LoadOIDCConfigFromEnv() OIDCConfig {
	scopes := strings.TrimSpace(os.Getenv("GW_OIDC_SCOPES"))
	if scopes == "" {
		scopes = "openid profile email groups"
	}
	groupClaim := strings.TrimSpace(os.Getenv("GW_OIDC_GROUP_CLAIM"))
	if groupClaim == "" {
		groupClaim = "groups"
	}
	appClaim := strings.TrimSpace(os.Getenv("GW_OIDC_APP_CLAIM"))
	if appClaim == "" {
		appClaim = "apps"
	}
	roleMap := map[string]string{}
	if raw := strings.TrimSpace(os.Getenv("GW_OIDC_ROLE_MAP")); raw != "" {
		_ = json.Unmarshal([]byte(raw), &roleMap)
	}
	appRoleMap := map[string][]string{}
	if raw := strings.TrimSpace(os.Getenv("GW_OIDC_APP_ROLE_MAP")); raw != "" {
		_ = json.Unmarshal([]byte(raw), &appRoleMap)
	}
	return OIDCConfig{
		Issuer:       strings.TrimSpace(os.Getenv("GW_OIDC_ISSUER")),
		ClientID:     strings.TrimSpace(os.Getenv("GW_OIDC_CLIENT_ID")),
		ClientSecret: strings.TrimSpace(os.Getenv("GW_OIDC_CLIENT_SECRET")),
		RedirectURL:  strings.TrimSpace(os.Getenv("GW_OIDC_REDIRECT_URL")),
		Scopes:       scopes,
		GroupClaim:   groupClaim,
		AppClaim:     appClaim,
		RoleMap:      roleMap,
		AppRoleMap:   appRoleMap,
	}
}

type discoveryDoc struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

type jwk struct {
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

type jwksDoc struct {
	Keys []jwk `json:"keys"`
}

// OIDCProvider performs OIDC discovery, PKCE flows, and JWT ID-token verification.
type OIDCProvider struct {
	Config     OIDCConfig
	HTTPClient *http.Client
	Now        func() time.Time

	mu          sync.Mutex
	disc        *discoveryDoc
	discExpires time.Time
	keys        map[string]any
	jwksExpires time.Time
}

// NewOIDCProvider constructs an OIDC provider using cfg (and default HTTP client if nil).
func NewOIDCProvider(cfg OIDCConfig) *OIDCProvider {
	return &OIDCProvider{
		Config:     cfg,
		HTTPClient: &http.Client{Timeout: 10 * time.Second},
		Now:        time.Now,
	}
}

func (p *OIDCProvider) now() time.Time {
	if p != nil && p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *OIDCProvider) client() *http.Client {
	if p != nil && p.HTTPClient != nil {
		return p.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (p *OIDCProvider) discovery(ctx context.Context) (*discoveryDoc, error) {
	if !p.Config.Enabled() {
		return nil, errors.New("oidc not configured")
	}
	p.mu.Lock()
	if p.disc != nil && p.now().Before(p.discExpires) {
		d := p.disc
		p.mu.Unlock()
		return d, nil
	}
	p.mu.Unlock()

	wellKnown := strings.TrimRight(p.Config.Issuer, "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, wellKnown, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oidc discovery HTTP %d", resp.StatusCode)
	}
	var doc discoveryDoc
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return nil, err
	}
	if doc.Issuer == "" || doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" || doc.JWKSURI == "" {
		return nil, errors.New("incomplete oidc discovery document")
	}
	if strings.TrimRight(doc.Issuer, "/") != strings.TrimRight(p.Config.Issuer, "/") {
		return nil, fmt.Errorf("oidc discovery issuer mismatch: got %q", doc.Issuer)
	}
	p.mu.Lock()
	p.disc = &doc
	p.discExpires = p.now().Add(time.Hour)
	p.mu.Unlock()
	return &doc, nil
}

func (p *OIDCProvider) loadJWKS(ctx context.Context, jwksURI string, force bool) (map[string]any, error) {
	p.mu.Lock()
	if !force && p.keys != nil && p.now().Before(p.jwksExpires) {
		k := p.keys
		p.mu.Unlock()
		return k, nil
	}
	p.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURI, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jwks HTTP %d", resp.StatusCode)
	}
	var doc jwksDoc
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&doc); err != nil {
		return nil, err
	}
	parsed := make(map[string]any, len(doc.Keys))
	for _, k := range doc.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		pub, err := parseJWKPublicKey(k)
		if err != nil {
			continue
		}
		keyID := k.Kid
		if keyID == "" {
			keyID = "_"
		}
		parsed[keyID] = pub
	}
	p.mu.Lock()
	p.keys = parsed
	p.jwksExpires = p.now().Add(15 * time.Minute)
	p.mu.Unlock()
	return parsed, nil
}

// StartLogin creates a PKCE state record and returns the IdP authorization URL.
func (p *OIDCProvider) StartLogin(ctx context.Context, db *pgxpool.Pool, returnTo string) (string, error) {
	if db == nil {
		return "", errors.New("database required")
	}
	doc, err := p.discovery(ctx)
	if err != nil {
		return "", err
	}
	state, err := RandomToken(24)
	if err != nil {
		return "", err
	}
	nonce, err := RandomToken(24)
	if err != nil {
		return "", err
	}
	verifier, err := RandomToken(32)
	if err != nil {
		return "", err
	}
	safeReturn := sanitizeReturnTo(returnTo)
	if _, err := db.Exec(ctx,
		`INSERT INTO admin_oidc_states (state, nonce, code_verifier, return_to, expires_at) VALUES ($1, $2, $3, $4, $5)`,
		state, nonce, verifier, safeReturn, p.now().UTC().Add(10*time.Minute),
	); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	authURL, err := url.Parse(doc.AuthorizationEndpoint)
	if err != nil {
		return "", err
	}
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", p.Config.ClientID)
	q.Set("redirect_uri", p.Config.RedirectURL)
	q.Set("scope", p.Config.Scopes)
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	authURL.RawQuery = q.Encode()
	return authURL.String(), nil
}

// CompleteCallback exchanges the authorization code, verifies the ID token, and returns the resolved Identity and return_to path.
func (p *OIDCProvider) CompleteCallback(ctx context.Context, db *pgxpool.Pool, state, code string) (*Identity, string, error) {
	if db == nil || strings.TrimSpace(state) == "" || strings.TrimSpace(code) == "" {
		return nil, "/console/", ErrInvalidState
	}
	var nonce, verifier, returnTo string
	var expiresAt time.Time
	err := db.QueryRow(ctx,
		`DELETE FROM admin_oidc_states WHERE state=$1 RETURNING nonce, code_verifier, return_to, expires_at`,
		state,
	).Scan(&nonce, &verifier, &returnTo, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "/console/", ErrInvalidState
	}
	if err != nil {
		return nil, "/console/", err
	}
	if p.now().UTC().After(expiresAt) {
		return nil, "/console/", ErrInvalidState
	}
	doc, err := p.discovery(ctx)
	if err != nil {
		return nil, returnTo, err
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", p.Config.RedirectURL)
	form.Set("client_id", p.Config.ClientID)
	if p.Config.ClientSecret != "" {
		form.Set("client_secret", p.Config.ClientSecret)
	}
	form.Set("code_verifier", verifier)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, doc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, returnTo, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.client().Do(req)
	if err != nil {
		return nil, returnTo, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, returnTo, fmt.Errorf("token endpoint HTTP %d", resp.StatusCode)
	}
	var tokResp struct {
		IDToken string `json:"id_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&tokResp); err != nil {
		return nil, returnTo, err
	}
	if strings.TrimSpace(tokResp.IDToken) == "" {
		return nil, returnTo, errors.New("missing id_token in token response")
	}

	claims, err := p.verifyIDToken(ctx, doc.JWKSURI, tokResp.IDToken, nonce)
	if err != nil {
		return nil, returnTo, err
	}
	id, err := p.identityFromClaims(claims)
	if err != nil {
		return nil, returnTo, err
	}
	return id, sanitizeReturnTo(returnTo), nil
}

func (p *OIDCProvider) verifyIDToken(ctx context.Context, jwksURI, rawJWT, expectedNonce string) (map[string]any, error) {
	parts := strings.Split(rawJWT, ".")
	if len(parts) != 3 {
		return nil, errors.New("malformed id_token")
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("invalid jwt header")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return nil, errors.New("invalid jwt header json")
	}
	if hdr.Alg == "" || strings.EqualFold(hdr.Alg, "none") || strings.HasPrefix(hdr.Alg, "HS") {
		return nil, fmt.Errorf("unsupported jwt alg %q", hdr.Alg)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errors.New("invalid jwt signature")
	}

	keys, err := p.loadJWKS(ctx, jwksURI, false)
	if err != nil {
		return nil, err
	}
	pub, ok := selectKey(keys, hdr.Kid)
	if !ok {
		keys, err = p.loadJWKS(ctx, jwksURI, true)
		if err != nil {
			return nil, err
		}
		pub, ok = selectKey(keys, hdr.Kid)
		if !ok {
			return nil, errors.New("signing key not found in jwks")
		}
	}
	signingInput := []byte(parts[0] + "." + parts[1])
	if err := verifySignature(hdr.Alg, pub, signingInput, sig); err != nil {
		return nil, err
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("invalid jwt payload")
	}
	var claims map[string]any
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, errors.New("invalid jwt claims")
	}

	iss, _ := claims["iss"].(string)
	if strings.TrimRight(iss, "/") != strings.TrimRight(p.Config.Issuer, "/") {
		return nil, fmt.Errorf("invalid issuer %q", iss)
	}
	if !validAudience(claims["aud"], claims["azp"], p.Config.ClientID) {
		return nil, errors.New("invalid audience")
	}
	nowUnix := float64(p.now().UTC().Unix())
	exp, ok := claims["exp"].(float64)
	if !ok || nowUnix-30 > exp {
		return nil, errors.New("expired id_token")
	}
	if nbf, ok := claims["nbf"].(float64); ok && nowUnix+30 < nbf {
		return nil, errors.New("id_token not yet valid")
	}
	nonce, _ := claims["nonce"].(string)
	if expectedNonce == "" || nonce != expectedNonce {
		return nil, errors.New("invalid nonce")
	}
	return claims, nil
}

func (p *OIDCProvider) identityFromClaims(claims map[string]any) (*Identity, error) {
	sub, _ := claims["sub"].(string)
	email, _ := claims["email"].(string)
	name, _ := claims["name"].(string)
	if strings.TrimSpace(sub) == "" {
		return nil, errors.New("missing sub claim")
	}
	groups := extractStringList(claims[p.Config.GroupClaim])
	bestRole := ""
	bestRank := 0
	for _, g := range groups {
		role, ok := p.Config.RoleMap[g]
		if !ok || !ValidRole(role) {
			continue
		}
		if r := roleRank(role); r > bestRank {
			bestRole = role
			bestRank = r
		}
	}
	if bestRole == "" {
		return nil, ErrForbidden
	}

	var appIDs []string
	if bestRole == RoleAppOwner {
		seen := map[string]bool{}
		for _, id := range extractStringList(claims[p.Config.AppClaim]) {
			if id != "" && !seen[id] {
				seen[id] = true
				appIDs = append(appIDs, id)
			}
		}
		for _, g := range groups {
			for _, id := range p.Config.AppRoleMap[g] {
				if id != "" && !seen[id] {
					seen[id] = true
					appIDs = append(appIDs, id)
				}
			}
		}
		if len(appIDs) == 0 {
			return nil, ErrForbidden
		}
	}

	return &Identity{
		Subject:    sub,
		Email:      email,
		Name:       name,
		Role:       bestRole,
		AppIDs:     appIDs,
		AuthMethod: AuthMethodOIDC,
	}, nil
}

func selectKey(keys map[string]any, kid string) (any, bool) {
	if kid != "" {
		k, ok := keys[kid]
		return k, ok
	}
	if len(keys) == 1 {
		for _, k := range keys {
			return k, true
		}
	}
	k, ok := keys["_"]
	return k, ok
}

func parseJWKPublicKey(k jwk) (any, error) {
	switch k.Kty {
	case "RSA":
		nBytes, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			return nil, err
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil {
			return nil, err
		}
		n := new(big.Int).SetBytes(nBytes)
		var e int
		for _, b := range eBytes {
			e = e<<8 + int(b)
		}
		if e <= 1 {
			return nil, errors.New("invalid rsa exponent")
		}
		return &rsa.PublicKey{N: n, E: e}, nil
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
			return nil, fmt.Errorf("unsupported curve %q", k.Crv)
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil {
			return nil, err
		}
		yBytes, err := base64.RawURLEncoding.DecodeString(k.Y)
		if err != nil {
			return nil, err
		}
		return &ecdsa.PublicKey{
			Curve: curve,
			X:     new(big.Int).SetBytes(xBytes),
			Y:     new(big.Int).SetBytes(yBytes),
		}, nil
	case "OKP":
		if k.Crv != "Ed25519" {
			return nil, fmt.Errorf("unsupported okp curve %q", k.Crv)
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil || len(xBytes) != ed25519.PublicKeySize {
			return nil, errors.New("invalid ed25519 key")
		}
		return ed25519.PublicKey(xBytes), nil
	default:
		return nil, fmt.Errorf("unsupported jwk kty %q", k.Kty)
	}
}

func verifySignature(alg string, pub any, input, sig []byte) error {
	switch alg {
	case "RS256", "RS384", "RS512":
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return errors.New("key type mismatch")
		}
		h, sum := hashForAlg(alg, input)
		return rsa.VerifyPKCS1v15(rsaPub, h, sum, sig)
	case "PS256", "PS384", "PS512":
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return errors.New("key type mismatch")
		}
		h, sum := hashForAlg(alg, input)
		return rsa.VerifyPSS(rsaPub, h, sum, sig, nil)
	case "ES256", "ES384", "ES512":
		ecPub, ok := pub.(*ecdsa.PublicKey)
		if !ok {
			return errors.New("key type mismatch")
		}
		_, sum := hashForAlg(alg, input)
		keyBytes := (ecPub.Curve.Params().BitSize + 7) / 8
		if len(sig) != 2*keyBytes {
			return errors.New("invalid ecdsa signature length")
		}
		r := new(big.Int).SetBytes(sig[:keyBytes])
		s := new(big.Int).SetBytes(sig[keyBytes:])
		if !ecdsa.Verify(ecPub, sum, r, s) {
			return errors.New("invalid ecdsa signature")
		}
		return nil
	case "EdDSA":
		edPub, ok := pub.(ed25519.PublicKey)
		if !ok {
			return errors.New("key type mismatch")
		}
		if !ed25519.Verify(edPub, input, sig) {
			return errors.New("invalid eddsa signature")
		}
		return nil
	default:
		return fmt.Errorf("unsupported jwt alg %q", alg)
	}
}

func hashForAlg(alg string, input []byte) (crypto.Hash, []byte) {
	var h crypto.Hash
	var hasher hash.Hash
	switch {
	case strings.HasSuffix(alg, "384"):
		h = crypto.SHA384
		hasher = sha512.New384()
	case strings.HasSuffix(alg, "512"):
		h = crypto.SHA512
		hasher = sha512.New()
	default:
		h = crypto.SHA256
		hasher = sha256.New()
	}
	_, _ = hasher.Write(input)
	return h, hasher.Sum(nil)
}

func validAudience(aud any, azp any, clientID string) bool {
	if clientID == "" {
		return false
	}
	switch v := aud.(type) {
	case string:
		return v == clientID
	case []any:
		matched := false
		for _, item := range v {
			if s, ok := item.(string); ok && s == clientID {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
		if len(v) > 1 {
			if azpStr, ok := azp.(string); ok && azpStr != "" {
				return azpStr == clientID
			}
		}
		return true
	default:
		return false
	}
}

func extractStringList(raw any) []string {
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		fields := strings.Fields(strings.ReplaceAll(v, ",", " "))
		return fields
	default:
		return nil
	}
}

func sanitizeReturnTo(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "/console") || strings.HasPrefix(trimmed, "//") {
		return "/console/"
	}
	return trimmed
}
