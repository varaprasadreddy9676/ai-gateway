package auth

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func signRS256JWT(t *testing.T, priv *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdrBytes, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": kid})
	payBytes, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(hdrBytes) + "." + base64.RawURLEncoding.EncodeToString(payBytes)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestOIDCVerifyAndRoleMapping(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const kid = "k1"
	var issuerURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 issuerURL,
				"authorization_endpoint": issuerURL + "/authorize",
				"token_endpoint":         issuerURL + "/token",
				"jwks_uri":               issuerURL + "/jwks",
			})
		case "/jwks":
			eBytes := big.NewInt(int64(priv.PublicKey.E)).Bytes()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"keys": []map[string]string{{
					"kty": "RSA",
					"kid": kid,
					"use": "sig",
					"alg": "RS256",
					"n":   base64.RawURLEncoding.EncodeToString(priv.PublicKey.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(eBytes),
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	issuerURL = srv.URL

	prov := NewOIDCProvider(OIDCConfig{
		Issuer:      issuerURL,
		ClientID:    "gw-console",
		RedirectURL: "https://gw.example/admin/v1/auth/callback",
		Scopes:      "openid profile email groups",
		GroupClaim:  "groups",
		AppClaim:    "apps",
		RoleMap: map[string]string{
			"gw-admins":    RoleAdmin,
			"gw-operators": RoleOperator,
			"gw-viewers":   RoleViewer,
			"app-owners":   RoleAppOwner,
		},
	})

	doc, err := prov.discovery(t.Context())
	if err != nil {
		t.Fatalf("discovery failed: %v", err)
	}

	now := time.Now().UTC()
	validTok := signRS256JWT(t, priv, kid, map[string]any{
		"iss":    issuerURL,
		"aud":    "gw-console",
		"sub":    "user-1",
		"email":  "op@example.com",
		"name":   "Operator One",
		"nonce":  "n-123",
		"exp":    now.Add(10 * time.Minute).Unix(),
		"iat":    now.Unix(),
		"groups": []string{"gw-viewers", "gw-operators"},
	})
	claims, err := prov.verifyIDToken(t.Context(), doc.JWKSURI, validTok, "n-123")
	if err != nil {
		t.Fatalf("verifyIDToken failed: %v", err)
	}
	id, err := prov.identityFromClaims(claims)
	if err != nil {
		t.Fatalf("identityFromClaims failed: %v", err)
	}
	if id.Role != RoleOperator {
		t.Fatalf("expected operator highest matching role, got %q", id.Role)
	}
	if id.ActorLabel() != "op@example.com" {
		t.Fatalf("expected actor email, got %q", id.ActorLabel())
	}

	// Nonce mismatch must fail
	if _, err := prov.verifyIDToken(t.Context(), doc.JWKSURI, validTok, "wrong-nonce"); err == nil {
		t.Fatal("expected nonce mismatch error")
	}

	// Audience mismatch must fail
	badAud := signRS256JWT(t, priv, kid, map[string]any{
		"iss":   issuerURL,
		"aud":   "other-client",
		"sub":   "user-1",
		"nonce": "n-123",
		"exp":   now.Add(10 * time.Minute).Unix(),
	})
	if _, err := prov.verifyIDToken(t.Context(), doc.JWKSURI, badAud, "n-123"); err == nil {
		t.Fatal("expected bad audience error")
	}

	// Expired token must fail
	expired := signRS256JWT(t, priv, kid, map[string]any{
		"iss":   issuerURL,
		"aud":   "gw-console",
		"sub":   "user-1",
		"nonce": "n-123",
		"exp":   now.Add(-5 * time.Minute).Unix(),
	})
	if _, err := prov.verifyIDToken(t.Context(), doc.JWKSURI, expired, "n-123"); err == nil {
		t.Fatal("expected expired id_token error")
	}

	// Unmapped groups must deny by default
	_, err = prov.identityFromClaims(map[string]any{"sub": "u2", "groups": []string{"unrelated"}})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for unmapped group, got %v", err)
	}

	// Unknown role in RoleMap must deny
	prov.Config.RoleMap["evil"] = "superadmin"
	_, err = prov.identityFromClaims(map[string]any{"sub": "u3", "groups": []string{"evil"}})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for unknown role, got %v", err)
	}

	// app-owner gets AppIDs from AppClaim
	idOwner, err := prov.identityFromClaims(map[string]any{
		"sub":    "owner-1",
		"email":  "owner@example.com",
		"groups": []string{"app-owners"},
		"apps":   []string{"app-a", "app-b"},
	})
	if err != nil {
		t.Fatalf("app-owner failed: %v", err)
	}
	if idOwner.Role != RoleAppOwner || !idOwner.CanAccessApp("app-a") || idOwner.CanAccessApp("app-c") {
		t.Fatalf("unexpected app-owner scope: %+v", idOwner)
	}
}

func TestSanitizeReturnToAndCSRF(t *testing.T) {
	if got := sanitizeReturnTo("https://evil.com"); got != "/console/" {
		t.Fatalf("expected safe redirect, got %q", got)
	}
	if got := sanitizeReturnTo("//evil.com"); got != "/console/" {
		t.Fatalf("expected safe redirect for //, got %q", got)
	}
	if got := sanitizeReturnTo("/console/activity?tab=tasks"); got != "/console/activity?tab=tasks" {
		t.Fatalf("unexpected sanitize result %q", got)
	}
	if !ValidateCSRF("abc", "abc") || ValidateCSRF("abc", "def") || ValidateCSRF("", "") {
		t.Fatal("csrf validation failed expectations")
	}
	_ = url.URL{}
}
