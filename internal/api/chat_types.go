package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"
)

type ChatInput struct {
	Prompt    string `json:"prompt"`
	SessionID string `json:"session_id,omitempty"`
}
type TaskError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Details any    `json:"details"`
}

func (e *TaskError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func taskError(task Task) error {
	if task.Error != nil {
		return task.Error
	}
	if task.Status != "" && task.Status != "succeeded" {
		return &TaskError{Type: "task_failed", Message: "task did not succeed", Details: map[string]string{"status": task.Status}}
	}
	return nil
}

type Task struct {
	ID                        string
	Status                    string
	Text                      string
	InputTokens, OutputTokens *int64
	Error                     *TaskError
}
type Event struct {
	Type string
	Data any
}

type TaskSubmitter interface {
	Submit(ctx context.Context, appID, profile string, input ChatInput) (taskID string, err error)
	Wait(ctx context.Context, taskID string, timeout time.Duration) (Task, error)
	Events(ctx context.Context, taskID string, after int64) (<-chan Event, error)
}

type chatRequest struct {
	Model             string          `json:"model"`
	Messages          []chatMessage   `json:"messages"`
	Stream            bool            `json:"stream"`
	MaxTokens         int             `json:"max_tokens,omitempty"`
	User              string          `json:"user"`
	Tools             json.RawMessage `json:"tools,omitempty"`
	ToolChoice        json.RawMessage `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool           `json:"parallel_tool_calls,omitempty"`
	ResponseFormat    json.RawMessage `json:"response_format,omitempty"`
	Temperature       *float64        `json:"temperature,omitempty"`
	TopP              *float64        `json:"top_p,omitempty"`
	Stop              json.RawMessage `json:"stop,omitempty"`
	Seed              *int            `json:"seed,omitempty"`
	StreamOptions     json.RawMessage `json:"stream_options,omitempty"`
}
type chatMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	ToolCalls  json.RawMessage `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Name       string          `json:"name,omitempty"`
}

// chatOutMessage is the assistant message in a response. The request type allows content
// blocks; responses always carry plain text plus optional tool calls.
type chatOutMessage struct {
	Role      string          `json:"role"`
	Content   string          `json:"content"`
	ToolCalls json.RawMessage `json:"tool_calls,omitempty"`
}
type chatResponse struct {
	ID      string       `json:"id"`
	Object  string       `json:"object"`
	Created int64        `json:"created"`
	Model   string       `json:"model"`
	Choices []chatChoice `json:"choices"`
	Usage   *chatUsage   `json:"usage,omitempty"`
}
type chatChoice struct {
	Index        int             `json:"index"`
	Message      *chatOutMessage `json:"message,omitempty"`
	Delta        *chatDelta      `json:"delta,omitempty"`
	FinishReason *string         `json:"finish_reason"`
}
type chatDelta struct {
	Content   string          `json:"content,omitempty"`
	ToolCalls json.RawMessage `json:"tool_calls,omitempty"`
}
type chatUsage struct {
	PromptTokens        int64                   `json:"prompt_tokens"`
	CompletionTokens    int64                   `json:"completion_tokens"`
	TotalTokens         int64                   `json:"total_tokens"`
	PromptTokensDetails *chatPromptTokenDetails `json:"prompt_tokens_details,omitempty"`
}
type chatPromptTokenDetails struct {
	CachedReadTokens  *int64 `json:"cached_read_tokens,omitempty"`
	CachedWriteTokens *int64 `json:"cached_write_tokens,omitempty"`
}

func completionID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "chatcmpl-unavailable"
	}
	return "chatcmpl-" + hex.EncodeToString(b[:])
}
func stringPtr(v string) *string { return &v }
