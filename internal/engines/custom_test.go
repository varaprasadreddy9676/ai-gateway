package engines

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseCustomConfig(t *testing.T) {
	cfg, err := ParseCustomConfig(map[string]any{"command": []any{"myagent", "--json"}})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Input != "stdin" || cfg.Output != "text" || cfg.TextPath != "text" {
		t.Fatalf("defaults = %+v", cfg)
	}
	if _, err := ParseCustomConfig(nil); err == nil {
		t.Fatal("missing command accepted")
	}
	bad := []map[string]any{
		{"command": []any{}},
		{"command": []any{"x"}, "input": "socket"},
		{"command": []any{"x"}, "output": "yaml"},
		{"command": []any{"x"}, "state_paths": []any{"../secret"}},
		{"command": []any{"x"}, "state_paths": []any{"/etc/passwd"}},
		{"command": []any{"x"}, "resume_command": []any{"x"}, "session_id_path": "id"},
		{"command": []any{"x"}, "api_key_env": "not a name"},
		{"command": []any{"x"}, "network": "host"},
	}
	for _, raw := range bad {
		if _, err := ParseCustomConfig(raw); err == nil {
			t.Fatalf("accepted invalid config %v", raw)
		}
	}
}

func TestCustomCommandSubstitution(t *testing.T) {
	custom := CustomConfig{Command: []string{"agent", "--model", "{model}", "--effort={effort}", "--speed", "{speed}", "--state", "{state}"}}
	spec := Spec{Model: "m1", Effort: "high", Speed: "fast", Custom: custom}
	got := strings.Join((Custom{}).Command(spec), " ")
	if got != "agent --model m1 --effort=high --speed fast --state /state" {
		t.Fatalf("command = %q", got)
	}
	custom.Input = "arg"
	spec.Custom = custom
	spec.Instructions = "do the thing"
	got = strings.Join((Custom{}).Command(spec), " ")
	if !strings.HasSuffix(got, " do the thing") {
		t.Fatalf("arg input not appended: %q", got)
	}
	resume := Custom{Config: CustomConfig{ResumeCommand: []string{"agent", "resume", "{session_id}"}}}
	if got := strings.Join(resume.Resume(spec, "s1"), " "); got != "agent resume s1" {
		t.Fatalf("resume = %q", got)
	}
	env := (Custom{Config: CustomConfig{Env: map[string]string{"AGENT_HOME": "{state}", "HOME": "/custom"}}}).Env(spec, Account{StateVolume: "/state"})
	if env["AGENT_HOME"] != "/state" || env["HOME"] != "/custom" {
		t.Fatalf("env = %v", env)
	}
	fileSpec := Spec{Custom: CustomConfig{Command: []string{"agent", "{files}", "{input_dir}", "{workspace}"}}, InputFiles: []string{"/inputs/a.txt", "/inputs/b.txt"}, InputDir: "/inputs", WorkspaceDir: "/workspace"}
	if got := strings.Join((Custom{}).Command(fileSpec), " "); got != "agent /inputs/a.txt /inputs/b.txt /inputs /workspace" {
		t.Fatalf("file placeholders = %q", got)
	}
}

