# DeepSeek Harness evaluation (December 2026)

Status: research note. No gateway code changed. Decision: keep the gateway's architecture; run two
time-boxed spikes before considering any reuse.

## Method

- Inspected the DSH desktop runtime installed on this machine (`@deepseek-ai/dsh-desktop-runtime`
  0.2.2-rc.5`): its package manifest (340 packages), headless/SDK/ACP/sandbox/subagent/provider
  READMEs, and the plugin seams.
- Fetched the public repository's raw READMEs for the Codex and Claude Code subagent bundles and
  `SAFETY.md`. DSH was not installed from source and no agent was run for this note.
- Compared each capability with the gateway's agent layer (`internal/engines`, `runner`, `logins`,
  `sessions`, `tasks`).

## What DSH demonstrably is

| Capability | Verified |
| --- | --- |
| Plugin runtime (Cordis), ~340 packages, TypeScript/Node | Yes |
| Web/desktop UI, plugin marketplace, dynamic config reload | Yes |
| Headless one-shot CLI, NDJSON event stream, `--session-id` resume | Yes |
| stdio JSON-RPC SDK (`initialize`, `session/prompt|query|resume|wait`, working directory) | Yes; **no cancel method** — a client abandons a turn by closing the runtime process |
| ACP v1 server profile (`dsh --profile acp`): session create/list/resume/close, cwd, permissions, MCP | Yes |
| Multiple providers and custom OpenAI/Anthropic/Responses/Gemini endpoints | Yes (pi-ai adapter: `baseURL`, `apiKeyEnv`, `models`, per-request credentials) |
| Agent teams, subagents, MCP, compaction, presets | Yes |
| Same-user DeepSeek sign-in | Yes |
| Process sandbox | Per-call **file policy** only (`read-only`, `workspace-write`, `danger-full-access`); same host kernel; README recommends a container/VM for real isolation and says it enforces no network/process/syscall restrictions |

DSH explicitly describes itself as experimental, not security-audited, and warns that it executes
model-generated code and loads third-party plugins.

## The Codex and Claude Code adapters

They are **not shipped** in the installed 0.2.2-rc.5 build; they are installable Official
marketplace bundles (the installed `dsh-tool-subagent` seam already names Codex, Claude Code, ACP
and DSH SDK as backend kinds). Their public READMEs state:

- Each delegation spawns a **fresh process and one thread/turn**; there is **no continuation,
  resume, pooling or progress stream**.
- They return **only the selected final answer** (or a safe failure diagnostic) to the parent.
  Reasoning, tool activity, stderr, **usage** and workspace diffs are deliberately not exposed.
- They ship their own pinned Codex/Claude payloads (~300 MB unpacked each), duplicating the CLI
  binaries already in the gateway's runner image.
- **Native authentication/config remains authoritative** (`CODEX_HOME`, Claude settings); the
  bundle does not create accounts, log in, or rewrite settings, and has no host-CLI fallback.
- Platform payloads are large (Codex ~114 MB packed/282 MB unpacked; Claude ~92 MB/325 MB) and
  pinned to specific product versions (Codex 0.153.4; Agent SDK 0.3.263).
- `dsh-tool-subagent` states externally-backed children (Codex, Claude Code, ACP, DSH SDK) accept
  **no follow-up messages**.

That rules them out as a drop-in replacement for the gateway's runner: the gateway's sessions,
task events, streaming, usage accounting and per-profile metrics all need exactly what these
adapters withhold.

Note: the summary's repository statistics (stars/forks) could not be verified from the runtime
checkout and should not inform the decision.

## Where DSH overlaps the gateway

| Requirement | DSH | Gateway |
| --- | --- | --- |
| Model-provider routing | Yes | Yes |
| Native CLI agents | Yes (one-shot bundles) | Yes (validated Codex/Claude; Antigravity implemented, not live-tested) |
| Agent orchestration/teams | Extensive | Basic (profiles, sessions, fallback) |
| Application API keys, account allowlists | Not a concept | Core |
| Account-aware routing, cooldown, fallback | Not a concept | Core |
| Per-account credential isolation across apps | Native per-process, not multi-tenant | Core (per-account volumes, per-run copies) |
| Docker-per-task isolation | No (same-world sandbox) | Yes |
| OpenAI-compatible API for applications | No (its API is editor/client RPC) | Yes |
| Usage/cost per request/profile | Internal, not exposed to a parent | Yes, including profiles and budgets |
| MCP, agent teams, ACP client/server | Yes | No (tools pass through to model engines only) |

DSH is an agent runtime and IDE-like workbench; the gateway is a multi-application access and
execution control plane. The overlap is narrow: both can run Codex/Claude and both can call model
providers.

## Reuse options

### A. DSH as a consumer of the gateway (low risk, hours)

DSH's pi-ai adapter can declare a custom OpenAI-compatible route pointing at the gateway:

```yaml
- name: '@deepseek-ai/dsh-llm-pi-ai'
  config:
    providers:
      gateway:
        api: openai-completions
        baseURL: http://gateway:8080/v1
        apiKeyEnv: GATEWAY_APP_KEY
        models:
          - id: chat-fast
```

- Model-engine profiles behave like normal OpenAI models. Agent-backed profiles can also answer
  `/v1/chat/completions`, but they lack tool calling and are far slower, so they are unsuitable for
  DSH's agent loop. DSH's own Codex/Claude delegation still uses native auth and bypasses gateway
  routing.
- Validates the gateway's OpenAI compatibility, quotas, usage and budgets from a real client.
- No gateway change needed.

### B. Gateway as an ACP client, DSH as an engine (medium risk, 1–2 weeks)

Implement an `acp` engine in Go: spawn an ACP agent inside the existing hardened task container,
speak ACP v1 over stdio (`session/new`, `session/prompt`, `session/update`, `session/cancel`,
`session/resume`, `session/close`), mount the workspace, map updates to task events.

- Attractive because ACP is vendor-neutral: one adapter could serve DSH and any future ACP agent,
  instead of scraping each CLI's JSON.
- DSH inside the container can point its model route at the gateway (or use API keys), so
  isolation and routing stay ours.
- Costs: a Go ACP client, DSH/Node inside the runner image (large), pinned DSH version, preview
  churn, and uncertainty about ACP exposing token usage. The installed ACP profile defaults to
  `deepseek-official/deepseek-v4-flash`, so a profile patch must point it at the gateway (or an API
  key). Subscription delegation remains a separate problem (DSH's bundles are one-shot and
  native-auth).
- Gate on: no credential bypass, events/usage coverage, cancel/resume correctness, cold-start
  cost, and a feature flag that leaves existing engines untouched.

### C. Adopt DSH's protocols/lessons in our own adapters (medium risk, 1–2 weeks)

DSH's Codex adapter uses the **Codex app-server JSON-RPC** (`initialize`, `thread/start` with
`ephemeral`, `turn`, notifications, terminal `turn/completed`) rather than `codex exec --json`.
That is a richer, bidirectional protocol than the one our Go adapter parses. A focused
improvement to our Codex adapter could adopt app-server events, cancellation and (where supported)
thread resume, while keeping Go, Docker isolation, account volumes and usage extraction.

Its Claude adapter uses the Node Agent SDK; adopting that in Go is not realistic, and our CLI
adapter already passes real-account tests.

### D. UI/architecture patterns (low risk, optional)

Provider/model discovery, per-route compatibility switches, permission-mode presets and dynamic
config validation are good interaction references. Our console already covers the operator
surface; borrowing Cordis or the TS stack is not justified.

## Recommendation

**Do not change the architecture now.** The gateway's value is the control plane DSH does not
have: application keys, account allowlisting, routing/fallback, per-run credential isolation,
Docker sandboxing, quotas, budgets and usage. DSH's adapters cannot replace the runner without
losing sessions, events, usage and isolation, and adopting a preview TypeScript runtime into a Go
service would add a second runtime and an unaudited dependency.

Sequence:

1. **Spike A (hours):** point DSH at the gateway's `/v1` with an application key; confirm model
   profiles, streaming, usage and quotas. Document the model-only limitation.
2. **Spike C (1–2 weeks):** prototype a Codex app-server adapter in the existing runner,
   feature-flagged, and compare events, cancellation and cold start against the current adapter.
3. **Spike B (1–2 weeks, only if ACP demand grows):** an ACP engine inside the container,
   validated with DSH's ACP profile; keep it behind a flag and keep the CLI adapters.
4. Revisit DSH's native bundles only if they gain resume, usage and event reporting, or if we
   deliberately standardise on ACP for all agent engines.

## Security and terms

- DSH is experimental and not audited; its sandbox is same-world confinement. If used at all, run
  it inside our container/VM boundary, with a pinned version and checksum.
- Native subscription authentication remains native to the CLI; do not pool subscriptions or route
  unrelated users through them. The gateway's per-account isolation must remain authoritative.
- The gateway's Docker-per-task sandbox stays; DSH's sandbox modes are not a substitute for
  multi-tenant isolation.
- Do not adopt DSH's plugin marketplace into the gateway's trust boundary.

## Decision record

- Keep the gateway in Go and its current execution model.
- Treat DSH as a client and a source of protocol/UX ideas, not as a replacement engine.
- Fund Spike A now; Spike C next; Spike B only on demonstrated ACP need.
