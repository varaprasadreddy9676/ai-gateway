package logins

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	dockervolume "github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
	modelcatalog "github.com/varaprasadreddy9676/ai-gateway/internal/models"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

// Worker is the only login component allowed to talk to Docker.
type Worker struct {
	Service           *Service
	Docker            *client.Client
	Image             string
	WorkerID          string
	Role              string
	Instance          string
	SessionTimeout    time.Duration
	LeaseTTL          time.Duration
	HeartbeatEvery    time.Duration
	IsLeader          func() bool
	RunningTasksCount func() int
	mu                sync.Mutex
	active            map[string]bool
}

func defaultWorkerID() string {
	if id := strings.TrimSpace(os.Getenv("GW_WORKER_ID")); id != "" {
		return id
	}
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		host = "worker"
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	return host + "-" + hex.EncodeToString(b[:])
}

func NewWorker(s *Service, d *client.Client) *Worker {
	image := strings.TrimSpace(os.Getenv("GW_RUNNER_IMAGE"))
	if image == "" {
		image = "gw-runner:dev"
	}
	return &Worker{
		Service:        s,
		Docker:         d,
		Image:          image,
		WorkerID:       defaultWorkerID(),
		Role:           "all",
		SessionTimeout: sessionLimit,
		active:         map[string]bool{},
	}
}

func (w *Worker) effectiveWorkerID() string {
	if strings.TrimSpace(w.WorkerID) != "" {
		return w.WorkerID
	}
	return defaultWorkerID()
}

func (w *Worker) effectiveRole() string {
	switch w.Role {
	case "tasks", "maintenance":
		return w.Role
	default:
		return "all"
	}
}

func (w *Worker) isLeader() bool {
	if w.IsLeader != nil {
		return w.IsLeader()
	}
	return true
}

func (w *Worker) leaseDuration() time.Duration {
	if w.LeaseTTL > 0 {
		return w.LeaseTTL
	}
	secs := 90
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("GW_LOGIN_LEASE_SECONDS"))); err == nil && n >= 15 {
		secs = n
	}
	return time.Duration(secs) * time.Second
}

func (w *Worker) heartbeatDuration() time.Duration {
	if w.HeartbeatEvery > 0 {
		return w.HeartbeatEvery
	}
	lease := w.leaseDuration()
	secs := 20
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("GW_LOGIN_HEARTBEAT_SECONDS"))); err == nil && n >= 2 {
		secs = n
	}
	d := time.Duration(secs) * time.Second
	if max := lease / 2; d >= max {
		d = max - time.Second
		if d < time.Second {
			d = lease / 3
		}
	}
	return d
}

func (w *Worker) Run(ctx context.Context) error {
	if w.WorkerID == "" {
		w.WorkerID = defaultWorkerID()
	}
	if err := w.recover(ctx); err != nil {
		return err
	}
	started := time.Now()
	if err := w.heartbeat(ctx, "worker", os.Getenv("GW_VERSION"), started, "starting"); err != nil {
		return err
	}
	if w.effectiveRole() != "maintenance" {
		if err := w.refreshEngines(ctx); err != nil {
			return err
		}
	}
	short := time.NewTicker(time.Second)
	defer short.Stop()
	heart := time.NewTicker(15 * time.Second)
	defer heart.Stop()
	checkEvery := 5 * time.Minute
	if v := os.Getenv("GW_HEALTH_INTERVAL"); v != "" {
		if d, e := time.ParseDuration(v); e == nil && d > 0 {
			checkEvery = d
		}
	}
	go w.runHealthSchedule(ctx, checkEvery)
	go w.runModelSchedule(ctx, 24*time.Hour)
	for {
		select {
		case <-ctx.Done():
			_ = w.MarkOffline(context.Background())
			return nil
		case <-short.C:
			if w.effectiveRole() != "maintenance" {
				if err := w.process(ctx); err != nil {
					slog.Warn("worker request poll", "error", err)
				}
			}
		case <-heart.C:
			if err := w.heartbeat(ctx, "worker", os.Getenv("GW_VERSION"), started, "online"); err != nil {
				slog.Warn("worker heartbeat", "error", err)
			}
		}
	}
}

func (w *Worker) runHealthSchedule(ctx context.Context, interval time.Duration) {
	runSchedule(ctx, interval, func() {
		if !w.isLeader() {
			return
		}
		if err := w.CheckAll(ctx); err != nil {
			slog.Warn("scheduled account health check", "error", err)
		}
	})
}

func (w *Worker) runModelSchedule(ctx context.Context, interval time.Duration) {
	refresh := func() {
		if !w.isLeader() {
			return
		}
		if err := w.refreshAllModels(ctx); err != nil {
			slog.Warn("scheduled account model refresh", "error", err)
		}
	}
	refresh() // at start too, so new installs and upgraded gateways get catalogs without waiting a day
	runSchedule(ctx, interval, refresh)
}

func runSchedule(ctx context.Context, interval time.Duration, fn func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fn()
		}
	}
}

func (w *Worker) heartbeat(ctx context.Context, name, version string, started time.Time, detail string) error {
	workerID := w.effectiveWorkerID()
	running := 0
	if w.RunningTasksCount != nil {
		running = w.RunningTasksCount()
	}
	leader := w.isLeader()
	if _, err := w.Service.Store.DB.Exec(ctx,
		`INSERT INTO worker_heartbeats(worker_id,role,version,started_at,last_seen,leader,running_tasks,detail)
		 VALUES($1,$2,$3,$4,now(),$5,$6,$7)
		 ON CONFLICT(worker_id) DO UPDATE SET role=EXCLUDED.role,version=EXCLUDED.version,started_at=EXCLUDED.started_at,last_seen=now(),leader=EXCLUDED.leader,running_tasks=EXCLUDED.running_tasks,detail=EXCLUDED.detail`,
		workerID, w.effectiveRole(), version, started, leader, running, detail); err != nil {
		return err
	}
	if leader || detail == "online" || detail == "starting" {
		_, err := w.Service.Store.DB.Exec(ctx, `INSERT INTO services_heartbeat(name,version,started_at,last_seen,detail) VALUES($1,$2,$3,now(),$4) ON CONFLICT(name) DO UPDATE SET version=EXCLUDED.version,started_at=EXCLUDED.started_at,last_seen=now(),detail=EXCLUDED.detail`, name, version, started, detail)
		return err
	}
	return nil
}

