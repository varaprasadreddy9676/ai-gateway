package runner

import (
	"context"
	"testing"
	"time"

	"github.com/docker/docker/client"
)

func TestEnsureImagePresentIsNotPulledAndMissingIsReported(t *testing.T) {
	c, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := c.Ping(ctx); err != nil {
		t.Skip("docker unavailable")
	}
	present := env("GW_RUNNER_IMAGE", "gw-runner:dev")
	if _, _, err := c.ImageInspectWithRaw(ctx, present); err == nil {
		if pulled, err := ensureImage(ctx, c, present); err != nil || pulled {
			t.Fatalf("present image: pulled=%v err=%v", pulled, err)
		}
	}
	// A reference that cannot exist must fail with a clear error, never be treated as present.
	pulled, err := ensureImage(ctx, c, "localhost:1/gw-no-such-image:none")
	if err == nil || !pulled {
		t.Fatalf("missing image: pulled=%v err=%v", pulled, err)
	}
	r := &Runner{Docker: c}
	if errs := r.PrePull(ctx, "", "localhost:1/gw-no-such-image:none"); len(errs) != 1 {
		t.Fatalf("PrePull errors: %v", errs)
	}
}
