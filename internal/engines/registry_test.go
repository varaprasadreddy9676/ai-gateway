package engines

import "testing"

func TestRegistryBuiltins(t *testing.T) {
	for _, name := range []string{"codex", "claude_code", "agy", "custom"} {
		d, ok := Lookup(name)
		if !ok || d.Kind != KindAgent || !Valid(name) {
			t.Fatalf("%s = %+v, ok=%v", name, d, ok)
		}
	}
	for _, name := range []string{"openai", "anthropic", "gemini", "ollama", "openai_compatible"} {
		if !IsModel(name) {
			t.Fatalf("%s is not a model engine", name)
		}
	}
	if IsModel("custom") || IsModel("codex") {
		t.Fatal("agent engine reported as model")
	}
	if _, ok := Lookup("not-an-engine"); ok || Valid("not-an-engine") {
		t.Fatal("unknown engine accepted")
	}
	names := CLIEngineNames()
	if len(names) != 4 || names[0] != "agy" || names[3] != "custom" {
		t.Fatalf("CLI names = %v", names)
	}
	all := Engines()
	if len(all) != 9 {
		t.Fatalf("engines = %d", len(all))
	}
	custom, _ := Lookup("custom")
	if len(custom.ConfigSchema) == 0 {
		t.Fatal("custom engine has no config schema")
	}
}

func TestCLIAPIKeyEnv(t *testing.T) {
	cases := []struct {
		engine string
		config map[string]any
		want   string
	}{
		{"codex", nil, "OPENAI_API_KEY"},
		{"claude_code", nil, "ANTHROPIC_API_KEY"},
		{"agy", nil, "GEMINI_API_KEY"},
		{"codex", map[string]any{"api_key_env": "CUSTOM_KEY"}, "CUSTOM_KEY"},
		{"custom", map[string]any{"api_key_env": "AGENT_KEY"}, "AGENT_KEY"},
	}
	for _, tc := range cases {
		if got := CLIAPIKeyEnv(tc.engine, tc.config); got != tc.want {
			t.Fatalf("CLIAPIKeyEnv(%s) = %q, want %q", tc.engine, got, tc.want)
		}
	}
}
