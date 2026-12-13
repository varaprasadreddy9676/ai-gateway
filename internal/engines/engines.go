// Package engines adapts the supported command line agents to a common event model.
package engines

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

type Spec struct {
	Model        string
	Effort       string
	Speed        string
	OutputSchema string
	Instructions string
	Policy       Policy
	Custom       CustomConfig
	InputFiles   []string
	InputDir     string
	WorkspaceDir string
}

// Policy is an optional execution policy for CLI agents. Sandbox applies to Codex; AllowedTools
// applies to Claude Code. An empty policy keeps the previous defaults.
type Policy struct {
	Sandbox      string   `json:"sandbox,omitempty"`
	AllowedTools []string `json:"allowed_tools,omitempty"`
}
type Account struct{ StateVolume string }
type Event struct {
	Type string `json:"type"`
	Data any    `json:"data,omitempty"`
}
type Result struct {
	Text              string `json:"text"`
	SessionID         string `json:"session_id,omitempty"`
	Structured        any    `json:"structured,omitempty"`
	InputTokens       int64  `json:"input_tokens,omitempty"`
	OutputTokens      int64  `json:"output_tokens,omitempty"`
	CachedInputTokens int64  `json:"cached_input_tokens,omitempty"`
	ReasoningTokens   int64  `json:"reasoning_tokens,omitempty"`
}
type Adapter interface {
	Engine() string
	Command(Spec) []string
	Env(Spec, Account) map[string]string
	Parse([]byte, func(Event)) (Result, error)
	Resume(Spec, string) []string
}

type Codex struct{}
type ClaudeCode struct{}
type Agy struct{}
type Custom struct{ Config CustomConfig }

func (Codex) Engine() string      { return "codex" }
func (ClaudeCode) Engine() string { return "claude_code" }
func (Agy) Engine() string        { return "agy" }
func codexSandbox(p Policy) string {
	if p.Sandbox != "" {
		return p.Sandbox
	}
	return "danger-full-access"
}

func claudeTools(p Policy) string {
	if len(p.AllowedTools) > 0 {
		return strings.Join(p.AllowedTools, ",")
	}
	return "Read,Glob,Grep"
}

func (Codex) Command(s Spec) []string {
	a := []string{"codex", "exec", "--json", "--skip-git-repo-check", "--sandbox", codexSandbox(s.Policy), "-c", `approval_policy="never"`, "-m", s.Model}
	if s.Effort != "" {
		a = append(a, "-c", fmt.Sprintf(`model_reasoning_effort=%q`, s.Effort))
	}
	if s.Speed == "fast" {
		a = append(a, "-c", `service_tier="priority"`)
	}
	if s.OutputSchema != "" {
		a = append(a, "--output-schema", s.OutputSchema)
	}
	return append(a, "-")
}
func (ClaudeCode) Command(s Spec) []string {
	a := []string{"claude", "-p", "--output-format", "stream-json", "--verbose", "--model", s.Model, "--allowedTools", claudeTools(s.Policy)}
	if s.Effort != "" {
		a = append(a, "--effort", s.Effort)
	}
	if s.OutputSchema != "" {
		a = append(a, "--json-schema", s.OutputSchema)
	}
	return append(append(a, "--"), s.Instructions)
}
func (Agy) Command(s Spec) []string {
	a := []string{"agy", "-p", s.Instructions, "--output-format", "stream-json"}
	if s.Model != "" {
		a = append(a, "--model", s.Model)
	}
	if s.Effort != "" {
		a = append(a, "--effort", s.Effort)
	}
	if s.OutputSchema != "" {
		a = append(a, "--json-schema", s.OutputSchema)
	}
	return append(a, "--sandbox")
}
func (Codex) Env(_ Spec, a Account) map[string]string {
	return map[string]string{"CODEX_HOME": a.StateVolume}
}
func (ClaudeCode) Env(_ Spec, a Account) map[string]string {
	return map[string]string{"CLAUDE_CONFIG_DIR": a.StateVolume}
}
func (Agy) Env(_ Spec, a Account) map[string]string { return map[string]string{"HOME": a.StateVolume} }

