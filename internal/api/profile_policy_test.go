package api

import (
	"net/http"
	"testing"
)

func TestProfilePolicyRoundTrip(t *testing.T) {
	ts, admin := testServer(t)
	base := ts.URL
	name := "policy-" + randomID()
	body := map[string]any{
		"name": name, "kind": "agent", "timeout_s": 600,
		"policy":  map[string]any{"sandbox": "read-only", "allowed_tools": []string{"Read", "Bash"}},
		"targets": []map[string]any{{"engine": "codex", "model": "fake-model"}},
	}
	status, profile := requestJSON(t, http.MethodPost, base+"/admin/v1/profiles", admin, body)
	if status != http.StatusCreated {
		t.Fatalf("create status=%d body=%v", status, profile)
	}
	policy, _ := profile["policy"].(map[string]any)
	if policy["sandbox"] != "read-only" {
		t.Fatalf("policy = %v", profile["policy"])
	}

	// Editing the profile without a policy keeps the stored one.
	delete(body, "policy")
	status, updated := requestJSON(t, http.MethodPut, base+"/admin/v1/profiles/"+profile["id"].(string), admin, body)
	if status != http.StatusOK {
		t.Fatalf("update status=%d body=%v", status, updated)
	}
	if policy, _ := updated["policy"].(map[string]any); policy["sandbox"] != "read-only" {
		t.Fatalf("policy lost on update: %v", updated["policy"])
	}

	bad := map[string]any{
		"name": name + "-bad", "kind": "agent", "timeout_s": 600,
		"policy":  map[string]any{"sandbox": "wide-open"},
		"targets": []map[string]any{{"engine": "codex", "model": "fake-model"}},
	}
	status, _ = requestJSON(t, http.MethodPost, base+"/admin/v1/profiles", admin, bad)
	if status != http.StatusBadRequest {
		t.Fatalf("invalid sandbox accepted: status=%d", status)
	}
	bad["policy"] = map[string]any{"unknown": true}
	status, _ = requestJSON(t, http.MethodPost, base+"/admin/v1/profiles", admin, bad)
	if status != http.StatusBadRequest {
		t.Fatalf("unknown policy field accepted: status=%d", status)
	}
}
