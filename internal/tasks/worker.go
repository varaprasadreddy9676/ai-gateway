package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	containertypes "github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
)

type Args struct {
	TaskID string `json:"task_id"`
}

func (Args) Kind() string { return "execute_task" }

type riverWorker struct {
	river.WorkerDefaults[Args]
	service *Worker
}

func (w *riverWorker) Work(ctx context.Context, job *river.Job[Args]) error {
	return w.service.execute(ctx, job.Args.TaskID)
}

type Worker struct {
	db     *pgxpool.Pool
	runner *runner.Runner
	active sync.Map
}

func NewWorker(db *pgxpool.Pool, r *runner.Runner) *Worker { return &Worker{db: db, runner: r} }

func NewProducer(db *pgxpool.Pool) (*river.Client[pgx.Tx], error) {
	return river.NewClient(riverpgxv5.New(db), &river.Config{})
}

func (w *Worker) Client() (*river.Client[pgx.Tx], error) {
	workers := river.NewWorkers()
	river.AddWorker(workers, &riverWorker{service: w})
	return river.NewClient(riverpgxv5.New(w.db), &river.Config{Queues: map[string]river.QueueConfig{"tasks": {MaxWorkers: 4}}, Workers: workers})
}
func MigrateRiver(ctx context.Context, db *pgxpool.Pool) error {
	m, err := rivermigrate.New(riverpgxv5.New(db), nil)
	if err != nil {
		return err
	}
	_, err = m.Migrate(ctx, rivermigrate.DirectionUp, nil)
	return err
}

type taskInput struct {
	Instructions string        `json:"instructions"`
	Files        []runner.File `json:"files"`
}
type attemptInfo struct {
	AccountID string `json:"account_id"`
	Engine    string `json:"engine"`
	Model     string `json:"model"`
	Status    string `json:"status"`
}

