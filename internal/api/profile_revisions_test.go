package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestProfileRevisionsRollbackAndDryRunCompare(t *testing.T) {
	ts, admin := testServer(t)
	base := ts.URL
	name := "rev-" + randomID()[:8]
	targets := func(engine string) []any { return []any{map[string]any{"engine": engine, "model": "m"}} }
	status, p := requestJSON(t, "POST", base+"/admin/v1/profiles", admin, map[string]any{"name": name, "kind": "agent", "capability": "chat", "targets": targets("codex")})
	if status != 201 {
		t.Fatalf("%d %v", status, p)
	}
	id := p["id"].(string)
	// Revision 2: add a model-class first target; revision 3: back to agent-only with a new model.
	if status, b := requestJSON(t, "PUT", base+"/admin/v1/profiles/"+id, admin, map[string]any{"name": name, "kind": "agent", "capability": "chat", "targets": []any{map[string]any{"engine": "openai_compatible", "model": "gpt-x"}, map[string]any{"engine": "codex", "model": "m"}}}); status != 200 {
		t.Fatalf("%d %v", status, b)
	}
	if status, b := requestJSON(t, "PUT", base+"/admin/v1/profiles/"+id, admin, map[string]any{"name": name, "kind": "agent", "capability": "chat", "targets": targets("codex"), "timeout_s": 99}); status != 200 {
		t.Fatalf("%d %v", status, b)
	}
	status, revs := requestArray(t, base+"/admin/v1/profiles/"+id+"/revisions", admin)
	if status != 200 || len(revs) != 3 {
		t.Fatalf("revisions: %d %v", status, revs)
	}
	if first := revs[2].(map[string]any); first["revision"].(float64) != 1 || first["actor"] == "" || !strings.Contains(first["summary"].(string), "Created") {
		t.Fatalf("revision 1 metadata: %v", first)
	}
	// Dry run: same synthetic scenarios under two revisions, no provider involved.
	status, cmp := requestJSON(t, "POST", base+"/admin/v1/profiles/"+id+"/compare", admin, map[string]any{"from": 1, "to": 2, "scenarios": []any{
		map[string]any{"name": "plain chat", "mode": "model"},
		map[string]any{"name": "needs sessions", "required_capabilities": []string{"sessions"}},
	}})
	if status != 200 || cmp["dry_run"] != true {
		t.Fatalf("compare: %d %v", status, cmp)
	}
	sc := cmp["scenarios"].([]any)
	if sc[0].(map[string]any)["changed"] != true || sc[0].(map[string]any)["from"].(map[string]any)["result"] != "no_target" || sc[0].(map[string]any)["to"].(map[string]any)["result"] != "routed" {
		t.Fatalf("scenario 1: %v", sc[0])
	}
	fields := fmt.Sprint(cmp["changed_fields"])
	if !strings.Contains(fields, "targets") {
		t.Fatalf("changed fields %s", fields)
	}
	// Roll back to revision 1: history is append-only, so this is revision 4.
	status, rb := requestJSON(t, "POST", base+"/admin/v1/profiles/"+id+"/rollback", admin, map[string]any{"revision": 1, "summary": "bad canary"})
	if status != 200 || rb["new_revision"].(float64) != 4 {
		t.Fatalf("rollback: %d %v", status, rb)
	}
	var timeout int
	var nTargets int
	_ = apiTestStore.DB.QueryRow(context.Background(), `SELECT timeout_s,(SELECT count(*) FROM profile_targets WHERE profile_id=$1) FROM profiles WHERE id=$1`, id).Scan(&timeout, &nTargets)
	if nTargets != 1 || timeout == 99 {
		t.Fatalf("live profile was not restored: timeout=%d targets=%d", timeout, nTargets)
	}
	_, revs = requestArray(t, base+"/admin/v1/profiles/"+id+"/revisions", admin)
	if len(revs) != 4 || !strings.Contains(revs[0].(map[string]any)["summary"].(string), "Rolled back to revision 1: bad canary") {
		t.Fatalf("history after rollback: %v", revs)
	}
	// Revisions are immutable.
	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE profile_revisions SET summary='tampered' WHERE profile_id=$1`, id); err == nil {
		t.Fatal("a revision could be modified")
	}
	if status, _ := requestJSON(t, "POST", base+"/admin/v1/profiles/"+id+"/rollback", admin, map[string]any{"revision": 99}); status != 404 {
		t.Fatalf("unknown revision: %d", status)
	}
}
