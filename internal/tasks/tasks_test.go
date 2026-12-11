package tasks_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	dockertypes "github.com/docker/docker/api/types"
	containertypes "github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/client"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/varaprasadreddy9676/ai-gateway/internal/api"
	filedata "github.com/varaprasadreddy9676/ai-gateway/internal/files"
	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
	"github.com/varaprasadreddy9676/ai-gateway/internal/sessions"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
	"github.com/varaprasadreddy9676/ai-gateway/internal/tasks"
)

var testDB *pgxpool.Pool
var dockerClient *client.Client
var producer *river.Client[pgx.Tx]
var testContainer string
var appServer http.Handler

const appKey = "gwk_test-task-api-key"

func TestMain(m *testing.M) {
	ctx := context.Background()
	if _, err := exec.LookPath("docker"); err != nil {
		fmt.Fprintln(os.Stderr, "SKIP task integration tests: Docker is not installed")
		os.Exit(0)
	}
	if out, err := exec.Command("docker", "build", "-t", "gw-fakecli:test", "../../test/fakecli").CombinedOutput(); err != nil {
		fmt.Fprintln(os.Stderr, "SKIP task integration tests: fake CLI image build failed:", string(out))
		os.Exit(0)
	}
	portListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "SKIP task integration tests: cannot reserve postgres port:", err)
		os.Exit(0)
	}
	port := portListener.Addr().(*net.TCPAddr).Port
	_ = portListener.Close()
	out, err := exec.Command("docker", "run", "-d", "--rm", "-e", "POSTGRES_PASSWORD=gw", "-e", "POSTGRES_USER=gw", "-e", "POSTGRES_DB=gw", "-p", fmt.Sprintf("127.0.0.1:%d:5432", port), "postgres:17").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "SKIP task integration tests: PostgreSQL container could not start:", err)
		os.Exit(0)
	}
	testContainer = strings.TrimSpace(string(out))
	dsn := fmt.Sprintf("postgres://gw:gw@127.0.0.1:%d/gw?sslmode=disable", port)
	for i := 0; i < 60; i++ {
		testDB, err = pgxpool.New(ctx, dsn)
		if err == nil && testDB.Ping(ctx) == nil {
			break
		}
		if testDB != nil {
			testDB.Close()
		}
		time.Sleep(time.Second)
	}
	if testDB == nil || testDB.Ping(ctx) != nil {
		fmt.Fprintln(os.Stderr, "SKIP task integration tests: PostgreSQL 17 did not become ready")
		os.Exit(0)
	}
	s := &store.Store{DB: testDB, DSN: dsn}
	if err = s.Migrate(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "task database migrations failed:", err)
		_ = exec.Command("docker", "rm", "-f", testContainer).Run()
		os.Exit(1)
	}
	if err = tasks.MigrateRiver(ctx, testDB); err != nil {
		fmt.Fprintln(os.Stderr, "River migrations failed:", err)
		_ = exec.Command("docker", "rm", "-f", testContainer).Run()
		os.Exit(1)
	}
	dockerClient, err = client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	producer, err = tasks.NewProducer(testDB)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_, _ = testDB.Exec(ctx, "INSERT INTO applications(id,name) VALUES('test-app','test app')")
	sum := sha256.Sum256([]byte(appKey))
	_, _ = testDB.Exec(ctx, "INSERT INTO app_keys(id,application_id,prefix,key_hash) VALUES('test-key','test-app',$2, $1)", sum[:], appKey[:12])
	appServer = (&api.Server{Store: s, AdminToken: "", River: producer, Sessions: sessions.New(testDB, dockerClient)}).Handler()
	os.Setenv("GW_RUNNER_IMAGE", "gw-fakecli:test")
	os.Setenv("GW_RUNNER_NETWORK", "none")
	os.Setenv("GW_AGENT_NETWORK", "none")
	masterKey := make([]byte, 32)
	if _, err := rand.Read(masterKey); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	masterKeyPath := filepath.Join(os.TempDir(), fmt.Sprintf("gw-test-master-key-%d", os.Getpid()))
	if err := os.WriteFile(masterKeyPath, []byte(base64.StdEncoding.EncodeToString(masterKey)), 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("GW_MASTER_KEY_FILE", masterKeyPath)
	code := m.Run()
	_ = os.Remove(masterKeyPath)
	_ = producer.Stop(context.Background())
	dockerClient.Close()
	testDB.Close()
	_ = exec.Command("docker", "rm", "-f", testContainer).Run()
	os.Exit(code)
}

type seeded struct {
	app, profile string
	key          string
	accounts     []string
}

