package engines

import (
	"strings"
	"testing"
)

func collectEvents(t *testing.T, engine string, raw string) (Result, []Event) {
	t.Helper()
	var events []Event
	result, err := parse(engine, []byte(raw), func(event Event) { events = append(events, event) })
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return result, events
}

func eventData(t *testing.T, events []Event, typ string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, event := range events {
		if event.Type != typ {
			continue
		}
		data, _ := event.Data.(map[string]any)
		out = append(out, data)
	}
	return out
}

func TestCodexToolAndReasoningEvents(t *testing.T) {
	result, events := collectEvents(t, "codex", strings.Join([]string{
		`{"type":"thread.started","thread_id":"t1"}`,
		`{"type":"item.started","item":{"id":"c1","type":"command_execution","command":"echo hi"}}`,
		`{"type":"item.completed","item":{"id":"c1","type":"command_execution","command":"echo hi","aggregated_output":"hi","exit_code":0}}`,
		`{"type":"item.completed","item":{"id":"r1","type":"reasoning","text":"thinking"}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"done"}}`,
		`{"type":"turn.completed","usage":{"input_tokens":3,"output_tokens":4}}`,
	}, "\n"))
	if result.Text != "done" || result.SessionID != "t1" || result.InputTokens != 3 || result.OutputTokens != 4 {
		t.Fatalf("result = %+v", result)
	}
	calls := eventData(t, events, "tool_call")
	if len(calls) != 1 || calls[0]["name"] != "command_execution" {
		t.Fatalf("tool calls = %v", calls)
	}
	if input, _ := calls[0]["input"].(map[string]any); input["command"] != "echo hi" {
		t.Fatalf("tool input = %v", calls[0]["input"])
	}
	results := eventData(t, events, "tool_result")
	if len(results) != 1 || results[0]["output"] != "hi" || results[0]["exit_code"] != int64(0) {
		t.Fatalf("tool results = %v", results)
	}
	reasoning := eventData(t, events, "reasoning")
	if len(reasoning) != 1 || reasoning[0]["text"] != "thinking" {
		t.Fatalf("reasoning = %v", reasoning)
	}
}

func TestClaudeToolAndReasoningEvents(t *testing.T) {
	result, events := collectEvents(t, "claude_code", strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"s1"}`,
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"plan"},{"type":"tool_use","id":"u1","name":"Read","input":{"file_path":"a.txt"}},{"type":"text","text":"using"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"u1","content":"file body"}]}}`,
		`{"type":"result","result":"done","usage":{"input_tokens":1,"output_tokens":2}}`,
	}, "\n"))
	if result.Text != "done" || result.SessionID != "s1" {
		t.Fatalf("result = %+v", result)
	}
	if calls := eventData(t, events, "tool_call"); len(calls) != 1 || calls[0]["name"] != "Read" {
		t.Fatalf("tool calls = %v", calls)
	}
	if results := eventData(t, events, "tool_result"); len(results) != 1 || results[0]["output"] != "file body" {
		t.Fatalf("tool results = %v", results)
	}
	if reasoning := eventData(t, events, "reasoning"); len(reasoning) != 1 || reasoning[0]["text"] != "plan" {
		t.Fatalf("reasoning = %v", reasoning)
	}
}

func TestToolEventPayloadIsBounded(t *testing.T) {
	long := strings.Repeat("x", maxEventText*2)
	_, events := collectEvents(t, "codex", `{"type":"item.started","item":{"id":"c1","type":"command_execution","command":"`+long+`"}}
{"type":"item.completed","item":{"type":"agent_message","text":"done"}}`)
	calls := eventData(t, events, "tool_call")
	input, _ := calls[0]["input"].(map[string]any)
	command, _ := input["command"].(string)
	if len(command) > maxEventText+32 || !strings.HasSuffix(command, "(truncated)") {
		t.Fatalf("command not bounded: %d bytes", len(command))
	}
}
