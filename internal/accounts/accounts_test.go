package accounts

import "testing"

func TestModelEngineValidation(t *testing.T) {
	for _, engine := range []string{"openai", "anthropic", "gemini", "ollama", "openai_compatible"} {
		auth := "api_key"
		cfg := map[string]any{}
		if engine == "ollama" || engine == "openai_compatible" {
			auth = "none"
			cfg["base_url"] = "http://local.test"
		}
		if _, err := Validate(Input{ID: "acct", Name: "account", Engine: engine, AuthMethod: auth, Config: cfg, MaxConcurrency: 1, Enabled: true}); err != nil {
			t.Errorf("engine %s rejected: %v", engine, err)
		}
	}
}

func TestLocalModelAccountRequiresBaseURL(t *testing.T) {
	for _, engine := range []string{"ollama", "openai_compatible"} {
		if _, err := Validate(Input{ID: "acct", Name: "local", Engine: engine, AuthMethod: "none", MaxConcurrency: 1}); err == nil {
			t.Errorf("%s accepted without base_url", engine)
		}
	}
}

func TestModelEngineRejectsSubscriptionAuth(t *testing.T) {
	for _, engine := range []string{"openai", "anthropic", "gemini", "ollama", "openai_compatible"} {
		if _, err := Validate(Input{ID: "acct", Name: "local", Engine: engine, AuthMethod: "subscription", Config: map[string]any{"base_url": "http://local"}, MaxConcurrency: 1}); err == nil {
			t.Errorf("%s accepted subscription auth", engine)
		}
	}
}
