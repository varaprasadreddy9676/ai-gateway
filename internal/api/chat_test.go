package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeTaskSubmitter struct {
	appID, profile string
	input          ChatInput
	task           Task
	events         []Event
	submitErr      error
}

func (f *fakeTaskSubmitter) Submit(_ context.Context, appID, profile string, input ChatInput) (string, error) {
	f.appID, f.profile, f.input = appID, profile, input
	if f.submitErr != nil {
		return "", f.submitErr
	}
	return "task-1", nil
}
func (f *fakeTaskSubmitter) Wait(_ context.Context, _ string, _ time.Duration) (Task, error) {
	return f.task, nil
}
func (f *fakeTaskSubmitter) Events(_ context.Context, _ string, _ int64) (<-chan Event, error) {
	ch := make(chan Event, len(f.events))
	for _, event := range f.events {
		ch <- event
	}
	close(ch)
	return ch, nil
}

func TestChatCompletionsViaAgent(t *testing.T) {
	inputTokens, outputTokens := int64(7), int64(3)
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "non_stream", true: "stream"}[stream], func(t *testing.T) {
			fake := &fakeTaskSubmitter{task: Task{ID: "task-1", Status: "succeeded", Text: "hello", InputTokens: &inputTokens, OutputTokens: &outputTokens}, events: []Event{{Type: "message", Data: "hello"}}}
			s := &Server{Tasks: fake}
			body := `{"model":"chat-fast","messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hello?"}],"stream":` + map[bool]string{false: "false", true: "true"}[stream] + `}`
			r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
			r = r.WithContext(context.WithValue(r.Context(), appContextKey{}, "app-1"))
			r = contextWithID(r, "request-1")
			w := httptest.NewRecorder()
			s.chatCompletions(w, r)
			if fake.appID != "app-1" || fake.profile != "chat-fast" || fake.input.Prompt != "system: be brief\n\nuser: hello?" {
				t.Fatalf("bad task input: %+v", fake)
			}
			if !stream {
				if w.Code != 200 {
					t.Fatalf("status %d: %s", w.Code, w.Body.String())
				}
				var got chatResponse
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if got.Choices[0].Message.Content != "hello" || got.Usage == nil || got.Usage.TotalTokens != 10 {
					t.Fatalf("unexpected completion: %+v", got)
				}
				return
			}
			if w.Code != 200 || !strings.Contains(w.Body.String(), "chat.completion.chunk") || !strings.Contains(w.Body.String(), "hello") || !strings.Contains(w.Body.String(), "[DONE]") {
				t.Fatalf("bad SSE response %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestChatCompletionForwardsSessionID(t *testing.T) {
	fake := &fakeTaskSubmitter{task: Task{Status: "succeeded", Text: "continued"}}
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"chat-fast","messages":[{"role":"user","content":"continue"}]}`))
	r.Header.Set("X-Session-Id", "session-header")
	r = r.WithContext(context.WithValue(r.Context(), appContextKey{}, "app-1"))
	w := httptest.NewRecorder()
	(&Server{Tasks: fake}).chatCompletions(w, r)
	if fake.input.SessionID != "session-header" {
		t.Fatalf("session id=%q", fake.input.SessionID)
	}
}

func TestChatCompletionUsesUserAsSessionID(t *testing.T) {
	fake := &fakeTaskSubmitter{task: Task{Status: "succeeded", Text: "continued"}}
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"chat-fast","user":"session-user","messages":[{"role":"user","content":"continue"}]}`))
	r = r.WithContext(context.WithValue(r.Context(), appContextKey{}, "app-1"))
	w := httptest.NewRecorder()
	(&Server{Tasks: fake}).chatCompletions(w, r)
	if fake.input.SessionID != "session-user" {
		t.Fatalf("session id=%q", fake.input.SessionID)
	}
}

func TestChatFallbackKeepsSession(t *testing.T) {
	fake := &fakeTaskSubmitter{task: Task{Status: "succeeded", Text: "continued"}}
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	r.Header.Set("X-Session-Id", "fallback-session")
	r = r.WithContext(context.WithValue(r.Context(), appContextKey{}, "app-1"))
	(&Server{Tasks: fake}).agentFallback(httptest.NewRecorder(), r, chatRequest{Model: "chat-fast", Messages: []chatMessage{{Role: "user", Content: json.RawMessage(`"continue"`)}}})
	if fake.input.SessionID != "fallback-session" {
		t.Fatalf("fallback session id=%q", fake.input.SessionID)
	}
}

func TestErrorEnvelope(t *testing.T) {
	s := &Server{}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	s.Handler().ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var got envelope
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Error.Type != "unauthorized" || got.Error.RequestID == "" || w.Header().Get("X-Request-ID") == "" {
		t.Fatalf("incomplete error envelope: %+v", got.Error)
	}
}
