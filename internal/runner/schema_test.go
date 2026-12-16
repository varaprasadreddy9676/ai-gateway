package runner

import (
	"strings"
	"testing"
)


func TestValidateInstanceReportsLocationWithoutContent(t *testing.T) {
	schema := []byte(`{"type":"array","items":{"type":"object","required":["name","quantity"],"properties":{"name":{"type":"string"},"quantity":{"type":"integer"}},"additionalProperties":false}}`)
	cases := []struct {
		name, doc, reason, loc string
	}{
		{"valid empty root array", `[]`, "", ""},
		{"valid populated with unicode", `[{"name":"café ☕","quantity":2}]`, "", ""},
		{"third item has a string quantity", `[{"name":"a","quantity":1},{"name":"b","quantity":2},{"name":"SECRET-VALUE","quantity":"3"}]`, "schema_mismatch", "/2/quantity"},
		{"missing field", `[{"name":"a"}]`, "schema_mismatch", "/0"},
		{"not json", `{"name":`, "invalid_json", ""},
		{"trailing data", `[] []`, "invalid_json", ""},
		{"object where array promised", `{"name":"a"}`, "schema_mismatch", ""},
		{"string is not coerced to number", `[{"name":"a","quantity":"1"}]`, "schema_mismatch", "/0/quantity"},
	}
	for _, c := range cases {
		got := ValidateInstance(schema, []byte(c.doc))
		switch {
		case c.reason == "" && got != nil:
			t.Errorf("%s: unexpected failure %+v", c.name, got)
		case c.reason != "" && (got == nil || got.Reason != c.reason || got.Location != c.loc):
			t.Errorf("%s: got %+v want %s %q", c.name, got, c.reason, c.loc)
		}
		if got != nil && strings.Contains(got.Reason+got.Location, "SECRET") {
			t.Errorf("%s: problem leaks content", c.name)
		}
	}
}
