package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
	"github.com/varaprasadreddy9676/ai-gateway/internal/profiles"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
	"github.com/varaprasadreddy9676/ai-gateway/internal/usage"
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
	autoInject := strings.TrimSpace(r.Header.Get("x-bf-prompt-cache-auto-inject"))
	if autoInject != "" && autoInject != "true" && autoInject != "false" {
		fail(w, r, 400, "invalid_request", "x-bf-prompt-cache-auto-inject must be true or false", nil)
		return
	}
	for _, m := range in.Messages {
		if m.Role != "system" && m.Role != "user" && m.Role != "assistant" && m.Role != "developer" && m.Role != "tool" {
			fail(w, r, 400, "invalid_request", "message role must be system, user, assistant, developer, or tool", nil)
			return
		}
		if len(m.Content) == 0 && len(m.ToolCalls) == 0 {
			fail(w, r, 400, "invalid_request", "message content is required", nil)
			return
		}
		if len(m.Content) > 0 && !validChatContent(m.Content) {
			fail(w, r, 400, "invalid_request", "message content must be a string or an array of content parts", nil)
			return
		}
	}
	if len(in.Tools) > 0 {
		var tools []json.RawMessage
		if err := json.Unmarshal(in.Tools, &tools); err != nil || len(tools) == 0 {
			fail(w, r, 400, "invalid_request", "tools must be a non-empty JSON array", nil)
			return
		}
	}
	if len(in.ResponseFormat) > 0 {
		var format struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(in.ResponseFormat, &format); err != nil || (format.Type != "text" && format.Type != "json_object" && format.Type != "json_schema") {
			fail(w, r, 400, "invalid_request", "response_format.type must be text, json_object, or json_schema", nil)
			return
		}
	}
	if err := s.admitKey(r.Context(), r); err != nil {
		if keyRateFailure(w, r, err) {
			return
		}
		internalError(w, r)
		return
	}
	if s.Store != nil && s.Store.DB != nil {
		chatReqs := chatCapabilityRequirements(in)
		if len(chatReqs) > 0 {
			if comp, compErr := profiles.CheckCompatibility(r.Context(), s.Store, in.Model, chatReqs); compErr == nil && comp.ProfileExists && comp.HasModelEngineTarget && comp.CompatibleTargets == 0 {
				fail(w, r, http.StatusUnprocessableEntity, "incompatible_profile", "no target in profile satisfies requested chat capabilities", map[string]any{
					"required":          comp.Required,
					"missing_by_target": comp.MissingByTarget,
				})
				return
			}
		}
		candidate, _, routeErr := router.SelectCompatible(r.Context(), s.Store.DB, appID(r), in.Model, nil, chatReqs)
		if errors.Is(routeErr, router.ErrPolicyDenied) {
			policyDenied(w, r, routeErr)
			return
		}
		if routeErr == nil && isModelEngine(candidate.Engine) {
			s.modelChat(w, r, in, candidate, autoInject, chatReqs)
			return
		}
	}
	if modelOnlyFeatures(in) {
		fail(w, r, 400, "unsupported_feature", "tools and structured response formats require a model-engine target", nil)
		return
	}
	if messagesHaveNonText(in.Messages) {
		fail(w, r, 400, "unsupported_content", "agent targets support text message content only", nil)
		return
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
		prompt.WriteString(chatContentText(m.Content))
	}
	sessionID := chatSessionID(r, in)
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
	}
	taskID, err := s.Tasks.Submit(r.Context(), appID(r), in.Model, ChatInput{Prompt: prompt.String(), SessionID: sessionID})
	if err != nil {
		s.taskFailure(w, r, err)
		return
	}
	s.saveTaskClientRequestID(r, taskID)
	s.maybeBudgetAlert(r.Context(), appID(r))
	if in.Stream {
		s.streamChat(w, r, taskID, in.Model)
		return
	}
	task, err := s.Tasks.Wait(r.Context(), taskID, 10*time.Minute)
	if err != nil {
		s.taskFailure(w, r, err)
		return
	}
	if err := taskError(task); err != nil {
		s.taskFailure(w, r, err)
		return
	}
	result := chatResponse{ID: completionID(), Object: "chat.completion", Created: time.Now().Unix(), Model: in.Model, Choices: []chatChoice{{Index: 0, Message: &chatOutMessage{Role: "assistant", Content: task.Text}, FinishReason: stringPtr("stop")}}, Usage: reportedUsage(task)}
	writeJSON(w, 200, result)
}

