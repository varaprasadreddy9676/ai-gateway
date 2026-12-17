package api

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// Multiple pinned workspace mounts per task. Each entry names a workspace, optionally the revision
// the caller expects, and an alias; the agent sees it read-only at /mounts/<alias>. Only the current
// revision of a workspace is retained, so asking for an older one is refused rather than silently
// served as something else. The whole request fails if any mount is missing or denied.

type taskMount struct {
	ID       string `json:"id"`
	Revision *int64 `json:"revision,omitempty"`
	Alias    string `json:"alias"`
	Mode     string `json:"mode,omitempty"`
}

var mountAliasRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

var reservedMountAliases = map[string]bool{"workspace": true, "inputs": true, "out": true, "artifacts": true, "source": true, "worktree": true, "tmp": true, "scratch": true, "opt": true, "mounts": true, "config": true}

func taskMountLimits() (count int, bytes int64, files int64) {
	return int(envInt64Value("GW_TASK_MAX_MOUNTS", 8)), envInt64Value("GW_TASK_MAX_MOUNT_BYTES", 1<<30), envInt64Value("GW_TASK_MAX_MOUNT_FILES", 50000)
}

// resolveTaskMounts validates the request and returns the resolved manifest stored on the task.
// It writes the error response itself and reports ok=false.
func (s *Server) resolveTaskMounts(w http.ResponseWriter, r *http.Request, in []taskMount) ([]map[string]any, bool) {
	maxCount, maxBytes, maxFiles := taskMountLimits()
	if len(in) > maxCount {
		fail(w, r, 413, "too_many_mounts", fmt.Sprintf("at most %d workspaces may be mounted (GW_TASK_MAX_MOUNTS)", maxCount), nil)
		return nil, false
	}
	seen := map[string]bool{}
	out := []map[string]any{}
	var totalBytes, totalFiles int64
	for i, m := range in {
		det := map[string]any{"index": i, "field": "workspaces"}
		alias := strings.ToLower(m.Alias)
		switch {
		case m.ID == "":
			fail(w, r, 400, "invalid_mount", "each mount needs a workspace id", det)
		case !mountAliasRe.MatchString(m.Alias) || alias != m.Alias:
			fail(w, r, 400, "invalid_mount", "alias must be 1-32 characters of lowercase letters, digits, '_' or '-', starting with a letter or digit", det)
		case reservedMountAliases[alias]:
			fail(w, r, 400, "mount_alias_reserved", "this alias collides with a reserved directory", det)
		case seen[alias]:
			fail(w, r, 400, "mount_alias_collision", "two mounts use the same alias", det)
		case m.Mode != "" && m.Mode != "read":
			fail(w, r, 400, "unsupported_mount_mode", "only read-only mounts are supported; write results to /out", det)
		default:
			seen[alias] = true
			continue
		}
		return nil, false
	}
	for i, m := range in {
		var rev, size, count int64
		var digest string
		err := s.Store.DB.QueryRow(r.Context(), `SELECT w.revision,w.used_bytes,w.file_count,
			COALESCE((SELECT encode(sha256(convert_to(string_agg(f.path||'|'||f.sha256||'|'||f.size::text, chr(10) ORDER BY f.path),'UTF8')),'hex') FROM workspace_files f WHERE f.workspace_id=w.id),'')
			FROM workspaces w WHERE w.id=$1 AND w.application_id=$2 AND w.state='active' AND (w.expires_at IS NULL OR w.expires_at>now())`, m.ID, appID(r)).Scan(&rev, &size, &count, &digest)
		if err != nil {
			fail(w, r, 404, "workspace_not_found", "a requested workspace does not exist or is not available to this application; nothing was queued", map[string]any{"index": i, "workspace": m.ID})
			return nil, false
		}
		pinned := rev
		if m.Revision != nil && *m.Revision != rev {
			// an older revision is available only if the caller retained it
			var rf int64
			var rb int64
			var rd string
			if err := s.Store.DB.QueryRow(r.Context(), `SELECT file_count,bytes,manifest_digest FROM workspace_revisions WHERE workspace_id=$1 AND revision=$2 AND expires_at>now()`, m.ID, *m.Revision).Scan(&rf, &rb, &rd); err != nil {
				fail(w, r, 409, "revision_unavailable", "that revision is not retained; POST /v1/workspaces/{id}/revisions retains the current one", map[string]any{"index": i, "workspace": m.ID, "requested_revision": *m.Revision, "current_revision": rev})
				return nil, false
			}
			pinned, count, size, digest = *m.Revision, rf, rb, rd
		}
		totalBytes += size
		totalFiles += count
		if totalBytes > maxBytes || totalFiles > maxFiles {
			fail(w, r, 413, "mounts_too_large", "the mounted workspaces exceed the combined size limit (GW_TASK_MAX_MOUNT_BYTES / GW_TASK_MAX_MOUNT_FILES)", nil)
			return nil, false
		}
		if digest == "" {
			h := sha256.Sum256(nil)
			digest = hex.EncodeToString(h[:])
		}
		out = append(out, map[string]any{"id": m.ID, "alias": m.Alias, "revision": pinned, "mode": "read", "manifest_digest": digest, "mount_path": "/mounts/" + m.Alias, "files": count, "bytes": size})
	}
	return out, true
}
