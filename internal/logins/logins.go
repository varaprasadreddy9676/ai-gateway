package logins

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/varaprasadreddy9676/ai-gateway/internal/secrets"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

const sessionLimit = 15 * time.Minute

type Session struct {
	ID              string     `json:"id"`
	AccountID       string     `json:"account_id"`
	Status          string     `json:"status"`
	VerificationURL *string    `json:"verification_url"`
	UserCode        *string    `json:"user_code"`
	Output          string     `json:"output"`
	CreatedAt       time.Time  `json:"created_at"`
	FinishedAt      *time.Time `json:"finished_at"`
}

type Service struct {
	Store          *store.Store
	Docker         *client.Client
	Image          string
	SessionTimeout time.Duration
	key            []byte
	mu             sync.Mutex
	active         map[string]*activeSession
	prepared       map[string]bool
}
type activeSession struct {
	conn        *accountLock
	attach      types.HijackedResponse
	cancel      context.CancelFunc
	containerID string
}

func New(s *store.Store) (*Service, error) {
	d, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, err
	}
	key, err := secrets.LoadKey()
	if err != nil {
		d.Close()
		return nil, err
	}
	image := strings.TrimSpace(os.Getenv("GW_RUNNER_IMAGE"))
	if image == "" {
		image = "gw-runner:dev"
	}
	return &Service{Store: s, Docker: d, Image: image, SessionTimeout: sessionLimit, key: key, active: map[string]*activeSession{}, prepared: map[string]bool{}}, nil
}

var tokenRE = regexp.MustCompile(`(?i)(Bearer\s+)[A-Za-z0-9._~+/-]+=*|\bsk-[A-Za-z0-9_-]{8,}|\b[A-Za-z0-9_-]{24,}\.[A-Za-z0-9_-]{12,}\.[A-Za-z0-9_-]{12,}|\b[A-Za-z0-9+/]{48,}={0,2}`)
var loginURLRE = regexp.MustCompile(`https://[^\s"'<>]+`)

func Redact(s string) string {
	return tokenRE.ReplaceAllStringFunc(s, func(v string) string {
		if strings.HasPrefix(strings.ToLower(v), "bearer ") {
			return "Bearer [REDACTED]"
		}
		return "[REDACTED]"
	})
}

func (s *Service) Start(ctx context.Context, accountID string) (Session, error) {
	a, err := s.account(ctx, accountID)
	if err != nil {
		return Session{}, err
	}
	if a.AuthMethod != "subscription" || (a.Engine != "codex" && a.Engine != "claude_code") {
		return Session{}, errors.New("subscription login is not supported for this account")
	}
	lock, err := s.lock(ctx, accountID)
	if err != nil {
		return Session{}, err
	}
	if err = s.prepareVolume(ctx, a); err != nil {
		lock.Release()
		return Session{}, err
	}
	sid := randomID()
	err = s.Store.CreateLoginSession(ctx, sid, accountID)
	if err != nil {
		lock.Release()
		return Session{}, err
	}
	cmd, env := loginCommand(a.Engine)
	cont, err := s.createContainer(ctx, a, cmd, env, true)
	if err != nil {
		s.finish(ctx, sid, "failed", "")
		lock.Release()
		return Session{}, err
	}
	attach, err := s.Docker.ContainerAttach(ctx, cont.ID, container.AttachOptions{Stream: true, Stdin: true, Stdout: true, Stderr: true})
	if err != nil {
		_ = s.Docker.ContainerRemove(context.Background(), cont.ID, container.RemoveOptions{Force: true})
		s.finish(ctx, sid, "failed", "")
		lock.Release()
		return Session{}, err
	}
	if err = s.Docker.ContainerStart(ctx, cont.ID, container.StartOptions{}); err != nil {
		attach.Close()
		_ = s.Docker.ContainerRemove(context.Background(), cont.ID, container.RemoveOptions{Force: true})
		s.finish(ctx, sid, "failed", "")
		lock.Release()
		return Session{}, err
	}
	timeout := s.SessionTimeout
	if timeout <= 0 {
		timeout = sessionLimit
	}
	runCtx, cancel := context.WithTimeout(context.Background(), timeout)
	as := &activeSession{conn: lock, attach: attach, cancel: cancel, containerID: cont.ID}
	s.mu.Lock()
	s.active[sid] = as
	s.mu.Unlock()
	_, _ = s.Store.DB.Exec(ctx, `UPDATE login_sessions SET container_id=$2 WHERE id=$1`, sid, cont.ID)
	go s.monitor(runCtx, sid, accountID, a.Engine, cont.ID, attach, lock)
	return s.Get(ctx, sid)
}

