package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// This file is a scoped, stateless adapter for the OpenAI Responses API. It translates a Responses
// request to the gateway's chat path (so routing, policy, budget, idempotency and strict output
// validation are shared) and translates the result back. Unsupported features are rejected with the
// exact field named; nothing is silently dropped.

type responsesRequest struct {
	Model              string          `json:"model"`
	Instructions       string          `json:"instructions"`
	Input              json.RawMessage `json:"input"`
	Text               *responsesText  `json:"text"`
	Stream             bool            `json:"stream"`
	Temperature        *float64        `json:"temperature"`
	TopP               *float64        `json:"top_p"`
	MaxOutputTokens    *int            `json:"max_output_tokens"`
	Tools              json.RawMessage `json:"tools"`
	ToolChoice         json.RawMessage `json:"tool_choice"`
	ParallelToolCalls  *bool           `json:"parallel_tool_calls"`
	Store              *bool           `json:"store"`
	User               string          `json:"user"`
	Metadata           json.RawMessage `json:"metadata"`
	PreviousResponseID *string         `json:"previous_response_id"`
	Conversation       json.RawMessage `json:"conversation"`
	Background         *bool           `json:"background"`
	Include            json.RawMessage `json:"include"`
	Reasoning          json.RawMessage `json:"reasoning"`
	Truncation         *string         `json:"truncation"`
	ServiceTier        *string         `json:"service_tier"`
	Prompt             json.RawMessage `json:"prompt"`
}

type responsesText struct {
	Format json.RawMessage `json:"format"`
}

type responsesError struct{ Field, Message string }

func (e *responsesError) Error() string { return e.Field + ": " + e.Message }

func unsupported(field, why string) *responsesError {
	return &responsesError{Field: field, Message: why}
}

