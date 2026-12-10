package api

import (
	"context"
	"net/http"
	"testing"
)

func TestApplicationAdmissionFieldsRoundTrip(t *testing.T) {
	ts, admin := testServer(t)
	base := ts.URL

	status, app := requestJSON(t, http.MethodPost, base+"/admin/v1/applications", admin, map[string]any{
		"name": "admission-" + randomID(), "max_inflight": 3, "priority": 1,
	})
	if status != http.StatusCreated || app["max_inflight"] != float64(3) || app["priority"] != float64(1) {
		t.Fatalf("create: status=%d body=%v", status, app)
	}
	id := app["id"].(string)

	// A client that only renames the app (the console does not send the admission fields yet)
	// must not reset them.
	status, partial := requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id, admin, map[string]any{
		"name": "admission-renamed-" + randomID(),
	})
	if status != http.StatusOK || partial["max_inflight"] != float64(3) || partial["priority"] != float64(1) {
		t.Fatalf("partial update: status=%d body=%v", status, partial)
	}

	status, updated := requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id, admin, map[string]any{
		"name": "admission-updated-" + randomID(), "max_inflight": 0, "priority": 4,
	})
	if status != http.StatusOK || updated["max_inflight"] != float64(0) || updated["priority"] != float64(4) {
		t.Fatalf("update: status=%d body=%v", status, updated)
	}

	status, details := requestJSON(t, http.MethodGet, base+"/admin/v1/applications/"+id+"/details", admin, nil)
	if status != http.StatusOK {
		t.Fatalf("details: status=%d body=%v", status, details)
	}
	stored := details["application"].(map[string]any)
	if stored["max_inflight"] != float64(0) || stored["priority"] != float64(4) {
		t.Fatalf("details application=%v", stored)
	}

	status, _ = requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id, admin, map[string]any{
		"name": "admission-invalid", "priority": 5,
	})
	if status != http.StatusBadRequest {
		t.Fatalf("priority 5 accepted: status=%d", status)
	}

	status, _ = requestJSON(t, http.MethodPost, base+"/admin/v1/applications", admin, map[string]any{
		"name": "admission-negative-" + randomID(), "max_inflight": -1,
	})
	if status != http.StatusBadRequest {
		t.Fatalf("negative max_inflight accepted: status=%d", status)
	}

	status, defaults := requestJSON(t, http.MethodPost, base+"/admin/v1/applications", admin, map[string]any{
		"name": "admission-default-" + randomID(),
	})
	if status != http.StatusCreated || defaults["priority"] != float64(2) || defaults["max_inflight"] != float64(0) {
		t.Fatalf("defaults: status=%d body=%v", status, defaults)
	}
}

func TestApplicationBudgetFieldsRoundTrip(t *testing.T) {
	ts, admin := testServer(t)
	base := ts.URL
	status, app := requestJSON(t, http.MethodPost, base+"/admin/v1/applications", admin, map[string]any{
		"name": "budget-" + randomID(), "budget_usd": 25.5, "budget_alert_pct": 70,
	})
	if status != http.StatusCreated || app["budget_usd"] != 25.5 || app["budget_alert_pct"] != float64(70) {
		t.Fatalf("create: status=%d body=%v", status, app)
	}
	id := app["id"].(string)

	status, details := requestJSON(t, http.MethodGet, base+"/admin/v1/applications/"+id+"/details", admin, nil)
	if status != http.StatusOK || details["budget_spent_usd"] != float64(0) || details["budget_remaining_usd"] != 25.5 {
		t.Fatalf("details: status=%d body=%v", status, details)
	}

	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO requests(application_id,profile,kind,started_at,duration_ms,status,cost_usd) VALUES($1,'p','chat',now(),1,'succeeded',3.25)`, id); err != nil {
		t.Fatal(err)
	}
	status, details = requestJSON(t, http.MethodGet, base+"/admin/v1/applications/"+id+"/details", admin, nil)
	if status != http.StatusOK || details["budget_spent_usd"] != 3.25 || details["budget_remaining_usd"] != 22.25 {
		t.Fatalf("details after spend: status=%d body=%v", status, details)
	}

	status, partial := requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id, admin, map[string]any{"name": "budget-renamed-" + randomID()})
	if status != http.StatusOK || partial["budget_usd"] != 25.5 || partial["budget_alert_pct"] != float64(70) {
		t.Fatalf("partial update: status=%d body=%v", status, partial)
	}

	status, _ = requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id, admin, map[string]any{"name": "bad-budget", "budget_usd": -1})
	if status != http.StatusBadRequest {
		t.Fatalf("negative budget accepted: status=%d", status)
	}
	status, _ = requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id, admin, map[string]any{"name": "bad-alert", "budget_alert_pct": 101})
	if status != http.StatusBadRequest {
		t.Fatalf("alert 101 accepted: status=%d", status)
	}
	status, defaults := requestJSON(t, http.MethodPost, base+"/admin/v1/applications", admin, map[string]any{"name": "budget-default-" + randomID()})
	if status != http.StatusCreated || defaults["budget_usd"] != float64(0) || defaults["budget_alert_pct"] != float64(80) {
		t.Fatalf("defaults: status=%d body=%v", status, defaults)
	}
}

func TestApplicationWorkspaceFlagsRoundTrip(t *testing.T) {
	ts, admin := testServer(t)
	base := ts.URL

	status, app := requestJSON(t, http.MethodPost, base+"/admin/v1/applications", admin, map[string]any{
		"name": "workspace-" + randomID(), "allow_workspaces": true, "allow_workspace_writes": true,
	})
	if status != http.StatusCreated || app["allow_workspaces"] != true || app["allow_workspace_writes"] != true {
		t.Fatalf("create: status=%d body=%v", status, app)
	}
	id := app["id"].(string)

	// Renaming the app must not silently revoke workspace access.
	status, partial := requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id, admin, map[string]any{"name": "workspace-renamed-" + randomID()})
	if status != http.StatusOK || partial["allow_workspaces"] != true || partial["allow_workspace_writes"] != true {
		t.Fatalf("partial update: status=%d body=%v", status, partial)
	}

	status, updated := requestJSON(t, http.MethodPut, base+"/admin/v1/applications/"+id, admin, map[string]any{
		"name": "workspace-updated-" + randomID(), "allow_workspaces": true, "allow_workspace_writes": false,
	})
	if status != http.StatusOK || updated["allow_workspace_writes"] != false {
		t.Fatalf("explicit update: status=%d body=%v", status, updated)
	}

	status, defaults := requestJSON(t, http.MethodPost, base+"/admin/v1/applications", admin, map[string]any{"name": "workspace-default-" + randomID()})
	if status != http.StatusCreated || defaults["allow_workspaces"] != false || defaults["allow_workspace_writes"] != false {
		t.Fatalf("defaults: status=%d body=%v", status, defaults)
	}
}