func loginCommand(engine string) ([]string, []string) {
	if engine == "codex" {
		return []string{"codex", "login", "--device-auth"}, []string{"CODEX_HOME=/home/agent/.codex", "CODEX_CLI_AUTH_CREDENTIALS_STORE=file"}
	}
	return []string{"claude", "auth", "login"}, []string{"CLAUDE_CONFIG_DIR=/home/agent/.claude"}
}

func (s *Service) createContainer(ctx context.Context, a account, cmd, env []string, stdin bool) (container.CreateResponse, error) {
	dest := "/home/agent/.codex"
	if a.Engine == "claude_code" {
		dest = "/home/agent/.claude"
	}
	return s.Docker.ContainerCreate(ctx, &container.Config{Image: s.Image, Cmd: cmd, Env: env, User: "1000:1000", OpenStdin: stdin, AttachStdin: stdin, AttachStdout: true, AttachStderr: true, Tty: stdin}, &container.HostConfig{CapDrop: []string{"ALL"}, NetworkMode: "bridge", LogConfig: container.LogConfig{Type: "none"}, Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: a.StateVolume, Target: dest}}}, nil, nil, "")
}

// prepareVolume gives the non-root CLI user ownership even when the engine
// creates a fresh named volume whose initial owner would otherwise be root.
func (s *Service) prepareVolume(ctx context.Context, a account) error {
	s.mu.Lock()
	if s.prepared[a.ID] {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	cont, err := s.Docker.ContainerCreate(ctx, &container.Config{Image: s.Image, Cmd: []string{"sh", "-c", "mkdir -p /state && chown -R 1000:1000 /state"}, User: "0:0"}, &container.HostConfig{CapDrop: []string{"ALL"}, CapAdd: []string{"CHOWN"}, NetworkMode: "none", LogConfig: container.LogConfig{Type: "none"}, Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: a.StateVolume, Target: "/state"}}}, nil, nil, "")
	if err != nil {
		return fmt.Errorf("initialize account state volume: %w", err)
	}
	defer s.Docker.ContainerRemove(context.Background(), cont.ID, container.RemoveOptions{Force: true})
	if err = s.Docker.ContainerStart(ctx, cont.ID, container.StartOptions{}); err != nil {
		return fmt.Errorf("initialize account state volume: %w", err)
	}
	wait, errs := s.Docker.ContainerWait(ctx, cont.ID, container.WaitConditionNotRunning)
	select {
	case result := <-wait:
		if result.Error != nil || result.StatusCode != 0 {
			return errors.New("could not initialize account state volume")
		}
	case <-errs:
		return errors.New("could not initialize account state volume")
	case <-ctx.Done():
		return ctx.Err()
	}
	s.mu.Lock()
	s.prepared[a.ID] = true
	s.mu.Unlock()
	return nil
}

func (s *Service) monitor(ctx context.Context, sid, accountID, engine, cid string, attach types.HijackedResponse, lock *accountLock) {
	defer lock.Release()
	defer attach.Close()
	var mu sync.Mutex
	var captured bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		reader := bufio.NewReader(attach.Reader)
		buf := make([]byte, 2048)
		for {
			n, e := reader.Read(buf)
			if n > 0 {
				part := string(buf[:n])
				mu.Lock()
				captured.WriteString(part)
				lines := strings.Split(captured.String(), "\n")
				if len(lines) > 200 {
					lines = lines[len(lines)-200:]
				}
				captured.Reset()
				_, _ = captured.WriteString(strings.Join(lines, "\n"))
				tail := Redact(captured.String())
				challenge := captured.String()
				mu.Unlock()
				s.updateOutput(sid, tail)
				s.captureChallenge(sid, challenge)
			}
			if e != nil {
				return
			}
		}
	}()
	wait, errCh := s.Docker.ContainerWait(ctx, cid, container.WaitConditionNotRunning)
	var status int64
	select {
	case r := <-wait:
		if r.Error != nil {
			status = -1
		} else {
			status = r.StatusCode
		}
	case <-errCh:
		status = -1
	case <-ctx.Done():
		status = -2
		_ = s.Docker.ContainerStop(context.Background(), cid, container.StopOptions{})
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	state := "failed"
	if status == -2 {
		state = "expired"
	} else if status == 0 {
		if ok, expires, detail := s.checkInside(context.Background(), accountID, engine); ok {
			state = "succeeded"
			_ = s.setHealth(context.Background(), accountID, "up", detail, expires)
		}
	}
	if state != "succeeded" {
		_ = s.setHealth(context.Background(), accountID, "down", "login failed", nil)
	}
	if state == "succeeded" {
		_ = s.finish(context.Background(), sid, state, "")
	} else {
		_ = s.finish(context.Background(), sid, state, "")
	}
	_ = s.Docker.ContainerRemove(context.Background(), cid, container.RemoveOptions{Force: true, RemoveVolumes: false})
	s.mu.Lock()
	delete(s.active, sid)
	s.mu.Unlock()
}

