package engines

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// CustomConfig describes an operator-supplied CLI agent. It is intentionally declarative: the
// gateway runs argv directly (never through a shell) and reads a documented output shape.
type CustomConfig struct {
	Command            []string          `json:"command"`
	Input              string            `json:"input,omitempty"`  // stdin (default) or arg
	Output             string            `json:"output,omitempty"` // text (default), json, jsonl
	TextPath           string            `json:"text_path,omitempty"`
	DeltaPath          string            `json:"delta_path,omitempty"`
	SessionIDPath      string            `json:"session_id_path,omitempty"`
	ResumeCommand      []string          `json:"resume_command,omitempty"`
	UsageInputPath     string            `json:"usage_input_path,omitempty"`
	UsageOutputPath    string            `json:"usage_output_path,omitempty"`
	Env                map[string]string `json:"env,omitempty"`
	APIKeyEnv          string            `json:"api_key_env,omitempty"`
	StatePaths         []string          `json:"state_paths,omitempty"`
	Network            string            `json:"network,omitempty"` // none (default) or agent
	AuthExitCodes      []int             `json:"auth_exit_codes,omitempty"`
	RateLimitExitCodes []int             `json:"rate_limit_exit_codes,omitempty"`
	LoginCommand       []string          `json:"login_command,omitempty"`
	LogoutCommand      []string          `json:"logout_command,omitempty"`
	HealthCommand      []string          `json:"health_command,omitempty"`
}

var envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ParseCustomConfig validates the custom part of an account config. Other account config keys
// (memory_bytes, nano_cpus, ...) are ignored.
func ParseCustomConfig(raw map[string]any) (CustomConfig, error) {
	if len(raw) == 0 {
		return CustomConfig{}, fmt.Errorf("command is required")
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return CustomConfig{}, err
	}
	var cfg CustomConfig
	if err := json.Unmarshal(encoded, &cfg); err != nil {
		return CustomConfig{}, err
	}
	if cfg.Input == "" {
		cfg.Input = "stdin"
	}
	if cfg.Output == "" {
		cfg.Output = "text"
	}
	if cfg.TextPath == "" {
		cfg.TextPath = "text"
	}
	if len(cfg.Command) == 0 {
		return CustomConfig{}, fmt.Errorf("command is required")
	}
	if len(cfg.Command) > 64 {
		return CustomConfig{}, fmt.Errorf("command may have at most 64 arguments")
	}
	for _, arg := range cfg.Command {
		if strings.ContainsRune(arg, 0) || len(arg) > 8192 {
			return CustomConfig{}, fmt.Errorf("command contains an invalid argument")
		}
	}
	switch cfg.Input {
	case "stdin", "arg":
	default:
		return CustomConfig{}, fmt.Errorf("input must be stdin or arg")
	}
	switch cfg.Output {
	case "text", "json", "jsonl":
	default:
		return CustomConfig{}, fmt.Errorf("output must be text, json, or jsonl")
	}
	if len(cfg.ResumeCommand) > 0 {
		if cfg.SessionIDPath == "" {
			return CustomConfig{}, fmt.Errorf("session_id_path is required with resume_command")
		}
		if !containsPlaceholder(cfg.ResumeCommand, "{session_id}") {
			return CustomConfig{}, fmt.Errorf("resume_command must contain {session_id}")
		}
	}
	if len(cfg.StatePaths) > 16 {
		return CustomConfig{}, fmt.Errorf("state_paths may list at most 16 files")
	}
	for _, p := range cfg.StatePaths {
		clean := path.Clean(p)
		if p == "" || path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsRune(clean, 0) {
			return CustomConfig{}, fmt.Errorf("state_paths must be relative paths inside the state directory")
		}
	}
	if cfg.APIKeyEnv != "" && !envNameRE.MatchString(cfg.APIKeyEnv) {
		return CustomConfig{}, fmt.Errorf("api_key_env must be an environment variable name")
	}
	switch cfg.Network {
	case "", "none", "agent":
	default:
		return CustomConfig{}, fmt.Errorf("network must be none or agent")
	}
	for _, codes := range [][]int{cfg.AuthExitCodes, cfg.RateLimitExitCodes} {
		for _, code := range codes {
			if code < 1 || code > 255 {
				return CustomConfig{}, fmt.Errorf("exit codes must be between 1 and 255")
			}
		}
	}
	for _, command := range [][]string{cfg.LoginCommand, cfg.LogoutCommand, cfg.HealthCommand} {
		if len(command) > 64 {
			return CustomConfig{}, fmt.Errorf("auxiliary command may have at most 64 arguments")
		}
		for _, arg := range command {
			if strings.ContainsRune(arg, 0) || len(arg) > 8192 {
				return CustomConfig{}, fmt.Errorf("auxiliary command contains an invalid argument")
			}
		}
	}
	return cfg, nil
}

func (cfg CustomConfig) NetworkMode() string {
	if cfg.Network == "agent" {
		return "agent"
	}
	return "none"
}

func containsPlaceholder(args []string, placeholder string) bool {
	for _, arg := range args {
		if strings.Contains(arg, placeholder) {
			return true
		}
	}
	return false
}

func substitute(args []string, values map[string]string) []string {
	out := make([]string, 0, len(args))
	for _, arg := range args {
		for key, value := range values {
			arg = strings.ReplaceAll(arg, "{"+key+"}", value)
		}
		out = append(out, arg)
	}
	return out
}

