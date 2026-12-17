package tasks_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func tplCall(t *testing.T, key, method, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	req.Header.Set("Authorization", "Bearer "+key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	return res.Code, res.Body.String()
}

// A task built from a template records the template revision and an effective digest, and a parameter
// value cannot smuggle in another placeholder.
func TestTaskFromTemplateRecordsRevisionAndDigest(t *testing.T) {
	s := seed(t, 5)
	st, body := tplCall(t, s.key, "POST", "/v1/templates", `{"name":"t-`+s.app+`","profile":"`+s.profile+`","instructions":"Summarise {{topic}} then {{depth}}","parameters":[{"name":"topic","type":"string","required":true},{"name":"depth","type":"integer","default":2}]}`)
	if st != 201 {
		t.Fatalf("create: %d %s", st, body)
	}
	var tpl map[string]any
	_ = json.Unmarshal([]byte(body), &tpl)
	id := tpl["template_id"].(string)
	if st, b := tplCall(t, s.key, "POST", "/v1/templates/"+id+"/versions/1/publish", ""); st != http.StatusOK {
		t.Fatalf("publish: %d %s", st, b)
	}
	st, body = tplCall(t, s.key, "POST", "/v1/tasks", `{"template":{"id":"`+id+`","parameters":{"topic":"{{depth}}"}}}`)
	if st >= 300 {
		t.Fatalf("submit: %d %s", st, body)
	}
	var out map[string]any
	_ = json.Unmarshal([]byte(body), &out)
	var stored string
	if err := testDB.QueryRow(t.Context(), `SELECT input::text FROM tasks WHERE id=$1`, taskID(t, out)).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Summarise {{depth}} then 2", `"effective_digest"`, `"template_digest"`, `"version": 1`} {
		if !strings.Contains(stored, want) && !strings.Contains(strings.ReplaceAll(stored, `":1`, `": 1`), want) {
			t.Errorf("stored input lacks %q: %s", want, stored)
		}
	}
}

// The hourly run limit stops further runs of one template, and the artifacts of a template run carry
// the template identity and digests so an output can be traced to the exact recipe.
func TestTemplateRunLimitAndArtifactProvenance(t *testing.T) {
	s := seed(t, 30)
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("GW_WORKSPACES_DIR", dir)
	tid := "tpl_" + s.app
	if _, err := testDB.Exec(ctx, `INSERT INTO execution_templates(id,application_id,name) VALUES($1,$2,$1)`, tid, s.app); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(ctx, `INSERT INTO execution_template_versions(template_id,version,status,profile,instructions,parameters,required_mounts,digest,limits,published_at)
		VALUES($1,1,'published',$2,'WRITE_OUT {{x}}','[{"name":"x","type":"string","required":true}]','{}','tpldigest','{"max_runs_per_hour":2}',now())`, tid, s.profile); err != nil {
		t.Fatal(err)
	}
	post := func(x string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"template": map[string]any{"id": tid, "parameters": map[string]any{"x": x}}})
		req := httptest.NewRequest(http.MethodPost, "/v1/tasks?wait=60", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+s.key)
		res := httptest.NewRecorder()
		appServer.ServeHTTP(res, req)
		return res
	}
	_, _, _ = startWorker(t)
	first := post("one")
	if first.Code != http.StatusOK {
		t.Fatalf("first: %d %s", first.Code, first.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(first.Body.Bytes(), &out)
	id := taskID(t, out)
	if r := post("two"); r.Code != http.StatusOK {
		t.Fatalf("second: %d %s", r.Code, r.Body.String())
	}
	third := post("three")
	if third.Code != http.StatusTooManyRequests || !strings.Contains(third.Body.String(), "template_rate_limited") || third.Header().Get("Retry-After") == "" {
		t.Fatalf("limit not enforced: %d %s", third.Code, third.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/tasks/"+id+"/artifacts", nil)
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code != http.StatusOK || res.Header().Get("X-Template-Id") != tid || res.Header().Get("X-Template-Version") != "1" ||
		res.Header().Get("X-Template-Digest") != "tpldigest" || len(res.Header().Get("X-Template-Effective-Digest")) != 64 {
		t.Fatalf("artifact provenance: %d %v", res.Code, res.Header())
	}
}
