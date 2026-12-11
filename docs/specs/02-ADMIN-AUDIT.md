# 2. Admin audit log

Status: proposed. Priority: first delivery.

## Goal

Every operator mutation is attributable and reviewable: who changed which account/application/key/
profile/budget/webhook, when, from where, with what before/after state — without ever storing secrets.
Reads are not audited by default; failed admin authentication attempts are.

The `/v1` application API is unchanged.

## Backend

### Schema

Forward-only migration:

```sql
CREATE TABLE admin_audit (
  id            bigserial PRIMARY KEY,
  at            timestamptz NOT NULL DEFAULT now(),
  actor         text NOT NULL,              -- 'admin' now; operator id/subject after SSO
  request_id    text NOT NULL,
  ip            text NOT NULL DEFAULT '',
  user_agent    text NOT NULL DEFAULT '',
  action        text NOT NULL,              -- stable enum-like string, e.g. account.create
  resource_type text NOT NULL,              -- account | application | app_key | profile | webhook | budget | settings
  resource_id   text NOT NULL DEFAULT '',
  app_id        text NOT NULL DEFAULT '',   -- when the resource belongs to an application
  status        text NOT NULL,              -- success | failure
  error_type    text NOT NULL DEFAULT '',   -- on failure only
  summary       text NOT NULL,              -- short human sentence, no secrets
  before        jsonb,                      -- redacted snapshot, null for create
  after         jsonb                       -- redacted snapshot, null for delete
);
CREATE INDEX admin_audit_at_idx ON admin_audit (at DESC, id DESC);
CREATE INDEX admin_audit_resource_idx ON admin_audit (resource_type, resource_id, at DESC);
CREATE INDEX admin_audit_app_idx ON admin_audit (app_id, at DESC);
```

Rules:

- Append-only: no UPDATE/DELETE from application code. Retention via a scheduled delete older than
  `GW_AUDIT_RETENTION_DAYS` (default 365; `0` keeps forever).
- Write in the same transaction as the mutation for create/update/delete. If the audit insert fails,
  the mutation fails with `500 audit_failed`; a successful change must not exist without an audit row.
- Login start/cancel, key issue/revoke and credentials changes also audit. Never store the key/token/
  credential value in `before`/`after`.
- Failed admin auth: insert `status='failure', action='admin.auth', error_type='unauthorized'` without
  the supplied token. Rate-limit these inserts to one per request, not per header.
- Redaction uses an allowlist for persisted fields. For example an application snapshot keeps
  `name,disabled,max_inflight,priority,budget_usd,budget_alert_pct,webhook_url` but not signing
  secrets; an account snapshot keeps `name,engine,auth_method,health` but not credentials.

### Actions

```text
admin.auth
account.create account.update account.delete account.login.start account.login.cancel
account.test account.credentials.set account.credentials.delete
application.create application.update application.delete
app_key.create app_key.update app_key.revoke
profile.create profile.update profile.delete
application.accounts.update
application.webhook.set application.webhook.delete
budget.update settings.update
```

### API

#### `GET /admin/v1/audit`

Query params: `limit` (1–200, default 50), `cursor`, `actor`, `action`, `resource_type`,
`resource_id`, `app_id`, `status`, `from`, `to`.

```json
{
  "items": [
    {
      "id": 1042,
      "at": "2026-12-11T10:00:00Z",
      "actor": "admin",
      "request_id": "7f...",
      "ip": "127.0.0.1",
      "action": "profile.update",
      "resource_type": "profile",
      "resource_id": "prof_...",
      "app_id": "",
      "status": "success",
      "summary": "Updated profile argus-review",
      "before": { "timeout_s": 600, "targets": [] },
      "after":  { "timeout_s": 900, "targets": [] }
    }
  ],
  "next_cursor": "1041"
}
```

- Cursor is opaque but stable; `next_cursor=null` at the end.
- `before`/`after` are already redacted and may be omitted with `include=summary`.
- Max two `jsonb` objects per row; truncate large arrays with `{ "truncated": true, "count": n }`.
- Invalid filters return `400 invalid_filter`; unknown actor/action returns an empty page, not 404.

#### `GET /admin/v1/audit/{id}`

Returns one entry or `404 not_found`.

### Request context

The admin middleware already attaches request ID. Add a small audit context with actor (`admin`),
remote IP (respect trusted proxy config; do not blindly trust `X-Forwarded-For`), user agent and the
current transaction helper. Audit failure must roll back the mutation; the HTTP error is
`500 audit_failed`.

### Config

| Env | Default | Meaning |
| --- | --- | --- |
| `GW_AUDIT_RETENTION_DAYS` | `365` | `0` keeps forever. |
| `GW_TRUSTED_PROXY_CIDRS` | empty | Only then trust forwarded client IPs. |

## Frontend

### Navigation

Add **Audit** to the System tabs: `/system?tab=audit`. Admin-only.

### Screen

```text
┌ Audit log ───────────────────────────────────────────────────────────────┐
│ [Search action/resource] [Actor] [Status] [From] [To]        Export CSV   │
│ Time             Actor   Action             Resource       Status  Request│
│ 10:00:00         admin   profile.update     argus-review   ok      7f...  │
│ 09:58:12         admin   app_key.revoke     gwk_149...     ok      ...    │
└──────────────────────────────────────────────────────────────────────────┘
```

- Table columns: time, actor, action, resource type/id, app name if `app_id`, status, request ID.
- Row click opens a right-side sheet:
  - Summary, timestamp, actor, IP, user agent, request ID, action.
  - Before/after JSON in a two-column diff or pretty-printed panels; redaction notice.
  - Copy request ID; link to Logs filtered by request ID.
- Filters are URL-backed (`?tab=audit&action=...&status=...`) so a link is shareable.
- Infinite scroll or "Load more" with cursor; preserve scroll on open/close.
- Empty state: "No admin changes in this range." Error: retry with request ID.
- No secrets: the API guarantees redaction; the UI must not reconstruct hidden values.

### Components

- `AuditPanel.tsx` under `web/src/pages/system/`.
- `AuditDetailSheet.tsx`.
- Reuse the existing table/sheet/code-block primitives.
- Status badge: success green, failure red.
- Action labels: humanize (`account.create` → "Account created"), resource names where available.

## Tests

Backend:

- Each audited mutation writes exactly one row in the same transaction.
- Audit failure rolls back the mutation.
- Redaction: credentials/keys/signing secrets never appear in `before`/`after` or errors.
- Failed auth writes a failure entry without the token.
- Pagination/filter/from/to boundaries; retention.
- OpenAPI and docs updated.

Frontend:

- Filters update query params and fetch.
- Cursor pagination appends and preserves order.
- Detail sheet renders before/after and handles null.
- Empty/error/loading; keyboard and mobile.

## Rollout

1. Migration + audit writer for account/application/key/profile mutations.
2. Audit API.
3. Console tab.
4. Extend coverage to webhooks/budgets/settings; turn on retention.

## Non-goals

- Per-field immutable event sourcing.
- Storing request/response bodies.
- Auditing normal `/v1` reads.
