# Plan

A self-hosted gateway that lets any application use AI models and CLI agents without knowing which engine, account or provider runs the request. "ai-gateway" is a working name.

## Principles
- **Smallest robust thing.** Add features when a real need shows up.
- **CLI-based and API-based execution are equal.** Neither is required for the other, and an install with only CLI subscriptions is fully usable, with no API key.
- **Official authentication only:** official login flows and unmodified CLIs. No token extraction and no subscription pooling.
- **Cost:** use already-paid subscription capacity for work it can do, and reserve API-key models for model-only capabilities and fallback. Do not claim "free" AI or hide provider terms.
- **Independent of any consuming application.**

## Non-goals
- Owning retrieval, vector storage or RAG pipelines: the application does retrieval and calls the gateway for embeddings and generation.
- Orchestrating multi-step workflows or executing application tools; the gateway runs one call and returns tool calls to the caller.
- Hosting models or bundling inference; Bifrost and the vendor CLIs are the execution technologies.
- Multi-tenant identity or billing: one operator, one admin token, applications created by the operator.
- Answer caching, compression, moderation, guardrails or evals. Provider prompt-cache passthrough is supported; the gateway does not own an answer cache.
- Pooling one subscription across unrelated users; each account is for its owner's own use.

## Core ideas
- **Engine:** an execution technology registered in the engine catalog: CLI agents (`codex`, `claude_code`, `agy`, `custom`) and model engines (`openai`, `anthropic`, `gemini`, `ollama`, `openai_compatible`) through Bifrost. The registry is the single source of truth for names, kinds, capabilities and config schemas.
- **Account:** one configured identity for an engine, with any number of accounts per engine. Each has its own isolated authentication state, concurrency limit, health, expiry and cooldown.
- **Application:** holds gateway API keys and a list of **allowed accounts**. Its requests only ever run on those accounts.
- **Profile:** what applications ask for (for example `chat-fast` or `code-review`). It holds an ordered list of targets, where a target is an engine + model, optionally one specific account. A profile can mix model and agent targets, so applications never know which engine ran.
- **Task:** one execution. It can be synchronous (`?wait=`) or asynchronous, with events, cancellation, files and a session.
- **Session:** continues a conversation, always on the same engine and account.

## Authentication by engine (to validate during development)

| Engine | Methods | Notes |
|---|---|---|
| `codex` | ChatGPT sign-in through the official device-code login (`codex login --device-auth`); API key | One `CODEX_HOME` per account. OpenAI recommends API keys for automation. |
| `claude_code` | Subscription sign-in through the official login, or `claude setup-token` (`CLAUDE_CODE_OAUTH_TOKEN`); API key; Bedrock / Vertex / Foundry | One `CLAUDE_CONFIG_DIR` per account. Anthropic's terms keep subscription use to the account owner's own ordinary use, and forbid routing other people's requests through plan credentials. |
| `agy` | Google sign-in (headless device flow); Gemini API key; custom endpoint through `GOOGLE_GEMINI_BASE_URL` | Per Google's Antigravity docs (validate in the agent increment). |
| API engines | API key; cloud IAM; none for local endpoints | Through Bifrost; optional for CLI-only installs. |

**OpenAI "Sign in with ChatGPT"** for open-source apps is a limited trial where each user pays with their own Plus or Pro plan, for the Responses API only. It's worth adding later as a way for an app user to bring their own plan. It isn't part of the first release.

**Permitted use, stated in the docs and console:** each account is used by its owner, or by applications the owner runs for themselves. Mapping applications to accounts is how an operator keeps each client on that client's own accounts. The gateway never pools one subscription across unrelated users.

## Current capabilities beyond the original increments

- custom CLI engine (declarative command/output/events, sign-in, health, version, files, interactive input);
- image generation and transcription for OpenAI-compatible accounts;
- profiles with execution policy, sessions with pinned workspaces, budgets and per-key rate limits;
- structured task events, per-profile metrics, persisted logs with SSE, engine catalog API;
- provider-level custom headers and CLI API-key env injection.

The increments below are the historical build order, not the current task list.

## Development order (CLI first)
1. **Increment 1, core with agents:**
   - Go service and PostgreSQL;
   - accounts for `codex`, `claude_code` and `agy`;
   - applications, keys and allowed accounts; profiles;
   - tasks (sync and async) on a Docker runner, with a usage log;
   - `/v1/chat/completions` served by agent targets;
   - fake CLIs for tests;
   - Docker Compose without Bifrost.
2. **Increment 2, real accounts:**
   - official login flows run inside each account's state volume, with health, expiry and reconnect;
   - sessions; cancellation, cleanup and recovery;
   - an egress allowlist for sign-in mode;
   - concurrency per account;
   - manual tests with real subscriptions.
3. **Increment 3, model engines:**
   - Bifrost as an optional Compose profile;
   - API-key accounts, Ollama and the mock provider;
   - embeddings; images and transcription for OpenAI-compatible accounts;
   - profiles mixing model and agent targets;
   - API-key mode for the CLIs through the gateway.
4. **Increment 4, files and console:** files and artifacts; the admin console and playground; usage pages.
5. **Increment 5, release:** docs, OpenAPI examples, a security pass, release images, the decision to make the repository public.

**No paid API credits.** Validation uses your existing subscriptions, Ollama and the mock provider.

## Status
- **Repository:** public on GitHub, on a personal account.
- **Licence:** Apache-2.0.
- **Name:** to be decided.
- **Going public:** done; the repository is public.