func (w *Worker) execute(parent context.Context, id string) error {
	var attempt int
	var app, profile string
	var inputRaw, schemaRaw []byte
	var input taskInput
	var schema json.RawMessage
	var timeout int
	var previousAttempt int
	err := w.db.QueryRow(parent, `SELECT application_id,profile,input,COALESCE(output_schema,'null'::jsonb),attempt FROM tasks WHERE id=$1`, id).Scan(&app, &profile, &inputRaw, &schemaRaw, &previousAttempt)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(inputRaw, &input); err != nil {
		return err
	}
	if string(schemaRaw) != "null" {
		schema = schemaRaw
	}
	if err = w.db.QueryRow(parent, "SELECT timeout_s FROM profiles WHERE name=$1", profile).Scan(&timeout); err != nil {
		return err
	}
	candidate, skips, err := w.selectTaskCandidate(parent, id, app, profile) // sessions:
	if err == nil {
		defer w.releaseTaskSession(context.Background(), id)
	} // sessions:
	if err != nil {
		if errors.Is(err, errSessionAccountUnavailable) {
			data, _ := json.Marshal(map[string]string{"type": "session_account_unavailable", "message": "the account pinned to this session is unavailable"})
			_, _ = w.db.Exec(parent, `UPDATE tasks SET status='failed',error=$2,finished_at=now() WHERE id=$1 AND status='queued'`, id, data)
			return nil
		} // sessions:
		if errors.Is(err, router.ErrNoEligibleAccount) {
			raw, _ := json.Marshal(skips)
			data, _ := json.Marshal(map[string]string{"message": fmt.Sprintf("no eligible account: %s", raw)})
			tag, _ := w.db.Exec(parent, `UPDATE tasks SET status='failed',error=$3,finished_at=now() WHERE id=$1 AND attempt=$2 AND status IN ('queued','running')`, id, previousAttempt, data)
			if tag.RowsAffected() > 0 {
				chain, _ := json.Marshal([]attemptInfo{})
				_, _ = w.db.Exec(parent, `INSERT INTO requests(application_id,profile,kind,task_id,started_at,duration_ms,status,error,attempts) SELECT $1,$2,'task',$3,now(),0,'failed',$4,$5 WHERE EXISTS(SELECT 1 FROM tasks WHERE id=$3 AND attempt=$6 AND status='failed') ON CONFLICT (task_id) WHERE task_id IS NOT NULL DO UPDATE SET duration_ms=EXCLUDED.duration_ms,status=EXCLUDED.status,error=EXCLUDED.error,attempts=EXCLUDED.attempts`, app, profile, id, data, chain, previousAttempt)
			}
			return nil
		}
		return err
	}
	err = w.db.QueryRow(parent, `UPDATE tasks SET attempt=attempt+1,status='running',account_id=$2,engine=$3,heartbeat_at=now(),started_at=COALESCE(started_at,now()) WHERE id=$1 AND attempt=$4 AND status IN ('queued','running') RETURNING attempt`, id, candidate.AccountID, candidate.Engine, previousAttempt).Scan(&attempt)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	w.active.Store(id, cancel)
	defer w.active.Delete(id)
	started := time.Now()
	var candidates []attemptInfo
	tried := map[string]bool{}
	var final runner.Result
	var finalErr error
	var status = "failed"
	var accountID, engine, model string
	go w.maintain(ctx, id, attempt, cancel)
	for {
		tried[candidate.AccountID] = true
		accountID, engine, model = candidate.AccountID, candidate.Engine, candidate.Model
		tag, updateErr := w.db.Exec(ctx, `UPDATE tasks SET account_id=$3,engine=$4 WHERE id=$1 AND attempt=$2 AND status='running'`, id, attempt, accountID, engine)
		if updateErr != nil || tag.RowsAffected() == 0 {
			cancel()
			break
		}
		var volume, authMethod string
		var configRaw []byte
		if err = w.db.QueryRow(ctx, "SELECT state_volume,config,auth_method FROM accounts WHERE id=$1", accountID).Scan(&volume, &configRaw, &authMethod); err != nil {
			finalErr = err
			break
		}
		_ = w.event(ctx, id, attempt, "attempt_started", map[string]any{"account_id": accountID, "engine": engine, "model": model})
		var config map[string]any
		_ = json.Unmarshal(configRaw, &config)
		memory := int64From(config["memory_bytes"], 2<<30)
		cpus := int64From(config["nano_cpus"], 2_000_000_000)
		fakeAuthEnabled, configured := config["fakecli_auth_failure"].(bool)
		fakeAuthDisabled := configured && !fakeAuthEnabled
		network := "none"
		if authMethod == "subscription" {
			// Sign-in accounts talk to their vendor directly, so they need a network with internet access.
			network = envOr("GW_AGENT_NETWORK", "gw-agents")
		}
		res, runErr := w.runSessionTask(ctx, runner.Request{TaskID: id, Attempt: attempt, Engine: engine, Model: model, Instructions: input.Instructions, Files: input.Files, OutputSchema: schema, StateVolume: volume, ConfigDir: engineConfigDir(engine), Timeout: time.Duration(timeout) * time.Second, Memory: memory, NanoCPUs: cpus, Network: network, FakeCLIAuthFailureDisabled: fakeAuthDisabled}, func(e engines.Event) { _ = w.event(ctx, id, attempt, e.Type, e.Data) }) // sessions:
		if ctx.Err() != nil {
			break
		}
		if runErr == nil {
			final = res
			status = "succeeded"
			_ = router.RecordSuccess(ctx, w.db, accountID)
			candidates = append(candidates, attemptInfo{accountID, engine, model, "succeeded"})
			finalErr = nil
			break
		}
		finalErr = runErr
		state := "failed"
		if errors.Is(runErr, runner.ErrTimeout) {
			status = "timed_out"
			state = "timed_out"
		} else if isAccountFailure(runErr) {
			state = "account_failure"
			_ = router.RecordFailure(ctx, w.db, accountID, 0)
		}
		candidates = append(candidates, attemptInfo{accountID, engine, model, state})
		_ = w.event(ctx, id, attempt, "attempt_failed", map[string]any{"account_id": accountID, "error": runErr.Error()})
		if state != "account_failure" || len(tried) > 5 {
			break
		}
		candidate, skips, err = router.Select(ctx, w.db, app, profile, tried)
		if err != nil {
			if errors.Is(err, router.ErrNoEligibleAccount) {
				raw, _ := json.Marshal(skips)
				finalErr = fmt.Errorf("no eligible account: %s", raw)
			} else {
				finalErr = err
			}
			break
		}
	}
	writeCtx := ctx
	if ctx.Err() != nil {
		var current string
		_ = w.db.QueryRow(context.Background(), "SELECT status FROM tasks WHERE id=$1 AND attempt=$2", id, attempt).Scan(&current)
		if current == "cancelled" || current == "canceled" {
			status = "cancelled"
			finalErr = errors.New("task cancelled")
			if accountID != "" {
				candidates = append(candidates, attemptInfo{accountID, engine, model, "cancelled"})
			}
		} else if current == "running" && parent.Err() != nil {
			return parent.Err()
		} else {
			return nil
		}
		writeCtx = context.Background()
	}
	finished, err := w.finishTask(writeCtx, id, attempt, status, final, finalErr)
	if err != nil {
		return err
	}
	if !finished {
		var current string
		if e := w.db.QueryRow(writeCtx, "SELECT status FROM tasks WHERE id=$1 AND attempt=$2", id, attempt).Scan(&current); e != nil {
			return nil
		}
		if current != "cancelled" && current != "canceled" {
			return nil
		}
		status = "cancelled"
		finalErr = errors.New("task cancelled")
	}
	chain, _ := json.Marshal(candidates)
	elapsed := time.Since(started).Milliseconds()
	_, err = w.db.Exec(writeCtx, `INSERT INTO requests(application_id,profile,kind,engine,account_id,model,task_id,started_at,duration_ms,status,error,input_tokens,output_tokens,attempts) SELECT $1,$2,'task',$3,NULLIF($4,''),NULLIF($5,''),$6,$7,$8,$9,$10,NULLIF($11,0),NULLIF($12,0),$13 WHERE EXISTS(SELECT 1 FROM tasks WHERE id=$6 AND attempt=$14) ON CONFLICT (task_id) WHERE task_id IS NOT NULL DO UPDATE SET engine=EXCLUDED.engine,account_id=EXCLUDED.account_id,model=EXCLUDED.model,duration_ms=EXCLUDED.duration_ms,status=EXCLUDED.status,error=EXCLUDED.error,input_tokens=EXCLUDED.input_tokens,output_tokens=EXCLUDED.output_tokens,attempts=EXCLUDED.attempts`, app, profile, engine, accountID, model, id, started, elapsed, status, nullJSON(finalErr), final.InputTokens, final.OutputTokens, chain, attempt)
	return err
}

