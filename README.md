# ai-gateway

A self-hosted gateway that lets the applications you run use the AI plans and API keys you already pay for — Codex, Claude Code, Antigravity, a custom CLI, or a model API — through one controlled API, without sending every request to a per-token provider.

**Status: alpha.** It runs real tasks end to end and has a passing Go/Docker test suite, but expect rough edges. See [docs/PLAN.md](docs/PLAN.md).

![ai-gateway console](web/screenshots/home-dark.png)

What has been tested against real accounts: Codex and Claude Code subscription sign-in, tasks with files and artifacts, sessions, routing/fallback, and a crash/restart suite. Not yet tested with live accounts: Antigravity and the API-provider engines through Bifrost; those use mocks and local providers. Images/transcription are tested against a mock OpenAI-compatible endpoint. The console has one admin token, not multi-user login.

**Use only accounts you own or are authorised to use.** The gateway never asks for or stores a vendor account password. Subscription sign-in state stays in the CLI's own files inside a per-account volume and each run gets a temporary copy; API keys are encrypted with the master key. Check your plan's terms before running automated or shared workloads, and do not pool one subscription across unrelated users. See [SECURITY.md](docs/SECURITY.md).

## Why this exists

AI features are usually billed per token. At the same time, many developers and teams already pay a fixed monthly price for Codex or Claude subscriptions that their own applications cannot call directly.

This gateway turns those CLI accounts into a governed HTTP API for the applications **you** run. Profiles are ordered, so you can put the subscription you already pay for first and fall back to an API-key model only when a target is unavailable, a task needs tooling the CLI cannot do, or you explicitly choose a model route. Budgets, per-key limits, per-profile usage and cost metrics, and prompt-cache passthrough keep the remaining API spend visible and bounded.

| Route | Billing | Best for |
| --- | --- | --- |
| **Subscription CLI** (Codex, Claude Code, Antigravity, custom) | The fixed plan you already pay for | Coding agents, repository work, long file-based tasks |
| **API-key model** (OpenAI, Anthropic, Gemini, OpenAI-compatible) | Per token or per request | Chat, embeddings, image generation, transcription, fallback |
| **Local / self-hosted** (Ollama, OpenAI-compatible) | Your own compute | Private endpoints and offline or fixed-cost workloads |

It is **not** a way to get free AI. Each subscription stays with its owner's accounts, is used only for applications that owner runs or authorises, and remains subject to the provider's terms. The gateway does not pool one subscription across unrelated users.

## What you get

- **One API** — `/v1/chat/completions`, `/v1/tasks`, `/v1/embeddings`, OpenAI-compatible image generation and transcription, sessions, files and artifacts.
- **Cost-aware routing** — ordered targets let you prefer subscription accounts you already pay for, fall back to API models, and see cost/usage per profile.
- **Accounts and routing** — pools of CLI/API accounts, ordered profile targets, cooldowns and fallback, per-account concurrency.
- **Application control** — keys, account allowlists, per-key minute limits, app in-flight caps, priority, monthly budgets and signed webhooks.
- **Isolation** — CLI tasks run in a hardened per-task container (read-only root, no capabilities, workspace mounts, artifact caps); the gateway is a static Go service.
- **Control plane** — a React console for accounts, sign-in, applications, keys, profiles, playground, activity, usage, sessions, logs and runtime configuration.
- **Extensibility** — a declarative custom CLI engine (input/output mapping, sessions, state, sign-in, tool events, interactive input) and an engine registry.
- **Stable app boundary** — apps own their adapters, prompts, schemas and workspaces; adding or changing an app is data/configuration, not a gateway code change.

## See it in action

<p align="center">
  <a href="docs/GETTING-STARTED.md">
    <img src="docs/assets/setup.gif" width="860" alt="Setup walkthrough: start the stack, connect Codex or Claude, create an app and key, add a profile, run a prompt" />
  </a>
</p>

<p align="center"><em>Start the stack → connect Codex or Claude → create an app, key and profile → run a prompt.</em></p>

## Screenshots

The dashboard is above; these are the working surfaces:

| Accounts | Playground |
| --- | --- |
| ![Accounts and account health](web/screenshots/accounts-dark.png) | ![Playground with chat, agent and media modes](web/screenshots/playground-dark.png) |
| **Activity** | **System and logs** |
| ![Request, task and media activity](web/screenshots/activity-dark.png) | ![Services, sessions, logs and runtime configuration](web/screenshots/system-dark.png) |

## What it is not

- **Not a RAG platform.** Applications own retrieval, chunking and vector storage; the gateway supplies embeddings and generation.
- **Not an orchestrator.** Workflows, tool execution and escalation stay in the application.
- **Not a model host.** Model engines use the optional Bifrost sidecar; CLI agents run the vendor's binary in a sandbox.
- **Not a knowledge base or answer cache.** Uploaded files are per-task input; prompt caching is provider passthrough, not an answer cache.
- **Not a multi-tenant SaaS.** One admin token, operator-created applications, and only accounts you may use.

## Quick start

Requirements: Docker Compose, `curl`, `openssl`.

```sh
./scripts/init-admin-token.sh
docker compose -f deploy/compose/compose.yaml up -d --build --wait
```

Open <http://localhost:8080/console/> and paste the token from
`deploy/compose/secrets/admin-token`. Then:

1. **Accounts** → connect a Codex/Claude subscription (or an API key).
2. **Applications** → create an app, issue a `gwk_...` key, allow the account.
3. **Profiles** → add a target for the account/model.
4. **Playground** → send a prompt.

