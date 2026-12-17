package perf

import (
	"testing"
	"time"
)

func TestSwitchAndObservers(t *testing.T) {
	if !Enabled() {
		t.Fatal("optimizations should default to on")
	}
	t.Setenv("GW_WARM_OPTIMIZATIONS", "OFF")
	if Enabled() {
		t.Fatal("GW_WARM_OPTIMIZATIONS=off ignored")
	}
	var got Startup
	StartupObserver = func(s Startup) { got = s }
	defer func() { StartupObserver = nil }()
	ObserveStartup(Startup{Duration: time.Second, ColdReason: "image_pull"})
	ObserveStartup(Startup{})
	ObserveQueueWait(time.Second) // no observer set: must not panic
	if got.Duration != 0 {
		t.Fatal("observer not called per event")
	}
}
