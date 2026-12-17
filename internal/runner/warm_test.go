package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	containertypes "github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"

	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
	"github.com/varaprasadreddy9676/ai-gateway/internal/perf"
)

// These tests run the deterministic fake CLI in real containers; no provider credentials are involved.

type warmFixture struct {
	t      *testing.T
	r      *Runner
	events map[string]*int64
	mu     sync.Mutex
}

func newWarmFixture(t *testing.T, size string) *warmFixture {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	c, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := c.Ping(ctx); err != nil {
		t.Skip("docker unavailable")
	}
	if out, err := exec.Command("docker", "build", "-q", "-t", "gw-fakecli:test", "../../test/fakecli").CombinedOutput(); err != nil {
		t.Skip("fake CLI image build failed: " + string(out))
	}
	t.Setenv("GW_WARM_POOL_SIZE", size)
	t.Setenv("GW_WARM_POOL_MAX", "8")
	f := &warmFixture{t: t, events: map[string]*int64{}}
	f.r = &Runner{Docker: c, Image: "gw-fakecli:test", Instance: "warm-test-" + randomSuffix()}
	perf.WarmEventObserver = func(e string) {
		f.mu.Lock()
		p, ok := f.events[e]
		if !ok {
			p = new(int64)
			f.events[e] = p
		}
		f.mu.Unlock()
		atomic.AddInt64(p, 1)
	}
	t.Cleanup(func() {
		f.r.CloseWarm()
		perf.WarmEventObserver = nil
		perf.WarmIdleObserver = nil
		f.removeAllWarm()
	})
	return f
}

func randomSuffix() string { return strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "") }

func (f *warmFixture) count(e string) int64 {
	f.mu.Lock()
	p := f.events[e]
	f.mu.Unlock()
	if p == nil {
		return 0
	}
	return atomic.LoadInt64(p)
}

func (f *warmFixture) warmContainers() []string {
	list, err := f.r.Docker.ContainerList(context.Background(), containertypes.ListOptions{All: true, Filters: filters.NewArgs(filters.Arg("label", "gw.warm=1"), filters.Arg("label", "gw.instance="+f.r.Instance))})
	if err != nil {
		f.t.Fatal(err)
	}
	var ids []string
	for _, c := range list {
		ids = append(ids, c.ID)
	}
	return ids
}

func (f *warmFixture) removeAllWarm() {
	for _, id := range f.warmContainers() {
		_ = f.r.Docker.ContainerRemove(context.Background(), id, containertypes.RemoveOptions{Force: true})
	}
}

