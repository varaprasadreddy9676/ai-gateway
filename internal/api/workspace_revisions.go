package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
)

// Retained revisions. A workspace only keeps its current bytes, so a task can normally pin only the
// current revision. Retaining a revision hard-links its files into .retained/<workspace>/<revision>;
// files are only ever replaced by rename, so the linked bytes never change. Hard links share storage
// with the live files until those are replaced, so retained revisions are bounded by count and age
// rather than counted against the workspace quota.

func maxRetainedRevisions() int { return int(envInt64Value("GW_WORKSPACE_MAX_RETAINED", 5)) }
func retainDefaultTTL() int64   { return envInt64Value("GW_WORKSPACE_RETAIN_DEFAULT_SECONDS", 7*24*3600) }
func retainMaxTTL() int64       { return envInt64Value("GW_WORKSPACE_RETAIN_MAX_SECONDS", 30*24*3600) }

func retainedDir(wsID string, rev int64) string {
	return filepath.Join(workspacesDir(), ".retained", wsID, strconv.FormatInt(rev, 10))
}

// manifestDigestSQL is the digest of a workspace's current file list (path, sha256, size).
const manifestDigestSQL = `COALESCE((SELECT encode(sha256(convert_to(string_agg(f.path||'|'||f.sha256||'|'||f.size::text, chr(10) ORDER BY f.path),'UTF8')),'hex') FROM workspace_files f WHERE f.workspace_id=$1),'')`

type retainedRevision struct {
	Revision  int64     `json:"revision"`
	Digest    string    `json:"manifest_digest"`
	Files     int       `json:"file_count"`
	Bytes     int64     `json:"bytes"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// retainRevision keeps the workspace's current revision. Retaining one that is already retained
// returns it (and never shortens it), so the call is idempotent.
func (s *Server) retainRevision(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TTLSeconds int64 `json:"ttl_seconds"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	ttl := in.TTLSeconds
	if ttl == 0 {
		ttl = retainDefaultTTL()
	}
	if ttl < 0 || ttl > retainMaxTTL() {
		fail(w, r, 400, "invalid_request", "ttl_seconds must be between 1 and the operator ceiling of "+strconv.FormatInt(retainMaxTTL(), 10), map[string]string{"field": "ttl_seconds"})
		return
	}
	tx, err := s.Store.DB.Begin(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	defer tx.Rollback(r.Context())
	ws, err := scanWS(tx.QueryRow(r.Context(), `SELECT `+wsCols+` FROM workspaces WHERE id=$1 AND application_id=$2 AND state='active' AND (expires_at IS NULL OR expires_at>now()) FOR UPDATE`, chi.URLParam(r, "id"), appID(r)))
	if err != nil {
		fail(w, r, 404, "not_found", "workspace not found", nil)
		return
	}
	// drop expired rows first so they do not count against the limit
	s.dropExpiredRevisions(r, ws.ID)
	var rv retainedRevision
	err = tx.QueryRow(r.Context(), `SELECT revision,manifest_digest,file_count,bytes,created_at,expires_at FROM workspace_revisions WHERE workspace_id=$1 AND revision=$2 AND expires_at>now()`, ws.ID, ws.Revision).
		Scan(&rv.Revision, &rv.Digest, &rv.Files, &rv.Bytes, &rv.CreatedAt, &rv.ExpiresAt)
	if err == nil {
		writeJSON(w, 200, rv)
		return
	}
	var n int
	_ = tx.QueryRow(r.Context(), `SELECT count(*) FROM workspace_revisions WHERE workspace_id=$1 AND expires_at>now()`, ws.ID).Scan(&n)
	if n >= maxRetainedRevisions() {
		fail(w, r, 409, "retention_limit", "this workspace already retains the maximum number of revisions; release one first", map[string]any{"limit": maxRetainedRevisions()})
		return
	}
	var digest string
	if err := tx.QueryRow(r.Context(), `SELECT `+manifestDigestSQL, ws.ID).Scan(&digest); err != nil {
		internalError(w, r)
		return
	}
	if digest == "" {
		h := sha256.Sum256(nil)
		digest = hex.EncodeToString(h[:])
	}
	dst := retainedDir(ws.ID, ws.Revision)
	_ = os.RemoveAll(dst) // a leftover from a failed earlier attempt
	files, size, err := runner.LinkTree(filepath.Join(workspacesDir(), ws.ID), dst)
	if err != nil {
		_ = os.RemoveAll(dst)
		internalError(w, r)
		return
	}
	expires := time.Now().Add(time.Duration(ttl) * time.Second)
	err = tx.QueryRow(r.Context(), `INSERT INTO workspace_revisions(workspace_id,revision,manifest_digest,file_count,bytes,expires_at) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (workspace_id,revision) DO UPDATE SET expires_at=EXCLUDED.expires_at,created_at=now() RETURNING revision,manifest_digest,file_count,bytes,created_at,expires_at`,
		ws.ID, ws.Revision, digest, files, size, expires).Scan(&rv.Revision, &rv.Digest, &rv.Files, &rv.Bytes, &rv.CreatedAt, &rv.ExpiresAt)
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		_ = os.RemoveAll(dst)
		internalError(w, r)
		return
	}
	writeJSON(w, 201, rv)
}