func seed(t *testing.T, timeout int, accounts ...string) seeded {
	t.Helper()
	ctx := context.Background()
	tag := fmt.Sprintf("%d", time.Now().UnixNano())
	app := "app-" + tag
	profile := "profile-" + tag
	if _, err := testDB.Exec(ctx, "INSERT INTO applications(id,name) VALUES($1,$1)", app); err != nil {
		t.Fatal(err)
	}
	key := "gwk_" + tag
	sum := sha256.Sum256([]byte(key))
	if _, err := testDB.Exec(ctx, "INSERT INTO app_keys(id,application_id,prefix,key_hash) VALUES($1,$2,$4,$3)", "key-"+tag, app, sum[:], key[:12]); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(ctx, "INSERT INTO profiles(id,name,kind,timeout_s) VALUES($1,$1,'agent',$2)", profile, timeout); err != nil {
		t.Fatal(err)
	}
	if len(accounts) == 0 {
		accounts = []string{"account-" + tag}
	}
	for i, id := range accounts {
		if _, err := testDB.Exec(ctx, "INSERT INTO accounts(id,name,engine,auth_method,config,state_volume,max_concurrency) VALUES($1,$1,'codex','subscription','{}',$1,10)", id); err != nil {
			t.Fatal(err)
		}
		if _, err := testDB.Exec(ctx, "INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)", app, id); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if _, err := testDB.Exec(ctx, "INSERT INTO profile_targets(profile_id,position,engine,model) VALUES($1,0,'codex','fake-model')", profile); err != nil {
				t.Fatal(err)
			}
		}
	}
	return seeded{app, profile, key, accounts}
}
func submit(t *testing.T, s seeded, instructions, key string, wait int) (int, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{"instructions": instructions}})
	url := "/v1/tasks"
	if wait > 0 {
		url += fmt.Sprintf("?wait=%d", wait)
	}
	req := httptest.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	var out map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	return res.Code, out
}
func startWorker(t *testing.T) (*river.Client[pgx.Tx], *tasks.Worker, *runner.Runner) {
	t.Helper()
	r, err := runner.NewFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if r.Instance, err = tasks.InstanceID(context.Background(), testDB); err != nil {
		t.Fatal(err)
	}
	w := tasks.NewWorker(testDB, r)
	c, err := w.Client()
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = c.Stop(ctx)
		_ = r.Docker.Close()
	})
	return c, w, r
}
func waitStatus(t *testing.T, id, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var got string
		if err := testDB.QueryRow(context.Background(), "SELECT status FROM tasks WHERE id=$1", id).Scan(&got); err == nil && got == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	var got string
	var errData []byte
	_ = testDB.QueryRow(context.Background(), "SELECT status,error FROM tasks WHERE id=$1", id).Scan(&got, &errData)
	t.Fatalf("task %s status = %q, want %q, error=%s", id, got, want, errData)
}
func taskID(t *testing.T, out map[string]any) string {
	t.Helper()
	id, ok := out["id"].(string)
	if !ok || id == "" {
		t.Fatalf("response has no task id: %#v", out)
	}
	return id
}
func taskContainers(t *testing.T, d *client.Client, id string) []dockertypes.Container {
	t.Helper()
	cs, err := d.ContainerList(context.Background(), containertypes.ListOptions{All: true, Filters: filters.NewArgs(filters.Arg("label", "gw.task="+id))})
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func createTestSession(t *testing.T, s seeded) (string, string) {
	t.Helper()
	id := fmt.Sprintf("session-%d", time.Now().UnixNano())
	vol := "gw-ses-" + id
	if _, err := dockerClient.VolumeCreate(context.Background(), volume.CreateOptions{Name: vol}); err != nil {
		t.Fatal(err)
	}
	volumeCommand(t, []mount.Mount{{Type: mount.TypeVolume, Source: vol, Target: "/state"}}, []string{"sh", "-c", "mkdir -p /state && chown -R 1000:1000 /state"})
	if _, err := testDB.Exec(context.Background(), `INSERT INTO sessions(id,application_id,profile,engine,volume,last_used_at) VALUES($1,$2,$3,'',$4,now())`, id, s.app, s.profile, vol); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = testDB.Exec(context.Background(), `DELETE FROM sessions WHERE id=$1`, id)
		_ = dockerClient.VolumeRemove(context.Background(), vol, true)
	})
	return id, vol
}

func submitInSession(t *testing.T, s seeded, sessionID, instructions string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "session_id": sessionID, "input": map[string]any{"instructions": instructions}})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	var out map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	if res.Code != 200 && res.Code != 202 {
		t.Fatalf("session task submit %d: %v", res.Code, out)
	}
	return taskID(t, out)
}

func volumeCommand(t *testing.T, volumes []mount.Mount, command []string) {
	t.Helper()
	cfg := &containertypes.Config{Image: "gw-fakecli:test", Cmd: command, User: "0:0"}
	host := &containertypes.HostConfig{NetworkMode: "none", Mounts: volumes}
	c, err := dockerClient.ContainerCreate(context.Background(), cfg, host, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = dockerClient.ContainerStart(context.Background(), c.ID, containertypes.StartOptions{}); err != nil {
		t.Fatal(err)
	}
	wait, errs := dockerClient.ContainerWait(context.Background(), c.ID, containertypes.WaitConditionNotRunning)
	select {
	case err = <-errs:
	case status := <-wait:
		if status.StatusCode != 0 {
			err = fmt.Errorf("volume helper exited %d", status.StatusCode)
		}
	case <-time.After(10 * time.Second):
		err = fmt.Errorf("volume helper timed out")
	}
	if err != nil {
		logs, _ := dockerClient.ContainerLogs(context.Background(), c.ID, containertypes.LogsOptions{ShowStdout: true, ShowStderr: true})
		if logs != nil {
			b, _ := io.ReadAll(logs)
			t.Logf("volume helper logs: %s", b)
			logs.Close()
		}
	}
	_ = dockerClient.ContainerRemove(context.Background(), c.ID, containertypes.RemoveOptions{Force: true})
	if err != nil {
		t.Fatal(err)
	}
}

func TestIdempotentTaskSubmitConcurrent(t *testing.T) {
	s := seed(t, 30)
	const n = 20
	var wg sync.WaitGroup
	ids := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, out := submit(t, s, "same payload", "same-key", 0)
			if status != 200 && status != 202 {
				t.Errorf("submit status %d: %#v", status, out)
				return
			}
			if id, ok := out["id"].(string); ok {
				ids <- id
			}
		}()
	}
	wg.Wait()
	close(ids)
	unique := map[string]bool{}
	for id := range ids {
		unique[id] = true
	}
	if len(unique) != 1 {
		t.Fatalf("got %d task ids", len(unique))
	}
	var taskCount, jobCount int
	if err := testDB.QueryRow(context.Background(), "SELECT count(*) FROM tasks WHERE application_id=$1 AND idempotency_key='same-key'", s.app).Scan(&taskCount); err != nil {
		t.Fatal(err)
	}
	if err := testDB.QueryRow(context.Background(), "SELECT count(*) FROM river_job WHERE args->>'task_id'=$1 AND kind='execute_task'", uniqueID(unique)).Scan(&jobCount); err != nil {
		t.Fatal(err)
	}
	if taskCount != 1 || jobCount != 1 {
		t.Fatalf("tasks=%d jobs=%d", taskCount, jobCount)
	}
}