func (s *Service) captureChallenge(sid, part string) {
	lines := strings.Split(part, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if target := loginURLRE.FindString(line); target != "" {
			if u, err := url.Parse(target); err == nil && u.Scheme == "https" && u.Host != "" {
				_, _ = s.Store.DB.Exec(context.Background(), `UPDATE login_sessions SET verification_url=$2,status='waiting_for_user' WHERE id=$1 AND status IN ('pending','waiting_for_user')`, sid, target)
			}
		}
		if strings.Contains(strings.ToLower(line), "code") {
			fields := strings.Fields(line)
			if len(fields) > 0 {
				code := strings.Trim(fields[len(fields)-1], " :")
				if len(code) >= 4 && len(code) <= 16 {
					_, _ = s.Store.DB.Exec(context.Background(), `UPDATE login_sessions SET user_code=$2,status='waiting_for_user' WHERE id=$1 AND status IN ('pending','waiting_for_user')`, sid, code)
				}
			}
		}
	}
}
func (s *Service) updateOutput(id, text string) {
	_, _ = s.Store.DB.Exec(context.Background(), `UPDATE login_sessions SET output=$2 WHERE id=$1 AND status IN ('pending','waiting_for_user')`, id, Redact(text))
}
func (s *Service) finish(ctx context.Context, id, status, out string) error {
	_, err := s.Store.DB.Exec(ctx, `UPDATE login_sessions SET status=$2,output=CASE WHEN $3='' THEN output ELSE $3 END,finished_at=now() WHERE id=$1 AND status IN ('pending','waiting_for_user')`, id, status, Redact(out))
	return err
}

func (s *Service) Input(ctx context.Context, id, text string) error {
	if strings.ContainsAny(text, "\r\n") {
		return errors.New("input must be a single line")
	}
	s.mu.Lock()
	a := s.active[id]
	s.mu.Unlock()
	if a == nil {
		return errors.New("login session is not active")
	}
	if _, err := io.WriteString(a.attach.Conn, text+"\n"); err != nil {
		return err
	}
	return nil
}
func (s *Service) Get(ctx context.Context, id string) (Session, error) {
	v, err := s.Store.GetLoginSession(ctx, id)
	return Session{ID: v.ID, AccountID: v.AccountID, Status: v.Status, VerificationURL: v.VerificationURL, UserCode: v.UserCode, Output: v.Output, CreatedAt: v.CreatedAt, FinishedAt: v.FinishedAt}, err
}
func (s *Service) Cancel(ctx context.Context, id string) error {
	var cid string
	err := s.Store.DB.QueryRow(ctx, `SELECT COALESCE(container_id,'') FROM login_sessions WHERE id=$1`, id).Scan(&cid)
	if err != nil {
		return err
	}
	if err = s.finish(ctx, id, "cancelled", ""); err != nil {
		return err
	}
	s.mu.Lock()
	a := s.active[id]
	s.mu.Unlock()
	if a != nil {
		a.cancel()
		if cid != "" {
			_ = s.Docker.ContainerStop(ctx, cid, container.StopOptions{})
		}
	}
	if cid != "" {
		_ = s.Docker.ContainerRemove(ctx, cid, container.RemoveOptions{Force: true})
	}
	return nil
}

type account struct{ ID, Engine, AuthMethod, StateVolume string }

func (s *Service) account(ctx context.Context, id string) (account, error) {
	a, err := s.Store.LoginAccount(ctx, id)
	return account{ID: a.ID, Engine: a.Engine, AuthMethod: a.AuthMethod, StateVolume: a.StateVolume}, err
}
func (s *Service) lock(ctx context.Context, id string) (*accountLock, error) {
	c, err := s.Store.DB.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	var ok bool
	if err = c.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0))`, id).Scan(&ok); err != nil || !ok {
		c.Release()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("account already has a login or check in progress")
	}
	return &accountLock{conn: c, id: id}, nil
}

type accountLock struct {
	conn *pgxpool.Conn
	id   string
	once sync.Once
}

func (l *accountLock) Release() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		_, _ = l.conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtextextended($1,0))`, l.id)
		l.conn.Release()
	})
}
func randomID() string { var b [16]byte; _, _ = rand.Read(b[:]); return fmt.Sprintf("%x", b[:]) }

