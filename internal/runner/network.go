package runner

import (
	"context"
	"log"

	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/errdefs"
)

const iccOption = "com.docker.network.bridge.enable_icc"

// EnsureAgentNetwork creates the bridge network that subscription accounts use for internet access,
// with container-to-container traffic disabled so one task can't reach another.
// An existing network is kept; if it still allows that traffic, a warning says how to fix it.
func (r *Runner) EnsureAgentNetwork(ctx context.Context, name string) error {
	if name == "" || name == "none" {
		return nil
	}
	existing, err := r.Docker.NetworkInspect(ctx, name, network.InspectOptions{})
	if err == nil {
		if existing.Options[iccOption] != "false" {
			log.Printf("warning: network %s lets task containers reach each other; remove it (docker network rm %s) while no tasks run, and the worker recreates it isolated", name, name)
		}
		return nil
	}
	if !errdefs.IsNotFound(err) {
		return err
	}
	_, err = r.Docker.NetworkCreate(ctx, name, network.CreateOptions{Driver: "bridge", Options: map[string]string{iccOption: "false"}, Labels: map[string]string{"gw.network": "agents"}})
	return err
}
