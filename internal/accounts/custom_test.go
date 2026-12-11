package accounts

import (
	"errors"
	"testing"
)

func TestCustomSubscriptionRequiresLoginCommand(t *testing.T) {
	in := Input{Name: "agent", Engine: "custom", AuthMethod: "subscription", Enabled: true, MaxConcurrency: 1,
		Config: map[string]any{"command": []string{"agent", "run"}}}
	if _, err := Validate(in); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing login_command: %v", err)
	}
	in.Config["login_command"] = []string{"agent", "login"}
	if _, err := Validate(in); err != nil {
		t.Fatalf("valid subscription: %v", err)
	}
	in.AuthMethod = "api_key"
	in.Config = map[string]any{"command": []string{"agent", "run"}, "api_key_env": "AGENT_KEY"}
	if _, err := Validate(in); err != nil {
		t.Fatalf("valid api_key: %v", err)
	}
}

func TestExtraHeadersValidation(t *testing.T) {
	valid := Input{Name: "provider", Engine: "openai_compatible", AuthMethod: "none", Enabled: true, MaxConcurrency: 1,
		Config: map[string]any{"base_url": "https://example.test/v1", "extra_headers": map[string]any{"X-Tenant": "acme"}}}
	if _, err := Validate(valid); err != nil {
		t.Fatalf("valid headers: %v", err)
	}
	for _, name := range []string{"Authorization", "Host", "X-Api-Key", "Content-Length"} {
		bad := Input{Name: "provider", Engine: "openai_compatible", AuthMethod: "none", Enabled: true, MaxConcurrency: 1,
			Config: map[string]any{"base_url": "https://example.test/v1", "extra_headers": map[string]any{name: "x"}}}
		if _, err := Validate(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("denied header %s accepted", name)
		}
	}
}