// MarkOffline marks this worker instance offline in worker_heartbeats during graceful shutdown.
func (w *Worker) MarkOffline(ctx context.Context) error {
	workerID := w.effectiveWorkerID()
	_, err := w.Service.Store.DB.Exec(ctx,
		`UPDATE worker_heartbeats SET detail='offline', leader=false, running_tasks=0, last_seen=now() WHERE worker_id=$1`,
		workerID)
	return err
}

func (w *Worker) process(ctx context.Context) error {
	_, _ = w.Service.Store.DB.Exec(ctx, `DELETE FROM login_inputs WHERE session_id IN (SELECT id FROM login_sessions WHERE status IN ('succeeded','failed','cancelled','expired')) OR delivered_at < now()-interval '1 day'`)
	if _, err := w.Service.Store.DB.Exec(ctx, `UPDATE login_sessions SET status='cancelled',finished_at=now() WHERE cancel_requested=true AND status='requested'`); err != nil {
		return err
	}
	rows, err := w.Service.Store.DB.Query(ctx, `SELECT id FROM login_sessions WHERE status='requested' AND NOT cancel_requested ORDER BY created_at LIMIT 20`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	workerID := w.effectiveWorkerID()
	leaseSecs := w.leaseDuration().Seconds()
	for _, id := range ids {
		tag, e := w.Service.Store.DB.Exec(ctx,
			`UPDATE login_sessions
			 SET status='pending',
			     owner_worker=$2,
			     lease_until=now()+make_interval(secs=>$3),
			     owner_heartbeat=now()
			 WHERE id=$1 AND status='requested' AND NOT cancel_requested`,
			id, workerID, leaseSecs)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		w.mu.Lock()
		w.active[id] = true
		w.mu.Unlock()
		go func(id, owner string) {
			defer func() { w.mu.Lock(); delete(w.active, id); w.mu.Unlock() }()
			if e := w.runLogin(ctx, id, owner); e != nil {
				if strings.Contains(e.Error(), "account already has a login or check in progress") {
					_, _ = w.Service.Store.DB.Exec(context.Background(), `UPDATE login_sessions SET status='requested',owner_worker='',lease_until=NULL,owner_heartbeat=NULL WHERE id=$1 AND status='pending' AND owner_worker=$2`, id, owner)
					return
				}
				_, _ = w.Service.Store.DB.Exec(context.Background(), `UPDATE login_sessions SET status='failed',output=$2,finished_at=now() WHERE id=$1 AND owner_worker=$3 AND status IN ('pending','waiting_for_user')`, id, Redact(e.Error()), owner)
			}
		}(id, workerID)
	}
	if err = w.processJobs(ctx); err != nil {
		return err
	}
	return w.processRefresh(ctx)
}

func (w *Worker) runLogin(parent context.Context, id, owner string) error {
	defer w.Service.Store.DB.Exec(context.Background(), `DELETE FROM login_inputs WHERE session_id=$1`, id)
	timeout := w.SessionTimeout
	if timeout <= 0 {
		timeout = sessionLimit
	}
	setupCtx, setupCancel := context.WithCancel(parent)
	defer setupCancel()
	var accountID string
	var eng, volume, auth string
	var configRaw []byte
	if err := w.Service.Store.DB.QueryRow(setupCtx, `SELECT a.id,a.engine,a.state_volume,a.auth_method,a.config FROM login_sessions l JOIN accounts a ON a.id=l.account_id WHERE l.id=$1`, id).Scan(&accountID, &eng, &volume, &auth, &configRaw); err != nil {
		return err
	}
	lock, err := w.lockAccount(setupCtx, accountID)
	if err != nil {
		return err
	}
	defer lock.Release()
	if _, err := w.Docker.Ping(setupCtx); err != nil {
		return err
	}
	if err := w.prepareVolume(setupCtx, volume); err != nil {
		return err
	}
	cmd, env, dest := loginCommand(eng, configRaw)
	network := "none"
	if auth == "subscription" {
		network = "gw-agents"
	}
	workingDir := ""
	if dest == "/state" {
		workingDir = "/state"
	}
	labels := map[string]string{"gw.login": id, "gw.worker": owner}
	if w.Instance != "" {
		labels["gw.instance"] = w.Instance
	}
	cont, err := w.Docker.ContainerCreate(setupCtx, &container.Config{Image: w.Image, Cmd: cmd, Env: env, Labels: labels, User: "1000:1000", WorkingDir: workingDir, OpenStdin: true, AttachStdin: true, AttachStdout: true, AttachStderr: true, Tty: true}, loginHostConfig([]mount.Mount{{Type: mount.TypeVolume, Source: volume, Target: dest}}, network, false), nil, nil, "")
	if err != nil {
		return err
	}
	defer w.Docker.ContainerRemove(context.Background(), cont.ID, container.RemoveOptions{Force: true, RemoveVolumes: false})
	attach, err := w.Docker.ContainerAttach(setupCtx, cont.ID, container.AttachOptions{Stream: true, Stdin: true, Stdout: true, Stderr: true})
	if err != nil {
		return err
	}
	defer attach.Close()
	if err = w.Docker.ContainerStart(setupCtx, cont.ID, container.StartOptions{}); err != nil {
		return err
	}
	_, _ = w.Service.Store.DB.Exec(setupCtx, `UPDATE login_sessions SET container_id=$2 WHERE id=$1 AND owner_worker=$3`, id, cont.ID, owner)
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	output := make(chan string, 16)
	go func() {
		rd := bufio.NewReader(attach.Reader)
		for {
			line, e := rd.ReadString('\n')
			if line != "" {
				select {
				case output <- line:
				default:
				}
			}
			if e != nil {
				return
			}
		}
	}()
	leaseSecs := w.leaseDuration().Seconds()
	leaseTicker := time.NewTicker(w.heartbeatDuration())
	defer leaseTicker.Stop()
	pollTicker := time.NewTicker(time.Second)
	defer pollTicker.Stop()
	wait, errs := w.Docker.ContainerWait(ctx, cont.ID, container.WaitConditionNotRunning)
	for {
		select {
		case <-ctx.Done():
			stopTimeout := 0
			_ = w.Docker.ContainerStop(context.Background(), cont.ID, container.StopOptions{Timeout: &stopTimeout})
			_, _ = w.Service.Store.DB.Exec(context.Background(), `UPDATE login_sessions SET status=CASE WHEN cancel_requested THEN 'cancelled' ELSE 'expired' END,finished_at=now() WHERE id=$1 AND owner_worker=$2 AND status IN ('pending','waiting_for_user')`, id, owner)
			return nil
		case line := <-output:
			w.capture(id, line)
		case <-leaseTicker.C:
			tag, e := w.Service.Store.DB.Exec(ctx,
				`UPDATE login_sessions
				 SET lease_until=now()+make_interval(secs=>$3), owner_heartbeat=now()
				 WHERE id=$1 AND owner_worker=$2 AND status IN ('pending','waiting_for_user')`,
				id, owner, leaseSecs)
			if e == nil && tag.RowsAffected() == 0 {
				slog.Warn("lost login session lease; stopping container", "session", id, "worker", owner)
				stopTimeout := 0
				_ = w.Docker.ContainerStop(context.Background(), cont.ID, container.StopOptions{Timeout: &stopTimeout})
				return nil
			}
		case result := <-wait:
			if result.Error != nil {
				return errors.New(result.Error.Message)
			}
			status := "failed"
			var expires *time.Time
			if result.StatusCode == 0 {
				checkCmd, checkEnv, checkDest := healthCommand(eng, configRaw)
				checkNetwork := "none"
				if eng == "custom" {
					checkNetwork = "gw-agents"
				}
				ok, detail, checkExpires := w.runOne(ctx, volume, checkCmd, checkEnv, checkDest, checkNetwork)
				expires = checkExpires
				if ok {
					status = "succeeded"
					_ = w.Service.Store.UpdateAccountHealth(ctx, accountID, "up", detail, expires)
					if eng != "custom" {
						_, _ = w.Service.Store.DB.Exec(ctx, `INSERT INTO account_jobs(account_id,kind,status) VALUES($1,'models','requested') ON CONFLICT(account_id) DO UPDATE SET kind='models',status='requested',updated_at=now()`, accountID)
					}
				} else {
					_ = w.Service.Store.UpdateAccountHealth(ctx, accountID, "down", detail, expires)
				}
			}
			var cancelled bool
			_ = w.Service.Store.DB.QueryRow(ctx, `SELECT cancel_requested FROM login_sessions WHERE id=$1`, id).Scan(&cancelled)
			if cancelled {
				status = "cancelled"
			}
			_, err = w.Service.Store.DB.Exec(ctx, `UPDATE login_sessions SET status=$2,finished_at=now() WHERE id=$1 AND owner_worker=$3 AND status IN ('pending','waiting_for_user')`, id, status, owner)
			return err
		case <-errs:
			return errors.New("login container failed")
		case <-pollTicker.C:
			var cancel bool
			_ = w.Service.Store.DB.QueryRow(ctx, `SELECT cancel_requested FROM login_sessions WHERE id=$1`, id).Scan(&cancel)
			if cancel {
				stopTimeout := 0
				_ = w.Docker.ContainerStop(context.Background(), cont.ID, container.StopOptions{Timeout: &stopTimeout})
				_, err = w.Service.Store.DB.Exec(context.Background(), `UPDATE login_sessions SET status='cancelled',finished_at=now() WHERE id=$1 AND owner_worker=$2 AND status IN ('pending','waiting_for_user')`, id, owner)
				return err
			}
			if err := w.deliverInput(ctx, id, attach.Conn); err != nil {
				return err
			}
		}
	}
}

func loginCommand(engine string, configRaw []byte) ([]string, []string, string) {
	if engine == "custom" {
		cfg := customConfig(configRaw)
		return customAuxCommand(cfg.LoginCommand, cfg), customAuxEnv(cfg), "/state"
	}
	if engine == "codex" {
		return []string{"codex", "login", "--device-auth"}, []string{"CODEX_HOME=/home/agent/.codex", "CODEX_CLI_AUTH_CREDENTIALS_STORE=file"}, "/home/agent/.codex"
	}
	return []string{"claude", "auth", "login"}, []string{"CLAUDE_CONFIG_DIR=/home/agent/.claude"}, "/home/agent/.claude"
}

func customConfig(raw []byte) engines.CustomConfig {
	var config map[string]any
	_ = json.Unmarshal(raw, &config)
	cfg, _ := engines.ParseCustomConfig(config)
	return cfg
}

func customAuxCommand(command []string, cfg engines.CustomConfig) []string {
	out := make([]string, len(command))
	for i, arg := range command {
		out[i] = strings.ReplaceAll(arg, "{state}", "/state")
	}
	return out
}

func customAuxEnv(cfg engines.CustomConfig) []string {
	env := []string{"HOME=/state"}
	for key, value := range cfg.Env {
		env = append(env, key+"="+strings.ReplaceAll(value, "{state}", "/state"))
	}
	return env
}
func (w *Worker) capture(id, line string) {
	line = strings.TrimSpace(stripANSI(line))
	if line == "" {
		return
	}
	clean := Redact(line)
	_, _ = w.Service.Store.DB.Exec(context.Background(), `UPDATE login_sessions SET output=right(output || $2 || E'\n',12000),status=CASE WHEN $3 THEN 'waiting_for_user' ELSE status END,verification_url=COALESCE($4,verification_url),user_code=COALESCE($5,user_code) WHERE id=$1 AND status IN ('pending','waiting_for_user')`, id, clean, strings.Contains(strings.ToLower(line), "code") || loginURL(line) != nil, loginURL(line), loginCode(line))
}

// ansiRE matches terminal colour and cursor escape codes, which the CLIs print around links and codes.
// CSI sequences (colours, cursor moves) and OSC sequences such as OSC 8 hyperlinks
// (ESC ] 8 ;; URL ESC \ text ESC ] 8 ;; ESC \), which Claude Code uses for its sign-in link.
var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func stripANSI(s string) string { return ansiRE.ReplaceAllString(s, "") }

var (
	loginURLRE = regexp.MustCompile(`https://[^\s"'<>]+`)
	// deviceCodeRE matches one-time device codes such as "TK9C-ENMX9" (Codex prints the code on its own line).
	deviceCodeRE = regexp.MustCompile(`\b[A-Z0-9]{4}-[A-Z0-9]{4,6}\b`)
)

func loginURL(line string) *string {
	m := loginURLRE.FindString(line)
	if m == "" {
		return nil
	}
	m = strings.TrimRight(m, ".,)")
	// The sign-in link is meant to be opened, so only strip secret query parameters (code=, token=…);
	// the full redaction would also hide its long random state value and break the link.
	m = querySecretRE.ReplaceAllString(m, `${1}[REDACTED]`)
	return &m
}

func loginCode(line string) *string {
	m := deviceCodeRE.FindString(line)
	if m == "" {
		return nil
	}
	return &m
}
func (w *Worker) deliverInput(ctx context.Context, id string, conn io.Writer) error {
	rows, err := w.Service.Store.DB.Query(ctx, `SELECT id,text FROM login_inputs WHERE session_id=$1 AND delivered_at IS NULL ORDER BY id`, id)
	if err != nil {
		return err
	}
	type v struct {
		id   int64
		text string
	}
	var items []v
	for rows.Next() {
		var x v
		if err = rows.Scan(&x.id, &x.text); err != nil {
			rows.Close()
			return err
		}
		items = append(items, x)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, x := range items {
		if _, err = io.WriteString(conn, x.text+"\n"); err != nil {
			return err
		}
		_, err = w.Service.Store.DB.Exec(ctx, `DELETE FROM login_inputs WHERE id=$1`, x.id)
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *Worker) prepareVolume(ctx context.Context, volume string) error {
	c, err := w.Docker.ContainerCreate(ctx, &container.Config{Image: w.Image, Cmd: []string{"sh", "-c", "mkdir -p /state && chown -R 1000:1000 /state"}, User: "0:0"}, loginHostConfig([]mount.Mount{{Type: mount.TypeVolume, Source: volume, Target: "/state"}}, "none", true), nil, nil, "")
	if err != nil {
		return err
	}
	defer w.Docker.ContainerRemove(context.Background(), c.ID, container.RemoveOptions{Force: true})
	if err = w.Docker.ContainerStart(ctx, c.ID, container.StartOptions{}); err != nil {
		return err
	}
	wait, errs := w.Docker.ContainerWait(ctx, c.ID, container.WaitConditionNotRunning)
	select {
	case v := <-wait:
		if v.Error != nil || v.StatusCode != 0 {
			return errors.New("account state volume setup failed")
		}
	case <-errs:
		return errors.New("account state volume setup failed")
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

func (w *Worker) processJobs(ctx context.Context) error {
	rows, err := w.Service.Store.DB.Query(ctx, `SELECT account_id,kind FROM account_jobs WHERE status='requested' ORDER BY updated_at LIMIT 20`)
	if err != nil {
		return err
	}
	type job struct{ id, kind string }
	var jobs []job
	for rows.Next() {
		var j job
		if err = rows.Scan(&j.id, &j.kind); err != nil {
			rows.Close()
			return err
		}
		jobs = append(jobs, j)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, j := range jobs {
		tag, e := w.Service.Store.DB.Exec(ctx, `UPDATE account_jobs SET status='running' WHERE account_id=$1 AND status='requested'`, j.id)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		if j.kind == "logout" {
			e = w.logout(ctx, j.id)
		} else if j.kind == "models" {
			e = w.refreshAccountModels(ctx, j.id)
		} else {
			e = w.checkAccount(ctx, j.id)
		}
		if e != nil && strings.Contains(e.Error(), "account already has a login or check in progress") {
			_, _ = w.Service.Store.DB.Exec(ctx, `UPDATE account_jobs SET status='requested',updated_at=now() WHERE account_id=$1`, j.id)
			continue
		}
		status := "done"
		detail := "checked"
		if j.kind == "models" {
			detail = "models refreshed"
		}
		if e != nil {
			status = "failed"
			detail = "health check failed"
			slog.Warn("account job failed", "account", j.id, "kind", j.kind, "error", Redact(e.Error()))
		}
		_, _ = w.Service.Store.DB.Exec(ctx, `UPDATE account_jobs SET status=$2,updated_at=now() WHERE account_id=$1`, j.id, status)
		if e != nil && j.kind != "models" {
			_, _ = w.Service.Store.DB.Exec(ctx, `UPDATE accounts SET health='down',health_detail=$2 WHERE id=$1`, j.id, detail)
		}
	}
	return nil
}

func (w *Worker) CheckAll(ctx context.Context) error {
	rows, err := w.Service.Store.DB.Query(ctx, `SELECT id FROM accounts ORDER BY id`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var errs []string
	for _, id := range ids {
		if err = w.checkAccount(ctx, id); err != nil {
			if strings.Contains(err.Error(), "account already has a login or check in progress") {
				continue
			}
			errs = append(errs, id+": "+err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func (w *Worker) refreshAllModels(ctx context.Context) error {
	rows, err := w.Service.Store.DB.Query(ctx, `SELECT id FROM accounts WHERE enabled AND health IN ('up','healthy') AND engine IN ('codex','claude_code','agy') ORDER BY id`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var failures []string
	for _, id := range ids {
		if e := w.refreshAccountModels(ctx, id); e != nil && !strings.Contains(e.Error(), "account already has a login or check in progress") {
			failures = append(failures, id+": "+e.Error())
		}
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

// Catalog commands run against a throwaway copy: even a buggy CLI cannot mutate shared auth state.
func (w *Worker) refreshAccountModels(ctx context.Context, id string) (retErr error) {
	defer func() {
		if retErr != nil {
			_, _ = w.Service.Store.DB.Exec(context.Background(), `INSERT INTO account_model_refresh(account_id,last_error) VALUES($1,$2) ON CONFLICT(account_id) DO UPDATE SET last_error=EXCLUDED.last_error`, id, retErr.Error())
		}
	}()
	lock, err := w.lockAccount(ctx, id)
	if err != nil {
		return err
	}
	defer lock.Release()
	var engine, volume, auth string
	if err = w.Service.Store.DB.QueryRow(ctx, `SELECT engine,state_volume,auth_method FROM accounts WHERE id=$1`, id).Scan(&engine, &volume, &auth); err != nil {
		return err
	}
	if engine == "claude_code" {
		return w.Service.Store.SaveAccountModels(ctx, id, modelcatalog.ClaudeCodeModels())
	}
	if engine != "codex" && engine != "agy" {
		return fmt.Errorf("unsupported model catalog engine %q", engine)
	}
	clone, err := w.Docker.VolumeCreate(ctx, dockervolume.CreateOptions{Labels: map[string]string{"gw.models.account": id}})
	if err != nil {
		return err
	}
	defer w.Docker.VolumeRemove(context.Background(), clone.Name, true)
	copy, err := w.Docker.ContainerCreate(ctx, &container.Config{Image: w.Image, Cmd: []string{"sh", "-c", catalogCopyScript(engine)}, User: "0:0"}, &container.HostConfig{CapDrop: []string{"ALL"}, CapAdd: []string{"CHOWN", "DAC_READ_SEARCH"}, SecurityOpt: []string{"no-new-privileges:true"}, ReadonlyRootfs: true, NetworkMode: "none", LogConfig: container.LogConfig{Type: "none"}, Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: volume, Target: "/source", ReadOnly: true}, {Type: mount.TypeVolume, Source: clone.Name, Target: "/copy"}}}, nil, nil, "")
	if err != nil {
		return err
	}
	defer w.Docker.ContainerRemove(context.Background(), copy.ID, container.RemoveOptions{Force: true})
	if err = w.Docker.ContainerStart(ctx, copy.ID, container.StartOptions{}); err != nil {
		return err
	}
	copyWait, copyErrs := w.Docker.ContainerWait(ctx, copy.ID, container.WaitConditionNotRunning)
	select {
	case result := <-copyWait:
		if result.Error != nil || result.StatusCode != 0 {
			return errors.New("could not copy account state")
		}
	case <-copyErrs:
		return errors.New("could not copy account state")
	case <-ctx.Done():
		return ctx.Err()
	}
	dest := "/home/agent/.codex"
	env := []string{"CODEX_HOME=" + dest, "CODEX_CLI_AUTH_CREDENTIALS_STORE=file"}
	commands := [][]string{{"codex", "debug", "models"}}
	if engine == "agy" {
		commands = [][]string{{"agy", "models", "--output-format", "json"}, {"agy", "models"}}
		dest = "/home/agent"
		env = []string{"HOME=" + dest}
	}
	network := "none"
	if auth == "subscription" {
		network = envValue("GW_AGENT_NETWORK", "gw-agents")
	}
	var lastErr error
	for _, cmd := range commands {
		output, runErr := w.runCatalogCLI(ctx, clone.Name, dest, network, cmd, env)
		if runErr != nil {
			lastErr = runErr
			continue
		}
		var catalog []store.AccountModel
		if engine == "codex" {
			catalog, runErr = modelcatalog.ParseCodexModels(output)
		} else {
			catalog, runErr = modelcatalog.ParseAgyModels(output)
		}
		if runErr == nil {
			return w.Service.Store.SaveAccountModels(ctx, id, catalog)
		}
		lastErr = runErr
	}
	return lastErr
}

func (w *Worker) runCatalogCLI(ctx context.Context, volume, dest, network string, cmd, env []string) ([]byte, error) {
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	c, err := w.Docker.ContainerCreate(runCtx, &container.Config{Image: w.Image, Cmd: cmd, Env: env, User: "1000:1000", AttachStdout: true, AttachStderr: true}, loginHostConfig([]mount.Mount{{Type: mount.TypeVolume, Source: volume, Target: dest}}, network, false), nil, nil, "")
	if err != nil {
		return nil, err
	}
	defer w.Docker.ContainerRemove(context.Background(), c.ID, container.RemoveOptions{Force: true})
	a, err := w.Docker.ContainerAttach(runCtx, c.ID, container.AttachOptions{Stream: true, Stdout: true, Stderr: true})
	if err != nil {
		return nil, err
	}
	defer a.Close()
	if err = w.Docker.ContainerStart(runCtx, c.ID, container.StartOptions{}); err != nil {
		return nil, err
	}
	var output bytes.Buffer
	done := make(chan struct{})
	go func() { _, _ = stdcopy.StdCopy(&output, &output, a.Reader); close(done) }()
	wait, errs := w.Docker.ContainerWait(runCtx, c.ID, container.WaitConditionNotRunning)
	select {
	case result := <-wait:
		<-done
		if result.Error != nil || result.StatusCode != 0 {
			return nil, errors.New("model listing command failed")
		}
		return output.Bytes(), nil
	case <-errs:
		return nil, errors.New("model listing command failed")
	case <-runCtx.Done():
		return nil, runCtx.Err()
	}
}

func envValue(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func (w *Worker) checkAccount(ctx context.Context, id string) error {
	lock, err := w.lockAccount(ctx, id)
	if err != nil {
		return err
	}
	defer lock.Release()
	var eng, auth, volume string
	var secret bool
	var configRaw []byte
	if err := w.Service.Store.DB.QueryRow(ctx, `SELECT engine,auth_method,state_volume,secret_enc IS NOT NULL,config FROM accounts WHERE id=$1`, id).Scan(&eng, &auth, &volume, &secret, &configRaw); err != nil {
		return err
	}
	if eng == "custom" {
		cfg := customConfig(configRaw)
		if len(cfg.VersionCommand) > 0 {
			cmd, env, dest := customAuxCommand(cfg.VersionCommand, cfg), customAuxEnv(cfg), "/state"
			if output, ok := w.runCapture(ctx, volume, cmd, env, dest, "gw-agents"); ok {
				if version := parseVersion(output, cfg.VersionRegex); version != "" {
					_ = w.Service.Store.UpdateAccountVersion(ctx, id, version)
				}
			}
		}
	}
	if auth == "api_key" {
		h, d := "up", "configured"
		if !secret {
			h, d = "down", "api key not configured"
		}
		return w.Service.Store.UpdateAccountHealth(ctx, id, h, d, nil)
	}
	if eng == "custom" {
		cfg := customConfig(configRaw)
		if len(cfg.HealthCommand) == 0 {
			return w.Service.Store.UpdateAccountHealth(ctx, id, "up", "configured (custom CLI)", nil)
		}
		cmd, env, dest := healthCommand(eng, configRaw)
		ok, detail, expires := w.runOne(ctx, volume, cmd, env, dest, "gw-agents")
		health := "down"
		if ok {
			health = "up"
		}
		return w.Service.Store.UpdateAccountHealth(ctx, id, health, detail, expires)
	}
	cmd, env, dest := healthCommand(eng, configRaw)
	ok, detail, expires := w.runOne(ctx, volume, cmd, env, dest, "none")
	health := "down"
	if ok {
		health = "up"
	}
	return w.Service.Store.UpdateAccountHealth(ctx, id, health, detail, expires)
}
func healthCommand(eng string, configRaw []byte) ([]string, []string, string) {
	if eng == "custom" {
		cfg := customConfig(configRaw)
		if len(cfg.HealthCommand) == 0 {
			return []string{"true"}, customAuxEnv(cfg), "/state"
		}
		return customAuxCommand(cfg.HealthCommand, cfg), customAuxEnv(cfg), "/state"
	}
	if eng == "claude_code" {
		return []string{"claude", "auth", "status"}, []string{"CLAUDE_CONFIG_DIR=/home/agent/.claude"}, "/home/agent/.claude"
	}
	return []string{"codex", "login", "status"}, []string{"CODEX_HOME=/home/agent/.codex", "CODEX_CLI_AUTH_CREDENTIALS_STORE=file"}, "/home/agent/.codex"
}

// runCapture runs one command in the account volume and returns its combined output.
func (w *Worker) runCapture(parent context.Context, volume string, cmd, env []string, dest, network string) (string, bool) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	workingDir := ""
	if dest == "/state" {
		workingDir = "/state"
	}
	c, err := w.Docker.ContainerCreate(ctx, &container.Config{Image: w.Image, Cmd: cmd, Env: env, User: "1000:1000", WorkingDir: workingDir, AttachStdout: true, AttachStderr: true}, loginHostConfig([]mount.Mount{{Type: mount.TypeVolume, Source: volume, Target: dest}}, network, false), nil, nil, "")
	if err != nil {
		return "", false
	}
	defer w.Docker.ContainerRemove(context.Background(), c.ID, container.RemoveOptions{Force: true})
	attach, err := w.Docker.ContainerAttach(ctx, c.ID, container.AttachOptions{Stream: true, Stdout: true, Stderr: true})
	if err != nil {
		return "", false
	}
	defer attach.Close()
	if err = w.Docker.ContainerStart(ctx, c.ID, container.StartOptions{}); err != nil {
		return "", false
	}
	var out bytes.Buffer
	done := make(chan struct{})
	go func() { _, _ = stdcopy.StdCopy(&out, &out, attach.Reader); close(done) }()
	wait, errs := w.Docker.ContainerWait(ctx, c.ID, container.WaitConditionNotRunning)
	select {
	case result := <-wait:
		<-done
		return out.String(), result.Error == nil && result.StatusCode == 0
	case <-errs:
		return out.String(), false
	case <-ctx.Done():
		stopTimeout := 0
		_ = w.Docker.ContainerStop(context.Background(), c.ID, container.StopOptions{Timeout: &stopTimeout})
		return out.String(), false
	}
}

// parseVersion extracts a short version string from a version_command's output.
func parseVersion(output, pattern string) string {
	output = stripANSI(output)
	if pattern != "" {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return ""
		}
		match := re.FindStringSubmatch(output)
		if len(match) > 1 {
			return strings.TrimSpace(match[1])
		}
		if len(match) == 1 {
			return strings.TrimSpace(match[0])
		}
		return ""
	}
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			if len(line) > 120 {
				line = line[:120]
			}
			return line
		}
	}
	return ""
}

func (w *Worker) runOne(ctx context.Context, volume string, cmd, env []string, dest, network string) (bool, string, *time.Time) {
	workingDir := ""
	if dest == "/state" {
		workingDir = "/state"
	}
	c, err := w.Docker.ContainerCreate(ctx, &container.Config{Image: w.Image, Cmd: cmd, Env: env, User: "1000:1000", WorkingDir: workingDir, AttachStdout: true, AttachStderr: true}, loginHostConfig([]mount.Mount{{Type: mount.TypeVolume, Source: volume, Target: dest}}, network, false), nil, nil, "")
	if err != nil {
		return false, "could not create health container", nil
	}
	defer w.Docker.ContainerRemove(context.Background(), c.ID, container.RemoveOptions{Force: true})
	a, err := w.Docker.ContainerAttach(ctx, c.ID, container.AttachOptions{Stream: true, Stdout: true, Stderr: true})
	if err != nil {
		return false, "health output unavailable", nil
	}
	defer a.Close()
	if err = w.Docker.ContainerStart(ctx, c.ID, container.StartOptions{}); err != nil {
		return false, "could not start health container", nil
	}
	var out bytes.Buffer
	done := make(chan struct{})
	go func() { _, _ = stdcopy.StdCopy(&out, &out, a.Reader); close(done) }()
	wait, errs := w.Docker.ContainerWait(ctx, c.ID, container.WaitConditionNotRunning)
	select {
	case r := <-wait:
		<-done
		logged, expires, parseErr := parseClaudeStatus(out.String())
		if parseErr == nil {
			if logged && expires != nil && expires.Before(time.Now()) {
				return false, "login expired", expires
			}
			if logged && r.Error == nil && r.StatusCode == 0 {
				return true, "authenticated", expires
			}
			return false, "login required", expires
		}
		if r.Error != nil || r.StatusCode != 0 {
			return false, "login required", nil
		}
		if strings.Contains(strings.ToLower(out.String()), "logged in") || strings.Contains(strings.ToLower(out.String()), "true") {
			return true, "authenticated", nil
		}
		return false, "login required", nil
	case <-errs:
		return false, "health command failed", nil
	case <-ctx.Done():
		return false, "health check timed out", nil
	}
}
func (w *Worker) logout(ctx context.Context, id string) error {
	lock, err := w.lockAccount(ctx, id)
	if err != nil {
		return err
	}
	defer lock.Release()
	var eng, vol, auth string
	var configRaw []byte
	if err := w.Service.Store.DB.QueryRow(ctx, `SELECT engine,state_volume,auth_method,config FROM accounts WHERE id=$1`, id).Scan(&eng, &vol, &auth, &configRaw); err != nil {
		return err
	}
	if auth == "api_key" {
		return w.Service.ClearAPIKey(ctx, id)
	}
	if eng == "custom" {
		cfg := customConfig(configRaw)
		if len(cfg.LogoutCommand) == 0 {
			return w.Service.Store.UpdateAccountHealth(ctx, id, "unknown", "signed out", nil)
		}
		cmd, env, dest := customAuxCommand(cfg.LogoutCommand, cfg), customAuxEnv(cfg), "/state"
		_, detail, _ := w.runOne(ctx, vol, cmd, env, dest, "gw-agents")
		return w.Service.Store.UpdateAccountHealth(ctx, id, "unknown", "signed out: "+detail, nil)
	}
	cmd, env, dest := healthCommand(eng, configRaw)
	if eng == "claude_code" {
		cmd = []string{"claude", "auth", "logout"}
	} else {
		cmd = []string{"codex", "logout"}
	}
	_, detail, _ := w.runOne(ctx, vol, cmd, env, dest, "none")
	return w.Service.Store.UpdateAccountHealth(ctx, id, "unknown", "logged out: "+detail, nil)
}

type accountLock struct {
	conn *pgxpool.Conn
	id   string
}

func (w *Worker) lockAccount(ctx context.Context, id string) (*accountLock, error) {
	conn, err := w.Service.Store.DB.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	var ok bool
	if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0))`, id).Scan(&ok); err != nil {
		conn.Release()
		return nil, err
	}
	if !ok {
		conn.Release()
		return nil, errors.New("account already has a login or check in progress")
	}
	return &accountLock{conn: conn, id: id}, nil
}
func (l *accountLock) Release() {
	if l == nil {
		return
	}
	_, _ = l.conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtextextended($1,0))`, l.id)
	l.conn.Release()
}

func (w *Worker) recover(ctx context.Context) error {
	return w.RecoverExpired(ctx)
}

// RecoverExpired expires only login sessions whose lease expired or that have no
// owner worker (legacy rows). Active sessions held by another live worker are untouched.
func (w *Worker) RecoverExpired(ctx context.Context) error {
	tx, err := w.Service.Store.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx,
		`SELECT id, COALESCE(container_id,'')
		 FROM login_sessions
		 WHERE status IN ('pending','waiting_for_user')
		   AND (lease_until < now() OR (lease_until IS NULL AND owner_worker = ''))
		 FOR UPDATE SKIP LOCKED`)
	if err != nil {
		return err
	}
	type old struct{ id, cid string }
	var items []old
	for rows.Next() {
		var x old
		if err = rows.Scan(&x.id, &x.cid); err != nil {
			rows.Close()
			return err
		}
		items = append(items, x)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, x := range items {
		if x.cid != "" {
			_ = w.Docker.ContainerStop(ctx, x.cid, container.StopOptions{})
			_ = w.Docker.ContainerRemove(ctx, x.cid, container.RemoveOptions{Force: true})
		}
		if _, err = tx.Exec(ctx,
			`UPDATE login_sessions
			 SET status='expired', finished_at=now(), owner_worker='', lease_until=NULL, container_id=NULL
			 WHERE id=$1 AND status IN ('pending','waiting_for_user')`, x.id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (w *Worker) refreshEngines(ctx context.Context) error {
	for _, e := range []struct{ name, bin string }{{"codex", "codex"}, {"claude_code", "claude"}, {"agy", "agy"}} {
		installed, version := w.version(ctx, e.bin)
		_, err := w.Service.Store.DB.Exec(ctx, `INSERT INTO engine_versions(engine,installed,version,checked_at) VALUES($1,$2,$3,now()) ON CONFLICT(engine) DO UPDATE SET installed=EXCLUDED.installed,version=EXCLUDED.version,checked_at=now()`, e.name, installed, version)
		if err != nil {
			return err
		}
	}
	return nil
}
func (w *Worker) version(ctx context.Context, bin string) (bool, string) {
	c, err := w.Docker.ContainerCreate(ctx, &container.Config{Image: w.Image, Cmd: []string{bin, "--version"}, User: "1000:1000", AttachStdout: true, AttachStderr: true}, loginHostConfig(nil, "none", false), nil, nil, "")
	if err != nil {
		return false, ""
	}
	defer w.Docker.ContainerRemove(context.Background(), c.ID, container.RemoveOptions{Force: true})
	a, err := w.Docker.ContainerAttach(ctx, c.ID, container.AttachOptions{Stream: true, Stdout: true, Stderr: true})
	if err != nil {
		return false, ""
	}
	defer a.Close()
	if w.Docker.ContainerStart(ctx, c.ID, container.StartOptions{}) != nil {
		return false, ""
	}
	var b bytes.Buffer
	done := make(chan struct{})
	go func() { _, _ = stdcopy.StdCopy(&b, &b, a.Reader); close(done) }()
	wait, errs := w.Docker.ContainerWait(ctx, c.ID, container.WaitConditionNotRunning)
	select {
	case r := <-wait:
		<-done
		if r.Error != nil || r.StatusCode != 0 {
			return false, ""
		}
		return true, strings.TrimSpace(b.String())
	case <-errs:
		return false, ""
	case <-ctx.Done():
		return false, ""
	}
}

func loginHostConfig(mounts []mount.Mount, network string, prepare bool) *container.HostConfig {
	memory := int64(2 << 30)
	if n, err := strconv.ParseInt(os.Getenv("GW_TASK_MEMORY"), 10, 64); err == nil && n > 0 {
		memory = n
	}
	host := &container.HostConfig{ReadonlyRootfs: true, SecurityOpt: []string{"no-new-privileges:true"}, Resources: container.Resources{Memory: memory, PidsLimit: loginInt64(loginPidsLimit())}, NetworkMode: container.NetworkMode(network), CapDrop: []string{"ALL"}, LogConfig: container.LogConfig{Type: "none"}, Tmpfs: map[string]string{"/tmp": "rw,noexec,nosuid,nodev,size=67108864"}, Mounts: mounts}
	if prepare {
		host.CapAdd = []string{"CHOWN", "DAC_READ_SEARCH"}
	}
	return host
}
func loginInt64(v int64) *int64 { return &v }

// loginPidsLimit leaves room for Node-based CLIs (Codex and Claude create far more threads than
// a small shell utility). The previous 64 was hit immediately and the login process could not fork.
func loginPidsLimit() int64 {
	raw := strings.TrimSpace(os.Getenv("GW_LOGIN_PIDS_LIMIT"))
	if raw == "" {
		return 512
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 64 {
		return 512
	}
	if n > 100000 {
		return 100000
	}
	return n
}
func (w *Worker) processRefresh(ctx context.Context) error {
	var requested bool
	if err := w.Service.Store.DB.QueryRow(ctx, `SELECT requested FROM engine_refresh WHERE id=1`).Scan(&requested); err != nil {
		return err
	}
	if !requested {
		return nil
	}
	if err := w.refreshEngines(ctx); err != nil {
		return err
	}
	_, err := w.Service.Store.DB.Exec(ctx, `UPDATE engine_refresh SET requested=false,refreshed_at=now() WHERE id=1`)
	return err
}
func (s *Service) QueueEngineRefresh(ctx context.Context) error {
	_, err := s.Store.DB.Exec(ctx, `UPDATE engine_refresh SET requested=true WHERE id=1`)
	return err
}

// catalogCopyScript copies only the sign-in files the catalog command needs (regular files, never
// links) into the throwaway volume and hands them to the agent user.
func catalogCopyScript(engine string) string {
	files := "auth.json"
	if engine == "agy" {
		files = ".gemini/antigravity-cli/settings.json .local/share/keyrings"
	}
	return fmt.Sprintf(`for f in %s; do find "/source/$f" -type f 2>/dev/null | while read -r p; do d="/copy/${p#/source/}"; mkdir -p "$(dirname "$d")"; cp -P "$p" "$d"; done; done; chown -R 1000:1000 /copy`, files)
}
