package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

const invoiceSchema = `{"type":"object","required":["currency","total_minor"],"properties":{"currency":{"type":"string"},"total_minor":{"type":"integer"}},"additionalProperties":false}`
const itemsSchema = `{"type":"array","items":{"type":"object","required":["name","quantity"],"properties":{"name":{"type":"string"},"quantity":{"type":"integer"}},"additionalProperties":false}}`

func strictFormat(schema string, strict bool) string {
	s := "false"
	if strict {
		s = "true"
	}
	return `"response_format":{"type":"json_schema","json_schema":{"name":"out","strict":` + s + `,"schema":` + schema + `}}`
}

func TestStrictStructuredOutputIsValidated(t *testing.T) {
	cases := []struct {
		name       string
		content    string
		finish     string
		format     string
		wantStatus int
		wantType   string
		wantLoc    string
	}{
		{"valid object", `{"currency":"EUR","total_minor":1999}`, "stop", strictFormat(invoiceSchema, true), 200, "", ""},
		{"missing currency never succeeds", `{"total_minor":1999}`, "stop", strictFormat(invoiceSchema, true), 502, "invalid_model_output", ""},
		{"string total is not coerced", `{"currency":"EUR","total_minor":"1999"}`, "stop", strictFormat(invoiceSchema, true), 502, "invalid_model_output", "/total_minor"},
		{"malformed JSON", `{"currency":`, "stop", strictFormat(invoiceSchema, true), 502, "invalid_model_output", ""},
		{"truncated is distinct", `{"currency":"EU`, "length", strictFormat(invoiceSchema, true), 502, "output_truncated", ""},
		{"refusal is distinct", ``, "content_filter", strictFormat(invoiceSchema, true), 422, "model_refusal", ""},
		{"empty root array", `[]`, "stop", strictFormat(itemsSchema, true), 200, "", ""},
		{"unicode array", `[{"name":"café ☕","quantity":2}]`, "stop", strictFormat(itemsSchema, true), 200, "", ""},
		{"third item invalid reports location only", `[{"name":"a","quantity":1},{"name":"b","quantity":2},{"name":"TOP-SECRET","quantity":"3"}]`, "stop", strictFormat(itemsSchema, true), 502, "invalid_model_output", "/2/quantity"},
		{"non strict schema is not promised", `{"unexpected":true}`, "stop", strictFormat(invoiceSchema, false), 200, "", ""},
		{"json_object must be an object", `[1,2]`, "stop", `"response_format":{"type":"json_object"}`, 502, "invalid_model_output", ""},
		{"json_object valid", `{"a":1}`, "stop", `"response_format":{"type":"json_object"}`, 200, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			backend := &fakeModelBackend{chat: modelgw.Completion{ID: "c1", Content: c.content, FinishReason: c.finish}}
			f := newMediaFixtureBackend(t, backend)
			status, body := modelPost(t, f.ts, f.key, "/v1/chat/completions", `{"model":"`+f.profile+`","messages":[{"role":"user","content":"go"}],`+c.format+`}`)
			if status != c.wantStatus {
				t.Fatalf("status=%d want %d body=%s", status, c.wantStatus, body)
			}
			if c.wantType != "" && !strings.Contains(body, c.wantType) {
				t.Fatalf("want error type %s: %s", c.wantType, body)
			}
			if c.wantLoc != "" && !strings.Contains(body, c.wantLoc) {
				t.Fatalf("want location %s: %s", c.wantLoc, body)
			}
			if c.wantStatus != 200 && (strings.Contains(body, "TOP-SECRET") || strings.Contains(body, "EUR")) {
				t.Fatalf("an error must not echo model output: %s", body)
			}
			if c.wantStatus != http.StatusOK && strings.Contains(body, `"choices"`) {
				t.Fatalf("invalid output arrived as a completion: %s", body)
			}
		})
	}
}

func TestStrictStreamFailsAtCompletion(t *testing.T) {
	backend := &fakeModelBackend{}
	backend.stream = func(emit func(modelgw.StreamDelta) error) (modelgw.Completion, bool, error) {
		_ = emit(modelgw.StreamDelta{Content: `{"currency":"EUR"`})
		_ = emit(modelgw.StreamDelta{Content: `}`})
		return modelgw.Completion{ID: "s1", Content: `{"currency":"EUR"}`, FinishReason: "stop"}, true, nil
	}
	f := newMediaFixtureBackend(t, backend)
	status, body := modelPost(t, f.ts, f.key, "/v1/chat/completions", `{"model":"`+f.profile+`","stream":true,"messages":[{"role":"user","content":"go"}],`+strictFormat(invoiceSchema, true)+`}`)
	if status != 200 {
		t.Fatalf("a stream starts with 200: %d %s", status, body)
	}
	if !strings.Contains(body, "invalid_model_output") || strings.Contains(body, "[DONE]") {
		t.Fatalf("the stream must end with a validation error, not a clean [DONE]: %s", body)
	}
}
