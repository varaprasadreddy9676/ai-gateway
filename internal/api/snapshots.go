package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

const (
	maxSnapshotFiles      = 1000
	defaultSnapshotTTL    = 24 * time.Hour
	maxSnapshotTTL        = 30 * 24 * time.Hour
	snapshotUnavailable   = "snapshot_unavailable"
	snapshotDigestMessage = "the snapshot content changed or does not match the expected digest"
)

type snapshotView struct {
	ID        string     `json:"id"`
	Tenant    string     `json:"tenant,omitempty"`
	FileIDs   []string   `json:"file_ids"`
	Digest    string     `json:"digest"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
}

// snapshotDigest is the digest of the pinned content: the sorted "id:sha256" pairs of its files.
func snapshotDigest(lines []string) string {
	sorted := append([]string(nil), lines...)
	sort.Strings(sorted)
	sum := sha256.Sum256([]byte(strings.Join(sorted, "\n")))
	return hex.EncodeToString(sum[:])
}

// createSnapshot pins a set of already uploaded files into an immutable, revocable bundle.
func (s *Server) createSnapshot(w http.ResponseWriter, r *http.Request) {
	var in struct {
		FileIDs    []string `json:"file_ids"`
		Tenant     string   `json:"tenant"`
		TTLSeconds int64    `json:"ttl_seconds"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.FileIDs) == 0 || len(in.FileIDs) > maxSnapshotFiles {
		fail(w, r, 400, "invalid_snapshot", "file_ids must list between 1 and 1000 uploaded files", nil)
		return
	}
	ttl := defaultSnapshotTTL
	if in.TTLSeconds != 0 {
		ttl = time.Duration(in.TTLSeconds) * time.Second
	}
	if ttl <= 0 || ttl > maxSnapshotTTL {
		fail(w, r, 400, "invalid_snapshot", "ttl_seconds must be between 1 and 2592000", nil)
		return
	}
	fs, err := s.fileStore()
	if err != nil {
		internalError(w, r)
		return
	}
	expires := time.Now().Add(ttl)
	seen := map[string]bool{}
	lines := make([]string, 0, len(in.FileIDs))
	for _, id := range in.FileIDs {
		if seen[id] {
			fail(w, r, 400, "invalid_snapshot", "file_ids must be unique", nil)
			return
		}
		seen[id] = true
		m, _, getErr := fs.Live(r.Context(), appID(r), id)
		if getErr != nil || m.Kind != "input" {
			fail(w, r, 400, "invalid_file", "a listed file does not exist, has expired or is not an input file", map[string]string{"id": id})
			return
		}
		// A snapshot never outlives its files: otherwise it would silently lose content.
		if m.ExpiresAt.Before(expires) {
			expires = m.ExpiresAt
		}
		lines = append(lines, id+":"+m.SHA256)
	}
	id := "snap_" + randomID()
	view := snapshotView{ID: id, Tenant: in.Tenant, FileIDs: in.FileIDs, Digest: snapshotDigest(lines), CreatedAt: time.Now().UTC(), ExpiresAt: expires.UTC()}
	if _, err = s.Store.DB.Exec(r.Context(), `INSERT INTO file_snapshots(id,application_id,tenant,file_ids,digest,created_at,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		view.ID, appID(r), view.Tenant, view.FileIDs, view.Digest, view.CreatedAt, view.ExpiresAt); err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (s *Server) getSnapshot(w http.ResponseWriter, r *http.Request) {
	var v snapshotView
	err := s.Store.DB.QueryRow(r.Context(), `SELECT id,tenant,file_ids,digest,created_at,expires_at,revoked_at FROM file_snapshots WHERE id=$1 AND application_id=$2`, chi.URLParam(r, "id"), appID(r)).
		Scan(&v.ID, &v.Tenant, &v.FileIDs, &v.Digest, &v.CreatedAt, &v.ExpiresAt, &v.RevokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, 404, "not_found", "snapshot not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// revokeSnapshot takes effect for every task that has not started executing yet.
func (s *Server) revokeSnapshot(w http.ResponseWriter, r *http.Request) {
	tag, err := s.Store.DB.Exec(r.Context(), `UPDATE file_snapshots SET revoked_at=COALESCE(revoked_at,now()) WHERE id=$1 AND application_id=$2`, chi.URLParam(r, "id"), appID(r))
	if err != nil {
		internalError(w, r)
		return
	}
	if tag.RowsAffected() == 0 {
		fail(w, r, 404, "not_found", "snapshot not found", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SnapshotRef is what a task records about the snapshot it was submitted with.
type SnapshotRef struct {
	ID     string `json:"id"`
	Digest string `json:"digest"`
	Tenant string `json:"tenant,omitempty"`
}

// LoadSnapshot authorizes a snapshot for one application and tenant. It is used at submission and
// again by the worker before dispatch; expectDigest, when set, must match the pinned content.
func LoadSnapshot(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, app, id, tenant, expectDigest string) (snapshotView, error) {
	var v snapshotView
	err := q.QueryRow(ctx, `SELECT id,tenant,file_ids,digest,created_at,expires_at,revoked_at FROM file_snapshots WHERE id=$1 AND application_id=$2`, id, app).
		Scan(&v.ID, &v.Tenant, &v.FileIDs, &v.Digest, &v.CreatedAt, &v.ExpiresAt, &v.RevokedAt)
	if err != nil {
		return v, err
	}
	switch {
	case v.RevokedAt != nil:
		return v, errors.New("snapshot revoked")
	case !v.ExpiresAt.After(time.Now()):
		return v, errors.New("snapshot expired")
	case v.Tenant != "" && v.Tenant != tenant:
		return v, pgx.ErrNoRows // another tenant's snapshot does not exist for this caller
	case expectDigest != "" && expectDigest != v.Digest:
		return v, errors.New(snapshotDigestMessage)
	}
	return v, nil
}
