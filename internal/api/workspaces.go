package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// Persistent workspaces: an application-scoped, quota-bound directory the caller fills and reads
// through the API. The gateway stores bytes, digests and revisions; what the documents mean stays
// with the caller. Every operation is scoped to the authenticated application; other applications
// get 404. Files are only reached through os.Root, so a crafted path or symlink cannot leave the
// workspace directory.

func workspacesDir() string {
	if d := os.Getenv("GW_WORKSPACES_DIR"); d != "" {
		return d
	}
	return "/data/workspaces"
}
func workspaceDefaultQuota() int64 { return envInt64Value("GW_WORKSPACE_DEFAULT_QUOTA_BYTES", 100<<20) }
func workspaceMaxQuota() int64     { return envInt64Value("GW_WORKSPACE_MAX_QUOTA_BYTES", 1<<30) }

type wsRecord struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	State     string     `json:"state"`
	Revision  int64      `json:"revision"`
	Quota     int64      `json:"quota_bytes"`
	Used      int64      `json:"used_bytes"`
	Files     int        `json:"file_count"`
	ExpiresAt *time.Time `json:"expires_at"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

const wsCols = `id,name,state,revision,quota_bytes,used_bytes,file_count,expires_at,created_at,updated_at`

func scanWS(row pgx.Row) (wsRecord, error) {
	var w wsRecord
	err := row.Scan(&w.ID, &w.Name, &w.State, &w.Revision, &w.Quota, &w.Used, &w.Files, &w.ExpiresAt, &w.CreatedAt, &w.UpdatedAt)
	return w, err
}

// cleanRelPath normalises a workspace-relative path, refusing anything that is not a plain relative path.
func cleanRelPath(p string) (string, bool) {
	if p == "" || len(p) > 512 || strings.ContainsAny(p, "\x00\\") || strings.HasPrefix(p, "/") || p == ".staging" || strings.HasPrefix(p, ".staging/") {
		return "", false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." || len(seg) > 255 {
			return "", false
		}
	}
	return path.Clean(p), true
}

func (s *Server) createWorkspace(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name      string `json:"name"`
		Quota     int64  `json:"quota_bytes"`
		ExpiresIn int64  `json:"expires_in_seconds"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	quota := in.Quota
	if quota == 0 {
		quota = workspaceDefaultQuota()
	}
	if quota < 0 || quota > workspaceMaxQuota() {
		fail(w, r, 400, "invalid_request", fmt.Sprintf("quota_bytes must be between 1 and the operator ceiling of %d", workspaceMaxQuota()), map[string]string{"field": "quota_bytes"})
		return
	}
	var expires any
	if in.ExpiresIn > 0 {
		expires = time.Now().Add(time.Duration(in.ExpiresIn) * time.Second)
	}
	id := "ws_" + randomID()
	if err := os.MkdirAll(filepath.Join(workspacesDir(), id), 0o755); err != nil {
		internalError(w, r)
		return
	}
	row := s.Store.DB.QueryRow(r.Context(), `INSERT INTO workspaces(id,application_id,name,quota_bytes,expires_at) VALUES($1,$2,$3,$4,$5) RETURNING `+wsCols, id, appID(r), in.Name, quota, expires)
	ws, err := scanWS(row)
	if err != nil {
		_ = os.RemoveAll(filepath.Join(workspacesDir(), id))
		internalError(w, r)
		return
	}
	writeJSON(w, 201, ws)
}

func (s *Server) loadWorkspace(w http.ResponseWriter, r *http.Request) (wsRecord, bool) {
	ws, err := scanWS(s.Store.DB.QueryRow(r.Context(), `SELECT `+wsCols+` FROM workspaces WHERE id=$1 AND application_id=$2 AND state='active' AND (expires_at IS NULL OR expires_at>now())`, chi.URLParam(r, "id"), appID(r)))
	if err != nil {
		fail(w, r, 404, "not_found", "workspace not found", nil)
		return wsRecord{}, false
	}
	return ws, true
}

func (s *Server) getWorkspace(w http.ResponseWriter, r *http.Request) {
	if ws, ok := s.loadWorkspace(w, r); ok {
		writeJSON(w, 200, ws)
	}
}

