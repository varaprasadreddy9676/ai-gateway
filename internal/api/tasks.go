package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/varaprasadreddy9676/ai-gateway/internal/admission"
	filedata "github.com/varaprasadreddy9676/ai-gateway/internal/files"
	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
	"github.com/varaprasadreddy9676/ai-gateway/internal/tasks"
)

func (s *Server) submitTask(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Profile string `json:"profile"`
		Input   struct {
			Instructions   string   `json:"instructions"`
			Workspace      string   `json:"workspace"`
			WorkspaceWrite bool     `json:"workspace_write"`
			WorkspaceCopy  bool     `json:"workspace_copy"`
			FileIDs        []string `json:"file_ids"`
			Files          []struct {
				Name string `json:"name"`
				Text string `json:"text"`
			} `json:"files"`
		} `json:"input"`
		OutputSchema json.RawMessage `json:"output_schema"`
		SessionID    string          `json:"session_id"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Profile == "" || strings.TrimSpace(in.Input.Instructions) == "" {
		fail(w, r, 400, "invalid_task", "profile and input.instructions are required", nil)
		return
	}
	if in.Input.WorkspaceWrite && in.Input.Workspace == "" {
		fail(w, r, 400, "invalid_task", "workspace_write requires input.workspace", nil)
		return
	}
	if in.Input.WorkspaceCopy && in.Input.Workspace == "" {
		fail(w, r, 400, "invalid_task", "workspace_copy requires input.workspace", nil)
		return
	}
	if in.Input.WorkspaceCopy && in.Input.WorkspaceWrite {
		fail(w, r, 400, "invalid_task", "workspace_copy and workspace_write are mutually exclusive", nil)
		return
	}
	if in.Input.Workspace != "" {
		readRoot := strings.TrimSpace(os.Getenv("GW_WORKSPACE_ROOT"))
		writeRoot := strings.TrimSpace(os.Getenv("GW_WORKSPACE_RW_ROOT"))
		var allowRead, allowWrite bool
		err := s.Store.DB.QueryRow(r.Context(), `SELECT allow_workspaces, allow_workspace_writes FROM applications WHERE id=$1`, appID(r)).Scan(&allowRead, &allowWrite)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			internalError(w, r)
			return
		}
		if (readRoot == "" && writeRoot == "") || !allowRead {
			fail(w, r, 403, "workspace_not_allowed", "workspace mounts are not allowed", nil)
			return
		}
		if in.Input.WorkspaceWrite && (writeRoot == "" || !allowWrite) {
			fail(w, r, 403, "workspace_write_not_allowed", "writable workspace mounts are not allowed", nil)
			return
		}
		if in.Input.WorkspaceCopy && !allowWrite {
			fail(w, r, 403, "workspace_write_not_allowed", "workspace copy mode requires allow_workspace_writes", nil)
			return
		}
		if _, err = runner.ResolveWorkspaceFor(readRoot, writeRoot, in.Input.Workspace, in.Input.WorkspaceWrite); err != nil {
			if errors.Is(err, runner.ErrWorkspaceNotAllowed) {
				fail(w, r, 403, "workspace_not_allowed", "workspace mounts are not allowed", nil)
			} else {
				fail(w, r, 400, "invalid_workspace", "invalid workspace path", nil)
			}
			return
		}
	}
	total := 0
	fileNames := map[string]bool{}
	uploadedFileSnapshot := []map[string]any{}
	for _, f := range in.Input.Files {
		total += len(f.Text)
		if f.Name == "" {
			fail(w, r, 400, "invalid_task", "file name is required", nil)
			return
		}
		name := filepath.Clean(f.Name)
		if name == "." || filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
			fail(w, r, 400, "invalid_task", "invalid inline file name", nil)
			return
		}
		fileNames[name] = true
	}
	if total > 1<<20 {
		fail(w, r, 413, "files_too_large", "inline files exceed 1 MB", nil)
		return
	}
	if len(in.Input.FileIDs) > 0 {
		fs, err := s.fileStore()
		if err != nil {
			internalError(w, r)
			return
		}
		var uploadedTotal int64
		seenIDs := map[string]bool{}
		for _, fileID := range in.Input.FileIDs {
			m, _, getErr := fs.Get(r.Context(), appID(r), fileID)
			if getErr != nil || m.Kind != "input" {
				fail(w, r, 400, "invalid_file", fmt.Sprintf("invalid file ID %q", fileID), map[string]string{"id": fileID})
				return
			}
			name := filedata.SafeName(m.Name)
			if name == "" {
				name = "file"
			}
			if fileNames[name] {
				fail(w, r, 400, "duplicate_file_name", fmt.Sprintf("file name %q is used more than once", name), map[string]string{"name": name})
				return
			}
			fileNames[name] = true
			uploadedFileSnapshot = append(uploadedFileSnapshot, map[string]any{"id": m.ID, "name": name, "size": m.Size})
			if !seenIDs[fileID] {
				seenIDs[fileID] = true
				uploadedTotal += m.Size
			}
		}
		if uploadedTotal+int64(total) > fs.MaxTaskInputBytes() {
			fail(w, r, 413, "files_too_large", "uploaded files exceed the configured combined size limit", nil)
			return
		}
		if _, err = fs.Resolve(r.Context(), appID(r), in.Input.FileIDs); err != nil {
			fail(w, r, 400, "invalid_file", "uploaded file content is unavailable", nil)
			return
		}
	}
	wait := 0
	if v := r.URL.Query().Get("wait"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil || n < 0 || n > 120 {
			fail(w, r, 400, "invalid_wait", "wait must be between 0 and 120 seconds", nil)
			return
		}
		wait = n
	}
	var profileID string
	if e := s.Store.DB.QueryRow(r.Context(), "SELECT id FROM profiles WHERE name=$1", in.Profile).Scan(&profileID); e != nil {
		fail(w, r, 400, "invalid_profile", "unknown profile", nil)
		return
	}
	if e := validateSession(r.Context(), s.Store.DB, appID(r), in.Profile, in.SessionID); errors.Is(e, pgx.ErrNoRows) {
		fail(w, r, 404, "not_found", "session not found", nil)
		return
	} else if errors.Is(e, errSessionUnavailable) {
		fail(w, r, 503, "session_account_unavailable", "the account pinned to this session is unavailable", nil)
		return
	} else if e != nil {
		internalError(w, r)
		return
	}
	body, _ := json.Marshal(in)
	hash := sha256.Sum256(body)
	id := randomID()
	idem := r.Header.Get("Idempotency-Key")
	app := appID(r)
	tx, e := s.Store.DB.Begin(r.Context())
	if e != nil {
		fail(w, r, 500, "internal", "database error", nil)
		return
	}
	defer tx.Rollback(r.Context())
	if idem != "" {
		var oldID string
		var oldHash []byte
		e = tx.QueryRow(r.Context(), "SELECT id,body_hash FROM tasks WHERE application_id=$1 AND idempotency_key=$2", app, idem).Scan(&oldID, &oldHash)
		if e == nil {
			if subtle.ConstantTimeCompare(oldHash, hash[:]) != 1 {
				fail(w, r, 409, "idempotency_conflict", "key was used with a different request", nil)
				return
			}
			if e = tx.Commit(r.Context()); e != nil {
				fail(w, r, 500, "internal", "task lookup failed", nil)
				return
			}
			s.respondTask(w, r, oldID, wait, 200)
			return
		}
		if e != pgx.ErrNoRows {
			fail(w, r, 500, "internal", "idempotency lookup failed", nil)
			return
		}
	}
	priority, e := admission.Admit(r.Context(), tx, app)
	if e != nil {
		if budgetFailure(w, r, e) {
			s.maybeBudgetAlert(r.Context(), app)
			return
		}
		if admissionFailure(w, r, e) {
			return
		}
		fail(w, r, 500, "internal", "database error", nil)
		return
	}
	fileIDs := in.Input.FileIDs
	if fileIDs == nil {
		fileIDs = []string{}
	}
	clientRequestID := clientRequestID(r)
	storedInput := map[string]any{"instructions": in.Input.Instructions, "files": in.Input.Files, "file_ids": fileIDs, "uploaded_files": uploadedFileSnapshot}
	if in.Input.Workspace != "" {
		storedInput["workspace"] = in.Input.Workspace
		if in.Input.WorkspaceWrite {
			storedInput["workspace_write"] = true
		}
		if in.Input.WorkspaceCopy {
			storedInput["workspace_copy"] = true
		}
	}
	inserted, e := tx.Exec(r.Context(), `INSERT INTO tasks(id,application_id,profile,session_id,status,input,output_schema,idempotency_key,body_hash,file_ids,client_request_id,workspace,priority,workspace_writable,workspace_copy) VALUES($1,$2,$3,NULLIF($4,''),'queued',$5,$6,NULLIF($7,''),$8,$9,NULLIF($10,''),NULLIF($11,''),$12,$13,$14) ON CONFLICT(application_id,idempotency_key) DO NOTHING`, id, app, in.Profile, in.SessionID, mustJSON(storedInput), nullableJSON(in.OutputSchema), idem, hash[:], fileIDs, clientRequestID, in.Input.Workspace, priority, in.Input.WorkspaceWrite, in.Input.WorkspaceCopy)
	if e != nil {
		fail(w, r, 500, "internal", "task could not be created", nil)
		return
	}
	if inserted.RowsAffected() == 0 && idem != "" {
		var actual string
		if e = tx.QueryRow(r.Context(), "SELECT id FROM tasks WHERE application_id=$1 AND idempotency_key=$2", app, idem).Scan(&actual); e != nil {
			fail(w, r, 500, "internal", "task lookup failed", nil)
			return
		}
		if actual != id {
			var oldHash []byte
			_ = tx.QueryRow(r.Context(), "SELECT body_hash FROM tasks WHERE id=$1", actual).Scan(&oldHash)
			if subtle.ConstantTimeCompare(oldHash, hash[:]) != 1 {
				fail(w, r, 409, "idempotency_conflict", "key was used with a different request", nil)
				return
			}
			if e = tx.Commit(r.Context()); e != nil {
				fail(w, r, 500, "internal", "task lookup failed", nil)
				return
			}
			s.respondTask(w, r, actual, wait, 200)
			return
		}
	}
	if e = nextSessionOrder(r.Context(), tx, app, in.Profile, in.SessionID, id); e != nil {
		fail(w, r, 404, "not_found", "session not found", nil)
		return
	}
	if s.River == nil {
		fail(w, r, 503, "queue_unavailable", "task queue is unavailable", nil)
		return
	}
	job, e := s.River.InsertTx(r.Context(), tx, tasks.Args{TaskID: id}, &river.InsertOpts{Queue: "tasks", Priority: priority})
	if e != nil {
		fail(w, r, 500, "queue_error", "task could not be queued", nil)
		return
	}
	if _, e = tx.Exec(r.Context(), "UPDATE tasks SET river_job_id=$2 WHERE id=$1", id, job.Job.ID); e != nil {
		fail(w, r, 500, "internal", "task queue reference could not be saved", nil)
		return
	}
	if _, e = tx.Exec(r.Context(), "INSERT INTO task_events(task_id,type,data) VALUES($1,'queued','{}')", id); e != nil {
		fail(w, r, 500, "internal", "task event could not be created", nil)
		return
	}
	if e = tx.Commit(r.Context()); e != nil {
		fail(w, r, 500, "internal", "task could not be committed", nil)
		return
	}
	s.maybeBudgetAlert(r.Context(), app)
	s.respondTask(w, r, id, wait, 202)
}

func (s *Server) respondTask(w http.ResponseWriter, r *http.Request, id string, wait, defaultStatus int) {
	responseStatus := defaultStatus
	if wait > 0 {
		deadline := time.NewTimer(time.Duration(wait) * time.Second)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer deadline.Stop()
		defer ticker.Stop()
		for {
			var state string
			if s.Store.DB.QueryRow(r.Context(), "SELECT status FROM tasks WHERE id=$1 AND application_id=$2", id, appID(r)).Scan(&state) == nil && terminal(state) {
				responseStatus = 200
				break
			}
			select {
			case <-r.Context().Done():
				s.getTaskID(w, r, id, 202)
				return
			case <-deadline.C:
				s.getTaskID(w, r, id, 202)
				return
			case <-ticker.C:
			}
		}
	}
	s.getTaskID(w, r, id, responseStatus)
}
func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	s.getTaskID(w, r, chi.URLParam(r, "id"), 200)
}
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	var owned bool
	if s.Store.DB.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND application_id=$2)", chi.URLParam(r, "id"), appID(r)).Scan(&owned) != nil || !owned {
		fail(w, r, 404, "not_found", "task not found", nil)
		return
	}
	last, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, r, 500, "stream_unsupported", "streaming unsupported", nil)
		return
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		taskID := chi.URLParam(r, "id")
		rows, e := s.Store.DB.Query(r.Context(), "SELECT id,type,data FROM task_events WHERE task_id=$1 AND id>$2 ORDER BY id LIMIT 200", taskID, last)
		if e != nil {
			return
		}
		for rows.Next() {
			var id int64
			var typ string
			var data []byte
			if rows.Scan(&id, &typ, &data) == nil {
				_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", id, typ, data)
				last = id
			}
		}
		rows.Close()
		flusher.Flush()
		var state string
		if e = s.Store.DB.QueryRow(r.Context(), `SELECT status FROM tasks WHERE id=$1 AND application_id=$2`, taskID, appID(r)).Scan(&state); e != nil {
			return
		}
		if terminal(state) {
			typ := state
			if state == "succeeded" {
				typ = "result"
			}
			if state == "canceled" {
				typ = "cancelled"
			}
			var delivered bool
			if e = s.Store.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM task_events WHERE task_id=$1 AND type=$2 AND id<=$3)`, taskID, typ, last).Scan(&delivered); e != nil {
				return
			}
			if delivered {
				return
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Server) cancelTask(w http.ResponseWriter, r *http.Request) {
	tag, e := s.Store.DB.Exec(r.Context(), `UPDATE tasks SET status='cancelled',finished_at=now() WHERE id=$1 AND application_id=$2 AND status IN ('queued','running')`, chi.URLParam(r, "id"), appID(r))
	if e != nil || tag.RowsAffected() == 0 {
		fail(w, r, 404, "not_found", "active task not found", nil)
		return
	}
	_, _ = s.Store.DB.Exec(r.Context(), "INSERT INTO task_events(task_id,type,data) VALUES($1,'cancelled','{}')", chi.URLParam(r, "id"))
	s.enqueueWebhook(r.Context(), chi.URLParam(r, "id"))
	s.getTaskID(w, r, chi.URLParam(r, "id"), 200)
}

func terminal(status string) bool {
	return status == "succeeded" || status == "failed" || status == "timed_out" || status == "cancelled" || status == "canceled"
}
func (s *Server) getTaskID(w http.ResponseWriter, r *http.Request, id string, status int) {
	var profile, state string
	var input, result, errData []byte
	var created time.Time
	e := s.Store.DB.QueryRow(r.Context(), `SELECT profile,status,input,result,error,created_at FROM tasks WHERE id=$1 AND application_id=$2`, id, appID(r)).Scan(&profile, &state, &input, &result, &errData, &created)
	if e != nil {
		fail(w, r, 404, "not_found", "task not found", nil)
		return
	}
	out := map[string]any{"id": id, "profile": profile, "status": state, "input": json.RawMessage(input), "created_at": created}
	if len(result) > 0 {
		out["result"] = json.RawMessage(result)
	}
	if len(errData) > 0 {
		out["error"] = json.RawMessage(errData)
	}
	writeJSON(w, status, out)
}