func (s *Server) modelChat(w http.ResponseWriter, r *http.Request, in chatRequest, candidate router.Candidate, autoInject string, requiredCaps []string) {
	if s.ModelGW == nil {
		fail(w, r, 503, "model_unavailable", "model engines are unavailable because Bifrost is not configured", nil)
		return
	}
	done, ok := s.reserveSpend(w, r)
	if !ok {
		return
	}
	defer done()
	messages := make([]modelgw.Message, len(in.Messages))
	for i, m := range in.Messages {
		messages[i] = modelgw.Message{Role: m.Role, Content: chatContentText(m.Content), ContentRaw: m.Content, ToolCalls: m.ToolCalls, ToolCallID: m.ToolCallID, Name: m.Name}
	}
	options := chatOptions(in, autoInject)
	tried := map[string]bool{}
	for {
		if r.Context().Err() != nil {
			// Cancelled or past its deadline: no further attempt may start.
			modelFailure(w, r, r.Context().Err())
			return
		}
		if !isModelEngine(candidate.Engine) {
			s.agentFallback(w, r, in)
			return
		}
		tried[candidate.AccountID] = true
		attemptStarted := time.Now()
		if in.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Connection", "keep-alive")
			flusher, ok := w.(http.Flusher)
			if !ok {
				fail(w, r, 500, "stream_unavailable", "streaming is unavailable", nil)
				return
			}
			id, created := completionID(), time.Now().Unix()
			var streamed strings.Builder
			result, sent, err := s.ModelGW.ChatStream(r.Context(), candidate.AccountID, candidate.Model, messages, options, func(delta modelgw.StreamDelta) error {
				streamed.WriteString(delta.Content)
				if delta.Content == "" && len(delta.ToolCalls) == 0 {
					return nil
				}
				return writeStreamChunk(w, flusher, chatResponse{ID: id, Object: "chat.completion.chunk", Created: created, Model: in.Model, Choices: []chatChoice{{Index: 0, Delta: &chatDelta{Content: delta.Content, ToolCalls: delta.ToolCalls}}}})
			})
			if err != nil {
				if retryableModelError(err) {
					_ = router.RecordFailure(r.Context(), s.Store.DB, candidate.AccountID, retryAfter(err))
					s.recordModelUsage(r, in.Model, candidate, attemptStarted, "failed", err, result.Usage, map[string]any{"messages": messages}, streamed.String())
					if !sent && r.Context().Err() == nil {
						next, _, routeErr := router.SelectCompatible(r.Context(), s.Store.DB, appID(r), in.Model, tried, requiredCaps)
						if routeErr == nil {
							candidate = next
							continue
						}
					}
				} else {
					s.recordModelUsage(r, in.Model, candidate, attemptStarted, "failed", err, result.Usage, map[string]any{"messages": messages}, streamed.String())
				}
				if sent {
					streamError(w, flusher, r, err)
				} else {
					modelFailure(w, r, err)
				}
				return
			}
			if problem := checkStructuredOutput(in.ResponseFormat, streamed.String(), result.FinishReason); problem != nil {
				// Streamed data was provisional; the terminal event says it did not validate.
				s.recordModelUsage(r, in.Model, candidate, attemptStarted, "failed", errors.New(problem.Type), result.Usage, map[string]any{"messages": messages}, "")
				streamError(w, flusher, r, &TaskError{Type: problem.Type, Message: problem.Message, Details: map[string]string{"location": problem.Location}})
				return
			}
			_ = sent
			if u := reportedModelUsage(result.Usage); u != nil {
				_ = writeStreamChunk(w, flusher, chatResponse{ID: id, Object: "chat.completion.chunk", Created: created, Model: in.Model, Choices: []chatChoice{}, Usage: u})
			}
			finish := result.FinishReason
			if finish == "" {
				finish = "stop"
			}
			_ = writeStreamChunk(w, flusher, chatResponse{ID: id, Object: "chat.completion.chunk", Created: created, Model: in.Model, Choices: []chatChoice{{Index: 0, Delta: &chatDelta{}, FinishReason: &finish}}})
			_, _ = fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()
			s.recordModelUsage(r, in.Model, candidate, attemptStarted, "succeeded", nil, result.Usage, map[string]any{"messages": messages}, streamed.String())
			return
		}
		result, err := s.ModelGW.Chat(r.Context(), candidate.AccountID, candidate.Model, messages, options)
		if err != nil {
			if retryableModelError(err) && r.Context().Err() == nil {
				_ = router.RecordFailure(r.Context(), s.Store.DB, candidate.AccountID, retryAfter(err))
				s.recordModelUsage(r, in.Model, candidate, attemptStarted, "failed", err, modelgw.Usage{}, map[string]any{"messages": messages}, "")
				next, _, routeErr := router.SelectCompatible(r.Context(), s.Store.DB, appID(r), in.Model, tried, requiredCaps)
				if routeErr == nil {
					candidate = next
					continue
				}
			} else {
				s.recordModelUsage(r, in.Model, candidate, attemptStarted, "failed", err, modelgw.Usage{}, map[string]any{"messages": messages}, "")
			}
			modelFailure(w, r, err)
			return
		}
		if problem := checkStructuredOutput(in.ResponseFormat, result.Content, result.FinishReason); problem != nil {
			// The tokens were spent, but the promised output is not valid: never return it as a success.
			s.recordModelUsage(r, in.Model, candidate, attemptStarted, "failed", errors.New(problem.Type), result.Usage, map[string]any{"messages": messages}, "")
			problem.write(w, r)
			return
		}
		s.recordModelUsage(r, in.Model, candidate, attemptStarted, "succeeded", nil, result.Usage, map[string]any{"messages": messages}, result.Content)
		u := reportedModelUsage(result.Usage)
		finish := result.FinishReason
		if finish == "" {
			finish = "stop"
		}
		writeJSON(w, 200, chatResponse{ID: result.ID, Object: "chat.completion", Created: time.Now().Unix(), Model: in.Model, Choices: []chatChoice{{Index: 0, Message: &chatOutMessage{Role: "assistant", Content: result.Content, ToolCalls: result.ToolCalls}, FinishReason: &finish}}, Usage: u})
		return
	}
}

