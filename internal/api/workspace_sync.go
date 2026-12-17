package api

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Delta synchronisation: the caller sends a manifest (path, size, sha256), gets a plan, stages only the
// bytes the workspace lacks (verified against their digest), then commits atomically against a base
// revision. Staged bytes are per workspace, so deduplication never crosses an authorization boundary.
// Matching digests say the *bytes* are unchanged; they say nothing about whether an earlier model
// answer built from them is still valid.

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

type syncEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type syncRequest struct {
	BaseRevision *int64      `json:"base_revision"`
	Files        []syncEntry `json:"files"`
	Mirror       bool        `json:"mirror"`
	DryRun       bool        `json:"dry_run"`
}

func syncMaxEntries() int { return int(envInt64Value("GW_SYNC_MAX_ENTRIES", 10000)) }

func stagedName(sum string) string { return ".staging/sync-" + sum }

func (s *Server) syncPlan(w http.ResponseWriter, r *http.Request) { s.syncHandle(w, r, true) }
func (s *Server) syncCommit(w http.ResponseWriter, r *http.Request) {
	s.syncHandle(w, r, false)
}

func (s *Server) syncHandle(w http.ResponseWriter, r *http.Request, planOnly bool) {
	id := chi.URLParam(r, "id")
	var in syncRequest
	if !decode(w, r, &in) {
		return
	}
	if len(in.Files) > syncMaxEntries() {
		tooLarge(w, r, "manifest_too_large", "manifest has too many entries", "GW_SYNC_MAX_ENTRIES", int64(syncMaxEntries()))
		return
	}
	want := map[string]syncEntry{}
	for i, e := range in.Files {
		p, ok := cleanRelPath(e.Path)
		if !ok || e.Size < 0 || !sha256Re.MatchString(e.SHA256) {
			fail(w, r, 400, "invalid_manifest", "each entry needs a plain relative path, a non-negative size and a lowercase hex sha256", map[string]any{"index": i})
			return
		}
		if _, dup := want[p]; dup {
			fail(w, r, 400, "invalid_manifest", "duplicate path in manifest", map[string]any{"index": i, "path": p})
			return
		}
		e.Path = p
		want[p] = e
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
	if in.BaseRevision != nil && *in.BaseRevision != ws.Revision {
		fail(w, r, 409, "revision_conflict", "the workspace changed since the revision you based this on", map[string]any{"expected_revision": *in.BaseRevision, "current_revision": ws.Revision})
		return
	}
	rows, err := tx.Query(r.Context(), `SELECT path,size,sha256 FROM workspace_files WHERE workspace_id=$1`, id)
	if err != nil {
		internalError(w, r)
		return
	}
	have := map[string]syncEntry{}
	for rows.Next() {
		var e syncEntry
		_ = rows.Scan(&e.Path, &e.Size, &e.SHA256)
		have[e.Path] = e
	}
	rows.Close()
	root, err := os.OpenRoot(filepath.Join(workspacesDir(), id))
	if err != nil {
		internalError(w, r)
		return
	}
	defer root.Close()
	// existing content by digest in this workspace, so a renamed or copied file needs no upload
	byDigest := map[string]string{}
	for p, e := range have {
		byDigest[e.SHA256] = p
	}
	var missing, changed, unchanged, removals, needUpload, staged []string
	needed := map[string]bool{}
	for p, e := range want {
		cur, ok := have[p]
		switch {
		case ok && cur.SHA256 == e.SHA256 && cur.Size == e.Size:
			unchanged = append(unchanged, p)
			continue
		case ok:
			changed = append(changed, p)
		default:
			missing = append(missing, p)
		}
		if _, local := byDigest[e.SHA256]; local {
			continue
		}
		if st, err := root.Stat(stagedName(e.SHA256)); err == nil && st.Size() == e.Size {
			staged = append(staged, p)
			continue
		}
		if !needed[e.SHA256] {
			needed[e.SHA256] = true
		}
		needUpload = append(needUpload, p)
	}
	for p := range have {
		if _, ok := want[p]; !ok {
			removals = append(removals, p)
		}
	}
	for _, l := range [][]string{missing, changed, unchanged, removals, needUpload, staged} {
		sort.Strings(l)
	}
	nz := func(l []string) []string {
		if l == nil {
			return []string{}
		}
		return l
	}
	plan := map[string]any{"base_revision": ws.Revision, "missing": nz(missing), "changed": nz(changed), "unchanged": nz(unchanged), "removal_candidates": nz(removals), "need_upload": nz(needUpload), "already_staged": nz(staged), "mirror": in.Mirror}
	if planOnly || in.DryRun {
		plan["dry_run"] = !planOnly
		writeJSON(w, 200, plan)
		return
	}
	if len(needUpload) > 0 {
		fail(w, r, 409, "bytes_not_staged", "some changed content has not been staged; PUT it to sync/stage/{sha256} and retry (staged bytes are kept, so the commit resumes)", map[string]any{"need_upload": needUpload})
		return
	}
	// quota
	newUsed := int64(0)
	for p, e := range want {
		_ = p
		newUsed += e.Size
	}
	if !in.Mirror {
		for p, e := range have {
			if _, ok := want[p]; !ok {
				newUsed += e.Size
			}
		}
	}
	if newUsed > ws.Quota {
		fail(w, r, 413, "quota_exceeded", "the synced workspace would exceed its quota", map[string]any{"quota_bytes": ws.Quota, "needed_bytes": newUsed})
		return
	}
	// copy every new content to a final temp name first: a failure here changes nothing
	type step struct{ path, tmp, backup string }
	var steps []step
	undo := func() {
		for i := len(steps) - 1; i >= 0; i-- {
			st := steps[i]
			if st.backup != "" {
				_ = root.Remove(st.path)
				_ = root.Rename(st.backup, st.path)
			}
			_ = root.Remove(st.tmp)
		}
	}
	_ = root.MkdirAll(".staging", 0o700)
	var transferred, reused int64
	for _, p := range append(append([]string{}, missing...), changed...) {
		e := want[p]
		src := stagedName(e.SHA256)
		if lp, ok := byDigest[e.SHA256]; ok {
			src = lp
			reused += e.Size
		} else {
			transferred += e.Size
		}
		tmp := ".staging/" + randomID() + ".sync"
		in, err := root.Open(src)
		if err == nil {
			var out *os.File
			out, err = root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if err == nil {
				h := sha256.New()
				_, err = io.Copy(io.MultiWriter(out, h), in)
				out.Close()
				if err == nil && hex.EncodeToString(h.Sum(nil)) != e.SHA256 {
					err = io.ErrUnexpectedEOF
				}
			}
			in.Close()
		}
		if err != nil {
			_ = root.Remove(tmp)
			undo()
			internalError(w, r)
			return
		}
		steps = append(steps, step{path: p, tmp: tmp})
	}
	for i := range steps {
		st := &steps[i]
		if d := filepath.ToSlash(filepath.Dir(st.path)); d != "." {
			if err := root.MkdirAll(d, 0o755); err != nil {
				undo()
				fail(w, r, 400, "invalid_path", "a parent of a manifest path is a file", map[string]string{"path": st.path})
				return
			}
		}
		if _, ok := have[st.path]; ok {
			st.backup = ".staging/" + randomID() + ".prev"
			if err := root.Rename(st.path, st.backup); err != nil {
				st.backup = ""
				undo()
				internalError(w, r)
				return
			}
		}
		if err := root.Rename(st.tmp, st.path); err != nil {
			undo()
			internalError(w, r)
			return
		}
	}
	var removed []string
	if in.Mirror {
		for _, p := range removals {
			b := ".staging/" + randomID() + ".prev"
			if root.Rename(p, b) == nil {
				removed = append(removed, p+"\x00"+b)
			}
		}
	}
	rollbackAll := func() {
		for _, rb := range removed {
			parts := strings.SplitN(rb, "\x00", 2)
			_ = root.Rename(parts[1], parts[0])
		}
		undo()
	}
	newRev := ws.Revision + 1
	for _, p := range append(append([]string{}, missing...), changed...) {
		e := want[p]
		if _, err := tx.Exec(r.Context(), `INSERT INTO workspace_files(workspace_id,path,size,sha256,revision) VALUES($1,$2,$3,$4,$5)
			ON CONFLICT (workspace_id,path) DO UPDATE SET size=EXCLUDED.size,sha256=EXCLUDED.sha256,revision=EXCLUDED.revision,updated_at=now()`, id, p, e.Size, e.SHA256, newRev); err != nil {
			rollbackAll()
			internalError(w, r)
			return
		}
	}
	if in.Mirror {
		for _, p := range removals {
			_, _ = tx.Exec(r.Context(), `DELETE FROM workspace_files WHERE workspace_id=$1 AND path=$2`, id, p)
		}
	}
	if _, err := tx.Exec(r.Context(), `UPDATE workspaces SET revision=$2,used_bytes=(SELECT COALESCE(SUM(size),0) FROM workspace_files WHERE workspace_id=$1),file_count=(SELECT COUNT(*) FROM workspace_files WHERE workspace_id=$1),updated_at=now() WHERE id=$1`, id, newRev); err != nil {
		rollbackAll()
		internalError(w, r)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		rollbackAll()
		internalError(w, r)
		return
	}
	for _, st := range steps {
		if st.backup != "" {
			_ = root.Remove(st.backup)
		}
	}
	for _, rb := range removed {
		_ = root.Remove(strings.SplitN(rb, "\x00", 2)[1])
	}
	plan["committed"] = true
	plan["workspace_revision"] = newRev
	plan["removed"] = len(removed)
	plan["bytes_transferred"] = transferred
	plan["bytes_reused"] = reused
	writeJSON(w, 200, plan)
}

// syncStage stores bytes for a later commit, verifying that they hash to the digest in the URL.
// Staging the same digest again is a no-op, which is what makes an interrupted sync resumable.
func (s *Server) syncStage(w http.ResponseWriter, r *http.Request) {
	id, sum := chi.URLParam(r, "id"), chi.URLParam(r, "sha")
	if !sha256Re.MatchString(sum) {
		fail(w, r, 400, "invalid_request", "sha256 must be 64 lowercase hex characters", nil)
		return
	}
	var used, quota int64
	if err := s.Store.DB.QueryRow(r.Context(), `SELECT used_bytes,quota_bytes FROM workspaces WHERE id=$1 AND application_id=$2 AND state='active' AND (expires_at IS NULL OR expires_at>now())`, id, appID(r)).Scan(&used, &quota); err != nil {
		fail(w, r, 404, "not_found", "workspace not found", nil)
		return
	}
	root, err := os.OpenRoot(filepath.Join(workspacesDir(), id))
	if err != nil {
		internalError(w, r)
		return
	}
	defer root.Close()
	if _, err := root.Stat(stagedName(sum)); err == nil {
		writeJSON(w, 200, map[string]any{"sha256": sum, "staged": true, "already": true})
		return
	}
	_ = root.MkdirAll(".staging", 0o700)
	max := envInt64Value("GW_FILE_MAX_BYTES", 100<<20)
	tmp := ".staging/" + randomID() + ".part"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		internalError(w, r)
		return
	}
	defer root.Remove(tmp)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), http.MaxBytesReader(w, r.Body, max))
	f.Close()
	if err != nil {
		tooLarge(w, r, "file_too_large", "payload exceeds the per-file limit", "GW_FILE_MAX_BYTES", max)
		return
	}
	if hex.EncodeToString(h.Sum(nil)) != sum {
		fail(w, r, 422, "digest_mismatch", "the bytes do not hash to the digest in the URL; nothing was staged", nil)
		return
	}
	if err := root.Rename(tmp, stagedName(sum)); err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, map[string]any{"sha256": sum, "size": n, "staged": true})
}

// cleanStaging removes staged and temporary bytes older than the given age across all workspaces.
func cleanStaging(maxAge time.Duration) {
	dirs, _ := filepath.Glob(filepath.Join(workspacesDir(), "ws_*", ".staging"))
	for _, d := range dirs {
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > maxAge {
				_ = os.Remove(filepath.Join(d, e.Name()))
			}
		}
	}
}
