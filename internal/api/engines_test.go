package api

import (
	"net/http"
	"testing"
)

func TestListEngines(t *testing.T) {
	if apiTestStore == nil {
		t.Skip("PostgreSQL via Docker is unavailable")
	}
	ts, admin := testServerWithModelGW(t, &fakeModelBackend{})
	status, out := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/engines", admin, nil)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%v", status, out)
	}
	engines, _ := out["engines"].([]any)
	if len(engines) < 9 {
		t.Fatalf("engines = %v", out)
	}
	found := false
	for _, raw := range engines {
		engine, _ := raw.(map[string]any)
		if engine["name"] == "custom" && engine["kind"] == "agent" {
			found = true
			if engine["config_schema"] == nil {
				t.Fatal("custom schema missing")
			}
		}
	}
	if !found {
		t.Fatalf("custom engine not listed: %v", engines)
	}
}