func (s *Service) SetAPIKey(ctx context.Context, id, key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("api_key is required")
	}
	var authMethod string
	if err := s.Store.DB.QueryRow(ctx, `SELECT auth_method FROM accounts WHERE id=$1`, id).Scan(&authMethod); err != nil {
		return err
	}
	if authMethod != "api_key" {
		return errors.New("account does not use api_key authentication")
	}
	ciphertext, err := secrets.Encrypt(s.key, id, []byte(key))
	if err != nil {
		return err
	}
	return s.Store.SetAccountSecret(ctx, id, ciphertext)
}
func (s *Service) ClearAPIKey(ctx context.Context, id string) error {
	_, err := s.Store.DB.Exec(ctx, `UPDATE accounts SET secret_enc=NULL,health='unknown',health_detail=NULL WHERE id=$1`, id)
	return err
}
func (s *Service) DecryptAPIKey(ctx context.Context, id string) ([]byte, error) {
	b, err := s.Store.AccountSecret(ctx, id)
	if err != nil {
		return nil, err
	}
	return secrets.Decrypt(s.key, id, b)
}

func (s *Service) checkInside(ctx context.Context, id, engine string) (bool, *time.Time, string) {
	a, err := s.account(ctx, id)
	if err != nil {
		return false, nil, "account not found"
	}
	cmd, env := []string{"codex", "login", "status"}, []string{"CODEX_HOME=/home/agent/.codex", "CODEX_CLI_AUTH_CREDENTIALS_STORE=file"}
	if engine == "claude_code" {
		cmd, env = []string{"claude", "auth", "status"}, []string{"CLAUDE_CONFIG_DIR=/home/agent/.claude"}
	}
	return s.runCheck(ctx, a, cmd, env)
}

func (s *Service) runCheck(ctx context.Context, a account, cmd, env []string) (bool, *time.Time, string) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := s.Docker.Ping(ctx); err != nil {
		return false, nil, "docker unavailable"
	}
	cont, err := s.createContainer(ctx, a, cmd, env, false)
	if err != nil {
		return false, nil, "could not create health container"
	}
	defer s.Docker.ContainerRemove(context.Background(), cont.ID, container.RemoveOptions{Force: true})
	attach, err := s.Docker.ContainerAttach(ctx, cont.ID, container.AttachOptions{Stream: true, Stdout: true, Stderr: true})
	if err != nil {
		return false, nil, "health output unavailable"
	}
	defer attach.Close()
	if err = s.Docker.ContainerStart(ctx, cont.ID, container.StartOptions{}); err != nil {
		return false, nil, "could not start health container"
	}
	var output bytes.Buffer
	readDone := make(chan error, 1)
	go func() { _, copyErr := stdcopy.StdCopy(&output, &output, attach.Reader); readDone <- copyErr }()
	wait, errs := s.Docker.ContainerWait(ctx, cont.ID, container.WaitConditionNotRunning)
	var exit int64
	select {
	case r := <-wait:
		if r.Error != nil {
			return false, nil, "health command failed"
		}
		exit = r.StatusCode
	case <-errs:
		return false, nil, "health command failed"
	case <-ctx.Done():
		return false, nil, "health check timed out"
	}
	if err = <-readDone; err != nil {
		return false, nil, "health output unavailable"
	}
	raw := strings.TrimSpace(output.String())
	if a.Engine == "claude_code" {
		logged, expires, e := parseClaudeStatus(raw)
		if e != nil {
			return false, nil, "invalid login status"
		}
		if !logged {
			return false, nil, "not logged in"
		}
		if expires != nil && expires.Before(time.Now()) {
			return false, expires, "login expired"
		}
		return exit == 0, expires, "authenticated"
	}
	if exit == 0 && strings.Contains(strings.ToLower(raw), "logged in") {
		return true, nil, "authenticated"
	}
	return false, nil, "not logged in"
}