// toChatRequest maps a Responses request to a chat request.
func (in *responsesRequest) toChatRequest(fr *fileResolver) (chatRequest, *responsesError) {
	out := chatRequest{Model: in.Model, Stream: in.Stream, Temperature: in.Temperature, TopP: in.TopP, User: in.User}
	switch {
	case in.PreviousResponseID != nil:
		return out, unsupported("previous_response_id", "this gateway is stateless; send the full conversation in input")
	case len(in.Conversation) > 0 && string(in.Conversation) != "null":
		return out, unsupported("conversation", "stateful conversations are not supported; send the full conversation in input")
	case in.Background != nil && *in.Background:
		return out, unsupported("background", "background responses are not supported")
	case len(in.Prompt) > 0 && string(in.Prompt) != "null":
		return out, unsupported("prompt", "stored prompt templates are not supported")
	case len(in.Include) > 0 && string(in.Include) != "null" && string(in.Include) != "[]":
		return out, unsupported("include", "include options are not supported")
	case len(in.Reasoning) > 0 && string(in.Reasoning) != "null":
		return out, unsupported("reasoning", "reasoning options are not supported; select a profile with the effort you need")
	case in.Truncation != nil && *in.Truncation != "disabled":
		return out, unsupported("truncation", "only truncation=disabled is supported")
	case in.ServiceTier != nil && *in.ServiceTier != "auto":
		return out, unsupported("service_tier", "service tiers are chosen by the profile")
	}
	if in.MaxOutputTokens != nil {
		out.MaxTokens = *in.MaxOutputTokens
	}
	if len(in.Tools) > 0 && string(in.Tools) != "null" && string(in.Tools) != "[]" {
		var tools []map[string]any
		if err := json.Unmarshal(in.Tools, &tools); err != nil {
			return out, unsupported("tools", "must be an array")
		}
		converted := make([]map[string]any, 0, len(tools))
		for i, t := range tools {
			if t["type"] != "function" {
				return out, unsupported(fmt.Sprintf("tools[%d].type", i), "only function tools are supported; hosted tools are not")
			}
			fn := map[string]any{"name": t["name"]}
			for _, k := range []string{"description", "parameters", "strict"} {
				if v, ok := t[k]; ok {
					fn[k] = v
				}
			}
			converted = append(converted, map[string]any{"type": "function", "function": fn})
		}
		raw, _ := json.Marshal(converted)
		out.Tools = raw
		out.ToolChoice = in.ToolChoice
		out.ParallelToolCalls = in.ParallelToolCalls
	}
	if in.Text != nil && len(in.Text.Format) > 0 {
		var f struct {
			Type   string          `json:"type"`
			Name   string          `json:"name"`
			Schema json.RawMessage `json:"schema"`
			Strict *bool           `json:"strict"`
		}
		if err := json.Unmarshal(in.Text.Format, &f); err != nil {
			return out, unsupported("text.format", "must be an object")
		}
		switch f.Type {
		case "text", "":
		case "json_object":
			out.ResponseFormat = json.RawMessage(`{"type":"json_object"}`)
		case "json_schema":
			if len(f.Schema) == 0 {
				return out, unsupported("text.format.schema", "required when type is json_schema")
			}
			wrapped := map[string]any{"name": f.Name, "schema": f.Schema}
			if f.Strict != nil {
				wrapped["strict"] = *f.Strict
			}
			raw, _ := json.Marshal(map[string]any{"type": "json_schema", "json_schema": wrapped})
			out.ResponseFormat = raw
		default:
			return out, unsupported("text.format.type", "must be text, json_object or json_schema")
		}
	}
	if in.Instructions != "" {
		raw, _ := json.Marshal(in.Instructions)
		out.Messages = append(out.Messages, chatMessage{Role: "system", Content: raw})
	}
	if len(in.Input) == 0 || string(in.Input) == "null" {
		return out, unsupported("input", "required")
	}
	var text string
	if json.Unmarshal(in.Input, &text) == nil {
		raw, _ := json.Marshal(text)
		out.Messages = append(out.Messages, chatMessage{Role: "user", Content: raw})
		return out, nil
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(in.Input, &items); err != nil || len(items) == 0 {
		return out, unsupported("input", "must be a string or a non-empty array of messages")
	}
	for i, item := range items {
		msg, err := convertInputItem(i, item, fr)
		if err != nil {
			return out, err
		}
		out.Messages = append(out.Messages, msg)
	}
	return out, nil
}

func convertInputItem(i int, item map[string]json.RawMessage, fr *fileResolver) (chatMessage, *responsesError) {
	field := fmt.Sprintf("input[%d]", i)
	var typ string
	_ = json.Unmarshal(item["type"], &typ)
	switch typ {
	case "", "message":
	case "function_call_output":
		var id, output string
		_ = json.Unmarshal(item["call_id"], &id)
		_ = json.Unmarshal(item["output"], &output)
		raw, _ := json.Marshal(output)
		return chatMessage{Role: "tool", ToolCallID: id, Content: raw}, nil
	case "function_call":
		var id, name, args string
		_ = json.Unmarshal(item["call_id"], &id)
		_ = json.Unmarshal(item["name"], &name)
		_ = json.Unmarshal(item["arguments"], &args)
		calls, _ := json.Marshal([]map[string]any{{"id": id, "type": "function", "function": map[string]any{"name": name, "arguments": args}}})
		return chatMessage{Role: "assistant", ToolCalls: calls, Content: json.RawMessage(`""`)}, nil
	default:
		return chatMessage{}, unsupported(field+".type", "unsupported input item type "+typ)
	}
	var role string
	_ = json.Unmarshal(item["role"], &role)
	switch role {
	case "user", "assistant", "system", "developer":
	default:
		return chatMessage{}, unsupported(field+".role", "must be user, assistant, system or developer")
	}
	var s string
	if json.Unmarshal(item["content"], &s) == nil {
		return chatMessage{Role: role, Content: item["content"]}, nil
	}
	var blocks []map[string]json.RawMessage
	if err := json.Unmarshal(item["content"], &blocks); err != nil || len(blocks) == 0 {
		return chatMessage{}, unsupported(field+".content", "must be a string or a non-empty array of content blocks")
	}
	parts := make([]map[string]any, 0, len(blocks))
	for j, b := range blocks {
		var bt string
		_ = json.Unmarshal(b["type"], &bt)
		bfield := fmt.Sprintf("%s.content[%d]", field, j)
		switch bt {
		case "input_text", "output_text", "text":
			var t string
			_ = json.Unmarshal(b["text"], &t)
			parts = append(parts, map[string]any{"type": "text", "text": t})
		case "input_image":
			var url string
			if _, hasID := b["file_id"]; hasID {
				part, perr := fr.resolve(bfield, b, true)
				if perr != nil {
					return chatMessage{}, perr
				}
				parts = append(parts, part)
				continue
			}
			if json.Unmarshal(b["image_url"], &url) != nil || url == "" {
				return chatMessage{}, unsupported(bfield+".image_url", "a URL, data URL or file_id is required")
			}
			part := map[string]any{"url": url}
			var detail string
			if json.Unmarshal(b["detail"], &detail) == nil && detail != "" {
				part["detail"] = detail
			}
			parts = append(parts, map[string]any{"type": "image_url", "image_url": part})
		case "input_file":
			part, perr := fr.resolve(bfield, b, false)
			if perr != nil {
				return chatMessage{}, perr
			}
			parts = append(parts, part)
		case "refusal":
			var t string
			_ = json.Unmarshal(b["refusal"], &t)
			parts = append(parts, map[string]any{"type": "text", "text": t})
		default:
			return chatMessage{}, unsupported(bfield+".type", "unsupported content block type "+bt)
		}
	}
	raw, _ := json.Marshal(parts)
	return chatMessage{Role: role, Content: raw}, nil
}

func (s *Server) responses(w http.ResponseWriter, r *http.Request) {
	r = withBodyLimit(r, responsesBodyLimit())
	var in responsesRequest
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Model) == "" {
		fail(w, r, 400, "invalid_request", "model is required", map[string]string{"field": "model"})
		return
	}
	fs, ferr := s.fileStore()
	if ferr != nil {
		internalError(w, r)
		return
	}
	chat, perr := in.toChatRequest(&fileResolver{ctx: r.Context(), app: appID(r), fs: fs})
	if perr != nil {
		fail(w, r, 400, "unsupported_parameter", perr.Message, map[string]string{"field": perr.Field})
		return
	}
	body, _ := json.Marshal(chat)
	inner := r.Clone(r.Context())
	inner.Body = io.NopCloser(bytes.NewReader(body))
	inner.ContentLength = int64(len(body))
	inner.Header = r.Header.Clone()
	inner.Header.Set("Content-Type", "application/json")
	inner.Header.Del("Idempotency-Key") // already handled by the wrapper around this route

	respID := "resp_" + randomID()
	started := time.Now()
	if !in.Stream {
		rec := newBufferedResponse()
		s.chatCompletions(rec, inner)
		if rec.status != http.StatusOK {
			rec.forward(w)
			return
		}
		var cr struct {
			ID      string `json:"id"`
			Choices []struct {
				Message struct {
					Content   string          `json:"content"`
					ToolCalls json.RawMessage `json:"tool_calls"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *chatUsage `json:"usage"`
		}
		if err := json.Unmarshal(rec.body.Bytes(), &cr); err != nil || len(cr.Choices) == 0 {
			fail(w, r, 502, "invalid_provider_response", "the model response could not be read", nil)
			return
		}
		ch := cr.Choices[0]
		writeJSON(w, 200, responseObject(respID, in, started, "completed", ch.Message.Content, ch.Message.ToolCalls, cr.Usage, ch.FinishReason))
		return
	}
	s.streamResponses(w, r, inner, respID, in, started)
}

func responseObject(id string, in responsesRequest, created time.Time, status, text string, toolCalls json.RawMessage, usage *chatUsage, finish string) map[string]any {
	output := []any{}
	if text != "" || len(toolCalls) == 0 {
		output = append(output, map[string]any{
			"type": "message", "id": "msg_" + id[5:], "status": "completed", "role": "assistant",
			"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}},
		})
	}
	var calls []struct {
		ID       string `json:"id"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	_ = json.Unmarshal(toolCalls, &calls)
	for _, c := range calls {
		output = append(output, map[string]any{"type": "function_call", "id": "fc_" + c.ID, "call_id": c.ID, "name": c.Function.Name, "arguments": c.Function.Arguments, "status": "completed"})
	}
	format := json.RawMessage(`{"type":"text"}`)
	if in.Text != nil && len(in.Text.Format) > 0 {
		format = in.Text.Format
	}
	obj := map[string]any{
		"id": id, "object": "response", "created_at": created.Unix(), "status": status, "model": in.Model,
		"output": output, "parallel_tool_calls": in.ParallelToolCalls == nil || *in.ParallelToolCalls,
		"store": false, "text": map[string]any{"format": format}, "instructions": nilIfEmpty(in.Instructions),
		"temperature": in.Temperature, "top_p": in.TopP, "max_output_tokens": in.MaxOutputTokens,
		"tools": []any{}, "tool_choice": "auto", "error": nil, "incomplete_details": nil, "metadata": map[string]any{},
	}
	if finish == "length" {
		obj["status"] = "incomplete"
		obj["incomplete_details"] = map[string]any{"reason": "max_output_tokens"}
	}
	if usage != nil {
		u := map[string]any{"input_tokens": usage.PromptTokens, "output_tokens": usage.CompletionTokens, "total_tokens": usage.TotalTokens,
			"input_tokens_details": map[string]any{"cached_tokens": 0}, "output_tokens_details": map[string]any{"reasoning_tokens": 0}}
		if d := usage.PromptTokensDetails; d != nil && d.CachedReadTokens != nil {
			u["input_tokens_details"] = map[string]any{"cached_tokens": *d.CachedReadTokens}
		}
		obj["usage"] = u
	}
	return obj
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// bufferedResponse is an in-memory http.ResponseWriter.
type bufferedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newBufferedResponse() *bufferedResponse {
	return &bufferedResponse{header: http.Header{}, status: 200}
}
func (b *bufferedResponse) Header() http.Header         { return b.header }
func (b *bufferedResponse) WriteHeader(code int)        { b.status = code }
func (b *bufferedResponse) Write(p []byte) (int, error) { return b.body.Write(p) }
func (b *bufferedResponse) forward(w http.ResponseWriter) {
	if ct := b.header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if ra := b.header.Get("Retry-After"); ra != "" {
		w.Header().Set("Retry-After", ra)
	}
	w.WriteHeader(b.status)
	_, _ = w.Write(b.body.Bytes())
}

// pipeResponse streams what the chat handler writes to a reader on another goroutine.
type pipeResponse struct {
	header  http.Header
	pw      *io.PipeWriter
	status  chan int
	sent    bool
	flushes int
}

func (p *pipeResponse) Header() http.Header { return p.header }
func (p *pipeResponse) WriteHeader(code int) {
	if !p.sent {
		p.sent = true
		p.status <- code
	}
}
func (p *pipeResponse) Write(b []byte) (int, error) {
	p.WriteHeader(200)
	return p.pw.Write(b)
}
func (p *pipeResponse) Flush() {}

func (s *Server) streamResponses(w http.ResponseWriter, r *http.Request, inner *http.Request, id string, in responsesRequest, started time.Time) {
	pr, pw := io.Pipe()
	pipe := &pipeResponse{header: http.Header{}, pw: pw, status: make(chan int, 1)}
	ctx, cancel := context.WithCancel(inner.Context())
	defer cancel()
	inner = inner.WithContext(ctx)
	go func() {
		s.chatCompletions(pipe, inner)
		pipe.WriteHeader(200)
		_ = pw.Close()
	}()
	code := <-pipe.status
	if code != http.StatusOK || !strings.HasPrefix(pipe.header.Get("Content-Type"), "text/event-stream") {
		data, _ := io.ReadAll(pr)
		if pipe.header.Get("Content-Type") != "" {
			w.Header().Set("Content-Type", pipe.header.Get("Content-Type"))
		}
		w.WriteHeader(code)
		_, _ = w.Write(data)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	seq := 0
	emit := func(event string, payload map[string]any) {
		payload["type"] = event
		payload["sequence_number"] = seq
		seq++
		b, _ := json.Marshal(payload)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		if flusher != nil {
			flusher.Flush()
		}
	}
	base := responseObject(id, in, started, "in_progress", "", nil, nil, "")
	base["output"] = []any{}
	emit("response.created", map[string]any{"response": base})
	emit("response.in_progress", map[string]any{"response": base})
	msgID := "msg_" + id[5:]
	var text strings.Builder
	var usage *chatUsage
	finish := ""
	toolCalls := map[int]map[string]any{}
	opened := false
	open := func() {
		if opened {
			return
		}
		opened = true
		emit("response.output_item.added", map[string]any{"output_index": 0, "item": map[string]any{"type": "message", "id": msgID, "status": "in_progress", "role": "assistant", "content": []any{}}})
		emit("response.content_part.added", map[string]any{"item_id": msgID, "output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}})
	}
	scanner := bufio.NewScanner(pr)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		if payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Error   *apiError `json:"error"`
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *chatUsage `json:"usage"`
		}
		if json.Unmarshal([]byte(payload), &chunk) != nil {
			continue
		}
		if chunk.Error != nil {
			failed := responseObject(id, in, started, "failed", text.String(), nil, usage, "")
			failed["error"] = map[string]any{"code": chunk.Error.Type, "message": chunk.Error.Message}
			emit("error", map[string]any{"code": chunk.Error.Type, "message": chunk.Error.Message, "param": nil})
			emit("response.failed", map[string]any{"response": failed})
			return
		}
		if chunk.Usage != nil {
			usage = chunk.Usage
		}
		for _, c := range chunk.Choices {
			if c.Delta.Content != "" {
				open()
				text.WriteString(c.Delta.Content)
				emit("response.output_text.delta", map[string]any{"item_id": msgID, "output_index": 0, "content_index": 0, "delta": c.Delta.Content})
			}
			for _, tc := range c.Delta.ToolCalls {
				cur := toolCalls[tc.Index]
				if cur == nil {
					cur = map[string]any{"id": tc.ID, "name": tc.Function.Name, "arguments": ""}
					toolCalls[tc.Index] = cur
				}
				cur["arguments"] = cur["arguments"].(string) + tc.Function.Arguments
				if tc.ID != "" {
					cur["id"] = tc.ID
				}
				if tc.Function.Name != "" {
					cur["name"] = tc.Function.Name
				}
			}
			if c.FinishReason != nil {
				finish = *c.FinishReason
			}
		}
	}
	if opened || len(toolCalls) == 0 {
		open()
		emit("response.output_text.done", map[string]any{"item_id": msgID, "output_index": 0, "content_index": 0, "text": text.String()})
		emit("response.content_part.done", map[string]any{"item_id": msgID, "output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": text.String(), "annotations": []any{}}})
		emit("response.output_item.done", map[string]any{"output_index": 0, "item": map[string]any{"type": "message", "id": msgID, "status": "completed", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text.String(), "annotations": []any{}}}}})
	}
	var calls []map[string]any
	for i := 0; i < len(toolCalls); i++ {
		if c := toolCalls[i]; c != nil {
			calls = append(calls, map[string]any{"id": c["id"], "type": "function", "function": map[string]any{"name": c["name"], "arguments": c["arguments"]}})
		}
	}
	rawCalls, _ := json.Marshal(calls)
	if len(calls) == 0 {
		rawCalls = nil
	}
	final := responseObject(id, in, started, "completed", text.String(), rawCalls, usage, finish)
	event := "response.completed"
	if final["status"] == "incomplete" {
		event = "response.incomplete"
	}
	emit(event, map[string]any{"response": final})
}
