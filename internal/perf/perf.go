// Package perf holds the switches and observation hooks for scheduling and startup optimizations.
//
// What exists: images are pre-pulled and an absent image is pulled on demand (instead of failing the
// task), and queue wait, startup time and cold-start reasons are measured. What does not exist: a pool of
// pre-started warm containers, and locality-aware placement (the runner is single-host). See
// docs/PERFORMANCE.md for why a warm pool is not offered yet.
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