// waitIdle blocks until the pool holds n idle slots.
func (f *warmFixture) waitIdle(n int) {
	f.t.Helper()
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		p := f.r.warm()
		p.mu.Lock()
		have := p.totalLocked()
		p.mu.Unlock()
		if have == n {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	f.t.Fatalf("pool never reached %d idle slots", n)
}

type runOut struct {
	text   string
	warm   bool
	reason string
}

func (f *warmFixture) run(ctx context.Context, prompt string, mutate func(*Request)) (runOut, error) {
	req := Request{TaskID: "t-" + randomSuffix(), Attempt: 1, Engine: "codex", Model: "fake", Instructions: prompt, StateVolume: "gw-warm-test-vol", Timeout: 60 * time.Second}
	if mutate != nil {
		mutate(&req)
	}
	var out runOut
	res, err := f.r.Run(ctx, req, func(e engines.Event) {
		if d, ok := e.Data.(map[string]any); ok && e.Type == "runner_started" {
			out.warm, _ = d["warm_capacity"].(bool)
			out.reason, _ = d["cold_reason"].(string)
		}
	})
	out.text = res.Text
	return out, err
}

func TestWarmSlotsServeOneTaskAndCarryNothingForward(t *testing.T) {
	f := newWarmFixture(t, "1")
	ctx := context.Background()
	// the first task has nothing warm to use and says why
	first, err := f.run(ctx, "hello", nil)
	if err != nil || first.warm || first.reason != "warm_miss" {
		t.Fatalf("first: %+v err=%v", first, err)
	}
	f.waitIdle(1)
	idle := f.warmContainers()
	if len(idle) != 1 {
		t.Fatalf("expected one idle container, got %d", len(idle))
	}
	// an idle container holds no task environment and no credential
	info, err := f.r.Docker.ContainerInspect(ctx, idle[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range info.Config.Env {
		if strings.Contains(e, "OPENAI") || strings.Contains(e, "ANTHROPIC") || strings.Contains(e, "sk-secret") {
			t.Fatalf("idle container holds credential-like env: %s", e)
		}
	}
	if !info.HostConfig.ReadonlyRootfs || len(info.HostConfig.CapDrop) == 0 || info.Config.User != "1000:1000" {
		t.Fatalf("warm container is not hardened like a cold one: %+v", info.HostConfig)
	}
	// second task: uses the warm container, leaves markers in /tmp and /out and sees an API key
	second, err := f.run(ctx, "MARKER_PROBE", func(r *Request) { r.APIKey, r.APIKeyEnv = "sk-secret", "OPENAI_API_KEY" })
	if err != nil || !second.warm {
		t.Fatalf("second should be warm: %+v err=%v", second, err)
	}
	if !strings.Contains(second.text, "MARKER_BEFORE=tmp:0,out:0,workspace:0,env:0,key:sk-secret") {
		t.Fatalf("second saw: %s", second.text)
	}
	f.waitIdle(1)
	// the container that served task two is gone; the replacement is a different one
	now := f.warmContainers()
	if len(now) != 1 || now[0] == idle[0] {
		t.Fatalf("the used container must be destroyed and replaced: before=%v after=%v", idle, now)
	}
	// third task: markers and the key from task two are absent
	third, err := f.run(ctx, "MARKER_PROBE", nil)
	if err != nil || !third.warm {
		t.Fatalf("third should be warm: %+v err=%v", third, err)
	}
	if !strings.Contains(third.text, "MARKER_BEFORE=tmp:0,out:0,workspace:0,env:0,key:none") {
		t.Fatalf("state leaked into the next task: %s", third.text)
	}
	if f.count("hit") != 2 {
		t.Fatalf("hits=%d", f.count("hit"))
	}
}

func TestWarmDisabledTakesTheOrdinaryColdPath(t *testing.T) {
	f := newWarmFixture(t, "2")
	t.Setenv("GW_WARM_OPTIMIZATIONS", "off")
	f.r = &Runner{Docker: f.r.Docker, Image: "gw-fakecli:test", Instance: f.r.Instance}
	for i := 0; i < 2; i++ {
		out, err := f.run(context.Background(), "hello", nil)
		if err != nil || out.warm || out.reason != "" {
			t.Fatalf("disabled mode run %d: %+v err=%v", i, out, err)
		}
	}
	if f.r.warm() != nil || len(f.warmContainers()) != 0 || f.count("miss") != 0 {
		t.Fatal("disabled mode created warm capacity or counted misses")
	}
}

func TestWarmIneligibleTasksStayCold(t *testing.T) {
	f := newWarmFixture(t, "1")
	if _, err := f.run(context.Background(), "hello", nil); err != nil {
		t.Fatal(err)
	}
	f.waitIdle(1)
	// an interactive or mounted task is not eligible and must not consume the slot
	if warmEligible(Request{Mounts: []Mount{{Alias: "a", Source: "/x"}}}) || warmEligible(Request{Interactive: true}) || warmEligible(Request{WorkspaceMode: IsolatedRead}) || warmEligible(Request{Workspace: "/w"}) {
		t.Fatal("ineligible request accepted")
	}
	if !warmEligible(Request{}) {
		t.Fatal("plain request should be eligible")
	}
}

func TestWarmDifferentAccountVolumeNeverSharesASlot(t *testing.T) {
	f := newWarmFixture(t, "1")
	if _, err := f.run(context.Background(), "hello", nil); err != nil {
		t.Fatal(err)
	}
	f.waitIdle(1)
	other, err := f.run(context.Background(), "hello", func(r *Request) { r.StateVolume = "gw-warm-test-vol-other" })
	if err != nil || other.warm || other.reason != "warm_miss" {
		t.Fatalf("another account's task used a slot built for a different volume: %+v err=%v", other, err)
	}
}

func TestWarmExpiredAndUnhealthySlotsFallBackToCold(t *testing.T) {
	t.Setenv("GW_WARM_IDLE_SECONDS", "2")
	f := newWarmFixture(t, "1")
	ctx := context.Background()
	if _, err := f.run(ctx, "hello", nil); err != nil {
		t.Fatal(err)
	}
	f.waitIdle(1)
	// a slot that died is discarded and the task still runs, cold
	for _, id := range f.warmContainers() {
		_ = f.r.Docker.ContainerKill(ctx, id, "KILL")
	}
	out, err := f.run(ctx, "hello", nil)
	if err != nil || out.warm || f.count("discarded_unhealthy") != 1 {
		t.Fatalf("unhealthy slot: %+v err=%v discarded=%d", out, err, f.count("discarded_unhealthy"))
	}
	f.waitIdle(1)
	// an idle slot past its TTL is destroyed by the reaper, with its container
	deadline := time.Now().Add(20 * time.Second)
	for f.count("discarded_expired") == 0 && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
	}
	if f.count("discarded_expired") == 0 {
		t.Fatal("idle slot never expired")
	}
}

func TestWarmMixedConcurrentTrafficCancellationAndLoss(t *testing.T) {
	f := newWarmFixture(t, "2")
	ctx := context.Background()
	if _, err := f.run(ctx, "hello", nil); err != nil {
		t.Fatal(err)
	}
	f.waitIdle(2)
	var wg sync.WaitGroup
	var failures, warmed int64
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := f.run(ctx, "MARKER_PROBE", nil)
			if err != nil || !strings.Contains(out.text, "tmp:0,out:0") {
				atomic.AddInt64(&failures, 1)
			}
			if out.warm {
				atomic.AddInt64(&warmed, 1)
			}
		}()
	}
	wg.Wait()
	if failures != 0 {
		t.Fatalf("%d concurrent tasks failed or saw leaked state", failures)
	}
	if warmed == 0 || warmed > 2+2 {
		t.Fatalf("warm hits=%d outside the plausible range for two slots", warmed)
	}
	// cancelling a warm task kills its container and does not wedge the pool
	f.waitIdle(2)
	cctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { _, err := f.run(cctx, "SLEEP_30", nil); done <- err }()
	time.Sleep(1500 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled task reported success")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("cancelled warm task did not return")
	}
	if out, err := f.run(ctx, "hello", nil); err != nil {
		t.Fatalf("task after cancellation: %+v %v", out, err)
	}
	// worker loss: closing the pool removes every idle container
	f.waitIdle(2)
	f.r.CloseWarm()
	time.Sleep(500 * time.Millisecond)
	if n := len(f.warmContainers()); n != 0 {
		t.Fatalf("%d warm containers survived CloseWarm", n)
	}
}

