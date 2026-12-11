package tasks

import (
	"context"
	"os"
	"strings"
	"time"
)

const (
	defaultTaskRetention    = 30 * 24 * time.Hour
	defaultRequestRetention = 90 * 24 * time.Hour
	// HistoryCleanupInterval is how often the worker prunes old history.
	HistoryCleanupInterval = time.Hour
	// retentionBatch bounds one DELETE so a large backlog never holds a long transaction.
	retentionBatch = 1000
)

// Retention controls how long history is kept. A zero duration disables that cleanup.
type Retention struct {
	Tasks    time.Duration
	Requests time.Duration
}

// RetentionFromEnv reads GW_TASK_RETENTION (default 720h) and GW_REQUEST_RETENTION
// (default 2160h). Zero disables a cleanup; an unparseable value keeps the default.
func RetentionFromEnv() Retention {
	return Retention{
		Tasks:    retentionEnv("GW_TASK_RETENTION", defaultTaskRetention),
		Requests: retentionEnv("GW_REQUEST_RETENTION", defaultRequestRetention),
	}
}

func retentionEnv(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return fallback
	}
	return d
}

// CleanupHistory deletes request rows and finished tasks older than the configured retention.
// Queued and running tasks are never touched. Deletes run in batches; task events disappear
// with their task, and a request whose task is pruned keeps its usage row with task_id set to
// NULL (migration 017).
func (w *Worker) CleanupHistory(ctx context.Context, r Retention, now time.Time) (deletedTasks, deletedRequests int64, err error) {
	// Per-key rate-limit counters are only meaningful for the current minute; prune an hour.
	if _, err := w.db.Exec(ctx, `DELETE FROM app_key_windows WHERE window_start < $1`, now.Add(-time.Hour)); err != nil {
		return 0, 0, err
	}
	if r.Requests > 0 {
		deletedRequests, err = w.deleteOldRequests(ctx, now.Add(-r.Requests))
		if err != nil {
			return deletedTasks, deletedRequests, err
		}
	}
	if r.Tasks > 0 {
		deletedTasks, err = w.deleteOldTasks(ctx, now.Add(-r.Tasks))
	}
	return deletedTasks, deletedRequests, err
}

func (w *Worker) deleteOldRequests(ctx context.Context, before time.Time) (int64, error) {
	var total int64
	for {
		tag, err := w.db.Exec(ctx, `DELETE FROM requests WHERE id IN (
			SELECT id FROM requests WHERE started_at < $1 ORDER BY started_at LIMIT $2)`, before, retentionBatch)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < retentionBatch {
			return total, nil
		}
		if err := ctx.Err(); err != nil {
			return total, err
		}
	}
}

func (w *Worker) deleteOldTasks(ctx context.Context, before time.Time) (int64, error) {
	var total int64
	for {
		tag, err := w.db.Exec(ctx, `DELETE FROM tasks WHERE id IN (
			SELECT id FROM tasks
			 WHERE finished_at IS NOT NULL AND finished_at < $1
			   AND status IN ('succeeded','failed','timed_out','cancelled','canceled')
			 ORDER BY finished_at LIMIT $2)`, before, retentionBatch)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < retentionBatch {
			return total, nil
		}
		if err := ctx.Err(); err != nil {
			return total, err
		}
	}
}
