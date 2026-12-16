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
	if ceiling := PayloadCeiling(); ceiling > 0 {
		if _, _, err := w.ScrubPayloads(ctx, ceiling, now); err != nil {
			return 0, 0, err
		}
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

// PayloadCeiling is the operator limit on how long any content is kept after a task finishes
// (GW_PAYLOAD_RETENTION_MAX, default: the task retention). An application can shorten but never
// extend it.
func PayloadCeiling() time.Duration {
	return retentionEnv("GW_PAYLOAD_RETENTION_MAX", defaultTaskRetention)
}

// ScrubPayloads removes prompts, results, error text, event data and traced bodies of finished tasks
// (and of traced direct requests) once they are older than the effective retention for their
// application: min(application setting, operator ceiling). Metadata (status, timing, tokens, cost)
// stays. It is idempotent, so a restart during cleanup simply resumes on the next run.
func (w *Worker) ScrubPayloads(ctx context.Context, ceiling time.Duration, now time.Time) (scrubbedTasks, scrubbedRequests int64, err error) {
	if ceiling <= 0 {
		return 0, 0, nil
	}
	ceilingSecs := int64(ceiling / time.Second)
	for {
		rows, err := w.db.Query(ctx, `UPDATE tasks t SET input='{}'::jsonb, result=NULL,
				error=CASE WHEN t.error IS NULL THEN NULL ELSE jsonb_build_object('type', t.error->'type') END,
				payload_scrubbed_at=$1
			WHERE t.id IN (
				SELECT t2.id FROM tasks t2 JOIN applications a ON a.id=t2.application_id
				 WHERE t2.payload_scrubbed_at IS NULL AND t2.finished_at IS NOT NULL
				   AND t2.status IN ('succeeded','failed','timed_out','cancelled','canceled')
				   AND t2.finished_at < $1::timestamptz - make_interval(secs => LEAST(COALESCE(a.payload_retention_seconds,$2::int),$2::int))
				 ORDER BY t2.finished_at LIMIT $3)
			RETURNING t.id`, now, ceilingSecs, retentionBatch)
		if err != nil {
			return scrubbedTasks, scrubbedRequests, err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return scrubbedTasks, scrubbedRequests, err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return scrubbedTasks, scrubbedRequests, err
		}
		if len(ids) > 0 {
			if _, err := w.db.Exec(ctx, `UPDATE task_events SET data=CASE WHEN type IN ('failed','cancelled') THEN jsonb_build_object('type', data->'type') ELSE '{}'::jsonb END WHERE task_id = ANY($1)`, ids); err != nil {
				return scrubbedTasks, scrubbedRequests, err
			}
			if _, err := w.db.Exec(ctx, `UPDATE requests SET request_body=NULL, response_body=NULL,
					error=CASE WHEN error IS NULL THEN NULL ELSE jsonb_build_object('status', error->'status') END
				WHERE task_id = ANY($1)`, ids); err != nil {
				return scrubbedTasks, scrubbedRequests, err
			}
		}
		scrubbedTasks += int64(len(ids))
		if len(ids) < retentionBatch {
			break
		}
		if err := ctx.Err(); err != nil {
			return scrubbedTasks, scrubbedRequests, err
		}
	}
	tag, err := w.db.Exec(ctx, `UPDATE requests r SET request_body=NULL, response_body=NULL
		FROM applications a WHERE a.id=r.application_id AND (r.request_body IS NOT NULL OR r.response_body IS NOT NULL)
		  AND r.started_at < $1::timestamptz - make_interval(secs => LEAST(COALESCE(a.payload_retention_seconds,$2::int),$2::int))`, now, ceilingSecs)
	if err != nil {
		return scrubbedTasks, scrubbedRequests, err
	}
	return scrubbedTasks, tag.RowsAffected(), nil
}