func (s *Service) TestAccount(ctx context.Context, id string) error {
	a, err := s.account(ctx, id)
	if err != nil {
		return err
	}
	lock, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer lock.Release()
	if a.AuthMethod == "api_key" {
		var exists bool
		err = s.Store.DB.QueryRow(ctx, `SELECT secret_enc IS NOT NULL FROM accounts WHERE id=$1`, id).Scan(&exists)
		if err != nil {
			return err
		}
		detail := "configured"
		health := "up"
		if !exists {
			detail = "api key not configured"
			health = "down"
		}
		return s.setHealth(ctx, id, health, detail, nil)
	}
	if err = s.prepareVolume(ctx, a); err != nil {
		return err
	}
	ok, expires, detail := s.checkInside(ctx, id, a.Engine)
	health := "down"
	if ok {
		health = "up"
	}
	if detail == "not logged in" {
		detail = "login required"
	}
	return s.setHealth(ctx, id, health, detail, expires)
}

func (s *Service) CheckAll(ctx context.Context) error {
	rows, err := s.Store.DB.Query(ctx, `SELECT id FROM accounts ORDER BY id`)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if e := rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	var errs []string
	for _, id := range ids {
		if e := s.TestAccount(ctx, id); e != nil && !strings.Contains(e.Error(), "already has a login") {
			errs = append(errs, id+": "+e.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// Recover marks sessions abandoned by a previous process as expired and
// removes their containers. The advisory lock keeps a second live gateway
// instance from interrupting a session it still owns.
func (s *Service) Recover(ctx context.Context) error {
	rows, err := s.Store.DB.Query(ctx, `SELECT id,account_id,COALESCE(container_id,'') FROM login_sessions WHERE status IN ('pending','waiting_for_user') ORDER BY created_at`)
	if err != nil {
		return err
	}
	type abandoned struct{ id, accountID, containerID string }
	var sessions []abandoned
	for rows.Next() {
		var item abandoned
		if err = rows.Scan(&item.id, &item.accountID, &item.containerID); err != nil {
			rows.Close()
			return err
		}
		sessions = append(sessions, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range sessions {
		lock, lockErr := s.lock(ctx, item.accountID)
		if lockErr != nil {
			if strings.Contains(lockErr.Error(), "already has a login") {
				continue
			}
			return lockErr
		}
		if item.containerID != "" {
			_ = s.Docker.ContainerStop(ctx, item.containerID, container.StopOptions{})
			_ = s.Docker.ContainerRemove(ctx, item.containerID, container.RemoveOptions{Force: true})
		}
		if err = s.finish(ctx, item.id, "expired", ""); err != nil {
			lock.Release()
			return err
		}
		lock.Release()
	}
	return nil
}

func (s *Service) Logout(ctx context.Context, id string) error {
	a, err := s.account(ctx, id)
	if err != nil {
		return err
	}
	lock, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer lock.Release()
	if a.AuthMethod == "api_key" {
		return s.ClearAPIKey(ctx, id)
	}
	if err = s.prepareVolume(ctx, a); err != nil {
		return err
	}
	cmd, env := []string{"codex", "logout"}, []string{"CODEX_HOME=/home/agent/.codex", "CODEX_CLI_AUTH_CREDENTIALS_STORE=file"}
	if a.Engine == "claude_code" {
		cmd, env = []string{"claude", "auth", "logout"}, []string{"CLAUDE_CONFIG_DIR=/home/agent/.claude"}
	}
	if err = s.runCommand(ctx, a, cmd, env); err != nil {
		return err
	}
	return s.setHealth(ctx, id, "unknown", "logged out", nil)
}

func (s *Service) runCommand(ctx context.Context, a account, cmd, env []string) error {
	cont, err := s.createContainer(ctx, a, cmd, env, false)
	if err != nil {
		return err
	}
	defer s.Docker.ContainerRemove(context.Background(), cont.ID, container.RemoveOptions{Force: true})
	if err = s.Docker.ContainerStart(ctx, cont.ID, container.StartOptions{}); err != nil {
		return err
	}
	wait, errs := s.Docker.ContainerWait(ctx, cont.ID, container.WaitConditionNotRunning)
	select {
	case r := <-wait:
		if r.Error != nil {
			return errors.New(r.Error.Message)
		}
		if r.StatusCode != 0 {
			return errors.New("logout command failed")
		}
	case <-errs:
		return errors.New("logout command failed")
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}
func (s *Service) setHealth(ctx context.Context, id, health, detail string, expires *time.Time) error {
	return s.Store.UpdateAccountHealth(ctx, id, health, detail, expires)
}

func redactStatus(raw string) string { return Redact(raw) }
func parseClaudeStatus(raw string) (bool, *time.Time, error) {
	var v struct {
		LoggedIn       bool       `json:"loggedIn"`
		LoginExpiresAt *time.Time `json:"loginExpiresAt"`
	}
	err := json.Unmarshal([]byte(raw), &v)
	return v.LoggedIn, v.LoginExpiresAt, err
}
