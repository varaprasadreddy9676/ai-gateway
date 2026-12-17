package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/varaprasadreddy9676/ai-gateway/internal/admission"
	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
	filedata "github.com/varaprasadreddy9676/ai-gateway/internal/files"
	"github.com/varaprasadreddy9676/ai-gateway/internal/profiles"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
	"github.com/varaprasadreddy9676/ai-gateway/internal/tasks"
)

func (s *Server) submitTask(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Profile string `json:"profile"`
		Input   struct {
			Instructions   string `json:"instructions"`
			Workspace      string `json:"workspace"`
			WorkspaceMode  string `json:"workspace_mode,omitempty"`
			SourceRevision string `json:"source_revision,omitempty"`
			// WorkspaceRevision is accepted as an alias and folded into SourceRevision.
			WorkspaceRevision string           `json:"workspace_revision,omitempty"`
			WorkspaceWrite    bool             `json:"workspace_write"`
			WorkspaceCopy     bool             `json:"workspace_copy"`
			FileIDs           []string         `json:"file_ids"`
			SnapshotID        string           `json:"snapshot_id,omitempty"`
			Workspaces        []taskMount      `json:"workspaces,omitempty"`
			Analysis          *analysisRequest `json:"analysis,omitempty"`
			SnapshotDigest    string           `json:"snapshot_digest,omitempty"`
			Tenant            string           `json:"tenant,omitempty"`
			Files             []struct {
				Name string `json:"name"`
				Text string `json:"text"`
			} `json:"files"`
		} `json:"input"`
		OutputSchema json.RawMessage `json:"output_schema"`
		Template     *templateUse    `json:"template,omitempty"`
		SessionID    string          `json:"session_id"`
	}
	if !decode(w, r, &in) {
		return
	}
	var templateRef map[string]any
	var tplLim tplLimits
	if in.Template != nil {
		if in.Profile != "" || in.Input.Instructions != "" || (len(in.OutputSchema) > 0 && string(in.OutputSchema) != "null") {
			fail(w, r, 400, "template_override", "profile, input.instructions and output_schema come from the template and cannot be overridden", nil)
			return
		}
		tv, enc, ok := s.resolveTemplate(w, r, *in.Template)
		if !ok {
			return
		}
		digest, text, _ := strings.Cut(enc, "\x00")
		provided := map[string]bool{}
		for _, m := range in.Input.Workspaces {
			provided[m.Alias] = true
		}
		for _, a := range tv.RequiredMounts {
			if !provided[a] {
				fail(w, r, 400, "missing_mount", "the template requires a workspace mount with this alias", map[string]string{"alias": a})
				return
			}
			delete(provided, a)
		}
		if len(provided) > 0 {
			fail(w, r, 400, "unexpected_mount", "mounts not named by the template are not allowed", nil)
			return
		}
		if tv.Limits.MaxRunsPerHour > 0 {
			var n int
			if err := s.Store.DB.QueryRow(r.Context(), `SELECT count(*) FROM tasks WHERE application_id=$1 AND input->'template'->>'id'=$2 AND created_at > now() - interval '1 hour'`, appID(r), tv.Template).Scan(&n); err != nil {
				internalError(w, r)
				return
			}
			if n >= tv.Limits.MaxRunsPerHour {
				w.Header().Set("Retry-After", "3600")
				fail(w, r, http.StatusTooManyRequests, "template_rate_limited", "this template reached its hourly run limit", map[string]any{"limit": "max_runs_per_hour", "value": tv.Limits.MaxRunsPerHour})
				return
			}
		}
		tplLim = tv.Limits
		in.Profile, in.Input.Instructions, in.OutputSchema = tv.Profile, text, tv.OutputSchema
		templateRef = map[string]any{"id": tv.Template, "version": tv.Version, "template_digest": tv.Digest, "effective_digest": digest}
	}
	if in.Profile == "" || strings.TrimSpace(in.Input.Instructions) == "" {
		fail(w, r, 400, "invalid_task", "profile and input.instructions are required", nil)
		return
	}
	if alias := in.Input.WorkspaceRevision; alias != "" {
		if in.Input.SourceRevision != "" && in.Input.SourceRevision != alias {
			fail(w, r, 400, "invalid_task", "workspace_revision and source_revision disagree; send source_revision only", nil)
			return
		}
		in.Input.SourceRevision, in.Input.WorkspaceRevision = alias, ""
		// A revision is only verified in isolated modes, so choose the read-only one by default.
		if in.Input.WorkspaceMode == "" && in.SessionID == "" && !in.Input.WorkspaceWrite && !in.Input.WorkspaceCopy {
			in.Input.WorkspaceMode = runner.IsolatedRead
		}
	}
	if in.Input.SourceRevision != "" && in.Input.WorkspaceMode == "direct_write" {
		fail(w, r, 400, "invalid_task", "source_revision cannot be verified in direct_write mode", nil)
		return
	}
	if err := runner.ValidateMode(in.Input.WorkspaceMode, in.Input.Workspace, in.Input.SourceRevision, in.SessionID, in.Input.WorkspaceWrite, in.Input.WorkspaceCopy); err != nil {
		fail(w, r, 400, "invalid_task", err.Error(), nil)
		return
	}
	if in.Input.WorkspaceMode == "direct_write" {
		in.Input.WorkspaceWrite = true
	}
	var analysisRef map[string]any
	if in.Input.Analysis != nil {
		var ok bool
		if analysisRef, ok = s.resolveAnalysis(w, r, in.Input.Analysis, in.Input.WorkspaceWrite || in.Input.WorkspaceCopy); !ok {
			return
		}
	}
	var workspaceMounts []map[string]any
	if len(in.Input.Workspaces) > 0 {
		if in.Input.Workspace != "" || in.SessionID != "" || in.Input.WorkspaceWrite || in.Input.WorkspaceCopy || in.Input.WorkspaceMode != "" || in.Input.SourceRevision != "" {
			fail(w, r, 400, "invalid_task", "workspaces cannot be combined with workspace, workspace_mode, source_revision, session_id or the legacy write/copy flags", nil)
			return
		}
		var ok bool
		if workspaceMounts, ok = s.resolveTaskMounts(w, r, in.Input.Workspaces); !ok {
			return
		}
		if tplLim.MaxMountBytes > 0 {
			var total int64
			for _, m := range workspaceMounts {
				if b, ok := m["bytes"].(int64); ok {
					total += b
				}
			}
			if total > tplLim.MaxMountBytes {
				tooLarge(w, r, "template_mounts_too_large", "the mounted workspaces exceed this template's byte limit", "max_mount_bytes", tplLim.MaxMountBytes)
				return
			}
		}
	}
	if status, typ, message := s.validateWorkspaceRequest(r, appID(r), workspaceRequest{
		Workspace: in.Input.Workspace,
		Write:     in.Input.WorkspaceWrite,
		Copy:      in.Input.WorkspaceCopy || in.Input.WorkspaceMode == runner.IsolatedCopy || in.Input.WorkspaceMode == runner.IsolatedBuild,
	}, "invalid_task"); status != 0 {
		fail(w, r, status, typ, message, nil)
		return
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
	body, _ := json.Marshal(in)
	hash := sha256.Sum256(body)
	id := randomID()
	idem := r.Header.Get("Idempotency-Key")
	app := appID(r)
	// A repeated submission returns the accepted task before anything that can change over time
	// (file expiry, account availability) is checked, so callers can always reconnect.
	if idem != "" {
		var oldID string
		var oldHash []byte
		e := s.Store.DB.QueryRow(r.Context(), "SELECT id,body_hash FROM tasks WHERE application_id=$1 AND idempotency_key=$2", app, idem).Scan(&oldID, &oldHash)
		if e != nil && !errors.Is(e, pgx.ErrNoRows) {
			internalError(w, r)
			return
		}
		if e == nil {
			if subtle.ConstantTimeCompare(oldHash, hash[:]) != 1 {
				fail(w, r, 409, "idempotency_conflict", "key was used with a different request", nil)
				return
			}
			if e = s.admitKey(r.Context(), r); e != nil {
				if !keyRateFailure(w, r, e) {
					internalError(w, r)
				}
				return
			}
			s.respondTask(w, r, oldID, wait, 200)
			return
		}
	}
	if len(in.OutputSchema) > 0 && string(in.OutputSchema) != "null" {
		if e := runner.ValidateSchema(in.OutputSchema); e != nil {
			fail(w, r, 400, "invalid_schema", "output_schema is not a valid JSON Schema", nil)
			return
		}
	}
	total := 0
	hasImage := false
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
		if isImageFile(name, "") {
			hasImage = true
		}
		fileNames[name] = true
	}
	if total > 1<<20 {
		fail(w, r, 413, "files_too_large", "inline files exceed 1 MB", nil)
		return
	}
	var snapshotRef *SnapshotRef
	if in.Input.SnapshotID != "" {
		snap, snapErr := LoadSnapshot(r.Context(), s.Store.DB, appID(r), in.Input.SnapshotID, in.Input.Tenant, in.Input.SnapshotDigest)
		switch {
		case errors.Is(snapErr, pgx.ErrNoRows):
			fail(w, r, 404, "not_found", "snapshot not found", nil)
			return
		case snapErr != nil:
			fail(w, r, 409, snapshotUnavailable, snapErr.Error(), nil)
			return
		}
		snapshotRef = &SnapshotRef{ID: snap.ID, Digest: snap.Digest, Tenant: snap.Tenant}
		merged := append([]string(nil), snap.FileIDs...)
		for _, id := range in.Input.FileIDs {
			if !slices.Contains(merged, id) {
				merged = append(merged, id)
			}
		}
		in.Input.FileIDs = merged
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
			m, _, getErr := fs.Live(r.Context(), appID(r), fileID)
			if getErr != nil || m.Kind != "input" {
				fail(w, r, 400, "invalid_file", fmt.Sprintf("invalid file ID %q", fileID), map[string]string{"id": fileID})
				return
			}
			name := filedata.SafeName(m.Name)
			if name == "" {
				name = "file"
			}
			if isImageFile(name, m.ContentType) {
				hasImage = true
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
	var profileID string
	if e := s.Store.DB.QueryRow(r.Context(), "SELECT id FROM profiles WHERE name=$1", in.Profile).Scan(&profileID); e != nil {
		fail(w, r, 400, "invalid_profile", "unknown profile", nil)
		return
	}
	if analysisRef != nil {
		// Generated programs run only for an agent profile; a text-only (model) profile never launches code.
		var kind string
		if e := s.Store.DB.QueryRow(r.Context(), "SELECT kind FROM profiles WHERE id=$1", profileID).Scan(&kind); e != nil || kind != "agent" {
			fail(w, r, 422, "profile_cannot_execute_code", "input.analysis needs an agent profile; this profile is text-only and cannot launch code", map[string]string{"profile": in.Profile})
			return
		}
	}
	reqCaps := taskCapabilityRequirements(len(in.OutputSchema) > 0 && string(in.OutputSchema) != "null", hasImage, in.SessionID != "", in.Input.WorkspaceWrite)
	if comp, compErr := profiles.CheckCompatibility(r.Context(), s.Store, in.Profile, reqCaps); compErr == nil && comp.ProfileExists && comp.TotalTargets > 0 && len(comp.Required) > 0 && comp.CompatibleTargets == 0 {
		fail(w, r, http.StatusUnprocessableEntity, "incompatible_profile", "no target in profile satisfies required capabilities", map[string]any{
			"required":          comp.Required,
			"missing_by_target": comp.MissingByTarget,
		})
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
	if e := s.admitKey(r.Context(), r); e != nil {
		if keyRateFailure(w, r, e) {
			return
		}
		internalError(w, r)
		return
	}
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
	if in.SessionID != "" {
		var sessionWorkspace string
		var sessionWrite, sessionCopy bool
		e = tx.QueryRow(r.Context(), `SELECT COALESCE(workspace,''), workspace_writable, workspace_copy FROM sessions WHERE id=$1 FOR UPDATE`, in.SessionID).
			Scan(&sessionWorkspace, &sessionWrite, &sessionCopy)
		if e != nil {
			fail(w, r, 500, "internal", "session lookup failed", nil)
			return
		}
		if in.Input.Workspace == "" && sessionWorkspace != "" {
			// Record the inherited workspace on the task so traces and responses show what ran.
			in.Input.Workspace = sessionWorkspace
			in.Input.WorkspaceWrite = sessionWrite
			in.Input.WorkspaceCopy = sessionCopy
		}
		if in.Input.Workspace != "" {
			if sessionWorkspace == "" {
				// Pin the session's working directory on its first turn.
				if _, e = tx.Exec(r.Context(), `UPDATE sessions SET workspace=$2, workspace_writable=$3, workspace_copy=$4 WHERE id=$1`,
					in.SessionID, in.Input.Workspace, in.Input.WorkspaceWrite, in.Input.WorkspaceCopy); e != nil {
					fail(w, r, 500, "internal", "session workspace could not be stored", nil)
					return
				}
			} else if sessionWorkspace != in.Input.Workspace || sessionWrite != in.Input.WorkspaceWrite || sessionCopy != in.Input.WorkspaceCopy {
				fail(w, r, 400, "workspace_session_mismatch", "workspace must match the session's workspace", nil)
				return
			}
		}
	}
	if err := router.CheckPolicy(r.Context(), s.Store.DB, app, in.Profile); errors.Is(err, router.ErrPolicyDenied) {
		policyDenied(w, r, err)
		return
	}
	if s.metadataOnly(r) {
		fail(w, r, 409, "retention_incompatible", "this application keeps metadata only (payload_retention_seconds=0); durable tasks need stored input", nil)
		return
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
	if _, e = admission.Reserve(r.Context(), tx, app, id, admission.ReserveMicros(), 2*time.Hour); e != nil {
		if budgetFailure(w, r, e) {
			s.maybeBudgetAlert(r.Context(), app)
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
	if in.Input.WorkspaceMode != "" {
		storedInput["workspace_mode"] = in.Input.WorkspaceMode
	}
	if snapshotRef != nil {
		storedInput["snapshot"] = snapshotRef
	}
	if len(workspaceMounts) > 0 {
		storedInput["workspace_mounts"] = workspaceMounts
	}
	if templateRef != nil {
		storedInput["template"] = templateRef
	}
	if analysisRef != nil {
		storedInput["analysis"] = analysisRef
	}
	if in.Input.SourceRevision != "" {
		storedInput["source_revision"] = in.Input.SourceRevision
	}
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
	if cid := correlationID(r); cid != nil && inserted.RowsAffected() > 0 {
		if _, e := tx.Exec(r.Context(), `UPDATE tasks SET correlation_id=$2 WHERE id=$1`, id, cid); e != nil {
			fail(w, r, 500, "internal", "task could not be created", nil)
			return
		}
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
	if cursor, e := strconv.ParseInt(r.URL.Query().Get("cursor"), 10, 64); e == nil && cursor > last {
		last = cursor
	}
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

// cancelTask serves DELETE /v1/tasks/{id}, which keeps answering 404 for a task that is not active.
func (s *Server) cancelTask(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	cancelled, e := s.markCancelled(r.Context(), appID(r), id)
	if e != nil {
		internalError(w, r)
		return
	}
	if !cancelled {
		fail(w, r, 404, "not_found", "active task not found", nil)
		return
	}
	s.getTaskID(w, r, id, 200)
}

// cancelTaskIdempotent serves POST /v1/tasks/{id}/cancel: repeating it, or cancelling a task that
// already finished, returns the task unchanged.
func (s *Server) cancelTaskIdempotent(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, e := s.markCancelled(r.Context(), appID(r), id); e != nil {
		internalError(w, r)
		return
	}
	s.getTaskID(w, r, id, 200)
}

// markCancelled changes the status and records the event together, so event streams always end.
func (s *Server) markCancelled(ctx context.Context, app, id string) (bool, error) {
	tx, e := s.Store.DB.Begin(ctx)
	if e != nil {
		return false, e
	}
	defer tx.Rollback(ctx)
	tag, e := tx.Exec(ctx, `UPDATE tasks SET status='cancelled',finished_at=now() WHERE id=$1 AND application_id=$2 AND status IN ('queued','running')`, id, app)
	if e != nil || tag.RowsAffected() == 0 {
		return false, e
	}
	if _, e = tx.Exec(ctx, "INSERT INTO task_events(task_id,type,data) VALUES($1,'cancelled','{}')", id); e != nil {
		return false, e
	}
	if e = tx.Commit(ctx); e != nil {
		return false, e
	}
	s.enqueueWebhook(ctx, id)
	return true, nil
}

func terminal(status string) bool {
	return status == "succeeded" || status == "failed" || status == "timed_out" || status == "cancelled" || status == "canceled"
}
func (s *Server) getTaskID(w http.ResponseWriter, r *http.Request, id string, status int) {
	var profile, state, sessionID, engine string
	var input, result, errData []byte
	var created time.Time
	var started, finished *time.Time
	var attempt int
	e := s.Store.DB.QueryRow(r.Context(), `SELECT profile,status,input,result,error,created_at,COALESCE(session_id,''),COALESCE(engine,''),attempt,started_at,finished_at FROM tasks WHERE id=$1 AND application_id=$2`, id, appID(r)).Scan(&profile, &state, &input, &result, &errData, &created, &sessionID, &engine, &attempt, &started, &finished)
	if e != nil {
		fail(w, r, 404, "not_found", "task not found", nil)
		return
	}
	out := map[string]any{"id": id, "profile": profile, "status": state, "input": json.RawMessage(input), "created_at": created, "attempt": attempt}
	if sessionID != "" {
		out["session_id"] = sessionID
	}
	if engine != "" {
		out["engine"] = engine
	}
	if started != nil {
		out["started_at"] = *started
	}
	if finished != nil {
		out["finished_at"] = *finished
	}
	if len(result) > 0 {
		out["result"] = json.RawMessage(result)
	}
	if len(errData) > 0 {
		out["error"] = json.RawMessage(errData)
	}
	writeJSON(w, status, out)
}

func isImageFile(name, contentType string) bool {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "image/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return true
	default:
		return false
	}
}

func taskCapabilityRequirements(hasSchema, hasImages, hasSession, workspaceWrite bool) []string {
	var out []string
	if hasSchema {
		out = append(out, "structuredOutput")
	}
	if hasImages {
		out = append(out, "vision")
	}
	if hasSession {
		out = append(out, "sessions")
	}
	if workspaceWrite {
		out = append(out, "workspaceWrite")
	}
	return engines.UniqueCapabilities(out)
}
