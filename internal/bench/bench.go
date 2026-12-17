// Package bench is a small load generator and report writer for the gateway's public API. It measures
// from the client: queue delay is reported only where the API exposes it, and server resource use is
// not observed (the report says so). Fixtures are deterministic: request bodies are a pure function of
// the workload name and the request index.
package bench

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Sample struct {
	Total      time.Duration
	FirstOut   time.Duration // 0 when not applicable
	QueueDelay time.Duration // 0 when not exposed
	Err        string        // "" on success
	Retries    int
}

type Dist struct {
	P50 float64 `json:"p50_ms"`
	P95 float64 `json:"p95_ms"`
	P99 float64 `json:"p99_ms"`
}

func dist(ds []time.Duration) *Dist {
	if len(ds) == 0 {
		return nil
	}
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	q := func(p float64) float64 {
		i := int(float64(len(s)-1)*p + 0.5)
		return float64(s[i].Microseconds()) / 1000
	}
	return &Dist{q(0.50), q(0.95), q(0.99)}
}

type Result struct {
	Name        string         `json:"name"`
	Status      string         `json:"status"` // ok | skipped
	SkipReason  string         `json:"skip_reason,omitempty"`
	Concurrency int            `json:"concurrency,omitempty"`
	Requests    int            `json:"requests,omitempty"`
	Failures    int            `json:"failures,omitempty"`
	FailureKind map[string]int `json:"failure_kinds,omitempty"`
	Retries     int            `json:"retries,omitempty"`
	Throughput  float64        `json:"throughput_rps,omitempty"`
	Total       *Dist          `json:"total,omitempty"`
	FirstOutput *Dist          `json:"first_output,omitempty"`
	QueueDelay  *Dist          `json:"queue_delay,omitempty"`
	Extra       map[string]any `json:"extra,omitempty"`
}

// Workload runs Requests calls of Fn at the given concurrency. Fn receives the request index.
type Workload struct {
	Name        string
	Concurrency int
	Requests    int
	Fn          func(ctx context.Context, i int) Sample
}

func Run(ctx context.Context, w Workload) Result {
	if w.Concurrency < 1 {
		w.Concurrency = 1
	}
	samples := make([]Sample, w.Requests)
	var next atomic.Int64
	var wg sync.WaitGroup
	start := time.Now()
	for c := 0; c < w.Concurrency; c++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= w.Requests || ctx.Err() != nil {
					return
				}
				samples[i] = w.Fn(ctx, i)
			}
		}()
	}
	wg.Wait()
	return summarize(w, samples, time.Since(start))
}

func summarize(w Workload, samples []Sample, elapsed time.Duration) Result {
	r := Result{Name: w.Name, Status: "ok", Concurrency: w.Concurrency, Requests: len(samples), FailureKind: map[string]int{}}
	var tot, first, queue []time.Duration
	for _, s := range samples {
		r.Retries += s.Retries
		if s.Err != "" {
			r.Failures++
			r.FailureKind[s.Err]++
			continue
		}
		tot = append(tot, s.Total)
		if s.FirstOut > 0 {
			first = append(first, s.FirstOut)
		}
		if s.QueueDelay > 0 {
			queue = append(queue, s.QueueDelay)
		}
	}
	if len(r.FailureKind) == 0 {
		r.FailureKind = nil
	}
	r.Total, r.FirstOutput, r.QueueDelay = dist(tot), dist(first), dist(queue)
	if elapsed > 0 {
		r.Throughput = float64(len(tot)) / elapsed.Seconds()
	}
	return r
}

func Skipped(name, reason string) Result {
	return Result{Name: name, Status: "skipped", SkipReason: reason}
}

// ---- report ----

type Report struct {
	SchemaVersion int            `json:"schema_version"`
	Build         map[string]any `json:"build"`
	Host          map[string]any `json:"host"`
	Config        map[string]any `json:"config"`
	Fixtures      map[string]any `json:"fixtures"`
	Results       []Result       `json:"results"`
	Regressions   []string       `json:"regressions"`
	Notes         []string       `json:"notes"`
}

func NewReport(build map[string]any, config map[string]any) *Report {
	return &Report{SchemaVersion: 1, Build: build, Config: config,
		Host:     map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH, "cpus": runtime.NumCPU(), "go": runtime.Version()},
		Fixtures: map[string]any{},
		Notes: []string{
			"latencies are measured at the client; server resource use is not observed by this tool",
			"queue delay appears only for workloads whose API exposes it (tasks); it is absent, not zero, elsewhere",
			"with provider_mode=synthetic the numbers measure gateway and transport cost, not any real provider",
		}}
}

