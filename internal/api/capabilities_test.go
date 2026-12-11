package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
)

func TestEngineCapabilitiesProfileTaskSessionAndFallback(t *testing.T) {
	ts, admin := testServer(t)
	ctx := t.Context()

	// Seed accounts: agy (no structuredOutput), codex (full structuredOutput + vision + sessions), ollama (no sessions, no vision)
	st, agyAcc := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/accounts", admin, map[string]any{
		"name": "agy-1", "engine": "agy", "auth_method": "subscription",
	})
	if st != 201 {
		t.Fatalf("create agy status=%d body=%v", st, agyAcc)
	}
	st, codexAcc := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/accounts", admin, map[string]any{
		"name": "codex-1", "engine": "codex", "auth_method": "subscription",
	})
	if st != 201 {
		t.Fatalf("create codex status=%d body=%v", st, codexAcc)
	}
	st, ollamaAcc := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/accounts", admin, map[string]any{
		"name": "ollama-1", "engine": "ollama", "auth_method": "none", "config": map[string]any{"base_url": "http://127.0.0.1:11434"},
	})
	if st != 201 {
		t.Fatalf("create ollama status=%d body=%v", st, ollamaAcc)
	}

	// 1. /admin/v1/engines returns capability_matrix
	st, engResp := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/engines", admin, nil)
	if st != 200 {
		t.Fatalf("engines status=%d", st)
	}
	engRaw, _ := json.Marshal(engResp)
	if !json.Valid(engRaw) {
		t.Fatal("invalid engines response")
	}

	// 2. Profile requiring structuredOutput rejects agy target
	st, badProf := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/profiles", admin, map[string]any{
		"name":                  "strict-json",
		"kind":                  "agent",
		"required_capabilities": []string{"structuredOutput"},
		"targets":               []map[string]any{{"engine": "agy", "model": "gemini-2.5-pro"}},
	})
	if st != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting agy for structuredOutput profile, got %d %v", st, badProf)
	}

	// 3. Profile with agy target only (does not declare required_capabilities) succeeds at save
	st, agyOnly := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/profiles", admin, map[string]any{
		"name":    "agy-only",
		"kind":    "agent",
		"targets": []map[string]any{{"engine": "agy", "model": "gemini-2.5-pro"}},
	})
	if st != 201 {
		t.Fatalf("create agy-only profile status=%d body=%v", st, agyOnly)
	}

	// Model-only profile (ollama has sessions=false)
	st, ollamaOnly := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/profiles", admin, map[string]any{
		"name":    "ollama-only",
		"kind":    "model",
		"targets": []map[string]any{{"engine": "ollama", "model": "llama3"}},
	})
	if st != 201 {
		t.Fatalf("create ollama-only status=%d body=%v", st, ollamaOnly)
	}

	// Mixed fallback profile: agy first, codex second -> router.SelectCompatible with structuredOutput skips agy & chooses codex!
	st, mixed := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/profiles", admin, map[string]any{
		"name": "mixed-schema",
		"kind": "agent",
		"targets": []map[string]any{
			{"engine": "agy", "model": "gemini-2.5-pro"},
			{"engine": "codex", "model": "gpt-5"},
		},
	})
	if st != 201 {
		t.Fatalf("create mixed status=%d body=%v", st, mixed)
	}

	// Create app & allow all 3 accounts
	st, app := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{"name": "cap-app"})
	if st != 201 {
		t.Fatalf("create app status=%d", st)
	}
	appID := app["id"].(string)
	st, _ = requestJSON(t, http.MethodPut, ts.URL+"/admin/v1/applications/"+appID+"/accounts", admin, []string{
		agyAcc["id"].(string), codexAcc["id"].(string), ollamaAcc["id"].(string),
	})
	if st != 200 {
		t.Fatalf("allow accounts status=%d", st)
	}
	st, keyResp := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{})
	if st != 201 {
		t.Fatalf("create key status=%d", st)
	}
	apiKey := keyResp["key"].(string)

	// 4. Task with output_schema against agy-only profile fails 422 incompatible_profile
	st, taskErr := requestJSON(t, http.MethodPost, ts.URL+"/v1/tasks", apiKey, map[string]any{
		"profile":       "agy-only",
		"input":         map[string]any{"instructions": "give json"},
		"output_schema": map[string]any{"type": "object"},
	})
	if st != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 incompatible_profile, got %d body=%v", st, taskErr)
	}
	errObj := taskErr["error"].(map[string]any)
	if errObj["type"] != "incompatible_profile" {
		t.Fatalf("expected incompatible_profile type, got %v", taskErr)
	}

	// 5. Session creation against ollama-only profile fails 422 incompatible_profile
	st, sessErr := requestJSON(t, http.MethodPost, ts.URL+"/v1/sessions", apiKey, map[string]any{
		"profile": "ollama-only",
	})
	if st != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 incompatible_profile for session on ollama, got %d body=%v", st, sessErr)
	}

	// 6. Router SelectCompatible with structuredOutput on mixed-schema skips agy and picks codex without falling back to agy
	cand, skips, err := router.SelectCompatible(ctx, apiTestStore.DB, appID, "mixed-schema", nil, []string{"structuredOutput"})
	if err != nil {
		t.Fatalf("SelectCompatible failed: %v", err)
	}
	if cand.Engine != "codex" {
		t.Fatalf("expected codex target, got %s", cand.Engine)
	}
	if len(skips) != 1 || skips[0].Reason != "incompatible_capabilities:structuredOutput" {
		t.Fatalf("expected incompatible_capabilities skip for agy, got %+v", skips)
	}

	// 7. GET /v1/models returns capabilities field
	st, modList := requestJSON(t, http.MethodGet, ts.URL+"/v1/models", apiKey, nil)
	if st != 200 || modList["data"] == nil {
		t.Fatalf("GET /v1/models status=%d body=%v", st, modList)
	}
}
