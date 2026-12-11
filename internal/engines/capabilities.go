package engines

import (
	"slices"
	"sort"
	"strings"
)

// EngineCapabilities declares structured capability flags and limits for an engine or model.
type EngineCapabilities struct {
	StructuredOutput bool `json:"structuredOutput"`
	Tools            bool `json:"tools"`
	Vision           bool `json:"vision"`
	Sessions         bool `json:"sessions"`
	InteractiveInput bool `json:"interactiveInput"`
	WorkspaceWrite   bool `json:"workspaceWrite"`
	ReasoningEffort  bool `json:"reasoningEffort"`
	MaxContextTokens int  `json:"maxContextTokens,omitempty"`
	MaxOutputTokens  int  `json:"maxOutputTokens,omitempty"`
	Speed            bool `json:"speed,omitempty"`
}

// ModelCapabilityOverride carries optional per-model capability overrides from account_models.
type ModelCapabilityOverride struct {
	MaxContextTokens *int
	MaxOutputTokens  *int
	Tools            *bool
	Vision           *bool
	StructuredOutput *bool
	HasSpeed         bool
	HasEffort        bool
}

var knownCapabilityNames = map[string]bool{
	"structuredOutput": true,
	"tools":            true,
	"vision":           true,
	"sessions":         true,
	"interactiveInput": true,
	"workspaceWrite":   true,
	"reasoningEffort":  true,
	"speed":            true,
}

// ValidCapabilityName reports whether c is a recognized capability identifier.
func ValidCapabilityName(c string) bool {
	return knownCapabilityNames[strings.TrimSpace(c)]
}

// EffectiveCapabilities merges engine defaults with optional per-model overrides.
func EffectiveCapabilities(engine string, override *ModelCapabilityOverride) EngineCapabilities {
	var base EngineCapabilities
	if desc, ok := Lookup(engine); ok {
		base = desc.CapabilityMatrix
	}
	if override == nil {
		return base
	}
	if override.MaxContextTokens != nil && *override.MaxContextTokens > 0 {
		base.MaxContextTokens = *override.MaxContextTokens
	}
	if override.MaxOutputTokens != nil && *override.MaxOutputTokens > 0 {
		base.MaxOutputTokens = *override.MaxOutputTokens
	}
	if override.Tools != nil {
		base.Tools = *override.Tools
	}
	if override.Vision != nil {
		base.Vision = *override.Vision
	}
	if override.StructuredOutput != nil {
		base.StructuredOutput = *override.StructuredOutput
	}
	if override.HasSpeed {
		base.Speed = true
	}
	if override.HasEffort {
		base.ReasoningEffort = true
	}
	return base
}

// MissingCapabilities returns sorted capability names required by reqs that caps lacks.
func MissingCapabilities(caps EngineCapabilities, reqs []string) []string {
	var missing []string
	seen := map[string]bool{}
	for _, r := range reqs {
		name := strings.TrimSpace(r)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		var has bool
		switch name {
		case "structuredOutput":
			has = caps.StructuredOutput
		case "tools":
			has = caps.Tools
		case "vision":
			has = caps.Vision
		case "sessions":
			has = caps.Sessions
		case "interactiveInput":
			has = caps.InteractiveInput
		case "workspaceWrite":
			has = caps.WorkspaceWrite
		case "reasoningEffort":
			has = caps.ReasoningEffort
		case "speed":
			has = caps.Speed
		}
		if !has {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	return missing
}

// MergeCapabilities returns the union of capability matrices across targets so /v1/models summarizes
// what a profile can serve on at least one target.
func MergeCapabilities(list []EngineCapabilities) EngineCapabilities {
	var out EngineCapabilities
	for _, c := range list {
		out.StructuredOutput = out.StructuredOutput || c.StructuredOutput
		out.Tools = out.Tools || c.Tools
		out.Vision = out.Vision || c.Vision
		out.Sessions = out.Sessions || c.Sessions
		out.InteractiveInput = out.InteractiveInput || c.InteractiveInput
		out.WorkspaceWrite = out.WorkspaceWrite || c.WorkspaceWrite
		out.ReasoningEffort = out.ReasoningEffort || c.ReasoningEffort
		out.Speed = out.Speed || c.Speed
		if c.MaxContextTokens > out.MaxContextTokens {
			out.MaxContextTokens = c.MaxContextTokens
		}
		if c.MaxOutputTokens > out.MaxOutputTokens {
			out.MaxOutputTokens = c.MaxOutputTokens
		}
	}
	return out
}

// UniqueCapabilities deduplicates and sorts non-empty capability names.
func UniqueCapabilities(lists ...[]string) []string {
	var out []string
	for _, list := range lists {
		for _, item := range list {
			item = strings.TrimSpace(item)
			if item != "" && !slices.Contains(out, item) {
				out = append(out, item)
			}
		}
	}
	sort.Strings(out)
	return out
}
