# Zero-credential quickstart and deployment modes

## Try it without any provider credentials

`./scripts/e2e.sh` builds the stack in its **own Compose project** (`ai-gateway-e2e`), uses a fake CLI runner image (`test/fakecli`) and signs nothing in, runs a task, a chat request and a file task, then removes the stack and its volumes (`down -v`) on exit. It never touches another Compose project. For model-style requests without credentials, `test/mockprovider/mock_provider.py` is a deterministic OpenAI-compatible server (`mock-ok`, `mock-429`, `mock-500`, `mock-slow`, ...): add it as an `openai_compatible` account with `config.base_url` pointing at it.

Status: `e2e.sh` and the mock provider are the existing, maintained path and were **not re-run in this change**; the diagnostic command below is new and unit tested.

## Check a deployment: `gw doctor`

```
gw doctor          # human readable
gw doctor --json   # machine readable
gw version         # build version, commit, date
```

Read-only. It reports which dependencies are configured (booleans, never values), database reachability and migration version, service heartbeats, which operations are ready, and recommended next actions. It prints no URLs, hostnames, credentials or request content, so the output is safe to paste into an issue. With no database it still runs and says what to do (offline mode).

## Deployment modes

| Mode | Set | Notes |
| --- | --- | --- |
| Offline / evaluation | `GW_DATABASE_URL` only | Doctor reports nothing is ready and what to add |
| Model-only | `GW_BIFROST_URL` (+ `GW_BIFROST_TOKEN`), application `execution_modes=model_only` | No Docker socket, no runner |
| CLI-only | Worker with the Docker socket, `GW_MASTER_KEY_FILE`, applications `execution_modes=agent_only` | See [SECURITY.md](SECURITY.md) for the egress guard |
| Mixed | Both | Profile `routing_mode` and application `execution_modes` decide which engine class may serve a request |
| Production | Mixed or one of the above plus TLS termination, backups ([RELEASE-OPERATIONS.md](RELEASE-OPERATIONS.md)), the host egress guard and retention limits | Verify release artifacts first |
