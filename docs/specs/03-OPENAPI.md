# 3. Complete OpenAPI and generated clients

Status: proposed. Priority: first delivery.

## Goal

The OpenAPI file is the source of truth for every public/admin operation, so apps can integrate and
generate clients without reading Go handlers. No app-specific code enters the gateway.

## Current gap

`docs/API.md` notes that probes and webhook configuration are not in the spec, and several later
operations are documented only in prose. Hand-written console types duplicate response shapes.

## Backend

### Coverage

`api/openapi.yaml` (OpenAPI 3.1) must describe:

- `/healthz`, `/readyz` (unauthenticated; health/readiness response schemas).
- All `/v1/*` operations: tasks, events SSE, input, artifacts, sessions, files, chat, embeddings,
  images, audio, models.
- All `/admin/v1/*` operations, including accounts/login/credentials/models, applications/keys/
  webhooks/accounts, profiles, usage, requests, sessions, tasks, activity, overview, system, logs,
  engines, audit, observability.
- Every request/response schema, enum, error envelope and status code.
- Security: `AppKey` bearer for `/v1`, `AdminToken` bearer for `/admin/v1`. Probes have no security.
- Headers: `X-Request-ID` response, `Idempotency-Key` on task submission, `Retry-After` on 429/503,
  `Last-Event-ID` on SSE.
- Pagination and filters as implemented.

### Naming and schemas

Use component schemas, no inline anonymous objects in operations:

```text
Error, Health, Readiness
Task, TaskInput, TaskResult, TaskEvent, TaskTrace
Session, File, Artifact, Model
Application, AppKey, Account, AccountModel, Profile, ProfileTarget
UsageSummary, RequestRow, ObservabilitySummary, AuditEntry
```

Rules:

- `additionalProperties: false` for response objects the console relies on; use explicit nullable
  fields rather than omitting required keys.
- `format: date-time` for timestamps; integer cents/micro-dollars for money rather than floats where
  possible; otherwise document precision.
- Mark secret fields `writeOnly: true` and never include them in responses.
- Document error `type` values in a `description` table; add `examples`.
- Keep `/v1` additive. A breaking change requires a new version path and a migration note.

### CI

- Lint with Redocly (`redocly lint api/openapi.yaml`) or Spectral; fail on errors.
- Validate every example against its schema.
- Route coverage test: enumerate chi routes from the router and assert each appears in the spec
  (except `/console/*`), and vice versa. This prevents drift.
- Generate clients in CI and fail if generated output differs from committed output.

### Generated clients

- TypeScript: `openapi-typescript` for types plus `openapi-fetch` (or Orval) for a typed client.
  Output `web/src/api/generated/` with a generated header; do not edit by hand.
- Go (optional but useful for gateway-side contract tests): `oapi-codegen` types/client.
- A small hand-written wrapper may add auth, request IDs, retries and error normalization, but response
  types must come from generated code.
- Generated code is committed; CI checks it is current.

### Contract tests

- Start the gateway test server, call every documented operation with minimal valid input, assert the
  status/schema.
- Assert undocumented routes return 404 and documented routes are not missing.
- SSE is validated with a bounded stream parser.

## Frontend

- Replace hand-written admin response interfaces with generated types where practical.
  Existing TanStack Query hooks can keep their function signatures but use `components['schemas'][...]`.
- Add a `web/src/api/client.ts` typed wrapper using `openapi-fetch`:
  - base URL `/`,
  - `Authorization` from the console session/token mechanism,
  - parses `{error}` into a typed `ApiError`,
  - adds `X-Request-ID` display support.
- Do not expose app keys or admin tokens to browser storage beyond the existing console auth design.
- A `pnpm run api:check` script validates generated code is current; `pnpm run api:generate` regenerates.

## Deliverables

```text
api/openapi.yaml                    complete spec
web/src/api/generated/              generated TS types/client
web/src/api/client.ts               typed wrapper/error normalization
scripts/openapi-check.sh            lint + route coverage + generation check
docs/API.md                         updated; remove "not yet in spec" caveat
```

## Tests

- Spec lint passes.
- Route coverage: chi routes == documented paths.
- Examples validate.
- Generated client compiles and is current.
- A representative `POST /v1/tasks` + poll + cancel flow uses only documented schemas.
- Admin audit/observability endpoints are in the spec once implemented.

## Rollout

1. Freeze the route list and generate a coverage report.
2. Fill schemas operation-by-operation, starting with `/v1` tasks/chat/models.
3. Add admin endpoints.
4. Generate the TS client and migrate console calls incrementally.
5. Turn on CI checks.

## Non-goals

- Generating the React UI.
- Describing internal worker/River tables.
- Publishing an SDK before the spec is stable.
