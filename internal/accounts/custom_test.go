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