// FixtureDigest hashes the request bodies a workload would send, so two runs can prove they used the same fixtures.
func FixtureDigest(bodies ...string) string {
	h := sha256.New()
	for _, b := range bodies {
		h.Write([]byte(b))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

type Threshold struct {
	MaxP95Ms       float64 `json:"max_p95_ms,omitempty"`
	MaxErrorRate   float64 `json:"max_error_rate"`
	MaxRatioToBase float64 `json:"max_ratio_to_baseline,omitempty"`
}

// Evaluate checks results against per-workload thresholds and records regressions. Skipped
// workloads are never counted as passing or failing.
func (r *Report) Evaluate(th map[string]Threshold) {
	r.Regressions = []string{}
	for _, res := range r.Results {
		t, ok := th[res.Name]
		if !ok || res.Status != "ok" {
			continue
		}
		if res.Requests > 0 && float64(res.Failures)/float64(res.Requests) > t.MaxErrorRate {
			r.Regressions = append(r.Regressions, fmt.Sprintf("%s: error rate %.3f exceeds %.3f", res.Name, float64(res.Failures)/float64(res.Requests), t.MaxErrorRate))
		}
		if t.MaxP95Ms > 0 && res.Total != nil && res.Total.P95 > t.MaxP95Ms {
			r.Regressions = append(r.Regressions, fmt.Sprintf("%s: p95 %.1fms exceeds %.1fms", res.Name, res.Total.P95, t.MaxP95Ms))
		}
		if t.MaxRatioToBase > 0 && res.Extra != nil {
			if ratio, ok := res.Extra["p95_ratio_to_baseline"].(float64); ok && ratio > t.MaxRatioToBase {
				r.Regressions = append(r.Regressions, fmt.Sprintf("%s: p95 is %.2fx its isolated baseline (limit %.2fx)", res.Name, ratio, t.MaxRatioToBase))
			}
		}
	}
}

func (r *Report) JSON() []byte { b, _ := json.MarshalIndent(r, "", "  "); return append(b, '\n') }

// ---- HTTP helpers ----

type Client struct {
	Base string
	HTTP *http.Client
}

func (c *Client) do2(ctx context.Context, key, method, path string, body io.Reader, ctype string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Base, "/")+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", ctype)
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	return hc.Do(req)
}

func (c *Client) do(ctx context.Context, key, method, path string, body string, h map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Base, "/")+path, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range h {
		req.Header.Set(k, v)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	return hc.Do(req)
}

func errKind(status int, err error) string {
	switch {
	case err != nil:
		return "transport"
	case status == 429:
		return "http_429"
	case status >= 500:
		return "http_5xx"
	case status >= 400:
		return "http_4xx"
	}
	return ""
}

// Chat posts one non-streaming chat completion.
func (c *Client) Chat(ctx context.Context, key, profile string, i int) Sample {
	t0 := time.Now()
	resp, err := c.do(ctx, key, "POST", "/v1/chat/completions", ChatBody(profile, i, false), nil)
	if err != nil {
		return Sample{Err: "transport"}
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return Sample{Total: time.Since(t0), Err: errKind(resp.StatusCode, nil)}
}

func ChatBody(profile string, i int, stream bool) string {
	return fmt.Sprintf(`{"profile":%q,"stream":%t,"messages":[{"role":"user","content":"bench question %d"}]}`, profile, stream, i)
}

// Stream posts a streaming chat request and records time to the first data event. If disconnectAfterFirst is set the client hangs up after it.
func (c *Client) Stream(ctx context.Context, key, profile string, i int, disconnectAfterFirst bool) Sample {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	t0 := time.Now()
	resp, err := c.do(ctx, key, "POST", "/v1/chat/completions", ChatBody(profile, i, true), nil)
	if err != nil {
		return Sample{Err: "transport"}
	}
	defer resp.Body.Close()
	if k := errKind(resp.StatusCode, nil); k != "" {
		return Sample{Err: k}
	}
	var first time.Duration
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	done := false
	for sc.Scan() {
		line := sc.Text()
		if first == 0 && strings.HasPrefix(line, "data:") && !strings.Contains(line, "[DONE]") {
			first = time.Since(t0)
			if disconnectAfterFirst {
				cancel()
				return Sample{Total: time.Since(t0), FirstOut: first}
			}
		}
		if strings.Contains(line, "[DONE]") {
			done = true
		}
	}
	if first == 0 || !done {
		return Sample{Err: "stream_incomplete"}
	}
	return Sample{Total: time.Since(t0), FirstOut: first}
}

func EmbedBody(items int, i int) string {
	var in []string
	for j := 0; j < items; j++ {
		in = append(in, fmt.Sprintf("%q", fmt.Sprintf("bench text %d-%d", i, j)))
	}
	return `{"profile":"%s","input":[` + strings.Join(in, ",") + `]}`
}

func (c *Client) Embed(ctx context.Context, key, profile string, items, i int) Sample {
	t0 := time.Now()
	resp, err := c.do(ctx, key, "POST", "/v1/embeddings", fmt.Sprintf(EmbedBody(items, i), profile), nil)
	if err != nil {
		return Sample{Err: "transport"}
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return Sample{Total: time.Since(t0), Err: errKind(resp.StatusCode, nil)}
}

// Healthy reports whether the gateway answers its readiness probe.
func (c *Client) Healthy(ctx context.Context) bool {
	req, _ := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(c.Base, "/")+"/healthz", bytes.NewReader(nil))
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}
