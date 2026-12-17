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

// CleanupHistoryForApps applies each application's retention override (hours; NULL inherits
// the global setting, 0 keeps forever) to that application's tasks and request records.
// Rows without an application keep the global defaults.
func (w *Worker) CleanupHistoryForApps(ctx context.Context, defaults Retention, now time.Time) (deletedTasks, deletedRequests int64, err error) {
	if _, err = w.db.Exec(ctx, `DELETE FROM app_key_windows WHERE window_start < $1`, now.Add(-time.Hour)); err != nil {
		return 0, 0, err
	}
	rows, err := w.db.Query(ctx, `SELECT id, task_retention_hours, request_retention_hours FROM applications`)
	if err != nil {
		return 0, 0, err
	}
	type scope struct {
		id           string
		taskHours    *int
		requestHours *int
	}
	var scopes []scope
	for rows.Next() {
		var s scope
		if err = rows.Scan(&s.id, &s.taskHours, &s.requestHours); err != nil {
			rows.Close()
			return deletedTasks, deletedRequests, err
		}
		scopes = append(scopes, s)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return deletedTasks, deletedRequests, err
	}
	rows.Close()

	for _, s := range scopes {
		r := defaults
		if s.taskHours != nil {
			r.Tasks = time.Duration(*s.taskHours) * time.Hour
		}
		if s.requestHours != nil {
			r.Requests = time.Duration(*s.requestHours) * time.Hour
		}
		dt, dr, e := w.cleanupHistoryScope(ctx, r, s.id, now)
		deletedTasks += dt
		deletedRequests += dr
		if e != nil {
			return deletedTasks, deletedRequests, e
		}
	}
	// Rows with no application (legacy data) follow the global defaults.
	dt, dr, e := w.cleanupHistoryScope(ctx, defaults, "", now)
	deletedTasks += dt
	deletedRequests += dr
	return deletedTasks, deletedRequests, e
}

func (w *Worker) cleanupHistoryScope(ctx context.Context, r Retention, appID string, now time.Time) (deletedTasks, deletedRequests int64, err error) {
	if r.Requests > 0 {
		deletedRequests, err = w.deleteOldRequestsScope(ctx, now.Add(-r.Requests), appID)
		if err != nil {
			return 0, deletedRequests, err
		}
	}
	if r.Tasks > 0 {
		deletedTasks, err = w.deleteOldTasksScope(ctx, now.Add(-r.Tasks), appID)
	}
	return deletedTasks, deletedRequests, err
}

func (w *Worker) deleteOldRequestsScope(ctx context.Context, before time.Time, appID string) (int64, error) {
	var total int64
	for {
		var tag interface{ RowsAffected() int64 }
		var err error
		if appID == "" {
			tag, err = w.db.Exec(ctx, `DELETE FROM requests WHERE id IN (
				SELECT id FROM requests WHERE application_id IS NULL AND started_at < $1 ORDER BY started_at LIMIT $2)`, before, retentionBatch)
		} else {
			tag, err = w.db.Exec(ctx, `DELETE FROM requests WHERE id IN (
				SELECT id FROM requests WHERE application_id=$3 AND started_at < $1 ORDER BY started_at LIMIT $2)`, before, retentionBatch, appID)
		}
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

func (w *Worker) deleteOldTasksScope(ctx context.Context, before time.Time, appID string) (int64, error) {
	var total int64
	for {
		var tag interface{ RowsAffected() int64 }
		var err error
		if appID == "" {
			tag, err = w.db.Exec(ctx, `DELETE FROM tasks WHERE id IN (
				SELECT id FROM tasks
				 WHERE application_id IS NULL AND finished_at IS NOT NULL AND finished_at < $1
				   AND status IN ('succeeded','failed','timed_out','cancelled','canceled')
				 ORDER BY finished_at LIMIT $2)`, before, retentionBatch)
		} else {
			tag, err = w.db.Exec(ctx, `DELETE FROM tasks WHERE id IN (
				SELECT id FROM tasks
				 WHERE application_id=$3 AND finished_at IS NOT NULL AND finished_at < $1
				   AND status IN ('succeeded','failed','timed_out','cancelled','canceled')
				 ORDER BY finished_at LIMIT $2)`, before, retentionBatch, appID)
		}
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
