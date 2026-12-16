package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

type localOnly struct{}

func (localOnly) Load(string) (any, error) {
	return nil, errors.New("external schema references disabled")
}

func compileSchema(raw []byte) (*jsonschema.Schema, error) {
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.UseLoader(localOnly{})
	const name = "urn:gateway:task"
	if err := c.AddResource(name, doc); err != nil {
		return nil, err
	}
	return c.Compile(name)
}

// ValidateSchema reports whether raw is a usable output schema, so a bad one is rejected before
// any model turn is spent.
func ValidateSchema(raw []byte) error {
	_, err := compileSchema(raw)
	return err
}

// Check the strict subset used by Codex before consuming a model turn.
func strictObject(node any, path string) error {
	obj, ok := node.(map[string]any)
	if !ok {
		return nil
	}
	if props, ok := obj["properties"].(map[string]any); ok {
		if obj["additionalProperties"] != false {
			return fmt.Errorf("invalid schema at %s: additionalProperties must be false", path)
		}
		required, _ := obj["required"].([]any)
		keys := map[string]bool{}
		for _, k := range required {
			if key, ok := k.(string); ok {
				keys[key] = true
			}
		}
		for k, v := range props {
			if !keys[k] {
				return fmt.Errorf("invalid schema at %s: missing required field %.80s", path, k)
			}
			if err := strictObject(v, path+"."+k); err != nil {
				return err
			}
		}
	}
	if item, ok := obj["items"]; ok {
		return strictObject(item, path+"[]")
	}
	return nil
}

// InstanceProblem describes why model output failed validation without revealing its content.
type InstanceProblem struct {
	Reason   string // invalid_json | schema_mismatch
	Location string // JSON Pointer to the failing value, for example /2/quantity ("" for the root)
}

// ValidateInstance checks one JSON document against a schema (any root type, including arrays).
// It returns nil when the document is valid and a problem that names only a location otherwise.
func ValidateInstance(schemaRaw, instance []byte) *InstanceProblem {
	var value any
	dec := json.NewDecoder(bytes.NewReader(instance))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil || dec.More() {
		return &InstanceProblem{Reason: "invalid_json"}
	}
	schema, err := compileSchema(schemaRaw)
	if err != nil {
		return &InstanceProblem{Reason: "schema_mismatch"}
	}
	if err := schema.Validate(value); err != nil {
		var ve *jsonschema.ValidationError
		location := ""
		if errors.As(err, &ve) {
			location = deepestLocation(ve)
		}
		return &InstanceProblem{Reason: "schema_mismatch", Location: location}
	}
	return nil
}

func deepestLocation(ve *jsonschema.ValidationError) string {
	best := ve.InstanceLocation
	for _, c := range ve.Causes {
		if loc := deepestLocationSlice(c); len(loc) > len(best) {
			best = loc
		}
	}
	if len(best) == 0 {
		return ""
	}
	out := ""
	for _, p := range best {
		out += "/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(p)
	}
	return out
}

func deepestLocationSlice(ve *jsonschema.ValidationError) []string {
	best := ve.InstanceLocation
	for _, c := range ve.Causes {
		if loc := deepestLocationSlice(c); len(loc) > len(best) {
			best = loc
		}
	}
	return best
}
