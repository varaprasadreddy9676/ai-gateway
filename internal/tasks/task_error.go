package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
)

// taskErrorJSON turns a failure into the typed error callers act on. error_code is stable;
// message is for people and must not be matched.
func taskErrorJSON(e error) []byte {
	b, _ := json.Marshal(errorFields(e))
	return b
}

// describeTaskError adds what is only known when a task finishes.
func describeTaskError(e error, taskID, engine string, retryAfter int) []byte {
	fields := errorFields(e)
	fields["request_id"] = taskID
	if engine != "" {
		fields["engine"] = engine
	}
	if retryAfter > 0 {
		fields["retry_after_seconds"], fields["retry_after_source"] = retryAfter, "gateway_cooldown"
	}
	b, _ := json.Marshal(fields)
	return b
}

func errorFields(e error) map[string]any {
	code := string(engines.KindOf(e))
	stage, retryable, recovery := "engine_execution", false, "Check the task events for diagnostics, then retry or contact the gateway operator."
	message := errorString(e)
	lower := strings.ToLower(message)
	switch {
	case errors.Is(e, runner.ErrTimeout) || code == string(engines.FailureTimeout):
		code, retryable, recovery = "timeout", true, "Retry with less input, or ask for a longer profile timeout."
	case message == "task cancelled":
		code, recovery = "cancelled", "Submit a new task if the work is still needed."
	case errors.Is(e, runner.ErrInvalidWorkspace) || errors.Is(e, runner.ErrWorkspaceNotAllowed) || strings.Contains(lower, "source revision") || strings.Contains(lower, "prepare isolated copy") || strings.Contains(lower, "project is not trusted"):
		code, stage, recovery = "workspace_error", "workspace_preparation", "Check the workspace path and that the checkout is at the requested revision."
	case code == string(engines.FailureRateLimited):
		retryable, recovery = true, "Retry after the reported time, or use a profile with another account."
	case code == string(engines.FailureAuth):
		recovery = "The gateway operator must sign the account in again."
	case code == string(engines.FailureInvalidRequest):
		stage, recovery = "request_validation", "Correct the model, schema or request; retrying unchanged will fail again."
	case code == string(engines.FailureInvalidOutput):
		stage, recovery = "output_validation", "The model ran but did not follow the schema. Simplify the schema or the instructions."
	}
	if e != nil && retryReason(e) == "transient_network" {
		retryable = true
	}
	fields := map[string]any{"message": message, "error_code": code, "stage": stage, "retryable": retryable, "recovery": recovery}
	var failure *engines.Failure
	if errors.As(e, &failure) && failure.ExitCode != 0 {
		fields["exit_code"] = failure.ExitCode
	}
	return fields
}

// cooldownRemaining returns the shortest cooldown left among the skipped accounts, in seconds.
// It is the gateway's own back-off, not a quota reset reported by the provider.
func (w *Worker) cooldownRemaining(ctx context.Context, skips []router.Skip) int {
	ids := make([]string, 0, len(skips))
	for _, s := range skips {
		ids = append(ids, s.AccountID)
	}
	var seconds int
	_ = w.db.QueryRow(ctx, `SELECT COALESCE(ceil(extract(epoch FROM min(cooldown_until)-now())),0)::int FROM accounts WHERE id = ANY($1) AND cooldown_until > now()`, ids).Scan(&seconds)
	return seconds
}

// failQueued ends a task that can never start.
func (w *Worker) failQueued(ctx context.Context, id, code, stage, message, recovery string) error {
	data, _ := json.Marshal(map[string]any{"error_code": code, "stage": stage, "message": message, "retryable": false, "recovery": recovery, "request_id": id})
	if w.failWithEvent(ctx, id, data, `UPDATE tasks SET status='failed',error=$2,finished_at=now() WHERE id=$1 AND status='queued'`, id, data) {
		w.notifyWebhook(ctx, id)
	}
	return nil
}

// failWithEvent marks a task failed and records its terminal 'failed' event in one transaction, so a
// reader that sees status=failed also sees the event. It reports whether this call ended the task.
func (w *Worker) failWithEvent(ctx context.Context, id string, data []byte, updateSQL string, args ...any) bool {
	tx, err := w.db.Begin(ctx)
	if err != nil {
		return false
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, updateSQL, args...)
	if err != nil || tag.RowsAffected() == 0 {
		return false
	}
	if _, err = tx.Exec(ctx, `INSERT INTO task_events(task_id,type,data) VALUES($1,'failed',$2)`, id, data); err != nil {
		return false
	}
	return tx.Commit(ctx) == nil
}
