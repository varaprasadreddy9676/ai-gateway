package engines

import (
	"os"
	"path/filepath"
	"reflect"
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
	}{{Codex{}, []string{"codex", "exec", "--json", "--skip-git-repo-check", "--sandbox", "read-only", "-m", "m", "--output-schema", "schema.json", "-"}}, {ClaudeCode{}, []string{"claude", "-p", "--output-format", "stream-json", "--verbose", "--model", "m", "--allowedTools", "Read,Glob,Grep", "--json-schema", "schema.json", "--", "hello"}}, {Agy{}, []string{"agy", "-p", "hello", "--output-format", "stream-json", "--json-schema", "schema.json", "--sandbox"}}}
	for _, tt := range tests {
		if got := tt.a.Command(s); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: %#v", tt.a.Engine(), got)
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
