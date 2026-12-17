package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5"

	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
)

func workspacesRoot() string {
	if d := os.Getenv("GW_WORKSPACES_DIR"); d != "" {
		return d
	}
	return "/data/workspaces"
}

// prepareMounts re-authorizes every pinned workspace at dispatch and builds an immutable hard-link
// view of each for this attempt. If any workspace is gone, expired, belongs to another application
// or has moved off its pinned revision, nothing is mounted and the caller fails the task. The
// revision is read before and after linking, so a write racing the link is detected and retried.
// The returned cleanup removes the views.
func (w *Worker) prepareMounts(ctx context.Context, app, taskID string, attempt int, mounts []struct {
	ID       string `json:"id"`
	Alias    string `json:"alias"`
	Revision int64  `json:"revision"`
	Digest   string `json:"manifest_digest"`
}) ([]runner.Mount, func(), error) {
	base := filepath.Join(workspacesRoot(), ".views", taskID+"-"+itoa(attempt))
	cleanup := func() { _ = os.RemoveAll(base) }
	var out []runner.Mount
	for _, m := range mounts {
		dst := filepath.Join(base, m.Alias)
		linked := false
		for try := 0; try < 3 && !linked; try++ {
			_ = os.RemoveAll(dst)
			if err := w.checkMountRevision(ctx, app, m.ID, m.Revision); err != nil {
				cleanup()
				return nil, func() {}, err
			}
			if _, _, err := runner.LinkTree(filepath.Join(workspacesRoot(), m.ID), dst); err != nil {
				cleanup()
				return nil, func() {}, err
			}
			if err := w.checkMountRevision(ctx, app, m.ID, m.Revision); err == nil {
				linked = true
			} else if !errors.Is(err, ErrMountChanged) {
				cleanup()
				return nil, func() {}, err
			}
		}
		if !linked {
			cleanup()
			return nil, func() {}, ErrMountChanged
		}
		out = append(out, runner.Mount{Alias: m.Alias, Source: dst})
	}
	return out, cleanup, nil
}

// ErrMountChanged means a pinned workspace is unavailable or no longer at its pinned revision.
var ErrMountChanged = errors.New("pinned workspace is unavailable or changed")

func (w *Worker) checkMountRevision(ctx context.Context, app, id string, revision int64) error {
	var cur int64
	err := w.db.QueryRow(ctx, `SELECT revision FROM workspaces WHERE id=$1 AND application_id=$2 AND state='active' AND (expires_at IS NULL OR expires_at>now())`, id, app).Scan(&cur)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && cur != revision) {
		return ErrMountChanged
	}
	return err
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func analysisImage(a *runner.AnalysisInfo) string {
	if a == nil {
		return ""
	}
	return a.Image
}
