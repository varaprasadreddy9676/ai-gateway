package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

func TestModelChatForwardsToolsAndReturnsToolCalls(t *testing.T) {
	toolCalls := json.RawMessage(`[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"x\"}"}}]`)
	backend := &fakeModelBackend{chat: modelgw.Completion{ID: "cmpl-1", ToolCalls: toolCalls, FinishReason: "tool_calls"}}
	ts, _ := testServerWithModelGW(t, backend)
	profile := "tools-" + randomID()
	key := seedModelRoute(t, profile, "openai_compatible")
	body := `{"model":"` + profile + `","messages":[{"role":"user","content":"find x"}],` +
		`"tools":[{"type":"function","function":{"name":"lookup","description":"look up","parameters":{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}}}],` +
		`"tool_choice":"auto","response_format":{"type":"json_schema","json_schema":{"name":"answer","schema":{"type":"object"}}},"temperature":0.2}`

	status, response := modelPost(t, ts, key, "/v1/chat/completions", body)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, response)
	}
	for _, want := range []string{`"tool_calls"`, `"name":"lookup"`, `"finish_reason":"tool_calls"`} {
		if !strings.Contains(response, want) {
			t.Fatalf("response missing %s: %s", want, response)
		}
	}
	if len(backend.gotOptions.Tools) == 0 || len(backend.gotOptions.ResponseFormat) == 0 || len(backend.gotOptions.ToolChoice) == 0 {
		t.Fatalf("options not forwarded: %+v", backend.gotOptions)
	}
	if backend.gotOptions.Temperature == nil || *backend.gotOptions.Temperature != 0.2 {
		t.Fatalf("temperature not forwarded: %+v", backend.gotOptions.Temperature)
	}
	if len(backend.gotMessages) != 1 || backend.gotMessages[0].Role != "user" {
		t.Fatalf("messages not forwarded: %+v", backend.gotMessages)
	}
}

func TestChatToolsRejectedForAgentTarget(t *testing.T) {
	backend := &fakeModelBackend{}
	ts, _ := testServerWithModelGW(t, backend)
	profile := "agent-tools-" + randomID()
	key := seedModelRoute(t, profile, "codex")
	status, response := modelPost(t, ts, key, "/v1/chat/completions",
		`{"model":"`+profile+`","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"x","parameters":{}}}]}`)
	if status != http.StatusBadRequest || !strings.Contains(response, "model-engine target") {
		t.Fatalf("status=%d body=%s", status, response)
	}
	if backend.chatCalls != 0 {
		t.Fatalf("agent target reached the model backend: %d calls", backend.chatCalls)
	}
}

func TestModelChatStreamsToolCallDeltas(t *testing.T) {
	toolDelta := json.RawMessage(`[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":""}}]`)
	backend := &fakeModelBackend{stream: func(emit func(modelgw.StreamDelta) error) (modelgw.Completion, bool, error) {
		if err := emit(modelgw.StreamDelta{ToolCalls: toolDelta}); err != nil {
			return modelgw.Completion{}, false, err
		}
		return modelgw.Completion{FinishReason: "tool_calls"}, true, nil
	}}
	ts, _ := testServerWithModelGW(t, backend)
	profile := "stream-tools-" + randomID()
	key := seedModelRoute(t, profile, "openai_compatible")
	status, response := modelPost(t, ts, key, "/v1/chat/completions",
		`{"model":"`+profile+`","stream":true,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{}}}]}`)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, response)
	}
	for _, want := range []string{`"tool_calls"`, `"name":"lookup"`, `"finish_reason":"tool_calls"`, "[DONE]"} {
		if !strings.Contains(response, want) {
			t.Fatalf("stream missing %s: %s", want, response)
		}
	}
	if len(backend.gotOptions.Tools) == 0 {
		t.Fatal("tools not forwarded on the streaming path")
	}
}

func TestInvalidToolAndResponseFormatRequests(t *testing.T) {
	ts, _ := testServerWithModelGW(t, &fakeModelBackend{})
	profile := "invalid-tools-" + randomID()
	key := seedModelRoute(t, profile, "openai_compatible")
	cases := []struct{ name, extra, want string }{
		{"empty tools", `"tools":[]`, "non-empty JSON array"},
		{"unknown response_format", `"response_format":{"type":"xml"}`, "response_format.type"},
		{"bad role", `"messages":[{"role":"wizard","content":"hi"}]`, "message role"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"` + profile + `",` + tc.extra
			if tc.name != "bad role" {
				body += `,"messages":[{"role":"user","content":"hi"}]`
			}
			body += `}`
			status, response := modelPost(t, ts, key, "/v1/chat/completions", body)
			if status != http.StatusBadRequest || !strings.Contains(response, tc.want) {
				t.Fatalf("status=%d body=%s", status, response)
			}
		})
	}
}