func (s *Server) listWorkspaces(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.Store.DB.Query(r.Context(), `SELECT `+wsCols+` FROM workspaces WHERE application_id=$1 AND state='active' AND (expires_at IS NULL OR expires_at>now()) AND id>$2 ORDER BY id LIMIT $3`, appID(r), r.URL.Query().Get("after"), limit)
	if err != nil {
		internalError(w, r)
		return
	}
	defer rows.Close()
	out := []wsRecord{}
	for rows.Next() {
		ws, err := scanWS(rows)
		if err != nil {
			internalError(w, r)
			return
		}
		out = append(out, ws)
	}
	body := map[string]any{"object": "list", "data": out}
	if len(out) == limit {
		body["next_after"] = out[len(out)-1].ID
	}
	writeJSON(w, 200, body)
}

func (s *Server) updateWorkspace(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.loadWorkspace(w, r)
	if !ok {
		return
	}
	var in struct {
		Name      *string `json:"name"`
		ExpiresIn *int64  `json:"expires_in_seconds"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Name != nil {
		ws.Name = *in.Name
	}
	var expires any = ws.ExpiresAt
	if in.ExpiresIn != nil {
		if *in.ExpiresIn > 0 {
			expires = time.Now().Add(time.Duration(*in.ExpiresIn) * time.Second)
		} else {
			expires = nil
		}
	}
	out, err := scanWS(s.Store.DB.QueryRow(r.Context(), `UPDATE workspaces SET name=$2,expires_at=$3,updated_at=now() WHERE id=$1 RETURNING `+wsCols, ws.ID, ws.Name, expires))
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, out)
}

// deleteWorkspace marks the workspace deleting first (so it disappears at once and cannot be written),
// then removes the bytes and the row. If removal fails the row stays in 'deleting' and the cleanup
// pass retries it.
func (s *Server) deleteWorkspace(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.loadWorkspace(w, r)
	if !ok {
		return
	}
	if _, err := s.Store.DB.Exec(r.Context(), `UPDATE workspaces SET state='deleting' WHERE id=$1`, ws.ID); err != nil {
		internalError(w, r)
		return
	}
	s.finishWorkspaceDelete(context.WithoutCancel(r.Context()), ws.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) finishWorkspaceDelete(ctx context.Context, id string) bool {
	_ = os.RemoveAll(filepath.Join(workspacesDir(), ".retained", id))
	if err := os.RemoveAll(filepath.Join(workspacesDir(), id)); err != nil {
		return false
	}
	_, err := s.Store.DB.Exec(ctx, `DELETE FROM workspaces WHERE id=$1 AND state='deleting'`, id)
	return err == nil
}

// CleanupWorkspaces retries stuck deletions and removes expired workspaces. Safe to call repeatedly.
func (s *Server) CleanupWorkspaces(ctx context.Context) int {
	cleanStaging(time.Hour)
	s.cleanupRetained(ctx)
	_, _ = s.Store.DB.Exec(ctx, `DELETE FROM document_derivations WHERE expires_at<=now()`)
	rows, err := s.Store.DB.Query(ctx, `UPDATE workspaces SET state='deleting' WHERE state='active' AND expires_at IS NOT NULL AND expires_at<=now() RETURNING id`)
	if err == nil {
		rows.Close()
	}
	rows, err = s.Store.DB.Query(ctx, `SELECT id FROM workspaces WHERE state='deleting'`)
	if err != nil {
		return 0
	}
	var ids []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	n := 0
	for _, id := range ids {
		if s.finishWorkspaceDelete(ctx, id) {
			n++
		}
	}
	return n
}

// ---- files ----

type wsFile struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	Revision int64  `json:"revision"`
}

func (s *Server) workspaceTree(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.loadWorkspace(w, r)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	prefix := r.URL.Query().Get("prefix")
	rows, err := s.Store.DB.Query(r.Context(), `SELECT path,size,sha256,revision FROM workspace_files WHERE workspace_id=$1 AND path>$2 AND ($3='' OR starts_with(path,$3)) ORDER BY path LIMIT $4`, ws.ID, r.URL.Query().Get("after"), prefix, limit)
	if err != nil {
		internalError(w, r)
		return
	}
	defer rows.Close()
	files := []wsFile{}
	for rows.Next() {
		var f wsFile
		_ = rows.Scan(&f.Path, &f.Size, &f.SHA256, &f.Revision)
		files = append(files, f)
	}
	body := map[string]any{"object": "list", "workspace_revision": ws.Revision, "data": files}
	if len(files) == limit {
		body["next_after"] = files[len(files)-1].Path
	}
	writeJSON(w, 200, body)
}

func (s *Server) wsFilePath(w http.ResponseWriter, r *http.Request) (string, bool) {
	p, ok := cleanRelPath(chi.URLParam(r, "*"))
	if !ok {
		fail(w, r, 400, "invalid_path", "path must be a plain workspace-relative path without '.', '..', empty segments or backslashes", map[string]string{"field": "path"})
	}
	return p, ok
}

func (s *Server) workspaceRead(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.loadWorkspace(w, r)
	if !ok {
		return
	}
	p, ok := s.wsFilePath(w, r)
	if !ok {
		return
	}
	var f wsFile
	if err := s.Store.DB.QueryRow(r.Context(), `SELECT path,size,sha256,revision FROM workspace_files WHERE workspace_id=$1 AND path=$2`, ws.ID, p).Scan(&f.Path, &f.Size, &f.SHA256, &f.Revision); err != nil {
		fail(w, r, 404, "not_found", "no such file in this workspace", nil)
		return
	}
	if r.URL.Query().Get("meta") == "1" {
		writeJSON(w, 200, f)
		return
	}
	root, err := os.OpenRoot(filepath.Join(workspacesDir(), ws.ID))
	if err != nil {
		internalError(w, r)
		return
	}
	defer root.Close()
	file, err := root.Open(p)
	if err != nil {
		fail(w, r, 404, "not_found", "the file's content is missing", nil)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(f.Size, 10))
	w.Header().Set("ETag", `"`+f.SHA256+`"`)
	w.Header().Set("X-File-Revision", strconv.FormatInt(f.Revision, 10))
	w.Header().Set("X-Workspace-Revision", strconv.FormatInt(ws.Revision, 10))
	_, _ = io.Copy(w, file)
}

// expectedRevision parses X-Expected-Revision (the workspace revision the caller based its edit on).
func expectedRevision(r *http.Request) (int64, bool, bool) {
	v := r.Header.Get("X-Expected-Revision")
	if v == "" {
		return 0, false, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, true, err == nil && n >= 0
}

type mutation struct {
	append  bool
	idemKey string
}

func (s *Server) workspaceWrite(w http.ResponseWriter, r *http.Request) {
	s.workspaceMutate(w, r, mutation{})
}
func (s *Server) workspaceAppend(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Idempotency-Key")
	if key == "" || len(key) > 200 {
		fail(w, r, 400, "idempotency_key_required", "append requires an Idempotency-Key header (at most 200 characters)", nil)
		return
	}
	s.workspaceMutate(w, r, mutation{append: true, idemKey: key})
}

// workspaceMutate replaces or appends to a file atomically under the workspace row lock, so quota
// accounting, the revision check and the file change are one decision. Appends insert no delimiter:
// the payload bytes are appended exactly as sent.
func (s *Server) workspaceMutate(w http.ResponseWriter, r *http.Request, m mutation) {
	id := chi.URLParam(r, "id")
	p, ok := s.wsFilePath(w, r)
	if !ok {
		return
	}
	expect, hasExpect, valid := expectedRevision(r)
	if !valid {
		fail(w, r, 400, "invalid_request", "X-Expected-Revision must be a non-negative integer", nil)
		return
	}
	maxFile := envInt64Value("GW_FILE_MAX_BYTES", 100<<20)
	root, err := os.OpenRoot(filepath.Join(workspacesDir(), id))
	if err != nil {
		fail(w, r, 404, "not_found", "workspace not found", nil)
		return
	}
	defer root.Close()
	// Stage the payload outside the lock, bounded, hashing as it streams.
	_ = root.MkdirAll(".staging", 0o700)
	tmpName := ".staging/" + randomID()
	tmp, err := root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		internalError(w, r)
		return
	}
	defer root.Remove(tmpName)
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, h), http.MaxBytesReader(w, r.Body, maxFile))
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		var tooBig *http.MaxBytesError
		if errors.As(copyErr, &tooBig) {
			tooLarge(w, r, "file_too_large", "payload exceeds the per-file limit", "GW_FILE_MAX_BYTES", maxFile)
			return
		}
		fail(w, r, 400, "invalid_request", "request body could not be read", nil)
		return
	}
	payloadSum := hex.EncodeToString(h.Sum(nil))

	tx, err := s.Store.DB.Begin(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	defer tx.Rollback(r.Context())
	ws, err := scanWS(tx.QueryRow(r.Context(), `SELECT `+wsCols+` FROM workspaces WHERE id=$1 AND application_id=$2 AND state='active' AND (expires_at IS NULL OR expires_at>now()) FOR UPDATE`, id, appID(r)))
	if err != nil {
		fail(w, r, 404, "not_found", "workspace not found", nil)
		return
	}
	if m.append {
		// An exact replay returns the original outcome before any revision check.
		var prevSum string
		var prev []byte
		err := tx.QueryRow(r.Context(), `SELECT payload_sha256,result FROM workspace_appends WHERE workspace_id=$1 AND path=$2 AND idem_key=$3`, id, p, m.idemKey).Scan(&prevSum, &prev)
		if err == nil {
			if prevSum != payloadSum {
				fail(w, r, 409, "idempotency_conflict", "this Idempotency-Key was already used with a different payload", nil)
				return
			}
			w.Header().Set("Idempotent-Replayed", "true")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(prev)
			return
		}
	}
	if hasExpect && expect != ws.Revision {
		fail(w, r, 409, "revision_conflict", "the workspace changed since the revision you based this on", map[string]any{"expected_revision": expect, "current_revision": ws.Revision})
		return
	}
	var old wsFile
	exists := tx.QueryRow(r.Context(), `SELECT path,size,sha256,revision FROM workspace_files WHERE workspace_id=$1 AND path=$2`, id, p).Scan(&old.Path, &old.Size, &old.SHA256, &old.Revision) == nil
	if m.append && !exists {
		// Appending to a path that does not exist creates it (an empty prefix).
		old = wsFile{Path: p}
	}
	newSize := n
	if m.append {
		newSize = old.Size + n
	}
	if newSize > maxFile {
		tooLarge(w, r, "file_too_large", "the resulting file exceeds the per-file limit", "GW_FILE_MAX_BYTES", maxFile)
		return
	}
	delta := newSize
	if exists || m.append {
		delta = newSize - old.Size
	}
	if ws.Used+delta > ws.Quota {
		fail(w, r, 413, "quota_exceeded", "this write would exceed the workspace quota", map[string]any{"quota_bytes": ws.Quota, "used_bytes": ws.Used, "needed_bytes": delta})
		return
	}
	// Build the final bytes next to the target, then rename into place (atomic replace).
	if dir := path.Dir(p); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			fail(w, r, 400, "invalid_path", "a parent of this path is a file", map[string]string{"field": "path"})
			return
		}
	}
	finalName := ".staging/" + randomID() + ".final"
	final, err := root.OpenFile(finalName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		internalError(w, r)
		return
	}
	defer root.Remove(finalName)
	fh := sha256.New()
	out := io.MultiWriter(final, fh)
	if m.append && exists {
		prev, err := root.Open(p)
		if err != nil {
			_ = final.Close()
			internalError(w, r)
			return
		}
		_, err = io.Copy(out, prev)
		prev.Close()
		if err != nil {
			_ = final.Close()
			internalError(w, r)
			return
		}
	}
	staged, err := root.Open(tmpName)
	if err != nil {
		_ = final.Close()
		internalError(w, r)
		return
	}
	_, err = io.Copy(out, staged)
	staged.Close()
	if err != nil || final.Close() != nil {
		internalError(w, r)
		return
	}
	newRev := ws.Revision + 1
	sum := hex.EncodeToString(fh.Sum(nil))
	if _, err := tx.Exec(r.Context(), `INSERT INTO workspace_files(workspace_id,path,size,sha256,revision) VALUES($1,$2,$3,$4,$5)
		ON CONFLICT (workspace_id,path) DO UPDATE SET size=EXCLUDED.size,sha256=EXCLUDED.sha256,revision=EXCLUDED.revision,updated_at=now()`, id, p, newSize, sum, newRev); err != nil {
		internalError(w, r)
		return
	}
	countDelta := 0
	if !exists {
		countDelta = 1
	}
	if _, err := tx.Exec(r.Context(), `UPDATE workspaces SET revision=$2,used_bytes=used_bytes+$3,file_count=file_count+$4,updated_at=now() WHERE id=$1`, id, newRev, delta, countDelta); err != nil {
		internalError(w, r)
		return
	}
	resJSON, _ := json.Marshal(map[string]any{"path": p, "size": newSize, "sha256": sum, "revision": newRev, "workspace_revision": newRev, "appended_bytes": map[bool]int64{true: n, false: 0}[m.append]})
	if m.append {
		if _, err := tx.Exec(r.Context(), `INSERT INTO workspace_appends(workspace_id,path,idem_key,payload_sha256,result) VALUES($1,$2,$3,$4,$5)`, id, p, m.idemKey, payloadSum, resJSON); err != nil {
			internalError(w, r)
			return
		}
	}
	// The rename happens before commit; if the commit fails the old bytes are gone but the row still
	// describes them, so do the rename last and restore on failure.
	var backup string
	if exists {
		backup = ".staging/" + randomID() + ".prev"
		if err := root.Rename(p, backup); err != nil {
			internalError(w, r)
			return
		}
	}
	if err := root.Rename(finalName, p); err != nil {
		if backup != "" {
			_ = root.Rename(backup, p)
		}
		internalError(w, r)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		_ = root.Remove(p)
		if backup != "" {
			_ = root.Rename(backup, p)
		}
		internalError(w, r)
		return
	}
	if backup != "" {
		_ = root.Remove(backup)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(resJSON)
}

func (s *Server) workspaceDeleteFile(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	p, ok := s.wsFilePath(w, r)
	if !ok {
		return
	}
	expect, hasExpect, valid := expectedRevision(r)
	if !valid {
		fail(w, r, 400, "invalid_request", "X-Expected-Revision must be a non-negative integer", nil)
		return
	}
	tx, err := s.Store.DB.Begin(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	defer tx.Rollback(r.Context())
	ws, err := scanWS(tx.QueryRow(r.Context(), `SELECT `+wsCols+` FROM workspaces WHERE id=$1 AND application_id=$2 AND state='active' AND (expires_at IS NULL OR expires_at>now()) FOR UPDATE`, id, appID(r)))
	if err != nil {
		fail(w, r, 404, "not_found", "workspace not found", nil)
		return
	}
	if hasExpect && expect != ws.Revision {
		fail(w, r, 409, "revision_conflict", "the workspace changed since the revision you based this on", map[string]any{"expected_revision": expect, "current_revision": ws.Revision})
		return
	}
	var size int64
	if err := tx.QueryRow(r.Context(), `DELETE FROM workspace_files WHERE workspace_id=$1 AND path=$2 RETURNING size`, id, p).Scan(&size); err != nil {
		fail(w, r, 404, "not_found", "no such file in this workspace", nil)
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE workspaces SET revision=revision+1,used_bytes=used_bytes-$2,file_count=file_count-1,updated_at=now() WHERE id=$1`, id, size); err != nil {
		internalError(w, r)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		internalError(w, r)
		return
	}
	if root, err := os.OpenRoot(filepath.Join(workspacesDir(), id)); err == nil {
		_ = root.Remove(p)
		root.Close()
	}
	writeJSON(w, 200, map[string]any{"path": p, "deleted": true, "workspace_revision": ws.Revision + 1})
}
