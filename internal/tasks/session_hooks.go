package tasks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	containertypes "github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
)

var errSessionAccountUnavailable = errors.New("session_account_unavailable")

type taskSession struct {
	ID, Profile, Engine, AccountID, Volume, AgentID string
	Workspace                                       string
	WorkspaceWritable, WorkspaceCopy                bool
}

// Claim the next queued turn and either pin its first account or enforce the pinned one.
func (w *Worker) selectTaskCandidate(ctx context.Context, taskID, app, profile string, requiredCaps ...string) (router.Candidate, []router.Skip, error) {
	var sid string
	if err := w.db.QueryRow(ctx, `SELECT COALESCE(session_id,'') FROM tasks WHERE id=$1`, taskID).Scan(&sid); err != nil {
		return router.Candidate{}, nil, err
	}
	if sid == "" {
		return router.SelectCompatible(ctx, w.db, app, profile, nil, requiredCaps)
	}
	var s taskSession
	err := w.db.QueryRow(ctx, `SELECT id,profile,engine,COALESCE(account_id,''),COALESCE(volume,''),COALESCE(agent_session_id,''),
			COALESCE(workspace,''), workspace_writable, workspace_copy
		FROM sessions WHERE id=$1 AND application_id=$2 AND NOT delete_requested`, sid, app).
		Scan(&s.ID, &s.Profile, &s.Engine, &s.AccountID, &s.Volume, &s.AgentID, &s.Workspace, &s.WorkspaceWritable, &s.WorkspaceCopy)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && s.Profile != profile) {
		return router.Candidate{}, nil, fmt.Errorf("session not found")
	}
	if err != nil {
		return router.Candidate{}, nil, err
	}
	tag, err := w.db.Exec(ctx, `UPDATE sessions SET busy_task_id=$2 WHERE id=$1 AND (busy_task_id=$2 OR busy_task_id IS NULL OR NOT EXISTS(SELECT 1 FROM tasks b WHERE b.id=sessions.busy_task_id AND b.status IN ('queued','running'))) AND NOT EXISTS(SELECT 1 FROM tasks earlier JOIN tasks current ON current.id=$2 WHERE earlier.session_id=$1 AND earlier.id<>$2 AND earlier.status IN ('queued','running') AND ((earlier.session_seq IS NOT NULL AND current.session_seq IS NOT NULL AND earlier.session_seq<current.session_seq) OR (earlier.session_seq IS NULL AND current.session_seq IS NULL AND earlier.created_at<current.created_at)))`, sid, taskID)
	if err != nil {
		return router.Candidate{}, nil, err
	}
	if tag.RowsAffected() == 0 {
		return router.Candidate{}, nil, river.JobSnooze(time.Second)
	}
	var c router.Candidate
	var skips []router.Skip
	if s.AccountID != "" {
		err = w.db.QueryRow(ctx, `SELECT t.engine,t.model,t.effort,t.speed,a.id FROM profile_targets t JOIN profiles p ON p.id=t.profile_id JOIN application_accounts aa ON aa.application_id=$1 JOIN accounts a ON a.id=aa.account_id AND a.engine=t.engine WHERE p.name=$2 AND a.id=$3 AND (t.account_id IS NULL OR t.account_id=a.id) AND a.enabled AND a.health<>'down' AND (a.cooldown_until IS NULL OR a.cooldown_until<=now()) AND (SELECT count(*) FROM tasks x WHERE x.account_id=a.id AND x.status='running')<a.max_concurrency ORDER BY t.position LIMIT 1`, app, profile, s.AccountID).Scan(&c.Engine, &c.Model, &c.Effort, &c.Speed, &c.AccountID)
		if errors.Is(err, pgx.ErrNoRows) {
			_, _ = w.db.Exec(ctx, `UPDATE sessions SET busy_task_id=NULL WHERE id=$1 AND busy_task_id=$2`, sid, taskID)
			return c, nil, errSessionAccountUnavailable
		}
	} else {
		c, skips, err = router.SelectCompatible(ctx, w.db, app, profile, nil, requiredCaps)
	}
	if err != nil {
		_, _ = w.db.Exec(ctx, `UPDATE sessions SET busy_task_id=NULL WHERE id=$1 AND busy_task_id=$2`, sid, taskID)
		return c, skips, err
	}
	_, err = w.db.Exec(ctx, `UPDATE sessions SET account_id=COALESCE(account_id,$3),engine=CASE WHEN engine='' THEN $4 ELSE engine END WHERE id=$1 AND busy_task_id=$2`, sid, taskID, c.AccountID, c.Engine)
	return c, skips, err
}

