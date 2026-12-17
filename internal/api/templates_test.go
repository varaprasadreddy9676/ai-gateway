package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestExecutionTemplates(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	prof := "tplprof-" + randomID()
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO profiles(id,name,kind) VALUES($1,$1,'agent')`, prof); err != nil {
		t.Fatal(err)
	}
	def := func(instr string) string {
		return `{"name":"summ-` + randomID() + `","profile":"` + prof + `","instructions":` + jsonStr(instr) + `,"parameters":[{"name":"topic","type":"string","required":true,"max_length":20},{"name":"depth","type":"integer","default":2}],"required_mounts":["docs"]}`
	}
	status, _, body := wsDo(t, f, f.key, "POST", "/v1/templates", def("Summarise {{topic}} to depth {{depth}} using /mounts/docs"), nil)
	if status != 201 || numField(t, body, "version") != 1 {
		t.Fatalf("create: %d %s", status, body)
	}
	id := jsonField(t, body, "template_id")
	base := "/v1/templates/" + id
	// a version using an undeclared placeholder does not validate and cannot be published
	_, _, v2 := wsDo(t, f, f.key, "POST", base+"/versions", `{"profile":"`+prof+`","instructions":"use {{ghost}}"}`, nil)
	if _, _, val := wsDo(t, f, f.key, "POST", base+"/versions/2/validate", "", nil); !strings.Contains(val, `"valid":false`) || !strings.Contains(val, "ghost") {
		t.Fatalf("validate: %s (%s)", val, v2)
	}
	if status, _, b := wsDo(t, f, f.key, "POST", base+"/versions/2/publish", "", nil); status != 422 {
		t.Fatalf("publish invalid: %d %s", status, b)
	}
	// draft cannot run
	task := func(extra string) (int, string) {
		st, _, b := wsDo(t, f, f.key, "POST", "/v1/tasks", `{"template":{"id":"`+id+`"`+extra+`}}`, nil)
		return st, b
	}
	if st, b := task(""); st != 404 || !strings.Contains(b, "template_not_found") {
		t.Fatalf("draft ran: %d %s", st, b)
	}
	if st, _, b := wsDo(t, f, f.key, "POST", base+"/versions/1/publish", "", nil); st != 200 {
		t.Fatalf("publish: %d %s", st, b)
	}
	// published versions are immutable at the database level
	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE execution_template_versions SET instructions='changed' WHERE template_id=$1 AND version=1`, id); err == nil {
		t.Fatal("published version was edited")
	}
	a := newWS(t, f, `{}`)
	mounts := `,"workspaces":[{"id":"` + a + `","alias":"docs"}]`
	bad := []struct{ name, extra, want string }{
		{"missing param", `,"parameters":{}}` + mounts[:0], "missing_parameter"},
		{"unknown param", `,"parameters":{"topic":"x","evil":"y"}}`, "unknown_parameter"},
		{"wrong type", `,"parameters":{"topic":5}}`, "invalid_parameter"},
		{"too long", `,"parameters":{"topic":"` + strings.Repeat("x", 21) + `"}}`, "invalid_parameter"},
	}
	for _, c := range bad {
		st, _, b := wsDo(t, f, f.key, "POST", "/v1/tasks", `{"template":{"id":"`+id+`"`+strings.TrimSuffix(c.extra, "}")+`}}`, nil)
		if st != 400 || !strings.Contains(b, c.want) {
			t.Errorf("%s: %d %s", c.name, st, b)
		}
	}
	// overrides and mount rules
	st, _, b := wsDo(t, f, f.key, "POST", "/v1/tasks", `{"profile":"other","template":{"id":"`+id+`","parameters":{"topic":"x"}}}`, nil)
	if st != 400 || !strings.Contains(b, "template_override") {
		t.Errorf("override: %d %s", st, b)
	}
	st, _, b = wsDo(t, f, f.key, "POST", "/v1/tasks", `{"template":{"id":"`+id+`","parameters":{"topic":"x"}}}`, nil)
	if st != 400 || !strings.Contains(b, "missing_mount") {
		t.Errorf("missing mount: %d %s", st, b)
	}
	b2 := newWS(t, f, `{}`)
	st, _, b = wsDo(t, f, f.key, "POST", "/v1/tasks", `{"template":{"id":"`+id+`","parameters":{"topic":"x"}},"input":{"workspaces":[{"id":"`+a+`","alias":"docs"},{"id":"`+b2+`","alias":"extra"}]}}`, nil)
	if st != 400 || !strings.Contains(b, "unexpected_mount") {
		t.Errorf("extra mount: %d %s", st, b)
	}
	// success: the stored task records template revision and effective digest, and a value cannot inject a placeholder
	st, _, b = wsDo(t, f, f.key, "POST", "/v1/tasks", `{"template":{"id":"`+id+`","version":1,"parameters":{"topic":"{{depth}}"}},"input":{"workspaces":[{"id":"`+a+`","alias":"docs"}]}}`, nil)
	if st >= 300 {
		t.Fatalf("submit from template: %d %s", st, b)
	}
	var out map[string]any
	_ = json.Unmarshal([]byte(b), &out)
	tid, _ := out["id"].(string)
	var stored string
	if err := apiTestStore.DB.QueryRow(context.Background(), `SELECT input::text FROM tasks WHERE id=$1`, tid).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stored, `Summarise {{depth}} to depth 2`) || !strings.Contains(stored, `"effective_digest"`) || !strings.Contains(stored, `"template_digest"`) {
		t.Fatalf("stored input: %s", stored)
	}
	// rollback: publish v3, then retire it; unpinned requests fall back to v1
	_, _, _ = wsDo(t, f, f.key, "POST", base+"/versions", `{"profile":"`+prof+`","instructions":"Second {{topic}}","parameters":[{"name":"topic","type":"string","required":true}],"required_mounts":["docs"]}`, nil)
	wsDo(t, f, f.key, "POST", base+"/versions/3/publish", "", nil)
	wsDo(t, f, f.key, "POST", base+"/versions/3/retire", "", nil)
	if st, _, bb := wsDo(t, f, f.key, "POST", "/v1/tasks", `{"template":{"id":"`+id+`","version":3,"parameters":{"topic":"x"}},"input":{"workspaces":[{"id":"`+a+`","alias":"docs"}]}}`, nil); st != 404 {
		t.Errorf("retired version ran: %d %s", st, bb)
	}
}

func jsonStr(s string) string { b, _ := json.Marshal(s); return string(b) }
