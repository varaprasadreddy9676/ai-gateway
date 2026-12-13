package logins

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/client"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

func TestLoginInputsDeletedAfterUse(t *testing.T) {
	if testStore == nil {
		t.Skip("PostgreSQL unavailable")
	}
	accountID := seedAccount(t, "codex", "subscription")
	sessionID := "input-" + randomID()
	if _, err := testStore.DB.Exec(context.Background(), `INSERT INTO login_sessions(id,account_id,status) VALUES($1,$2,'waiting_for_user')`, sessionID, accountID); err != nil {
		t.Fatal(err)
	}
	if _, err := testStore.DB.Exec(context.Background(), `INSERT INTO login_inputs(session_id,text) VALUES($1,'one-time input')`, sessionID); err != nil {
		t.Fatal(err)
	}
	w := NewWorker(&Service{Store: testStore}, nil)
	var delivered bytes.Buffer
	if err := w.deliverInput(context.Background(), sessionID, &delivered); err != nil {
		t.Fatal(err)
	}
	if got := delivered.String(); got != "one-time input\n" {
		t.Fatalf("delivered input=%q", got)
	}
	var remaining int
	if err := testStore.DB.QueryRow(context.Background(), `SELECT count(*) FROM login_inputs WHERE session_id=$1`, sessionID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("login input rows remain after delivery: %d", remaining)
	}
	_, _ = testStore.DB.Exec(context.Background(), `DELETE FROM login_sessions WHERE id=$1`, sessionID)
}

func TestLoginHelperContainerHardening(t *testing.T) {
	host := loginHostConfig(nil, "none", false)
	if !host.ReadonlyRootfs || host.Resources.PidsLimit == nil || host.Resources.Memory <= 0 || host.NetworkMode != "none" {
		t.Fatalf("login helper is not bounded and isolated: %+v", host)
	}
	if !containsString(host.SecurityOpt, "no-new-privileges:true") {
		t.Fatalf("no-new-privileges missing: %v", host.SecurityOpt)
	}
	login := loginHostConfig(nil, "gw-agents", false)
	if login.NetworkMode != "gw-agents" {
		t.Fatalf("subscription login network=%s", login.NetworkMode)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

var testStore *store.Store
var dockerClient *client.Client
var dockerAvailable bool
var workers = map[*Service]*Worker{}
var createdAgentNetwork bool

func TestMain(m *testing.M) {
	ctx := context.Background()
	if _, err := exec.LookPath("docker"); err != nil {
		os.Exit(m.Run())
	}
	if out, err := exec.Command("docker", "info", "--format", "{{.ServerVersion}}").Output(); err != nil || len(out) == 0 {
		os.Exit(m.Run())
	}
	dockerAvailable = true
	if err := exec.Command("docker", "network", "inspect", "gw-agents").Run(); err != nil {
		if err = exec.Command("docker", "network", "create", "gw-agents").Run(); err != nil {
			dockerAvailable = false
			os.Exit(m.Run())
		}
		createdAgentNetwork = true
	}
	build := exec.Command("docker", "build", "-t", "gw-fakelogin:test", "../../test/fakelogin")
	build.Env = append(os.Environ(), "DOCKER_BUILDKIT=0")
	if err := build.Run(); err != nil {
		dockerAvailable = false
		os.Exit(m.Run())
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		dockerAvailable = false
		os.Exit(m.Run())
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	out, err := exec.Command("docker", "run", "-d", "--rm", "-e", "POSTGRES_PASSWORD=gw", "-e", "POSTGRES_USER=gw", "-e", "POSTGRES_DB=gw", "-p", fmt.Sprintf("127.0.0.1:%d:5432", port), "postgres:17").Output()
	if err != nil {
		dockerAvailable = false
		os.Exit(m.Run())
	}
	pg := strings.TrimSpace(string(out))
	dsn := fmt.Sprintf("postgres://gw:gw@127.0.0.1:%d/gw?sslmode=disable", port)
	for i := 0; i < 60; i++ {
		testStore, err = store.Open(ctx, dsn)
		if err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if testStore == nil {
		_ = exec.Command("docker", "rm", "-f", pg).Run()
		dockerAvailable = false
		os.Exit(m.Run())
	}
	if err = testStore.Migrate(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
	dockerClient, err = client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		os.Exit(1)
	}
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	keyPath := filepath.Join(os.TempDir(), fmt.Sprintf("gw-key-%d", os.Getpid()))
	_ = os.WriteFile(keyPath, []byte(key), 0600)
	_ = os.Setenv("GW_MASTER_KEY_FILE", keyPath)
	code := m.Run()
	dockerClient.Close()
	testStore.Close()
	_ = exec.Command("docker", "rm", "-f", pg).Run()
	if createdAgentNetwork {
		_ = exec.Command("docker", "network", "rm", "gw-agents").Run()
	}
	_ = os.Remove(keyPath)
	os.Exit(code)
}

func service(t *testing.T) *Service {
	t.Helper()
	if !dockerAvailable || testStore == nil {
		t.Skip("Docker daemon or PostgreSQL unavailable")
	}
	s, err := New(testStore)
	if err != nil {
		t.Fatal(err)
	}
	w := NewWorker(s, dockerClient)
	w.Image = "gw-fakelogin:test"
	w.SessionTimeout = 5 * time.Second
	workers[s] = w
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = w.Run(ctx) }()
	t.Cleanup(cancel)
	return s
}
func seedAccount(t *testing.T, engine, method string) string {
	t.Helper()
	id := "login-" + randomID()
	vol := "gw-test-" + id
	_, err := testStore.DB.Exec(context.Background(), `INSERT INTO accounts(id,name,engine,auth_method,state_volume) VALUES($1,$1,$2,$3,$4)`, id, engine, method, vol)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = testStore.DB.Exec(context.Background(), `DELETE FROM accounts WHERE id=$1`, id)
		_ = exec.Command("docker", "volume", "rm", "-f", vol).Run()
	})
	return id
}
func waitStatus(t *testing.T, s *Service, sid, want string) Session {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		v, err := s.Get(context.Background(), sid)
		if err == nil && (v.Status == want || v.Status == "failed") {
			if v.Status != want {
				t.Fatalf("session status=%s output=%s", v.Status, v.Output)
			}
			return v
		}
		time.Sleep(50 * time.Millisecond)
	}
	v, _ := s.Get(context.Background(), sid)
	t.Fatalf("timed out waiting for %s: %+v", want, v)
	return Session{}
}