func (s *Server) agentFallback(w http.ResponseWriter, r *http.Request, in chatRequest) {
	if modelOnlyFeatures(in) {
		fail(w, r, 400, "unsupported_feature", "tools and structured response formats require a model-engine target", nil)
		return
	}
	if messagesHaveNonText(in.Messages) {
		fail(w, r, 400, "unsupported_content", "agent targets support text message content only", nil)
		return
	}
	if s.Tasks == nil {
		fail(w, r, 503, "task_unavailable", "no eligible model account succeeded and task execution is unavailable", nil)
		return
	}
	taskID, err := s.Tasks.Submit(r.Context(), appID(r), in.Model, ChatInput{Prompt: messagesPrompt(in.Messages), SessionID: chatSessionID(r, in)})
	if err != nil {
		s.taskFailure(w, r, err)
		return
	}
	s.saveTaskClientRequestID(r, taskID)
	s.maybeBudgetAlert(r.Context(), appID(r))
	if in.Stream {
		s.streamChat(w, r, taskID, in.Model)
		return
	}
	task, err := s.Tasks.Wait(r.Context(), taskID, 10*time.Minute)
	if err != nil {
		s.taskFailure(w, r, err)
		return
	}
	if err = taskError(task); err != nil {
		s.taskFailure(w, r, err)
		return
	}
	writeJSON(w, 200, chatResponse{ID: completionID(), Object: "chat.completion", Created: time.Now().Unix(), Model: in.Model, Choices: []chatChoice{{Index: 0, Message: &chatOutMessage{Role: "assistant", Content: task.Text}, FinishReason: stringPtr("stop")}}, Usage: reportedUsage(task)})
}

// chatOptions turns the request's OpenAI-compatible options into the model gateway's options.
func chatOptions(in chatRequest, promptCacheAutoInject string) modelgw.ChatOptions {
	return modelgw.ChatOptions{
		PromptCacheAutoInject: promptCacheAutoInject,
		MaxTokens:             in.MaxTokens,
		Temperature:           in.Temperature,
		TopP:                  in.TopP,
		Stop:                  in.Stop,
		Seed:                  in.Seed,
		StreamOptions:         in.StreamOptions,
		Tools:                 in.Tools,
		ToolChoice:            in.ToolChoice,
		ParallelToolCalls:     in.ParallelToolCalls,
		ResponseFormat:        in.ResponseFormat,
	}
}

// modelOnlyFeatures reports whether the request needs a model-engine target. CLI agents cannot
// honour tool definitions or a structured response format, so fail clearly instead of silently
// dropping them.
func modelOnlyFeatures(in chatRequest) bool {
	if len(in.Tools) > 0 {
		return true
	}
	if len(in.ResponseFormat) == 0 {
		return false
	}
	var format struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(in.ResponseFormat, &format) != nil {
		return false
	}
	return format.Type == "json_object" || format.Type == "json_schema"
}

