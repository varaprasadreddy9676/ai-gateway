package api

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func setTestMasterKey(t *testing.T) {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "master-key")
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(key)), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GW_MASTER_KEY_FILE", path)
}

func TestApplicationWebhookEndpoints(t *testing.T) {
	setTestMasterKey(t)
	ts, admin := testServer(t)
	base := ts.URL
	const target = "https://93.184.216.34/hook"
	const secret = "0123456789abcdef"

	status, app := requestJSON(t, http.MethodPost, base+"/admin/v1/applications", admin, map[string]any{"name": "webhook-" + randomID()})
	if status != http.StatusCreated {
		t.Fatalf("create app: status=%d body=%v", status, app)
	}
	id := app["id"].(string)

	status, set := requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id+"/webhook", admin, map[string]any{"url": target, "secret": secret})
	if status != http.StatusOK || set["secret_set"] != true || set["url"] != target {
		t.Fatalf("set webhook: status=%d body=%v", status, set)
	}
	if _, leaked := set["secret"]; leaked {
		t.Fatal("webhook secret returned to the client")
	}

	status, details := requestJSON(t, http.MethodGet, base+"/admin/v1/applications/"+id+"/details", admin, nil)
	stored := details["application"].(map[string]any)
	if status != http.StatusOK || stored["webhook_url"] != target || stored["webhook_secret_set"] != true {
		t.Fatalf("details: status=%d application=%v", status, stored)
	}

	// Rotating the URL without a secret keeps the existing signing key.
	status, set = requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id+"/webhook", admin, map[string]any{"url": target + "/v2"})
	if status != http.StatusOK {
		t.Fatalf("update webhook: status=%d body=%v", status, set)
	}

	status, _ = requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id+"/webhook", admin, map[string]any{"url": "http://93.184.216.34/hook", "secret": secret})
	if status != http.StatusBadRequest {
		t.Fatalf("http webhook accepted: status=%d", status)
	}
	status, _ = requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id+"/webhook", admin, map[string]any{"url": target, "secret": "short"})
	if status != http.StatusBadRequest {
		t.Fatalf("short secret accepted: status=%d", status)
	}

	status, _ = requestJSON(t, http.MethodDelete, base+"/admin/v1/applications/"+id+"/webhook", admin, nil)
	if status != http.StatusNoContent {
		t.Fatalf("delete webhook: status=%d", status)
	}
	status, details = requestJSON(t, http.MethodGet, base+"/admin/v1/applications/"+id+"/details", admin, nil)
	stored = details["application"].(map[string]any)
	if status != http.StatusOK || stored["webhook_secret_set"] != false {
		t.Fatalf("after delete: status=%d application=%v", status, stored)
	}
	status, _ = requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id+"/webhook", admin, map[string]any{"url": target})
	if status != http.StatusBadRequest {
		t.Fatalf("webhook without a first secret accepted: status=%d", status)
	}
	status, _ = requestJSON(t, http.MethodPut, base+"/admin/v1/applications/missing/webhook", admin, map[string]any{"url": target, "secret": secret})
	if status != http.StatusNotFound {
		t.Fatalf("missing application: status=%d", status)
	}
}
