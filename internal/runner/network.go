package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/errdefs"
)

const iccOption = "com.docker.network.bridge.enable_icc"
const bridgeNameOption = "com.docker.network.bridge.name"

const AgentBridgeName = "gw-agents-br"
const DefaultAgentEgressReadyFile = "/run/ai-gateway-agent-egress/ready"

func agentBridgeName(networkName string) string {
	if configured := strings.TrimSpace(os.Getenv("GW_AGENT_BRIDGE")); configured != "" {
		return configured
	}
	if networkName == "gw-agents" {
		return AgentBridgeName
	}
	sum := sha256.Sum256([]byte(networkName))
	return "gw-a-" + hex.EncodeToString(sum[:4])
}

func validBridgeName(name string) bool {
	if len(name) == 0 || len(name) > 15 {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '_' && r != '.' && r != '-' {
			return false
		}
	}
	return true
}

func verifyAgentEgressGuard(bridgeName string) error {
	required := strings.ToLower(strings.TrimSpace(os.Getenv("GW_AGENT_EGRESS_GUARD_REQUIRED")))
	if required == "false" || required == "0" || required == "no" {
		return nil
	}
	if required != "" && required != "true" && required != "1" && required != "yes" {
		return fmt.Errorf("GW_AGENT_EGRESS_GUARD_REQUIRED must be true or false")
	}
	readyFile := strings.TrimSpace(os.Getenv("GW_AGENT_EGRESS_READY_FILE"))
	if readyFile == "" {
		readyFile = DefaultAgentEgressReadyFile
	}
	ready, err := os.ReadFile(readyFile)
	if err != nil {
		return fmt.Errorf("agent private-network egress guard is not ready")
	}
	if strings.TrimSpace(string(ready)) != "bridge="+bridgeName {
		return fmt.Errorf("agent private-network egress guard does not match bridge %s", bridgeName)
	}
	return nil
}

// EnsureAgentNetwork creates the provider-access bridge with a stable host interface for the
// deployment firewall and disables task-to-task traffic. Existing unguarded networks fail closed.
func (r *Runner) EnsureAgentNetwork(ctx context.Context, name string) error {
	if name == "" || name == "none" {
		return nil
	}
	bridgeName := agentBridgeName(name)
	if !validBridgeName(bridgeName) {
		return fmt.Errorf("invalid agent bridge interface name %q", bridgeName)
	}
	if err := verifyAgentEgressGuard(bridgeName); err != nil {
		return err
	}
	existing, err := r.Docker.NetworkInspect(ctx, name, network.InspectOptions{})
	if err == nil {
		if existing.Options[iccOption] != "false" {
			return fmt.Errorf("agent network %s has inter-container communication enabled; remove it while no tasks run so the worker can recreate it securely", name)
		}
		if existing.Options[bridgeNameOption] != bridgeName {
			return fmt.Errorf("agent network %s does not use the guarded bridge %s; remove it while no tasks run so the worker can recreate it securely", name, bridgeName)
		}
		if existing.EnableIPv6 {
			return fmt.Errorf("agent network %s enables IPv6 without an IPv6 egress policy; remove it while no tasks run so the worker can recreate it securely", name)
		}
		return nil
	}
	if !errdefs.IsNotFound(err) {
		return err
	}
	disableIPv6 := false
	_, err = r.Docker.NetworkCreate(ctx, name, network.CreateOptions{
		Driver:     "bridge",
		EnableIPv6: &disableIPv6,
		Options:    map[string]string{iccOption: "false", bridgeNameOption: bridgeName},
		Labels:     map[string]string{"gw.network": "agents"},
	})
	return err
}
