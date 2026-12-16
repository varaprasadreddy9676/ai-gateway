package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
	"github.com/varaprasadreddy9676/ai-gateway/internal/profiles"
	"github.com/varaprasadreddy9676/ai-gateway/internal/sessions"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

var apiTestStore *store.Store
var apiTestContainer string

func TestMain(m *testing.M) {
	if _, err := exec.LookPath("docker"); err != nil {
		os.Exit(m.Run())
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(m.Run())
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	output, err := exec.Command("docker", "run", "-d", "--rm", "-e", "POSTGRES_PASSWORD=gw", "-e", "POSTGRES_USER=gw", "-e", "POSTGRES_DB=gw", "-p", fmt.Sprintf("127.0.0.1:%d:5432", port), "postgres:17").Output()
	if err != nil {
		os.Exit(m.Run())
	}
	apiTestContainer = string(bytes.TrimSpace(output))
	dsn := fmt.Sprintf("postgres://gw:gw@127.0.0.1:%d/gw?sslmode=disable", port)
	for i := 0; i < 60; i++ {
		apiTestStore, err = store.Open(context.Background(), dsn)
		if err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if apiTestStore != nil {
		_ = apiTestStore.Migrate(context.Background())
	}
	code := m.Run()
	if apiTestStore != nil {
		apiTestStore.Close()
	}
	if apiTestContainer != "" {
		_ = exec.Command("docker", "rm", "-f", apiTestContainer).Run()
	}
	os.Exit(code)
}

func testServer(t *testing.T) (*httptest.Server, string) {
	return testServerWithModelGW(t, nil)
}

func testServerWithModelGW(t *testing.T, backend modelgw.Backend, submitters ...TaskSubmitter) (*httptest.Server, string) {
	t.Helper()
	if apiTestStore == nil {
		t.Skip("PostgreSQL via Docker is unavailable")
	}
	if _, err := apiTestStore.DB.Exec(context.Background(), `TRUNCATE model_prices, requests, sessions, task_events, tasks, profile_targets, profiles, application_accounts, app_keys, applications, accounts, services_heartbeat, engine_versions CASCADE`); err != nil {
		t.Fatal(err)
	}
	tokenPath := t.TempDir() + "/admin-token"
	if err := os.WriteFile(tokenPath, []byte("test-admin-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var tasks TaskSubmitter
	if len(submitters) > 0 {
		tasks = submitters[0]
	}
	srv := &Server{Store: apiTestStore, AdminToken: tokenPath, ModelGW: backend, Tasks: tasks, Sessions: sessions.New(apiTestStore.DB, nil)}
	lastTestServer = srv
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, "test-admin-secret"
}

func TestSystemEndpoint(t *testing.T) {
	ts, admin := testServer(t)
	status, out := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/system", admin, nil)
	if status != http.StatusOK {
		t.Fatalf("system status=%d body=%v", status, out)
	}
	worker, ok := out["worker"].(map[string]any)
	if !ok {
		t.Fatalf("worker shape: %v", out["worker"])
	}
	if worker["online"] != false {
		t.Fatalf("worker should be offline without heartbeat: %v", worker)
	}
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO services_heartbeat(name,version,started_at,last_seen,detail) VALUES('worker','test',now()-interval '1 minute',now()-interval '1 minute','stale')`); err != nil {
		t.Fatal(err)
	}
	status, out = requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/system", admin, nil)
	worker = out["worker"].(map[string]any)
	if status != http.StatusOK || worker["online"] != false {
		t.Fatalf("stale worker heartbeat was online: status=%d response=%v", status, out)
	}
	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE services_heartbeat SET last_seen=now(),detail='online' WHERE name='worker'`); err != nil {
		t.Fatal(err)
	}
	status, out = requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/system", admin, nil)
	worker = out["worker"].(map[string]any)
	if status != http.StatusOK || worker["online"] != true {
		t.Fatalf("fresh worker heartbeat was offline: status=%d response=%v", status, out)
	}
	services := out["services"].([]any)
	if len(services) != 3 {
		t.Fatalf("services=%v", services)
	}
	engines := out["engines"].([]any)
	if len(engines) != 3 {
		t.Fatalf("engines=%v", engines)
	}
}

func TestAdminAuthRequiresBearerPrefix(t *testing.T) {
	ts, admin := testServer(t)
	request := func(auth string) int {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/admin/v1/system", nil)
		if err != nil {
			t.Fatal(err)
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := request(admin); got != http.StatusUnauthorized {
		t.Fatalf("raw admin token accepted: status %d", got)
	}
	if got := request("Bearer " + admin); got != http.StatusOK {
		t.Fatalf("Bearer admin token rejected: status %d", got)
	}
}
func requestJSON(t *testing.T, method, url, token string, body any) (int, map[string]any) {
	t.Helper()
	var data *bytes.Reader
	if body == nil {
		data = bytes.NewReader(nil)
	} else {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		data = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, data)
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
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}
func requestArray(t *testing.T, url, token string) (int, []any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out []any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, out
}
func TestAdminAPIRoundTrip(t *testing.T) {
	ts, admin := testServer(t)
	base := ts.URL
	status, account := requestJSON(t, "POST", base+"/admin/v1/accounts", admin, map[string]any{"name": "admin-roundtrip-" + randomID(), "engine": "codex", "auth_method": "subscription"})
	if status != 201 {
		t.Fatalf("account create status=%d body=%v", status, account)
	}
	status, app := requestJSON(t, "POST", base+"/admin/v1/applications", admin, map[string]any{"name": "admin-roundtrip-" + randomID()})
	if status != 201 {
		t.Fatalf("app create: %d %v", status, app)
	}
	appID := app["id"].(string)
	accountID := account["id"].(string)
	status, updatedAccount := requestJSON(t, "PUT", base+"/admin/v1/accounts/"+accountID, admin, map[string]any{"name": "account-updated", "engine": "codex", "auth_method": "subscription"})
	if status != 200 || updatedAccount["name"] != "account-updated" {
		t.Fatalf("account update: %d %v", status, updatedAccount)
	}
	status, updatedApp := requestJSON(t, "PUT", base+"/admin/v1/applications/"+appID, admin, map[string]any{"name": "application-updated"})
	if status != 200 || updatedApp["name"] != "application-updated" {
		t.Fatalf("application update: %d %v", status, updatedApp)
	}
	status, key := requestJSON(t, "POST", base+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{})
	if status != 201 || key["key"] == nil {
		t.Fatalf("key create: %d %v", status, key)
	}
	status, _ = requestJSON(t, "PUT", base+"/admin/v1/applications/"+appID+"/accounts", admin, []string{accountID})
	if status != 200 {
		t.Fatalf("allow accounts status=%d", status)
	}
	status, profile := requestJSON(t, "POST", base+"/admin/v1/profiles", admin, map[string]any{"name": "admin-roundtrip-" + randomID(), "kind": "agent", "capability": "chat", "targets": []any{map[string]any{"engine": "codex", "model": "m"}}})
	if status != 201 {
		t.Fatalf("profile create: %d %v", status, profile)
	}
	profileID := profile["id"].(string)
	status, listed := requestArray(t, base+"/admin/v1/profiles", admin)
	if status != 200 || len(listed) != 1 {
		t.Fatalf("profile list status=%d body=%v", status, listed)
	}
	status, updatedProfile := requestJSON(t, "PUT", base+"/admin/v1/profiles/"+profileID, admin, map[string]any{"name": "profile-updated-" + randomID(), "kind": "agent", "capability": "chat", "targets": []any{map[string]any{"engine": "codex", "model": "m"}}})
	if status != 200 || updatedProfile["id"] != profileID {
		t.Fatalf("profile update status=%d body=%v", status, updatedProfile)
	}
	status, _ = requestJSON(t, "DELETE", base+"/admin/v1/profiles/"+profileID, admin, nil)
	if status != 204 {
		t.Fatalf("profile delete status=%d", status)
	}
}

func TestAllowAccountsAcceptsBothShapes(t *testing.T) {
	ts, admin := testServer(t)
	status, account := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/accounts", admin, map[string]any{"name": "allow-shapes-" + randomID(), "engine": "codex", "auth_method": "subscription"})
	if status != http.StatusCreated {
		t.Fatalf("account create status=%d body=%v", status, account)
	}
	status, app := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{"name": "allow-shapes-" + randomID()})
	if status != http.StatusCreated {
		t.Fatalf("application create status=%d body=%v", status, app)
	}
	url := ts.URL + "/admin/v1/applications/" + app["id"].(string) + "/accounts"
	accountID := account["id"].(string)
	for _, body := range []any{[]string{accountID}, map[string]any{"account_ids": []string{accountID}}} {
		status, response := requestJSON(t, http.MethodPut, url, admin, body)
		ids, ok := response["account_ids"].([]any)
		if status != http.StatusOK || !ok || len(ids) != 1 || ids[0] != accountID {
			t.Fatalf("allow accounts body=%v status=%d response=%v", body, status, response)
		}
	}
	status, response := requestJSON(t, http.MethodGet, url, admin, nil)
	ids, ok := response["account_ids"].([]any)
	if status != http.StatusOK || !ok || len(ids) != 1 || ids[0] != accountID {
		t.Fatalf("GET account shape status=%d response=%v", status, response)
	}
}

func TestProfileRejectsUnknownModelAndEffort(t *testing.T) {
	ts, admin := testServer(t)
	ctx := context.Background()
	account := "profile-model-account"
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO accounts(id,name,engine,auth_method,state_volume) VALUES($1,'catalog account','codex','subscription',$1)`, account); err != nil {
		t.Fatal(err)
	}
	if err := apiTestStore.SaveAccountModels(ctx, account, []store.AccountModel{{Model: "gpt-6-luna", Label: "GPT-6 Luna", Efforts: json.RawMessage(`["low","medium"]`), DefaultEffort: "medium", Speeds: json.RawMessage(`[{"id":"priority","name":"Fast","description":"2x"}]`), Visible: true}}); err != nil {
		t.Fatal(err)
	}
	for _, target := range []map[string]any{{"engine": "codex", "model": "gpt-unknown"}, {"engine": "codex", "model": "gpt-6-luna", "effort": "ultra"}} {
		status, _ := requestJSON(t, "POST", ts.URL+"/admin/v1/profiles", admin, map[string]any{"name": "invalid-" + randomID(), "kind": "agent", "targets": []any{target}})
		if status != 400 {
			t.Fatalf("invalid target accepted: status=%d target=%v", status, target)
		}
	}
}

func TestModelsUnionAcrossAccounts(t *testing.T) {
	ts, admin := testServer(t)
	ctx := context.Background()
	for _, id := range []string{"models-union-a", "models-union-b"} {
		if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO accounts(id,name,engine,auth_method,state_volume,enabled) VALUES($1,$1,'codex','subscription',$1,true)`, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, item := range []struct {
		id     string
		effort string
		speeds string
	}{{"models-union-a", "low", "[]"}, {"models-union-b", "high", `[{"id":"priority","name":"Fast","description":"2x speed"}]`}} {
		if err := apiTestStore.SaveAccountModels(ctx, item.id, []store.AccountModel{{Model: "gpt-shared", Label: "GPT Shared", Description: "shared model", Efforts: json.RawMessage(`["` + item.effort + `"]`), DefaultEffort: "high", Speeds: json.RawMessage(item.speeds), Visible: true}}); err != nil {
			t.Fatal(err)
		}
	}
	status, out := requestArray(t, ts.URL+"/admin/v1/models?engine=codex", admin)
	if status != 200 || len(out) != 1 {
		t.Fatalf("models union status=%d response=%v", status, out)
	}
	item, ok := out[0].(map[string]any)
	if !ok {
		t.Fatalf("union model=%v", out[0])
	}
	accounts, ok := item["accounts"].([]any)
	if !ok || len(accounts) != 2 {
		t.Fatalf("union accounts=%v", item["accounts"])
	}
	efforts, ok := item["efforts"].([]any)
	if !ok || len(efforts) != 2 {
		t.Fatalf("union efforts=%v", item["efforts"])
	}
	speeds, ok := item["speeds"].([]any)
	if !ok || len(speeds) != 1 {
		t.Fatalf("union speeds=%v", item["speeds"])
	}
}
func TestAppKeyAuth(t *testing.T) {
	ts, admin := testServer(t)
	base := ts.URL
	if status, _ := requestJSON(t, "GET", base+"/v1/models", "", nil); status != 401 {
		t.Fatalf("missing key status=%d", status)
	}
	_, app := requestJSON(t, "POST", base+"/admin/v1/applications", admin, map[string]any{"name": "key-auth-" + randomID()})
	appID := app["id"].(string)
	_, keyResult := requestJSON(t, "POST", base+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{})
	key := keyResult["key"].(string)
	if status, _ := requestJSON(t, "GET", base+"/v1/models", "gwk_wrong", nil); status != 401 {
		t.Fatalf("wrong key status=%d", status)
	}
	if status, _ := requestJSON(t, "GET", base+"/v1/models", key, nil); status != 200 {
		t.Fatalf("valid key status=%d", status)
	}
	var lastUsed *time.Time
	if err := apiTestStore.DB.QueryRow(context.Background(), `SELECT last_used_at FROM app_keys WHERE id=$1`, keyResult["id"].(string)).Scan(&lastUsed); err != nil || lastUsed == nil {
		t.Fatalf("last_used_at=%v err=%v", lastUsed, err)
	}
	if status, _ := requestJSON(t, "DELETE", base+"/admin/v1/keys/"+keyResult["id"].(string), admin, nil); status != 204 {
		t.Fatalf("revoke status=%d", status)
	}
	if status, _ := requestJSON(t, "GET", base+"/v1/models", key, nil); status != 401 {
		t.Fatalf("revoked key status=%d", status)
	}
}
func TestModelsListsOnlyUsableProfiles(t *testing.T) {
	ts, admin := testServer(t)
	base := ts.URL
	_, account := requestJSON(t, "POST", base+"/admin/v1/accounts", admin, map[string]any{"name": "model-account-" + randomID(), "engine": "codex", "auth_method": "subscription"})
	accountID := account["id"].(string)
	_, app := requestJSON(t, "POST", base+"/admin/v1/applications", admin, map[string]any{"name": "model-app-" + randomID()})
	appID := app["id"].(string)
	_, keyResult := requestJSON(t, "POST", base+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{})
	key := keyResult["key"].(string)
	_, _ = requestJSON(t, "PUT", base+"/admin/v1/applications/"+appID+"/accounts", admin, []string{accountID})
	usable := "usable-" + randomID()
	blocked := "blocked-" + randomID()
	for _, p := range []struct{ name, engine string }{{usable, "codex"}, {blocked, "agy"}} {
		status, out := requestJSON(t, "POST", base+"/admin/v1/profiles", admin, map[string]any{"name": p.name, "kind": "agent", "targets": []any{map[string]any{"engine": p.engine, "model": "m"}}})
		if status != 201 {
			t.Fatalf("profile create %d %v", status, out)
		}
	}
	status, out := requestJSON(t, "GET", base+"/v1/models", key, nil)
	if status != 200 {
		t.Fatalf("models %d %v", status, out)
	}
	items := out["data"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != usable {
		t.Fatalf("models returned %v", items)
	}
}
func TestUsageSummary(t *testing.T) {
	ts, admin := testServer(t)
	appID := "usage-app-" + randomID()
	accountID := "usage-account-" + randomID()
	now := time.Now().UTC()
	_, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO applications(id,name) VALUES($1,$1)`, appID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = apiTestStore.DB.Exec(context.Background(), `INSERT INTO accounts(id,name,engine,auth_method,state_volume) VALUES($1,$1,'codex','subscription',$1)`, accountID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = apiTestStore.DB.Exec(context.Background(), `INSERT INTO requests(application_id,profile,kind,engine,account_id,started_at,duration_ms,status,input_tokens,output_tokens) VALUES($1,'p','chat','codex',$2,$3,42,'succeeded',11,9),($1,'p','chat','codex',$2,$3,58,'failed',NULL,NULL)`, appID, accountID, now)
	if err != nil {
		t.Fatal(err)
	}
	status, summary := requestJSON(t, "GET", ts.URL+"/admin/v1/usage?application="+appID+"&engine=codex", admin, nil)
	if status != 200 || summary["requests"].(float64) != 2 || summary["failures"].(float64) != 1 || summary["input_tokens"].(float64) != 11 || summary["duration_ms"].(float64) != 100 {
		t.Fatalf("usage summary %d %v", status, summary)
	}
	status, list := requestJSON(t, "GET", ts.URL+"/admin/v1/requests?application="+appID+"&limit=1&offset=1", admin, nil)
	if status != 200 || len(list["data"].([]any)) != 1 {
		t.Fatalf("requests list %d %v", status, list)
	}
}

func TestProfileErrorNamesTheProblem(t *testing.T) {
	err := fmt.Errorf("%w: target 1: codex does not offer model %q", profiles.ErrInvalid, "gpt-6 Luna")
	if got := profiles.Reason(err); !strings.Contains(got, "gpt-6 Luna") || strings.Contains(got, "invalid profile") {
		t.Fatalf("reason = %q", got)
	}
	if profiles.Reason(errors.New("db down")) != "" {
		t.Fatal("non-validation errors must not leak a reason")
	}
}

// lastTestServer is the Server behind the most recent testServerWithModelGW call.
var lastTestServer *Server
