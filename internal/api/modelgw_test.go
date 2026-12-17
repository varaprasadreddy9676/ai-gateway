package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

type fakeModelBackend struct {
	chat                       modelgw.Completion
	chatErr                    error
	chatByAccount              map[string]modelgw.Completion
	errorByAccount             map[string]error
	chatCalls                  int
	stream                     func(func(modelgw.StreamDelta) error) (modelgw.Completion, bool, error)
	embed                      modelgw.Embeddings
	calledAccount, calledModel string
	gotOptions                 modelgw.ChatOptions
	gotMessages                []modelgw.Message
	chatFn                     func([]modelgw.Message) (modelgw.Completion, error)
	mu                         sync.Mutex // guards the recorded call fields: handlers call the fake concurrently
}

type openAIMockBackend struct{ base string }

func (b *openAIMockBackend) Sync(context.Context, modelgw.Account) error { return nil }
func (b *openAIMockBackend) Delete(context.Context, string) error        { return nil }
func (b *openAIMockBackend) Health(context.Context) error                { return nil }
func (b *openAIMockBackend) Chat(ctx context.Context, _ string, model string, messages []modelgw.Message, _ modelgw.ChatOptions) (modelgw.Completion, error) {
	raw, _ := json.Marshal(map[string]any{"model": model, "messages": messages})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.base+"/chat/completions", strings.NewReader(string(raw)))
	if err != nil {
		return modelgw.Completion{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return modelgw.Completion{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return modelgw.Completion{}, &modelgw.HTTPError{StatusCode: resp.StatusCode}
	}
	var got struct {
		ID      string `json:"id"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			Prompt     int64 `json:"prompt_tokens"`
			Completion int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err = json.NewDecoder(resp.Body).Decode(&got); err != nil {
		return modelgw.Completion{}, err
	}
	return modelgw.Completion{ID: got.ID, Model: model, Content: got.Choices[0].Message.Content, Usage: modelgw.Usage{InputTokens: &got.Usage.Prompt, OutputTokens: &got.Usage.Completion}}, nil
}
func (b *openAIMockBackend) ChatStream(ctx context.Context, id, model string, m []modelgw.Message, opts modelgw.ChatOptions, emit func(modelgw.StreamDelta) error) (modelgw.Completion, bool, error) {
	out, err := b.Chat(ctx, id, model, m, opts)
	if err != nil {
		return out, false, err
	}
	err = emit(modelgw.StreamDelta{Content: out.Content})
	return out, err == nil, err
}
func (b *openAIMockBackend) Embed(context.Context, string, string, []string) (modelgw.Embeddings, error) {
	return modelgw.Embeddings{}, nil
}

func startPythonMockProvider(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	cmd := exec.Command("python3", "-I", "../../test/mockprovider/mock_provider.py", "--host", "127.0.0.1", "--port", strconv.Itoa(port))
	if err = cmd.Start(); err != nil {
		t.Skipf("python mock provider unavailable: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	client := &http.Client{Timeout: 200 * time.Millisecond}
	for i := 0; i < 50; i++ {
		resp, e := client.Get(base + "/health")
		if e == nil {
			resp.Body.Close()
			return base + "/v1"
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("mock provider did not start")
	return ""
}

func (f *fakeModelBackend) Sync(context.Context, modelgw.Account) error { return nil }
func (f *fakeModelBackend) Delete(context.Context, string) error        { return nil }
func (f *fakeModelBackend) Health(context.Context) error                { return nil }
func (f *fakeModelBackend) Chat(_ context.Context, id, m string, messages []modelgw.Message, opts modelgw.ChatOptions) (modelgw.Completion, error) {
	f.mu.Lock()
	f.calledAccount, f.calledModel = id, m
	f.gotOptions, f.gotMessages = opts, messages
	f.chatCalls++
	f.mu.Unlock()
	if f.chatFn != nil {
		return f.chatFn(messages)
	}
	if err := f.errorByAccount[id]; err != nil {
		return modelgw.Completion{}, err
	}
	if out, ok := f.chatByAccount[id]; ok {
		return out, nil
	}
	return f.chat, f.chatErr
}
func (f *fakeModelBackend) ChatStream(_ context.Context, id, m string, messages []modelgw.Message, opts modelgw.ChatOptions, emit func(modelgw.StreamDelta) error) (modelgw.Completion, bool, error) {
	f.mu.Lock()
	f.calledAccount, f.calledModel = id, m
	f.gotOptions, f.gotMessages = opts, messages
	f.mu.Unlock()
	if f.stream != nil {
		return f.stream(emit)
	}
	return f.chat, false, f.chatErr
}
func (f *fakeModelBackend) Embed(_ context.Context, id, m string, _ []string) (modelgw.Embeddings, error) {
	f.calledAccount, f.calledModel = id, m
	return f.embed, nil
}

type recordingTasks struct {
	task    fakeTaskSubmitter
	submits int
}

func (f *recordingTasks) Submit(ctx context.Context, app, profile string, in ChatInput) (string, error) {
	f.submits++
	return f.task.Submit(ctx, app, profile, in)
}
func (f *recordingTasks) Wait(ctx context.Context, id string, d time.Duration) (Task, error) {
	return f.task.Wait(ctx, id, d)
}
func (f *recordingTasks) Events(ctx context.Context, id string, after int64) (<-chan Event, error) {
	return f.task.Events(ctx, id, after)
}

func seedModelRoute(t *testing.T, profile string, targets ...string) string {
	t.Helper()
	ctx := context.Background()
	app := "app-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,$1)`, app); err != nil {
		t.Fatal(err)
	}
	rawKey := "gwk_" + strings.Repeat("a", 32)
	sum := sha256.Sum256([]byte(rawKey))
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO app_keys(id,application_id,prefix,key_hash) VALUES($1,$2,$3,$4)`, randomID(), app, rawKey[:12], sum[:]); err != nil {
		t.Fatal(err)
	}
	profileID := "profile-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO profiles(id,name,kind) VALUES($1,$2,'model')`, profileID, profile); err != nil {
		t.Fatal(err)
	}
	for i, engine := range targets {
		id := "acct-" + engine + "-" + randomID()
		cfg := []byte(`{"base_url":"http://127.0.0.1:18080/v1"}`)
		if engine == "codex" {
			cfg = []byte(`{}`)
		}
		if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO accounts(id,name,engine,auth_method,config,state_volume,health) VALUES($1,$1,$2,$3,$4,$1,'healthy')`, id, engine, map[bool]string{true: "subscription", false: "none"}[engine == "codex"], cfg); err != nil {
			t.Fatal(err)
		}
		if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)`, app, id); err != nil {
			t.Fatal(err)
		}
		model := "mock-ok"
		if engine == "ollama" {
			model = "nomic-embed-text"
		}
		if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO profile_targets(profile_id,position,engine,model) VALUES($1,$2,$3,$4)`, profileID, i, engine, model); err != nil {
			t.Fatal(err)
		}
	}
	return rawKey
}

func modelPost(t *testing.T, ts *httptest.Server, key, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestModelTargetViaMock(t *testing.T) {
	backend := &openAIMockBackend{base: startPythonMockProvider(t)}
	ts, _ := testServerWithModelGW(t, backend)
	key := seedModelRoute(t, "mock-profile", "openai_compatible")
	status, body := modelPost(t, ts, key, "/v1/chat/completions", `{"model":"mock-profile","messages":[{"role":"user","content":"hello"}]}`)
	if status != 200 || !strings.Contains(body, "The mock provider answered.") {
		t.Fatalf("status=%d body=%s", status, body)
	}
	var n int
	if err := apiTestStore.DB.QueryRow(context.Background(), `SELECT count(*) FROM requests WHERE profile='mock-profile' AND kind='chat' AND status='succeeded'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("usage rows=%d err=%v", n, err)
	}
}

