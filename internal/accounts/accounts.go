package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

var ErrInvalid = errors.New("invalid account")

var headerNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)

var deniedHeaders = map[string]bool{
	"authorization": true, "proxy-authorization": true, "host": true,
	"content-length": true, "connection": true, "transfer-encoding": true,
	"cookie": true, "x-api-key": true, "x-goog-api-key": true,
}

type Input struct {
	ID, Name, Engine, AuthMethod, GroupName string
	Config                                  map[string]any
	Enabled                                 bool
	MaxConcurrency                          int
}

func ValidEngine(v string) bool { return engines.Valid(v) }

func Validate(in Input) (store.Account, error) {
	if in.Name == "" || !ValidEngine(in.Engine) || in.MaxConcurrency < 1 {
		return store.Account{}, ErrInvalid
	}
	modelEngine := engines.IsModel(in.Engine)
	if modelEngine {
		if (in.Engine == "ollama" || in.Engine == "openai_compatible") && in.AuthMethod != "none" && in.AuthMethod != "api_key" {
			return store.Account{}, ErrInvalid
		}
		if in.Engine != "ollama" && in.Engine != "openai_compatible" && in.AuthMethod != "api_key" {
			return store.Account{}, ErrInvalid
		}
		base, hasBase := in.Config["base_url"].(string)
		if _, present := in.Config["base_url"]; present && !hasBase {
			return store.Account{}, ErrInvalid
		}
		if (in.Engine == "ollama" || in.Engine == "openai_compatible") && (!hasBase || strings.TrimSpace(base) == "") {
			return store.Account{}, ErrInvalid
		}
		if hasBase && strings.TrimSpace(base) != "" {
			u, err := url.Parse(strings.TrimSpace(base))
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return store.Account{}, ErrInvalid
			}
		}
		if raw, ok := in.Config["extra_headers"]; ok {
			headers, ok := raw.(map[string]any)
			if !ok || len(headers) > 32 {
				return store.Account{}, ErrInvalid
			}
			for name, value := range headers {
				if !headerNameRE.MatchString(name) || len(name) > 100 || deniedHeaders[strings.ToLower(name)] {
					return store.Account{}, ErrInvalid
				}
				text, ok := value.(string)
				if !ok || len(text) > 2048 || strings.ContainsAny(text, "\r\n") {
					return store.Account{}, ErrInvalid
				}
			}
		}
	} else if in.Engine == "custom" {
		if in.AuthMethod != "none" && in.AuthMethod != "api_key" && in.AuthMethod != "subscription" {
			return store.Account{}, ErrInvalid
		}
		cfg, err := engines.ParseCustomConfig(in.Config)
		if err != nil {
			return store.Account{}, ErrInvalid
		}
		if cfg.APIKeyEnv != "" && in.AuthMethod != "api_key" {
			return store.Account{}, ErrInvalid
		}
		if in.AuthMethod == "api_key" && cfg.APIKeyEnv == "" {
			return store.Account{}, ErrInvalid
		}
		if in.AuthMethod == "subscription" && len(cfg.LoginCommand) == 0 {
			return store.Account{}, ErrInvalid
		}
		if in.AuthMethod == "none" && len(cfg.LoginCommand) > 0 {
			// A login command with no sign-in auth would never run; reject the contradiction.
			return store.Account{}, ErrInvalid
		}
	} else if in.AuthMethod != "subscription" && in.AuthMethod != "api_key" {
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
