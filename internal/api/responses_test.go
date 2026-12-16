package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

func in64(v int64) *int64 { return &v }

func TestResponsesNonStreaming(t *testing.T) {
	backend := &fakeModelBackend{chat: modelgw.Completion{ID: "c1", Content: "Hello there", FinishReason: "stop", Usage: modelgw.Usage{InputTokens: in64(1000), OutputTokens: in64(200), CachedReadTokens: in64(400)}}}
	f := newMediaFixtureBackend(t, backend)
	status, body := modelPost(t, f.ts, f.key, "/v1/responses", `{"model":"`+f.profile+`","instructions":"Be brief.","temperature":0,"top_p":0,"max_output_tokens":50,
		"input":[{"role":"user","content":[{"type":"input_text","text":"first"},{"type":"input_image","image_url":"data:image/png;base64,AAAA"},{"type":"input_text","text":"second"}]}]}`)
	if status != 200 {
		t.Fatalf("status=%d %s", status, body)
	}
	var out struct {
		Object string `json:"object"`
		Status string `json:"status"`
		Model  string `json:"model"`
		Store  bool   `json:"store"`
		Output []struct {
			Type    string `json:"type"`
			Role    string `json:"role"`
			Content []struct {
				Type, Text string
			} `json:"content"`
		} `json:"output"`
		Usage struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
			TotalTokens  int64 `json:"total_tokens"`
			Details      struct {
				Cached int64 `json:"cached_tokens"`
			} `json:"input_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out.Object != "response" || out.Status != "completed" || out.Model != f.profile || out.Store {
		t.Fatalf("envelope=%+v", out)
	}
	if len(out.Output) != 1 || out.Output[0].Type != "message" || out.Output[0].Content[0].Text != "Hello there" || out.Output[0].Content[0].Type != "output_text" {
		t.Fatalf("output=%+v", out.Output)
	}
	if out.Usage.InputTokens != 1000 || out.Usage.OutputTokens != 200 || out.Usage.TotalTokens != 1200 || out.Usage.Details.Cached != 400 {
		t.Fatalf("usage=%+v", out.Usage)
	}
	// Mapping: the instructions become the first (system) message and content order is preserved.
	if len(backend.gotMessages) != 2 || backend.gotMessages[0].Role != "system" || backend.gotMessages[0].Content != "Be brief." {
		t.Fatalf("messages=%+v", backend.gotMessages)
	}
	raw := string(backend.gotMessages[1].ContentRaw)
	if strings.Index(raw, "first") > strings.Index(raw, "image_url") || strings.Index(raw, "image_url") > strings.Index(raw, "second") {
		t.Fatalf("content order lost: %s", raw)
	}
	if backend.gotOptions.Temperature == nil || *backend.gotOptions.Temperature != 0 || backend.gotOptions.TopP == nil || *backend.gotOptions.TopP != 0 {
		t.Fatalf("explicit zero sampling values were dropped: %+v", backend.gotOptions)
	}
}

func TestResponsesRejectsUnsupportedFeaturesWithFieldAndNoBilling(t *testing.T) {
	backend := &fakeModelBackend{chat: modelgw.Completion{Content: "x"}}
	f := newMediaFixtureBackend(t, backend)
	cases := []struct{ body, field string }{
		{`"previous_response_id":"resp_1","input":"hi"`, "previous_response_id"},
		{`"conversation":{"id":"c"},"input":"hi"`, "conversation"},
		{`"background":true,"input":"hi"`, "background"},
		{`"tools":[{"type":"web_search"}],"input":"hi"`, "tools[0].type"},
		{`"input":[{"role":"user","content":[{"type":"input_file","file_id":"missing"}]}]`, "input[0].content[0].file_id"},
		{`"input":[{"type":"computer_call"}]`, "input[0].type"},
		{`"reasoning":{"effort":"high"},"input":"hi"`, "reasoning"},
		{`"text":{"format":{"type":"json_schema","name":"x"}},"input":"hi"`, "text.format.schema"},
	}
	for _, c := range cases {
		status, body := modelPost(t, f.ts, f.key, "/v1/responses", `{"model":"`+f.profile+`",`+c.body+`}`)
		if status != 400 || !strings.Contains(body, `"field":"`+c.field+`"`) {
			t.Errorf("%s: status=%d body=%s", c.field, status, body)
		}
	}
	if backend.chatCalls != 0 {
		t.Fatalf("unsupported requests reached the provider %d times", backend.chatCalls)
	}
}

func TestResponsesStructuredOutputIsValidated(t *testing.T) {
	backend := &fakeModelBackend{chat: modelgw.Completion{Content: `{"currency":"EUR"}`, FinishReason: "stop"}}
	f := newMediaFixtureBackend(t, backend)
	req := `{"model":"` + f.profile + `","input":"go","text":{"format":{"type":"json_schema","name":"inv","strict":true,"schema":` + invoiceSchema + `}}}`
	if status, body := modelPost(t, f.ts, f.key, "/v1/responses", req); status != 502 || !strings.Contains(body, "invalid_model_output") {
		t.Fatalf("invalid structured output must fail: %d %s", status, body)
	}
	backend.chat.Content = `{"currency":"EUR","total_minor":5}`
	if status, body := modelPost(t, f.ts, f.key, "/v1/responses", req); status != 200 || !strings.Contains(body, "total_minor") {
		t.Fatalf("valid: %d %s", status, body)
	}
}

func TestResponsesStreamingEventOrder(t *testing.T) {
	backend := &fakeModelBackend{}
	backend.stream = func(emit func(modelgw.StreamDelta) error) (modelgw.Completion, bool, error) {
		_ = emit(modelgw.StreamDelta{Content: "Hel"})
		_ = emit(modelgw.StreamDelta{Content: "lo"})
		return modelgw.Completion{ID: "s", Content: "Hello", FinishReason: "stop", Usage: modelgw.Usage{InputTokens: in64(3), OutputTokens: in64(2)}}, true, nil
	}
	f := newMediaFixtureBackend(t, backend)
	status, body := modelPost(t, f.ts, f.key, "/v1/responses", `{"model":"`+f.profile+`","input":"hi","stream":true}`)
	if status != 200 {
		t.Fatalf("status=%d %s", status, body)
	}
	var events []string
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "event: ") {
			events = append(events, strings.TrimPrefix(line, "event: "))
		}
	}
	want := []string{"response.created", "response.in_progress", "response.output_item.added", "response.content_part.added",
		"response.output_text.delta", "response.output_text.delta", "response.output_text.done", "response.content_part.done",
		"response.output_item.done", "response.completed"}
	if strings.Join(events, ",") != strings.Join(want, ",") {
		t.Fatalf("events:\n got %v\nwant %v", events, want)
	}
	if !strings.Contains(body, `"text":"Hello"`) || !strings.Contains(body, `"total_tokens":5`) {
		t.Fatalf("final text or usage missing: %s", body)
	}
}

func TestResponsesStreamFailureIsAnErrorEventNotCompletion(t *testing.T) {
	backend := &fakeModelBackend{}
	backend.stream = func(emit func(modelgw.StreamDelta) error) (modelgw.Completion, bool, error) {
		_ = emit(modelgw.StreamDelta{Content: `{"currency":"EUR"`})
		return modelgw.Completion{ID: "s", Content: `{"currency":"EUR"}`, FinishReason: "stop"}, true, nil
	}
	f := newMediaFixtureBackend(t, backend)
	_, body := modelPost(t, f.ts, f.key, "/v1/responses", `{"model":"`+f.profile+`","input":"x","stream":true,"text":{"format":{"type":"json_schema","name":"i","strict":true,"schema":`+invoiceSchema+`}}}`)
	if !strings.Contains(body, "event: error") || !strings.Contains(body, "response.failed") || strings.Contains(body, "response.completed") {
		t.Fatalf("expected error then failed, never completed: %s", body)
	}
}