func TestSessionPinsAccount(t *testing.T) {
	s := seed(t, 30, "pin-a", "pin-b")
	sid, _ := createTestSession(t, s)
	_, _, _ = startWorker(t)
	id1 := submitInSession(t, s, sid, "first turn")
	waitStatus(t, id1, "succeeded", 20*time.Second)
	var pinned string
	if err := testDB.QueryRow(context.Background(), `SELECT account_id FROM sessions WHERE id=$1`, sid).Scan(&pinned); err != nil {
		t.Fatal(err)
	}
	id2 := submitInSession(t, s, sid, "second turn")
	waitStatus(t, id2, "succeeded", 20*time.Second)
	var used string
	if err := testDB.QueryRow(context.Background(), `SELECT account_id FROM tasks WHERE id=$1`, id2).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if used != pinned {
		t.Fatalf("session account changed from %s to %s", pinned, used)
	}
}

func TestSessionAccountUnavailable(t *testing.T) {
	s := seed(t, 30, "offline-a", "offline-b")
	sid, _ := createTestSession(t, s)
	_, _, _ = startWorker(t)
	id1 := submitInSession(t, s, sid, "first turn")
	waitStatus(t, id1, "succeeded", 20*time.Second)
	var pinned string
	_ = testDB.QueryRow(context.Background(), `SELECT account_id FROM sessions WHERE id=$1`, sid).Scan(&pinned)
	_, _ = testDB.Exec(context.Background(), `UPDATE accounts SET enabled=false WHERE id=$1`, pinned)
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "session_id": sid, "input": map[string]any{"instructions": "must stay pinned"}})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), "session_account_unavailable") {
		t.Fatalf("unexpected unavailable response %d: %s", res.Code, res.Body.String())
	}
}

func TestSessionTurnsSerialised(t *testing.T) {
	s := seed(t, 30)
	_, _ = testDB.Exec(context.Background(), `UPDATE accounts SET max_concurrency=1 WHERE id=$1`, s.accounts[0])
	sid, _ := createTestSession(t, s)
	_, _, _ = startWorker(t)
	id1 := submitInSession(t, s, sid, "SLEEP_2 first")
	id2 := submitInSession(t, s, sid, "second")
	waitStatus(t, id1, "succeeded", 25*time.Second)
	waitStatus(t, id2, "succeeded", 25*time.Second)
	var firstFinished, secondStarted time.Time
	if err := testDB.QueryRow(context.Background(), `SELECT finished_at FROM tasks WHERE id=$1`, id1).Scan(&firstFinished); err != nil {
		t.Fatal(err)
	}
	if err := testDB.QueryRow(context.Background(), `SELECT started_at FROM tasks WHERE id=$1`, id2).Scan(&secondStarted); err != nil {
		t.Fatal(err)
	}
	if secondStarted.Before(firstFinished) {
		t.Fatalf("second turn started before first finished: %s < %s", secondStarted, firstFinished)
	}
}

func TestResumeUsesCLISessionID(t *testing.T) {
	s := seed(t, 30)
	sid, _ := createTestSession(t, s)
	_, _, _ = startWorker(t)
	id1 := submitInSession(t, s, sid, "first turn")
	waitStatus(t, id1, "succeeded", 20*time.Second)
	var cliID string
	if err := testDB.QueryRow(context.Background(), `SELECT agent_session_id FROM sessions WHERE id=$1`, sid).Scan(&cliID); err != nil {
		t.Fatal(err)
	}
	if cliID != "fake-thread" {
		t.Fatalf("CLI session id=%q", cliID)
	}
	id2 := submitInSession(t, s, sid, "resume turn")
	waitStatus(t, id2, "succeeded", 20*time.Second)
	var raw []byte
	_ = testDB.QueryRow(context.Background(), `SELECT result FROM tasks WHERE id=$1`, id2).Scan(&raw)
	if !strings.Contains(string(raw), "exec resume") || !strings.Contains(string(raw), "fake-thread -") {
		t.Fatalf("resume command did not use CLI session id: %s", raw)
	}
}

func TestCredentialRefreshCopiedBack(t *testing.T) {
	s := seed(t, 30)
	sid, sesVol := createTestSession(t, s)
	accountVol := ""
	_ = testDB.QueryRow(context.Background(), `SELECT state_volume FROM accounts WHERE id=$1`, s.accounts[0]).Scan(&accountVol)
	volumeCommand(t, []mount.Mount{{Type: mount.TypeVolume, Source: accountVol, Target: "/state"}}, []string{"sh", "-c", "chown -R 1000:1000 /state"})
	volumeCommand(t, []mount.Mount{{Type: mount.TypeVolume, Source: accountVol, Target: "/state"}}, []string{"sh", "-c", "printf credential >/state/auth.json"})
	_, _, _ = startWorker(t)
	id := submitInSession(t, s, sid, "refresh creds")
	waitStatus(t, id, "succeeded", 20*time.Second)
	volumeCommand(t, []mount.Mount{{Type: mount.TypeVolume, Source: accountVol, Target: "/account", ReadOnly: true}, {Type: mount.TypeVolume, Source: sesVol, Target: "/session", ReadOnly: true}}, []string{"sh", "-c", "cmp /account/auth.json /session/auth.json"})
}

