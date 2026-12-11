# Gateway robustness specifications

Status: proposed. These specifications are implementation-ready and intentionally **generic**: no
application names, prompts, provider credentials or app-specific paths belong in the gateway.

## Priority

| # | Spec | Backend | Frontend |
| --- | --- | --- | --- |
| 1 | [Observability](01-OBSERVABILITY.md) | Prometheus, tracing, admin aggregates | System → Observability |
| 2 | [Admin audit](02-ADMIN-AUDIT.md) | Append-only audit, query API | System → Audit |
| 3 | [OpenAPI and clients](03-OPENAPI.md) | Complete spec, contract tests, generated clients | Generated admin/types |
| 4 | [HA workers](04-HA-WORKERS.md) | Leases, leader election, safe recovery | System → Services |
| 5 | [Admin auth and roles](ADMIN-AUTH.md) | OIDC, roles, break-glass token | Login, guards, user menu |
| 6 | [Usage and cost](05-USAGE-COST.md) | Normalize CLI/API usage and cost basis | Activity/usage |
| 7 | [Workspace access](06-WORKSPACE-ACCESS.md) | Generic app/runner identity policy | App settings |
| 8 | [Engine capabilities](07-ENGINE-CAPABILITIES.md) | Capability metadata and target checks | Account/profile badges |
| 9 | [Webhook reliability](08-WEBHOOK-RELIABILITY.md) | Delivery ledger, retries, DLQ | App webhook tab |
| 10 | [Load and chaos](09-LOAD-CHAOS.md) | Repeatable load/chaos suite | None |
| 11 | [Safe Data Access Broker](11-DATA-ACCESS-BROKER.md) | Generic reviewed-query + masking broker for AI agents | Data sources/templates/runs |

Items 1–4 are the recommended first delivery. Items 5–9 are ordered follow-ups and may be built
independently, but they must not change the `/v1` contract without a version decision.

## Shared conventions

- **Compatibility:** `/v1` is additive. Breaking request/result changes require `/v2` or a documented
  migration. Admin additions should be additive where possible.
- **Auth:** `/v1` uses application keys (`gwk_...`); `/admin/v1` uses the admin token until SSO/RBAC
  lands. Metrics must never be exposed on the public listener by default.
- **Errors:** every JSON error is `{ "error": { "type": string, "message": string, "details"?: object } }`.
  Use stable `type` values; do not put secrets, prompts or full provider bodies in messages.
- **Timestamps:** RFC 3339 UTC in APIs and the database; the console renders in the browser's zone.
- **Pagination:** cursor pagination for audit/activity-style lists; `limit` default 50, max 200.
- **Idempotency:** task submission accepts `Idempotency-Key`; retries must be safe.
- **Secrets:** never return stored account credentials, application keys after creation, admin tokens,
  or webhook signing secrets. Redact before persistence and before rendering.
- **Migrations:** forward-only, additive, with indexes; no destructive column drops in the same release.
- **Definition of done:** unit + API tests, a migration, OpenAPI, console states, docs, and at least one
  failure-mode test. The `/v1` tests must not require live provider accounts.
