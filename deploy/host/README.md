# Agent runner host egress guard

Provider-backed agent containers need Internet access. The Docker agent bridge must not also
reach private networks where internal databases or services may live. This guard is generic: it
does not know database hosts, credentials, protocols or schemas. It blocks private and
special-use IPv4 destinations for traffic entering from the agent bridge, while public provider
traffic continues to use normal host egress. Rules cover host-bound traffic in `INPUT` and
forwarded traffic in `DOCKER-USER`.

## Install on a Linux Docker host

Use a maintenance window and first confirm that no gateway task is queued or running. Keep the
gateway API available if desired; stop the worker so no new sandbox can start. For a default
`GW_AGENT_NETWORK=gw-agents`:

```sh
sudo install -m 0755 deploy/host/agent-egress-firewall.sh \
  /usr/local/sbin/ai-gateway-agent-egress-firewall
sudo install -m 0644 deploy/host/ai-gateway-agent-egress.service \
  /etc/systemd/system/ai-gateway-agent-egress.service
sudo systemctl daemon-reload
sudo systemctl enable --now ai-gateway-agent-egress.service
sudo /usr/local/sbin/ai-gateway-agent-egress-firewall check
```

The unit applies the guard after Docker starts and reapplies it when Docker restarts. Enable the
unit at boot. Do not stop or disable it while agent containers can run. `remove` is for a
controlled rollback only.

The gateway now creates the agent bridge with the stable host interface `gw-agents-br` and
fails worker startup if an existing bridge does not use that name or has inter-container
communication enabled. Drain tasks, stop the old worker, and remove the pre-existing `gw-agents`
network before starting the new worker so Docker creates the bridge with the guarded interface:

```sh
sudo docker network rm gw-agents
sudo docker compose -p ai-gateway up -d gw-worker
sudo docker network inspect gw-agents --format '{{ index .Options "com.docker.network.bridge.name" }}'
sudo systemctl is-active ai-gateway-agent-egress.service
sudo /usr/local/sbin/ai-gateway-agent-egress-firewall check
```

If the network name is customized, set `GW_AGENT_BRIDGE` to the interface configured for that
network in both the gateway worker environment and the systemd service environment. Keep the
name at 15 characters or fewer. The firewall script denies IPv4 unspecified, private, carrier
grade NAT, loopback, link-local, documentation, benchmarking, multicast and reserved ranges.
IPv6 is disabled on this Docker bridge by default; if enabling it, add equivalent IPv6 denies
before permitting provider traffic.

## Verify the boundary

From a disposable container on `gw-agents`, verify that a public HTTPS provider endpoint remains
reachable and that a **test-only** listener bound to a private host address cannot be reached.
Never probe a production database as a test. Inspect the bridge name, the `DOCKER-USER` hook and
all deny rules. Repeat after Docker restart and host reboot. The guard prevents private-network
reachability; it cannot stop an agent from sending data to public endpoints.

## Rollback

Stop the worker and confirm no agent containers remain. Disable the unit only if the deployment
is being retired or replaced by an equivalent egress control. To remove the installed rules
explicitly:

```sh
sudo /usr/local/sbin/ai-gateway-agent-egress-firewall remove
sudo systemctl disable --now ai-gateway-agent-egress.service
```

Removing the rules restores the previous broad agent-network egress and is not a safe state for
processing internal support data.