func TestSessionDeleteRemovesVolume(t *testing.T) {
	s := seed(t, 30)
	sid, vol := createTestSession(t, s)
	svc := sessions.New(testDB, dockerClient)
	if err := svc.Delete(context.Background(), s.app, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := dockerClient.VolumeInspect(context.Background(), vol); err == nil {
		t.Fatal("session volume still exists")
	}
}

func TestSessionAPICreateReadDelete(t *testing.T) {
	s := seed(t, 30)
	req := httptest.NewRequest(http.MethodPost, "/v1/sessions", strings.NewReader(`{"profile":"`+s.profile+`"}`))
	req.Header.Set("Authorization", "Bearer "+s.key)
	created := httptest.NewRecorder()
	appServer.ServeHTTP(created, req)
	var body map[string]string
	_ = json.Unmarshal(created.Body.Bytes(), &body)
	if created.Code != http.StatusCreated || body["id"] == "" {
		t.Fatalf("create session %d: %s", created.Code, created.Body.String())
	}
	get := httptest.NewRequest(http.MethodGet, "/v1/sessions/"+body["id"], nil)
	get.Header.Set("Authorization", "Bearer "+s.key)
	read := httptest.NewRecorder()
	appServer.ServeHTTP(read, get)
	var detail map[string]any
	_ = json.Unmarshal(read.Body.Bytes(), &detail)
	if read.Code != 200 || detail["profile"] != s.profile {
		t.Fatalf("read session %d: %s", read.Code, read.Body.String())
	}
	del := httptest.NewRequest(http.MethodDelete, "/v1/sessions/"+body["id"], nil)
	del.Header.Set("Authorization", "Bearer "+s.key)
	removed := httptest.NewRecorder()
	appServer.ServeHTTP(removed, del)
	if removed.Code != http.StatusNoContent {
		t.Fatalf("delete session %d: %s", removed.Code, removed.Body.String())
	}
}

func TestSessionVolumeCreatedByWorker(t *testing.T) {
	s := seed(t, 30)
	server := (&api.Server{Store: &store.Store{DB: testDB}, River: producer, Tasks: &api.DBSubmitter{DB: testDB, River: producer}, Sessions: sessions.New(testDB, nil)}).Handler()
	create := httptest.NewRequest(http.MethodPost, "/v1/sessions", strings.NewReader(`{"profile":"`+s.profile+`"}`))
	create.Header.Set("Authorization", "Bearer "+s.key)
	created := httptest.NewRecorder()
	server.ServeHTTP(created, create)
	var out map[string]string
	_ = json.Unmarshal(created.Body.Bytes(), &out)
	if created.Code != http.StatusCreated {
		t.Fatalf("create %d: %s", created.Code, created.Body.String())
	}
	var vol string
	_ = testDB.QueryRow(context.Background(), `SELECT volume FROM sessions WHERE id=$1`, out["id"]).Scan(&vol)
	if _, err := dockerClient.VolumeInspect(context.Background(), vol); err == nil {
		t.Fatal("API created the Docker volume instead of the worker")
	}
	_, _, _ = startWorker(t)
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "session_id": out["id"], "input": map[string]any{"instructions": "first turn"}})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	taskRes := httptest.NewRecorder()
	server.ServeHTTP(taskRes, req)
	var taskOut map[string]any
	_ = json.Unmarshal(taskRes.Body.Bytes(), &taskOut)
	id := taskID(t, taskOut)
	waitStatus(t, id, "succeeded", 20*time.Second)
	if _, err := dockerClient.VolumeInspect(context.Background(), vol); err != nil {
		t.Fatalf("worker did not create session volume: %v", err)
	}
	del := httptest.NewRequest(http.MethodDelete, "/v1/sessions/"+out["id"], nil)
	del.Header.Set("Authorization", "Bearer "+s.key)
	deleted := httptest.NewRecorder()
	server.ServeHTTP(deleted, del)
	if deleted.Code != http.StatusAccepted {
		t.Fatalf("delete status=%d body=%s", deleted.Code, deleted.Body.String())
	}
	if _, err := sessions.New(testDB, dockerClient).Cleanup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := dockerClient.VolumeInspect(context.Background(), vol); err == nil {
		t.Fatal("worker cleanup did not remove queued deletion")
	}
}

func TestSessionCleanupRemovesExpiredVolume(t *testing.T) {
	s := seed(t, 30)
	sid, vol := createTestSession(t, s)
	_, _ = testDB.Exec(context.Background(), `UPDATE sessions SET last_used_at=now()-interval '2 hours' WHERE id=$1`, sid)
	svc := sessions.New(testDB, dockerClient)
	svc.Retention = time.Hour
	count, err := svc.Cleanup(context.Background())
	if err != nil || count != 1 {
		t.Fatalf("cleanup count=%d err=%v", count, err)
	}
	if _, err = dockerClient.VolumeInspect(context.Background(), vol); err == nil {
		t.Fatal("expired session volume still exists")
	}
}

func TestSessionDeleteWithoutMaterializedVolume(t *testing.T) {
	s := seed(t, 30)
	sid := fmt.Sprintf("unmaterialized-%d", time.Now().UnixNano())
	vol := "gw-ses-" + sid
	if _, err := testDB.Exec(context.Background(), `INSERT INTO sessions(id,application_id,profile,engine,volume,last_used_at) VALUES($1,$2,$3,'',$4,now())`, sid, s.app, s.profile, vol); err != nil {
		t.Fatal(err)
	}
	apiSide := sessions.New(testDB, nil)
	if err := apiSide.Delete(context.Background(), s.app, sid); !errors.Is(err, sessions.ErrDeleteQueued) {
		t.Fatalf("delete result: %v", err)
	}
	if n, err := sessions.New(testDB, dockerClient).Cleanup(context.Background()); err != nil || n != 1 {
		t.Fatalf("cleanup count=%d err=%v", n, err)
	}
}

