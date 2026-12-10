package engines

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func sample(t *testing.T, p string) []byte {
	t.Helper()
	b, e := os.ReadFile(filepath.Join(p, "testdata/output.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestCodexParse(t *testing.T) {
	r, e := (Codex{}).Parse(sample(t, "codex"), nil)
	if e != nil || r.Text != "sample answer" || r.InputTokens != 12 || r.OutputTokens != 4 {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestClaudeParse(t *testing.T) {
	r, e := (ClaudeCode{}).Parse(sample(t, "claudecode"), nil)
	if e != nil || r.Text != "sample answer" || r.Structured == nil || r.InputTokens != 12 {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestAgyParse(t *testing.T) {
	r, e := (Agy{}).Parse(sample(t, "agy"), nil)
	if e != nil || r.Text != "sample answer" || r.InputTokens != 12 {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestAdapterCommands(t *testing.T) {
	s := Spec{Model: "m", OutputSchema: "schema.json", Instructions: "hello"}
	tests := []struct {
		a    Adapter
		want []string
	}{{Codex{}, []string{"codex", "exec", "--json", "--skip-git-repo-check", "--sandbox", "danger-full-access", "-c", `approval_policy="never"`, "-m", "m", "--output-schema", "schema.json", "-"}}, {ClaudeCode{}, []string{"claude", "-p", "--output-format", "stream-json", "--verbose", "--model", "m", "--allowedTools", "Read,Glob,Grep", "--json-schema", "schema.json", "--", "hello"}}, {Agy{}, []string{"agy", "-p", "hello", "--output-format", "stream-json", "--model", "m", "--json-schema", "schema.json", "--sandbox"}}}
	for _, tt := range tests {
		if got := tt.a.Command(s); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: %#v", tt.a.Engine(), got)
		}
	}
}

func TestResumeCommands(t *testing.T) {
	s := Spec{Model: "m", Instructions: "continue"}
	if got := (Codex{}).Resume(s, "thread-1"); !reflect.DeepEqual(got, []string{"codex", "exec", "resume", "--json", "--skip-git-repo-check", "-c", `sandbox_mode="danger-full-access"`, "-c", `approval_policy="never"`, "-m", "m", "thread-1", "-"}) {
		t.Fatalf("codex resume: %#v", got)
	}
	if got := (ClaudeCode{}).Resume(s, "session-1"); !reflect.DeepEqual(got, []string{"claude", "-p", "--resume", "session-1", "--output-format", "stream-json", "--verbose", "--model", "m", "--allowedTools", "Read,Glob,Grep", "--", "continue"}) {
		t.Fatalf("claude resume: %#v", got)
	}
	if got := (Agy{}).Resume(s, "conversation-1"); !reflect.DeepEqual(got, []string{"agy", "--conversation", "conversation-1", "-p", "continue", "--output-format", "stream-json", "--model", "m", "--sandbox"}) {
		t.Fatalf("agy resume: %#v", got)
	}
}

func TestEngineCommandsCarryEffortAndSpeed(t *testing.T) {
	s := Spec{Model: "gpt-6-luna", Effort: "high", Speed: "fast", Instructions: "go"}
	codex := (Codex{}).Command(s)
	if !containsArgs(codex, `model_reasoning_effort="high"`) || !containsArgs(codex, `service_tier="priority"`) {
		t.Fatalf("codex flags missing: %#v", codex)
	}
	claude := (ClaudeCode{}).Command(s)
	if !containsSequence(claude, "--effort", "high") {
		t.Fatalf("claude effort missing: %#v", claude)
	}
	agy := (Agy{}).Command(s)
	if !containsSequence(agy, "--effort", "high") || !containsSequence(agy, "--model", "gpt-6-luna") {
		t.Fatalf("agy flags missing: %#v", agy)
	}
	for _, a := range []Adapter{Codex{}, ClaudeCode{}, Agy{}} {
		args := a.Resume(s, "resume")
		if a.Engine() == "codex" && (!containsArgs(args, `model_reasoning_effort="high"`) || !containsArgs(args, `service_tier="priority"`)) {
			t.Errorf("codex resume flags missing: %#v", args)
		}
		if a.Engine() != "codex" && !containsSequence(args, "--effort", "high") {
			t.Errorf("%s resume effort missing: %#v", a.Engine(), args)
		}
	}
}

func containsArgs(args []string, want string) bool {
	for _, v := range args {
		if v == want {
			return true
		}
	}
	return false
}
func containsSequence(args []string, a, b string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == a && args[i+1] == b {
			return true
		}
	}
	return false
}

func TestParseCapturesCLISessionIDs(t *testing.T) {
	cases := []struct{ engine, raw, want string }{
		{"codex", `{"type":"thread.started","thread_id":"thread-1"}` + "\n" + `{"type":"item.completed","item":{"type":"agent_message","text":"ok"}}` + "\n", "thread-1"},
		{"claude_code", `{"type":"system","subtype":"init","session_id":"session-1"}` + "\n" + `{"type":"result","result":"ok"}` + "\n", "session-1"},
		{"agy", `{"type":"result","conversation_id":"conversation-1","result":"ok"}` + "\n", "conversation-1"},
	}
	for _, tt := range cases {
		got, err := parse(tt.engine, []byte(tt.raw), nil)
		if err != nil || got.SessionID != tt.want {
			t.Errorf("%s id=%q err=%v", tt.engine, got.SessionID, err)
		}
	}
}

// TestRealCLIOutputs parses output captured from the real CLIs (one tiny prompt each, Dec 2026).
func TestRealCLIOutputs(t *testing.T) {
	cases := []struct {
		dir, file string
		a         Adapter
	}{
		{"codex", "real-0.172.0.jsonl", Codex{}},
		{"claudecode", "real-2.1.263.jsonl", ClaudeCode{}},
		{"agy", "real-1.5.27.jsonl", Agy{}},
	}
	for _, c := range cases {
		raw, err := os.ReadFile(filepath.Join(c.dir, "testdata", c.file))
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.a.Parse(raw, func(Event) {})
		if err != nil || res.Text != "pong" || res.InputTokens == 0 {
			t.Fatalf("%s: text=%q in=%d err=%v", c.dir, res.Text, res.InputTokens, err)
		}
	}
}

func TestFailureMessageSurfaced(t *testing.T) {
	codex := `{"type":"thread.started","thread_id":"t1"}
{"type":"turn.started"}
{"type":"error","message":"The 'gpt-x' model is not supported when using Codex with a ChatGPT account."}
{"type":"turn.failed","error":{"message":"The 'gpt-x' model is not supported when using Codex with a ChatGPT account."}}`
	if _, err := (Codex{}).Parse([]byte(codex), nil); err == nil || !strings.Contains(err.Error(), "not supported when using Codex") {
		t.Fatalf("codex failure not surfaced: %v", err)
	}
	claude := `{"type":"result","subtype":"success","is_error":true,"result":"Invalid API key"}`
	if _, err := (ClaudeCode{}).Parse([]byte(claude), nil); err == nil || !strings.Contains(err.Error(), "Invalid API key") {
		t.Fatalf("claude failure not surfaced: %v", err)
	}
}

func TestIsModel(t *testing.T) {
	for _, engine := range []string{"openai", "anthropic", "gemini", "ollama", "openai_compatible"} {
		if !IsModel(engine) {
			t.Fatalf("%s should be a model engine", engine)
		}
	}
	for _, engine := range []string{"codex", "claude_code", "agy", ""} {
		if IsModel(engine) {
			t.Fatalf("%s should not be a model engine", engine)
		}
	}
}

func TestAgentPolicyCommands(t *testing.T) {
	codex := strings.Join((Codex{}).Command(Spec{Model: "m", Policy: Policy{Sandbox: "read-only"}}), " ")
	if !strings.Contains(codex, "--sandbox read-only") {
		t.Fatalf("codex sandbox policy missing: %s", codex)
	}
	def := strings.Join((Codex{}).Command(Spec{Model: "m"}), " ")
	if !strings.Contains(def, "--sandbox danger-full-access") {
		t.Fatalf("codex default sandbox changed: %s", def)
	}
	resume := strings.Join((Codex{}).Resume(Spec{Model: "m", Policy: Policy{Sandbox: "workspace-write"}}, "id"), " ")
	if !strings.Contains(resume, `sandbox_mode="workspace-write"`) {
		t.Fatalf("codex resume policy missing: %s", resume)
	}
	claude := strings.Join((ClaudeCode{}).Command(Spec{Model: "m", Policy: Policy{AllowedTools: []string{"Read", "Bash"}}}), " ")
	if !strings.Contains(claude, "--allowedTools Read,Bash") {
		t.Fatalf("claude tools policy missing: %s", claude)
	}
	if !strings.Contains(strings.Join((ClaudeCode{}).Command(Spec{Model: "m"}), " "), "--allowedTools Read,Glob,Grep") {
		t.Fatal("claude default tools changed")
	}
}
