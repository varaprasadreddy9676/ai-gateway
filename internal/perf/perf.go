// Package perf holds the switches and observation hooks for scheduling and startup optimizations.
//
// What exists: images are pre-pulled and an absent image is pulled on demand (instead of failing the
// task), queue wait, startup time and cold-start reasons are measured, and an opt-in pool of single-use
// pre-started containers (GW_WARM_POOL_SIZE) can skip container start. Locality placement does not apply (the runner is single-host). See
// docs/PERFORMANCE.md for the contract.
package perf

import (
	"os"
	"strings"
	"time"
)

// Enabled reports whether startup optimizations (pre-pull, on-demand pull) are on. GW_WARM_OPTIMIZATIONS=off disables them.
func Enabled() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("GW_WARM_OPTIMIZATIONS")), "off")
}

// Startup describes one container start.
type Startup struct {
	Duration   time.Duration
	ColdReason string // "" when the image was already present; otherwise why the start was cold
	Warm       bool   // started inside a pre-created single-use container
}

var (
	// StartupObserver and QueueWaitObserver are set once at process start; nil means "not observed".
	StartupObserver   func(Startup)
	QueueWaitObserver func(time.Duration)
)

func ObserveStartup(s Startup) {
	if StartupObserver != nil {
		StartupObserver(s)
	}
}
func ObserveQueueWait(d time.Duration) {
	if QueueWaitObserver != nil {
		QueueWaitObserver(d)
	}
}

// Warm capacity. A warm slot is a container pre-created for one task and used exactly once; it is
// destroyed afterwards, so nothing it ever held can reach another task. It is off unless
// GW_WARM_POOL_SIZE is set above zero, and GW_WARM_OPTIMIZATIONS=off always wins.

// WarmPoolSize is the number of idle slots kept per (image, account, network, limits) key.
func WarmPoolSize() int {
	if !Enabled() {
		return 0
	}
	n := envInt("GW_WARM_POOL_SIZE", 0)
	if n < 0 {
		return 0
	}
	if n > 8 {
		return 8
	}
	return n
}

// WarmPoolMax bounds idle slots across all keys (default 8), so many accounts cannot multiply idle cost.
func WarmPoolMax() int { return envInt("GW_WARM_POOL_MAX", 8) }

// WarmIdleTTL is how long an unused slot may sit before it is destroyed (default 120s).
func WarmIdleTTL() time.Duration {
	return time.Duration(envInt("GW_WARM_IDLE_SECONDS", 120)) * time.Second
}

func envInt(k string, d int) int {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		n := 0
		for _, c := range v {
			if c < '0' || c > '9' {
				return d
			}
			n = n*10 + int(c-'0')
		}
		return n
	}
	return d
}

// WarmEvent names: hit, miss, created, create_failed, discarded_expired, discarded_unhealthy, discarded_shutdown.
var (
	WarmEventObserver func(event string)
	// WarmIdleObserver reports the idle slot count, the memory those slots may use at most, and the
	// seconds one slot just spent idle (0 when only the gauge changed).
	WarmIdleObserver func(idle int, reservedBytes int64, idleSeconds float64)
)

func ObserveWarmEvent(event string) {
	if WarmEventObserver != nil {
		WarmEventObserver(event)
	}
}
func ObserveWarmIdle(idle int, reservedBytes int64, idleSeconds float64) {
	if WarmIdleObserver != nil {
		WarmIdleObserver(idle, reservedBytes, idleSeconds)
	}
}