func TestCodexDeviceLoginFlow(t *testing.T) {
	s := service(t)
	id := seedAccount(t, "codex", "subscription")
	v, err := s.Start(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	v = waitStatus(t, s, v.ID, "waiting_for_user")
	if v.VerificationURL == nil || v.UserCode == nil {
		t.Fatalf("missing challenge: %+v", v)
	}
	if err = s.Input(context.Background(), v.ID, "approve-codex"); err != nil {
		t.Fatal(err)
	}
	v = waitStatus(t, s, v.ID, "succeeded")
	if strings.Contains(v.Output, "sk-abcdefghijklmnopqrstuvwxyz123456") || !strings.Contains(v.Output, "[REDACTED]") {
		t.Fatalf("login output was not redacted: %s", v.Output)
	}
}

func TestLoginRunsInWorker(t *testing.T) {
	s := service(t)
	id := seedAccount(t, "codex", "subscription")
	v, err := s.Start(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != "requested" {
		t.Fatalf("API started container or returned status %q", v.Status)
	}
	var cid *string
	if err = testStore.DB.QueryRow(context.Background(), `SELECT container_id FROM login_sessions WHERE id=$1`, v.ID).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	if cid != nil {
		t.Fatalf("API assigned container %q", *cid)
	}
	waitStatus(t, s, v.ID, "waiting_for_user")
}
func TestClaudePasteCodeFlow(t *testing.T) {
	s := service(t)
	id := seedAccount(t, "claude_code", "subscription")
	v, err := s.Start(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	v = waitStatus(t, s, v.ID, "waiting_for_user")
	if v.VerificationURL == nil {
		t.Fatalf("Claude login URL not captured: %+v", v)
	}
	if err = s.Input(context.Background(), v.ID, "paste-code-123"); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, s, v.ID, "succeeded")
	var expiry *time.Time
	if err = testStore.DB.QueryRow(context.Background(), `SELECT login_expires_at FROM accounts WHERE id=$1`, id).Scan(&expiry); err != nil || expiry == nil {
		t.Fatalf("expiry=%v err=%v", expiry, err)
	}
}
func TestLoginCancelRemovesContainer(t *testing.T) {
	s := service(t)
	id := seedAccount(t, "codex", "subscription")
	v, err := s.Start(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, s, v.ID, "waiting_for_user")
	var cid string
	_ = testStore.DB.QueryRow(context.Background(), `SELECT container_id FROM login_sessions WHERE id=$1`, v.ID).Scan(&cid)
	if err = s.Cancel(context.Background(), v.ID); err != nil {
		t.Fatal(err)
	}
	v = waitStatus(t, s, v.ID, "cancelled")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err = dockerClient.ContainerInspect(context.Background(), cid); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("container still exists")
}
func TestLoginTimeoutExpires(t *testing.T) {
	s := service(t)
	workers[s].SessionTimeout = 450 * time.Millisecond
	id := seedAccount(t, "codex", "subscription")
	v, err := s.Start(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, s, v.ID, "expired")
}

func TestLoginRecoveryExpiresOrphan(t *testing.T) {
	if !dockerAvailable || testStore == nil {
		t.Skip("Docker daemon or PostgreSQL unavailable")
	}
	// Keep the recovery under test as the only recovery loop. service(t) starts a
	// background worker, which can hold this row while RecoverExpired uses
	// SKIP LOCKED and make the immediate status assertion timing-dependent.
	s, err := New(testStore)
	if err != nil {
		t.Fatal(err)
	}
	id := seedAccount(t, "codex", "subscription")
	if _, err := testStore.DB.Exec(context.Background(), `INSERT INTO login_sessions(id,account_id,status) VALUES('orphan-session',$1,'pending')`, id); err != nil {
		t.Fatal(err)
	}
	w := NewWorker(s, dockerClient)
	if err := w.recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	v, err := s.Get(context.Background(), "orphan-session")
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != "expired" {
		t.Fatalf("recovered session status=%s", v.Status)
	}
}

func TestAccountStateIsolated(t *testing.T) {
	s := service(t)
	a := seedAccount(t, "codex", "subscription")
	b := seedAccount(t, "codex", "subscription")
	for _, item := range []struct{ id, approval string }{{a, "approve-account-A"}, {b, "approve-account-B"}} {
		v, e := s.Start(context.Background(), item.id)
		if e != nil {
			t.Fatal(e)
		}
		waitStatus(t, s, v.ID, "waiting_for_user")
		if e = s.Input(context.Background(), v.ID, item.approval); e != nil {
			t.Fatal(e)
		}
		waitStatus(t, s, v.ID, "succeeded")
	}
	for _, item := range []struct{ id, want string }{{a, "account-A"}, {b, "account-B"}} {
		var vol string
		_ = testStore.DB.QueryRow(context.Background(), `SELECT state_volume FROM accounts WHERE id=$1`, item.id).Scan(&vol)
		out, e := exec.Command("docker", "run", "--rm", "-v", vol+":/home/agent/.codex:ro", "gw-fakelogin:test", "cat", "/home/agent/.codex/auth.json").CombinedOutput()
		if e != nil || !strings.Contains(string(out), item.want) {
			t.Fatalf("volume %s output %s err %v", vol, out, e)
		}
		other := "account-B"
		if item.want == "account-B" {
			other = "account-A"
		}
		if strings.Contains(string(out), other) {
			t.Fatalf("cross-account credential in %s: %s", vol, out)
		}
	}
}
func TestHealthCheckExpired(t *testing.T) {
	s := service(t)
	id := seedAccount(t, "claude_code", "subscription")
	var vol string
	_ = testStore.DB.QueryRow(context.Background(), `SELECT state_volume FROM accounts WHERE id=$1`, id).Scan(&vol)
	_, err := exec.Command("docker", "run", "--rm", "--user", "0", "-v", vol+":/home/agent/.claude", "gw-fakelogin:test", "sh", "-c", "mkdir -p /home/agent/.claude && printf '{\"expired\": true}' > /home/agent/.claude/.credentials.json").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.TestAccount(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if err = workers[s].processJobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	var health, detail string
	_ = testStore.DB.QueryRow(context.Background(), `SELECT health,health_detail FROM accounts WHERE id=$1`, id).Scan(&health, &detail)
	if health != "down" || detail != "login expired" {
		t.Fatalf("health=%s detail=%s", health, detail)
	}
}
func TestApiKeyNeverReturned(t *testing.T) {
	s := service(t)
	id := seedAccount(t, "agy", "api_key")
	secret := "sk-test-secret-value-123456"
	if err := s.SetAPIKey(context.Background(), id, secret); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	_ = testStore.DB.QueryRow(context.Background(), `SELECT secret_enc FROM accounts WHERE id=$1`, id).Scan(&raw)
	if strings.Contains(string(raw), secret) {
		t.Fatal("plaintext API key in database")
	}
	accounts, err := testStore.ListAccounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(accounts)
	if strings.Contains(string(encoded), secret) {
		t.Fatal("API key returned by account API representation")
	}
	plain, err := s.DecryptAPIKey(context.Background(), id)
	if err != nil || string(plain) != secret {
		t.Fatalf("decryption failed: %v", err)
	}
}
func TestOutputRedacted(t *testing.T) {
	s := service(t)
	id := seedAccount(t, "codex", "subscription")
	if _, err := testStore.DB.Exec(context.Background(), `INSERT INTO login_sessions(id,account_id,status,output) VALUES('redact-test',$1,'failed',$2)`, id, Redact("token sk-abcdefghijklmnop Bearer abcdefghijklmnopqrstuvwxyz.abcdefghijklmnop.abcdefghijklmnop")); err != nil {
		t.Fatal(err)
	}
	v, err := s.Get(context.Background(), "redact-test")
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"sk-abcdefghijklmnop", "abcdefghijklmnopqrstuvwxyz.abcdefghijklmnop.abcdefghijklmnop"} {
		if strings.Contains(v.Output, secret) {
			t.Fatalf("stored output contains token: %s", v.Output)
		}
	}
}

func TestRedactReviewTokenFormats(t *testing.T) {
	input := "gwk_Abcdefghijklmnop AIza123456789012345678901234567890 ya29.abcdefghijklmnopqrstuvwxyz012345 ?code=oauth-code-value&access_token=url_safe-token_value_1234567890 0123456789abcdef0123456789abcdef"
	got := Redact(input)
	for _, secret := range []string{"gwk_Abcdefghijklmnop", "AIza123456789012345678901234567890", "ya29.abcdefghijklmnopqrstuvwxyz012345", "oauth-code-value", "url_safe-token_value_1234567890", "0123456789abcdef0123456789abcdef"} {
		if strings.Contains(got, secret) {
			t.Fatalf("redacted output retained %q: %s", secret, got)
		}
	}
}

func TestServeHasNoDockerClient(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "master-key")
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(make([]byte, 32))), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GW_MASTER_KEY_FILE", keyPath)
	t.Setenv("DOCKER_HOST", "nonsense://no-docker-client")
	if _, err := New(&store.Store{}); err != nil {
		t.Fatalf("API login service initialized Docker: %v", err)
	}
}

