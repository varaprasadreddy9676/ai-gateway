package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func preflight(t *testing.T, f *mediaFixture, body string) (int, string) {
	return modelPost(t, f.ts, f.key, "/v1/profiles/"+f.profile+"/preflight", body)
}

func TestPreflightRunsNothingAndExplains(t *testing.T) {
	f := newMediaFixture(t)
	ctx := context.Background()
	var tasksBefore, requestsBefore int
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM tasks),(SELECT count(*) FROM requests)`).Scan(&tasksBefore, &requestsBefore)

	if code, body := preflight(t, f, `{"operation":"image"}`); code != 200 || !strings.Contains(body, `"status":"can_run"`) || !strings.Contains(body, `"charged":false`) {
		t.Fatalf("image preflight: %d %s", code, body)
	}
	// A model-only profile cannot run an agent task.
	if code, body := preflight(t, f, `{"operation":"task"}`); code != 200 || !strings.Contains(body, `"status":"cannot_run"`) || !strings.Contains(body, "operation_not_supported_by_profile") {
		t.Fatalf("task preflight: %d %s", code, body)
	}
	// Combination of features: nothing here supports workspace writes.
	if code, body := preflight(t, f, `{"operation":"chat","features":["structured_output","workspace_write"]}`); code != 200 || !strings.Contains(body, "unsupported:workspaceWrite") {
		t.Fatalf("combined features: %d %s", code, body)
	}
	if code, body := preflight(t, f, `{"operation":"chat","features":["telepathy"]}`); code != 400 || !strings.Contains(body, "unknown_feature") {
		t.Fatalf("unknown feature: %d %s", code, body)
	}
	if code, _ := preflight(t, f, `{"operation":"juggle"}`); code != 400 {
		t.Fatalf("unknown operation: %d", code)
	}
	var tasksAfter, requestsAfter int
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM tasks),(SELECT count(*) FROM requests)`).Scan(&tasksAfter, &requestsAfter)
	if tasksAfter != tasksBefore || requestsAfter != requestsBefore || f.calls.Load() != 0 {
		t.Fatalf("preflight had side effects: tasks %d->%d requests %d->%d provider calls %d", tasksBefore, tasksAfter, requestsBefore, requestsAfter, f.calls.Load())
	}
}

func TestPreflightReportsOfflineModelGatewayIndependentlyFromMedia(t *testing.T) {
	f := newMediaFixtureBackend(t, nil)
	code, body := preflight(t, f, `{"operation":"chat"}`)
	if code != 200 || !strings.Contains(body, "dependency_unavailable:model_gateway") || !strings.Contains(body, `"status":"cannot_run_now"`) {
		t.Fatalf("chat with gateway offline: %d %s", code, body)
	}
	if code, body := preflight(t, f, `{"operation":"image"}`); code != 200 || !strings.Contains(body, `"status":"can_run"`) {
		t.Fatalf("media must stay ready while the model gateway is offline: %d %s", code, body)
	}
	code, body = modelGet(t, f.ts, f.key, "/v1/profiles/"+f.profile+"/capabilities")
	if code != http.StatusOK || !strings.Contains(body, `"model_gateway":"unavailable"`) || !strings.Contains(body, `"media":"ready"`) || !strings.Contains(body, `"execution_mode"`) {
		t.Fatalf("capabilities: %d %s", code, body)
	}
}

func TestPreflightDoesNotRevealOtherApplicationsProfiles(t *testing.T) {
	f := newMediaFixture(t)
	other, otherKey := "pf-other-"+randomID(), "gwk_"+strings.Repeat("9", 32)
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO applications(id,name) VALUES($1,$1)`, other); err != nil {
		t.Fatal(err)
	}
	insertKey(t, other, otherKey)
	if code, _ := modelPost(t, f.ts, otherKey, "/v1/profiles/"+f.profile+"/preflight", `{"operation":"chat"}`); code != http.StatusNotFound {
		t.Fatalf("an application without access must see 404, got %d", code)
	}
}
