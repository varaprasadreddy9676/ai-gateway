package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/docker/docker/errdefs"
	"github.com/varaprasadreddy9676/ai-gateway/internal/analysis"
	"github.com/varaprasadreddy9676/ai-gateway/internal/perf"
	"log/slog"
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
	filedata "github.com/varaprasadreddy9676/ai-gateway/internal/files"
	"github.com/varaprasadreddy9676/ai-gateway/internal/logins"
	"github.com/varaprasadreddy9676/ai-gateway/internal/profiles"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
	"github.com/varaprasadreddy9676/ai-gateway/internal/secrets"
	"github.com/varaprasadreddy9676/ai-gateway/internal/usage"
	"github.com/varaprasadreddy9676/ai-gateway/internal/webhooks"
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
	db             *pgxpool.Pool
	runner         *runner.Runner
	files          *filedata.Store
	filesOnce      sync.Once
	filesErr       error
	active         sync.Map
	client         *river.Client[pgx.Tx]
	onWebhookEvent webhooks.MetricsHook
}

// SetWebhookMetricsHook attaches an optional metrics recorder for webhook outcomes.
func (w *Worker) SetWebhookMetricsHook(fn webhooks.MetricsHook) {
	w.onWebhookEvent = fn
}

func NewWorker(db *pgxpool.Pool, r *runner.Runner) *Worker { return &Worker{db: db, runner: r} }

// taskWorkers is how many tasks this worker runs at once (GW_TASK_WORKERS, default 4).
func taskWorkers() int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("GW_TASK_WORKERS")))
	if err != nil || n < 1 {
		return 4
	}
	if n > 10000 {
		return 10000
	}
	return n
}

func (w *Worker) fileStore() (*filedata.Store, error) {
	w.filesOnce.Do(func() {
		cfg := filedata.ConfigFromEnv()
		w.files, w.filesErr = filedata.New(w.db, cfg)
	})
	return w.files, w.filesErr
}

func (w *Worker) CleanupFiles(ctx context.Context) error {
	fs, err := w.fileStore()
	if err != nil {
		return err
	}
	return fs.Cleanup(ctx, time.Now())
}

func NewProducer(db *pgxpool.Pool) (*river.Client[pgx.Tx], error) {
	return river.NewClient(riverpgxv5.New(db), &river.Config{})
}

func (w *Worker) Client() (*river.Client[pgx.Tx], error) {
	key, err := secrets.LoadKey()
	if err != nil {
		return nil, err
	}
	workers := river.NewWorkers()
	river.AddWorker(workers, &riverWorker{service: w})
	river.AddWorker(workers, &webhooks.Worker{DB: w.db, Key: key, OnEvent: w.onWebhookEvent})
	river.AddWorker(workers, &webhooks.EventWorker{DB: w.db, Key: key, OnEvent: w.onWebhookEvent})
	river.AddWorker(workers, &webhooks.DeliveryWorker{DB: w.db, Key: key, OnEvent: w.onWebhookEvent})
	c, err := river.NewClient(riverpgxv5.New(w.db), &river.Config{
		Queues: map[string]river.QueueConfig{
			"tasks":        {MaxWorkers: taskWorkers()},
			webhooks.Queue: {MaxWorkers: 2},
		},
		Workers: workers, JobTimeout: 24 * time.Hour, RescueStuckJobsAfter: 25 * time.Hour,
	})
	if err == nil {
		w.client = c
	}
	return c, err
}

const (
	HeartbeatInterval = 10 * time.Second
	StaleTaskAfter    = 3 * HeartbeatInterval
	RecoveryInterval  = 15 * time.Second
	maxTaskAttempts   = 3
)

