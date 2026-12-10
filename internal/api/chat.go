package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/profiles"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
)

func (s *Server) chatCompletions(w http.ResponseWriter, r *http.Request) {
	var in chatRequest
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Model) == "" || len(in.Messages) == 0 {
		fail(w, r, 400, "invalid_request", "model and messages are required", nil)
		return
	}
	for _, m := range in.Messages {
		if m.Role != "system" && m.Role != "user" && m.Role != "assistant" {
			fail(w, r, 400, "invalid_request", "message role must be system, user, or assistant", nil)
			return
		}
	}
	if s.Tasks == nil {
		fail(w, r, 503, "task_unavailable", "task execution is unavailable", nil)
		return
	}
	var prompt strings.Builder
	for i, m := range in.Messages {
		if i > 0 {
			prompt.WriteString("\n\n")
		}
		prompt.WriteString(m.Role)
		prompt.WriteString(": ")
		prompt.WriteString(m.Content)
	}
	sessionID := r.Header.Get("X-Session-Id")
	if sessionID == "" {
		sessionID = in.User
	}
	if sessionID != "" && s.Store != nil {
		if err := validateSession(r.Context(), s.Store.DB, appID(r), in.Model, sessionID); errors.Is(err, pgx.ErrNoRows) {
			fail(w, r, 404, "not_found", "session not found", nil)
			return
		} else if errors.Is(err, errSessionUnavailable) {
			fail(w, r, 503, "session_account_unavailable", "the account pinned to this session is unavailable", nil)
			return
		} else if err != nil {
			internalError(w, r)
			return
		}
	} // sessions:
	taskID, err := s.Tasks.Submit(r.Context(), appID(r), in.Model, ChatInput{Prompt: prompt.String(), SessionID: sessionID})
	if err != nil {
		taskFailure(w, r, err)
		return
	}
	if in.Stream {
		s.streamChat(w, r, taskID, in.Model)
		return
	}
	task, err := s.Tasks.Wait(r.Context(), taskID, 10*time.Minute)
	if err != nil {
		taskFailure(w, r, err)
		return
	}
	if err := taskError(task); err != nil {
		taskFailure(w, r, err)
		return
	}
	result := chatResponse{ID: completionID(), Object: "chat.completion", Created: time.Now().Unix(), Model: in.Model, Choices: []chatChoice{{Index: 0, Message: &chatMessage{Role: "assistant", Content: task.Text}, FinishReason: stringPtr("stop")}}, Usage: reportedUsage(task)}
	writeJSON(w, 200, result)
}