func TestCustomParseShapes(t *testing.T) {
	var messages []string
	text, err := (Custom{}).Parse([]byte("hello\n"), func(e Event) {
		if e.Type == "message" {
			messages = append(messages, e.Data.(string))
		}
	})
	if err != nil || text.Text != "hello" || len(messages) != 1 {
		t.Fatalf("text result=%+v err=%v messages=%v", text, err, messages)
	}

	cfg := CustomConfig{Output: "json", TextPath: "result.text", SessionIDPath: "result.session_id", UsageInputPath: "usage.input_tokens", UsageOutputPath: "usage.output_tokens"}
	got, err := (Custom{Config: cfg}).Parse([]byte(`{"result":{"text":"done","session_id":"s1"},"usage":{"input_tokens":7,"output_tokens":8}}`), nil)
	if err != nil || got.Text != "done" || got.SessionID != "s1" || got.InputTokens != 7 || got.OutputTokens != 8 {
		t.Fatalf("json result=%+v err=%v", got, err)
	}

	jsonl := CustomConfig{Output: "jsonl", TextPath: "message", SessionIDPath: "session"}
	got, err = (Custom{Config: jsonl}).Parse([]byte("{\"message\":\"one\"}\n{\"message\":\"two\",\"session\":\"s2\"}\n"), nil)
	if err != nil || got.Text != "two" || got.SessionID != "s2" {
		t.Fatalf("jsonl result=%+v err=%v", got, err)
	}
	var deltas []string
	streaming := CustomConfig{Output: "jsonl", TextPath: "answer", DeltaPath: "delta"}
	got, err = (Custom{Config: streaming}).Parse([]byte("{\"delta\":\"Hel\"}\n{\"delta\":\"lo\",\"answer\":\"Hello\"}\n"), func(e Event) {
		if e.Type == "delta" {
			deltas = append(deltas, e.Data.(string))
		}
	})
	if err != nil || got.Text != "Hello" || !reflect.DeepEqual(deltas, []string{"Hel", "lo"}) {
		t.Fatalf("streaming result=%+v deltas=%v err=%v", got, deltas, err)
	}
	if _, err := (Custom{Config: CustomConfig{Output: "json"}}).Parse([]byte("not json"), nil); err == nil {
		t.Fatal("invalid JSON accepted")
	}
	if _, err := (Custom{}).Parse(nil, nil); err == nil {
		t.Fatal("empty output accepted")
	}
}

func TestCustomEventMap(t *testing.T) {
	cfg := CustomConfig{
		Output: "jsonl",
		Events: &CustomEventMap{
			Message: "msg", Delta: "d", Reasoning: "think", Question: "ask",
			ToolCall:   &CustomToolCallMap{Name: "tool.name", ID: "tool.id", Input: "tool.input"},
			ToolResult: &CustomToolResultMap{ID: "tool.id", Name: "tool.name", Output: "tool.output", IsError: "tool.error"},
			Usage:      &CustomUsageMap{InputTokens: "u.in", OutputTokens: "u.out"},
		},
	}
	raw := strings.Join([]string{
		`{"d":"he","msg":"he"}`,
		`{"d":"llo","msg":"hello","think":"plan","ask":"Continue?","tool":{"id":"t1","name":"Read","input":{"path":"a"},"output":"body","error":false},"u":{"in":7,"out":8}}`,
	}, "\n")
	var events []Event
	got, err := (Custom{Config: cfg}).Parse([]byte(raw), func(e Event) { events = append(events, e) })
	if err != nil || got.Text != "hello" || got.InputTokens != 7 || got.OutputTokens != 8 {
		t.Fatalf("result=%+v err=%v", got, err)
	}
	seen := map[string]any{}
	for _, event := range events {
		seen[event.Type] = event.Data
	}
	if seen["question"] == nil || seen["reasoning"] == nil || seen["tool_call"] == nil || seen["tool_result"] == nil {
		t.Fatalf("events = %v", seen)
	}
	call, _ := seen["tool_call"].(map[string]any)
	if call["name"] != "Read" || call["id"] != "t1" {
		t.Fatalf("tool call = %v", call)
	}
	result, _ := seen["tool_result"].(map[string]any)
	if result["output"] != "body" || result["id"] != "t1" {
		t.Fatalf("tool result = %v", result)
	}
}

func TestCustomInteractiveRequiresStdin(t *testing.T) {
	_, err := ParseCustomConfig(map[string]any{"command": []string{"agent"}, "interactive": true, "input": "arg"})
	if err == nil {
		t.Fatal("interactive with arg input accepted")
	}
	if _, err := ParseCustomConfig(map[string]any{"command": []string{"agent"}, "interactive": true}); err != nil {
		t.Fatalf("interactive stdin rejected: %v", err)
	}
}

func TestCustomExitFailure(t *testing.T) {
	cfg := CustomConfig{AuthExitCodes: []int{3}, RateLimitExitCodes: []int{4}}
	if kind := KindOf(CustomExitFailure(cfg, 3, "no")); kind != FailureAuth {
		t.Fatalf("3 => %s", kind)
	}
	if kind := KindOf(CustomExitFailure(cfg, 4, "slow")); kind != FailureRateLimited {
		t.Fatalf("4 => %s", kind)
	}
	if kind := KindOf(CustomExitFailure(cfg, 9, "boom")); kind != FailureEngine {
		t.Fatalf("9 => %s", kind)
	}
	if !reflect.DeepEqual(cfg.AuthExitCodes, []int{3}) {
		t.Fatal("config mutated")
	}
}
