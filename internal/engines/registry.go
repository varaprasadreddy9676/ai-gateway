package engines

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

// Kind separates CLI agents from model/embedding providers. It decides where a request runs,
// not just how it is labeled.
type Kind string

const (
	KindAgent Kind = "agent"
	KindModel Kind = "model"
)

// Descriptor is the single source of truth for an engine's identity and configuration surface.
// Built-ins register here; future plugin packs can register the same shape.
type Descriptor struct {
	Name             string             `json:"name"`
	Kind             Kind               `json:"kind"`
	DisplayName      string             `json:"display_name"`
	Description      string             `json:"description"`
	Capabilities     []string           `json:"capabilities,omitempty"`
	CapabilityMatrix EngineCapabilities `json:"capability_matrix"`
	ConfigSchema     json.RawMessage    `json:"config_schema,omitempty"`
}

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)

var registry = map[string]Descriptor{}

// Register adds an engine descriptor. Registration is program initialization, so a duplicate or
// malformed name is a programming error and panics rather than degrading at request time.
func Register(d Descriptor) {
	if !nameRE.MatchString(d.Name) {
		panic("engines: invalid engine name " + d.Name)
	}
	if d.Kind != KindAgent && d.Kind != KindModel {
		panic("engines: invalid kind for " + d.Name)
	}
	if _, exists := registry[d.Name]; exists {
		panic("engines: duplicate engine " + d.Name)
	}
	registry[d.Name] = d
}

func Lookup(name string) (Descriptor, bool) {
	d, ok := registry[name]
	return d, ok
}

func Valid(name string) bool {
	_, ok := registry[name]
	return ok
}

// IsModel reports whether an engine is served by the model gateway rather than a task container.
func IsModel(name string) bool {
	d, ok := registry[name]
	return ok && d.Kind == KindModel
}

