package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/varaprasadreddy9676/ai-gateway/internal/admission"
	"github.com/varaprasadreddy9676/ai-gateway/internal/tasks"
)

// DBSubmitter runs chat completions as ordinary tasks on the queue, so chat gets the same
// routing, fallback, sandboxing and usage logging as any other task.
type DBSubmitter struct {
	DB    *pgxpool.Pool
	River *river.Client[pgx.Tx]
}

const pollInterval = 300 * time.Millisecond

func (d *DBSubmitter) Submit(ctx context.Context, appID, profile string, in ChatInput) (string, error) {
	if d.River == nil {
		return "", errors.New("task queue not configured")
	}
	id := randomID()
	input, _ := json.Marshal(map[string]any{"instructions": in.Prompt})
	tx, err := d.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	priority, err := admission.Admit(ctx, tx, appID)
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx,
		`INSERT INTO tasks(id,application_id,profile,session_id,status,input,priority) VALUES($1,$2,$3,NULLIF($4,''),'queued',$5,$6)`,
		id, appID, profile, in.SessionID, input, priority); err != nil {
		return "", err
	}
	if err = nextSessionOrder(ctx, tx, appID, profile, in.SessionID, id); err != nil {
		return "", err
	}
	job, err := d.River.InsertTx(ctx, tx, tasks.Args{TaskID: id}, &river.InsertOpts{Queue: "tasks", Priority: priority})
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `UPDATE tasks SET river_job_id=$2 WHERE id=$1`, id, job.Job.ID); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO task_events(task_id,type,data) VALUES($1,'queued','{}')`, id); err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}

func (d *DBSubmitter) Wait(ctx context.Context, taskID string, timeout time.Duration) (Task, error) {
	deadline := time.Now().Add(timeout)
	for {
		t, err := d.load(ctx, taskID)
		if err != nil || terminal(t.Status) {
			return t, err
		}
		if time.Now().After(deadline) {
			return t, &TaskError{Type: "timeout", Message: "the task did not finish in time", Details: map[string]string{"task_id": taskID}}
		}
		select {
		case <-ctx.Done():
			return t, ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

func (d *DBSubmitter) load(ctx context.Context, taskID string) (Task, error) {
	var status string
	var result, errData []byte
	if err := d.DB.QueryRow(ctx, `SELECT status, result, error FROM tasks WHERE id=$1`, taskID).
		Scan(&status, &result, &errData); err != nil {
		return Task{}, err
	}
	t := Task{ID: taskID, Status: status}
	var r struct {
		Text         string `json:"text"`
		InputTokens  int64  `json:"input_tokens"`
		OutputTokens int64  `json:"output_tokens"`
	}
	if len(result) > 0 && json.Unmarshal(result, &r) == nil {
		t.Text = r.Text
		if r.InputTokens > 0 || r.OutputTokens > 0 { // only report usage the engine actually gave
			t.InputTokens, t.OutputTokens = &r.InputTokens, &r.OutputTokens
		}
	}
	if len(errData) > 0 {
		var te TaskError
		if json.Unmarshal(errData, &te) == nil && te.Message != "" {
			t.Error = &te
		}
	}
	return t, nil
}

func (d *DBSubmitter) Events(ctx context.Context, taskID string, after int64) (<-chan Event, error) {
	out := make(chan Event)
	go func() {
		defer close(out)
		last := after
		for {
			rows, err := d.DB.Query(ctx, `SELECT id, type, data FROM task_events WHERE task_id=$1 AND id>$2 ORDER BY id`, taskID, last)
			if err != nil {
				return
			}
			done := false
			for rows.Next() {
				var id int64
				var typ string
				var raw []byte
				if rows.Scan(&id, &typ, &raw) != nil {
					continue
				}
				last = id
				var data any
				_ = json.Unmarshal(raw, &data)
				select {
				case out <- Event{Type: typ, Data: data}:
				case <-ctx.Done():
					rows.Close()
					return
				}
				if typ == "result" || typ == "error" || typ == "finished" {
					done = true
				}
			}
			rows.Close()
			if done {
				return
			}
			if t, err := d.load(ctx, taskID); err == nil && terminal(t.Status) {
				return // the worker writes events before the final status, so nothing is left to read
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(pollInterval):
			}
		}
	}()
	return out, nil
}