func TestSessionOtherAppForbidden(t *testing.T) {
	s := seed(t, 30)
	sid, _ := createTestSession(t, s)
	other := seed(t, 30)
	req := httptest.NewRequest(http.MethodGet, "/v1/sessions/"+sid, nil)
	req.Header.Set("Authorization", "Bearer "+other.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code != http.StatusNotFound {
		t.Fatalf("cross-application session status=%d body=%s", res.Code, res.Body.String())
	}
}
func uniqueID(m map[string]bool) string {
	for id := range m {
		return id
	}
	return ""
}

func TestTaskSyncWait(t *testing.T) {
	s := seed(t, 20)
	startWorker(t)
	status, out := submit(t, s, "hello sync", "", 10)
	if status != 200 {
		t.Fatalf("status=%d response=%#v", status, out)
	}
	if out["status"] != "succeeded" {
		t.Fatalf("result=%#v", out)
	}
}

func TestTaskOutputSchemaAndInlineFiles(t *testing.T) {
	t.Setenv("GW_FILES_DIR", t.TempDir())
	s := seed(t, 20)
	startWorker(t)
	body, _ := json.Marshal(map[string]any{
		"profile":       s.profile,
		"input":         map[string]any{"instructions": "structured output WRITE_OUT", "files": []map[string]string{{"name": "notes/readme.txt", "text": "fixture file"}}},
		"output_schema": map[string]any{"type": "object", "properties": map[string]any{"answer": map[string]string{"type": "string"}}, "required": []string{"answer"}},
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks?wait=10", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	id := taskID(t, response)
	var raw []byte
	if err := testDB.QueryRow(context.Background(), "SELECT result FROM tasks WHERE id=$1", id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	structured, ok := result["structured"].(map[string]any)
	if !ok || structured["answer"] == nil {
		t.Fatalf("structured result did not match schema: %#v", result)
	}
	files, ok := result["files"].([]any)
	if !ok || len(files) != 1 || files[0].(map[string]any)["name"] != "generated.txt" {
		t.Fatalf("artifact list missing: %#v", result)
	}
}

func TestTaskWithUploadedFileIDs(t *testing.T) {
	t.Setenv("GW_FILES_DIR", t.TempDir())
	s := seed(t, 20)
	fs, err := filedata.New(testDB, filedata.Config{Dir: os.Getenv("GW_FILES_DIR")})
	if err != nil {
		t.Fatal(err)
	}
	uploaded, err := fs.Save(context.Background(), s.app, "", "input", "notes.txt", "text/plain", strings.NewReader("uploaded fixture content"))
	if err != nil {
		t.Fatal(err)
	}
	startWorker(t)
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{"instructions": "READ_FILE notes.txt", "file_ids": []string{uploaded.ID}}})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks?wait=10", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "FILE_CONTENT=uploaded fixture content") {
		t.Fatalf("uploaded input was not readable, status=%d body=%s", res.Code, res.Body.String())
	}
}

func TestTaskFileIDFromOtherAppRejected(t *testing.T) {
	t.Setenv("GW_FILES_DIR", t.TempDir())
	s := seed(t, 20)
	otherApp := "other-app-" + fmt.Sprint(time.Now().UnixNano())
	if _, err := testDB.Exec(context.Background(), `INSERT INTO applications(id,name) VALUES($1,$1)`, otherApp); err != nil {
		t.Fatal(err)
	}
	fs, err := filedata.New(testDB, filedata.Config{Dir: os.Getenv("GW_FILES_DIR")})
	if err != nil {
		t.Fatal(err)
	}
	uploaded, err := fs.Save(context.Background(), otherApp, "", "input", "private.txt", "text/plain", strings.NewReader("private"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{"instructions": "read", "file_ids": []string{uploaded.ID}}})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "invalid_file") || !strings.Contains(res.Body.String(), uploaded.ID) {
		t.Fatalf("foreign file ID was not rejected: status=%d body=%s", res.Code, res.Body.String())
	}
}

