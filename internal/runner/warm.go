package runner

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	containertypes "github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/client"

	"github.com/varaprasadreddy9676/ai-gateway/internal/perf"
)

// Warm capacity (#66).
//
// A warm slot is a container that was created and started *before* a task needed it, running only an
// idle sleep. When a task arrives for the same key, the task's command is started inside it with
// `docker exec` and the container is destroyed afterwards. Slots are single use:
//
//   - nothing is ever handed to a second task, so no writable layer, tmpfs, process, environment or
//     credential can cross from one task to the next;
//   - the idle container holds no task data, no API key and no task environment (those are given to
//     the exec only); its state volume is the same account volume a cold start would mount, and the
//     key includes that volume, so a slot is never offered to another account;
//   - its bind directories are created empty for the slot and removed with it.
//
// Eligibility is deliberately narrow: plain tasks with no host workspace, no isolated modes, no
// mounted workspaces, no analysis image and no interactive input. Anything else takes the ordinary
// cold path. Acquiring a slot never waits: a miss is an immediate cold start, so warm capacity can
// only make a task faster, never block it or take capacity from background work.

type warmSpec struct {
	Image       string
	Network     string
	Memory      int64
	NanoCPUs    int64
	StateVolume string
	ConfigDir   string
	HomeEnv     []string
	CLIDir      string
}

func (s warmSpec) key() string {
	return strings.Join([]string{s.Image, s.Network, strconv.FormatInt(s.Memory, 10), strconv.FormatInt(s.NanoCPUs, 10), s.StateVolume, s.ConfigDir, s.CLIDir, strings.Join(s.HomeEnv, ",")}, "\x1f")
}

type warmSlot struct {
	id    string
	dir   string
	spec  warmSpec
	since time.Time
}

type warmPool struct {
	r        *Runner
	size     int
	max      int
	ttl      time.Duration
	mu       sync.Mutex
	idle     map[string][]*warmSlot
	creating map[string]int
	closed   bool
	reaper   sync.Once
}

// warm returns the runner's pool, or nil when warm capacity is off.
func (r *Runner) warm() *warmPool {
	r.warmOnce.Do(func() {
		if n := perf.WarmPoolSize(); n > 0 {
			r.warmPool = &warmPool{r: r, size: n, max: perf.WarmPoolMax(), ttl: perf.WarmIdleTTL(), idle: map[string][]*warmSlot{}, creating: map[string]int{}}
		}
	})
	return r.warmPool
}

func warmEligible(req Request) bool {
	return req.Workspace == "" && !Isolated(req.WorkspaceMode) && !req.WorkspaceWritable && !req.WorkspaceCopy &&
		len(req.Mounts) == 0 && req.Analysis == nil && !req.Interactive
}

func (p *warmPool) totalLocked() int {
	n := 0
	for _, l := range p.idle {
		n += len(l)
	}
	return n
}

func (p *warmPool) reportLocked(idleSeconds float64) {
	var reserved int64
	n := 0
	for _, l := range p.idle {
		for _, s := range l {
			n++
			reserved += s.spec.Memory
		}
	}
	perf.ObserveWarmIdle(n, reserved, idleSeconds)
}

// acquire takes an idle slot for the spec if one is healthy; it never waits and never creates.
func (p *warmPool) acquire(ctx context.Context, spec warmSpec) *warmSlot {
	key := spec.key()
	for {
		p.mu.Lock()
		l := p.idle[key]
		if len(l) == 0 {
			p.mu.Unlock()
			perf.ObserveWarmEvent("miss")
			return nil
		}
		s := l[0]
		p.idle[key] = l[1:]
		idleFor := time.Since(s.since)
		p.reportLocked(idleFor.Seconds())
		p.mu.Unlock()
		if idleFor > p.ttl {
			p.destroy(s, "discarded_expired")
			continue
		}
		info, err := p.r.Docker.ContainerInspect(ctx, s.id)
		if err != nil || info.State == nil || !info.State.Running {
			p.destroy(s, "discarded_unhealthy")
			continue
		}
		perf.ObserveWarmEvent("hit")
		return s
	}
}

// destroy removes a slot's container and directory. If the container cannot be confirmed gone the
// event is reported as unhealthy and the directory is still removed; a leftover container is swept
// by SweepWarm.
func (p *warmPool) destroy(s *warmSlot, event string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := p.r.Docker.ContainerRemove(ctx, s.id, containertypes.RemoveOptions{Force: true}); err != nil && !isNotFound(err) {
		slog.Warn("warm slot could not be removed", "container", s.id, "error", err)
	}
	_ = os.RemoveAll(s.dir)
	if event != "" {
		perf.ObserveWarmEvent(event)
	}
}

// refill creates slots up to the configured size for the spec, in the background and within the global bound.
func (p *warmPool) refill(spec warmSpec) {
	key := spec.key()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	need := p.size - len(p.idle[key]) - p.creating[key]
	room := p.max - p.totalLocked() - totalCreating(p.creating)
	if need > room {
		need = room
	}
	if need <= 0 {
		p.mu.Unlock()
		return
	}
	p.creating[key] += need
	p.mu.Unlock()
	p.reaper.Do(func() { go p.reapLoop() })
	for i := 0; i < need; i++ {
		go func() {
			s, err := p.create(spec)
			p.mu.Lock()
			p.creating[key]--
			if err == nil && !p.closed {
				p.idle[key] = append(p.idle[key], s)
				p.reportLocked(0)
				p.mu.Unlock()
				perf.ObserveWarmEvent("created")
				return
			}
			p.mu.Unlock()
			if err != nil {
				slog.Warn("warm slot could not be created; tasks keep using cold starts", "error", err)
				perf.ObserveWarmEvent("create_failed")
				return
			}
			p.destroy(s, "discarded_shutdown")
		}()
	}
}

