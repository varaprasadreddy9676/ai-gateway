package profiles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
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
	case p.RoutingMode != "" && p.RoutingMode != "model_only" && p.RoutingMode != "agent_only" && p.RoutingMode != "mixed":
		return invalid("routing_mode must be model_only, agent_only or mixed")
	}
	if p.Capability != nil && !validCapability(*p.Capability) {
		return invalid("capability may only contain lowercase letters, digits, - and _")
	}
	for _, rc := range p.RequiredCapabilities {
		if !engines.ValidCapabilityName(rc) {
			return invalid("unknown required capability %q", rc)
		}
	}
	p.RequiredCapabilities = engines.UniqueCapabilities(p.RequiredCapabilities)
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
		caps := s.EffectiveTargetCapabilities(ctx, t.Engine, t.Model)
		if missing := engines.MissingCapabilities(caps, p.RequiredCapabilities); len(missing) > 0 {
			return invalid("target %d (%s/%s): missing required capabilities: %s", i+1, t.Engine, t.Model, strings.Join(missing, ", "))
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
	policy, err := ParsePolicy(p.Policy)
	if err != nil {
		return invalid("policy: %s", err)
	}
	p.Policy = mustPolicyJSON(policy)
	return s.SaveProfile(ctx, p, create)
}

func validEngine(v string) bool { return engines.Valid(v) }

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

// CompatibilityResult summarizes how a profile's targets match a set of capability requirements.
type CompatibilityResult struct {
	ProfileExists        bool                       `json:"profile_exists"`
	TotalTargets         int                        `json:"total_targets"`
	CompatibleTargets    int                        `json:"compatible_targets"`
	HasModelEngineTarget bool                       `json:"has_model_engine_target"`
	Required             []string                   `json:"required"`
	MissingByTarget      map[string][]string        `json:"missing_by_target"`
	MergedCapabilities   engines.EngineCapabilities `json:"capabilities"`
}

// CheckCompatibility inspects all configured targets of profileName against required capabilities
// unioned with the profile's own stored required_capabilities.
func CheckCompatibility(ctx context.Context, s *store.Store, profileName string, required []string) (CompatibilityResult, error) {
	var profileID string
	var storedReqRaw []byte
	err := s.DB.QueryRow(ctx, `SELECT id, required_capabilities FROM profiles WHERE name=$1`, profileName).Scan(&profileID, &storedReqRaw)
	if err != nil {
		return CompatibilityResult{ProfileExists: false}, nil
	}
	var storedReqs []string
	if len(storedReqRaw) > 0 {
		_ = json.Unmarshal(storedReqRaw, &storedReqs)
	}
	allReq := engines.UniqueCapabilities(storedReqs, required)

	rows, err := s.DB.Query(ctx, `SELECT engine, model FROM profile_targets WHERE profile_id=$1 ORDER BY position`, profileID)
	if err != nil {
		return CompatibilityResult{}, err
	}
	type targetPair struct {
		engine string
		model  string
	}
	var targets []targetPair
	for rows.Next() {
		var eng, model string
		if err := rows.Scan(&eng, &model); err != nil {
			rows.Close()
			return CompatibilityResult{}, err
		}
		targets = append(targets, targetPair{engine: eng, model: model})
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return CompatibilityResult{}, rowsErr
	}

	res := CompatibilityResult{
		ProfileExists:   true,
		Required:        allReq,
		MissingByTarget: map[string][]string{},
	}
	var capList []engines.EngineCapabilities
	for _, tp := range targets {
		res.TotalTargets++
		if desc, ok := engines.Lookup(tp.engine); ok && desc.Kind == engines.KindModel {
			res.HasModelEngineTarget = true
		}
		caps := s.EffectiveTargetCapabilities(ctx, tp.engine, tp.model)
		capList = append(capList, caps)
		missing := engines.MissingCapabilities(caps, allReq)
		if len(missing) == 0 {
			res.CompatibleTargets++
		} else {
			res.MissingByTarget[tp.engine+":"+tp.model] = missing
		}
	}
	res.MergedCapabilities = engines.MergeCapabilities(capList)
	return res, nil
}

// ParsePolicy validates and normalizes an agent execution policy. Unknown fields are rejected so
// a typo cannot silently leave the default (wider) behavior in place.
func ParsePolicy(raw json.RawMessage) (engines.Policy, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return engines.Policy{}, nil
	}
	var policy engines.Policy
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&policy); err != nil {
		return engines.Policy{}, fmt.Errorf("invalid policy: %s", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return engines.Policy{}, errors.New("invalid policy: trailing data")
	}
	switch policy.Sandbox {
	case "", "read-only", "workspace-write", "danger-full-access":
	default:
		return engines.Policy{}, errors.New("sandbox must be read-only, workspace-write, or danger-full-access")
	}
	if len(policy.AllowedTools) > 32 {
		return engines.Policy{}, errors.New("allowed_tools may list at most 32 tools")
	}
	tools := make([]string, 0, len(policy.AllowedTools))
	seen := map[string]bool{}
	for _, tool := range policy.AllowedTools {
		tool = strings.TrimSpace(tool)
		if tool == "" || len(tool) > 64 {
			return engines.Policy{}, errors.New("allowed_tools entries must be 1-64 characters")
		}
		if seen[tool] {
			continue
		}
		seen[tool] = true
		tools = append(tools, tool)
	}
	policy.AllowedTools = tools
	return policy, nil
}

func mustPolicyJSON(policy engines.Policy) json.RawMessage {
	encoded, err := json.Marshal(policy)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return encoded
}
