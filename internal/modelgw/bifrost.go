package modelgw

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Bifrost struct {
	baseURL string
	token   string
	client  *http.Client
}

func NewBifrost(baseURL, token string) (*Bifrost, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("invalid BIFROST_URL")
	}
	return &Bifrost{baseURL: strings.TrimRight(baseURL, "/"), token: token, client: &http.Client{Timeout: 180 * time.Second}}, nil
}

func (b *Bifrost) providerName(id string) string { return "acct-" + id }

func (b *Bifrost) Sync(ctx context.Context, a Account) error {
	if b == nil {
		return ErrUnavailable
	}
	var cfg map[string]any
	if err := json.Unmarshal(a.Config, &cfg); err != nil {
		return err
	}
	baseType := a.Engine
	if baseType == "ollama" || baseType == "openai_compatible" {
		baseType = "openai"
	}
	provider := map[string]any{
		"provider":               b.providerName(a.ID),
		"network_config":         map[string]any{"max_retries": 0},
		"custom_provider_config": map[string]any{"base_provider_type": baseType, "is_key_less": a.AuthMethod == "none", "allowed_requests": map[string]bool{"chat_completion": true, "chat_completion_stream": true, "embedding": true}},
	}
	if a.Engine == "ollama" || a.Engine == "openai_compatible" {
		provider["network_config"].(map[string]any)["allow_private_network"] = true
	}
	if cache, ok := cfg["prompt_cache"]; ok {
		// Bifrost's automatic prompt-cache configuration for this provider. Caller-supplied
		// cache markers in message content always win; this is the default they inherit.
		provider["prompt_cache"] = cache
	}
	if base, ok := cfg["base_url"].(string); ok && base != "" {
		network := provider["network_config"].(map[string]any)
		base = strings.TrimRight(base, "/")
		if strings.HasSuffix(base, "/v1") {
			base = strings.TrimSuffix(base, "/v1")
		}
		network["base_url"] = base
	}
	if raw, ok := cfg["extra_headers"].(map[string]any); ok {
		headers := map[string]string{}
		for name, value := range raw {
			if text, ok := value.(string); ok {
				headers[name] = text
			}
		}
		if len(headers) > 0 {
			provider["network_config"].(map[string]any)["extra_headers"] = headers
		}
	}
	if err := b.configureGatewayInference(ctx); err != nil {
		return err
	}
	body, _ := json.Marshal(provider)
	path := "/api/providers/" + url.PathEscape(b.providerName(a.ID))
	checkErr := b.request(ctx, http.MethodGet, path, nil, nil)
	if checkErr == nil {
		delete(provider, "provider")
		body, _ = json.Marshal(provider)
		if err := b.request(ctx, http.MethodPut, path, body, nil); err != nil {
			return err
		}
	} else {
		var httpErr *HTTPError
		if !errors.As(checkErr, &httpErr) || httpErr.StatusCode != http.StatusNotFound {
			return checkErr
		}
		if err := b.request(ctx, http.MethodPost, "/api/providers", body, nil); err != nil {
			return err
		}
	}
	keysPath := path + "/keys"
	var existing struct {
		Keys []struct {
			ID string `json:"id"`
		} `json:"keys"`
	}
	if err := b.request(ctx, http.MethodGet, keysPath, nil, &existing); err != nil {
		return err
	}
	for _, key := range existing.Keys {
		if err := b.request(ctx, http.MethodDelete, keysPath+"/"+url.PathEscape(key.ID), nil, nil); err != nil {
			return err
		}
	}
	if a.APIKey != "" {
		keyBody, _ := json.Marshal(map[string]any{"name": "account-" + a.ID, "value": a.APIKey, "models": []string{"*"}, "weight": 1.0})
		return b.request(ctx, http.MethodPost, keysPath, keyBody, nil)
	}
	return nil
}

func (b *Bifrost) configureGatewayInference(ctx context.Context) error {
	body := []byte(`{"client_config":{"enforce_auth_on_inference":false,"log_retention_days":1}}`)
	return b.request(ctx, http.MethodPut, "/api/config", body, nil)
}

