# ai-gateway (working name)

A self-hosted gateway that lets any application use AI models and CLI agents (Codex, Claude Code, Antigravity) through one API, without knowing which engine, account or provider runs the request.

**Status: alpha.** It runs real tasks end to end and passes its test, reliability and security-review checks, but expect rough edges. See [docs/PLAN.md](docs/PLAN.md).

What has been tested against the real thing: Codex and Claude Code accounts signed in through their official flows, tasks with uploaded files and artifacts, sessions, routing and fallback, and a crash and restart suite (`scripts/reliability.sh`). Not yet tested with live accounts: Antigravity (agy) and the API-provider engines (OpenAI, Anthropic, Gemini through Bifrost); those are covered by mocks and local models only. There is no multi-user login for the admin console yet: one admin token.

**Use only accounts you own or are authorised to use.** The gateway signs in through each vendor's official CLI and never asks for or stores your account password. Subscription sign-in state stays in the CLI's own files inside a per-account volume, and each run receives a temporary copy inside its sandbox; model-engine API keys are stored encrypted with the master key. See [docs/SECURITY.md](docs/SECURITY.md). Check your plan's terms before running automated or shared workloads on a subscription, and do not pool one subscription across unrelated users.

Report security problems privately through GitHub's "Report a vulnerability" on this repository.

## Quick start

Requirements: Docker Compose, `curl`, `jq`, and OpenSSL.

From the repository root, build the embedded admin console, initialize the local admin token and start PostgreSQL and the gateway:

```sh
make web
./scripts/init-admin-token.sh
docker compose -f deploy/compose/compose.yaml up -d --build --wait
```

The init script creates `deploy/compose/secrets/admin-token` and a base64-encoded 32-byte
`deploy/compose/secrets/master-key`, with mode `0644` inside a mode `0700` directory. Compose exposes these files only
to the services that need them. The key encrypts account API credentials; back it up securely because losing it makes
those credentials unreadable. `gw-worker`
alone receives the Docker socket, while `gw` does not. See [docs/SECURITY.md](docs/SECURITY.md). The API listens at
`http://localhost:8080`.

Build the admin console with `make web` (requires Node.js 22.12 or newer and npm). Then open
[`http://localhost:8080/console/`](http://localhost:8080/console/) and sign in with the admin token. The console keeps
that token in the browser tab's `sessionStorage` and sends it as a Bearer token to admin routes. Key values created
for applications are shown once; copy and store them securely when they are issued.

Use the token to create an account, an application and an application key, then grant the app its permitted accounts
and create a profile with ordered targets. The key value is returned once at creation:

```sh
ADMIN_TOKEN=$(cat deploy/compose/secrets/admin-token)
curl -sS -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"local-codex","engine":"codex","auth_method":"subscription"}' \
  http://localhost:8080/admin/v1/accounts
```

Applications can continue a CLI conversation with a session. Create it with a profile, then send its ID with each
task; `GET` returns its pinned engine/account and `DELETE` schedules the session volume for removal by the worker.
Sessions are private to the application key that created them.

```sh
curl -sS -H "Authorization: Bearer $APP_KEY" -H 'Content-Type: application/json' \
  -d '{"profile":"chat-fast"}' http://localhost:8080/v1/sessions

curl -sS -H "Authorization: Bearer $APP_KEY" -H 'Content-Type: application/json' \
  -d '{"profile":"chat-fast","session_id":"SESSION_ID","input":{"instructions":"Continue our discussion"}}' \
  http://localhost:8080/v1/tasks
```

`/v1/chat/completions` also accepts `X-Session-Id` or the `user` field as the session ID. Idle sessions are removed
after seven days by the worker; set `GW_SESSION_RETENTION` to a Go duration such as `336h` to change this. Requested
deletions are picked up on the worker's five-second cleanup loop.

Run `./scripts/e2e.sh` for the end-to-end API flow. It starts the compose stack and removes its containers and
database volume on exit.

## Operating it

Liveness (`/healthz`) and readiness (`/readyz`) probes, graceful shutdown, structured logging and history
retention are documented in [docs/OPERATIONS.md](docs/OPERATIONS.md).

Licensed under the Apache License 2.0.