func totalCreating(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

func (p *warmPool) create(spec warmSpec) (*warmSlot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(env("GW_RUNNER_TMP_DIR", os.TempDir()), "gw-warm-")
	if err != nil {
		return nil, err
	}
	files, out := filepath.Join(dir, "workspace"), filepath.Join(dir, "out")
	for d, mode := range map[string]os.FileMode{files: 0o755, out: 0o777} {
		if err = os.MkdirAll(d, mode); err == nil {
			err = os.Chmod(d, mode)
		}
		if err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
	}
	mounts := []mount.Mount{
		{Type: mount.TypeBind, Source: files, Target: "/workspace", ReadOnly: true},
		{Type: mount.TypeBind, Source: out, Target: "/out"},
		{Type: mount.TypeVolume, Source: spec.StateVolume, Target: spec.ConfigDir},
	}
	if spec.CLIDir != "" {
		mounts = append(mounts, mount.Mount{Type: mount.TypeBind, Source: spec.CLIDir, Target: "/opt/gw/cli", ReadOnly: true})
	}
	cfg := &containertypes.Config{Image: spec.Image, Cmd: []string{"sleep", strconv.Itoa(int(p.ttl/time.Second) + 3600)}, Env: spec.HomeEnv, WorkingDir: "/workspace", User: "1000:1000",
		Labels: map[string]string{"gw.warm": "1", "gw.instance": p.r.Instance, "gw.warm.created": strconv.FormatInt(time.Now().Unix(), 10)}}
	host := &containertypes.HostConfig{ReadonlyRootfs: true, NetworkMode: containertypes.NetworkMode(spec.Network), CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges:true"},
		Resources: containertypes.Resources{PidsLimit: ptrInt64(taskPidsLimit()), Memory: spec.Memory, NanoCPUs: spec.NanoCPUs},
		Tmpfs:     map[string]string{"/tmp": "rw,noexec,nosuid,nodev,size=536870912"}, Mounts: mounts}
	created, err := p.r.Docker.ContainerCreate(ctx, cfg, host, nil, nil, "")
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("create warm container: %w", err)
	}
	s := &warmSlot{id: created.ID, dir: dir, spec: spec, since: time.Now()}
	if err = p.r.Docker.ContainerStart(ctx, created.ID, containertypes.StartOptions{}); err != nil {
		p.destroy(s, "")
		return nil, fmt.Errorf("start warm container: %w", err)
	}
	return s, nil
}

func (p *warmPool) reapLoop() {
	t := time.NewTicker(maxDuration(p.ttl/4, time.Second))
	defer t.Stop()
	for range t.C {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		var expired []*warmSlot
		for k, l := range p.idle {
			keep := l[:0]
			for _, s := range l {
				if time.Since(s.since) > p.ttl {
					expired = append(expired, s)
				} else {
					keep = append(keep, s)
				}
			}
			p.idle[k] = keep
		}
		var idleSecs float64
		for _, s := range expired {
			idleSecs += time.Since(s.since).Seconds()
		}
		p.reportLocked(idleSecs)
		p.mu.Unlock()
		for _, s := range expired {
			p.destroy(s, "discarded_expired")
		}
	}
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

// CloseWarm destroys every idle slot and stops creating new ones. Call it on worker shutdown.
func (r *Runner) CloseWarm() {
	p := r.warm()
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	var all []*warmSlot
	for k, l := range p.idle {
		all = append(all, l...)
		delete(p.idle, k)
	}
	p.reportLocked(0)
	p.mu.Unlock()
	for _, s := range all {
		p.destroy(s, "discarded_shutdown")
	}
}

// SweepWarm removes this gateway's warm containers that no live pool can still own: those older than
// the idle TTL plus an hour (a pool destroys its own long before that, and an acquired slot is gone
// once its task ends). It repairs the case where a worker died holding idle slots.
func (r *Runner) SweepWarm(ctx context.Context) error {
	if r.Instance == "" {
		return nil
	}
	list, err := r.Docker.ContainerList(ctx, containertypes.ListOptions{All: true, Filters: filters.NewArgs(filters.Arg("label", "gw.warm=1"), filters.Arg("label", "gw.instance="+r.Instance))})
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-(perf.WarmIdleTTL() + time.Hour)).Unix()
	for _, c := range list {
		created, _ := strconv.ParseInt(c.Labels["gw.warm.created"], 10, 64)
		if created > cutoff {
			continue
		}
		if err := r.Docker.ContainerRemove(ctx, c.ID, containertypes.RemoveOptions{Force: true}); err != nil && !isNotFound(err) {
			return err
		}
	}
	return nil
}

func isNotFound(err error) bool { return client.IsErrNotFound(err) }

// warmCLIDir mirrors the cold path's optional read-only CLI mount.
func warmCLIDir() string {
	if d := strings.TrimSpace(os.Getenv("GW_CLI_DIR")); d != "" {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			return d
		}
	}
	return ""
}

// waitExec reports the exit status of an exec, which Docker offers no blocking wait for. The stream
// ends when the process closes its output; the exit code is read once the exec is no longer running.
func (r *Runner) waitExec(ctx context.Context, execID string) (<-chan containertypes.WaitResponse, <-chan error) {
	waitCh := make(chan containertypes.WaitResponse, 1)
	errCh := make(chan error, 1)
	go func() {
		t := time.NewTicker(10 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			info, err := r.Docker.ContainerExecInspect(ctx, execID)
			if err != nil {
				if ctx.Err() == nil {
					errCh <- err
				}
				return
			}
			if !info.Running && info.Pid != 0 {
				waitCh <- containertypes.WaitResponse{StatusCode: int64(info.ExitCode)}
				return
			}
		}
	}()
	return waitCh, errCh
}
