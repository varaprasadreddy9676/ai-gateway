package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSnapshotLifecycleAndIsolation(t *testing.T) {
	f := newMediaFixture(t)
	ctx := context.Background()
	var app string
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT application_id FROM app_keys WHERE prefix=$1`, f.key[:12]).Scan(&app)
	// A second application with its own key.
	other, otherKey := "snap-other-"+randomID(), "gwk_"+strings.Repeat("f", 32)
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,$1)`, other); err != nil {
		t.Fatal(err)
	}
	insertKey(t, other, otherKey)
	fileA := insertInputFile(t, app, "a.txt", strings.Repeat("a", 64))
	fileB := insertInputFile(t, other, "b.txt", strings.Repeat("b", 64))

	create := func(key string, body string) (int, string) {
		return modelPost(t, f.ts, key, "/v1/snapshots", body)
	}
	if code, body := create(f.key, `{"file_ids":["`+fileB+`"]}`); code != http.StatusBadRequest {
		t.Fatalf("another application's file must not be snapshotable: %d %s", code, body)
	}
	code, body := create(f.key, `{"file_ids":["`+fileA+`"],"tenant":"t1"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	id := jsonField(t, body, "id")
	digest := jsonField(t, body, "digest")
	if len(digest) != 64 {
		t.Fatalf("digest=%q", digest)
	}
	// Another application cannot see it.
	if code, _ := modelGet(t, f.ts, otherKey, "/v1/snapshots/"+id); code != http.StatusNotFound {
		t.Fatalf("cross-application read must 404, got %d", code)
	}
	if code, _ := modelGet(t, f.ts, f.key, "/v1/snapshots/"+id); code != http.StatusOK {
		t.Fatalf("owner read got %d", code)
	}
	task := func(extra string) (int, string) {
		return modelPost(t, f.ts, f.key, "/v1/tasks", `{"profile":"`+f.profile+`","input":{"instructions":"go"`+extra+`}}`)
	}
	// Wrong tenant: the snapshot does not exist for this caller.
	if code, _ := task(`,"snapshot_id":"` + id + `","tenant":"other"`); code != http.StatusNotFound {
		t.Fatalf("tenant mismatch must look like a missing snapshot, got %d", code)
	}
	// A changed expectation is a conflict.
	if code, _ := task(`,"snapshot_id":"` + id + `","tenant":"t1","snapshot_digest":"` + strings.Repeat("0", 64) + `"`); code != http.StatusConflict {
		t.Fatalf("digest mismatch must be 409, got %d", code)
	}
	// Revocation: after DELETE the snapshot cannot be used.
	if code, _ := modelDelete(t, f.ts, f.key, "/v1/snapshots/"+id); code != http.StatusNoContent {
		t.Fatalf("revoke got %d", code)
	}
	if code, body := task(`,"snapshot_id":"` + id + `","tenant":"t1"`); code != http.StatusConflict || !strings.Contains(body, "snapshot_unavailable") {
		t.Fatalf("revoked snapshot must be refused: %d %s", code, body)
	}
}

func insertKey(t *testing.T, app, raw string) {
	t.Helper()
	sum := sha256.Sum256([]byte(raw))
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO app_keys(id,application_id,prefix,key_hash) VALUES($1,$2,$3,$4)`, randomID(), app, raw[:12], sum[:]); err != nil {
		t.Fatal(err)
	}
}

func insertInputFile(t *testing.T, app, name, sha string) string {
	t.Helper()
	id := "file_" + randomID()
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO files(id,application_id,kind,name,size,sha256,content_type,expires_at) VALUES($1,$2,'input',$3,64,$4,'text/plain',now()+interval '1 day')`, id, app, name, sha); err != nil {
		t.Fatal(err)
	}
	return id
}

func modelDo(t *testing.T, ts *httptest.Server, method, key, path string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, ts.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func modelGet(t *testing.T, ts *httptest.Server, key, path string) (int, string) {
	return modelDo(t, ts, http.MethodGet, key, path)
}
func modelDelete(t *testing.T, ts *httptest.Server, key, path string) (int, string) {
	return modelDo(t, ts, http.MethodDelete, key, path)
}

func jsonField(t *testing.T, body, field string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	s, _ := m[field].(string)
	return s
}
