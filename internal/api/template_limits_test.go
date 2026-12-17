package api

import (
	"context"
	"strings"
	"testing"
)

func TestTemplateMountLimitAndMigrationDiff(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	prof := "tpllim-" + randomID()
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO profiles(id,name,kind) VALUES($1,$1,'agent')`, prof); err != nil {
		t.Fatal(err)
	}
	status, _, body := wsDo(t, f, f.key, "POST", "/v1/templates", `{"name":"lim-`+randomID()+`","profile":"`+prof+`","instructions":"Read {{topic}}","parameters":[{"name":"topic","type":"string","required":true}],"required_mounts":["docs"],"limits":{"max_runs_per_hour":5,"max_mount_bytes":10}}`, nil)
	if status != 201 || !strings.Contains(body, `"max_mount_bytes":10`) {
		t.Fatalf("create: %d %s", status, body)
	}
	id := jsonField(t, body, "template_id")
	base := "/v1/templates/" + id
	if st, _, b := wsDo(t, f, f.key, "POST", base+"/versions/1/publish", "", nil); st != 200 {
		t.Fatalf("publish: %d %s", st, b)
	}
	// limits are part of the immutable definition
	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE execution_template_versions SET limits='{}' WHERE template_id=$1 AND version=1`, id); err == nil {
		t.Fatal("published limits were edited")
	}
	// negative limits do not validate
	_, _, neg := wsDo(t, f, f.key, "POST", base+"/versions", `{"profile":"`+prof+`","instructions":"x","limits":{"max_runs_per_hour":-1}}`, nil)
	if _, _, val := wsDo(t, f, f.key, "POST", base+"/versions/2/validate", "", nil); !strings.Contains(val, "limits cannot be negative") {
		t.Fatalf("negative limit accepted: %s (%s)", val, neg)
	}
	// mounted bytes above the template's limit are refused before anything is queued
	ws := newWS(t, f, `{}`)
	if st, _, b := wsDo(t, f, f.key, "PUT", "/v1/workspaces/"+ws+"/files/big.txt", strings.Repeat("x", 50), nil); st >= 300 {
		t.Fatalf("write: %d %s", st, b)
	}
	st, _, b := wsDo(t, f, f.key, "POST", "/v1/tasks", `{"template":{"id":"`+id+`","parameters":{"topic":"a"}},"input":{"workspaces":[{"id":"`+ws+`","alias":"docs"}]}}`, nil)
	if st != 413 || !strings.Contains(b, "template_mounts_too_large") {
		t.Fatalf("mount limit: %d %s", st, b)
	}

	// migration helper: v3 adds a required parameter, drops a mount and changes a type
	wsDo(t, f, f.key, "POST", base+"/versions", `{"profile":"`+prof+`","instructions":"Read {{topic}} {{depth}}","parameters":[{"name":"topic","type":"integer","required":true},{"name":"depth","type":"integer","required":true},{"name":"note","type":"string"}]}`, nil)
	_, _, d := wsDo(t, f, f.key, "GET", base+"/diff?from=1&to=3", "", nil)
	for _, want := range []string{`"backward_compatible":false`, "new required parameter depth", "parameter topic changed type from string to integer", "mount docs is no longer accepted", "new optional parameter note", "instructions changed", "limits changed"} {
		if !strings.Contains(d, want) {
			t.Errorf("diff missing %q: %s", want, d)
		}
	}
	_, _, same := wsDo(t, f, f.key, "GET", base+"/diff?from=1&to=1", "", nil)
	if !strings.Contains(same, `"identical":true`) || !strings.Contains(same, `"backward_compatible":true`) {
		t.Fatalf("self diff: %s", same)
	}
	if st, _, _ := wsDo(t, f, f.key, "GET", base+"/diff?from=1&to=99", "", nil); st != 404 {
		t.Fatalf("missing version: %d", st)
	}
	if st, _, _ := wsDo(t, f, f.key, "GET", base+"/diff?from=x", "", nil); st != 400 {
		t.Fatalf("bad query: %d", st)
	}
}
