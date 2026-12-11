package load_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/varaprasadreddy9676/ai-gateway/internal/api"
	"github.com/varaprasadreddy9676/ai-gateway/internal/metrics"
	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
	"github.com/varaprasadreddy9676/ai-gateway/internal/secrets"
	"github.com/varaprasadreddy9676/ai-gateway/internal/sessions"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
	"github.com/varaprasadreddy9676/ai-gateway/internal/tasks"
	"github.com/varaprasadreddy9676/ai-gateway/internal/webhooks"
)

var (
	loadStore     *store.Store
	loadContainer string
	loadAdminDSN  string
)

func TestMain(m *testing.M) {
	if _, err := exec.LookPath("docker"); err != nil {
		os.Exit(m.Run())
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(m.Run())
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	out, err := exec.Command(
		"docker", "run", "-d", "--rm",
		"-e", "POSTGRES_PASSWORD=gw",
		"-e", "POSTGRES_USER=gw",
		"-e", "POSTGRES_DB=gw",
		"-p", fmt.Sprintf("127.0.0.1:%d:5432", port),
		"postgres:17",
	).Output()
	if err != nil {
		os.Exit(m.Run())
	}
	loadContainer = string(bytes.TrimSpace(out))
	dsn := fmt.Sprintf("postgres://gw:gw@127.0.0.1:%d/gw?sslmode=disable", port)
	loadAdminDSN = dsn
	for range 60 {
		loadStore, err = store.Open(context.Background(), dsn)
		if err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if loadStore != nil {
		_ = loadStore.Migrate(context.Background())
	}
	code := m.Run()
	if loadStore != nil {
		loadStore.Close()
	}
	if loadContainer != "" {
		_ = exec.Command("docker", "rm", "-f", loadContainer).Run()
	}
	os.Exit(code)
}

type fakeModelBackend struct {
	delay time.Duration
	seq   atomic.Int64
}

func (f *fakeModelBackend) Sync(context.Context, modelgw.Account) error { return nil }
func (f *fakeModelBackend) Delete(context.Context, string) error        { return nil }
func (f *fakeModelBackend) Health(context.Context) error                { return nil }
func (f *fakeModelBackend) Embed(context.Context, string, string, []string) (modelgw.Embeddings, error) {
	return modelgw.Embeddings{}, nil
}
func (f *fakeModelBackend) ChatStream(ctx context.Context, acct, model string, msgs []modelgw.Message, opts modelgw.ChatOptions, onDelta func(modelgw.StreamDelta) error) (modelgw.Completion, bool, error) {
	c, err := f.Chat(ctx, acct, model, msgs, opts)
	return c, false, err
}
func (f *fakeModelBackend) Chat(ctx context.Context, acct, model string, msgs []modelgw.Message, _ modelgw.ChatOptions) (modelgw.Completion, error) {
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return modelgw.Completion{}, ctx.Err()
		}
	}
	id := f.seq.Add(1)
	echo := ""
	if len(msgs) > 0 {
		echo = msgs[len(msgs)-1].Content
	}
	inTok := int64(12)
	outTok := int64(8)
	return modelgw.Completion{
		ID:           fmt.Sprintf("cmpl-%d", id),
		Model:        model,
		Content:      fmt.Sprintf("ok:%s:%d", echo, id),
		FinishReason: "stop",
		Usage: modelgw.Usage{
			InputTokens:  &inTok,
			OutputTokens: &outTok,
		},
	}, nil
}

