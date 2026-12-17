package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestImportUploadedFileIntoWorkspace(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	t.Setenv("GW_FILES_DIR", t.TempDir())
	f := newMediaFixture(t)
	ws := newWS(t, f, `{"quota_bytes":1000}`)

	upload := func(key string, data []byte) string {
		body, ct := multipartFile(t, "report.txt", data)
		resp := fileRequest(t, f.ts, http.MethodPost, "/v1/files", key, body, ct)
		defer resp.Body.Close()
		var got []uploadedFile
		if resp.StatusCode != 201 || json.NewDecoder(resp.Body).Decode(&got) != nil || len(got) != 1 {
			t.Fatalf("upload: %d", resp.StatusCode)
		}
		return got[0].ID
	}
	fid := upload(f.key, []byte("quarterly numbers"))

	status, _, out := wsDo(t, f, f.key, "POST", "/v1/workspaces/"+ws+"/import", `{"file_id":"`+fid+`","path":"in/report.txt"}`, nil)
	if status != 200 && status != 201 {
		t.Fatalf("import: %d %s", status, out)
	}
	if _, _, got := wsDo(t, f, f.key, "GET", "/v1/workspaces/"+ws+"/files/in/report.txt", "", nil); got != "quarterly numbers" {
		t.Fatalf("content: %q", got)
	}

	// another application's file id is indistinguishable from a missing one
	_, otherKey := testAppKey(t)
	foreign := upload(otherKey, []byte("secret"))
	if status, _, body := wsDo(t, f, f.key, "POST", "/v1/workspaces/"+ws+"/import", `{"file_id":"`+foreign+`","path":"x.txt"}`, nil); status != 404 || !strings.Contains(body, "file_not_found") {
		t.Fatalf("foreign file: %d %s", status, body)
	}
	// a deleted file cannot be imported
	gone := upload(f.key, []byte("temp"))
	if resp := fileRequest(t, f.ts, http.MethodDelete, "/v1/files/"+gone, f.key, nil, ""); resp.StatusCode >= 300 {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if status, _, _ := wsDo(t, f, f.key, "POST", "/v1/workspaces/"+ws+"/import", `{"file_id":"`+gone+`","path":"y.txt"}`, nil); status != 404 {
		t.Fatalf("deleted file imported: %d", status)
	}
	// stale revision and quota are enforced by the shared write path
	if status, _, body := wsDo(t, f, f.key, "POST", "/v1/workspaces/"+ws+"/import", `{"file_id":"`+fid+`","path":"z.txt","expected_revision":0}`, nil); status != 409 {
		t.Fatalf("stale revision: %d %s", status, body)
	}
	big := upload(f.key, []byte(strings.Repeat("x", 2000)))
	if status, _, _ := wsDo(t, f, f.key, "POST", "/v1/workspaces/"+ws+"/import", `{"file_id":"`+big+`","path":"big.txt"}`, nil); status != 413 && status != 507 && status != 409 {
		t.Fatalf("quota not enforced: %d", status)
	}
	// bad inputs
	for _, b := range []string{`{}`, `{"file_id":"a","path":"../x"}`, `{"file_id":"a"}`} {
		if status, _, _ := wsDo(t, f, f.key, "POST", "/v1/workspaces/"+ws+"/import", b, nil); status != 400 {
			t.Errorf("%s: %d", b, status)
		}
	}
}