func TestTaskArtifactsListedAndDownloadable(t *testing.T) {
	t.Setenv("GW_FILES_DIR", t.TempDir())
	s := seed(t, 20)
	startWorker(t)
	status, response := submit(t, s, "WRITE_OUT", "", 10)
	if status != http.StatusOK {
		t.Fatalf("task status=%d response=%v", status, response)
	}
	id := taskID(t, response)
	server := httptest.NewServer(appServer)
	defer server.Close()
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/v1/tasks/"+id+"/artifacts", nil)
	req.Header.Set("Authorization", "Bearer "+s.key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var artifacts []filedata.Metadata
	if err = json.NewDecoder(res.Body).Decode(&artifacts); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || len(artifacts) != 1 || artifacts[0].Kind != "artifact" {
		t.Fatalf("artifact list status=%d artifacts=%+v", res.StatusCode, artifacts)
	}
	req, _ = http.NewRequest(http.MethodGet, server.URL+"/v1/files/"+artifacts[0].ID+"/content", nil)
	req.Header.Set("Authorization", "Bearer "+s.key)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	content, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || string(content) != "fake artifact" {
		t.Fatalf("artifact download status=%d content=%q", res.StatusCode, content)
	}
}

func TestTaskEventsStream(t *testing.T) {
	s := seed(t, 20)
	startWorker(t)
	status, out := submit(t, s, "event stream", "", 0)
	if status != 202 {
		t.Fatal(status, out)
	}
	id := taskID(t, out)
	server := httptest.NewServer(appServer)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/tasks/"+id+"/events", nil)
	req.Header.Set("Authorization", "Bearer "+s.key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	scanner := bufio.NewScanner(res.Body)
	var body strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		body.WriteString(line + "\n")
		if strings.Contains(body.String(), "event: result") {
			cancel()
			break
		}
	}
	if err = scanner.Err(); err != nil && !strings.Contains(err.Error(), "context canceled") {
		t.Fatal(err)
	}
	if !strings.Contains(body.String(), "event: queued") || !strings.Contains(body.String(), "event: result") {
		t.Fatalf("events missing: %s", body.String())
	}
}

func TestTaskCancelRemovesContainer(t *testing.T) {
	s := seed(t, 30)
	_, _, r := startWorker(t)
	status, out := submit(t, s, "SLEEP_30", "", 0)
	if status != 202 {
		t.Fatal(status, out)
	}
	id := taskID(t, out)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(taskContainers(t, r.Docker, id)) == 0 {
		time.Sleep(50 * time.Millisecond)
	}
	req := httptest.NewRequest(http.MethodDelete, "/v1/tasks/"+id, nil)
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code != 200 {
		t.Fatalf("cancel status %d: %s", res.Code, res.Body.String())
	}
	waitStatus(t, id, "cancelled", 5*time.Second)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(taskContainers(t, r.Docker, id)) != 0 {
		time.Sleep(50 * time.Millisecond)
	}
	if cs := taskContainers(t, r.Docker, id); len(cs) != 0 {
		t.Fatalf("containers remain: %+v", cs)
	}
}

func TestTaskTimeout(t *testing.T) {
	s := seed(t, 1)
	startWorker(t)
	_, out := submit(t, s, "SLEEP_5", "", 0)
	waitStatus(t, taskID(t, out), "timed_out", 8*time.Second)
}

func TestFallbackToSecondAccountOnAuthFailure(t *testing.T) {
	s := seed(t, 30, "acct-a-"+fmt.Sprint(time.Now().UnixNano()), "acct-b-"+fmt.Sprint(time.Now().UnixNano()))
	_, err := testDB.Exec(context.Background(), "UPDATE accounts SET config=$2 WHERE id=$1", s.accounts[1], []byte(`{"fakecli_auth_failure":false}`))
	if err != nil {
		t.Fatal(err)
	}
	startWorker(t)
	_, out := submit(t, s, "FAIL_AUTH then fallback", "", 0)
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 10*time.Second)
	var account string
	if err := testDB.QueryRow(context.Background(), "SELECT account_id FROM tasks WHERE id=$1", id).Scan(&account); err != nil {
		t.Fatal(err)
	}
	if account != s.accounts[1] {
		t.Fatalf("selected %q, want second account %q", account, s.accounts[1])
	}
	var streak int
	if err := testDB.QueryRow(context.Background(), "SELECT failure_streak FROM accounts WHERE id=$1", s.accounts[0]).Scan(&streak); err != nil || streak == 0 {
		t.Fatalf("first account failure streak=%d err=%v", streak, err)
	}
}

func TestUsageRowRecorded(t *testing.T) {
	s := seed(t, 20)
	startWorker(t)
	_, out := submit(t, s, "usage row", "", 0)
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 10*time.Second)
	var count, duration int64
	var state string
	if err := testDB.QueryRow(context.Background(), "SELECT count(*),max(duration_ms),max(status) FROM requests WHERE task_id=$1", id).Scan(&count, &duration, &state); err != nil {
		t.Fatal(err)
	}
	if count != 1 || duration <= 0 || state != "succeeded" {
		t.Fatalf("requests=%d duration=%d status=%s", count, duration, state)
	}
}

func TestStaleWorkerWriteRejected(t *testing.T) {
	s := seed(t, 30)
	id := "stale-" + fmt.Sprint(time.Now().UnixNano())
	_, err := testDB.Exec(context.Background(), "INSERT INTO tasks(id,application_id,profile,status,input,attempt) VALUES($1,$2,$3,'running','{}',3)", id, s.app, s.profile)
	if err != nil {
		t.Fatal(err)
	}
	tag, err := testDB.Exec(context.Background(), "UPDATE tasks SET status='succeeded' WHERE id=$1 AND attempt=$2", id, 2)
	if err != nil {
		t.Fatal(err)
	}
	if tag.RowsAffected() != 0 {
		t.Fatalf("stale write affected %d rows", tag.RowsAffected())
	}
}

