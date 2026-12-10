package api

import (
	"net/http"
	"testing"
)

func TestCustomAccountValidation(t *testing.T) {
	ts, admin := testServer(t)
	base := ts.URL
	body := map[string]any{
		"name": "custom-" + randomID(), "engine": "custom", "auth_method": "none", "max_concurrency": 1,
		"config": map[string]any{
			"command": []string{"custom", "--json"}, "output": "json",
			"text_path": "result.text", "session_id_path": "result.session_id",
		},
	}
	status, account := requestJSON(t, http.MethodPost, base+"/admin/v1/accounts", admin, body)
	if status != http.StatusCreated {
		t.Fatalf("create custom account status=%d body=%v", status, account)
	}
	if account["engine"] != "custom" {
		t.Fatalf("account = %v", account)
	}

	bad := map[string]any{
		"name": "custom-bad-" + randomID(), "engine": "custom", "auth_method": "none", "max_concurrency": 1,
		"config": map[string]any{"output": "json"},
	}
	status, _ = requestJSON(t, http.MethodPost, base+"/admin/v1/accounts", admin, bad)
	if status != http.StatusBadRequest {
		t.Fatalf("missing command accepted: status=%d", status)
	}
	bad["config"] = map[string]any{"command": []string{"custom"}, "api_key_env": "CUSTOM_KEY"}
	status, _ = requestJSON(t, http.MethodPost, base+"/admin/v1/accounts", admin, bad)
	if status != http.StatusBadRequest {
		t.Fatalf("api_key_env with no auth accepted: status=%d", status)
	}
	bad["auth_method"] = "api_key"
	bad["config"] = map[string]any{"command": []string{"custom"}}
	status, _ = requestJSON(t, http.MethodPost, base+"/admin/v1/accounts", admin, bad)
	if status != http.StatusBadRequest {
		t.Fatalf("api_key auth without env accepted: status=%d", status)
	}
}