// RecoverStuckTasks puts back in the queue any running task whose worker stopped sending heartbeats
// (worker crash, restart, or lost database connection), or fails it once its attempts are used up.
// The attempt number is left alone: the next claim increments it, which fences off the old worker,
// whose writes all require status='running' and the old attempt number.
func (w *Worker) RecoverStuckTasks(ctx context.Context) error {
	if w.client == nil {
		return errors.New("task worker client is not initialized")
	}
	tx, err := w.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id, attempt, priority FROM tasks
		WHERE status = 'running' AND heartbeat_at < now() - make_interval(secs => $1)
		ORDER BY heartbeat_at FOR UPDATE SKIP LOCKED`, StaleTaskAfter.Seconds())
	if err != nil {
		return err
	}
	type stale struct {
		id       string
		attempt  int
		priority int
	}
	var found []stale
	for rows.Next() {
		var t stale
		if err = rows.Scan(&t.id, &t.attempt, &t.priority); err != nil {
			rows.Close()
			return err
		}
		found = append(found, t)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, t := range found {
		if t.attempt < maxTaskAttempts {
			if _, err = tx.Exec(ctx, `UPDATE tasks SET status = 'queued', heartbeat_at = NULL
				WHERE id = $1 AND status = 'running' AND attempt = $2`, t.id, t.attempt); err != nil {
				return err
			}
			if _, err = w.client.InsertTx(ctx, tx, Args{TaskID: t.id}, &river.InsertOpts{Queue: "tasks", Priority: t.priority}); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO task_events(task_id, type, data) VALUES ($1, 'requeued', '{"reason":"worker_lost"}')`, t.id); err != nil {
				return err
			}
			continue
		}
		data, _ := json.Marshal(map[string]any{"type": "worker_lost", "error_code": "worker_lost", "stage": "engine_execution", "message": "The worker stopped while running this task, and no attempts are left.", "retryable": true, "request_id": t.id, "recovery": "Submit the task again with a new idempotency key."})
		if _, err = tx.Exec(ctx, `UPDATE tasks SET status = 'failed', error = $3, heartbeat_at = NULL, finished_at = now()
			WHERE id = $1 AND status = 'running' AND attempt = $2`, t.id, t.attempt, data); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO task_events(task_id, type, data) VALUES ($1, 'failed', $2)`, t.id, data); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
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
	WorkspaceMode  string        `json:"workspace_mode"`
	SourceRevision string        `json:"source_revision"`
	Instructions   string        `json:"instructions"`
	Files          []runner.File `json:"files"`
	FileIDs        []string      `json:"file_ids"`
	Snapshot       *struct {
		ID     string `json:"id"`
		Digest string `json:"digest"`
		Tenant string `json:"tenant"`
	} `json:"snapshot"`
	WorkspaceWrite bool `json:"workspace_write"`
	Analysis       *struct {
		Image string `json:"image"`
		Seed  *int64 `json:"seed"`
	} `json:"analysis"`
	WorkspaceMounts []struct {
		ID       string `json:"id"`
		Alias    string `json:"alias"`
		Revision int64  `json:"revision"`
		Digest   string `json:"manifest_digest"`
	} `json:"workspace_mounts"`
}
type attemptInfo struct {
	AccountID string `json:"account_id"`
	Engine    string `json:"engine"`
	Model     string `json:"model"`
	Status    string `json:"status"`
}

func (w *Worker) execute(parent context.Context, id string) error {
	var attempt int
	var app, profile, workspace string
	var workspaceWritable, workspaceCopy bool
	var inputRaw, schemaRaw []byte
	var fileIDs []string
	var input taskInput
	var schema json.RawMessage
	var timeout int
	var previousAttempt int
	err := w.db.QueryRow(parent, `SELECT application_id,profile,input,COALESCE(output_schema,'null'::jsonb),attempt,file_ids,COALESCE(workspace,''),COALESCE(workspace_writable,false),COALESCE(workspace_copy,false) FROM tasks WHERE id=$1`, id).Scan(&app, &profile, &inputRaw, &schemaRaw, &previousAttempt, &fileIDs, &workspace, &workspaceWritable, &workspaceCopy)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(inputRaw, &input); err != nil {
		return err
	}
	if input.Snapshot != nil {
		// Authorize again at dispatch: revocation, expiry or changed content must take effect before any work starts.
		var ok bool
		if qErr := w.db.QueryRow(parent, `SELECT true FROM file_snapshots WHERE id=$1 AND application_id=$2 AND revoked_at IS NULL AND expires_at > now() AND digest=$3`, input.Snapshot.ID, app, input.Snapshot.Digest).Scan(&ok); qErr != nil || !ok {
			if qErr != nil && !errors.Is(qErr, pgx.ErrNoRows) {
				return qErr
			}
			return w.failQueued(parent, id, "snapshot_unavailable", "input_preparation", "the snapshot was revoked, expired or changed before the task started", "Create a new snapshot and submit a new task.")
		}
	}
	if previousAttempt == 0 {
		var waited time.Duration
		if w.db.QueryRow(parent, `SELECT now()-created_at FROM tasks WHERE id=$1`, id).Scan(&waited) == nil {
			perf.ObserveQueueWait(waited)
		}
	}
	var analysisInfo *runner.AnalysisInfo
	if input.Analysis != nil {
		rt := analysis.Discover(os.Getenv)
		if !rt.Available || rt.Image != input.Analysis.Image {
			return w.failQueued(parent, id, "analysis_runtime_unavailable", "input_preparation", "the pinned analysis runtime is no longer configured as it was at submission", "Check GET /v1/analysis/runtime and submit a new task.")
		}
		var ins []any
		for _, m := range input.WorkspaceMounts {
			ins = append(ins, map[string]any{"alias": m.Alias, "workspace": m.ID, "revision": m.Revision, "manifest_digest": m.Digest})
		}
		analysisInfo = &runner.AnalysisInfo{Image: rt.Image, Seed: input.Analysis.Seed, Inputs: ins}
	}
	var taskMounts []runner.Mount
	if len(input.WorkspaceMounts) > 0 {
		var cleanupMounts func()
		taskMounts, cleanupMounts, err = w.prepareMounts(parent, app, id, previousAttempt+1, input.WorkspaceMounts)
		if errors.Is(err, ErrMountChanged) {
			return w.failQueued(parent, id, "workspace_unavailable", "input_preparation", "a pinned workspace was deleted, expired or changed before the task started", "Submit a new task against the current workspace revisions.")
		}
		if err != nil {
			return err
		}
		defer cleanupMounts()
	}
	if len(fileIDs) > 0 {
		var fs *filedata.Store
		fs, err = w.fileStore()
		if err != nil {
			return err
		}
		paths, resolveErr := fs.Resolve(parent, app, fileIDs)
		if errors.Is(resolveErr, filedata.ErrNotFound) || errors.Is(resolveErr, filedata.ErrContentUnavailable) || errors.Is(resolveErr, filedata.ErrTaskInputTooLarge) {
			// Retrying cannot bring the input back, so end the task instead of leaving it queued.
			return w.failQueued(parent, id, "input_unavailable", "input_preparation", "an input file was deleted, expired or is unreadable", "Upload the files again and submit a new task.")
		}
		if resolveErr != nil {
			return resolveErr
		}
		for i, fileID := range fileIDs {
			m, _, getErr := fs.Get(parent, app, fileID)
			if getErr != nil {
				return getErr
			}
			name := filedata.SafeName(m.Name)
			if name == "" {
				name = "file"
			}
			input.Files = append(input.Files, runner.File{Name: name, Path: paths[i]})
		}
	}
	if string(schemaRaw) != "null" {
		schema = schemaRaw
	}
	if err = w.db.QueryRow(parent, "SELECT timeout_s FROM profiles WHERE name=$1", profile).Scan(&timeout); errors.Is(err, pgx.ErrNoRows) {
		return w.failQueued(parent, id, "profile_unavailable", "routing", "the task's profile no longer exists", "Submit a new task with an existing profile.")
	} else if err != nil {
		return err
	}
	reqCaps := deriveWorkerTaskRequirements(input, schema)
	candidate, skips, err := w.selectTaskCandidate(parent, id, app, profile, reqCaps...)
	if err == nil {
		defer w.releaseTaskSession(context.Background(), id)
	}
	if err != nil {
		if errors.Is(err, errSessionAccountUnavailable) {
			data, _ := json.Marshal(map[string]any{"type": "session_account_unavailable", "error_code": "session_account_unavailable", "stage": "routing", "message": "the account pinned to this session is unavailable", "retryable": true, "request_id": id, "recovery": "Retry later, or start a new session and pass the context again."})
			tag, _ := w.db.Exec(parent, `UPDATE tasks SET status='failed',error=$2,finished_at=now() WHERE id=$1 AND status='queued'`, id, data)
			if tag.RowsAffected() > 0 {
				_, _ = w.db.Exec(parent, `INSERT INTO task_events(task_id,type,data) VALUES($1,'failed',$2)`, id, data)
				w.notifyWebhook(parent, id)
			}
			return nil
		}
		if errors.Is(err, router.ErrPolicyDenied) {
			data, _ := json.Marshal(map[string]any{"type": "routing_policy_denied", "error_code": "routing_policy_denied", "stage": "routing", "message": "the routing policy does not allow any target for this task", "retryable": false, "request_id": id, "recovery": "Use a profile whose routing mode allows this application, or ask the operator to change the policy."})
			tag, _ := w.db.Exec(parent, `UPDATE tasks SET status='failed',error=$3,finished_at=now() WHERE id=$1 AND attempt=$2 AND status IN ('queued','running')`, id, previousAttempt, data)
			if tag.RowsAffected() > 0 {
				_, _ = w.db.Exec(parent, `INSERT INTO task_events(task_id,type,data) VALUES($1,'failed',$2)`, id, data)
				w.notifyWebhook(parent, id)
			}
			return nil
		}
		if errors.Is(err, router.ErrNoEligibleAccount) {
			// Accounts that are only busy or cooling down will free up: wait for them, within the task's timeout.
			if onlyTemporarySkips(skips) && w.queuedFor(parent, id) < time.Duration(timeout)*time.Second {
				return river.JobSnooze(2 * time.Second)
			}
			raw, _ := json.Marshal(skips)
			detail := map[string]any{"type": "no_eligible_account", "error_code": "no_eligible_account", "stage": "routing", "message": fmt.Sprintf("no eligible account: %s", raw), "retryable": onlyTemporarySkips(skips), "request_id": id, "recovery": "Retry after the reported time, or ask the gateway operator to check the profile's accounts."}
			if wait := w.cooldownRemaining(parent, skips); wait > 0 {
				detail["retry_after_seconds"], detail["retry_after_source"] = wait, "gateway_cooldown"
			}
			data, _ := json.Marshal(detail)
			tag, _ := w.db.Exec(parent, `UPDATE tasks SET status='failed',error=$3,finished_at=now() WHERE id=$1 AND attempt=$2 AND status IN ('queued','running')`, id, previousAttempt, data)
			if tag.RowsAffected() > 0 {
				_, _ = w.db.Exec(parent, `INSERT INTO task_events(task_id,type,data) VALUES($1,'failed',$2)`, id, data)
				w.notifyWebhook(parent, id)
				chain, _ := json.Marshal([]attemptInfo{})
				_, _ = w.db.Exec(parent, `INSERT INTO requests(application_id,profile,kind,task_id,started_at,duration_ms,status,error,attempts) SELECT $1,$2,'task',$3,now(),0,'failed',$4,$5 WHERE EXISTS(SELECT 1 FROM tasks WHERE id=$3 AND attempt=$6 AND status='failed') ON CONFLICT (task_id) WHERE task_id IS NOT NULL DO UPDATE SET duration_ms=EXCLUDED.duration_ms,status=EXCLUDED.status,error=EXCLUDED.error,attempts=EXCLUDED.attempts`, app, profile, id, data, chain, previousAttempt)
			}
			return nil
		}
		return err
	}
	// Recheck and reserve account capacity while holding the account row lock.
	// The router's count remains useful for ordering, but cannot enforce the cap.
	for tries := 0; ; tries++ {
		attempt, err = w.claimTask(parent, id, previousAttempt, candidate)
		if err == nil {
			break
		}
		if errors.Is(err, errTaskNotClaimable) {
			return nil // another worker took it, or it was cancelled
		}
		if !errors.Is(err, errAccountAtCapacity) {
			return err
		}
		if sessionID(parent, w.db, id) != "" || tries >= 20 {
			return river.JobSnooze(time.Second)
		}
		triedCandidate := map[string]bool{candidate.AccountID: true}
		candidate, skips, err = router.SelectCompatible(parent, w.db, app, profile, triedCandidate, reqCaps)
		if err != nil {
			if errors.Is(err, router.ErrNoEligibleAccount) {
				return river.JobSnooze(time.Second)
			}
			return err
		}
		_ = skips
	}
	inSession := sessionID(parent, w.db, id) != ""
	var retryAfter int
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
	var accountID, engine, model, authMethod string
	retried := false
	go w.maintain(ctx, id, attempt, cancel)
	for {
		tried[candidate.AccountID] = true
		accountID, engine, model = candidate.AccountID, candidate.Engine, candidate.Model
		tag, updateErr := w.db.Exec(ctx, `UPDATE tasks SET account_id=$3,engine=$4 WHERE id=$1 AND attempt=$2 AND status='running'`, id, attempt, accountID, engine)
		if updateErr != nil || tag.RowsAffected() == 0 {
			cancel()
			break
		}
		var volume string
		var configRaw, secretEnc []byte
		if err = w.db.QueryRow(ctx, "SELECT state_volume,config,auth_method,secret_enc FROM accounts WHERE id=$1", accountID).Scan(&volume, &configRaw, &authMethod, &secretEnc); err != nil {
			finalErr = err
			break
		}
		_ = w.event(ctx, id, attempt, "attempt_started", map[string]any{"account_id": accountID, "engine": engine, "model": model, "effort": candidate.Effort, "speed": candidate.Speed})
		var config map[string]any
		_ = json.Unmarshal(configRaw, &config)
		memory := int64From(config["memory_bytes"], taskMemoryLimit())
		if configuredMemory := envInt64("GW_TASK_MEMORY", 0); configuredMemory > 0 {
			memory = configuredMemory
		}
		cpus := int64From(config["nano_cpus"], 2_000_000_000)
		fakeAuthEnabled, configured := config["fakecli_auth_failure"].(bool)
		fakeAuthDisabled := configured && !fakeAuthEnabled
		var custom engines.CustomConfig
		if engine == "custom" {
			custom, err = engines.ParseCustomConfig(config)
			if err != nil {
				finalErr = &engines.Failure{Engine: "custom", Kind: engines.FailureInvalidRequest, Message: "custom account configuration is invalid"}
				break
			}
		}
		apiKeyEnv := engines.CLIAPIKeyEnv(engine, config)
		if engine == "custom" {
			apiKeyEnv = custom.APIKeyEnv
		}
		var apiKey string
		if authMethod == "api_key" && apiKeyEnv != "" {
			if len(secretEnc) == 0 {
				finalErr = &engines.Failure{Engine: "custom", Kind: engines.FailureAuth, Message: "API key is not configured"}
				break
			}
			key, keyErr := secrets.LoadKey()
			if keyErr != nil {
				finalErr = &engines.Failure{Engine: "custom", Kind: engines.FailureAuth, Message: "API key could not be decrypted"}
				break
			}
			plain, decryptErr := secrets.Decrypt(key, accountID, secretEnc)
			if decryptErr != nil {
				finalErr = &engines.Failure{Engine: "custom", Kind: engines.FailureAuth, Message: "API key could not be decrypted"}
				break
			}
			apiKey = string(plain)
		}
		network := "none"
		if authMethod == "subscription" || authMethod == "api_key" {
			// CLI agents talk to their vendor directly, so they need a network with internet access.
			network = envOr("GW_AGENT_NETWORK", "gw-agents")
		}
		if engine == "custom" && custom.NetworkMode() == "agent" {
			network = envOr("GW_AGENT_NETWORK", "gw-agents")
		}
		policy, _ := profiles.ParsePolicy(w.profilePolicy(ctx, profile))
		interactive := engine == "custom" && custom.Interactive
		var inputCh chan string
		if interactive {
			inputCh = make(chan string, 16)
			go w.pumpTaskInputs(ctx, id, attempt, inputCh)
		}
		req := runner.Request{TaskID: id, Attempt: attempt, Engine: engine, Model: model, Policy: policy, Custom: custom, APIKey: apiKey, APIKeyEnv: apiKeyEnv, Interactive: interactive, Input: inputCh, Effort: candidate.Effort, Speed: candidate.Speed, Instructions: input.Instructions, Workspace: workspace, WorkspaceMode: input.WorkspaceMode, SourceRevision: input.SourceRevision, Mounts: taskMounts, Analysis: analysisInfo, Image: analysisImage(analysisInfo), WorkspaceWritable: workspaceWritable, WorkspaceCopy: workspaceCopy, Files: input.Files, OutputSchema: schema, StateVolume: volume, ConfigDir: engineConfigDir(engine), Timeout: time.Duration(timeout) * time.Second, Memory: memory, NanoCPUs: cpus, Network: network, FakeCLIAuthFailureDisabled: fakeAuthDisabled, SaveArtifacts: func(dir string, count int, bytes int64) error {
			fs, storeErr := w.fileStore()
			if storeErr != nil {
				return storeErr
			}
			_, saveErr := fs.SaveArtifactsLimited(ctx, app, id, dir, count, bytes)
			return saveErr
		}}
		emit := func(e engines.Event) { _ = w.event(ctx, id, attempt, e.Type, e.Data) }
		if runner.Isolated(req.WorkspaceMode) {
			req.Timeout = time.Until(started.Add(time.Duration(timeout) * time.Second))
			if req.Timeout <= 0 {
				finalErr = runner.ErrTimeout
				status = "timed_out"
				break
			}
		}
		res, runErr := w.runSessionTask(ctx, req, emit)
		if runErr != nil && !retried && ctx.Err() == nil {
			reason := retryReason(runErr)
			// Outside isolated modes only a schema repair is retried, and never after in-place writes.
			if !runner.Isolated(req.WorkspaceMode) && (reason != "schema_correction" || (workspaceWritable && !workspaceCopy)) {
				reason = ""
			}
			if reason != "" && time.Since(started)+2*time.Second < time.Duration(timeout)*time.Second {
				retried = true
				emit(engines.Event{Type: "execution_retry", Data: map[string]any{"reason": reason, "mode": req.WorkspaceMode}})
				if reason == "schema_correction" {
					req.Instructions += "\nYour previous answer failed validation. Return only JSON matching every field of the supplied schema."
				}
				select {
				case <-ctx.Done():
				case <-time.After(time.Second):
				}
				req.Timeout = time.Until(started.Add(time.Duration(timeout) * time.Second))
				if ctx.Err() == nil && req.Timeout > 0 {
					res, runErr = w.runSessionTask(ctx, req, emit)
				}
			}
		}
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
		final = res
		state := "failed"
		kind := engines.KindOf(runErr)
		if errors.Is(runErr, runner.ErrTimeout) {
			status = "timed_out"
			state = "timed_out"
			kind = engines.FailureTimeout
		} else if kind == engines.FailureAuth || kind == engines.FailureRateLimited {
			// Only account faults cool the account down and try the next candidate; a bad
			// model name or an invalid request would fail identically everywhere.
			state = "account_failure"
			_ = router.RecordFailure(ctx, w.db, accountID, 0)
			reason := "Authentication failed; cooling down"
			if kind == engines.FailureRateLimited {
				reason = "Rate limit reached; cooling down"
			}
			_, _ = w.db.Exec(ctx, `UPDATE accounts SET health_detail = $2 WHERE id = $1`, accountID, reason)
			if kind == engines.FailureRateLimited {
				retryAfter = w.cooldownRemaining(ctx, []router.Skip{{AccountID: accountID}})
			}
		}
		candidates = append(candidates, attemptInfo{accountID, engine, model, state})
		_ = w.event(ctx, id, attempt, "attempt_failed", map[string]any{"account_id": accountID, "error": runErr.Error(), "kind": string(kind)})
		if runner.Isolated(input.WorkspaceMode) && state == "failed" && modelUnavailable(runErr) {
			state = "model_unavailable"
		}
		// A session is pinned to one account's credentials and provider state, so it never
		// falls back to another account mid-turn.
		if inSession || (state != "account_failure" && state != "model_unavailable") || len(tried) > 5 {
			break
		}
		candidate, _, err = router.SelectCompatible(ctx, w.db, app, profile, tried, reqCaps)
		if err != nil {
			if errors.Is(err, router.ErrNoEligibleAccount) {
				// Preserve the provider cause and its classification after exhausting approved routes.
				finalErr = fmt.Errorf("%w (no eligible fallback)", runErr)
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
	chain, _ := json.Marshal(candidates)
	elapsed := time.Since(started).Milliseconds()
	cost := usage.ComputeCost(writeCtx, w.db, engine, model, started, usage.TokenCounts{
		InputTokens:       final.InputTokens,
		OutputTokens:      final.OutputTokens,
		CachedInputTokens: final.CachedInputTokens,
		ReasoningTokens:   final.ReasoningTokens,
	}, nil, authMethod, true)
	reqArgs := taskRequestRecord{
		AppID:     app,
		Profile:   profile,
		Engine:    engine,
		AccountID: accountID,
		Model:     model,
		Started:   started,
		ElapsedMS: elapsed,
		Status:    status,
		FinalErr:  finalErr,
		Chain:     chain,
		Result:    final,
		Cost:      cost,

		RetryAfter: retryAfter,
	}
	finished, err := w.finishTask(writeCtx, id, attempt, reqArgs)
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
		_, err = w.db.Exec(writeCtx, `INSERT INTO requests(application_id,profile,kind,engine,account_id,model,task_id,started_at,duration_ms,status,error,input_tokens,output_tokens,cached_input_tokens,reasoning_tokens,cost_micros,cost_usd,cost_basis,usage_source,reported_at,attempts) SELECT $1,$2,'task',$3,NULLIF($4,''),NULLIF($5,''),$6,$7,$8,$9,$10,NULLIF($11::bigint,0),NULLIF($12::bigint,0),NULLIF($13::bigint,0),NULLIF($14::bigint,0),$15,$16,$17,$18,$19,$20 WHERE EXISTS(SELECT 1 FROM tasks WHERE id=$6 AND attempt=$21) ON CONFLICT (task_id) WHERE task_id IS NOT NULL DO UPDATE SET engine=EXCLUDED.engine,account_id=EXCLUDED.account_id,model=EXCLUDED.model,duration_ms=EXCLUDED.duration_ms,status=EXCLUDED.status,error=EXCLUDED.error,input_tokens=EXCLUDED.input_tokens,output_tokens=EXCLUDED.output_tokens,cached_input_tokens=EXCLUDED.cached_input_tokens,reasoning_tokens=EXCLUDED.reasoning_tokens,cost_micros=EXCLUDED.cost_micros,cost_usd=EXCLUDED.cost_usd,cost_basis=EXCLUDED.cost_basis,usage_source=EXCLUDED.usage_source,reported_at=EXCLUDED.reported_at,attempts=EXCLUDED.attempts`,
			app, profile, engine, accountID, model, id, started, elapsed, status, nullJSON(finalErr),
			final.InputTokens, final.OutputTokens, final.CachedInputTokens, final.ReasoningTokens,
			cost.CostMicros, cost.CostUSD, cost.CostBasis, cost.UsageSource, cost.ReportedAt, chain, attempt)
		return err
	}
	return nil
}

type taskRequestRecord struct {
	AppID     string
	Profile   string
	Engine    string
	AccountID string
	Model     string
	Started   time.Time
	ElapsedMS int64
	Status    string
	FinalErr  error
	Chain     []byte
	Result    runner.Result
	Cost      usage.CostResult
	// RetryAfter is the gateway cooldown left on a rate-limited account, in seconds.
	RetryAfter int
}

func (w *Worker) finishTask(ctx context.Context, id string, attempt int, rec taskRequestRecord) (bool, error) {
	tx, err := w.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var resultJSON, errorJSON any
	var eventType string
	var eventData []byte
	if rec.Status == "succeeded" {
		resultJSON, _ = json.Marshal(rec.Result)
		eventType = "result"
		eventData, _ = json.Marshal(rec.Result)
	} else {
		errorData := describeTaskError(rec.FinalErr, id, rec.Engine, rec.RetryAfter)
		errorJSON = errorData
		eventType = rec.Status
		eventData = errorData
	}
	tag, err := tx.Exec(ctx, `UPDATE tasks SET status=$3,result=$4,error=$5,heartbeat_at=NULL,finished_at=now() WHERE id=$1 AND attempt=$2 AND status='running'`, id, attempt, rec.Status, resultJSON, errorJSON)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	usagePayload, _ := json.Marshal(map[string]any{
		"input_tokens":        rec.Result.InputTokens,
		"output_tokens":       rec.Result.OutputTokens,
		"cached_input_tokens": rec.Result.CachedInputTokens,
		"reasoning_tokens":    rec.Result.ReasoningTokens,
		"cost_micros":         rec.Cost.CostMicros,
		"cost_basis":          rec.Cost.CostBasis,
		"usage_source":        rec.Cost.UsageSource,
		"duration_ms":         rec.ElapsedMS,
	})
	if _, err = tx.Exec(ctx, `INSERT INTO task_events(task_id,type,data) SELECT $1,'usage',$3 WHERE EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND attempt=$2)`, id, attempt, usagePayload); err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO task_events(task_id,type,data) SELECT $1,$3,$4 WHERE EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND attempt=$2)`, id, attempt, eventType, eventData); err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,engine,account_id,model,task_id,started_at,duration_ms,status,error,input_tokens,output_tokens,cached_input_tokens,reasoning_tokens,cost_micros,cost_usd,cost_basis,usage_source,reported_at,attempts) SELECT $1,$2,'task',$3,NULLIF($4,''),NULLIF($5,''),$6,$7,$8,$9,$10,NULLIF($11::bigint,0),NULLIF($12::bigint,0),NULLIF($13::bigint,0),NULLIF($14::bigint,0),$15,$16,$17,$18,$19,$20 WHERE EXISTS(SELECT 1 FROM tasks WHERE id=$6 AND attempt=$21) ON CONFLICT (task_id) WHERE task_id IS NOT NULL DO UPDATE SET engine=EXCLUDED.engine,account_id=EXCLUDED.account_id,model=EXCLUDED.model,duration_ms=EXCLUDED.duration_ms,status=EXCLUDED.status,error=EXCLUDED.error,input_tokens=EXCLUDED.input_tokens,output_tokens=EXCLUDED.output_tokens,cached_input_tokens=EXCLUDED.cached_input_tokens,reasoning_tokens=EXCLUDED.reasoning_tokens,cost_micros=EXCLUDED.cost_micros,cost_usd=EXCLUDED.cost_usd,cost_basis=EXCLUDED.cost_basis,usage_source=EXCLUDED.usage_source,reported_at=EXCLUDED.reported_at,attempts=EXCLUDED.attempts`,
		rec.AppID, rec.Profile, rec.Engine, rec.AccountID, rec.Model, id, rec.Started, rec.ElapsedMS, rec.Status, nullJSON(rec.FinalErr),
		rec.Result.InputTokens, rec.Result.OutputTokens, rec.Result.CachedInputTokens, rec.Result.ReasoningTokens,
		rec.Cost.CostMicros, rec.Cost.CostUSD, rec.Cost.CostBasis, rec.Cost.UsageSource, rec.Cost.ReportedAt, rec.Chain, attempt); err != nil {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	w.notifyWebhook(ctx, id)
	return true, nil
}

func (w *Worker) maintain(ctx context.Context, id string, attempt int, cancel context.CancelFunc) {
	heartbeat := time.NewTicker(HeartbeatInterval)
	poll := time.NewTicker(500 * time.Millisecond)
	defer heartbeat.Stop()
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			tag, e := w.db.Exec(ctx, "UPDATE tasks SET heartbeat_at=now() WHERE id=$1 AND attempt=$2 AND status='running'", id, attempt)
			if e != nil {
				continue
			}
			if tag.RowsAffected() == 0 {
				cancel()
				return
			}
		case <-poll.C:
			var state string
			e := w.db.QueryRow(ctx, "SELECT status FROM tasks WHERE id=$1 AND attempt=$2", id, attempt).Scan(&state)
			if e != nil {
				continue
			}
			if state != "running" {
				cancel()
				return
			}
		}
	}
}

var redactedEventTypes = map[string]bool{"execution_diagnostic": true, "attempt_failed": true, "failed": true, "error": true, "timed_out": true, "tool_call": true, "tool_result": true, "reasoning": true}

func (w *Worker) event(ctx context.Context, id string, attempt int, typ string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	// Error events and agent tool traffic can carry credentials in commands or output. Answers,
	// streamed text and routing details (account IDs) are stored as they are: redacting them would
	// corrupt the result.
	if redactedEventTypes[typ] {
		raw = []byte(logins.Redact(string(raw)))
	}
	_, err = w.db.Exec(ctx, `INSERT INTO task_events(task_id,type,data) SELECT $1,$3,$4 WHERE EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND attempt=$2 AND status='running')`, id, attempt, typ, raw)
	return err
}

// pumpTaskInputs forwards queued user input to a running interactive task and marks each row
// delivered only after it is written to the process stdin channel.
func (w *Worker) pumpTaskInputs(ctx context.Context, id string, attempt int, out chan<- string) {
	defer close(out)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rows, err := w.db.Query(ctx, `SELECT i.id, i.text FROM task_inputs i JOIN tasks t ON t.id=i.task_id
				WHERE i.task_id=$1 AND i.delivered_at IS NULL AND t.attempt=$2 AND t.status='running'
				ORDER BY i.id LIMIT 10`, id, attempt)
			if err != nil {
				continue
			}
			type pending struct {
				id   int64
				text string
			}
			var items []pending
			for rows.Next() {
				var item pending
				if rows.Scan(&item.id, &item.text) == nil {
					items = append(items, item)
				}
			}
			rows.Close()
			for _, item := range items {
				select {
				case out <- item.text:
					_, _ = w.db.Exec(ctx, `UPDATE task_inputs SET delivered_at=now() WHERE id=$1`, item.id)
				case <-ctx.Done():
					return
				}
			}
		}
	}
}

// profilePolicy returns the profile's stored agent policy, or an empty object.
func (w *Worker) profilePolicy(ctx context.Context, profile string) []byte {
	var raw []byte
	if err := w.db.QueryRow(ctx, `SELECT COALESCE(policy,'{}') FROM profiles WHERE name=$1`, profile).Scan(&raw); err != nil {
		return nil
	}
	return raw
}

// notifyWebhook queues the task's terminal event for the application's callback, when one is
// configured. Delivery is at-least-once: the webhook job retries transport errors, 429s and 5xx.
func (w *Worker) notifyWebhook(ctx context.Context, taskID string) {
	if w.client == nil {
		return
	}
	var target string
	if err := w.db.QueryRow(ctx, `SELECT COALESCE(a.webhook_url,'') FROM tasks t JOIN applications a ON a.id=t.application_id WHERE t.id=$1`, taskID).Scan(&target); err != nil || target == "" {
		return
	}
	if _, err := w.client.Insert(ctx, webhooks.Args{TaskID: taskID}, &river.InsertOpts{Queue: webhooks.Queue, MaxAttempts: webhooks.RetryMax()}); err != nil {
		slog.Warn("webhook enqueue", "task", taskID, "error", err)
	}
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
	return logins.Redact(e.Error())
}
func nullJSON(e error) any {
	if e == nil {
		return nil
	}
	return taskErrorJSON(e)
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

func envInt64(key string, fallback int64) int64 {
	if value := os.Getenv(key); value != "" {
		if n, err := strconv.ParseInt(value, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}
func envInt(key string, fallback int) int { return int(envInt64(key, int64(fallback))) }
func engineConfigDir(engine string) string {
	switch engine {
	case "codex":
		return "/home/agent/.codex"
	case "claude_code":
		return "/home/agent/.claude"
	case "custom":
		return "/state"
	default:
		return "/home/agent"
	}
}

// InstanceID returns this gateway database's instance ID (see migration 011).
func InstanceID(ctx context.Context, db *pgxpool.Pool) (string, error) {
	var id string
	err := db.QueryRow(ctx, `SELECT id FROM gateway_instance`).Scan(&id)
	return id, err
}

// RemoveOrphans removes this gateway's task containers whose attempt is no longer running.
// Containers from other gateways on the same Docker host are left alone.
func RemoveOrphans(ctx context.Context, db *pgxpool.Pool, r *runner.Runner) error {
	if r.Instance == "" {
		return errors.New("runner instance ID is not set")
	}
	// warm containers left by a worker that died are not task containers; remove the ones no pool can own
	if err := r.SweepWarm(ctx); err != nil {
		slog.Warn("warm sweep", "error", err)
	}
	containers, err := r.Docker.ContainerList(ctx, containertypes.ListOptions{All: true, Filters: filters.NewArgs(filters.Arg("label", "gw.task"), filters.Arg("label", "gw.instance="+r.Instance))})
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
				if !isContainerGone(err) {
					return err
				}
			}
		}
	}
	return nil
}

var (
	errAccountAtCapacity = errors.New("account at concurrency capacity")
	errTaskNotClaimable  = errors.New("task is not queued any more")
)

// claimTask atomically takes a queued task for an account. The account row is locked while running
// tasks are counted, so two workers can never both take the last free slot (reliability test R3).
func (w *Worker) claimTask(ctx context.Context, id string, previous int, c router.Candidate) (int, error) {
	tx, err := w.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var max int
	if err = tx.QueryRow(ctx, `SELECT max_concurrency FROM accounts WHERE id = $1 FOR UPDATE`, c.AccountID).Scan(&max); err != nil {
		return 0, err
	}
	var busy int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM tasks WHERE account_id = $1 AND status = 'running'`, c.AccountID).Scan(&busy); err != nil {
		return 0, err
	}
	if busy >= max {
		return 0, errAccountAtCapacity
	}
	var attempt int
	err = tx.QueryRow(ctx, `UPDATE tasks SET attempt = attempt + 1, status = 'running', account_id = $2, engine = $3,
			heartbeat_at = now(), started_at = COALESCE(started_at, now())
		WHERE id = $1 AND attempt = $4 AND status = 'queued' RETURNING attempt`,
		id, c.AccountID, c.Engine, previous).Scan(&attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errTaskNotClaimable
	}
	if err != nil {
		return 0, err
	}
	return attempt, tx.Commit(ctx)
}