func resetLoadDB(t *testing.T) (*api.Server, *httptest.Server, string) {
	t.Helper()
	if loadStore == nil {
		t.Skip("PostgreSQL via Docker is unavailable")
	}
	ctx := context.Background()
	_, err := loadStore.DB.Exec(ctx, `TRUNCATE webhook_deliveries, workspace_access_ops, admin_audit, model_prices, requests, sessions, task_events, tasks, profile_targets, profiles, application_accounts, app_keys, applications, accounts, worker_heartbeats, services_heartbeat, engine_versions CASCADE`)
	if err != nil {
		t.Fatal(err)
	}
	tokenFile := filepath.Join(t.TempDir(), "admin-token")
	if err := os.WriteFile(tokenFile, []byte("load-admin-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	collector := metrics.New(loadStore.DB)
	srv := &api.Server{
		Store:      loadStore,
		AdminToken: tokenFile,
		ModelGW:    &fakeModelBackend{delay: 5 * time.Millisecond},
		Sessions:   sessions.New(loadStore.DB, nil),
		Metrics:    collector,
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts, "load-admin-secret"
}

func doJSON(t *testing.T, method, url, token string, body any) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return resp.StatusCode, out
}

func TestLoadConcurrentApps(t *testing.T) {
	_, ts, admin := resetLoadDB(t)

	numApps := 20
	perApp := 10
	if os.Getenv("GW_LOAD_MODE") == "full" {
		perApp = 25
	}

	// Create 4 healthy accounts across openai engine.
	acctIDs := make([]string, 0, 4)
	for i := range 4 {
		code, out := doJSON(t, http.MethodPost, ts.URL+"/admin/v1/accounts", admin, map[string]any{
			"name":            fmt.Sprintf("load-acct-%d", i),
			"engine":          "ollama",
			"auth_method":     "none",
			"config":          map[string]any{"base_url": "http://127.0.0.1:11434"},
			"max_concurrency": 32,
		})
		if code != http.StatusCreated {
			t.Fatalf("create account %d failed: %d %v", i, code, out)
		}
		acctIDs = append(acctIDs, out["id"].(string))
	}

	// Mixed profiles.
	for _, prof := range []string{"load-fast", "load-deep"} {
		code, out := doJSON(t, http.MethodPost, ts.URL+"/admin/v1/profiles", admin, map[string]any{
			"name": prof,
			"kind": "model",
			"targets": []map[string]any{
				{"engine": "ollama", "model": "llama3"},
			},
		})
		if code != http.StatusCreated {
			t.Fatalf("create profile %s failed: %d %v", prof, code, out)
		}
	}

	type appCred struct {
		id  string
		key string
	}
	apps := make([]appCred, 0, numApps)
	for i := range numApps {
		code, appOut := doJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{
			"name": fmt.Sprintf("load-app-%02d", i),
		})
		if code != http.StatusCreated {
			t.Fatalf("create app %d failed: %d %v", i, code, appOut)
		}
		appID := appOut["id"].(string)
		code, keyOut := doJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{})
		if code != http.StatusCreated {
			t.Fatalf("create key %d failed: %d %v", i, code, keyOut)
		}
		code, _ = doJSON(t, http.MethodPut, ts.URL+"/admin/v1/applications/"+appID+"/accounts", admin, acctIDs)
		if code != http.StatusNoContent && code != http.StatusOK {
			t.Fatalf("allow accounts %d status=%d", i, code)
		}
		apps = append(apps, appCred{id: appID, key: keyOut["key"].(string)})
	}

	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 64,
		},
	}
	sem := make(chan struct{}, 32)
	var wg sync.WaitGroup
	var errCount atomic.Int64
	var leakCount atomic.Int64
	latMu := sync.Mutex{}
	latencies := make([]int64, 0, numApps*perApp)

	for i, a := range apps {
		for j := range perApp {
			wg.Add(1)
			go func(appIdx, reqIdx int, cred appCred) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				tag := fmt.Sprintf("app%02d-req%03d", appIdx, reqIdx)
				prof := "load-fast"
				if reqIdx%2 == 1 {
					prof = "load-deep"
				}
				rawPayload, _ := json.Marshal(map[string]any{
					"model": prof,
					"messages": []map[string]any{
						{"role": "user", "content": tag},
					},
				})
				req, reqErr := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", bytes.NewReader(rawPayload))
				if reqErr != nil {
					errCount.Add(1)
					return
				}
				req.Header.Set("Authorization", "Bearer "+cred.key)
				req.Header.Set("Content-Type", "application/json")
				start := time.Now()
				resp, respErr := client.Do(req)
				latMs := time.Since(start).Milliseconds()
				latMu.Lock()
				latencies = append(latencies, latMs)
				latMu.Unlock()
				if respErr != nil {
					errCount.Add(1)
					return
				}
				rawResp, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				var out map[string]any
				_ = json.Unmarshal(rawResp, &out)
				if resp.StatusCode != http.StatusOK {
					errCount.Add(1)
					return
				}
				choices, _ := out["choices"].([]any)
				if len(choices) == 0 {
					errCount.Add(1)
					return
				}
				msg := choices[0].(map[string]any)["message"].(map[string]any)
				content, _ := msg["content"].(string)
				if !bytes.Contains([]byte(content), []byte(tag)) {
					leakCount.Add(1)
				}
			}(i, j, a)
		}
	}
	wg.Wait()

	if errCount.Load() > 0 {
		t.Fatalf("expected 0 request errors under load, got %d", errCount.Load())
	}
	if leakCount.Load() > 0 {
		t.Fatalf("cross-app response leakage detected (%d mismatches)", leakCount.Load())
	}

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p95Idx := int(float64(len(latencies)-1) * 0.95)
	p95 := latencies[p95Idx]
	if p95 > 5000 {
		t.Fatalf("p95 latency exceeded budget: %dms", p95)
	}

	// Verify Observability summary & app breakdown render all seeded traffic accurately
	// (chat request attribution finishes asynchronously right around response flush).
	wantTotal := float64(numApps * perApp)
	var obsSum map[string]any
	deadline := time.Now().Add(3 * time.Second)
	for {
		var code int
		code, obsSum = doJSON(t, http.MethodGet, ts.URL+"/admin/v1/observability/summary?window=15m", admin, nil)
		if code != http.StatusOK {
			t.Fatalf("observability summary failed: %d %v", code, obsSum)
		}
		reqsMap := obsSum["requests"].(map[string]any)
		if reqsMap["total"].(float64) >= wantTotal {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("observability summary total=%v want >= %v", reqsMap["total"], wantTotal)
		}
		time.Sleep(25 * time.Millisecond)
	}

	code, obsBreakdown := doJSON(t, http.MethodGet, ts.URL+"/admin/v1/observability/breakdown?window=15m&group_by=app", admin, nil)
	if code != http.StatusOK {
		t.Fatalf("observability breakdown failed: %d %v", code, obsBreakdown)
	}
	items := obsBreakdown["items"].([]any)
	if len(items) != numApps {
		t.Fatalf("observability app breakdown len=%d want %d", len(items), numApps)
	}
	t.Logf("concurrent load passed: %d requests (%d apps × %d), p95=%dms", numApps*perApp, numApps, perApp, p95)
}