func TestHealthScheduleRuns(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runs := make(chan struct{}, 4)
	go runSchedule(ctx, 20*time.Millisecond, func() { runs <- struct{}{} })
	select {
	case <-runs:
	case <-time.After(time.Second):
		t.Fatal("health schedule did not run")
	}
}

// A real Codex sign-in leaves a private directory (mode 0700, owned by the agent
// user) in the account volume. A second sign-in must still be able to prepare it.
func TestLoginAgainAfterPrivateDirLeftInVolume(t *testing.T) {
	s := service(t)
	id := seedAccount(t, "codex", "subscription")
	vol := "gw-test-" + id
	seed := exec.Command("docker", "run", "--rm", "--user", "0:0", "--network", "none", "-v", vol+":/state", "gw-fakelogin:test",
		"sh", "-c", "mkdir -p /state/tmp/private && touch /state/tmp/private/f && chown -R 1000:1000 /state && chmod 700 /state/tmp/private")
	if out, err := seed.CombinedOutput(); err != nil {
		t.Fatalf("seed volume: %v: %s", err, out)
	}
	v, err := s.Start(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, s, v.ID, "waiting_for_user")
}

// A sign-in started while the account is locked (a health check or model refresh is running)
// must wait and then proceed, not stay pending forever.
func TestLoginWaitsForBusyAccountThenProceeds(t *testing.T) {
	s := service(t)
	id := seedAccount(t, "codex", "subscription")
	lock, err := workers[s].lockAccount(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Start(context.Background(), id)
	if err != nil {
		lock.Release()
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	var status string
	_ = testStore.DB.QueryRow(context.Background(), `SELECT status FROM login_sessions WHERE id=$1`, v.ID).Scan(&status)
	if status != "requested" && status != "pending" {
		lock.Release()
		t.Fatalf("while the account is busy the sign-in should be waiting, got %q", status)
	}
	lock.Release()
	waitStatus(t, s, v.ID, "waiting_for_user")
}
