package api

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/bench"
	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

// The benchmark suite runs end to end against a real in-process gateway with a synthetic provider.
func TestBenchmarkSuiteSmoke(t *testing.T) {
	backend := &fakeModelBackend{}
	backend.chatFn = func([]modelgw.Message) (modelgw.Completion, error) {
		return modelgw.Completion{Content: "ok", FinishReason: "stop", Usage: modelgw.Usage{InputTokens: in64(5), OutputTokens: in64(2)}}, nil
	}
	f := newMediaFixtureBackend(t, backend)
	other, otherKey := "bench-b-"+randomID(), "gwk_"+strings.Repeat("9", 32)
	_, _ = apiTestStore.DB.Exec(context.Background(), `INSERT INTO applications(id,name) VALUES($1,$1)`, other)
	insertKey(t, other, otherKey)
	sumA := sha256.Sum256([]byte(f.key))
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO application_accounts(application_id,account_id) SELECT $1, account_id FROM application_accounts WHERE application_id=(SELECT application_id FROM app_keys WHERE key_hash=$2)`, other, sumA[:]); err != nil {
		t.Fatal(err)
	}
	cfg := bench.DefaultConfig()
	cfg.Base, cfg.KeyA, cfg.KeyB, cfg.ChatProfile = f.ts.URL, f.key, otherKey, f.profile
	cfg.Requests, cfg.Concurrency, cfg.NoisyHammer = 12, 4, 4
	cfg.Build = map[string]any{"commit": "test"}
	cfg.Thresholds = map[string]bench.Threshold{"direct_inference": {MaxErrorRate: 0, MaxP95Ms: 0.001}}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	rep := bench.RunSuite(ctx, cfg)
	byName := map[string]bench.Result{}
	for _, r := range rep.Results {
		byName[r.Name] = r
	}
	for _, name := range []string{"direct_inference", "streamed_output", "mixed_tenant_a", "mixed_tenant_b", "noisy_neighbor_baseline", "noisy_neighbor", "mid_stream_disconnect"} {
		r, ok := byName[name]
		if !ok || r.Status != "ok" {
			t.Fatalf("%s: %+v", name, r)
		}
		if r.Failures != 0 {
			t.Errorf("%s had failures: %v", name, r.FailureKind)
		}
	}
	if byName["streamed_output"].FirstOutput == nil || byName["direct_inference"].Total == nil || byName["direct_inference"].Throughput <= 0 {
		t.Errorf("missing distributions: %+v", byName["streamed_output"])
	}
	if byName["noisy_neighbor"].Extra["p95_ratio_to_baseline"] == nil {
		t.Errorf("no noisy-neighbor ratio: %+v", byName["noisy_neighbor"].Extra)
	}
	if ex := byName["mid_stream_disconnect"].Extra; ex["gateway_healthy_after"] != true || ex["follow_up_request_ok"] != true {
		t.Errorf("disconnect: %+v", ex)
	}
	for _, name := range []string{"embedding_batch", "file_transcription", "provider_429", "cli_cold_and_warm", "webhook_backlog", "worker_restart"} {
		if r := byName[name]; r.Status != "skipped" || r.SkipReason == "" {
			t.Errorf("%s should be reported skipped with a reason: %+v", name, r)
		}
	}
	if len(rep.Regressions) != 1 || !strings.Contains(rep.Regressions[0], "direct_inference") {
		t.Errorf("regressions: %v", rep.Regressions)
	}
	rep2 := bench.RunSuite(ctx, func() bench.Config { c := cfg; c.Thresholds = nil; return c }())
	if rep.Fixtures["chat_requests_sha256"] != rep2.Fixtures["chat_requests_sha256"] || rep.Fixtures["transcription_fixture_sha256"] == "" {
		t.Error("fixtures are not deterministic")
	}
	if string(rep.JSON()) == "" || rep.SchemaVersion != 1 || rep.Build["commit"] != "test" {
		t.Error("report incomplete")
	}
}