func TestMixedProfileFallsBackFromModelToAgent(t *testing.T) {
	backend := &fakeModelBackend{chatErr: &modelgw.HTTPError{StatusCode: 500, Message: "provider failed"}}
	tasks := &recordingTasks{task: *(&fakeTaskSubmitter{task: Task{ID: "task", Status: "succeeded", Text: "agent answer"}})}
	ts, _ := testServerWithModelGW(t, backend, tasks)
	key := seedModelRoute(t, "mixed-profile", "openai_compatible", "codex")
	status, body := modelPost(t, ts, key, "/v1/chat/completions", `{"model":"mixed-profile","messages":[{"role":"user","content":"hello"}]}`)
	if status != 200 || !strings.Contains(body, "agent answer") {
		t.Fatalf("status=%d body=%s", status, body)
	}
	if tasks.submits != 1 {
		t.Fatalf("agent fallbacks=%d", tasks.submits)
	}
}

func TestModelRetryMovesToNextModelTarget(t *testing.T) {
	backend := &fakeModelBackend{chatByAccount: map[string]modelgw.Completion{}, errorByAccount: map[string]error{}}
	ts, _ := testServerWithModelGW(t, backend)
	key := seedModelRoute(t, "model-retry", "openai_compatible")
	var app string
	if err := apiTestStore.DB.QueryRow(context.Background(), `SELECT application_id FROM app_keys WHERE prefix=$1`, key[:12]).Scan(&app); err != nil {
		t.Fatal(err)
	}
	secondID := "acct-openai-compatible-" + randomID()
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO accounts(id,name,engine,auth_method,config,state_volume,health) VALUES($1,$1,'openai_compatible','none',$2,$1,'healthy')`, secondID, []byte(`{"base_url":"http://127.0.0.1"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)`, app, secondID); err != nil {
		t.Fatal(err)
	}
	rows, err := apiTestStore.DB.Query(context.Background(), `SELECT a.id FROM profiles p JOIN profile_targets t ON t.profile_id=p.id JOIN accounts a ON a.engine=t.engine WHERE p.name=$1 ORDER BY t.position,a.id`, "model-retry")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) != 2 {
		t.Fatalf("accounts=%v", ids)
	}
	backend.errorByAccount[ids[0]] = &modelgw.HTTPError{StatusCode: 429, Message: "rate limited"}
	backend.chatByAccount[ids[1]] = modelgw.Completion{ID: "second", Content: "second account answered"}
	status, body := modelPost(t, ts, key, "/v1/chat/completions", `{"model":"model-retry","messages":[{"role":"user","content":"hello"}]}`)
	if status != 200 || !strings.Contains(body, "second account answered") || backend.chatCalls != 2 || backend.calledAccount != ids[1] {
		t.Fatalf("status=%d calls=%d account=%s body=%s", status, backend.chatCalls, backend.calledAccount, body)
	}
}

func TestNoFallbackAfterFirstByte(t *testing.T) {
	backend := &fakeModelBackend{stream: func(emit func(modelgw.StreamDelta) error) (modelgw.Completion, bool, error) {
		if err := emit(modelgw.StreamDelta{Content: "partial"}); err != nil {
			return modelgw.Completion{}, false, err
		}
		return modelgw.Completion{}, true, &modelgw.HTTPError{StatusCode: 500, Message: "late failure"}
	}}
	tasks := &recordingTasks{task: *(&fakeTaskSubmitter{task: Task{ID: "unexpected", Status: "succeeded", Text: "must not run"}})}
	ts, _ := testServerWithModelGW(t, backend, tasks)
	key := seedModelRoute(t, "stream-profile", "openai_compatible")
	status, body := modelPost(t, ts, key, "/v1/chat/completions", `{"model":"stream-profile","stream":true,"messages":[{"role":"user","content":"hello"}]}`)
	if status != 200 || !strings.Contains(body, "partial") {
		t.Fatalf("status=%d body=%s", status, body)
	}
	if tasks.submits != 0 {
		t.Fatalf("fallbacks after first byte=%d", tasks.submits)
	}
}

func TestEmbeddingsViaOllama(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("GW_TEST_BIFROST_URL"))
	if base == "" {
		base = "http://localhost:8080"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 2 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost:11434/api/tags", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Skip("local Ollama is unreachable")
	}
	defer resp.Body.Close()
	var tags struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&tags) != nil {
		t.Skip("local Ollama is unreachable")
	}
	foundModel := false
	for _, m := range tags.Models {
		if strings.HasPrefix(m.Name, "nomic-embed-text") {
			foundModel = true
		}
	}
	if !foundModel {
		t.Skip("Ollama does not have nomic-embed-text installed")
	}
	backend, err := modelgw.NewBifrost(base, os.Getenv("GW_BIFROST_TOKEN"))
	if err != nil {
		t.Skipf("Bifrost is unavailable: %v", err)
	}
	ts, _ := testServerWithModelGW(t, backend)
	accountID := "ollama-" + randomID()
	cfg := json.RawMessage(`{"base_url":"http://host.docker.internal:11434"}`)
	if _, err = apiTestStore.DB.Exec(ctx, `INSERT INTO accounts(id,name,engine,auth_method,config,state_volume) VALUES($1,$1,'ollama','none',$2,$1)`, accountID, cfg); err != nil {
		t.Fatal(err)
	}
	if err = backend.Sync(ctx, modelgw.Account{ID: accountID, Engine: "ollama", AuthMethod: "none", Config: cfg}); err != nil {
		t.Skipf("Bifrost is unreachable: %v", err)
	}
	profile, app, key := "ollama-embed-"+randomID(), "app-"+randomID(), "gwk_"+strings.Repeat("b", 32)
	sum := sha256.Sum256([]byte(key))
	_, _ = apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,$1)`, app)
	_, _ = apiTestStore.DB.Exec(ctx, `INSERT INTO app_keys(id,application_id,prefix,key_hash) VALUES($1,$2,$3,$4)`, randomID(), app, key[:12], sum[:])
	_, _ = apiTestStore.DB.Exec(ctx, `INSERT INTO profiles(id,name,kind) VALUES($1,$2,'model')`, randomID(), profile)
	_, _ = apiTestStore.DB.Exec(ctx, `INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)`, app, accountID)
	_, _ = apiTestStore.DB.Exec(ctx, `INSERT INTO profile_targets(profile_id,position,engine,model) VALUES((SELECT id FROM profiles WHERE name=$1),0,'ollama','nomic-embed-text')`, profile)
	status, body := modelPost(t, ts, key, "/v1/embeddings", `{"model":"`+profile+`","input":"small embedding test"}`)
	if status != 200 || !strings.Contains(body, "embedding") {
		t.Fatalf("status=%d body=%s", status, body)
	}
}