// chatContentText flattens a string or OpenAI content-block array to its text parts. Agent
// targets only receive this text; model targets get the original blocks, including cache
// markers.
func chatContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, part := range parts {
		if part.Type == "text" || part.Type == "input_text" {
			b.WriteString(part.Text)
		}
	}
	return b.String()
}

func validChatContent(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return true
	}
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return false
	}
	for _, part := range parts {
		var object map[string]any
		if json.Unmarshal(part, &object) != nil || object == nil {
			return false
		}
	}
	return true
}

// messagesHaveNonText reports whether any message carries a non-text content part, which a
// CLI agent cannot consume.
func messagesHaveNonText(messages []chatMessage) bool {
	for _, message := range messages {
		var text string
		if json.Unmarshal(message.Content, &text) == nil {
			continue
		}
		var parts []struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(message.Content, &parts) != nil {
			continue
		}
		for _, part := range parts {
			if part.Type != "text" && part.Type != "input_text" {
				return true
			}
		}
	}
	return false
}

func chatSessionID(r *http.Request, in chatRequest) string {
	if id := r.Header.Get("X-Session-Id"); id != "" {
		return id
	}
	return in.User
}

func writeStreamChunk(w http.ResponseWriter, f http.Flusher, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(w, "data: %s\n\n", b); err == nil {
		f.Flush()
	}
	return err
}

func messagesPrompt(messages []chatMessage) string {
	var prompt strings.Builder
	for i, m := range messages {
		if i > 0 {
			prompt.WriteString("\n\n")
		}
		prompt.WriteString(m.Role)
		prompt.WriteString(": ")
		prompt.WriteString(chatContentText(m.Content))
	}
	return prompt.String()
}

func isModelEngine(engine string) bool {
	return engines.IsModel(engine)
}

func retryableModelError(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	var e *modelgw.HTTPError
	if errors.As(err, &e) {
		return e.StatusCode == 429 || e.StatusCode >= 500
	}
	return err != nil
}
func retryAfter(err error) time.Duration {
	var e *modelgw.HTTPError
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}
func modelFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(r.Context().Err(), context.DeadlineExceeded) {
		fail(w, r, 504, "deadline_exceeded", "the request deadline passed before the provider answered", nil)
		return
	}
	var e *modelgw.HTTPError
	if errors.As(err, &e) {
		status := 502
		if e.StatusCode == 429 {
			status = 429
		}
		fail(w, r, status, "model_request_failed", "model provider request failed", map[string]any{"status": e.StatusCode})
		return
	}
	fail(w, r, 502, "model_request_failed", "model provider request failed", nil)
}
func reportedModelUsage(u modelgw.Usage) *chatUsage {
	if u.InputTokens == nil && u.OutputTokens == nil && u.CachedReadTokens == nil && u.CachedWriteTokens == nil {
		return nil
	}
	out := &chatUsage{}
	if u.InputTokens != nil {
		out.PromptTokens = *u.InputTokens
	}
	if u.OutputTokens != nil {
		out.CompletionTokens = *u.OutputTokens
	}
	out.TotalTokens = out.PromptTokens + out.CompletionTokens
	if u.CachedReadTokens != nil || u.CachedWriteTokens != nil {
		out.PromptTokensDetails = &chatPromptTokenDetails{
			CachedReadTokens:  u.CachedReadTokens,
			CachedWriteTokens: u.CachedWriteTokens,
		}
	}
	return out
}
func (s *Server) recordModelUsage(r *http.Request, profile string, c router.Candidate, started time.Time, status string, runErr error, u modelgw.Usage, requestContent any, responseText string) {
	s.recordUsage(r, "chat", profile, c, started, status, runErr, u, requestContent, responseText)
}

