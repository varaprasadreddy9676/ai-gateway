package profiles

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

var ErrInvalid = errors.New("invalid profile")

func Save(ctx context.Context, s *store.Store, p store.Profile, create bool) error {
	if p.Name == "" || (p.Kind != "agent" && p.Kind != "model") || len(p.Targets) == 0 || p.TimeoutS < 1 {
		return ErrInvalid
	}
	if p.Capability != nil && !validCapability(*p.Capability) {
		return ErrInvalid
	}
	for _, t := range p.Targets {
		if !validEngine(t.Engine) || t.Model == "" || (t.Speed != "" && t.Speed != "standard" && t.Speed != "fast") || (t.AllowCustomModel && t.Engine != "claude_code") {
			return ErrInvalid
		}
		valid, err := s.ValidateTargetModel(ctx, t.Engine, t.Model, t.AllowCustomModel, t.Effort, t.Speed)
		if err != nil {
			return err
		}
		if !valid {
			return ErrInvalid
		}
	}
	if len(p.Defaults) == 0 {
		p.Defaults = json.RawMessage(`{}`)
	}
	if !json.Valid(p.Defaults) {
		return ErrInvalid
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
