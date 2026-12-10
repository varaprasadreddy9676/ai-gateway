package accounts

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

var ErrInvalid = errors.New("invalid account")

type Input struct {
	ID, Name, Engine, AuthMethod, GroupName string
	Config                                  map[string]any
	Enabled                                 bool
	MaxConcurrency                          int
}

func ValidEngine(v string) bool { return v == "codex" || v == "claude_code" || v == "agy" }

func Validate(in Input) (store.Account, error) {
	if in.Name == "" || !ValidEngine(in.Engine) || (in.AuthMethod != "subscription" && in.AuthMethod != "api_key") || in.MaxConcurrency < 1 {
		return store.Account{}, ErrInvalid
	}
	cfg, err := json.Marshal(in.Config)
	if err != nil {
		return store.Account{}, err
	}
	if in.Config == nil {
		cfg = []byte("{}")
	}
	a := store.Account{ID: in.ID, Name: in.Name, Engine: in.Engine, AuthMethod: in.AuthMethod, Config: json.RawMessage(cfg), StateVolume: "gw-acct-" + in.ID, Enabled: in.Enabled, MaxConcurrency: in.MaxConcurrency, Health: "unknown"}
	if in.GroupName != "" {
		a.GroupName = &in.GroupName
	}
	return a, nil
}
func Create(ctx context.Context, s *store.Store, in Input) (store.Account, error) {
	a, err := Validate(in)
	if err != nil {
		return store.Account{}, err
	}
	return a, s.CreateAccount(ctx, a)
}