func startLabelled(t *testing.T, r *runner.Runner, task, instance string) {
	t.Helper()
	created, err := r.Docker.ContainerCreate(context.Background(), &containertypes.Config{Image: "gw-fakecli:test", Cmd: []string{"sleep", "30"}, Labels: map[string]string{"gw.task": task, "gw.attempt": "1", "gw.instance": instance}}, &containertypes.HostConfig{}, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.Docker.ContainerRemove(context.Background(), created.ID, containertypes.RemoveOptions{Force: true})
	})
	if err = r.Docker.ContainerStart(context.Background(), created.ID, containertypes.StartOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestLeftoverContainersRemovedOnStart(t *testing.T) {
	r, err := runner.NewFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Docker.Close()
	if r.Instance, err = tasks.InstanceID(context.Background(), testDB); err != nil {
		t.Fatal(err)
	}
	ours := "leftover-" + fmt.Sprint(time.Now().UnixNano())
	theirs := "other-gateway-" + fmt.Sprint(time.Now().UnixNano())
	startLabelled(t, r, ours, r.Instance)
	startLabelled(t, r, theirs, "another-gateway-instance")
	if err = tasks.RemoveOrphans(context.Background(), testDB, r); err != nil {
		t.Fatal(err)
	}
	if cs := taskContainers(t, r.Docker, ours); len(cs) != 0 {
		t.Fatalf("leftover remains: %+v", cs)
	}
	if cs := taskContainers(t, r.Docker, theirs); len(cs) != 1 {
		t.Fatalf("another gateway's container was removed: %+v", cs)
	}
}

func TestSandboxHardening(t *testing.T) {
	s := seed(t, 30)
	_, _, r := startWorker(t)
	_, out := submit(t, s, "SLEEP_3", "", 0)
	id := taskID(t, out)
	deadline := time.Now().Add(5 * time.Second)
	var cs []dockertypes.Container
	for time.Now().Before(deadline) {
		cs = taskContainers(t, r.Docker, id)
		if len(cs) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(cs) == 0 {
		t.Fatal("runner container not observed")
	}
	inspect, err := r.Docker.ContainerInspect(context.Background(), cs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	host := inspect.HostConfig
	if !host.ReadonlyRootfs || host.NetworkMode != "none" || host.Resources.PidsLimit == nil || *host.Resources.PidsLimit != 1024 || host.Resources.Memory <= 0 || host.Resources.NanoCPUs <= 0 {
		t.Fatalf("host hardening: %+v", host)
	}
	if !contains(host.CapDrop, "ALL") || !contains(host.SecurityOpt, "no-new-privileges:true") || host.Tmpfs["/tmp"] == "" {
		t.Fatalf("security settings missing: %+v", host)
	}
	if inspect.Config.User != "1000:1000" {
		t.Fatalf("container user %s", inspect.Config.User)
	}
	workspaceRO, outMount, stateVolume := false, false, false
	for _, m := range host.Mounts {
		if m.Target == "/workspace" {
			workspaceRO = m.ReadOnly
		}
		if m.Target == "/out" {
			outMount = true
		}
		if m.Type == "volume" && strings.Contains(m.Target, ".codex") {
			stateVolume = true
		}
	}
	if !workspaceRO || !outMount || !stateVolume {
		t.Fatalf("mounts do not meet sandbox contract: %+v", host.Mounts)
	}
	waitStatus(t, id, "succeeded", 10*time.Second)
}
func contains(a []string, w string) bool {
	for _, v := range a {
		if v == w {
			return true
		}
	}
	return false
}

func TestIdempotentTaskBodyConflict(t *testing.T) {
	s := seed(t, 30)
	if status, _ := submit(t, s, "one", "conflict-key", 0); status != 202 {
		t.Fatal(status)
	}
	if status, out := submit(t, s, "two", "conflict-key", 0); status != 409 {
		t.Fatalf("status=%d response=%#v", status, out)
	}
}

func TestTaskCancelQueued(t *testing.T) {
	s := seed(t, 30)
	_, out := submit(t, s, "queued only", "", 0)
	id := taskID(t, out)
	req := httptest.NewRequest(http.MethodDelete, "/v1/tasks/"+id, nil)
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code != 200 {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
	waitStatus(t, id, "cancelled", time.Second)
}

func TestTaskSyncWaitReturnsAcceptedAtDeadline(t *testing.T) {
	s := seed(t, 30)
	status, out := submit(t, s, "no worker", "", 1)
	if status != 202 || out["status"] != "queued" {
		t.Fatalf("status=%d output=%#v", status, out)
	}
}

func TestTaskEventLastEventID(t *testing.T) {
	s := seed(t, 30)
	_, out := submit(t, s, "queued", "", 0)
	id := taskID(t, out)
	var last int64
	if err := testDB.QueryRow(context.Background(), "INSERT INTO task_events(task_id,type,data) VALUES($1,'ignored','{}') RETURNING id", id).Scan(&last); err != nil {
		t.Fatal(err)
	}
	_, _ = testDB.Exec(context.Background(), "INSERT INTO task_events(task_id,type,data) VALUES($1,'resume','{}')", id)
	req := httptest.NewRequest(http.MethodGet, "/v1/tasks/"+id+"/events", nil)
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Last-Event-ID", fmt.Sprint(last))
	ctx, cancel := context.WithTimeout(req.Context(), 650*time.Millisecond)
	defer cancel()
	req = req.WithContext(ctx)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if strings.Contains(res.Body.String(), "event: ignored") || !strings.Contains(res.Body.String(), "event: resume") {
		t.Fatalf("Last-Event-ID not honored: %s", res.Body.String())
	}
}

func submitWorkspaceTask(t *testing.T, s seeded, instructions, workspace, idempotencyKey, sessionID string, wait int, extra map[string]any) (int, map[string]any) {
	t.Helper()
	input := map[string]any{"instructions": instructions}
	if workspace != "" {
		input["workspace"] = workspace
	}
	for k, v := range extra {
		input[k] = v
	}
	payload := map[string]any{"profile": s.profile, "input": input}
	if sessionID != "" {
		payload["session_id"] = sessionID
	}
	body, _ := json.Marshal(payload)
	url := "/v1/tasks"
	if wait > 0 {
		url += fmt.Sprintf("?wait=%d", wait)
	}
	req := httptest.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	var out map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	return res.Code, out
}

func TestWorkspaceMustBeInsideRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	t.Setenv("GW_WORKSPACE_ROOT", root)
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("not a dir"), 0644); err != nil {
		t.Fatal(err)
	}
	escape := filepath.Join(root, "escape")
	if err := os.Symlink(outside, escape); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	s := seed(t, 20)
	if _, err := testDB.Exec(context.Background(), `UPDATE applications SET allow_workspaces=true WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"..", "../outside", "a/../repo", repo, "/etc", "escape", "file.txt", "."} {
		code, out := submitWorkspaceTask(t, s, "check", bad, "", "", 0, nil)
		errObj, _ := out["error"].(map[string]any)
		if code != http.StatusBadRequest || errObj["type"] != "invalid_workspace" {
			t.Fatalf("workspace %q: status=%d body=%v", bad, code, out)
		}
	}
	// Worker/runner also re-validates right before starting the container.
	r, err := runner.NewFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Docker.Close()
	if _, err = r.Run(context.Background(), runner.Request{Engine: "codex", Model: "fake", Instructions: "hi", Workspace: "escape"}, nil); !errors.Is(err, runner.ErrInvalidWorkspace) {
		t.Fatalf("runner re-validation err=%v, want ErrInvalidWorkspace", err)
	}
}

func TestWorkspaceRequiresAppPermission(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	otherRepo := filepath.Join(root, "repo2")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(otherRepo, 0755); err != nil {
		t.Fatal(err)
	}
	s := seed(t, 20)

	// Feature disabled when GW_WORKSPACE_ROOT is empty, even if app allows workspaces.
	t.Setenv("GW_WORKSPACE_ROOT", "")
	if _, err := testDB.Exec(context.Background(), `UPDATE applications SET allow_workspaces=true WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	code, out := submitWorkspaceTask(t, s, "read", "repo", "", "", 0, nil)
	errObj, _ := out["error"].(map[string]any)
	if code != http.StatusForbidden || errObj["type"] != "workspace_not_allowed" {
		t.Fatalf("feature off status=%d body=%v", code, out)
	}

	// Feature enabled, but application permission is false.
	t.Setenv("GW_WORKSPACE_ROOT", root)
	if _, err := testDB.Exec(context.Background(), `UPDATE applications SET allow_workspaces=false WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	code, out = submitWorkspaceTask(t, s, "read", "repo", "", "", 0, nil)
	errObj, _ = out["error"].(map[string]any)
	if code != http.StatusForbidden || errObj["type"] != "workspace_not_allowed" {
		t.Fatalf("unpermitted app status=%d body=%v", code, out)
	}

	// Enable permission and verify idempotency includes input.workspace.
	if _, err := testDB.Exec(context.Background(), `UPDATE applications SET allow_workspaces=true WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	code, first := submitWorkspaceTask(t, s, "read", "repo", "ws-idem-key", "", 0, nil)
	if code != http.StatusAccepted {
		t.Fatalf("permitted submit status=%d body=%v", code, first)
	}
	code, replay := submitWorkspaceTask(t, s, "read", "repo", "ws-idem-key", "", 0, nil)
	if code != http.StatusOK || replay["id"] != first["id"] {
		t.Fatalf("idempotent replay status=%d body=%v", code, replay)
	}
	code, conflict := submitWorkspaceTask(t, s, "read", "repo2", "ws-idem-key", "", 0, nil)
	errObj, _ = conflict["error"].(map[string]any)
	if code != http.StatusConflict || errObj["type"] != "idempotency_conflict" {
		t.Fatalf("idempotency conflict status=%d body=%v", code, conflict)
	}
}

func TestTaskReadsMountedWorkspace(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GW_WORKSPACE_ROOT", root)
	t.Setenv("GW_FILES_DIR", t.TempDir())
	repo := filepath.Join(root, "checkout")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(repo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("checkout-secret-marker"), 0644); err != nil {
		t.Fatal(err)
	}

	s := seed(t, 20)
	if _, err := testDB.Exec(context.Background(), `UPDATE applications SET allow_workspaces=true WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	startWorker(t)

	// One-off task: reads checkout file, fails to write to /workspace, uses inline file & output_schema in /inputs, writes /out.
	schema := map[string]any{"type": "object", "properties": map[string]any{"answer": map[string]string{"type": "string"}}, "required": []string{"answer"}}
	body, _ := json.Marshal(map[string]any{
		"profile":       s.profile,
		"input":         map[string]any{"instructions": "READ_FILE README.md WRITE_WORKSPACE WRITE_OUT", "workspace": "checkout", "files": []map[string]string{{"name": "note.txt", "text": "inline"}}},
		"output_schema": schema,
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks?wait=20", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	result, _ := out["result"].(map[string]any)
	text, _ := result["text"].(string)
	if !strings.Contains(text, "FILE_CONTENT=checkout-secret-marker") {
		t.Fatalf("did not read mounted workspace file: %s", text)
	}
	if !strings.Contains(text, "WORKSPACE_WRITE=err:") || strings.Contains(text, "WORKSPACE_WRITE=ok") {
		t.Fatalf("container was able to write to mounted workspace: %s", text)
	}
	if result["structured"] == nil {
		t.Fatalf("structured output missing when workspace mounted: %v", result)
	}
	if _, err := os.Stat(filepath.Join(repo, ".gw-write-probe")); !os.IsNotExist(err) {
		t.Fatalf("probe file created on host checkout: err=%v", err)
	}

	// Session turn also supports input.workspace.
	sid, _ := createTestSession(t, s)
	code, turnOut := submitWorkspaceTask(t, s, "READ_FILE README.md", "checkout", "", sid, 20, nil)
	if code != http.StatusOK {
		t.Fatalf("session turn status=%d body=%v", code, turnOut)
	}
	turnResult, _ := turnOut["result"].(map[string]any)
	turnText, _ := turnResult["text"].(string)
	if !strings.Contains(turnText, "FILE_CONTENT=checkout-secret-marker") {
		t.Fatalf("session turn did not read mounted workspace: %s", turnText)
	}
}
