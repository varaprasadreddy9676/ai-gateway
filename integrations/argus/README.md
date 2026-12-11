# Argus → ai-gateway bridge

Argus's `json-cli` backend can call the gateway without changes to Argus core.

## Install

Copy `gateway-bridge.mjs` somewhere readable by the Argus container and store the gateway app key
next to it. On the Argus host the bridge is installed under the existing read-only CLI-gateway mount:

```text
/etc/ai-gateway/apps/argus/gateway-bridge.mjs   0750 root:medics-review
/etc/ai-gateway/apps/argus/app-key              0640 root:medics-review
```

Argus is configured with a **workflow-level** plan, so only MR review uses the gateway. The default
Codex host adapter remains available for other workflows and as a rollback.

```dotenv
ARGUS_AGENT_PLAN_GITLAB_MR_REVIEW=single:json-cli
JSON_CLI_COMMAND=/run/ai-gateway/gateway-bridge.mjs
JSON_CLI_ARGS=["{schemaPath}","{cwd}"]
BACKEND_ENV_ALLOWLIST=["GATEWAY_URL","GATEWAY_APP_KEY_FILE","GATEWAY_PROFILE","GATEWAY_WORKSPACE_ROOT","GATEWAY_WAIT_MS","GATEWAY_POLL_MS"]
GATEWAY_URL=http://127.0.0.1:8080
GATEWAY_APP_KEY_FILE=/run/ai-gateway/app-key
GATEWAY_PROFILE=argus-review
GATEWAY_WORKSPACE_ROOT=/var/lib/medics-mr-review/workspaces
GATEWAY_DIRECT_WORKSPACE=true
GATEWAY_WAIT_MS=900000
GATEWAY_POLL_MS=1000
```

Argus's Compose file also sets `JSON_CLI_COMMAND`/`JSON_CLI_ARGS`; use a Compose override so the
container receives the bridge values. The host gateway app must have `allow_workspaces=true` and
the worker must mount the same workspace root read-only.

## Workspace

With `GATEWAY_DIRECT_WORKSPACE=true`, the bridge submits Argus's checkout path directly and does
no copy. The gateway must have read access to the workspace (ACL for its UID 1000) and mount the
same root read-only. This is the fast path and the recommended production mode.

Without direct mode the bridge copies the checkout into `<GATEWAY_WORKSPACE_ROOT>/argus-*`, makes
it readable (`0755` directories, `0644` files), submits it read-only, and deletes the copy when the
task ends.

The bridge replaces the absolute checkout path in the prompt with `/workspace`, matching the
gateway runner's mount. It returns `result.structured`, which Argus validates as before.

## Safety

- Reviews use `workspace_write: false`; enabling writes on the gateway application does not change
  this. Keep the review app non-writable.
- The app key is scoped to the Argus gateway application and is not exposed to the model process
  beyond the bridge.
- The bridge cancels the gateway task on SIGTERM/SIGINT, has a bounded wait, and only writes the
  structured answer to stdout.
