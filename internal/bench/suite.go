package bench

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/textproto"
	"sync"
	"time"
)

// Config selects what the suite runs. An empty profile skips the workloads that need it, and the report says so.
type Config struct {
	Base, KeyA, KeyB                   string
	ChatProfile, EmbedProfile          string
	Rate429Profile                     string // a profile whose provider answers 429 (e.g. the mock provider's mock-429)
	AgentProfile                       string
	TranscribeProfile                  string
	Requests, Concurrency, NoisyHammer int
	ProviderMode                       string // synthetic | live
	Build                              map[string]any
	Thresholds                         map[string]Threshold
	WarmTasks                          int
}

func DefaultConfig() Config {
	return Config{Requests: 100, Concurrency: 8, NoisyHammer: 32, ProviderMode: "synthetic", WarmTasks: 5}
}

func tinyWAV() []byte {
	// 100 ms of silence, 8 kHz mono 16-bit: a deterministic transcription fixture.
	data := make([]byte, 1600)
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, []any{uint32(16), uint16(1), uint16(1), uint32(8000), uint32(16000), uint16(2), uint16(16)})
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

func (c *Client) Transcribe(ctx context.Context, key, profile string) Sample {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("profile", profile)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="file"; filename="silence.wav"`)
	h.Set("Content-Type", "audio/wav")
	p, _ := mw.CreatePart(h)
	_, _ = p.Write(tinyWAV())
	_ = mw.Close()
	t0 := time.Now()
	resp, err := c.do2(ctx, key, "POST", "/v1/audio/transcriptions", &body, mw.FormDataContentType())
	if err != nil {
		return Sample{Err: "transport"}
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return Sample{Total: time.Since(t0), Err: errKind(resp.StatusCode, nil)}
}

// Task submits an agent task and polls until it is terminal. Queue delay is started_at - created_at.
func (c *Client) Task(ctx context.Context, key, profile string, i int) Sample {
	t0 := time.Now()
	resp, err := c.do(ctx, key, "POST", "/v1/tasks", fmt.Sprintf(`{"profile":%q,"input":{"instructions":"bench task %d"}}`, profile, i), nil)
	if err != nil {
		return Sample{Err: "transport"}
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if k := errKind(resp.StatusCode, nil); k != "" {
		return Sample{Err: k}
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(b, &created)
	if created.ID == "" {
		var wrap struct {
			Task struct {
				ID string `json:"id"`
			} `json:"task"`
		}
		_ = json.Unmarshal(b, &wrap)
		created.ID = wrap.Task.ID
	}
	if created.ID == "" {
		return Sample{Err: "no_task_id"}
	}
	for {
		select {
		case <-ctx.Done():
			return Sample{Err: "timeout"}
		case <-time.After(100 * time.Millisecond):
		}
		r, err := c.do(ctx, key, "GET", "/v1/tasks/"+created.ID, "", nil)
		if err != nil {
			return Sample{Err: "transport"}
		}
		tb, _ := io.ReadAll(r.Body)
		r.Body.Close()
		var t struct {
			Status    string     `json:"status"`
			CreatedAt time.Time  `json:"created_at"`
			StartedAt *time.Time `json:"started_at"`
			Attempt   int        `json:"attempt"`
		}
		_ = json.Unmarshal(tb, &t)
		switch t.Status {
		case "succeeded", "completed":
			s := Sample{Total: time.Since(t0)}
			if t.StartedAt != nil {
				s.QueueDelay = t.StartedAt.Sub(t.CreatedAt)
			}
			if t.Attempt > 1 {
				s.Retries = t.Attempt - 1
			}
			return s
		case "failed", "cancelled":
			return Sample{Err: "task_" + t.Status}
		}
	}
}

func p95(r Result) float64 {
	if r.Total == nil {
		return 0
	}
	return r.Total.P95
}

// RunSuite executes every scenario and returns the report. Scenarios that cannot run are reported as skipped with a reason.
func RunSuite(ctx context.Context, cfg Config) *Report {
	cl := &Client{Base: cfg.Base}
	rep := NewReport(cfg.Build, map[string]any{
		"requests": cfg.Requests, "concurrency": cfg.Concurrency, "noisy_neighbor_hammer_concurrency": cfg.NoisyHammer,
		"provider_mode": cfg.ProviderMode, "warmup": "one discarded request per workload", "profiles": map[string]string{"chat": cfg.ChatProfile, "embedding": cfg.EmbedProfile, "agent": cfg.AgentProfile},
	})
	chatFix, embFix := []string{}, []string{}
	for i := 0; i < cfg.Requests; i++ {
		chatFix = append(chatFix, ChatBody(cfg.ChatProfile, i, false))
		embFix = append(embFix, fmt.Sprintf(EmbedBody(16, i), cfg.EmbedProfile))
	}
	rep.Fixtures["chat_requests_sha256"] = FixtureDigest(chatFix...)
	rep.Fixtures["embedding_requests_sha256"] = FixtureDigest(embFix...)
	rep.Fixtures["transcription_fixture_sha256"] = FixtureDigest(string(tinyWAV()))
	add := func(r Result) { rep.Results = append(rep.Results, r) }
	warm := func(f func()) { f() } // one discarded request so connection setup and caches are not measured
	need := func(name, what string, ok bool) bool {
		if !ok {
			add(Skipped(name, "needs "+what))
		}
		return ok
	}

	if need("direct_inference", "--chat-profile", cfg.ChatProfile != "") {
		warm(func() { cl.Chat(ctx, cfg.KeyA, cfg.ChatProfile, -1) })
		add(Run(ctx, Workload{"direct_inference", cfg.Concurrency, cfg.Requests, func(c context.Context, i int) Sample { return cl.Chat(c, cfg.KeyA, cfg.ChatProfile, i) }}))
	}
	if need("streamed_output", "--chat-profile", cfg.ChatProfile != "") {
		warm(func() { cl.Stream(ctx, cfg.KeyA, cfg.ChatProfile, -1, false) })
		add(Run(ctx, Workload{"streamed_output", cfg.Concurrency, cfg.Requests, func(c context.Context, i int) Sample { return cl.Stream(c, cfg.KeyA, cfg.ChatProfile, i, false) }}))
	}
	if need("embedding_batch", "--embed-profile", cfg.EmbedProfile != "") {
		add(Run(ctx, Workload{"embedding_batch", cfg.Concurrency, cfg.Requests, func(c context.Context, i int) Sample { return cl.Embed(c, cfg.KeyA, cfg.EmbedProfile, 16, i) }}))
	}
	if need("file_transcription", "--transcribe-profile", cfg.TranscribeProfile != "") {
		add(Run(ctx, Workload{"file_transcription", cfg.Concurrency, cfg.Requests, func(c context.Context, i int) Sample { return cl.Transcribe(c, cfg.KeyA, cfg.TranscribeProfile) }}))
	}
	if cfg.ChatProfile != "" && cfg.KeyB != "" {
		var wg sync.WaitGroup
		var ra, rb Result
		wg.Add(2)
		go func() {
			defer wg.Done()
			ra = Run(ctx, Workload{"mixed_tenant_a", cfg.Concurrency, cfg.Requests, func(c context.Context, i int) Sample { return cl.Chat(c, cfg.KeyA, cfg.ChatProfile, i) }})
		}()
		go func() {
			defer wg.Done()
			rb = Run(ctx, Workload{"mixed_tenant_b", cfg.Concurrency, cfg.Requests, func(c context.Context, i int) Sample { return cl.Chat(c, cfg.KeyB, cfg.ChatProfile, i) }})
		}()
		wg.Wait()
		add(ra)
		add(rb)
		// noisy neighbor: tenant B's latency alone vs while tenant A hammers
		base := Run(ctx, Workload{"noisy_neighbor_baseline", 2, cfg.Requests / 2, func(c context.Context, i int) Sample { return cl.Chat(c, cfg.KeyB, cfg.ChatProfile, i) }})
		nctx, stop := context.WithCancel(ctx)
		var hw sync.WaitGroup
		hw.Add(1)
		go func() {
			defer hw.Done()
			Run(nctx, Workload{"hammer", cfg.NoisyHammer, 100000, func(c context.Context, i int) Sample { return cl.Chat(c, cfg.KeyA, cfg.ChatProfile, i) }})
		}()
		time.Sleep(200 * time.Millisecond)
		loaded := Run(ctx, Workload{"noisy_neighbor", 2, cfg.Requests / 2, func(c context.Context, i int) Sample { return cl.Chat(c, cfg.KeyB, cfg.ChatProfile, i) }})
		stop()
		hw.Wait()
		loaded.Extra = map[string]any{"baseline_p95_ms": p95(base), "loaded_p95_ms": p95(loaded)}
		if p95(base) > 0 {
			loaded.Extra["p95_ratio_to_baseline"] = p95(loaded) / p95(base)
		}
		add(base)
		add(loaded)
	} else {
		add(Skipped("mixed_tenant", "needs --chat-profile and --key-b (a second application's key)"))
		add(Skipped("noisy_neighbor", "needs --chat-profile and --key-b (a second application's key)"))
	}
	if need("provider_429", "--rate429-profile (a profile whose provider returns 429)", cfg.Rate429Profile != "") {
		r := Run(ctx, Workload{"provider_429", cfg.Concurrency, cfg.Requests / 4, func(c context.Context, i int) Sample { return cl.Chat(c, cfg.KeyA, cfg.Rate429Profile, i) }})
		r.Extra = map[string]any{"note": "failures of kind http_429 are the expected outcome here; the gateway must answer promptly rather than hang", "http_429": r.FailureKind["http_429"]}
		add(r)
	}
	if need("mid_stream_disconnect", "--chat-profile", cfg.ChatProfile != "") {
		r := Run(ctx, Workload{"mid_stream_disconnect", cfg.Concurrency, cfg.Requests / 4, func(c context.Context, i int) Sample { return cl.Stream(c, cfg.KeyA, cfg.ChatProfile, i, true) }})
		follow := cl.Chat(ctx, cfg.KeyA, cfg.ChatProfile, 0)
		r.Extra = map[string]any{"gateway_healthy_after": cl.Healthy(ctx), "follow_up_request_ok": follow.Err == ""}
		add(r)
	}
	if need("cli_cold_and_warm", "--agent-profile", cfg.AgentProfile != "") {
		tctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		cold := Run(tctx, Workload{"cli_first_task", 1, 1, func(c context.Context, i int) Sample { return cl.Task(c, cfg.KeyA, cfg.AgentProfile, i) }})
		warmR := Run(tctx, Workload{"cli_subsequent_tasks", 1, cfg.WarmTasks, func(c context.Context, i int) Sample { return cl.Task(c, cfg.KeyA, cfg.AgentProfile, i+1) }})
		cancel()
		cold.Extra = map[string]any{"note": "first task after the harness started; includes any image pull or cache miss on the worker"}
		add(cold)
		add(warmR)
	}
	add(Skipped("webhook_backlog", "needs control of the deployment's webhook receiver; covered by TestLoadWebhookStorm (scripts/load.sh)"))
	add(Skipped("worker_restart", "needs control of the worker process; covered by TestChaosWorkerLeaderAndGatewayRestart and GW_LOAD_COMPOSE=1 scripts/load.sh"))
	rep.Evaluate(cfg.Thresholds)
	return rep
}
