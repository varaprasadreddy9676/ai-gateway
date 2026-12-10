//go:build reliability

package reliability

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const project = "gw-rel"

var (
	baseURL    = env("GW_RELIABILITY_URL", "http://127.0.0.1:18280")
	adminToken string
	client     = &http.Client{Timeout: 15 * time.Second}
	ownedMu    sync.Mutex
	ownedTasks = map[string]bool{}
	taskEnvs   = map[string]*environment{}
)

type environment struct {
	appID, key, profile string
	accountIDs          []string
	taskIDsMu           sync.Mutex
	taskIDs             []string
}

type task struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  any    `json:"error"`
}

func TestMain(m *testing.M) {
	file := env("GW_RELIABILITY_ADMIN_TOKEN_FILE", "../../deploy/compose/secrets/admin-token")
	data, err := os.ReadFile(file)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read admin token file: %v\n", err)
		os.Exit(2)
	}
	adminToken = strings.TrimSpace(string(data))
	os.Exit(m.Run())
}

func TestR1WorkerKilledDuringTask(t *testing.T) {
	e := newEnvironment(t, 1, 2)
	id := e.submit(t, "worker kill SLEEP_20", "")
	waitFor(t, 30*time.Second, func() bool { return hasTaskContainer(t, id) })
	started := time.Now()
	worker := composeContainer(t, "gw-worker")
	docker(t, "kill", worker)
	composeRun(t, "restart", "gw-worker")
	got := e.waitTask(t, id, 75*time.Second)
	if !terminal(got.Status) {
		t.Fatalf("after worker restart task %s remained %q", id, got.Status)
	}
	waitFor(t, 10*time.Second, func() bool { return taskContainers(t, id) == 0 })
	t.Logf("task=%s status=%s worker recovery=%s containers_after=%d", id, got.Status, time.Since(started), taskContainers(t, id))
}

func TestR2GatewayRestartDuringSyncWait(t *testing.T) {
	e := newEnvironment(t, 1, 2)
	key := "r2-" + unique()
	done := make(chan error, 1)
	clientStatus := make(chan int, 1)
	started := time.Now()
	go func() {
		body := map[string]any{"profile": e.profile, "input": map[string]string{"instructions": "gateway restart SLEEP_20"}}
		_, status, err := request(http.MethodPost, "/v1/tasks?wait=30", body, e.key, map[string]string{"Idempotency-Key": key})
		clientStatus <- status
		done <- err
	}()
	body := map[string]any{"profile": e.profile, "input": map[string]string{"instructions": "gateway restart SLEEP_20"}}
	var id string
	waitFor(t, 15*time.Second, func() bool {
		out, _, err := request(http.MethodPost, "/v1/tasks", body, e.key, map[string]string{"Idempotency-Key": key})
		if err != nil {
			return false
		}
		id, _ = out["id"].(string)
		return id != ""
	})
	remember(id, e)
	waitFor(t, 20*time.Second, func() bool { return hasTaskContainer(t, id) })
	composeRun(t, "restart", "gw")
	select {
	case err := <-done:
		t.Logf("sync client outcome after gateway restart: %v", err)
		status := <-clientStatus
		if err == nil && status != http.StatusAccepted {
			t.Fatalf("sync client should return an error or 202 after gateway restart, got status %d", status)
		}
	case <-time.After(40 * time.Second):
		t.Fatal("sync-wait client did not return after gateway restart")
	}
	final := e.waitTaskRecover(t, id, 35*time.Second)
	if !terminal(final.Status) {
		t.Fatalf("task after gateway restart remained %q", final.Status)
	}
	t.Logf("task=%s status=%s error=%v recovery=%s", id, final.Status, final.Error, time.Since(started))
}