// Release only the session claim owned by this task.
func (w *Worker) releaseTaskSession(ctx context.Context, taskID string) {
	_, _ = w.db.Exec(ctx, `UPDATE sessions SET busy_task_id=NULL WHERE busy_task_id=$1`, taskID)
}

// sessionRun runs one attempt on its own copy of the account's CLI state, so tasks on the same account
// run in parallel up to the account's concurrency limit (reliability tests R5, R7).
//   - A session turn uses the session's volume; a one-off task uses a throwaway volume.
//   - The account's sign-in files are copied in before the run and copied back after it (to keep token
//     refreshes), each copy under a short per-account lock. The run itself holds no lock.
func (w *Worker) sessionRun(ctx context.Context, req runner.Request, sessionID, agentID string, emit func(engines.Event)) (runner.Result, error) {
	accountVolume := req.StateVolume
	workVolume := fmt.Sprintf("gw-run-%s-%d", req.TaskID, req.Attempt)
	if runner.Isolated(req.WorkspaceMode) {
		if sessionID != "" {
			return runner.Result{}, errors.New("isolated tasks cannot inherit a session")
		}
		workVolume += "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	if sessionID != "" {
		if err := w.db.QueryRow(ctx, `SELECT state_volume FROM accounts WHERE id=(SELECT account_id FROM sessions WHERE id=$1)`, sessionID).Scan(&accountVolume); err != nil {
			return runner.Result{}, err
		}
		workVolume = req.StateVolume // the session's own volume
		req.ResumeSessionID = agentID
	} else {
		defer w.runner.Docker.VolumeRemove(context.Background(), workVolume, true)
	}
	if err := w.prepareSessionVolume(ctx, workVolume); err != nil {
		return runner.Result{}, err
	}
	if err := w.withAccountLock(ctx, accountVolume, func() error {
		return w.copyCredentials(ctx, accountVolume, workVolume, req.Engine, req.Custom.StatePaths)
	}); err != nil {
		return runner.Result{}, err
	}
	req.StateVolume = workVolume
	result, runErr := w.runner.Run(ctx, req, emit)
	// Never propagate untrusted task state to the account, even after an error.
	if runner.Isolated(req.WorkspaceMode) {
		return result, runErr
	}
	if err := w.withAccountLock(context.Background(), accountVolume, func() error {
		return w.copyCredentials(context.Background(), workVolume, accountVolume, req.Engine, req.Custom.StatePaths)
	}); err != nil && runErr == nil {
		runErr = err
	}
	return result, runErr
}

// withAccountLock runs fn while holding a PostgreSQL advisory lock for one account's state volume.
func (w *Worker) withAccountLock(ctx context.Context, accountVolume string, fn func() error) error {
	conn, err := w.db.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext($1))`, accountVolume); err != nil {
		return err
	}
	defer conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtext($1))`, accountVolume)
	return fn()
}

func (w *Worker) prepareSessionVolume(ctx context.Context, name string) error {
	config := &containertypes.Config{Image: w.runner.Image, Cmd: []string{"sh", "-c", "mkdir -p /state && chown -R 1000:1000 /state"}, User: "0:0"}
	host := helperHostConfig([]mount.Mount{{Type: mount.TypeVolume, Source: name, Target: "/state"}}, true)
	c, err := w.runner.Docker.ContainerCreate(ctx, config, host, nil, nil, "")
	if err != nil {
		return err
	}
	if err = w.runner.Docker.ContainerStart(ctx, c.ID, containertypes.StartOptions{}); err != nil {
		return err
	}
	wait, errs := w.runner.Docker.ContainerWait(ctx, c.ID, containertypes.WaitConditionNotRunning)
	select {
	case err = <-errs:
	case status := <-wait:
		if status.Error != nil {
			err = errors.New(status.Error.Message)
		} else if status.StatusCode != 0 {
			err = fmt.Errorf("session volume preparation exited %d", status.StatusCode)
		}
	case <-ctx.Done():
		err = ctx.Err()
	}
	_ = w.runner.Docker.ContainerRemove(context.Background(), c.ID, containertypes.RemoveOptions{Force: true})
	return err
}

