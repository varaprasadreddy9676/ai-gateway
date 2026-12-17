package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/files"
)

func TestApplicationDataPreviewAndDelete(t *testing.T) {
	ts, admin := testServer(t)
	status, app := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{"name": "data-delete-test"})
	if status != http.StatusCreated || app["task_retention_hours"] != float64(12) || app["request_retention_hours"] != float64(48) || app["file_retention_hours"] != float64(0) {
		t.Fatalf("create app status=%d body=%v", status, app)
	}
	appID, _ := app["id"].(string)
	if _, err := apiTestStore.DB.Exec(t.Context(), `INSERT INTO tasks(id,application_id,profile,status,input,finished_at) VALUES('data-task',$1,'p','succeeded','{}',now())`, appID); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(t.Context(), `INSERT INTO requests(application_id,profile,kind,started_at,status) VALUES($1,'p','task',now(),'succeeded')`, appID); err != nil {
		t.Fatal(err)
	}
	status, preview := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/applications/"+appID+"/data", admin, nil)
	if status != http.StatusOK {
		t.Fatalf("preview status=%d body=%v", status, preview)
	}
	counts, _ := preview["counts"].(map[string]any)
	if counts["tasks"] != float64(1) || counts["requests"] != float64(1) {
		t.Fatalf("counts=%v, want one task and one request", counts)
	}
	// Wrong confirmation must not delete anything.
	status, _ = requestJSON(t, http.MethodDelete, ts.URL+"/admin/v1/applications/"+appID+"/data", admin, map[string]any{"confirm": "wrong"})
	if status != http.StatusBadRequest {
		t.Fatalf("wrong confirm status=%d, want 400", status)
	}
	status, deleted := requestJSON(t, http.MethodDelete, ts.URL+"/admin/v1/applications/"+appID+"/data", admin, map[string]any{"confirm": "data-delete-test"})
	if status != http.StatusOK {
		t.Fatalf("delete status=%d body=%v", status, deleted)
	}
	var tasks, requests int
	if err := apiTestStore.DB.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM tasks WHERE application_id=$1),(SELECT count(*) FROM requests WHERE application_id=$1)`, appID).Scan(&tasks, &requests); err != nil {
		t.Fatal(err)
	}
	if tasks != 0 || requests != 0 {
		t.Fatalf("after delete tasks=%d requests=%d, want 0/0", tasks, requests)
	}
}

func TestApplicationDataDeleteRefusesActiveTasks(t *testing.T) {
	ts, admin := testServer(t)
	status, app := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{"name": "data-active-test"})
	if status != http.StatusCreated {
		t.Fatalf("create app status=%d body=%v", status, app)
	}
	appID, _ := app["id"].(string)
	if _, err := apiTestStore.DB.Exec(t.Context(), `INSERT INTO tasks(id,application_id,profile,status,input,created_at) VALUES('active-task',$1,'p','running','{}',now())`, appID); err != nil {
		t.Fatal(err)
	}
	status, _ = requestJSON(t, http.MethodDelete, ts.URL+"/admin/v1/applications/"+appID+"/data", admin, map[string]any{"confirm": "data-active-test"})
	if status != http.StatusConflict {
		t.Fatalf("delete with active task status=%d, want 409", status)
	}
}

func TestApplicationRetentionRoundTripAndValidation(t *testing.T) {
	ts, admin := testServer(t)
	status, app := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{"name": "retention-roundtrip", "task_retention_hours": 12, "request_retention_hours": 48, "file_retention_hours": 0})
	if status != http.StatusCreated {
		t.Fatalf("create app status=%d body=%v", status, app)
	}
	appID, _ := app["id"].(string)
	status, updated := requestJSON(t, http.MethodPut, ts.URL+"/admin/v1/applications/"+appID, admin, map[string]any{
		"name": "retention-roundtrip", "task_retention_hours": 24, "request_retention_hours": 720, "file_retention_hours": 0,
	})
	if status != http.StatusOK || updated["task_retention_hours"] != float64(24) || updated["file_retention_hours"] != float64(0) {
		t.Fatalf("update status=%d body=%v", status, updated)
	}
	status, _ = requestJSON(t, http.MethodPut, ts.URL+"/admin/v1/applications/"+appID, admin, map[string]any{"name": "retention-roundtrip", "task_retention_hours": 87601})
	if status != http.StatusBadRequest {
		t.Fatalf("out-of-range retention status=%d, want 400", status)
	}
	_ = time.Now // keep imports stable if the test table changes
}

func TestApplicationRetentionOverrideCanBeCleared(t *testing.T) {
	ts, admin := testServer(t)
	status, app := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{"name": "retention-clear"})
	if status != http.StatusCreated {
		t.Fatalf("create app status=%d body=%v", status, app)
	}
	appID, _ := app["id"].(string)
	status, updated := requestJSON(t, http.MethodPut, ts.URL+"/admin/v1/applications/"+appID, admin, map[string]any{"name": "retention-clear", "task_retention_hours": 24})
	if status != http.StatusOK || updated["task_retention_hours"] != float64(24) {
		t.Fatalf("set override status=%d body=%v", status, updated)
	}
	status, cleared := requestJSON(t, http.MethodPut, ts.URL+"/admin/v1/applications/"+appID, admin, map[string]any{"name": "retention-clear", "task_retention_hours": nil})
	if status != http.StatusOK || cleared["task_retention_hours"] != nil {
		t.Fatalf("clear override status=%d body=%v", status, cleared)
	}
}

func TestPerAppFileRetentionCleanup(t *testing.T) {
	ts, admin := testServer(t)
	status, app := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{"name": "file-retention-test"})
	if status != http.StatusCreated {
		t.Fatalf("create app status=%d body=%v", status, app)
	}
	appID, _ := app["id"].(string)
	if _, err := apiTestStore.DB.Exec(t.Context(), `UPDATE applications SET file_retention_hours=1 WHERE id=$1`, appID); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("GW_FILES_DIR", dir)
	fs, err := files.New(apiTestStore.DB, files.Config{Dir: dir, Retention: 7 * 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	m, err := fs.Save(t.Context(), appID, "", "input", "old.txt", "text/plain", strings.NewReader("old"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(t.Context(), `UPDATE files SET created_at=now()-interval '2 hours', expires_at=now()-interval '1 hour' WHERE id=$1`, m.ID); err != nil {
		t.Fatal(err)
	}
	if err := fs.Cleanup(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := apiTestStore.DB.QueryRow(t.Context(), `SELECT count(*) FROM files WHERE id=$1`, m.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("file rows=%d, want per-app 1-hour retention to remove it", count)
	}
}