// recordUsage stores one attempt. kind is the operation (chat, embedding, ...); the attempt shares the
// logical request id of its HTTP request, and a repeated delivery of the same attempt is ignored.
func (s *Server) recordUsage(r *http.Request, kind, profile string, c router.Candidate, started time.Time, status string, runErr error, u modelgw.Usage, requestContent any, responseText string) {
	var errorJSON any
	if runErr != nil {
		errorJSON = mustJSON(map[string]string{"message": runErr.Error()})
	}
	var requestBody, responseBody any
	if gatewayBodiesEnabled() && requestContent != nil && !s.metadataOnly(r) {
		requestBody = mustJSON(requestContent)
		if responseText != "" || status == "succeeded" {
			responseBody = mustJSON(map[string]string{"text": responseText})
		}
	}
	var reasoningVal int64
	var inVal, outVal, cachedVal int64
	if u.InputTokens != nil {
		inVal = *u.InputTokens
	}
	if u.OutputTokens != nil {
		outVal = *u.OutputTokens
	}
	if u.CachedReadTokens != nil {
		cachedVal = *u.CachedReadTokens
	}
	if u.ReasoningTokens != nil {
		reasoningVal = *u.ReasoningTokens
	}
	cost := usage.ComputeCost(r.Context(), s.Store.DB, c.Engine, c.Model, started, usage.TokenCounts{
		InputTokens:       inVal,
		OutputTokens:      outVal,
		CachedInputTokens: cachedVal,
		ReasoningTokens:   reasoningVal,
		BreakdownIncluded: true,
	}, u.CostUSD, "", false)
	var units *int64
	unit := ""
	switch kind {
	case "embedding":
		units, unit = u.InputTokens, "input_tokens"
	default:
		if u.InputTokens != nil || u.OutputTokens != nil {
			total := inVal + outVal
			units, unit = &total, "tokens"
		}
	}
	var logicalID any
	if id := requestIDFrom(r); id != "" {
		logicalID = id
	}
	// A client that disconnects must still leave its usage record, so this is not tied to the request context.
	usageCtx, usageCancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer usageCancel()
	_, insertErr := s.Store.DB.Exec(usageCtx, `INSERT INTO requests(application_id,profile,kind,engine,account_id,model,started_at,duration_ms,status,error,input_tokens,output_tokens,cached_read_tokens,cached_write_tokens,cached_input_tokens,reasoning_tokens,cost_micros,cost_usd,cost_basis,usage_source,reported_at,request_body,response_body,units,unit,logical_request_id,correlation_id) VALUES($1,$2,$22,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$26,$15,$16,$17,$18,$19,$20,$21,$23,$24,$25,$27) ON CONFLICT DO NOTHING`,
		appID(r), profile, c.Engine, c.AccountID, c.Model, started, time.Since(started).Milliseconds(), status, errorJSON,
		u.InputTokens, u.OutputTokens, u.CachedReadTokens, u.CachedWriteTokens, u.CachedReadTokens,
		cost.CostMicros, cost.CostUSD, cost.CostBasis, cost.UsageSource, cost.ReportedAt, requestBody, responseBody, kind, units, nullIfEmpty(unit), logicalID, u.ReasoningTokens, correlationID(r))
	if insertErr != nil {
		slog.Error("usage record failed", "kind", kind, "profile", profile, "request_id", requestIDFrom(r), "error", insertErr)
		if s.Metrics != nil {
			s.Metrics.RecordProviderError(c.Engine, "usage_record_failed")
		}
	}
	if s.Metrics != nil {
		s.Metrics.RecordTokens(appID(r), profile, c.Engine, inVal, outVal)
		if cost.CostUSD != nil {
			s.Metrics.RecordCost(appID(r), profile, c.Engine, *cost.CostUSD)
		} else if u.CostUSD != nil {
			s.Metrics.RecordCost(appID(r), profile, c.Engine, *u.CostUSD)
		}
		if status != "succeeded" {
			s.Metrics.RecordProviderError(c.Engine, "chat_error")
		}
	}
	s.maybeBudgetAlert(r.Context(), appID(r))
}

