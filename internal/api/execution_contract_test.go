package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net/http"
	"testing"

	filedata "github.com/varaprasadreddy9676/ai-gateway/internal/files"
)

func contractTask(t *testing.T, app, profile, status string) string {
	t.Helper()
	id := randomID()
	_, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO tasks(id,application_id,profile,status,input,attempt) VALUES($1,$2,$3,$4,'{"instructions":"contract"}',0)`, id, app, profile, status)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func contractProfile(t *testing.T, name string) {
	t.Helper()
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO profiles(id,name,kind) VALUES($1,$1,'agent')`, name); err != nil {
		t.Fatal(err)
	}
}

func TestExecutionContractInvalidSchemaAndChangedBody(t *testing.T) {
	ts, _ := testServer(t)
	app, key := testAppKey(t)
	code, out := requestJSON(t, http.MethodPost, ts.URL+"/v1/tasks", key, map[string]any{
		"profile": "missing-is-irrelevant", "input": map[string]any{"instructions": "x"}, "output_schema": map[string]any{"type": "not-a-schema"},
	})
	if code != http.StatusBadRequest || out["error"] == nil {
		t.Fatalf("invalid schema status=%d body=%v", code, out)
	}

	profile := "contract-" + randomID()
	contractProfile(t, profile)
	app, key = testAppKey(t)
	idem := "contract-idem-" + randomID()
	hash := sha256.Sum256([]byte("different body"))
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO tasks(id,application_id,profile,status,input,idempotency_key,body_hash,attempt) VALUES($1,$2,$3,'queued','{}',$4,$5,0)`, randomID(), app, profile, idem, hash[:]); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/tasks", bytes.NewBufferString(`{"profile":"`+profile+`","input":{"instructions":"changed"}}`))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idem)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("changed idempotency body status=%d", resp.StatusCode)
	}
}

func TestExecutionContractCancelIdempotentAndApplicationScoped(t *testing.T) {
	ts, _ := testServer(t)
	app, key := testAppKey(t)
	_, otherKey := testAppKey(t)
	id := contractTask(t, app, "cancel-profile", "queued")
	code, _ := requestJSON(t, http.MethodPost, ts.URL+"/v1/tasks/"+id+"/cancel", key, nil)
	if code != http.StatusOK {
		t.Fatalf("first cancel status=%d", code)
	}
	code, out := requestJSON(t, http.MethodPost, ts.URL+"/v1/tasks/"+id+"/cancel", key, nil)
	if code != http.StatusOK || out["status"] != "cancelled" {
		t.Fatalf("second cancel status=%d body=%v", code, out)
	}
	for _, path := range []string{"/v1/tasks/" + id + "/cancel"} {
		code, _ = requestJSON(t, http.MethodPost, ts.URL+path, otherKey, nil)
		if code != http.StatusNotFound {
			t.Fatalf("cross-application cancel status=%d", code)
		}
	}
}

func TestExecutionContractCrossApplicationSessionAndCapabilities(t *testing.T) {
	ts, _ := testServer(t)
	app, key := testAppKey(t)
	_, otherKey := testAppKey(t)
	profile := "session-contract-" + randomID()
	contractProfile(t, profile)
	t.Setenv("GW_FILES_DIR", t.TempDir())
	account := "session-account-" + randomID()
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO accounts(id,name,engine,auth_method,config,state_volume,max_concurrency) VALUES($1,$1,'codex','subscription','{}',$1,1)`, account); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)`, app, account); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO profile_targets(profile_id,position,engine,model) VALUES($1,0,'codex','fake-model')`, profile); err != nil {
		t.Fatal(err)
	}
	session := randomID()
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO sessions(id,application_id,profile,engine,volume,last_used_at) VALUES($1,$2,$3,'','',now())`, session, app, profile); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/v1/profiles/" + profile + "/capabilities"},
		{http.MethodGet, "/v1/sessions/" + session},
		{http.MethodPost, "/v1/sessions/" + session + "/messages"},
	} {
		code, _ := requestJSON(t, tc.method, ts.URL+tc.path, otherKey, map[string]any{"instructions": "x"})
		if code != http.StatusNotFound {
			t.Fatalf("cross-application %s %s status=%d", tc.method, tc.path, code)
		}
	}
	code, out := requestJSON(t, http.MethodGet, ts.URL+"/v1/sessions/"+session, key, nil)
	if code != http.StatusOK || out["context_version"] == nil || out["turns"] == nil {
		t.Fatalf("session state status=%d body=%v", code, out)
	}
}

func TestExecutionContractExpiredFileIsNotFound(t *testing.T) {
	ts, _ := testServer(t)
	dir := t.TempDir()
	t.Setenv("GW_FILES_DIR", dir)
	app, key := testAppKey(t)
	fs, err := filedata.New(apiTestStore.DB, filedata.Config{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m, err := fs.Save(context.Background(), app, "", "input", "expired.txt", "text/plain", bytes.NewBufferString("gone"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = apiTestStore.DB.Exec(context.Background(), `UPDATE files SET expires_at=now()-interval '1 second' WHERE id=$1`, m.ID); err != nil {
		t.Fatal(err)
	}
	code, _ := requestJSON(t, http.MethodGet, ts.URL+"/v1/files/"+m.ID, key, nil)
	if code != http.StatusNotFound {
		t.Fatalf("expired file status=%d", code)
	}
}