func (s *Server) streamChat(w http.ResponseWriter, r *http.Request, taskID, model string) {
	events, err := s.Tasks.Events(r.Context(), taskID, 0)
	if err != nil {
		taskFailure(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	type waitResult struct {
		task Task
		err  error
	}
	wait := make(chan waitResult, 1)
	go func() { t, e := s.Tasks.Wait(ctx, taskID, 10*time.Minute); wait <- waitResult{t, e} }()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher, ok := w.(http.Flusher)
	if !ok {
		return
	}
	id, created := completionID(), time.Now().Unix()
	send := func(v any) bool {
		b, e := json.Marshal(v)
		if e != nil {
			return false
		}
		_, e = fmt.Fprintf(w, "data: %s\n\n", b)
		if e == nil {
			flusher.Flush()
		}
		return e == nil
	}
	var completed *waitResult
	sentText := false
	for events != nil || completed == nil {
		select {
		case <-ctx.Done():
			return
		case wr := <-wait:
			completed = &wr
			if wr.err != nil || taskError(wr.task) != nil {
				events = nil
			}
		case ev, open := <-events:
			if !open {
				events = nil
				continue
			}
			if ev.Type != "message" {
				continue
			}
			content := eventText(ev.Data)
			if content == "" {
				continue
			}
			sentText = true
			if !send(chatResponse{ID: id, Object: "chat.completion.chunk", Created: created, Model: model, Choices: []chatChoice{{Index: 0, Delta: &chatDelta{Content: content}}}}) {
				return
			}
		}
	}
	if completed == nil {
		select {
		case wr := <-wait:
			completed = &wr
		case <-ctx.Done():
			return
		}
	}
	if completed.err != nil {
		streamError(w, flusher, r, completed.err)
		return
	}
	if err := taskError(completed.task); err != nil {
		streamError(w, flusher, r, err)
		return
	}
	if !sentText && completed.task.Text != "" {
		_ = send(chatResponse{ID: id, Object: "chat.completion.chunk", Created: created, Model: model, Choices: []chatChoice{{Index: 0, Delta: &chatDelta{Content: completed.task.Text}}}})
	}
	if u := reportedUsage(completed.task); u != nil {
		_ = send(chatResponse{ID: id, Object: "chat.completion.chunk", Created: created, Model: model, Choices: []chatChoice{}, Usage: u})
	}
	_ = send(chatResponse{ID: id, Object: "chat.completion.chunk", Created: created, Model: model, Choices: []chatChoice{{Index: 0, Delta: &chatDelta{}, FinishReason: stringPtr("stop")}}})
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	flusher.Flush()
}

func (s *Server) usableModels(w http.ResponseWriter, r *http.Request) {
	names, err := profiles.Usable(r.Context(), s.Store, appID(r))
	if err != nil {
		internalError(w, r)
		return
	}
	data := make([]map[string]string, 0, len(names))
	for _, name := range names {
		data = append(data, map[string]string{"id": name, "object": "model", "owned_by": "ai-gateway"})
	}
	writeJSON(w, 200, map[string]any{"object": "list", "data": data})
}
func taskFailure(w http.ResponseWriter, r *http.Request, err error) {
	var e *TaskError
	if errors.As(err, &e) {
		status := 502
		if e.Type == "no_eligible_account" {
			status = 503
			if e.Details == nil {
				e.Details = map[string]string{"reason": "no_eligible_account"}
			}
		}
		if e.Type == "session_account_unavailable" {
			status = 503
		}
		typ, message := e.Type, e.Message
		if typ == "" {
			typ = "task_failed"
		}
		if message == "" {
			message = "task execution failed"
		}
		fail(w, r, status, typ, message, e.Details)
		return
	}
	if errors.Is(err, router.ErrNoEligibleAccount) {
		fail(w, r, 503, "no_eligible_account", "no eligible account can run this request", map[string]string{"reason": "no_eligible_account"})
		return
	}
	fail(w, r, 502, "task_failed", "task execution failed", nil)
}
func streamError(w http.ResponseWriter, f http.Flusher, r *http.Request, err error) {
	var e *TaskError
	out := apiError{Type: "task_failed", Message: "task execution failed", RequestID: requestIDFrom(r)}
	if errors.As(err, &e) {
		if e.Type == "no_eligible_account" && e.Details == nil {
			e.Details = map[string]string{"reason": "no_eligible_account"}
		}
		out = apiError{Type: e.Type, Message: e.Message, RequestID: requestIDFrom(r), Details: e.Details}
	} else if errors.Is(err, router.ErrNoEligibleAccount) {
		out = apiError{Type: "no_eligible_account", Message: "no eligible account can run this request", RequestID: requestIDFrom(r), Details: map[string]string{"reason": "no_eligible_account"}}
	}
	_ = json.NewEncoder(w).Encode(envelope{Error: out})
	f.Flush()
}
func reportedUsage(t Task) *chatUsage {
	if t.InputTokens == nil && t.OutputTokens == nil {
		return nil
	}
	u := &chatUsage{}
	if t.InputTokens != nil {
		u.PromptTokens = *t.InputTokens
	}
	if t.OutputTokens != nil {
		u.CompletionTokens = *t.OutputTokens
	}
	u.TotalTokens = u.PromptTokens + u.CompletionTokens
	return u
}
func eventText(v any) string {
	if text, ok := v.(string); ok {
		return text
	}
	if m, ok := v.(map[string]any); ok {
		if text, ok := m["text"].(string); ok {
			return text
		}
		if text, ok := m["content"].(string); ok {
			return text
		}
	}
	return ""
}