// CLIEngineNames returns agent engine names in stable order, for SQL filters and UI lists.
func CLIEngineNames() []string {
	names := make([]string, 0, len(registry))
	for name, d := range registry {
		if d.Kind == KindAgent {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// Engines returns every descriptor in stable name order.
func Engines() []Descriptor {
	out := make([]Descriptor, 0, len(registry))
	for _, d := range registry {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

var customConfigSchema = json.RawMessage(`{
  "type": "object",
  "required": ["command"],
  "properties": {
    "command": {"type": "array", "minItems": 1, "items": {"type": "string"}},
    "input": {"type": "string", "enum": ["stdin", "arg"], "default": "stdin"},
    "output": {"type": "string", "enum": ["text", "json", "jsonl"], "default": "text"},
    "text_path": {"type": "string", "default": "text"},
    "delta_path": {"type": "string"},
    "session_id_path": {"type": "string"},
    "resume_command": {"type": "array", "items": {"type": "string"}},
    "usage_input_path": {"type": "string"},
    "usage_output_path": {"type": "string"},
    "env": {"type": "object", "additionalProperties": {"type": "string"}},
    "api_key_env": {"type": "string"},
    "state_paths": {"type": "array", "maxItems": 16, "items": {"type": "string"}},
    "network": {"type": "string", "enum": ["none", "agent"], "default": "none"},
    "auth_exit_codes": {"type": "array", "items": {"type": "integer", "minimum": 1, "maximum": 255}},
    "rate_limit_exit_codes": {"type": "array", "items": {"type": "integer", "minimum": 1, "maximum": 255}},
    "login_command": {"type": "array", "items": {"type": "string"}},
    "logout_command": {"type": "array", "items": {"type": "string"}},
    "health_command": {"type": "array", "items": {"type": "string"}},
    "version_command": {"type": "array", "items": {"type": "string"}},
    "version_regex": {"type": "string"},
    "interactive": {"type": "boolean", "default": false},
    "events": {
      "type": "object",
      "properties": {
        "message": {"type": "string"},
        "delta": {"type": "string"},
        "reasoning": {"type": "string"},
        "question": {"type": "string"},
        "tool_call": {"type": "object", "required": ["name"], "properties": {"name": {"type": "string"}, "id": {"type": "string"}, "input": {"type": "string"}}},
        "tool_result": {"type": "object", "required": ["output"], "properties": {"id": {"type": "string"}, "name": {"type": "string"}, "output": {"type": "string"}, "is_error": {"type": "string"}}},
        "usage": {"type": "object", "properties": {"input_tokens": {"type": "string"}, "output_tokens": {"type": "string"}}}
      }
    }
  }
}`)

func init() {
	Register(Descriptor{
		Name: "codex", Kind: KindAgent, DisplayName: "Codex", Description: "OpenAI Codex CLI",
		Capabilities: []string{"tasks", "sessions", "subscription", "api_key"},
		CapabilityMatrix: EngineCapabilities{
			StructuredOutput: true, Tools: true, Vision: true, Sessions: true, InteractiveInput: true, WorkspaceWrite: true, ReasoningEffort: true,
			MaxContextTokens: 200000, MaxOutputTokens: 32768, Speed: true,
		},
	})
	Register(Descriptor{
		Name: "claude_code", Kind: KindAgent, DisplayName: "Claude Code", Description: "Anthropic Claude Code CLI",
		Capabilities: []string{"tasks", "sessions", "subscription", "api_key"},
		CapabilityMatrix: EngineCapabilities{
			StructuredOutput: true, Tools: true, Vision: true, Sessions: true, InteractiveInput: true, WorkspaceWrite: true, ReasoningEffort: true,
			MaxContextTokens: 200000, MaxOutputTokens: 32768, Speed: true,
		},
	})
	Register(Descriptor{
		Name: "agy", Kind: KindAgent, DisplayName: "Antigravity", Description: "Google Antigravity CLI",
		Capabilities: []string{"tasks", "sessions", "subscription"},
		CapabilityMatrix: EngineCapabilities{
			StructuredOutput: false, Tools: true, Vision: true, Sessions: true, InteractiveInput: false, WorkspaceWrite: true, ReasoningEffort: false,
			MaxContextTokens: 128000, MaxOutputTokens: 16384,
		},
	})
	Register(Descriptor{
		Name: "custom", Kind: KindAgent, DisplayName: "Custom CLI", Description: "Operator-supplied CLI agent",
		Capabilities: []string{"tasks", "sessions", "resume", "api_key"}, ConfigSchema: customConfigSchema,
		CapabilityMatrix: EngineCapabilities{
			StructuredOutput: true, Tools: true, Vision: false, Sessions: true, InteractiveInput: true, WorkspaceWrite: true, ReasoningEffort: false,
		},
	})
	Register(Descriptor{
		Name: "openai", Kind: KindModel, DisplayName: "OpenAI", Description: "OpenAI models through Bifrost",
		Capabilities: []string{"chat", "embeddings"},
		CapabilityMatrix: EngineCapabilities{
			StructuredOutput: true, Tools: true, Vision: true, Sessions: false, InteractiveInput: false, WorkspaceWrite: false, ReasoningEffort: true,
			MaxContextTokens: 400000, MaxOutputTokens: 32768, Speed: true,
		},
	})
	Register(Descriptor{
		Name: "anthropic", Kind: KindModel, DisplayName: "Anthropic", Description: "Anthropic models through Bifrost",
		Capabilities: []string{"chat"},
		CapabilityMatrix: EngineCapabilities{
			StructuredOutput: true, Tools: true, Vision: true, Sessions: false, InteractiveInput: false, WorkspaceWrite: false, ReasoningEffort: true,
			MaxContextTokens: 200000, MaxOutputTokens: 16384,
		},
	})
	Register(Descriptor{
		Name: "gemini", Kind: KindModel, DisplayName: "Google Gemini", Description: "Gemini models through Bifrost",
		Capabilities: []string{"chat"},
		CapabilityMatrix: EngineCapabilities{
			StructuredOutput: true, Tools: true, Vision: true, Sessions: false, InteractiveInput: false, WorkspaceWrite: false, ReasoningEffort: true,
			MaxContextTokens: 1000000, MaxOutputTokens: 16384,
		},
	})
	Register(Descriptor{
		Name: "ollama", Kind: KindModel, DisplayName: "Ollama", Description: "Local Ollama endpoint through Bifrost",
		Capabilities: []string{"chat", "embeddings"},
		CapabilityMatrix: EngineCapabilities{
			StructuredOutput: true, Tools: true, Vision: false, Sessions: false, InteractiveInput: false, WorkspaceWrite: false, ReasoningEffort: false,
			MaxContextTokens: 128000, MaxOutputTokens: 8192,
		},
	})
	Register(Descriptor{
		Name: "openai_compatible", Kind: KindModel, DisplayName: "OpenAI-compatible", Description: "Any OpenAI-compatible endpoint through Bifrost",
		Capabilities: []string{"chat", "embeddings"},
		CapabilityMatrix: EngineCapabilities{
			StructuredOutput: true, Tools: true, Vision: false, Sessions: false, InteractiveInput: false, WorkspaceWrite: false, ReasoningEffort: false,
			MaxContextTokens: 128000, MaxOutputTokens: 8192,
		},
	})
}

// CLIAPIKeyEnv is the environment variable that receives an API key for a CLI engine.
// Accounts may override it with config.api_key_env; otherwise each vendor CLI gets its
// conventional variable.
func CLIAPIKeyEnv(engine string, config map[string]any) string {
	if raw, ok := config["api_key_env"].(string); ok && strings.TrimSpace(raw) != "" {
		return strings.TrimSpace(raw)
	}
	switch engine {
	case "codex":
		return "OPENAI_API_KEY"
	case "claude_code":
		return "ANTHROPIC_API_KEY"
	case "agy":
		return "GEMINI_API_KEY"
	case "custom":
		return ""
	default:
		return ""
	}
}
