package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

// pinnedPythonSDK is the OpenAI Python SDK version the compatibility test runs against. Bump it
// deliberately: a newer SDK may send fields the adapter rejects.
const pinnedPythonSDK = "openai==1.109.1"

// TestOpenAIPythonSDKResponses runs the real SDK in a container against the in-process server. It
// needs Docker and network access for pip, so it only runs with GW_SDK_TESTS=1 (CI sets it).
func TestOpenAIPythonSDKResponses(t *testing.T) {
	if os.Getenv("GW_SDK_TESTS") != "1" {
		t.Skip("set GW_SDK_TESTS=1 to run SDK compatibility tests")
	}
	backend := &fakeModelBackend{chat: modelgw.Completion{ID: "c1", Content: "Hello world", FinishReason: "stop",
		Usage: modelgw.Usage{InputTokens: in64(1000), OutputTokens: in64(200), CachedReadTokens: in64(400)}}}
	backend.stream = func(emit func(modelgw.StreamDelta) error) (modelgw.Completion, bool, error) {
		_ = emit(modelgw.StreamDelta{Content: "Hello "})
		_ = emit(modelgw.StreamDelta{Content: "world"})
		return modelgw.Completion{ID: "s1", Content: "Hello world", FinishReason: "stop", Usage: modelgw.Usage{InputTokens: in64(3), OutputTokens: in64(2)}}, true, nil
	}
	f := newMediaFixtureBackend(t, backend)
	script := `
import json, sys
from openai import OpenAI
c = OpenAI(base_url=sys.argv[1] + "/v1", api_key=sys.argv[2])
r = c.responses.create(model=sys.argv[3], instructions="Be brief", input=[{"role":"user","content":[{"type":"input_text","text":"a"},{"type":"input_text","text":"b"}]}])
out = {"text": r.output_text, "model": r.model, "status": r.status, "in": r.usage.input_tokens, "out": r.usage.output_tokens, "total": r.usage.total_tokens, "cached": r.usage.input_tokens_details.cached_tokens}
text = ""
done = False
with c.responses.stream(model=sys.argv[3], input="hi") as s:
    for e in s:
        if e.type == "response.output_text.delta": text += e.delta
        if e.type == "response.completed": done = True
out["stream_text"], out["stream_completed"] = text, done
try:
    c.responses.create(model=sys.argv[3], input="x", previous_response_id="resp_1")
except Exception as e:
    out["rejected"] = type(e).__name__ + ":" + str(getattr(e, "body", ""))
print(json.dumps(out))
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "t.py"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("docker", "run", "--rm", "--network", "host", "-v", dir+":/s:ro", "python:3.12-slim", "sh", "-c",
		"pip install -q --disable-pip-version-check "+pinnedPythonSDK+" >/dev/null 2>&1 && python /s/t.py "+f.ts.URL+" "+f.key+" "+f.profile)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("SDK run failed: %v\n%s", err, out)
	}
	got := string(out)
	for _, want := range []string{`"text": "Hello world"`, `"status": "completed"`, `"in": 1000`, `"out": 200`, `"total": 1200`, `"cached": 400`, `"stream_text": "Hello world"`, `"stream_completed": true`, "unsupported_parameter"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in SDK output:\n%s", want, got)
		}
	}
}