func (w *Worker) copyCredentials(ctx context.Context, from, to, engine string, statePaths []string) error {
	cmdText := credentialCopyScript(engine, statePaths)
	cmd := []string{"sh", "-c", cmdText, "sh", "/src", "/dst"}
	image := w.runner.Image
	config := &containertypes.Config{Image: image, Cmd: cmd, User: "1000:1000"}
	host := helperHostConfig([]mount.Mount{{Type: mount.TypeVolume, Source: from, Target: "/src", ReadOnly: true}, {Type: mount.TypeVolume, Source: to, Target: "/dst"}}, false)
	c, err := w.runner.Docker.ContainerCreate(ctx, config, host, nil, nil, "")
	if err != nil {
		return err
	}
	if err = w.runner.Docker.ContainerStart(ctx, c.ID, containertypes.StartOptions{}); err != nil {
		return err
	}
	wait, errs := w.runner.Docker.ContainerWait(ctx, c.ID, containertypes.WaitConditionNotRunning)
	select {
	case err = <-errs:
	case status := <-wait:
		if status.Error != nil {
			err = errors.New(status.Error.Message)
		} else if status.StatusCode != 0 {
			err = fmt.Errorf("credential copy exited %d", status.StatusCode)
		}
	case <-ctx.Done():
		err = ctx.Err()
	}
	_ = w.runner.Docker.ContainerRemove(context.Background(), c.ID, containertypes.RemoveOptions{Force: true})
	return err
}

func credentialCopyScript(engine string, statePaths []string) string {
	if engine == "custom" {
		var b strings.Builder
		b.WriteString(`src=$1; dst=$2; no_links() { p=$1; root=$2; while [ "$p" != "$root" ]; do [ ! -L "$p" ] || return 1; p=$(dirname "$p"); done; [ ! -L "$root" ]; }; `)
		for _, p := range statePaths {
			quoted := "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
			b.WriteString(`f=` + quoted + `; if no_links "$src/$f" "$src" && [ -f "$src/$f" ] && [ ! -L "$src/$f" ] && no_links "$dst/$f" "$dst"; then mkdir -p "$dst/$(dirname "$f")" && no_links "$dst/$f" "$dst" && { [ ! -e "$dst/$f" ] || [ -f "$dst/$f" ]; } && cp -P "$src/$f" "$dst/$f"; fi; `)
		}
		return b.String()
	}
	files := "auth.json"
	if engine == "claude_code" {
		files = ".credentials.json"
	}
	if engine == "agy" {
		files = ".gemini/antigravity-cli/settings.json"
	}
	cmdText := fmt.Sprintf(`src=$1; dst=$2; no_links() { p=$1; root=$2; while [ "$p" != "$root" ]; do [ ! -L "$p" ] || return 1; p=$(dirname "$p"); done; [ ! -L "$root" ]; }; for f in %s; do if no_links "$src/$f" "$src" && [ -f "$src/$f" ] && [ ! -L "$src/$f" ] && no_links "$dst/$f" "$dst"; then mkdir -p "$dst/$(dirname "$f")" && no_links "$dst/$f" "$dst" && { [ ! -e "$dst/$f" ] || [ -f "$dst/$f" ]; } && cp -P "$src/$f" "$dst/$f"; fi; done`, files)
	if engine == "agy" {
		cmdText += `; if no_links "$src/.local/share/keyrings" "$src" && [ -d "$src/.local/share/keyrings" ]; then cd "$src" && find .local/share/keyrings -type f -exec sh -c 'src=$1; dst=$2; shift 2; no_links() { p=$1; root=$2; while [ "$p" != "$root" ]; do [ ! -L "$p" ] || return 1; p=$(dirname "$p"); done; [ ! -L "$root" ]; }; for f do if no_links "$src/$f" "$src" && no_links "$dst/$f" "$dst"; then mkdir -p "$dst/$(dirname "$f")" && no_links "$dst/$f" "$dst" && { [ ! -e "$dst/$f" ] || [ -f "$dst/$f" ]; } && cp -P "$src/$f" "$dst/$f"; fi; done' sh "$src" "$dst" {} +; fi`
	}
	return cmdText
}

func helperHostConfig(mounts []mount.Mount, prepare bool) *containertypes.HostConfig {
	host := &containertypes.HostConfig{ReadonlyRootfs: true, SecurityOpt: []string{"no-new-privileges:true"}, Resources: containertypes.Resources{Memory: taskMemoryLimit(), PidsLimit: taskInt64(64)}, NetworkMode: "none", CapDrop: []string{"ALL"}, LogConfig: containertypes.LogConfig{Type: "none"}, Tmpfs: map[string]string{"/tmp": "rw,noexec,nosuid,nodev,size=67108864"}, Mounts: mounts}
	if prepare {
		host.CapAdd = []string{"CHOWN", "DAC_READ_SEARCH"}
	}
	return host
}