func TestGatewayRunsWithoutBifrost(t *testing.T) {
	tasks := &fakeTaskSubmitter{task: Task{ID: "task", Status: "succeeded", Text: "agent"}}
	s := &Server{Tasks: tasks}
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"agent","messages":[{"role":"user","content":"hi"}]}`))
	r = r.WithContext(context.WithValue(r.Context(), appContextKey{}, "app"))
	w := httptest.NewRecorder()
	s.chatCompletions(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "agent") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestModelEnginesUnavailableWithoutBifrost(t *testing.T) {
	ts, _ := testServerWithModelGW(t, nil)
	key := seedModelRoute(t, "unavailable-model", "openai_compatible")
	status, out := requestJSON(t, http.MethodGet, ts.URL+"/v1/models", key, nil)
	if status != 200 {
		t.Fatalf("models status=%d body=%v", status, out)
	}
	if data, ok := out["data"].([]any); !ok || len(data) != 0 {
		t.Fatalf("model-only profile advertised without Bifrost: %v", out)
	}
	status, body := modelPost(t, ts, key, "/v1/chat/completions", `{"model":"unavailable-model","messages":[{"role":"user","content":"hi"}]}`)
	if status != 503 || !strings.Contains(body, "model_unavailable") {
		t.Fatalf("chat status=%d body=%s", status, body)
	}
}

func ptrInt64(v int64) *int64 { return &v }