The full walkthrough, API-only path, optional model stack and troubleshooting are in
[**Getting Started**](docs/GETTING-STARTED.md). Node.js is not required for the Compose build; it is only needed for local console development.

To use OpenAI/Anthropic/Gemini/Ollama/OpenAI-compatible chat and embeddings, start the optional model stack:

```sh
cd deploy/compose
docker compose -f compose.yaml -f models.yaml up -d --build --wait
```

See [MODELS.md](docs/MODELS.md).

## One stable gateway

The gateway is deliberately generic. Applications integrate through the versioned `/v1` API with an
app key and profile; their prompts, schemas, checkouts, adapters and deployment stay in their own
repositories.

Adding an app, or changing an app, should not require a gateway change. Gateway code changes are
reserved for generic capabilities, security, reliability and new engines/providers. See
[**App integration**](docs/APP-INTEGRATION.md).

## Documentation

| Document | What it covers |
| --- | --- |
| [Getting Started](docs/GETTING-STARTED.md) | Fresh clone to a working request, console and API paths, troubleshooting |
| [API](docs/API.md) | Endpoints, request/response shapes, errors, streaming, sessions, files, media |
| [Models](docs/MODELS.md) | Bifrost, API-key accounts, prompt caching, provider headers |
| [Custom CLI agents](docs/CUSTOM-ENGINES.md) | Command/output mapping, sign-in, health, sessions, files, interactive tasks |
| [Files](docs/FILES.md) | Uploads, task inputs, artifacts and retention |
| [Consumer guide](docs/CONSUMER-GUIDE.md) | Integrating an application: tasks, files, workspaces, sessions, errors, recovery |
| [Release operations](docs/RELEASE-OPERATIONS.md) | Migrations, deployment, rollback, monitoring |
| [Operations](docs/OPERATIONS.md) | Probes, logging, retention, admission, workspaces, webhooks, budgets |
| [Security](docs/SECURITY.md) | Sandbox, credentials, workspaces, webhooks, trust boundaries |
| [Runner](docs/RUNNER.md) | Task container lifecycle and images |
| [Reliability](docs/RELIABILITY.md) | Failure and recovery testing |
| [Agent execution implementation guide](docs/AGENT-EXECUTION-GUIDE.md) | Proposed generic task execution, sessions, files, provider routing, recovery and release gates |
| [Deployment test plan](docs/GATEWAY-DEPLOYMENT-TEST-PLAN.md) | A01–A15 release checks and [results sheet](docs/GATEWAY-TEST-RESULTS.csv) |
| [Development](docs/DEVELOPMENT.md) | Local build and test workflow |
| [Contributing](CONTRIBUTING.md) | Setup, required checks, where changes go |
| [Security policy](SECURITY.md) | Private vulnerability reporting, supported versions |
| [Trust boundaries](docs/TRUST-BOUNDARIES.md) | API-only vs CLI workloads, provider accounts, retention, external processing |
| [Templates](docs/TEMPLATES.md) | Versioned execution templates, parameters, rollback |
| [Document adapters](docs/DOCUMENT-ADAPTERS.md) | PDF text and spreadsheet preparation with source lineage |
| [Analysis runtime](docs/ANALYSIS-RUNTIME.md) | Opt-in pinned data-analysis image and reproducibility manifest |
| [Performance](docs/PERFORMANCE.md) | Pre-pull, startup and queue-wait metrics, why there is no warm pool |
| [Benchmarks](docs/BENCHMARKS.md) | Reproducible load and latency report, thresholds, what is and is not measured |
| [Examples](examples/) | Consumer-side workspace examples: evidence validator, reconciliation |
| [Evidence](docs/EVIDENCE.md) | Source and anchor verification, mounted vs observed vs cited |
| [Deployment modes](docs/DEPLOYMENT-MODES.md) | Zero-credential quickstart, `gw doctor`, CLI-only, model-only, mixed, offline, production |
| [Adapters](docs/ADAPTERS.md) | Provider adapter contract, extension checklist |
| [Compatibility](docs/COMPATIBILITY.md) | API versioning policy, breaking-change detection, deprecation, tested feature matrix |
| [Live transcription](docs/LIVE_TRANSCRIPTION.md) | Streaming transcription protocol (core only) |
| [Frontend](docs/FRONTEND.md) | Console structure and conventions |
| [Plugin architecture](docs/PLUGIN-ARCHITECTURE.md) | Engine registry and the phased extensibility plan |
| [DSH evaluation](docs/DSH-EVALUATION.md) | How DeepSeek Harness was evaluated |
| [App integration](docs/APP-INTEGRATION.md) | Stable boundary: how apps integrate and change without touching gateway code |
| [Robustness specs](docs/specs/README.md) | Frontend/backend specs for observability, audit, OpenAPI, HA, auth and follow-ups |
| [Safe Data Access Broker](docs/specs/11-DATA-ACCESS-BROKER.md) | Separate generic service for reviewed SQL, tenant policy and PHI masking for AI agents |

Run `./scripts/e2e.sh` for the end-to-end API flow (it starts and removes its own Compose stack). Run `go test ./...` for the backend; Docker/PostgreSQL-backed tests start their own containers.

## Operating it

Liveness (`/healthz`), readiness (`/readyz`), graceful shutdown, structured logging and retention are in [OPERATIONS.md](docs/OPERATIONS.md).

Licensed under the Apache License 2.0.