func TestR3ConcurrencyAcrossAccounts(t *testing.T) {
	e := newEnvironment(t, 3, 2)
	started := time.Now()
	ids := make([]string, 50)
	var wg sync.WaitGroup
	errCh := make(chan error, len(ids))
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out, _, err := request(http.MethodPost, "/v1/tasks", map[string]any{"profile": e.profile, "input": map[string]string{"instructions": fmt.Sprintf("concurrent-%02d SLEEP_3", i)}}, e.key, nil)
			if err != nil {
				errCh <- err
				return
			}
			ids[i] = out["id"].(string)
			remember(ids[i], e)
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	maxContainers := make([]int, len(e.accountIDs))
	completed := make([]bool, len(ids))
	remaining := len(ids)
	deadline := time.Now().Add(90 * time.Second)
	for remaining > 0 && time.Now().Before(deadline) {
		active := taskContainersForIDs(t, ids, e.accountIDs)
		for i, n := range active {
			if n > maxContainers[i] {
				maxContainers[i] = n
			}
			if n > 2 {
				t.Fatalf("observed %d active task containers for account %s (limit 2)", n, e.accountIDs[i])
			}
		}
		for i, id := range ids {
			if completed[i] {
				continue
			}
			got := e.getTask(t, id)
			if terminal(got.Status) {
				completed[i] = true
				remaining--
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	if remaining != 0 {
		t.Fatalf("%d of %d tasks did not finish", remaining, len(ids))
	}
	rows := e.requests(t)
	seen := map[string]int{}
	for _, row := range rows {
		if id, ok := row["task_id"].(string); ok && contains(ids, id) {
			if account, ok := row["account_id"].(string); ok {
				seen[account]++
			}
		}
	}
	for _, account := range e.accountIDs {
		if maxContainers[indexOf(e.accountIDs, account)] > 2 || seen[account] == 0 {
			t.Fatalf("account=%s peak_containers=%d completed_tasks=%d", account, maxContainers[indexOf(e.accountIDs, account)], seen[account])
		}
	}
	t.Logf("tasks=%d account_peak_task_containers=%v elapsed=%s", len(ids), maxContainers, time.Since(started))
}

func TestR4ParallelDuplicateIdempotency(t *testing.T) {
	e := newEnvironment(t, 1, 2)
	key := "same-" + unique()
	body := map[string]any{"profile": e.profile, "input": map[string]string{"instructions": "duplicate SLEEP_2"}}
	ids := make([]string, 20)
	var wg sync.WaitGroup
	errCh := make(chan error, len(ids))
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out, _, err := request(http.MethodPost, "/v1/tasks", body, e.key, map[string]string{"Idempotency-Key": key})
			if err != nil {
				errCh <- err
				return
			}
			ids[i] = out["id"].(string)
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	uniqueIDs := map[string]bool{}
	for _, id := range ids {
		uniqueIDs[id] = true
		remember(id, e)
	}
	if len(uniqueIDs) != 1 {
		t.Fatalf("same Idempotency-Key created %d tasks: %v", len(uniqueIDs), uniqueIDs)
	}
	t.Logf("submissions=%d unique_tasks=%d task=%s", len(ids), len(uniqueIDs), ids[0])
}

func TestR5DisableAccountWhileTasksQueued(t *testing.T) {
	e := newEnvironment(t, 2, 8)
	first, second := e.accountIDs[0], e.accountIDs[1]
	if _, _, err := adminRequest(http.MethodPut, "/admin/v1/applications/"+e.appID+"/accounts", []string{first}); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 8)
	for i := range ids {
		ids[i] = e.submit(t, fmt.Sprintf("queued-%d SLEEP_12", i), "")
	}
	waitFor(t, 20*time.Second, func() bool { return runningTaskContainers(t, ids) >= 4 && countQueued(t, e, ids) >= 1 })
	queuedAtDisable := []string{}
	for _, id := range ids {
		if e.getTask(t, id).Status == "queued" {
			queuedAtDisable = append(queuedAtDisable, id)
		}
	}
	started := time.Now()
	if _, _, err := adminRequest(http.MethodPut, "/admin/v1/applications/"+e.appID+"/accounts", []string{first, second}); err != nil {
		t.Fatal(err)
	}
	e.updateAccount(t, first, false, 8, map[string]any{"fakecli_auth_failure": false})
	finals := map[string]task{}
	for _, id := range ids {
		finals[id] = e.waitTask(t, id, 60*time.Second)
	}
	allowed := e.allowedAccounts(t)
	rows := e.requests(t)
	for _, row := range rows {
		id, _ := row["task_id"].(string)
		if !contains(ids, id) {
			continue
		}
		account, _ := row["account_id"].(string)
		if !allowed[account] {
			t.Fatalf("task %s used account %s outside application's account list", id, account)
		}
	}
	for _, id := range ids {
		got := finals[id]
		if !terminal(got.Status) {
			t.Fatalf("task %s did not finish: %s", id, got.Status)
		}
	}
	for _, id := range queuedAtDisable {
		row := findRequest(rows, id)
		if row == nil || row["account_id"] != second {
			t.Fatalf("queued task %s did not move to eligible account %s: request=%v", id, second, row)
		}
	}
	t.Logf("tasks=%d disabled_account=%s allowed_fallback=%s statuses=%v elapsed=%s", len(ids), first, second, statusCounts(finals), time.Since(started))
}

func TestR6AuthFailureCooldownAndRecovery(t *testing.T) {
	e := newEnvironment(t, 2, 1)
	first, second := e.accountIDs[0], e.accountIDs[1]
	e.updateAccount(t, first, true, 1, map[string]any{"fakecli_auth_failure": true})
	e.updateAccount(t, second, true, 1, map[string]any{"fakecli_auth_failure": false})
	// Pin target order so the failing account is attempted first.
	e.createProfile(t, []map[string]any{{"engine": "codex", "model": "fake", "account_id": first}, {"engine": "codex", "model": "fake", "account_id": second}})
	started := time.Now()
	fallbackID := e.submit(t, "FAIL_AUTH fallback", "")
	fallback := e.waitTask(t, fallbackID, 30*time.Second)
	if fallback.Status != "succeeded" {
		t.Fatalf("fallback task status=%s error=%v", fallback.Status, fallback.Error)
	}
	rows := e.requests(t)
	row := findRequest(rows, fallbackID)
	if row == nil || row["account_id"] != second {
		t.Fatalf("expected fallback account %s, request=%v", second, row)
	}
	accounts := e.accounts(t)
	if until := accountByID(accounts, first)["cooldown_until"]; until == nil {
		t.Fatalf("first account %s was not placed in cooldown", first)
	}
	// The router's first failure cooldown is 60 seconds; recovery is verified through a new task.
	time.Sleep(61 * time.Second)
	recoveryID := e.submit(t, "cooldown recovery", "")
	recovery := e.waitTask(t, recoveryID, 25*time.Second)
	if recovery.Status != "succeeded" {
		t.Fatalf("recovery task status=%s error=%v", recovery.Status, recovery.Error)
	}
	row = findRequest(e.requests(t), recoveryID)
	if row == nil || row["account_id"] != first {
		t.Fatalf("expected recovered first account %s, request=%v", first, row)
	}
	if until := accountByID(e.accounts(t), first)["cooldown_until"]; until != nil {
		t.Fatalf("first account cooldown not cleared after successful recovery: %v", until)
	}
	t.Logf("failed_account=%s fallback_account=%s recovered_account=%s elapsed=%s", first, second, first, time.Since(started))
}

func TestR7CancelTenRunningTasks(t *testing.T) {
	e := newEnvironment(t, 1, 10)
	ids := make([]string, 10)
	for i := range ids {
		ids[i] = e.submit(t, fmt.Sprintf("cancel-%d SLEEP_20", i), "")
	}
	if !waitCondition(25*time.Second, func() bool { return runningTaskContainers(t, ids) >= 4 }) {
		states := map[string]string{}
		for _, id := range ids {
			states[id] = e.getTask(t, id).Status
		}
		t.Fatalf("expected four running task containers, observed %d; task states=%v", runningTaskContainers(t, ids), states)
	}
	started := time.Now()
	var wg sync.WaitGroup
	errCh := make(chan error, len(ids))
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, _, err := request(http.MethodDelete, "/v1/tasks/"+url.PathEscape(id), nil, e.key, nil)
			if err != nil {
				errCh <- err
			}
		}(id)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	for _, id := range ids {
		got := e.waitTask(t, id, 8*time.Second)
		if got.Status != "cancelled" && got.Status != "canceled" {
			t.Errorf("task %s status=%s after cancellation", id, got.Status)
		}
		waitFor(t, 5*time.Second, func() bool { return taskContainers(t, id) == 0 })
	}
	t.Logf("cancelled=%d max_container_cleanup=5s elapsed=%s", len(ids), time.Since(started))
}

func TestR8PostgresRestartDuringRun(t *testing.T) {
	e := newEnvironment(t, 1, 2)
	ids := []string{e.submit(t, "postgres recovery one SLEEP_8", ""), e.submit(t, "postgres recovery two SLEEP_8", "")}
	if !waitCondition(20*time.Second, func() bool { return runningTaskContainers(t, ids) > 0 }) {
		states := map[string]string{}
		for _, id := range ids {
			states[id] = e.getTask(t, id).Status
		}
		t.Fatalf("no runner started before Postgres restart; task states=%v", states)
	}
	started := time.Now()
	postgres := composeContainer(t, "postgres")
	docker(t, "restart", postgres)
	for _, id := range ids {
		got := e.waitTaskRecover(t, id, 60*time.Second)
		if !terminal(got.Status) {
			t.Fatalf("task %s did not reach terminal state after Postgres restart: %s", id, got.Status)
		}
	}
	t.Logf("tasks=%d statuses=terminal postgres_recovery=%s", len(ids), time.Since(started))
}

func TestR9NoOwnedOrphansOrRunningTasks(t *testing.T) {
	ownedMu.Lock()
	ids := make([]string, 0, len(ownedTasks))
	for id := range ownedTasks {
		ids = append(ids, id)
	}
	ownedMu.Unlock()
	for _, id := range ids {
		if n := taskContainers(t, id); n != 0 {
			t.Errorf("owned task %s has %d leftover containers", id, n)
		}
	}
	ownedMu.Lock()
	owners := make(map[string]*environment, len(taskEnvs))
	for id, e := range taskEnvs {
		owners[id] = e
	}
	ownedMu.Unlock()
	for _, id := range ids {
		if e := owners[id]; e != nil {
			got := e.getTask(t, id)
			if got.Status == "running" {
				t.Errorf("owned task %s remains running", id)
			}
		}
	}
	t.Logf("owned_tasks=%d containers=0 running_tasks=0", len(ids))
}

func newEnvironment(t *testing.T, accountCount, maxConcurrency int) *environment {
	t.Helper()
	suffix := unique()
	out := &environment{}
	for i := 0; i < accountCount; i++ {
		account, _, err := adminRequest(http.MethodPost, "/admin/v1/accounts", map[string]any{"name": fmt.Sprintf("rel-%s-%d", suffix, i), "engine": "codex", "auth_method": "subscription", "max_concurrency": maxConcurrency, "config": map[string]any{"fakecli_auth_failure": false}})
		if err != nil {
			t.Fatal(err)
		}
		out.accountIDs = append(out.accountIDs, account["id"].(string))
	}
	app, _, err := adminRequest(http.MethodPost, "/admin/v1/applications", map[string]any{"name": "rel-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	out.appID = app["id"].(string)
	key, _, err := adminRequest(http.MethodPost, "/admin/v1/applications/"+out.appID+"/keys", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	out.key = key["key"].(string)
	if _, _, err = adminRequest(http.MethodPut, "/admin/v1/applications/"+out.appID+"/accounts", out.accountIDs); err != nil {
		t.Fatal(err)
	}
	out.createProfile(t, []map[string]any{{"engine": "codex", "model": "fake"}})
	t.Cleanup(func() { out.cancelOwnedTasks() })
	return out
}

func (e *environment) createProfile(t *testing.T, targets []map[string]any) {
	t.Helper()
	name := "rel-profile-" + unique()
	_, status, err := adminRequest(http.MethodPost, "/admin/v1/profiles", map[string]any{"name": name, "kind": "agent", "capability": "chat", "targets": targets, "timeout_s": 90})
	if err != nil || status != http.StatusCreated {
		t.Fatalf("create profile status=%d err=%v", status, err)
	}
	e.profile = name
}

func (e *environment) submit(t *testing.T, instructions, idempotency string) string {
	t.Helper()
	headers := map[string]string{}
	if idempotency != "" {
		headers["Idempotency-Key"] = idempotency
	}
	out, _, err := request(http.MethodPost, "/v1/tasks", map[string]any{"profile": e.profile, "input": map[string]string{"instructions": instructions}}, e.key, headers)
	if err != nil {
		t.Fatal(err)
	}
	id := out["id"].(string)
	remember(id, e)
	return id
}

func (e *environment) getTask(t *testing.T, id string) task {
	t.Helper()
	out, _, err := request(http.MethodGet, "/v1/tasks/"+url.PathEscape(id), nil, e.key, nil)
	if err != nil {
		t.Fatal(err)
	}
	return decodeAs[task](t, out)
}

func (e *environment) waitTask(t *testing.T, id string, timeout time.Duration) task {
	t.Helper()
	var last task
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		last = e.getTask(t, id)
		if terminal(last.Status) {
			return last
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("task %s did not reach terminal within %s; last status=%q", id, timeout, last.Status)
	return last
}

func (e *environment) waitTaskRecover(t *testing.T, id string, timeout time.Duration) task {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var lastErr error
	lastStatus := 0
	var last task
	for time.Now().Before(deadline) {
		out, status, err := request(http.MethodGet, "/v1/tasks/"+url.PathEscape(id), nil, e.key, nil)
		lastErr, lastStatus = err, status
		if err == nil {
			last = decodeAs[task](t, out)
			if terminal(last.Status) {
				return last
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("task %s did not recover within %s; last status=%q HTTP=%d error=%v", id, timeout, last.Status, lastStatus, lastErr)
	return last
}

func (e *environment) requests(t *testing.T) []map[string]any {
	t.Helper()
	out, _, err := adminRequest(http.MethodGet, "/admin/v1/requests?limit=1000", nil)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := out["data"].([]any)
	rows := make([]map[string]any, 0, len(data))
	for _, item := range data {
		rows = append(rows, item.(map[string]any))
	}
	return rows
}

func (e *environment) accounts(t *testing.T) []map[string]any {
	t.Helper()
	out, _, err := adminRequest(http.MethodGet, "/admin/v1/accounts", nil)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := out["items"].([]any)
	accounts := make([]map[string]any, 0, len(data))
	for _, item := range data {
		accounts = append(accounts, item.(map[string]any))
	}
	return accounts
}

func (e *environment) updateAccount(t *testing.T, id string, enabled bool, max int, config map[string]any) {
	t.Helper()
	_, status, err := adminRequest(http.MethodPut, "/admin/v1/accounts/"+url.PathEscape(id), map[string]any{"name": "updated-" + id, "engine": "codex", "auth_method": "subscription", "enabled": enabled, "max_concurrency": max, "config": config})
	if err != nil || status != http.StatusOK {
		t.Fatalf("update account status=%d err=%v", status, err)
	}
}

func (e *environment) allowedAccounts(t *testing.T) map[string]bool {
	t.Helper()
	out, _, err := adminRequest(http.MethodGet, "/admin/v1/applications/"+e.appID+"/accounts", nil)
	if err != nil {
		t.Fatal(err)
	}
	ids, _ := out["account_ids"].([]any)
	allowed := map[string]bool{}
	for _, id := range ids {
		allowed[id.(string)] = true
	}
	return allowed
}

func (e *environment) cancelOwnedTasks() {
	e.taskIDsMu.Lock()
	ids := append([]string(nil), e.taskIDs...)
	e.taskIDsMu.Unlock()
	for _, id := range ids {
		out, _, err := request(http.MethodGet, "/v1/tasks/"+url.PathEscape(id), nil, e.key, nil)
		if err == nil && terminal(out["status"].(string)) {
			continue
		}
		_, _, _ = request(http.MethodDelete, "/v1/tasks/"+url.PathEscape(id), nil, e.key, nil)
	}
}

func request(method, path string, body any, key string, headers map[string]string) (map[string]any, int, error) {
	return doRequest(method, path, body, "Bearer "+key, headers)
}

func adminRequest(method, path string, body any) (map[string]any, int, error) {
	return doRequest(method, path, body, "Bearer "+adminToken, nil)
}

func doRequest(method, path string, body any, authorization string, headers map[string]string) (map[string]any, int, error) {
	var raw io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		raw = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, strings.TrimRight(baseURL, "/")+path, raw)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", authorization)
	req.Header.Set("Content-Type", "application/json")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	var out map[string]any
	if len(data) != 0 {
		if err = json.Unmarshal(data, &out); err != nil {
			var items []any
			if arrayErr := json.Unmarshal(data, &items); arrayErr != nil {
				return nil, resp.StatusCode, fmt.Errorf("decode %s %s response: %w: %s", method, path, err, data)
			}
			out = map[string]any{"items": items}
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out, resp.StatusCode, fmt.Errorf("%s %s returned %d: %s", method, path, resp.StatusCode, data)
	}
	return out, resp.StatusCode, nil
}

func composeContainer(t *testing.T, service string) string {
	t.Helper()
	out := docker(t, "ps", "-q", "--filter", "label=com.docker.compose.project="+project, "--filter", "label=com.docker.compose.service="+service)
	ids := strings.Fields(out)
	if len(ids) != 1 {
		t.Fatalf("expected one %s container in project %s, got %v", service, project, ids)
	}
	return ids[0]
}

func taskContainers(t *testing.T, id string) int {
	t.Helper()
	out := docker(t, "ps", "-aq", "--filter", "label=com.docker.compose.project="+project, "--filter", "label=gw.task="+id)
	return len(strings.Fields(out))
}

func hasTaskContainer(t *testing.T, id string) bool { return taskContainers(t, id) > 0 }

func runningTaskContainers(t *testing.T, ids []string) int {
	t.Helper()
	count := 0
	for _, id := range ids {
		count += taskContainers(t, id)
	}
	return count
}

func taskContainersForIDs(t *testing.T, ids, accounts []string) []int {
	t.Helper()
	counts := make([]int, 3)
	// The mounted account volume identifies which account owns each runner.
	for _, id := range ids {
		out := docker(t, "ps", "-q", "--filter", "label=com.docker.compose.project="+project, "--filter", "label=gw.task="+id)
		for _, container := range strings.Fields(out) {
			cmd := exec.Command("docker", "inspect", "--format", "{{range .Mounts}}{{.Name}} {{end}}", container)
			out, err := cmd.CombinedOutput()
			if err != nil {
				continue // runner exited and was removed between ps and inspect
			}
			inspect := string(out)
			for i, accountID := range accounts {
				if strings.Contains(inspect, "gw-acct-"+accountID) {
					counts[i]++
					break
				}
			}
		}
	}
	return counts
}

func composeRun(t *testing.T, args ...string) {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("docker", append([]string{"compose", "-p", project, "-f", filepath.Join(root, "deploy/compose/compose.yaml"), "-f", filepath.Join(root, "test/reliability/compose.override.yaml")}, args...)...)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("docker compose %v: %v: %s", args, err, out)
	}
}

func docker(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("docker", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("docker %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func waitFor(t *testing.T, timeout time.Duration, ready func() bool) {
	t.Helper()
	if !waitCondition(timeout, ready) {
		t.Fatal("condition did not become true before timeout")
	}
}

func waitCondition(timeout time.Duration, ready func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ready() {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

func countRunning(t *testing.T, e *environment, ids []string) int {
	t.Helper()
	n := 0
	for _, id := range ids {
		if e.getTask(t, id).Status == "running" {
			n++
		}
	}
	return n
}

func countQueued(t *testing.T, e *environment, ids []string) int {
	t.Helper()
	n := 0
	for _, id := range ids {
		if e.getTask(t, id).Status == "queued" {
			n++
		}
	}
	return n
}

func remember(id string, e *environment) {
	ownedMu.Lock()
	ownedTasks[id] = true
	taskEnvs[id] = e
	ownedMu.Unlock()
	e.taskIDsMu.Lock()
	for _, existing := range e.taskIDs {
		if existing == id {
			e.taskIDsMu.Unlock()
			return
		}
	}
	e.taskIDs = append(e.taskIDs, id)
	e.taskIDsMu.Unlock()
}

func unique() string { return fmt.Sprintf("%x", time.Now().UnixNano()) }
func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
func terminal(status string) bool {
	return status == "succeeded" || status == "failed" || status == "timed_out" || status == "cancelled" || status == "canceled"
}
func decodeAs[T any](t *testing.T, value map[string]any) T {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func contains(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}
func indexOf(items []string, value string) int {
	for i, item := range items {
		if item == value {
			return i
		}
	}
	return -1
}
func findRequest(rows []map[string]any, id string) map[string]any {
	for _, row := range rows {
		if row["task_id"] == id {
			return row
		}
	}
	return nil
}
func accountByID(rows []map[string]any, id string) map[string]any {
	for _, row := range rows {
		if row["id"] == id {
			return row
		}
	}
	return nil
}
func statusCounts(tasks map[string]task) map[string]int {
	counts := map[string]int{}
	for _, item := range tasks {
		counts[item.Status]++
	}
	return counts
}
