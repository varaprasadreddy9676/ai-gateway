package runner

import (
	"encoding/json"
	"errors"
	"fmt"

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