func TestSweepWarmRemovesOnlyLongOrphanedContainers(t *testing.T) {
	f := newWarmFixture(t, "1")
	ctx := context.Background()
	mk := func(created string) string {
		c, err := f.r.Docker.ContainerCreate(ctx, &containertypes.Config{Image: "gw-fakecli:test", Cmd: []string{"sleep", "600"}, Labels: map[string]string{"gw.warm": "1", "gw.instance": f.r.Instance, "gw.warm.created": created}}, &containertypes.HostConfig{}, nil, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	// created=1 is decades old: swept. A current timestamp is kept (a live pool may own it).
	old := mk("1")
	now := mk(itoa64(time.Now().Unix()))
	if err := f.r.SweepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	ids := strings.Join(f.warmContainers(), " ")
	if strings.Contains(ids, old) || !strings.Contains(ids, now) {
		t.Fatalf("sweep kept/removed the wrong containers: %s", ids)
	}
}

func itoa64(n int64) string {
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

// TestWarmColdVersusWarmLatency compares startup and end-to-end latency for the same workload with warm
// capacity off and on. It is opt-in (GW_WARM_BENCH=<tasks>) because it takes a while and its numbers
// depend on the host; the result is printed, not asserted, apart from warm not being slower to start.
func TestWarmColdVersusWarmLatency(t *testing.T) {
	nText := os.Getenv("GW_WARM_BENCH")
	if nText == "" {
		t.Skip("set GW_WARM_BENCH=<tasks per arm> to run")
	}
	n, _ := strconv.Atoi(nText)
	measure := func(f *warmFixture, waitBetween bool) (startup, total []float64) {
		var last time.Duration
		perf.StartupObserver = func(s perf.Startup) { last = s.Duration }
		defer func() { perf.StartupObserver = nil }()
		for i := 0; i < n; i++ {
			if waitBetween && i > 0 {
				f.waitIdle(1)
			}
			began := time.Now()
			if _, err := f.run(context.Background(), "hello", nil); err != nil {
				t.Fatal(err)
			}
			total = append(total, float64(time.Since(began).Milliseconds()))
			startup = append(startup, float64(last.Microseconds())/1000)
		}
		return
	}
	pct := func(v []float64, p float64) float64 {
		s := append([]float64{}, v...)
		sort.Float64s(s)
		return s[int(float64(len(s)-1)*p)]
	}
	cold := newWarmFixture(t, "0")
	cs, ct := measure(cold, false)
	warm := newWarmFixture(t, "1")
	if _, err := warm.run(context.Background(), "prime", nil); err != nil {
		t.Fatal(err)
	}
	ws, wt := measure(warm, true)
	// idle cost of one slot: memory actually used by the idle container
	warm.waitIdle(1)
	var idleMem uint64
	for _, id := range warm.warmContainers() {
		resp, err := warm.r.Docker.ContainerStatsOneShot(context.Background(), id)
		if err == nil {
			var st struct {
				MemoryStats struct {
					Usage uint64 `json:"usage"`
				} `json:"memory_stats"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&st)
			resp.Body.Close()
			idleMem = st.MemoryStats.Usage
		}
	}
	t.Logf("tasks per arm: %d", n)
	t.Logf("startup ms   cold p50=%.1f p95=%.1f | warm p50=%.1f p95=%.1f", pct(cs, .5), pct(cs, .95), pct(ws, .5), pct(ws, .95))
	t.Logf("end-to-end ms cold p50=%.0f p95=%.0f | warm p50=%.0f p95=%.0f", pct(ct, .5), pct(ct, .95), pct(wt, .5), pct(wt, .95))
	t.Logf("idle slot memory in use: %.1f MiB (limit reserved: %d MiB)", float64(idleMem)/(1<<20), taskMemory()>>20)
	if pct(ws, .5) > pct(cs, .5) {
		t.Fatalf("warm median startup (%.1fms) is slower than cold (%.1fms)", pct(ws, .5), pct(cs, .5))
	}
}
