package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// apiSnapshot is the compatibility-relevant shape of the public API: operations, their required
// parameters and documented success codes, and the required/known properties of component schemas.
type apiSnapshot struct {
	Operations map[string]opShape     `json:"operations"`
	Schemas    map[string]schemaShape `json:"schemas"`
}
type opShape struct {
	RequiredParams []string `json:"required_params"`
	SuccessCodes   []string `json:"success_codes"`
}
type schemaShape struct {
	Required   []string `json:"required"`
	Properties []string `json:"properties"`
}

func snapshotOpenAPI(raw []byte) (apiSnapshot, error) {
	var doc struct {
		Paths      map[string]map[string]yaml.Node `yaml:"paths"`
		Components struct {
			Schemas map[string]struct {
				Required   []string             `yaml:"required"`
				Properties map[string]yaml.Node `yaml:"properties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return apiSnapshot{}, err
	}
	snap := apiSnapshot{Operations: map[string]opShape{}, Schemas: map[string]schemaShape{}}
	for path, methods := range doc.Paths {
		for method, node := range methods {
			switch method {
			case "get", "post", "put", "patch", "delete":
			default:
				continue
			}
			var op struct {
				Parameters []struct {
					Name     string `yaml:"name"`
					In       string `yaml:"in"`
					Required bool   `yaml:"required"`
				} `yaml:"parameters"`
				Responses map[string]yaml.Node `yaml:"responses"`
			}
			if err := node.Decode(&op); err != nil {
				return apiSnapshot{}, fmt.Errorf("%s %s: %w", method, path, err)
			}
			shape := opShape{}
			for _, p := range op.Parameters {
				if p.Required && p.In != "path" {
					shape.RequiredParams = append(shape.RequiredParams, p.In+":"+p.Name)
				}
			}
			for code := range op.Responses {
				if strings.HasPrefix(code, "2") {
					shape.SuccessCodes = append(shape.SuccessCodes, code)
				}
			}
			sort.Strings(shape.RequiredParams)
			sort.Strings(shape.SuccessCodes)
			snap.Operations[strings.ToUpper(method)+" "+path] = shape
		}
	}
	for name, s := range doc.Components.Schemas {
		sh := schemaShape{Required: append([]string{}, s.Required...)}
		for p := range s.Properties {
			sh.Properties = append(sh.Properties, p)
		}
		sort.Strings(sh.Required)
		sort.Strings(sh.Properties)
		snap.Schemas[name] = sh
	}
	return snap, nil
}

func has2(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// breakingChanges lists changes from old to cur that can break an existing client: a removed
// operation, a newly required parameter, a removed success code, a removed schema or property, or a
// property that became required.
func breakingChanges(old, cur apiSnapshot) []string {
	var out []string
	for key, o := range old.Operations {
		c, ok := cur.Operations[key]
		if !ok {
			out = append(out, "removed operation "+key)
			continue
		}
		for _, p := range c.RequiredParams {
			if !has2(o.RequiredParams, p) {
				out = append(out, fmt.Sprintf("%s: parameter %s became required", key, p))
			}
		}
		for _, code := range o.SuccessCodes {
			if !has2(c.SuccessCodes, code) {
				out = append(out, fmt.Sprintf("%s: success response %s removed", key, code))
			}
		}
	}
	for name, o := range old.Schemas {
		c, ok := cur.Schemas[name]
		if !ok {
			out = append(out, "removed schema "+name)
			continue
		}
		for _, p := range o.Properties {
			if !has2(c.Properties, p) {
				out = append(out, fmt.Sprintf("schema %s: property %s removed", name, p))
			}
		}
		for _, p := range c.Required {
			if !has2(o.Required, p) {
				out = append(out, fmt.Sprintf("schema %s: property %s became required", name, p))
			}
		}
	}
	sort.Strings(out)
	return out
}

func TestBreakingChangeDetectorCatchesFixtureChanges(t *testing.T) {
	base := `
paths:
  /v1/things:
    get:
      parameters:
        - {name: limit, in: query, required: false}
      responses:
        '200': {description: ok}
    post:
      responses:
        '201': {description: ok}
components:
  schemas:
    Thing:
      required: [id]
      properties:
        id: {type: string}
        name: {type: string}
`
	broken := `
paths:
  /v1/things:
    get:
      parameters:
        - {name: limit, in: query, required: true}
        - {name: tenant, in: query, required: true}
      responses:
        '204': {description: ok}
components:
  schemas:
    Thing:
      required: [id, name]
      properties:
        id: {type: string}
`
	a, err := snapshotOpenAPI([]byte(base))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := snapshotOpenAPI([]byte(broken))
	got := strings.Join(breakingChanges(a, b), "\n")
	for _, want := range []string{
		"removed operation POST /v1/things",
		"GET /v1/things: parameter query:limit became required",
		"GET /v1/things: parameter query:tenant became required",
		"GET /v1/things: success response 200 removed",
		"schema Thing: property name removed",
		"schema Thing: property name became required",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("not detected: %s\n--- got:\n%s", want, got)
		}
	}
	// Purely additive changes are not breaking.
	if extra := breakingChanges(a, a); len(extra) != 0 {
		t.Fatal(extra)
	}
	add := strings.Replace(base, "responses:\n        '201'", "x-note: 1\n      responses:\n        '201'", 1) + "\n  /v1/new:\n    get:\n      responses:\n        '200': {description: ok}\n"
	c, _ := snapshotOpenAPI([]byte(add))
	if extra := breakingChanges(a, c); len(extra) != 0 {
		t.Fatalf("an added endpoint is not breaking: %v", extra)
	}
}

// TestOpenAPICompatibility compares the live spec with the committed baseline. Intentional breaking
// changes must be listed in api/breaking-exceptions.txt (see docs/COMPATIBILITY.md). Regenerate the
// baseline after a release with UPDATE_OPENAPI_BASELINE=1.
func TestOpenAPICompatibility(t *testing.T) {
	dir := filepath.Join("..", "..", "api")
	raw, err := os.ReadFile(filepath.Join(dir, "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cur, err := snapshotOpenAPI(raw)
	if err != nil {
		t.Fatal(err)
	}
	baselinePath := filepath.Join(dir, "openapi.baseline.json")
	if os.Getenv("UPDATE_OPENAPI_BASELINE") == "1" {
		out, _ := json.MarshalIndent(cur, "", " ")
		if err := os.WriteFile(baselinePath, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatalf("baseline missing: run UPDATE_OPENAPI_BASELINE=1 go test -run TestOpenAPICompatibility ./internal/api: %v", err)
	}
	var old apiSnapshot
	if err := json.Unmarshal(data, &old); err != nil {
		t.Fatal(err)
	}
	exceptions := map[string]bool{}
	if ex, err := os.ReadFile(filepath.Join(dir, "breaking-exceptions.txt")); err == nil {
		for _, line := range strings.Split(string(ex), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			exceptions[strings.TrimSpace(strings.SplitN(line, "|", 2)[0])] = true
		}
	}
	var unexcused []string
	for _, c := range breakingChanges(old, cur) {
		if !exceptions[c] {
			unexcused = append(unexcused, c)
		}
	}
	if len(unexcused) > 0 {
		t.Fatalf("breaking API changes without an exception in api/breaking-exceptions.txt:\n  %s", strings.Join(unexcused, "\n  "))
	}
}