// Resume continues a CLI conversation with the same safety flags and output format as a first turn.
// `codex exec resume` has no --sandbox flag, so the sandbox mode is passed as a config override.
func (Codex) Resume(s Spec, id string) []string {
	a := []string{"codex", "exec", "resume", "--json", "--skip-git-repo-check", "-c", fmt.Sprintf(`sandbox_mode=%q`, codexSandbox(s.Policy)), "-c", `approval_policy="never"`, "-m", s.Model}
	if s.Effort != "" {
		a = append(a, "-c", fmt.Sprintf(`model_reasoning_effort=%q`, s.Effort))
	}
	if s.Speed == "fast" {
		a = append(a, "-c", `service_tier="priority"`)
	}
	if s.OutputSchema != "" {
		a = append(a, "--output-schema", s.OutputSchema)
	}
	return append(a, id, "-")
}
func (ClaudeCode) Resume(s Spec, id string) []string {
	a := []string{"claude", "-p", "--resume", id, "--output-format", "stream-json", "--verbose", "--model", s.Model, "--allowedTools", claudeTools(s.Policy)}
	if s.Effort != "" {
		a = append(a, "--effort", s.Effort)
	}
	if s.OutputSchema != "" {
		a = append(a, "--json-schema", s.OutputSchema)
	}
	return append(append(a, "--"), s.Instructions)
}
func (Agy) Resume(s Spec, id string) []string {
	a := []string{"agy", "--conversation", id, "-p", s.Instructions, "--output-format", "stream-json"}
	if s.Model != "" {
		a = append(a, "--model", s.Model)
	}
	if s.Effort != "" {
		a = append(a, "--effort", s.Effort)
	}
	if s.OutputSchema != "" {
		a = append(a, "--json-schema", s.OutputSchema)
	}
	return append(a, "--sandbox")
}