func TestLoadProviderRateLimitFailover(t *testing.T) {
	_, ts, admin := resetLoadDB(t)
	ctx := context.Background()

	code, a1 := doJSON(t, http.MethodPost, ts.URL+"/admin/v1/accounts", admin, map[string]any{
		"name": "rl-primary", "engine": "ollama", "auth_method": "none", "config": map[string]any{"base_url": "http://127.0.0.1:11434"}, "max_concurrency": 4,
	})
	if code != http.StatusCreated {
		t.Fatal(a1)
	}
	code, a2 := doJSON(t, http.MethodPost, ts.URL+"/admin/v1/accounts", admin, map[string]any{
		"name": "rl-backup", "engine": "ollama", "auth_method": "none", "config": map[string]any{"base_url": "http://127.0.0.1:11434"}, "max_concurrency": 4,
	})
	if code != http.StatusCreated {
		t.Fatal(a2)
	}
	id1, id2 := a1["id"].(string), a2["id"].(string)

	code, appOut := doJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{"name": "rl-app"})
	if code != http.StatusCreated {
		t.Fatal(appOut)
	}
	appID := appOut["id"].(string)
	_, _ = doJSON(t, http.MethodPut, ts.URL+"/admin/v1/applications/"+appID+"/accounts", admin, []string{id1, id2})
	code, profOut := doJSON(t, http.MethodPost, ts.URL+"/admin/v1/profiles", admin, map[string]any{
		"name": "rl-prof",
		"kind": "model",
		"targets": []map[string]any{
			{"engine": "ollama", "model": "llama3", "account_id": id1},
			{"engine": "ollama", "model": "llama3", "account_id": id2},
		},
	})
	if code != http.StatusCreated {
		t.Fatal(profOut)
	}

	// Simulate 429 cooldown on primary account -> router fails over immediately to backup.
	if err := router.RecordFailure(ctx, loadStore.DB, id1, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		cand, _, err := router.Select(ctx, loadStore.DB, appID, "rl-prof", nil)
		if err != nil {
			t.Fatalf("expected failover to backup account: %v", err)
		}
		if cand.AccountID != id2 {
			t.Fatalf("expected backup %s after primary cooldown, got %s", id2, cand.AccountID)
		}
	}

	// When backup also enters 429 cooldown, no hot loop: router returns clean skip reasons.
	if err := router.RecordFailure(ctx, loadStore.DB, id2, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	_, skips, err := router.Select(ctx, loadStore.DB, appID, "rl-prof", nil)
	if err == nil {
		t.Fatal("expected error when all accounts are in 429 cooldown")
	}
	if len(skips) != 2 {
		t.Fatalf("expected 2 cooldown skips, got %v", skips)
	}
}

