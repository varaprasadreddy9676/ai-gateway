package profiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

var ErrInvalid = errors.New("invalid profile")

// invalid wraps ErrInvalid with a message that tells the caller exactly what to fix.
func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Reason is the human-readable part of a profile validation error ("" for other errors).
func Reason(err error) string {
	if !errors.Is(err, ErrInvalid) {
		return ""
	}
	return strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")
}

func Save(ctx context.Context, s *store.Store, p store.Profile, create bool) error {
	switch {
	case p.Name == "":
		return invalid("name is required")
	case p.Kind != "agent" && p.Kind != "model":
		return invalid("kind must be \"agent\" or \"model\"")
	case len(p.Targets) == 0:
		return invalid("at least one target is required")
	case p.TimeoutS < 1:
		return invalid("timeout_s must be at least 1")
	}
	if p.Capability != nil && !validCapability(*p.Capability) {
		return invalid("capability may only contain lowercase letters, digits, - and _")
	}
	for i, t := range p.Targets {
		switch {
		case !validEngine(t.Engine):
			return invalid("target %d: unknown engine %q", i+1, t.Engine)
		case t.Model == "":
			return invalid("target %d: model is required", i+1)
		case t.Speed != "" && t.Speed != "standard" && t.Speed != "fast":
			return invalid("target %d: speed must be \"standard\" or \"fast\"", i+1)
		case t.AllowCustomModel && t.Engine != "claude_code":
			return invalid("target %d: a custom model name is only allowed for claude_code", i+1)
		}
		valid, err := s.ValidateTargetModel(ctx, t.Engine, t.Model, t.AllowCustomModel, t.Effort, t.Speed)
		if err != nil {
			return err
		}
		if !valid {
			return invalid("target %d: %s does not offer model %q with effort %q and speed %q; pick a model from the account's catalog (Accounts → Refresh models)", i+1, t.Engine, t.Model, t.Effort, t.Speed)
		}
	}
	if len(p.Defaults) == 0 {
		p.Defaults = json.RawMessage(`{}`)
	}
	if !json.Valid(p.Defaults) {
		return invalid("defaults must be valid JSON")
	}
	return s.SaveProfile(ctx, p, create)
}

func validEngine(v string) bool {
	switch v {
	case "codex", "claude_code", "agy", "openai", "anthropic", "gemini", "ollama", "openai_compatible":
		return true
	default:
		return false
	}
}

func validCapability(v string) bool {
	if v == "" || len(v) > 80 || strings.TrimSpace(v) != v {
		return false
	}
	for _, r := range v {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
func Usable(ctx context.Context, s *store.Store, app string) ([]string, error) {
	return s.ListUsableProfiles(ctx, app)
}
