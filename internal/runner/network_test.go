package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
)

func TestEnsureAgentNetworkCreatesIsolatedBridge(t *testing.T) {
	t.Setenv("GW_AGENT_EGRESS_GUARD_REQUIRED", "false")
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
	if n.Options[bridgeNameOption] != agentBridgeName(name) {
		t.Fatalf("agent bridge name = %q, want %q", n.Options[bridgeNameOption], agentBridgeName(name))
	}
	if n.EnableIPv6 {
		t.Fatal("agent bridge unexpectedly enables IPv6 without an IPv6 egress policy")
	}
}

func TestEnsureAgentNetworkRejectsUnguardedExistingBridge(t *testing.T) {
	t.Setenv("GW_AGENT_EGRESS_GUARD_REQUIRED", "false")
	c, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Skip("docker unavailable")
	}
	defer c.Close()
	ctx := context.Background()
	if _, err = c.Ping(ctx); err != nil {
		t.Skip("docker unavailable")
	}
	name := fmt.Sprintf("gw-test-unguarded-%d", time.Now().UnixNano())
	defer func() { _ = c.NetworkRemove(context.Background(), name) }()
	if _, err = c.NetworkCreate(ctx, name, network.CreateOptions{Driver: "bridge", Options: map[string]string{iccOption: "false"}}); err != nil {
		t.Fatal(err)
	}
	r := &Runner{Docker: c}
	if err = r.EnsureAgentNetwork(ctx, name); err == nil {
		t.Fatal("expected an existing bridge without the guarded interface name to fail closed")
	}
}

func TestVerifyAgentEgressGuardFailsClosedAndMatchesBridge(t *testing.T) {
	t.Setenv("GW_AGENT_EGRESS_GUARD_REQUIRED", "true")
	readyFile := filepath.Join(t.TempDir(), "ready")
	t.Setenv("GW_AGENT_EGRESS_READY_FILE", readyFile)
	if err := verifyAgentEgressGuard(AgentBridgeName); err == nil {
		t.Fatal("missing readiness marker must fail closed")
	}
	if err := os.WriteFile(readyFile, []byte("bridge="+AgentBridgeName+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyAgentEgressGuard(AgentBridgeName); err != nil {
		t.Fatalf("valid readiness marker rejected: %v", err)
	}
	if err := verifyAgentEgressGuard("wrong-bridge"); err == nil {
		t.Fatal("mismatched readiness marker must fail closed")
	}
}