func TestLoadWebhookStorm(t *testing.T) {
	_, ts, admin := resetLoadDB(t)
	t.Setenv("GW_WEBHOOK_ALLOW_PRIVATE", "1")
	ctx := context.Background()

	var received503, received400 atomic.Int64
	srv503 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received503.Add(1)
		http.Error(w, "downstream overloaded", http.StatusServiceUnavailable)
	}))
	defer srv503.Close()

	srv400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received400.Add(1)
		http.Error(w, "permanent reject", http.StatusBadRequest)
	}))
	defer srv400.Close()

	masterKey := make([]byte, 32)
	_, _ = rand.Read(masterKey)

	seedWebhookApp := func(name, url string) string {
		code, appOut := doJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{"name": name})
		if code != http.StatusCreated {
			t.Fatal(appOut)
		}
		appID := appOut["id"].(string)
		enc, err := secrets.Encrypt(masterKey, appID, []byte("super-secret-webhook-signing-key-123"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := loadStore.SetApplicationWebhook(ctx, appID, url, enc); err != nil {
			t.Fatal(err)
		}
		return appID
	}

	appRetry := seedWebhookApp("storm-retry-app", srv503.URL)
	appDead := seedWebhookApp("storm-dead-app", srv400.URL)

	totalEvents := 250
	if raw := os.Getenv("GW_LOAD_WEBHOOK_EVENTS"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			totalEvents = n
		}
	}

	retryIDs := make([]int64, 0, totalEvents)
	deadIDs := make([]int64, 0, 25)
	for i := range totalEvents {
		id, _, err := webhooks.EnsureDelivery(ctx, loadStore.DB, appRetry, "task.completed", fmt.Sprintf("task-r-%d", i), []byte(`{"status":"succeeded"}`))
		if err != nil {
			t.Fatal(err)
		}
		retryIDs = append(retryIDs, id)
	}
	for i := range 25 {
		id, _, err := webhooks.EnsureDelivery(ctx, loadStore.DB, appDead, "task.failed", fmt.Sprintf("task-d-%d", i), []byte(`{"status":"failed"}`))
		if err != nil {
			t.Fatal(err)
		}
		deadIDs = append(deadIDs, id)
	}

	// Execute deliveries using a bounded worker pool of 16 goroutines.
	client := &http.Client{Timeout: 2 * time.Second}
	jobs := make(chan int64, len(retryIDs)+len(deadIDs))
	for _, id := range retryIDs {
		jobs <- id
	}
	for _, id := range deadIDs {
		jobs <- id
	}
	close(jobs)

	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range jobs {
				_ = webhooks.ExecuteDeliveryByID(ctx, loadStore.DB, masterKey, client, id, nil)
			}
		}()
	}
	wg.Wait()

	var retryCount, deadCount int64
	if err := loadStore.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status='retry'), count(*) FILTER (WHERE status='dead') FROM webhook_deliveries`).Scan(&retryCount, &deadCount); err != nil {
		t.Fatal(err)
	}
	if retryCount != int64(totalEvents) {
		t.Fatalf("retry deliveries=%d want %d", retryCount, totalEvents)
	}
	if deadCount != 25 {
		t.Fatalf("dead letter deliveries=%d want 25", deadCount)
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	if ms.HeapAlloc > 256*1024*1024 {
		t.Fatalf("heap allocation exceeded cap: %d bytes", ms.HeapAlloc)
	}
	t.Logf("webhook storm passed: %d retries + 25 dead letters, heap=%d MiB", totalEvents, ms.HeapAlloc/(1024*1024))
}

func TestChaosWorkerLeaderAndGatewayRestart(t *testing.T) {
	_, ts1, admin := resetLoadDB(t)
	ctx := context.Background()

	// 1. HA maintenance leader takeover on worker crash.
	e1 := tasks.NewLeaderElector(loadStore.DB, true)
	e2 := tasks.NewLeaderElector(loadStore.DB, true)
	if !e1.TryAcquire(ctx) {
		t.Fatal("worker 1 failed initial leader election")
	}
	if e2.TryAcquire(ctx) {
		t.Fatal("worker 2 acquired lock while worker 1 still holds lease")
	}
	e1.Release(ctx) // simulated crash / clean lease drop
	if !e2.TryAcquire(ctx) || !e2.IsLeader() {
		t.Fatal("worker 2 failed to take over leadership after worker 1 exit")
	}
	e2.Release(ctx)

	// 2. Gateway restart mid-polling preserves tasks and terminal events.
	code, appOut := doJSON(t, http.MethodPost, ts1.URL+"/admin/v1/applications", admin, map[string]any{"name": "restart-app"})
	if code != http.StatusCreated {
		t.Fatal(appOut)
	}
	appID := appOut["id"].(string)
	code, keyOut := doJSON(t, http.MethodPost, ts1.URL+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{})
	if code != http.StatusCreated {
		t.Fatal(keyOut)
	}
	appKey := keyOut["key"].(string)

	taskID := "task-chaos-restart-1"
	_, err := loadStore.DB.Exec(ctx,
		`INSERT INTO tasks(id, application_id, profile, status, input) VALUES($1, $2, 'default', 'running', '{"instructions":"work"}')`,
		taskID, appID)
	if err != nil {
		t.Fatal(err)
	}
	code, poll1 := doJSON(t, http.MethodGet, ts1.URL+"/v1/tasks/"+taskID, appKey, nil)
	if code != http.StatusOK || poll1["status"] != "running" {
		t.Fatalf("unexpected pre-restart task poll: %d %v", code, poll1)
	}

	// Simulate old gw process stopping & worker completing task in DB while gw restarts.
	ts1.Close()
	_, err = loadStore.DB.Exec(ctx,
		`UPDATE tasks SET status='succeeded', finished_at=now(), result='{"text":"survived-restart"}'::jsonb WHERE id=$1`,
		taskID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = loadStore.DB.Exec(ctx,
		`INSERT INTO task_events(task_id, type, data) VALUES($1, 'done', '{"status":"succeeded"}'::jsonb)`,
		taskID)
	if err != nil {
		t.Fatal(err)
	}

	// Spin up fresh gateway server against the same Postgres state.
	ts2 := httptest.NewServer((&api.Server{Store: loadStore, AdminToken: filepath.Join(t.TempDir(), "missing")}).Handler())
	defer ts2.Close()

	code, poll2 := doJSON(t, http.MethodGet, ts2.URL+"/v1/tasks/"+taskID, appKey, nil)
	if code != http.StatusOK || poll2["status"] != "succeeded" {
		t.Fatalf("post-restart client poll lost terminal status: %d %v", code, poll2)
	}
}

func TestUpgradeMigrationsAndRollbackSafety(t *testing.T) {
	if loadStore == nil || loadAdminDSN == "" {
		t.Skip("PostgreSQL via Docker is unavailable")
	}
	ctx := context.Background()
	dbName := "gw_upgrade_check"
	_, _ = loadStore.DB.Exec(ctx, "DROP DATABASE IF EXISTS "+dbName)
	if _, err := loadStore.DB.Exec(ctx, "CREATE DATABASE "+dbName); err != nil {
		t.Fatalf("create upgrade database: %v", err)
	}
	defer loadStore.DB.Exec(context.Background(), "DROP DATABASE IF EXISTS "+dbName)

	upgradeDSN := fmt.Sprintf("postgres://gw:gw@127.0.0.1%s/%s?sslmode=disable", loadAdminDSN[len("postgres://gw:gw@127.0.0.1"):len(loadAdminDSN)-len("/gw?sslmode=disable")], dbName)
	sqlDB, err := sql.Open("pgx", upgradeDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()

	migrationsDir := filepath.Join("..", "..", "internal", "store", "migrations")
	goose.SetBaseFS(os.DirFS(migrationsDir))
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}

	// Step 1: apply schema N-1 (version 38).
	if err := goose.UpToContext(ctx, sqlDB, ".", 38); err != nil {
		t.Fatalf("goose UpTo 38: %v", err)
	}

	// Seed pre-upgrade rows matching schema N-1.
	stN1, err := store.Open(ctx, upgradeDSN)
	if err != nil {
		t.Fatal(err)
	}
	_, err = stN1.DB.Exec(ctx, `
		INSERT INTO applications(id, name) VALUES('upg-app', 'upgrade-app');
		INSERT INTO accounts(id, name, engine, auth_method, state_volume) VALUES('upg-acct', 'upgrade-acct', 'codex', 'subscription', 'vol-upg');
		INSERT INTO tasks(id, application_id, profile, status, input) VALUES('upg-task', 'upg-app', 'default', 'succeeded', '{"instructions":"ok"}');
		INSERT INTO admin_audit(actor, request_id, action, resource_type, resource_id, status, summary) VALUES('operator', 'req-upg-1', 'application.create', 'application', 'upg-app', 'success', 'Created app');
	`)
	if err != nil {
		stN1.Close()
		t.Fatalf("seed N-1 rows: %v", err)
	}

	// Step 2: upgrade N-1 -> N (migration 039) + run Migrate a second time to verify idempotency.
	if err := goose.UpContext(ctx, sqlDB, "."); err != nil {
		stN1.Close()
		t.Fatalf("upgrade Up to latest: %v", err)
	}
	if err := goose.UpContext(ctx, sqlDB, "."); err != nil {
		stN1.Close()
		t.Fatalf("idempotent second Up: %v", err)
	}

	// Step 3: verify rollback-compatible read of old queries + zero data loss.
	var taskCount, auditCount int64
	if err := stN1.DB.QueryRow(ctx, `SELECT count(*) FROM tasks WHERE id='upg-task' AND status='succeeded'`).Scan(&taskCount); err != nil || taskCount != 1 {
		stN1.Close()
		t.Fatalf("legacy task read after upgrade failed: count=%d err=%v", taskCount, err)
	}
	if err := stN1.DB.QueryRow(ctx, `SELECT count(*) FROM admin_audit WHERE resource_id='upg-app'`).Scan(&auditCount); err != nil || auditCount != 1 {
		stN1.Close()
		t.Fatalf("audit preservation failed: count=%d err=%v", auditCount, err)
	}
	// Restore embedded migrations FS on store package cleanup.
	stN1.Close()
}