func (w *Worker) finishTask(ctx context.Context, id string, attempt int, status string, result runner.Result, runErr error) (bool, error) {
	tx, err := w.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var resultJSON, errorJSON any
	var eventType string
	var eventData []byte
	if status == "succeeded" {
		resultJSON, _ = json.Marshal(result)
		eventType = "result"
		eventData, _ = json.Marshal(result)
	} else {
		errorData, _ := json.Marshal(map[string]string{"message": errorString(runErr)})
		errorJSON = errorData
		eventType = status
		eventData = errorData
	}
	tag, err := tx.Exec(ctx, `UPDATE tasks SET status=$3,result=$4,error=$5,heartbeat_at=NULL,finished_at=now() WHERE id=$1 AND attempt=$2 AND status='running'`, id, attempt, status, resultJSON, errorJSON)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if _, err = tx.Exec(ctx, `INSERT INTO task_events(task_id,type,data) SELECT $1,$3,$4 WHERE EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND attempt=$2)`, id, attempt, eventType, eventData); err != nil {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (w *Worker) maintain(ctx context.Context, id string, attempt int, cancel context.CancelFunc) {
	heartbeat := time.NewTicker(10 * time.Second)
	poll := time.NewTicker(500 * time.Millisecond)
	defer heartbeat.Stop()
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			tag, e := w.db.Exec(ctx, "UPDATE tasks SET heartbeat_at=now() WHERE id=$1 AND attempt=$2 AND status='running'", id, attempt)
			if e != nil || tag.RowsAffected() == 0 {
				cancel()
				return
			}
		case <-poll.C:
			var state string
			e := w.db.QueryRow(ctx, "SELECT status FROM tasks WHERE id=$1 AND attempt=$2", id, attempt).Scan(&state)
			if e != nil || state != "running" {
				cancel()
				return
			}
		}
	}
}
func (w *Worker) event(ctx context.Context, id string, attempt int, typ string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = w.db.Exec(ctx, `INSERT INTO task_events(task_id,type,data) SELECT $1,$3,$4 WHERE EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND attempt=$2 AND status='running')`, id, attempt, typ, raw)
	return err
}
func (w *Worker) Cancel(id string) {
	if v, ok := w.active.Load(id); ok {
		v.(context.CancelFunc)()
	}
}
func errorString(e error) string {
	if e == nil {
		return "task failed"
	}
	return e.Error()
}
func nullJSON(e error) any {
	if e == nil {
		return nil
	}
	b, _ := json.Marshal(map[string]string{"message": e.Error()})
	return b
}
func isAccountFailure(e error) bool {
	s := strings.ToLower(e.Error())
	return strings.Contains(s, "auth") || strings.Contains(s, "expired") || strings.Contains(s, "unauthorized") || strings.Contains(s, "login")
}
func int64From(v any, d int64) int64 {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return int64(x)
		}
	case int64:
		if x > 0 {
			return x
		}
	}
	return d
}
func engineConfigDir(engine string) string {
	switch engine {
	case "codex":
		return "/home/agent/.codex"
	case "claude_code":
		return "/home/agent/.claude"
	default:
		return "/home/agent"
	}
}

func RemoveOrphans(ctx context.Context, db *pgxpool.Pool, r *runner.Runner) error {
	containers, err := r.Docker.ContainerList(ctx, containertypes.ListOptions{All: true, Filters: filters.NewArgs(filters.Arg("label", "gw.task"))})
	if err != nil {
		return err
	}
	for _, c := range containers {
		task, attemptText := c.Labels["gw.task"], c.Labels["gw.attempt"]
		attempt, _ := strconv.Atoi(attemptText)
		var running bool
		err = db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND attempt=$2 AND status='running')", task, attempt).Scan(&running)
		if err != nil {
			return err
		}
		if !running {
			if err = r.Docker.ContainerRemove(ctx, c.ID, containertypes.RemoveOptions{Force: true}); err != nil {
				return err
			}
		}
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