func (s *Server) streamChat(w http.ResponseWriter, r *http.Request, taskID, model string) {
	events, err := s.Tasks.Events(r.Context(), taskID, 0)
	if err != nil {
		s.taskFailure(w, r, err)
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
	data := make([]map[string]any, 0, len(names))
	for _, name := range names {
		if s.ModelGW == nil {
			var hasAgent bool
			if err := s.Store.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM profiles p JOIN profile_targets t ON t.profile_id=p.id JOIN accounts a ON a.engine=t.engine JOIN application_accounts aa ON aa.application_id=$1 WHERE p.name=$2 AND t.engine = ANY($3) AND (t.account_id IS NULL OR t.account_id=a.id))`, appID(r), name, engines.CLIEngineNames()).Scan(&hasAgent); err != nil {
				internalError(w, r)
				return
			}
			if !hasAgent {
				continue
			}
		}
		entry := map[string]any{"id": name, "object": "model", "owned_by": "ai-gateway"}
		if comp, compErr := profiles.CheckCompatibility(r.Context(), s.Store, name, nil); compErr == nil && comp.ProfileExists {
			entry["capabilities"] = comp.MergedCapabilities
		}
		data = append(data, entry)
	}
	writeJSON(w, 200, map[string]any{"object": "list", "data": data})
}

func chatCapabilityRequirements(in chatRequest) []string {
	var reqs []string
	if len(in.Tools) > 0 {
		reqs = append(reqs, "tools")
	}
	if len(in.ResponseFormat) > 0 {
		var f struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(in.ResponseFormat, &f) == nil && (f.Type == "json_object" || f.Type == "json_schema") {
			reqs = append(reqs, "structuredOutput")
		}
	}
	for _, m := range in.Messages {
		var parts []struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(m.Content, &parts) == nil {
			for _, part := range parts {
				if part.Type == "image_url" || part.Type == "input_image" {
					reqs = append(reqs, "vision")
					break
				}
			}
		}
	}
	return engines.UniqueCapabilities(reqs)
}
func (s *Server) taskFailure(w http.ResponseWriter, r *http.Request, err error) {
	if policyDenied(w, r, err) {
		return
	}
	if budgetFailure(w, r, err) {
		s.maybeBudgetAlert(r.Context(), appID(r))
		return
	}
	if admissionFailure(w, r, err) {
		return
	}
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
		if e.Type == "routing_policy_denied" {
			status = 403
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
	// SSE-framed so OpenAI-compatible clients receive it as an error event.
	payload, _ := json.Marshal(envelope{Error: out})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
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

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// policyDenied answers 403 with a stable, sanitized reason when execution-mode policy removed every
// candidate. It is distinct from no_eligible_account, which means temporary lack of capacity.
func policyDenied(w http.ResponseWriter, r *http.Request, err error) bool {
	if !errors.Is(err, router.ErrPolicyDenied) {
		return false
	}
	fail(w, r, 403, "routing_policy_denied", "the routing policy does not allow any target for this request", map[string]string{"reason": "policy_denied"})
	return true
}

// outputProblem is a failed promise of strict output. It carries a stable type and, for schema
// mismatches, a JSON Pointer to the failing value; it never contains model output.
type outputProblem struct {
	Type     string
	Status   int
	Message  string
	Location string
}

// checkStructuredOutput enforces the output a caller was promised. Syntax mode (json_object)
// guarantees one JSON object; strict json_schema guarantees the schema. A refusal or truncation is
// reported as such instead of as an invalid document. Requests without such a format are not checked.
func checkStructuredOutput(format json.RawMessage, content, finish string) *outputProblem {
	if len(format) == 0 {
		return nil
	}
	var f struct {
		Type       string `json:"type"`
		JSONSchema struct {
			Strict *bool           `json:"strict"`
			Schema json.RawMessage `json:"schema"`
		} `json:"json_schema"`
	}
	if json.Unmarshal(format, &f) != nil {
		return nil
	}
	promised := f.Type == "json_object" || (f.Type == "json_schema" && f.JSONSchema.Strict != nil && *f.JSONSchema.Strict)
	if !promised {
		return nil
	}
	switch finish {
	case "content_filter":
		return &outputProblem{Type: "model_refusal", Status: 422, Message: "the model refused or filtered the response"}
	case "length":
		return &outputProblem{Type: "output_truncated", Status: 502, Message: "the response was cut off before the structured output was complete"}
	}
	if f.Type == "json_object" {
		var v any
		if err := json.Unmarshal([]byte(content), &v); err != nil {
			return &outputProblem{Type: "invalid_model_output", Status: 502, Message: "the response is not valid JSON"}
		}
		if _, ok := v.(map[string]any); !ok {
			return &outputProblem{Type: "invalid_model_output", Status: 502, Message: "the response is valid JSON but not an object"}
		}
		return nil
	}
	if len(f.JSONSchema.Schema) == 0 {
		return nil
	}
	if p := runner.ValidateInstance(f.JSONSchema.Schema, []byte(content)); p != nil {
		msg := "the response does not match the requested schema"
		if p.Reason == "invalid_json" {
			msg = "the response is not valid JSON"
		}
		return &outputProblem{Type: "invalid_model_output", Status: 502, Message: msg, Location: p.Location}
	}
	return nil
}

func (p *outputProblem) write(w http.ResponseWriter, r *http.Request) {
	details := map[string]any{}
	if p.Location != "" {
		details["location"] = p.Location
	}
	fail(w, r, p.Status, p.Type, p.Message, details)
}