func (b *Bifrost) Delete(ctx context.Context, id string) error {
	if b == nil {
		return ErrUnavailable
	}
	err := b.request(ctx, http.MethodDelete, "/api/providers/"+url.PathEscape(b.providerName(id)), nil, nil)
	var httpErr *HTTPError
	if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
		return nil
	}
	return err
}

func (b *Bifrost) Health(ctx context.Context) error {
	if b == nil {
		return ErrUnavailable
	}
	return b.request(ctx, http.MethodGet, "/health", nil, nil)
}

type chatRequest struct {
	Model             string          `json:"model"`
	Messages          []Message       `json:"messages"`
	Stream            bool            `json:"stream,omitempty"`
	MaxTokens         int             `json:"max_tokens,omitempty"`
	Temperature       *float64        `json:"temperature,omitempty"`
	TopP              *float64        `json:"top_p,omitempty"`
	Stop              json.RawMessage `json:"stop,omitempty"`
	Seed              *int            `json:"seed,omitempty"`
	StreamOptions     json.RawMessage `json:"stream_options,omitempty"`
	Tools             json.RawMessage `json:"tools,omitempty"`
	ToolChoice        json.RawMessage `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool           `json:"parallel_tool_calls,omitempty"`
	ResponseFormat    json.RawMessage `json:"response_format,omitempty"`
}

// chatBody is the OpenAI-compatible body Bifrost receives. Options are passed through so the
// provider validates tool definitions and response formats.
func chatBody(accountID, model string, messages []Message, opts ChatOptions, stream bool) ([]byte, error) {
	return json.Marshal(chatRequest{
		Model:             "acct-" + accountID + "/" + model,
		Messages:          messages,
		Stream:            stream,
		MaxTokens:         opts.MaxTokens,
		Temperature:       opts.Temperature,
		TopP:              opts.TopP,
		Stop:              opts.Stop,
		Seed:              opts.Seed,
		StreamOptions:     opts.StreamOptions,
		Tools:             opts.Tools,
		ToolChoice:        opts.ToolChoice,
		ParallelToolCalls: opts.ParallelToolCalls,
		ResponseFormat:    opts.ResponseFormat,
	})
}

type bifrostUsage struct {
	PromptTokens            *int64   `json:"prompt_tokens"`
	CompletionTokens        *int64   `json:"completion_tokens"`
	Cost                    *float64 `json:"cost,omitempty"`
	CompletionTokensDetails *struct {
		ReasoningTokens *int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
	PromptTokensDetails *struct {
		CachedReadTokens  *int64 `json:"cached_read_tokens"`
		CachedWriteTokens *int64 `json:"cached_write_tokens"`
	} `json:"prompt_tokens_details"`
}

func usageFrom(raw bifrostUsage, extraCost *float64) Usage {
	out := Usage{InputTokens: raw.PromptTokens, OutputTokens: raw.CompletionTokens, CostUSD: raw.Cost}
	if out.CostUSD == nil {
		out.CostUSD = extraCost
	}
	if raw.CompletionTokensDetails != nil {
		out.ReasoningTokens = raw.CompletionTokensDetails.ReasoningTokens
	}
	if raw.PromptTokensDetails != nil {
		out.CachedReadTokens = raw.PromptTokensDetails.CachedReadTokens
		out.CachedWriteTokens = raw.PromptTokensDetails.CachedWriteTokens
	}
	return out
}

type bifrostChatResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content   string          `json:"content"`
			ToolCalls json.RawMessage `json:"tool_calls,omitempty"`
		} `json:"message"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage       bifrostUsage `json:"usage"`
	ExtraFields struct {
		Cost *float64 `json:"cost"`
	} `json:"extra_fields"`
}

func (b *Bifrost) Chat(ctx context.Context, accountID, model string, messages []Message, opts ChatOptions) (Completion, error) {
	body, err := chatBody(accountID, model, messages, opts, false)
	if err != nil {
		return Completion{}, err
	}
	var raw bifrostChatResponse
	headers := map[string]string{}
	if opts.PromptCacheAutoInject != "" {
		headers["x-bf-prompt-cache-auto-inject"] = opts.PromptCacheAutoInject
	}
	if err = b.requestHeaders(ctx, http.MethodPost, "/v1/chat/completions", body, &raw, headers); err != nil {
		return Completion{}, err
	}
	out := Completion{ID: raw.ID, Model: model}
	if len(raw.Choices) > 0 {
		out.Content = raw.Choices[0].Message.Content
		out.ToolCalls = raw.Choices[0].Message.ToolCalls
		if raw.Choices[0].FinishReason != nil {
			out.FinishReason = *raw.Choices[0].FinishReason
		}
	}
	out.Usage = usageFrom(raw.Usage, raw.ExtraFields.Cost)
	return out, nil
}