func customValues(s Spec) map[string]string {
	return map[string]string{
		"model":         s.Model,
		"effort":        s.Effort,
		"speed":         s.Speed,
		"instructions":  s.Instructions,
		"output_schema": s.OutputSchema,
		"state":         "/state",
		"session_id":    "",
	}
}

func customCommand(cfg CustomConfig, s Spec) []string {
	args := substitute(cfg.Command, customValues(s))
	if cfg.Input == "arg" && !containsPlaceholder(cfg.Command, "{instructions}") {
		args = append(args, s.Instructions)
	}
	return args
}

func (Custom) Engine() string { return "custom" }

func (Custom) Command(s Spec) []string { return customCommand(s.Custom, s) }

func (c Custom) Resume(s Spec, id string) []string {
	if len(c.Config.ResumeCommand) == 0 {
		return c.Command(s)
	}
	values := customValues(s)
	values["session_id"] = id
	return substitute(c.Config.ResumeCommand, values)
}

func (c Custom) Env(s Spec, a Account) map[string]string {
	out := map[string]string{}
	for key, value := range c.Config.Env {
		out[key] = strings.ReplaceAll(value, "{state}", a.StateVolume)
	}
	if _, ok := out["HOME"]; !ok {
		out["HOME"] = a.StateVolume
	}
	return out
}

func (c Custom) Parse(raw []byte, emit func(Event)) (Result, error) {
	if emit == nil {
		emit = func(Event) {}
	}
	cfg := c.Config
	if cfg.Output == "" {
		cfg.Output = "text"
	}
	if cfg.TextPath == "" {
		cfg.TextPath = "text"
	}
	var out Result
	switch cfg.Output {
	case "text":
		out.Text = strings.TrimRight(string(raw), "\n")
	case "json":
		var value map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(raw), &value); err != nil {
			return Result{}, fmt.Errorf("custom engine returned invalid JSON: %w", err)
		}
		out = customResult(cfg, value, out)
	case "jsonl":
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		scanner.Buffer(make([]byte, 4096), 16<<20)
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			var value map[string]any
			if err := json.Unmarshal(line, &value); err != nil {
				return Result{}, fmt.Errorf("custom engine returned invalid JSONL: %w", err)
			}
			next := customResult(cfg, value, out)
			if cfg.DeltaPath != "" {
				if delta := stringPath(value, cfg.DeltaPath); delta != "" {
					emit(Event{"delta", delta})
				}
			}
			if next.Text != out.Text {
				emit(Event{"message", next.Text})
			}
			out = next
		}
		if err := scanner.Err(); err != nil {
			return Result{}, err
		}
	default:
		return Result{}, fmt.Errorf("unsupported custom output %q", cfg.Output)
	}
	if strings.TrimSpace(out.Text) == "" {
		return Result{}, &Failure{Engine: "custom", Kind: FailureEngine, Message: "output contained no final result"}
	}
	if out.Structured == nil {
		var structured any
		if json.Unmarshal([]byte(out.Text), &structured) == nil {
			out.Structured = structured
		}
	}
	if cfg.Output != "jsonl" {
		emit(Event{"message", out.Text})
	}
	if out.InputTokens > 0 || out.OutputTokens > 0 {
		emit(Event{"usage", map[string]any{"input_tokens": out.InputTokens, "output_tokens": out.OutputTokens}})
	}
	return out, nil
}

func customResult(cfg CustomConfig, value map[string]any, previous Result) Result {
	out := previous
	if text := stringPath(value, cfg.TextPath); text != "" {
		out.Text = text
	}
	if cfg.SessionIDPath != "" {
		if id := stringPath(value, cfg.SessionIDPath); id != "" {
			out.SessionID = id
		}
	}
	if cfg.UsageInputPath != "" {
		out.InputTokens = intPath(value, cfg.UsageInputPath)
	}
	if cfg.UsageOutputPath != "" {
		out.OutputTokens = intPath(value, cfg.UsageOutputPath)
	}
	if out.SessionID == "" {
		if id := stringPath(value, "session_id"); id != "" {
			out.SessionID = id
		}
	}
	if out.InputTokens == 0 {
		out.InputTokens = intPath(value, "usage.input_tokens")
	}
	if out.OutputTokens == 0 {
		out.OutputTokens = intPath(value, "usage.output_tokens")
	}
	return out
}

func stringPath(value map[string]any, dotted string) string {
	v := lookupPath(value, dotted)
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

func intPath(value map[string]any, dotted string) int64 {
	switch x := lookupPath(value, dotted).(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case json.Number:
		n, _ := x.Int64()
		return n
	default:
		return 0
	}
}

func lookupPath(value map[string]any, dotted string) any {
	if dotted == "" {
		return value
	}
	var current any = value
	for _, part := range strings.Split(dotted, ".") {
		m, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = m[part]
	}
	return current
}

// CustomExitFailure classifies a custom CLI's exit code using the account's configured codes.
func CustomExitFailure(cfg CustomConfig, code int, message string) error {
	kind := FailureEngine
	for _, c := range cfg.AuthExitCodes {
		if c == code {
			kind = FailureAuth
		}
	}
	for _, c := range cfg.RateLimitExitCodes {
		if c == code {
			kind = FailureRateLimited
		}
	}
	return &Failure{Engine: "custom", Kind: kind, Message: fmt.Sprintf("custom CLI exited %d: %s", code, message)}
}
