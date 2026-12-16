package modelgw

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBifrostAccountSync(t *testing.T) {
	var creates, updates, deletes, keyCreates, keyDeletes int
	var createBody, updateBody, keyBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/config" && r.Method == http.MethodPut {
			w.WriteHeader(200)
			return
		}
		if r.URL.Path == "/api/providers/acct-account-1" && r.Method == http.MethodGet {
			if creates == 0 {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, `{"provider":"acct-account-1"}`)
			return
		}
		if r.URL.Path == "/api/providers" && r.Method == http.MethodPost {
			creates++
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &createBody)
			w.WriteHeader(201)
			return
		}
		if r.URL.Path == "/api/providers/acct-account-1" && r.Method == http.MethodPut {
			updates++
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &updateBody)
			w.WriteHeader(200)
			return
		}
		if r.URL.Path == "/api/providers/acct-account-1/keys" && r.Method == http.MethodGet {
			if keyCreates == 0 {
				_, _ = io.WriteString(w, `{"keys":[]}`)
			} else {
				_, _ = io.WriteString(w, `{"keys":[{"id":"key-id"}]}`)
			}
			return
		}
		if r.URL.Path == "/api/providers/acct-account-1/keys" && r.Method == http.MethodPost {
			keyCreates++
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &keyBody)
			w.WriteHeader(201)
			return
		}
		if r.URL.Path == "/api/providers/acct-account-1/keys/key-id" && r.Method == http.MethodDelete {
			keyDeletes++
			w.WriteHeader(204)
			return
		}
		if r.URL.Path == "/api/providers/acct-account-1" && r.Method == http.MethodDelete {
			deletes++
			w.WriteHeader(204)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	b, err := NewBifrost(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	a := Account{ID: "account-1", Engine: "openai_compatible", AuthMethod: "none", Config: json.RawMessage(`{"base_url":"http://mock:18080/v1"}`)}
	if err = b.Sync(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if creates != 1 {
		t.Fatalf("create calls=%d", creates)
	}
	provider := createBody["provider"]
	if provider != "acct-account-1" {
		t.Fatalf("provider=%v", provider)
	}
	custom := createBody["custom_provider_config"].(map[string]any)
	if custom["base_provider_type"] != "openai" {
		t.Fatalf("custom config=%v", custom)
	}
	if custom["is_key_less"] != true {
		t.Fatalf("local account should be keyless: %v", custom)
	}
	if _, ok := createBody["keys"]; ok {
		t.Fatalf("provider config unexpectedly includes keys: %v", createBody)
	}
	a.AuthMethod = "api_key"
	a.APIKey = "encrypted-key-decrypted-for-provider"
	if err = b.Sync(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if updates != 1 || updateBody["provider"] != nil || keyCreates != 1 || keyDeletes != 0 {
		t.Fatalf("update calls=%d key creates=%d deletes=%d body=%v", updates, keyCreates, keyDeletes, updateBody)
	}
	if keyBody["value"] != "encrypted-key-decrypted-for-provider" {
		t.Fatalf("credential key body=%v", keyBody)
	}
	if err = b.Sync(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if keyCreates != 2 || keyDeletes != 1 {
		t.Fatalf("key replacement create=%d delete=%d", keyCreates, keyDeletes)
	}
	if err = b.Delete(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	if deletes != 1 {
		t.Fatalf("delete calls=%d", deletes)
	}
}

func TestUnavailableBifrostIsExplicit(t *testing.T) {
	if _, err := NewBifrost("", ""); err == nil || !strings.Contains(err.Error(), "BIFROST_URL") {
		t.Fatalf("err=%v", err)
	}
}

func TestBifrostChatForwardsOptionsAndToolCalls(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		_, _ = io.WriteString(w, `{"id":"c1","choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":3,"completion_tokens":4}}`)
	}))
	defer srv.Close()
	b, err := NewBifrost(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	temperature := 0.5
	out, err := b.Chat(context.Background(), "account-1", "gpt-x", []Message{{Role: "user", Content: "hi"}}, ChatOptions{
		Tools:          json.RawMessage(`[{"type":"function","function":{"name":"lookup"}}]`),
		ResponseFormat: json.RawMessage(`{"type":"json_object"}`),
		ToolChoice:     json.RawMessage(`"auto"`),
		Temperature:    &temperature,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got["model"] != "acct-account-1/gpt-x" {
		t.Fatalf("model = %v", got["model"])
	}
	if tools, ok := got["tools"].([]any); !ok || len(tools) != 1 {
		t.Fatalf("tools = %v", got["tools"])
	}
	if format, ok := got["response_format"].(map[string]any); !ok || format["type"] != "json_object" {
		t.Fatalf("response_format = %v", got["response_format"])
	}
	if got["temperature"] != 0.5 {
		t.Fatalf("temperature = %v", got["temperature"])
	}
	if !strings.Contains(string(out.ToolCalls), "call_1") || out.FinishReason != "tool_calls" {
		t.Fatalf("completion = %+v", out)
	}
}

func TestBifrostChatStreamForwardsToolCallDeltas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"id\":\"c1\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"lookup\",\"arguments\":\"\"}}]}}]}\n\n")
		flusher.Flush()
		_, _ = io.WriteString(w, "data: {\"id\":\"c1\",\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	b, err := NewBifrost(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	var deltas []StreamDelta
	out, sent, err := b.ChatStream(context.Background(), "account-1", "gpt-x", []Message{{Role: "user", Content: "hi"}}, ChatOptions{}, func(delta StreamDelta) error {
		deltas = append(deltas, delta)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sent || len(deltas) != 1 || !strings.Contains(string(deltas[0].ToolCalls), "call_1") {
		t.Fatalf("sent=%v deltas=%+v", sent, deltas)
	}
	if out.FinishReason != "tool_calls" {
		t.Fatalf("finish reason = %q", out.FinishReason)
	}
}

func TestBifrostSyncForwardsPromptCacheConfig(t *testing.T) {
	var createBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/config" && r.Method == http.MethodPut:
			w.WriteHeader(200)
		case r.URL.Path == "/api/providers/acct-anthropic-1" && r.Method == http.MethodGet:
			http.NotFound(w, r)
		case r.URL.Path == "/api/providers" && r.Method == http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &createBody)
			w.WriteHeader(201)
		case r.URL.Path == "/api/providers/acct-anthropic-1/keys" && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"keys":[]}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	b, err := NewBifrost(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	account := Account{ID: "anthropic-1", Engine: "anthropic", AuthMethod: "api_key",
		Config: json.RawMessage(`{"prompt_cache":{"auto_inject":true,"ttl":"1h"}}`)}
	if err = b.Sync(context.Background(), account); err != nil {
		t.Fatal(err)
	}
	cache, ok := createBody["prompt_cache"].(map[string]any)
	if !ok || cache["auto_inject"] != true || cache["ttl"] != "1h" {
		t.Fatalf("prompt_cache not forwarded: %v", createBody["prompt_cache"])
	}
}

func TestBifrostChatPromptCachePassthrough(t *testing.T) {
	var gotBody map[string]any
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("x-bf-prompt-cache-auto-inject")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		_, _ = io.WriteString(w, `{"id":"c1","choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":100,"completion_tokens":5,"prompt_tokens_details":{"cached_read_tokens":80,"cached_write_tokens":0}}}`)
	}))
	defer srv.Close()
	b, err := NewBifrost(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	blocks := json.RawMessage(`[{"type":"text","text":"hello","cache_control":{"type":"ephemeral"}}]`)
	out, err := b.Chat(context.Background(), "account-1", "claude", []Message{{Role: "user", ContentRaw: blocks}}, ChatOptions{PromptCacheAutoInject: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if gotHeader != "true" {
		t.Fatalf("prompt cache header = %q", gotHeader)
	}
	messages, _ := gotBody["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("messages = %v", gotBody["messages"])
	}
	content, _ := messages[0].(map[string]any)["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content blocks not forwarded: %v", messages[0])
	}
	if _, ok := content[0].(map[string]any)["cache_control"]; !ok {
		t.Fatalf("cache_control marker lost: %v", content[0])
	}
	if out.Usage.CachedReadTokens == nil || *out.Usage.CachedReadTokens != 80 || out.Usage.CachedWriteTokens == nil {
		t.Fatalf("cached usage = %+v", out.Usage)
	}
}

func TestBifrostSyncForwardsExtraHeaders(t *testing.T) {
	var createBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/config" && r.Method == http.MethodPut:
			w.WriteHeader(200)
		case r.URL.Path == "/api/providers/acct-openai-1" && r.Method == http.MethodGet:
			http.NotFound(w, r)
		case r.URL.Path == "/api/providers" && r.Method == http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &createBody)
			w.WriteHeader(201)
		case r.URL.Path == "/api/providers/acct-openai-1/keys" && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"keys":[]}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	b, _ := NewBifrost(srv.URL, "")
	a := Account{ID: "openai-1", Engine: "openai", AuthMethod: "api_key",
		Config: json.RawMessage(`{"extra_headers":{"HTTP-Referer":"https://example.test","X-Tenant":"acme"}}`)}
	if err := b.Sync(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	network := createBody["network_config"].(map[string]any)
	headers := network["extra_headers"].(map[string]any)
	if headers["HTTP-Referer"] != "https://example.test" || headers["X-Tenant"] != "acme" {
		t.Fatalf("extra headers = %v", headers)
	}
}

func TestUsageFromPreservesReasoningAndCacheBreakdown(t *testing.T) {
	var raw bifrostUsage
	body := `{"prompt_tokens":1000,"completion_tokens":200,"prompt_tokens_details":{"cached_read_tokens":400},"completion_tokens_details":{"reasoning_tokens":0}}`
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	u := usageFrom(raw, nil)
	if u.ReasoningTokens == nil || *u.ReasoningTokens != 0 {
		t.Fatal("an explicit zero must be distinguishable from an omitted breakdown")
	}
	if u.CachedWriteTokens != nil {
		t.Fatal("an omitted breakdown must stay nil")
	}
	if *u.CachedReadTokens != 400 || *u.InputTokens != 1000 || *u.OutputTokens != 200 {
		t.Fatalf("usage=%+v", u)
	}
}
