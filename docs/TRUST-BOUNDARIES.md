# Deployment trust boundaries

This page states what the gateway does and does not protect. The runner hardening details are in [SECURITY.md](SECURITY.md).

## Two kinds of workload

**API-only (model) workloads.** The gateway calls an HTTP model provider with a key you configured (`openai`, `openai_compatible`, or a Bifrost-managed account). Prompts and responses go to that provider; the gateway itself stores metadata and, only if an application's retention policy allows, task payloads. Trust required: the provider, the gateway operator, and anyone holding an application key for that application.

**CLI (agent) workloads.** A vendor CLI (Codex, Claude Code, and similar) runs in a short-lived hardened container with the account's sign-in files copied in. Prompts, input files and the account's tokens are present inside that container. Trust required: the Docker host and the worker (Docker socket access is host-level), the vendor, and the operator. A malicious prompt can try to make the agent read the sign-in copy and send it to a public endpoint, because provider egress is public by design. Only give an application access to accounts you trust it with, and treat untrusted task input accordingly. The private-network egress guard does not stop public exfiltration.

## Provider account prerequisites

- Subscription accounts are for their owner's own use. Do not pool them or route unrelated users through them; check the vendor's terms.
- API keys are stored encrypted with the master key. Losing the master key makes them unreadable; back it up separately from the database.
- Each account's allowed applications are explicit. An application only reaches accounts you attached to it.

## Data retention and external processing

- Task input, result, error text, events and traced bodies are cleared by the retention policy (`payload_retention_seconds` per application, capped by `GW_PAYLOAD_RETENTION_MAX`). Content tracing is off unless `GW_TRACE_BODIES` is set.
- Uploaded files expire (`GW_FILE_RETENTION`). Batch payloads expire (`GW_BATCH_RETENTION_SECONDS`). Cached responses expire per application (`response_cache_ttl_seconds`, off by default).
- Anything sent to a provider is processed by that provider under its own terms; the gateway cannot recall it. Provider-side retention is outside this project's control.
- Uploaded files, sessions, logs and database backups are not all covered by the payload retention policy; see the notes in [SECURITY.md](SECURITY.md).

## What the gateway does not do

It does not authenticate your end users, enforce your document permissions, or decide what users may ask. Applications own those decisions and pass only what the model should see. It is not a multi-tenant boundary between mutually hostile operators: all workers share a Docker host.
