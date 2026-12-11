# Plugin architecture: lessons from DSH

Status: design + phase 0 implemented. This document records what to copy from DeepSeek Harness's
plugin model and what deliberately stays out of the gateway.

## How DSH does it

DSH is a Cordis DI container with a plugin loader. A feature is a plugin that runs `apply(ctx)` and
registers services; the loader composes plugin *rows* from ordered bundle patch layers, then the
user's profile patches. Each entry has a config validated against a schema, a lifecycle (activate,
dispose), and a scoped context. Bundles are installable layers; profiles are named compositions
(`web`, `headless`, `acp`, `sdk`). The plugin manager installs/enables/disables bundles and rows,
and HMR recomposes the running tree when configuration changes. Required entries stop startup when
they fail; optional entries are reported and skipped. Plugins are ordinary Node modules, so
installed Host code runs in-process, outside the workspace sandbox.

That architecture buys:

- **Composition over conditionals** — a profile is data; features are rows, not branches in core.
- **One descriptor per capability** — name, config schema, lifecycle, dependencies.
- **Dynamic configuration** — enable/disable/reconfigure without rebuilding the app.
- **Lifecycle ownership** — every plugin releases what it started.
- **Explicit compatibility** — packages declare the runtime they need, with a refusal path.

It costs:

- a package manager, module resolution and HMR inside the process;
- in-process trust for arbitrary third-party code;
- a large, preview API surface and frequent breaking changes.

## Principles to adopt

1. **The registry is the contract.** Every engine/capability has a descriptor: name, kind,
   display metadata, capabilities, config schema. No hardcoded name lists in handlers.
2. **Composition is data.** Accounts, profiles and targets already compose behavior; new
   capabilities should add rows/descriptors, not new `if engine == ...` branches.
3. **Lifecycle is explicit.** Anything started for a plugin (process, socket, watcher) is stopped
   on disable/reload and reports its state.
4. **Config is validated at save time** against a schema and again at activation. Unknown fields
   are errors, not silent defaults.
5. **Reload semantics are stated.** Configuration reloads per request where possible; process
   reloads restart the plugin; code changes never hot-patch a running Go binary.
6. **Trust boundary first.** No third-party code inside the gateway process. Plugin binaries run
   in the task container or an isolated host process without database credentials.

## What not to copy

- Cordis or Node module/HMR machinery; the gateway is Go and should stay a small static binary.
- In-process third-party plugin code, npm installation, and hidden global service resolution.
- A universal "required plugin" list that turns one optional failure into a dead process.
- Plugin-manager complexity (registries, versions, build approvals) before there is a catalog
  that needs it.

## Gateway design

### Phase 0 — engine catalog (implemented)

`internal/engines/registry.go` is now the single source of truth. It registers the built-in CLI
agents (`codex`, `claude_code`, `agy`, `custom`) and model providers (`openai`, `anthropic`,
`gemini`, `ollama`, `openai_compatible`) with a `kind`, display metadata, capabilities and an
optional JSON config schema. `accounts`, `profiles`, routing and the agent-profile SQL filter all
consult the registry. `GET /admin/v1/engines` exposes it to the console.

This does not add third-party code. It removes the duplication that made adding an engine a
multi-file switch hunt and gives the console one authoritative list.

### Phase 1 — engine packs (next)

An engine pack is a directory, not in-process code:

```
$GW_PLUGIN_DIR/myagent/
  plugin.json
  bin/myagent            # Linux binary for the runner image
```

Draft manifest:

```json
{
  "name": "myagent",
  "version": "1.0.0",
  "description": "My CLI agent",
  "engine": {
    "command": ["/opt/gw/plugins/myagent/bin/myagent", "--json"],
    "input": "stdin",
    "output": "json",
    "text_path": "result.text",
    "session_id_path": "result.session_id",
    "resume_command": ["/opt/gw/plugins/myagent/bin/myagent", "--json", "--resume", "{session_id}"],
    "state_paths": [".config/myagent/auth.json"],
    "api_key_env": "MYAGENT_API_KEY",
    "network": "agent"
  }
}
```

The engine block is exactly the existing `custom` contract. The pack supplies defaults; an
account may override `env`, `api_key_env`, `network` and state paths, but not the command path.
The worker mounts the pack directory read-only at `/opt/gw/plugins/<name>` inside the existing
hardened task container, so the binary never runs on the host. A `plugins` table stores the
discovered manifest and enabled flag; the admin API lists, reloads, enables and disables packs.
Profiles target `engine: "custom"` with `config.plugin: "myagent"` (phase 1) or the plugin name as
an engine (phase 2), so no new engine validation surface is needed initially.

Acceptance:

- pack discovery rejects bad names, missing binaries, absolute/`..` state paths and duplicate names;
- enable/disable and reload take effect on the next task without a gateway restart;
- a task using a pack is confined exactly like a `custom` task;
- disabling a pack stops new runs but leaves in-flight tasks alone;
- the console lists packs, their source, version and health.

### Phase 2 — out-of-process hooks (optional)

Hook plugins observe, never mutate, the request lifecycle: `task.queued`, `task.succeeded`,
`task.failed`, `budget.alert`. A hook is a long-lived executable speaking newline-delimited
JSON-RPC 2.0 over stdio, launched by the worker with a scrubbed environment and no database
credentials. The host sends notifications; a hook may call back only declared methods. Timeout,
crash and backoff are host-owned; a failing hook never fails a task. This is the closest safe
analogue of DSH's event bus without putting third-party code in-process.

### Phase 3 — provider plugins (only if needed)

Bifrost already covers OpenAI-compatible, Anthropic, Gemini and Ollama. A provider plugin would be
a separate process implementing `chat`/`stream`/`embed` over the same RPC, with credentials stored
by the gateway. Do not build this until a real provider cannot be expressed as an
OpenAI-compatible endpoint; every new provider surface is a new compatibility and security burden.

## Security model

| Asset | Rule |
| --- | --- |
| Plugin code | Runs in the task container (engine packs) or a separate process with no DB credentials (hooks). Never loaded into the gateway process. |
| Install | Admin only; manifests and binaries are trusted operator input. No auto-update or remote registry. |
| Credentials | Engine packs receive only the configured `api_key_env`; hooks receive no secrets. |
| Filesystem | Pack binary mounted read-only; state paths use the existing symlink-safe copy; workspace rules unchanged. |
| Network | `none` by default; `api_key` packs get the agent network; hooks get none. |
| Compatibility | Manifest declares a protocol version; the host refuses unknown versions rather than guessing. |

## Console contract

`GET /admin/v1/engines` returns:

```json
{"engines":[{"name":"custom","kind":"agent","display_name":"Custom CLI",
  "capabilities":["tasks","sessions","resume","api_key"],
  "config_schema":{"type":"object","required":["command"],"properties":{...}}}]}
```

The console should build engine selectors and config forms from this endpoint rather than
hardcoding names. `custom.config_schema` is the first schema the form can render generically.

## Decision

Keep the gateway a Go control plane. Adopt DSH's **descriptor/composition/lifecycle/config-schema**
ideas; reject its **in-process plugin runtime**. Phase 0 is live; phase 1 (engine packs) is the next
useful increment, and only then should hooks or providers be considered.