func (b *Bifrost) ChatStream(ctx context.Context, accountID, model string, messages []Message, opts ChatOptions, emit func(StreamDelta) error) (Completion, bool, error) {
	body, err := chatBody(accountID, model, messages, opts, true)
	if err != nil {
		return Completion{}, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.baseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Completion{}, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if opts.PromptCacheAutoInject != "" {
		req.Header.Set("x-bf-prompt-cache-auto-inject", opts.PromptCacheAutoInject)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return Completion{}, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Completion{}, false, responseError(resp)
	}
	out := Completion{Model: model}
	sent := false
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 4096), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			ID      string `json:"id"`
			Choices []struct {
				Delta struct {
					Content   string          `json:"content"`
					ToolCalls json.RawMessage `json:"tool_calls,omitempty"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage       bifrostUsage `json:"usage"`
			ExtraFields struct {
				Cost *float64 `json:"cost"`
			} `json:"extra_fields"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return out, sent, err
		}
		if out.ID == "" {
			out.ID = chunk.ID
		}
		if len(chunk.Choices) > 0 {
			choice := chunk.Choices[0]
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				out.FinishReason = *choice.FinishReason
			}
			if choice.Delta.Content != "" || len(choice.Delta.ToolCalls) > 0 {
				if err := emit(StreamDelta{Content: choice.Delta.Content, ToolCalls: choice.Delta.ToolCalls}); err != nil {
					return out, sent, err
				}
				sent = true
			}
		}
		out.Usage = usageFrom(chunk.Usage, chunk.ExtraFields.Cost)
	}
	if err := sc.Err(); err != nil {
		return out, sent, err
	}
	return out, sent, nil
}

func (b *Bifrost) Embed(ctx context.Context, accountID, model string, input []string) (Embeddings, error) {
	body, _ := json.Marshal(map[string]any{"model": b.providerName(accountID) + "/" + model, "input": input})
	var out Embeddings
	if err := b.request(ctx, http.MethodPost, "/v1/embeddings", body, &out); err != nil {
		return Embeddings{}, err
	}
	out.Model = model
	if out.Usage.Cost == nil {
		out.Usage.Cost = out.ExtraFields.Cost
	}
	return out, nil
}

func (b *Bifrost) request(ctx context.Context, method, path string, body []byte, out any) error {
	return b.requestHeaders(ctx, method, path, body, out, nil)
}

func (b *Bifrost) requestHeaders(ctx context.Context, method, path string, body []byte, out any, headers map[string]string) error {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.baseURL+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.HasPrefix(path, "/api/") {
		b.authManagement(req)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return responseError(resp)
	}
	if out == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

func (b *Bifrost) authManagement(req *http.Request) {
	if b.token != "" {
		req.Header.Set("X-Bifrost-Setup-Token", b.token)
	}
}

type HTTPError struct {
	StatusCode int
	RetryAfter time.Duration
	Message    string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("Bifrost returned HTTP %d: %s", e.StatusCode, e.Message)
}

func responseError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	retry := time.Duration(0)
	if raw := strings.TrimSpace(resp.Header.Get("Retry-After")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			retry = time.Duration(n) * time.Second
		} else if when, err := http.ParseTime(raw); err == nil {
			retry = time.Until(when)
		}
	}
	var details struct {
		ExtraFields struct {
			RetryAfterMS int64 `json:"retry_after_ms"`
		} `json:"extra_fields"`
	}
	if json.Unmarshal(b, &details) == nil && retry <= 0 && details.ExtraFields.RetryAfterMS > 0 {
		retry = time.Duration(details.ExtraFields.RetryAfterMS) * time.Millisecond
	}
	return &HTTPError{StatusCode: resp.StatusCode, RetryAfter: retry, Message: string(b)}
}
