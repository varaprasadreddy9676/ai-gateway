// Package modelgw sends model requests through the optional Bifrost service.
package modelgw

import (
	"context"
	"encoding/json"
	"errors"
)

var ErrUnavailable = errors.New("model gateway unavailable")

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Usage struct {
	InputTokens  *int64
	OutputTokens *int64
	CostUSD      *float64
}

type Completion struct {
	ID      string
	Model   string
	Content string
	Usage   Usage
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
	Chat(context.Context, string, string, []Message, int) (Completion, error)
	ChatStream(context.Context, string, string, []Message, int, func(string) error) (Completion, bool, error)
	Embed(context.Context, string, string, []string) (Embeddings, error)
	Health(context.Context) error
}
