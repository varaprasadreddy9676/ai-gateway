package api

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/auth"
)

func signTestIDToken(t *testing.T, priv *rsa.PrivateKey, kid string, claims map[string]any) string {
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

func resetAdminTestDB(t *testing.T) {
	t.Helper()
	if _, err := apiTestStore.DB.Exec(t.Context(), `TRUNCATE admin_sessions, admin_oidc_states, admin_audit, requests, sessions, task_events, tasks, profile_targets, profiles, application_accounts, app_keys, applications, accounts, services_heartbeat, engine_versions CASCADE`); err != nil {
		t.Fatal(err)
	}
}

func TestAdminRoleMatrixAndAppOwnerScope(t *testing.T) {
	if apiTestStore == nil {
		t.Skip("postgres test store unavailable")
	}
	ctx := t.Context()
	resetAdminTestDB(t)

	tokFile := filepath.Join(t.TempDir(), "admin-token")
	if err := os.WriteFile(tokFile, []byte("secret-admin-tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := &Server{Store: apiTestStore, AdminToken: tokFile}
	h := srv.Handler()

	// Seed two apps via break-glass admin bearer token
	seedApp := func(name string) string {
		req := httptest.NewRequest(http.MethodPost, "/admin/v1/applications", strings.NewReader(`{"name":"`+name+`"}`))
		req.Header.Set("Authorization", "Bearer secret-admin-tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 201 {
			t.Fatalf("seed app %s status=%d body=%s", name, rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out["id"].(string)
	}
	appA := seedApp("AppA")
	appB := seedApp("AppB")

	makeSession := func(id auth.Identity) (cookie *http.Cookie, csrf string) {
		rawTok, saved, err := auth.CreateSession(ctx, apiTestStore.DB, id, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: auth.SessionCookieName, Value: rawTok}, saved.CSRFToken
	}

	viewerCookie, viewerCSRF := makeSession(auth.Identity{Subject: "v1", Email: "viewer@example.com", Role: auth.RoleViewer, AuthMethod: auth.AuthMethodOIDC})
	opCookie, opCSRF := makeSession(auth.Identity{Subject: "o1", Email: "op@example.com", Role: auth.RoleOperator, AuthMethod: auth.AuthMethodOIDC})
	adminCookie, adminCSRF := makeSession(auth.Identity{Subject: "a1", Email: "boss@example.com", Role: auth.RoleAdmin, AuthMethod: auth.AuthMethodOIDC})
	ownerCookie, ownerCSRF := makeSession(auth.Identity{Subject: "own1", Email: "owner@example.com", Role: auth.RoleAppOwner, AppIDs: []string{appA}, AuthMethod: auth.AuthMethodOIDC})

	doReq := func(method, path, body string, c *http.Cookie, csrf string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if c != nil {
			req.AddCookie(c)
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// CSRF enforcement: cookie mutation without X-CSRF-Token returns 403 csrf_failed
	if rec := doReq(http.MethodPost, "/admin/v1/applications", `{"name":"NoCSRF"}`, adminCookie, ""); rec.Code != 403 || !strings.Contains(rec.Body.String(), "csrf_failed") {
		t.Fatalf("expected 403 csrf_failed, got %d %s", rec.Code, rec.Body.String())
	}

	// Matrix checks
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		c      *http.Cookie
		csrf   string
		want   int
	}{
		{"viewer_can_read_accounts", http.MethodGet, "/admin/v1/accounts", "", viewerCookie, viewerCSRF, 200},
		{"viewer_can_read_audit", http.MethodGet, "/admin/v1/audit", "", viewerCookie, viewerCSRF, 200},
		{"viewer_denied_create_app", http.MethodPost, "/admin/v1/applications", `{"name":"Nope"}`, viewerCookie, viewerCSRF, 403},
		{"viewer_denied_create_key", http.MethodPost, "/admin/v1/applications/" + appA + "/keys", `{}`, viewerCookie, viewerCSRF, 403},
		{"viewer_denied_refresh_engines", http.MethodPost, "/admin/v1/system/engines/refresh", `{}`, viewerCookie, viewerCSRF, 403},
		{"operator_can_create_app_no_budget", http.MethodPost, "/admin/v1/applications", `{"name":"OpApp"}`, opCookie, opCSRF, 201},
		{"operator_denied_create_app_with_budget", http.MethodPost, "/admin/v1/applications", `{"name":"OpBudget","budget_usd":10}`, opCookie, opCSRF, 403},
		{"operator_denied_update_app_budget", http.MethodPut, "/admin/v1/applications/" + appA, `{"name":"AppA","budget_usd":25}`, opCookie, opCSRF, 403},
		{"operator_denied_admin_system_refresh", http.MethodPost, "/admin/v1/system/engines/refresh", `{}`, opCookie, opCSRF, 403},
		{"admin_can_update_budget", http.MethodPut, "/admin/v1/applications/" + appA, `{"name":"AppA","budget_usd":50}`, adminCookie, adminCSRF, 200},
		{"app_owner_read_own_app", http.MethodGet, "/admin/v1/applications/" + appA + "/details", "", ownerCookie, ownerCSRF, 200},
		{"app_owner_denied_other_app", http.MethodGet, "/admin/v1/applications/" + appB + "/details", "", ownerCookie, ownerCSRF, 403},
		{"app_owner_denied_accounts", http.MethodGet, "/admin/v1/accounts", "", ownerCookie, ownerCSRF, 403},
		{"app_owner_create_own_key", http.MethodPost, "/admin/v1/applications/" + appA + "/keys", `{}`, ownerCookie, ownerCSRF, 201},
		{"app_owner_denied_other_key", http.MethodPost, "/admin/v1/applications/" + appB + "/keys", `{}`, ownerCookie, ownerCSRF, 403},
		{"app_owner_denied_other_audit", http.MethodGet, "/admin/v1/audit?app_id=" + appB, "", ownerCookie, ownerCSRF, 403},
	}
	for _, tc := range cases {
		rec := doReq(tc.method, tc.path, tc.body, tc.c, tc.csrf)
		if rec.Code != tc.want {
			t.Fatalf("%s: want status %d, got %d body=%s", tc.name, tc.want, rec.Code, rec.Body.String())
		}
	}

	// Verify OIDC actor attribution in audit log ("boss@example.com", not "admin")
	auditRec := doReq(http.MethodGet, "/admin/v1/audit?action=budget.update", "", adminCookie, adminCSRF)
	if auditRec.Code != 200 || !strings.Contains(auditRec.Body.String(), "boss@example.com") {
		t.Fatalf("expected OIDC email actor in audit log, got %s", auditRec.Body.String())
	}

	// Break-glass toggle test
	t.Setenv("GW_ADMIN_TOKEN_BREAK_GLASS", "false")
	reqBG := httptest.NewRequest(http.MethodGet, "/admin/v1/accounts", nil)
	reqBG.Header.Set("Authorization", "Bearer secret-admin-tok")
	recBG := httptest.NewRecorder()
	h.ServeHTTP(recBG, reqBG)
	if recBG.Code != 403 || !strings.Contains(recBG.Body.String(), "break_glass_disabled") {
		t.Fatalf("expected 403 break_glass_disabled, got %d %s", recBG.Code, recBG.Body.String())
	}
}

func TestOIDCLoginCallbackLogoutFlow(t *testing.T) {
	if apiTestStore == nil {
		t.Skip("postgres test store unavailable")
	}
	resetAdminTestDB(t)

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const kid = "k-e2e"
	var idpURL string
	var capturedChallenge, capturedNonce, capturedVerifier string

	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 idpURL,
				"authorization_endpoint": idpURL + "/authorize",
				"token_endpoint":         idpURL + "/token",
				"jwks_uri":               idpURL + "/jwks",
			})
		case "/jwks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"keys": []map[string]string{{
					"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256",
					"n": base64.RawURLEncoding.EncodeToString(priv.PublicKey.N.Bytes()),
					"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(priv.PublicKey.E)).Bytes()),
				}},
			})
		case "/token":
			_ = r.ParseForm()
			capturedVerifier = r.FormValue("code_verifier")
			sum := sha256.Sum256([]byte(capturedVerifier))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != capturedChallenge {
				http.Error(w, "pkce mismatch", 400)
				return
			}
			idTok := signTestIDToken(t, priv, kid, map[string]any{
				"iss":    idpURL,
				"aud":    "gw-ui",
				"sub":    "sso-sub-1",
				"email":  "alice@corp.example",
				"name":   "Alice",
				"nonce":  capturedNonce,
				"exp":    time.Now().Add(10 * time.Minute).Unix(),
				"groups": []string{"gw-admins"},
			})
			_ = json.NewEncoder(w).Encode(map[string]string{"id_token": idTok})
		default:
			http.NotFound(w, r)
		}
	}))
	defer idp.Close()
	idpURL = idp.URL

	prov := auth.NewOIDCProvider(auth.OIDCConfig{
		Issuer:      idpURL,
		ClientID:    "gw-ui",
		RedirectURL: "https://gw.example/admin/v1/auth/callback",
		Scopes:      "openid profile email groups",
		GroupClaim:  "groups",
		RoleMap:     map[string]string{"gw-admins": auth.RoleAdmin},
	})
	srv := &Server{Store: apiTestStore, AdminToken: "", Auth: prov}
	h := srv.Handler()

	// 1. /auth/config reports oidc_enabled
	cfgRec := httptest.NewRecorder()
	h.ServeHTTP(cfgRec, httptest.NewRequest(http.MethodGet, "/admin/v1/auth/config", nil))
	if cfgRec.Code != 200 || !strings.Contains(cfgRec.Body.String(), `"oidc_enabled":true`) {
		t.Fatalf("unexpected auth config: %d %s", cfgRec.Code, cfgRec.Body.String())
	}

	// 2. /auth/login redirects to IdP with PKCE challenge & state
	loginReq := httptest.NewRequest(http.MethodGet, "/admin/v1/auth/login?return_to=/console/accounts", nil)
	loginRec := httptest.NewRecorder()
	h.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusFound {
		t.Fatalf("expected 302 redirect, got %d", loginRec.Code)
	}
	loc, err := url.Parse(loginRec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := loc.Query()
	state := q.Get("state")
	capturedNonce = q.Get("nonce")
	capturedChallenge = q.Get("code_challenge")
	if state == "" || capturedNonce == "" || capturedChallenge == "" {
		t.Fatalf("missing PKCE/state params in %s", loc.String())
	}

	// 3. /auth/callback over HTTPS sets HttpOnly + Secure + SameSite=Lax cookies and redirects cleanly with no token in URL
	cbReq := httptest.NewRequest(http.MethodGet, "/admin/v1/auth/callback?state="+url.QueryEscape(state)+"&code=auth-code-1", nil)
	cbReq.Header.Set("X-Forwarded-Proto", "https")
	cbRec := httptest.NewRecorder()
	h.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusFound {
		t.Fatalf("expected 302 callback redirect, got %d body=%s", cbRec.Code, cbRec.Body.String())
	}
	cbLoc := cbRec.Header().Get("Location")
	if cbLoc != "/console/accounts" {
		t.Fatalf("expected clean redirect URL without tokens, got %q", cbLoc)
	}
	var sessCookie, csrfCookie *http.Cookie
	for _, c := range cbRec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			sessCookie = c
		} else if c.Name == auth.CSRFCookieName {
			csrfCookie = c
		}
	}
	if sessCookie == nil || !sessCookie.HttpOnly || !sessCookie.Secure || sessCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("invalid session cookie flags: %+v", sessCookie)
	}
	if csrfCookie == nil || csrfCookie.Value == "" {
		t.Fatal("missing CSRF cookie")
	}

	// 4. Replaying same state fails
	replayRec := httptest.NewRecorder()
	h.ServeHTTP(replayRec, httptest.NewRequest(http.MethodGet, "/admin/v1/auth/callback?state="+url.QueryEscape(state)+"&code=auth-code-1", nil))
	if replayRec.Code != http.StatusFound || !strings.Contains(replayRec.Header().Get("Location"), "error=invalid_state") {
		t.Fatalf("expected invalid_state on replay, got %d %s", replayRec.Code, replayRec.Header().Get("Location"))
	}

	// 5. /me returns OIDC identity
	meReq := httptest.NewRequest(http.MethodGet, "/admin/v1/me", nil)
	meReq.AddCookie(sessCookie)
	meRec := httptest.NewRecorder()
	h.ServeHTTP(meRec, meReq)
	if meRec.Code != 200 || !strings.Contains(meRec.Body.String(), `"email":"alice@corp.example"`) || !strings.Contains(meRec.Body.String(), `"role":"admin"`) {
		t.Fatalf("unexpected /me response: %d %s", meRec.Code, meRec.Body.String())
	}

	// 6. /auth/logout revokes session
	outReq := httptest.NewRequest(http.MethodPost, "/admin/v1/auth/logout", nil)
	outReq.AddCookie(sessCookie)
	outReq.Header.Set("X-CSRF-Token", csrfCookie.Value)
	outRec := httptest.NewRecorder()
	h.ServeHTTP(outRec, outReq)
	if outRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 logout, got %d", outRec.Code)
	}
	afterReq := httptest.NewRequest(http.MethodGet, "/admin/v1/me", nil)
	afterReq.AddCookie(sessCookie)
	afterRec := httptest.NewRecorder()
	h.ServeHTTP(afterRec, afterReq)
	if afterRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", afterRec.Code)
	}
}