func parseLines(raw []byte, fn func(map[string]any)) error {
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 4096), 4<<20)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			return fmt.Errorf("invalid engine JSON event")
		}
		fn(m)
	}
	return sc.Err()
}
func textAt(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
func number(v any) int64 { f, _ := v.(float64); return int64(f) }
func parse(engine string, raw []byte, emit func(Event)) (out Result, err error) {
	if emit == nil {
		emit = func(Event) {}
	}
	var failure string
	err = parseLines(raw, func(m map[string]any) {
		switch engine {
		case "codex":
			typ := textAt(m["type"])
			if typ == "turn.failed" {
				e, _ := m["error"].(map[string]any)
				failure = textAt(e["message"])
			}
			if typ == "error" && failure == "" {
				failure = textAt(m["message"])
			}
			if typ == "thread.started" {
				out.SessionID = textAt(m["thread_id"])
			}
			if typ == "item.started" || typ == "item.completed" {
				item, _ := m["item"].(map[string]any)
				completed := typ == "item.completed"
				if completed && item["type"] == "agent_message" {
					out.Text = textAt(item["text"])
					out.Structured = nil
					var structured any
					if json.Unmarshal([]byte(out.Text), &structured) == nil {
						out.Structured = structured
					}
					emit(Event{"message", out.Text})
				}
				if completed && item["type"] == "reasoning" {
					emit(Event{"reasoning", map[string]any{"text": clipText(textAt(item["text"]))}})
				}
				if event, ok := codexItemEvent(item, completed); ok {
					emit(event)
				}
				if completed && item["type"] == "error" {
					emit(Event{"error", map[string]any{"message": clipText(textAt(item["message"]))}})
				}
			}
			if typ == "turn.completed" {
				u, _ := m["usage"].(map[string]any)
				out.InputTokens = number(u["input_tokens"])
				out.OutputTokens = number(u["output_tokens"])
				out.CachedInputTokens = number(u["cached_input_tokens"])
				if out.CachedInputTokens == 0 {
					out.CachedInputTokens = number(u["cached_read_tokens"])
				}
				out.ReasoningTokens = number(u["reasoning_tokens"])
				if out.ReasoningTokens == 0 {
					if details, _ := u["output_tokens_details"].(map[string]any); details != nil {
						out.ReasoningTokens = number(details["reasoning_tokens"])
					}
				}
				emit(Event{"usage", u})
			}
		case "claude_code":
			typ := textAt(m["type"])
			if typ == "system" && textAt(m["subtype"]) == "init" {
				out.SessionID = textAt(m["session_id"])
			}
			if typ == "assistant" {
				msg, _ := m["message"].(map[string]any)
				textThis := ""
				for _, c := range anySlice(msg["content"]) {
					b, _ := c.(map[string]any)
					switch textAt(b["type"]) {
					case "text":
						textThis += textAt(b["text"])
					case "thinking":
						emit(Event{"reasoning", map[string]any{"text": clipText(textAt(b["thinking"]))}})
					case "tool_use":
						emit(Event{"tool_call", map[string]any{"id": textAt(b["id"]), "name": textAt(b["name"]), "input": clipAny(b["input"])}})
					}
				}
				out.Text += textThis
				if textThis != "" {
					emit(Event{"message", textThis})
				}
			}
			if typ == "user" {
				msg, _ := m["message"].(map[string]any)
				claudeToolResult(anySlice(msg["content"]), emit)
			}
			if typ == "result" && m["is_error"] == true {
				failure = textAt(m["result"])
				return
			}
			if typ == "result" {
				out.Text = textAt(m["result"])
				out.Structured = m["structured_output"]
				u, _ := m["usage"].(map[string]any)
				out.InputTokens = number(u["input_tokens"])
				out.OutputTokens = number(u["output_tokens"])
				out.CachedInputTokens = number(u["cache_read_input_tokens"])
				if out.CachedInputTokens == 0 {
					out.CachedInputTokens = number(u["cached_input_tokens"])
				}
				out.ReasoningTokens = number(u["reasoning_tokens"])
				emit(Event{"usage", u})
			}
		case "agy":
			if out.SessionID == "" {
				out.SessionID = textAt(m["session_id"])
				if out.SessionID == "" {
					out.SessionID = textAt(m["conversation_id"])
				}
			}
			// Real agy stream-json (v1.5.x): {"event":"step_update","step_update":{"text_delta":...}} while running,
			// then {"event":"result","result":{"status","response","usage":{...}}}. The older flat shape
			// ({"type":"result","result":"..."}) is still accepted for the fake CLI used in tests.
			switch textAt(m["event"]) {
			case "step_update":
				if su, ok := m["step_update"].(map[string]any); ok && textAt(su["text_delta"]) != "" {
					emit(Event{"delta", su["text_delta"]})
				}
				return
			case "result":
				r, _ := m["result"].(map[string]any)
				if status := textAt(r["status"]); status != "" && status != "SUCCESS" {
					failure = textAt(r["error"])
					if failure == "" {
						failure = textAt(r["message"])
					}
					if failure == "" {
						failure = status
					}
					emit(Event{"error", r})
					return
				}
				out.Text = strings.TrimRight(textAt(r["response"]), "\n")
				out.Structured = r["structured_output"]
				emit(Event{"message", out.Text})
				if u, ok := r["usage"].(map[string]any); ok {
					out.InputTokens = number(u["input_tokens"])
					out.OutputTokens = number(u["output_tokens"]) + number(u["thinking_tokens"])
					emit(Event{"usage", u})
				}
				return
			}
			if textAt(m["type"]) == "result" || m["is_final"] == true {
				out.Text = textAt(m["result"])
				if out.Text == "" {
					out.Text = textAt(m["text"])
				}
				out.Structured = m["structured_output"]
				emit(Event{"message", out.Text})
				if u, ok := m["usage"].(map[string]any); ok {
					out.InputTokens = number(u["input_tokens"])
					out.OutputTokens = number(u["output_tokens"])
					emit(Event{"usage", u})
				}
			}
		}
	})
	if err == nil && failure != "" && strings.TrimSpace(out.Text) == "" {
		err = NewFailure(engine, failure)
	}
	if err == nil && strings.TrimSpace(out.Text) == "" {
		err = &Failure{Engine: engine, Kind: FailureEngine, Message: "output contained no final result"}
	}
	return
}
func anySlice(v any) []any                                       { a, _ := v.([]any); return a }
func (Codex) Parse(b []byte, f func(Event)) (Result, error)      { return parse("codex", b, f) }
func (ClaudeCode) Parse(b []byte, f func(Event)) (Result, error) { return parse("claude_code", b, f) }
func (Agy) Parse(b []byte, f func(Event)) (Result, error)        { return parse("agy", b, f) }
