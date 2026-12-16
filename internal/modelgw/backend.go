// Package modelgw sends model requests through the optional Bifrost service.
package modelgw

import (
	"context"
	"encoding/json"
	"errors"
)

var ErrUnavailable = errors.New("model gateway unavailable")

type Message struct {
	Role       string          `json:"role"`
	Content    string          `json:"content"`
	ContentRaw json.RawMessage `json:"-"`
	ToolCalls  json.RawMessage `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Name       string          `json:"name,omitempty"`
}

// MarshalJSON forwards ContentRaw verbatim when set (content blocks, cache_control markers)
// and falls back to the plain string content otherwise.
func (m Message) MarshalJSON() ([]byte, error) {
	type wire struct {
		Role       string          `json:"role"`
		Content    any             `json:"content"`
		ToolCalls  json.RawMessage `json:"tool_calls,omitempty"`
		ToolCallID string          `json:"tool_call_id,omitempty"`
		Name       string          `json:"name,omitempty"`
	}
	var content any = m.Content
	if len(m.ContentRaw) > 0 {
		content = m.ContentRaw
	}
	return json.Marshal(wire{Role: m.Role, Content: content, ToolCalls: m.ToolCalls, ToolCallID: m.ToolCallID, Name: m.Name})
}

// ChatOptions carries the OpenAI-compatible request options the gateway forwards. Raw fields
// are passed through untouched so the upstream provider validates their contents.
type ChatOptions struct {
	MaxTokens         int
	Temperature       *float64
	TopP              *float64
	Stop              json.RawMessage
	Seed              *int
	StreamOptions     json.RawMessage
	Tools             json.RawMessage
	ToolChoice        json.RawMessage
	ParallelToolCalls *bool
	ResponseFormat    json.RawMessage
	// PromptCacheAutoInject is the x-bf-prompt-cache-auto-inject value ("true" or "false").
	PromptCacheAutoInject string
}

// StreamDelta is one streamed chunk: text, tool-call fragments, or both.
type StreamDelta struct {
	Content   string          `json:"content,omitempty"`
	ToolCalls json.RawMessage `json:"tool_calls,omitempty"`
}

type Usage struct {
	InputTokens       *int64
	OutputTokens      *int64
	CachedReadTokens  *int64
	CachedWriteTokens *int64
	ReasoningTokens   *int64
	CostUSD           *float64
}

type Completion struct {
	ID           string
	Model        string
	Content      string
	ToolCalls    json.RawMessage
	FinishReason string
	Usage        Usage
}

type Embedding struct {
	Object string    `json:"object"`
	Index  int       `json:"index"`
	Vector []float64 `json:"embedding"`
}

type Embeddings struct {
	Object string      `json:"object"`
	Data   []Embedding `json:"data"`
	Model  string      `json:"model"`
	Usage  struct {
		PromptTokens int64    `json:"prompt_tokens"`
		TotalTokens  int64    `json:"total_tokens"`
		Cost         *float64 `json:"cost"`
	} `json:"usage"`
	ExtraFields struct {
		Cost *float64 `json:"cost"`
	} `json:"extra_fields"`
}

type Account struct {
	ID, Engine, AuthMethod string
	Config                 json.RawMessage
	APIKey                 string
}

// Backend owns both provider synchronization and inference. An unset backend means
// model engines are unavailable while the rest of the gateway remains operational.
type Backend interface {
	Sync(context.Context, Account) error
	Delete(context.Context, string) error
	Chat(context.Context, string, string, []Message, ChatOptions) (Completion, error)
	ChatStream(context.Context, string, string, []Message, ChatOptions, func(StreamDelta) error) (Completion, bool, error)
	Embed(context.Context, string, string, []string) (Embeddings, error)
	Health(context.Context) error
}
