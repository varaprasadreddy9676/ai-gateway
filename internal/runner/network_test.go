package runner

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
)

func TestEnsureAgentNetworkCreatesIsolatedBridge(t *testing.T) {
	c, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Skip("docker unavailable")
	}
	defer c.Close()
	ctx := context.Background()
	if _, err = c.Ping(ctx); err != nil {
		t.Skip("docker unavailable")
	}
	name := fmt.Sprintf("gw-test-agents-%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = c.NetworkRemove(context.Background(), name) })
	r := &Runner{Docker: c}
	for i := 0; i < 2; i++ { // second call must accept the existing network
		if err = r.EnsureAgentNetwork(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	n, err := c.NetworkInspect(ctx, name, network.InspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if n.Options[iccOption] != "false" {
		t.Fatalf("container-to-container traffic not disabled: %v", n.Options)
	}
}