func sessionID(ctx context.Context, db *pgxpool.Pool, id string) string {
	var sid string
	_ = db.QueryRow(ctx, `SELECT COALESCE(session_id,'') FROM tasks WHERE id=$1`, id).Scan(&sid)
	return sid
}

func isContainerGone(err error) bool {
	return errdefs.IsNotFound(err) || strings.Contains(strings.ToLower(err.Error()), "no such container")
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// onlyTemporarySkips reports whether every allowed account was skipped for a reason that clears on its own.
func onlyTemporarySkips(skips []router.Skip) bool {
	if len(skips) == 0 {
		return false
	}
	for _, sk := range skips {
		if sk.Reason != "at_capacity" && sk.Reason != "cooldown" {
			return false
		}
	}
	return true
}

// queuedFor is how long the task has existed; a task waits for capacity no longer than its timeout.
func (w *Worker) queuedFor(ctx context.Context, id string) time.Duration {
	var created time.Time
	if err := w.db.QueryRow(ctx, `SELECT created_at FROM tasks WHERE id = $1`, id).Scan(&created); err != nil {
		return 0
	}
	return time.Since(created)
}

func deriveWorkerTaskRequirements(input taskInput, schema []byte) []string {
	var reqs []string
	if len(schema) > 0 && string(schema) != "null" {
		reqs = append(reqs, "structuredOutput")
	}
	if input.WorkspaceWrite {
		reqs = append(reqs, "workspaceWrite")
	}
	for _, f := range input.Files {
		lower := strings.ToLower(f.Name)
		if strings.HasSuffix(lower, ".png") || strings.HasSuffix(lower, ".jpg") || strings.HasSuffix(lower, ".jpeg") || strings.HasSuffix(lower, ".webp") || strings.HasSuffix(lower, ".gif") {
			reqs = append(reqs, "vision")
			break
		}
	}
	return engines.UniqueCapabilities(reqs)
}

func retryReason(err error) string {
	m := strings.ToLower(err.Error())
	switch {
	case engines.KindOf(err) == engines.FailureInvalidOutput:
		return "schema_correction"
	case strings.Contains(m, "connection reset by peer"), strings.Contains(m, "temporary failure in name resolution"), strings.Contains(m, "service unavailable"), strings.Contains(m, "connection timed out"):
		return "transient_network"
	case strings.Contains(m, "project configuration rejected"), strings.Contains(m, "project is not trusted"):
		return "fresh_isolation"
	case strings.Contains(m, "prepare isolated copy"):
		return "workspace_preparation"
	}
	return ""
}
func modelUnavailable(err error) bool {
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "model not found") || strings.Contains(m, "unsupported model") || strings.Contains(m, "does not have access to model")
}
