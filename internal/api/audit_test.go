package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
)

func TestAdminAuditLifecycleRedactionAndPagination(t *testing.T) {
	setTestMasterKey(t)
	ts, admin := testServer(t)
	defer ts.Close()

	// 1. Failed admin auth writes one admin.auth failure entry without the supplied bad token.
	badReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/admin/v1/accounts", nil)
	badReq.Header.Set("Authorization", "Bearer bad-secret-token-xyz-999")
	badRes, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = badRes.Body.Close()
	if badRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", badRes.StatusCode)
	}

	// 2. Application creation, key issue/update/revoke, webhook set/delete, budget update.
	code, appBody := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{
		"name":             "audit-app",
		"max_inflight":     5,
		"priority":         2,
		"budget_usd":       100,
		"budget_alert_pct": 80,
	})
	if code != http.StatusCreated {
		t.Fatalf("create app status=%d body=%v", code, appBody)
	}
	appID := appBody["id"].(string)

	code, keyBody := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{
		"rate_limit_per_minute": 60,
	})
	if code != http.StatusCreated {
		t.Fatalf("create key status=%d body=%v", code, keyBody)
	}
	rawKey := keyBody["key"].(string)
	keyID := keyBody["id"].(string)

	code, _ = requestJSON(t, http.MethodPatch, ts.URL+"/admin/v1/keys/"+keyID, admin, map[string]any{
		"rate_limit_per_minute": 120,
	})
	if code != http.StatusOK {
		t.Fatalf("update key status=%d", code)
	}

	code, _ = requestJSON(t, http.MethodPut, ts.URL+"/admin/v1/applications/"+appID, admin, map[string]any{
		"name":             "audit-app",
		"disabled":         false,
		"max_inflight":     5,
		"priority":         2,
		"budget_usd":       250,
		"budget_alert_pct": 90,
	})
	if code != http.StatusOK {
		t.Fatalf("update budget status=%d", code)
	}

	webhookSecret := "super-secret-webhook-signing-value-12345"
	code, _ = requestJSON(t, http.MethodPut, ts.URL+"/admin/v1/applications/"+appID+"/webhook", admin, map[string]any{
		"url":    "https://93.184.216.34/hook",
		"secret": webhookSecret,
	})
	if code != http.StatusOK {
		t.Fatalf("set webhook status=%d", code)
	}

	// Verify secrets never persisted in admin_audit.
	var leakCount int
	if err := apiTestStore.DB.QueryRow(context.Background(),
		`SELECT count(*) FROM admin_audit
		 WHERE coalesce(before::text,'') || coalesce(after::text,'') || summary LIKE '%'||$1||'%'
		    OR coalesce(before::text,'') || coalesce(after::text,'') || summary LIKE '%'||$2||'%'
		    OR coalesce(before::text,'') || coalesce(after::text,'') || summary LIKE '%bad-secret-token-xyz-999%'`,
		rawKey, webhookSecret).Scan(&leakCount); err != nil {
		t.Fatal(err)
	}
	if leakCount != 0 {
		t.Fatalf("found %d audit rows leaking secrets", leakCount)
	}

	// 3. Query audit list with cursor pagination and filter.
	code, page1 := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/audit?limit=2", admin, nil)
	if code != http.StatusOK {
		t.Fatalf("list audit status=%d body=%v", code, page1)
	}
	items1 := page1["items"].([]any)
	if len(items1) != 2 || page1["next_cursor"] == nil {
		t.Fatalf("expected 2 items and next_cursor, got %v", page1)
	}
	nextCursor := page1["next_cursor"].(string)
	code, page2 := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/audit?limit=2&cursor="+nextCursor, admin, nil)
	if code != http.StatusOK {
		t.Fatalf("list audit page 2 status=%d", code)
	}
	items2 := page2["items"].([]any)
	if len(items2) == 0 {
		t.Fatal("expected second page items")
	}

	// Check budget.update action filter and include=summary.
	code, budgetAudit := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/audit?action=budget.update&include=summary", admin, nil)
	if code != http.StatusOK {
		t.Fatalf("budget audit filter status=%d", code)
	}
	bItems := budgetAudit["items"].([]any)
	if len(bItems) != 1 {
		t.Fatalf("expected 1 budget.update row, got %d", len(bItems))
	}
	firstBudget := bItems[0].(map[string]any)
	if _, hasAfter := firstBudget["after"]; hasAfter {
		t.Fatalf("expected include=summary to omit after snapshot, got %v", firstBudget["after"])
	}

	// Check GET /admin/v1/audit/{id}.
	idFloat := firstBudget["id"].(float64)
	code, single := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/audit/"+strconv.FormatInt(int64(idFloat), 10), admin, nil)
	if code != http.StatusOK || single["action"] != "budget.update" {
		t.Fatalf("single audit fetch failed code=%d body=%v", code, single)
	}

	// Check invalid filter rejected cleanly.
	code, _ = requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/audit?limit=999", admin, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid_filter for limit=999, got %d", code)
	}
}

func TestAdminAuditFailureRollsBackMutation(t *testing.T) {
	srv, _ := testServer(t)
	defer srv.Close()

	// Exercise WithTx + audit.WithBeforeWriteHook directly against Server handler.
	s := &Server{Store: apiTestStore, AdminToken: ""}
	reqBody := `{"name":"should-rollback-app"}`
	req := httptest.NewRequest(http.MethodPost, "/admin/v1/applications", strings.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(audit.WithBeforeWriteHook(context.Background(), func() error {
		return errors.New("simulated audit DB failure")
	}))
	rec := httptest.NewRecorder()
	s.createApp(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 audit_failed, got %d body=%s", rec.Code, rec.Body.String())
	}
	var errBody struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody.Error.Type != "audit_failed" {
		t.Fatalf("expected audit_failed envelope, got %s", rec.Body.String())
	}

	var appCount int
	if err := apiTestStore.DB.QueryRow(context.Background(),
		`SELECT count(*) FROM applications WHERE name='should-rollback-app'`).Scan(&appCount); err != nil {
		t.Fatal(err)
	}
	if appCount != 0 {
		t.Fatalf("application mutation was not rolled back when audit failed: count=%d", appCount)
	}
}

func TestAuditTrustedProxyIPExtraction(t *testing.T) {
	t.Setenv("GW_TRUSTED_PROXY_CIDRS", "10.0.0.0/8")

	fromTrusted := httptest.NewRequest(http.MethodPost, "/admin/v1/accounts", nil)
	fromTrusted.RemoteAddr = "10.1.2.3:4567"
	fromTrusted.Header.Set("X-Forwarded-For", "198.51.100.25, 10.9.9.9")
	if got := audit.ClientIP(fromTrusted); got != "198.51.100.25" {
		t.Fatalf("expected untrusted XFF hop 198.51.100.25, got %q", got)
	}

	fromUntrusted := httptest.NewRequest(http.MethodPost, "/admin/v1/accounts", nil)
	fromUntrusted.RemoteAddr = "203.0.113.5:4567"
	fromUntrusted.Header.Set("X-Forwarded-For", "198.51.100.25")
	if got := audit.ClientIP(fromUntrusted); got != "203.0.113.5" {
		t.Fatalf("untrusted remote should ignore spoofed XFF, got %q", got)
	}
}