func (s *Server) dropExpiredRevisions(r *http.Request, wsID string) {
	rows, err := s.Store.DB.Query(r.Context(), `DELETE FROM workspace_revisions WHERE workspace_id=$1 AND expires_at<=now() RETURNING revision`, wsID)
	if err != nil {
		return
	}
	var revs []int64
	for rows.Next() {
		var v int64
		_ = rows.Scan(&v)
		revs = append(revs, v)
	}
	rows.Close()
	for _, v := range revs {
		_ = os.RemoveAll(retainedDir(wsID, v))
	}
}

func (s *Server) listRetainedRevisions(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.loadWorkspace(w, r)
	if !ok {
		return
	}
	rows, err := s.Store.DB.Query(r.Context(), `SELECT revision,manifest_digest,file_count,bytes,created_at,expires_at FROM workspace_revisions WHERE workspace_id=$1 AND expires_at>now() ORDER BY revision`, ws.ID)
	if err != nil {
		internalError(w, r)
		return
	}
	defer rows.Close()
	out := []retainedRevision{}
	for rows.Next() {
		var rv retainedRevision
		_ = rows.Scan(&rv.Revision, &rv.Digest, &rv.Files, &rv.Bytes, &rv.CreatedAt, &rv.ExpiresAt)
		out = append(out, rv)
	}
	writeJSON(w, 200, map[string]any{"current_revision": ws.Revision, "retained": out})
}

// releaseRevision frees a retained revision. Tasks already dispatched keep their own views; a task
// still queued against it will end as workspace_unavailable.
func (s *Server) releaseRevision(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.loadWorkspace(w, r)
	if !ok {
		return
	}
	rev, err := strconv.ParseInt(chi.URLParam(r, "rev"), 10, 64)
	if err != nil {
		fail(w, r, 400, "invalid_request", "revision must be an integer", nil)
		return
	}
	tag, err := s.Store.DB.Exec(r.Context(), `DELETE FROM workspace_revisions WHERE workspace_id=$1 AND revision=$2`, ws.ID, rev)
	if err != nil {
		internalError(w, r)
		return
	}
	if tag.RowsAffected() == 0 {
		fail(w, r, 404, "not_found", "that revision is not retained", nil)
		return
	}
	_ = os.RemoveAll(retainedDir(ws.ID, rev))
	w.WriteHeader(http.StatusNoContent)
}

// cleanupRetained removes expired retained revisions (rows and bytes) across all workspaces.
func (s *Server) cleanupRetained(ctx context.Context) {
	rows, err := s.Store.DB.Query(ctx, `DELETE FROM workspace_revisions WHERE expires_at<=now() RETURNING workspace_id,revision`)
	if err != nil {
		return
	}
	type k struct {
		id  string
		rev int64
	}
	var ks []k
	for rows.Next() {
		var x k
		_ = rows.Scan(&x.id, &x.rev)
		ks = append(ks, x)
	}
	rows.Close()
	for _, x := range ks {
		_ = os.RemoveAll(retainedDir(x.id, x.rev))
	}
}
