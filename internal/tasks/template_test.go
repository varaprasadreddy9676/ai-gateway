package tasks_test

import (
	"bytes"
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