func taskMemoryLimit() int64 {
	if n, err := strconv.ParseInt(strings.TrimSpace(os.Getenv("GW_TASK_MEMORY")), 10, 64); err == nil && n > 0 {
		return n
	}
	return 2 << 30
}

func taskInt64(v int64) *int64 { return &v }

func (w *Worker) runSessionTask(ctx context.Context, req runner.Request, emit func(engines.Event)) (runner.Result, error) {
	var s taskSession
	err := w.db.QueryRow(ctx, `SELECT COALESCE(t.session_id,''),COALESCE(s.volume,''),COALESCE(s.agent_session_id,''),
			COALESCE(s.workspace,''), COALESCE(s.workspace_writable,false), COALESCE(s.workspace_copy,false)
		FROM tasks t LEFT JOIN sessions s ON s.id=t.session_id WHERE t.id=$1`, req.TaskID).
		Scan(&s.ID, &s.Volume, &s.AgentID, &s.Workspace, &s.WorkspaceWritable, &s.WorkspaceCopy)
	if err != nil {
		return runner.Result{}, err
	}
	if s.ID != "" {
		req.StateVolume = s.Volume
		// A session's pinned workspace applies when the task did not override it.
		if req.Workspace == "" && s.Workspace != "" {
			req.Workspace = s.Workspace
			req.WorkspaceWritable = s.WorkspaceWritable
			req.WorkspaceCopy = s.WorkspaceCopy
		}
	}
	result, runErr := w.sessionRun(ctx, req, s.ID, s.AgentID, emit)
	if s.ID != "" && s.AgentID != "" {
		if runErr != nil && nativeSessionLost(runErr) && ctx.Err() == nil {
			// The provider forgot the conversation: replay the visible turns as context instead.
			history, turns, truncated, err := w.sessionHistory(ctx, s.ID, req.TaskID)
			if err != nil {
				return runner.Result{}, err
			}
			emit(engines.Event{Type: "session_continuity", Data: map[string]any{"native_session_reused": false, "reconstructed_turns": turns, "truncated": truncated}})
			req.Instructions = history + req.Instructions
			result, runErr = w.sessionRun(ctx, req, s.ID, "", emit)
			result.SessionContinuity = "reconstructed"
		} else if runErr == nil {
			result.SessionContinuity = "native"
		}
	}
	if s.ID != "" {
		_, _ = w.db.Exec(context.Background(), `UPDATE sessions SET agent_session_id=COALESCE(NULLIF($2,''),agent_session_id),last_used_at=now() WHERE id=$1`, s.ID, result.SessionID)
	}
	return result, runErr
}

// maxSessionHistoryBytes bounds the context replayed when a provider session is lost.
const maxSessionHistoryBytes = 32 << 10

func nativeSessionLost(err error) bool {
	m := strings.ToLower(err.Error())
	for _, pattern := range []string{"no conversation found", "conversation not found", "session not found", "session expired", "thread not found", "no rollout found"} {
		if strings.Contains(m, pattern) {
			return true
		}
	}
	return false
}

// sessionHistory returns the newest successful turns that fit the limit, oldest first.
func (w *Worker) sessionHistory(ctx context.Context, sessionID, taskID string) (string, int, bool, error) {
	rows, err := w.db.Query(ctx, `SELECT COALESCE(input->>'instructions',''),COALESCE(result->>'text','') FROM tasks
		WHERE session_id=$1 AND id<>$2 AND status='succeeded' ORDER BY session_seq DESC NULLS LAST, created_at DESC`, sessionID, taskID)
	if err != nil {
		return "", 0, false, err
	}
	defer rows.Close()
	var turns []string
	size, truncated := 0, false
	for rows.Next() {
		var asked, answered string
		if err = rows.Scan(&asked, &answered); err != nil {
			return "", 0, false, err
		}
		turn := "[user]\n" + asked + "\n[assistant]\n" + answered + "\n"
		if size+len(turn) > maxSessionHistoryBytes {
			truncated = true
			break
		}
		size += len(turn)
		turns = append(turns, turn)
	}
	if err = rows.Err(); err != nil {
		return "", 0, false, err
	}
	if len(turns) == 0 {
		return "", 0, truncated, nil
	}
	slices.Reverse(turns)
	return "Earlier turns of this conversation, replayed because the provider session is unavailable:\n" + strings.Join(turns, "") + "\nCurrent request:\n", len(turns), truncated, nil
}
