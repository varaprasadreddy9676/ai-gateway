# Safe Data Access Broker (DAB)

Status: proposed. This is a **separate platform service**, not part of ai-gateway and not part of
Argus. It gives applications a safe, generic way to answer **reviewed questions** against databases
for AI agents — without giving agents SQL or raw patient data.

## 1. The problem

Apps need data for AI agents:

- “What is the sequence state for hospital X?”
- “Show the bill with this number.”
- “Are there sync errors for this module yesterday?”
- “Which settings changed recently?”

The unsafe options are:

- give the agent a database connection,
- let the model write SQL,
- let the agent query a masked view directly.

All three are too broad, hard to audit and easy to misuse.

The broker's contract is:

> **An application asks for a reviewed query template with validated parameters. The broker runs it
> read-only, enforces tenant/purpose policy, masks the result, and returns only the safe rows.**

Agents never see SQL, credentials, raw rows or patient identifiers.

## 2. Boundary

| Component | Responsibility |
| --- | --- |
| Application (Argus, support assistant, etc.) | Chooses a template, supplies parameters/tenant, builds the prompt |
| **Safe Data Access Broker** | Template registry, policy, read-only execution, masking/tokenization, audit |
| ai-gateway | Executes the AI task; receives only masked evidence; never accesses databases |
| Database | Read replica / read-only account; raw data never leaves the broker |

The broker does **not** call the gateway. The app calls the broker, then sends masked evidence to the
gateway with a task/profile appropriate to the data class.

## 3. Goals

- No arbitrary SQL from agents.
- One connector interface for MySQL, PostgreSQL and later SQL Server.
- Versioned, reviewed, parameterized query templates.
- Tenant and purpose enforcement.
- Column-level masking plus free-text PHI masking.
- Consistent pseudonyms via a local token vault.
- Read-only replicas, row/time limits and rate limits.
- Full audit of what was asked and what was returned, without storing raw data.
- A stable runtime API and an admin console that other teams can use.

## 4. Non-goals

- Letting an LLM author or execute SQL.
- A general BI tool.
- Writing to databases.
- Joining arbitrary tables at request time.
- Replacing the application's own domain logic.
- Returning raw rows to an AI agent.
- Becoming part of the gateway.

## 5. Architecture

```text
Application
   │  POST /v1/query-runs {template, version?, params, tenant, purpose}
   ▼
DAB API ── auth ── rate limit ── policy ── template validation
   │
   ├── template registry (Postgres metadata DB)
   ├── connector: MySQL / Postgres / SQL Server
   │       └── read replica, read-only account, timeout, row cap
   ├── masking/tokenization
   │       ├── column rules
   │       ├── pattern/entity masking for free text
   │       └── token vault (local, encrypted)
   └── audit/lineage
   ▼
Masked rows + column sensitivity metadata
```

The broker runs in its own trust boundary. It should not share the gateway's database or credentials.

## 6. Runtime API

### Authentication

Use a dedicated broker credential, separate from ai-gateway app keys:

```http
Authorization: Bearer dbk_...
```

Each caller is an application/principal with:

- allowed templates,
- allowed tenants,
- allowed purposes,
- rate limits,
- optional IP allowlist.

OIDC/SSO is for the admin console only. Do not use the gateway admin token.

### `GET /v1/query-templates`

Returns only templates the caller may use; no SQL.

```json
{
  "templates": [
    {
      "id": "billing.bill_by_number",
      "version": 3,
      "name": "Bill by number",
      "description": "Fetch one bill for a hospital and bill number.",
      "params": {
        "entity_rid": {"type": "string", "required": true},
        "bill_number": {"type": "string", "required": true}
      },
      "limits": {"max_rows": 1, "timeout_ms": 3000},
      "result_columns": [
        {"name": "bill_number", "sensitivity": "internal", "masked": false},
        {"name": "patient_name", "sensitivity": "phi", "masked": true}
      ]
    }
  ]
}
```

### `POST /v1/query-runs`

```json
{
  "template": "billing.bill_by_number",
  "version": 3,
  "tenant": "hospital-entity-rid",
  "purpose": "support",
  "params": {
    "bill_number": "B-12345"
  },
  "idempotency_key": "case-123:try-1"
}
```

Response:

```json
{
  "query_run_id": "qr_01...",
  "template": "billing.bill_by_number",
  "version": 3,
  "tenant": "hospital-entity-rid",
  "status": "succeeded",
  "columns": [
    {"name": "bill_number", "sensitivity": "internal", "masked": false},
    {"name": "patient_name", "sensitivity": "phi", "masked": true},
    {"name": "phone", "sensitivity": "phi", "masked": true}
  ],
  "rows": [
    {"bill_number": "B-12345", "patient_name": "PERSON_a91f2c", "phone": "[redacted]"}
  ],
  "row_count": 1,
  "truncated": false,
  "mask_version": "2026-12-01",
  "duration_ms": 12
}
```

Rules:

- `tenant` is mandatory for any template with a tenant column.
- `purpose` is one of `support`, `operations`, `analytics`, `debug`; the template must allow it.
- `version` is optional only if the caller is allowed to use `latest`; pin a version in production.
- `idempotency_key` is scoped to the caller; duplicate submissions return the same result or a safe
  conflict.
- Never return raw SQL, database errors with SQL text, connection strings or secrets.
- Row/byte caps: default 50 rows / 256 KB; template may lower, not raise.
- No streaming in v1; return a bounded JSON document.

### Errors

```json
{"error":{"type":"tenant_not_allowed","message":"This template is not available for the requested tenant.","details":{"query_run_id":"qr_..."}}}
```

Stable types:

```text
unauthorized forbidden template_not_found template_version_unavailable
invalid_params tenant_required tenant_not_allowed purpose_not_allowed
rate_limited row_limit_exceeded result_too_large query_timeout
connector_unavailable masking_failed internal
```

Never expose raw database error text to an application; log a safe code and request ID.

### `GET /v1/query-runs/{id}`

Returns status/metadata (no rows after completion unless the caller is the same and rows are
retained in memory). V1 may return the original masked response for a short TTL; define retention.

## 7. Query templates

A template is the **only** way to run SQL. It is authored by a developer, reviewed, tested and
versioned.

```yaml
id: billing.bill_by_number
name: Bill by number
description: Fetch one bill for a hospital and bill number.
source: billing-primary
dialect: mysql
sql: |
  SELECT b.bill_number, b.patient_name, b.phone, b.total_amount
  FROM bills b
  WHERE b.entity_rid = :entity_rid
    AND b.bill_number = :bill_number
  LIMIT 1
tenant_column: entity_rid
params:
  entity_rid: {type: string, required: true}
  bill_number: {type: string, required: true, max_length: 64}
limits:
  max_rows: 1
  max_bytes: 65536
  timeout_ms: 3000
purposes: [support]
columns:
  patient_name: {class: phi, mask: token, token_namespace: patient}
  phone: {class: phi, mask: redact}
  bill_number: {class: internal, mask: none}
  total_amount: {class: financial, mask: none}
tests:
  - name: one bill
    tenant: hospital-a
    params: {bill_number: B-1}
    expect_rows: 1
```

### Publication rules

- Only `SELECT` / `WITH` statements. No DML/DDL, multi-statement, `INTO OUTFILE`, `LOAD_FILE`,
  `SLEEP`, `BENCHMARK`, stored procedures, or dynamic SQL.
- Parameters are named placeholders; no string interpolation of identifiers or values.
- Parse the SQL AST at publish time; also verify the tenant column appears in a `WHERE`/`JOIN`
  predicate and cannot be bypassed.
- No `SELECT *`; explicit result columns.
- Limit rows/bytes/time; no unbounded `LIKE '%...%'` or expensive full-text scans without review.
- Version immutable. Any change creates a new version requiring approval.
- Template owner and reviewer are recorded; reviewers cannot approve their own high-risk template.

### Template tests

Every template has:

- golden tests against synthetic data (not production),
- tenant-isolation tests (tenant A cannot see B),
- empty/too-many-rows cases,
- explain/plan check on the target dialect,
- masking assertions (no raw PHI in the response).

## 8. Connectors

Interface:

```text
Connect(ctx, secret) error
Ping(ctx) error
Execute(ctx, template, params, limits) (Rows, error)
Explain(ctx, template, params) (Plan, error)
Close() error
```

Initial connectors:

1. **MySQL 5.5+** (Bugzilla first).
2. **PostgreSQL 13+**.
3. **SQL Server** later.

Connector requirements:

- Dedicated read-only account; prefer a read replica.
- No DDL/DML privileges; `SELECT` only on approved schemas/views.
- Network allowlist; TLS if supported.
- Connection pool per data source; bounded concurrency.
- Per-query timeout; cancel/`KILL QUERY` on timeout.
- No query text in error messages returned to callers.
- Health check and lag check for replicas.
- MySQL 5.5 has no statement timeout, so use context deadlines plus a cancellable connection and a
  strict row/time cap.

## 9. Masking and tokenization

Masking happens **inside the broker** before rows leave the process. There are three layers:

### 9.1 Column rules

Every selected column has a policy:

```text
none       return as-is (safe/internal)
redact     replace with [redacted]
partial    keep a safe prefix/suffix
hash       irreversible HMAC
token      consistent pseudonym via vault
```

Column rules are **required** for every result column. There is no “unknown” fallback.

### 9.2 Free-text masking

For text columns marked `text_sensitive`:

- patterns: phone, email, government IDs, patient IDs, addresses,
- local name/entity detection (Presidio/spaCy or a local model),
- configurable replacements: tokens or redaction.

This is best-effort and must be measured. It is not a substitute for column policy.

### 9.3 Tokenization vault

For consistent pseudonyms across a case:

```text
patient name -> PERSON_<tenant-scoped HMAC prefix>
patient id   -> PATIENT_<...>
```

- Tokens are deterministic per tenant and namespace.
- The vault maps token ↔ raw value, encrypted with a master key; only an authorized de-tokenization
  workflow may read it.
- Tokens preserve joins within the allowed data set.
- Never log raw values; tokenization failure fails the query, not returns raw data.

### 9.4 Masking evaluation

Maintain a labelled corpus of synthetic/approved rows. Measure:

- PHI leak rate per column and free text,
- token collision/re-identification risk,
- whether safe values remain useful for the task.

Set an accepted miss rate with the privacy owner before production.

## 10. Policy

Policy inputs:

```text
caller app, template, template version, tenant, purpose,
data class of result, environment, time
```

Rules:

- Default deny.
- A caller can use only explicitly allowed templates.
- Tenant scope is enforced in SQL and at the broker; the app cannot switch tenant via params.
- Purpose must be allowed by the template and caller.
- Result rows are limited by policy even if the template asks for more.
- Production data cannot be returned to a caller whose policy requires local-only handling.
- All denials are audited.

Data classes returned:

```text
public, internal, financial, sensitive, phi
```

The application chooses the gateway profile based on the highest class; the broker only returns
masked data.

## 11. Metadata schema (Postgres)

```sql
data_sources(
  id, name, dialect, host, port, database_name, tls_mode,
  secret_ref, read_only bool, replica bool, status, created_at, updated_at
)

query_templates(
  id, name, description, owner, source_id, created_at, updated_at
)

query_template_versions(
  id, template_id, version, sql, params_schema jsonb, tenant_column,
  purposes text[], limits jsonb, columns jsonb, mask_version,
  status, created_by, approved_by, approved_at, created_at
)

query_template_tests(
  id, template_version_id, name, tenant, params jsonb, expected jsonb
)

data_access_policies(
  id, caller_id, template_id, tenant_scope text[], purposes text[],
  data_class, enabled, created_at
)

query_runs(
  id, caller_id, template_version_id, tenant_token, purpose,
  params_hash, status, row_count, truncated, bytes, duration_ms,
  mask_version, error_type, created_at
)

masking_rules(
  id, namespace, class, strategy, config jsonb, version, active
)

token_vault(
  token, namespace, tenant_token, encrypted_value, key_version, created_at
)

connector_health(
  source_id, checked_at, ok, lag_seconds, detail
)
```

Do not store result rows in Postgres. Store only metadata and a result hash/row count. If a short
result cache is needed, keep it in memory/Redis with a TTL and the same masking rules.

## 12. Admin API and console

Admin auth: OIDC/SSO with roles `viewer`, `template-author`, `approver`, `admin`. Separate from
runtime broker keys.

### Admin API

```text
GET/POST/PUT /admin/v1/data-sources
POST /admin/v1/data-sources/{id}/test
GET/POST/PUT /admin/v1/query-templates
POST /admin/v1/query-templates/{id}/validate
POST /admin/v1/query-templates/{id}/versions/{version}/test
POST /admin/v1/query-templates/{id}/versions/{version}/approve
GET /admin/v1/query-runs
GET /admin/v1/query-runs/{id}
GET/PUT /admin/v1/policies
GET/PUT /admin/v1/masking-rules
GET /admin/v1/connector-health
```

### Console screens

**Data sources**

- List: name, dialect, host/database, read-only/replica, health, lag.
- Detail: connection test, secret rotation, allowed schemas, connector version.
- No password display after creation.

**Query templates**

- List with owner, status, latest version, last test, allowed purposes.
- Editor: SQL with named params, parameter schema, tenant column, limits, column policies.
- “Validate” shows AST/security errors before save.
- “Test” uses synthetic fixtures or a staging source, never production by default.
- Publish/approve with diff against the previous version; version history.
- Copy/disable; no editing an approved version in place.

**Policies**

- Caller → template → tenant/purpose/data class; toggle; audit.

**Masking**

- Rules by namespace/class; preview on a synthetic sample; token vault health.
- Warning banner: “masking is best-effort for free text; column rules are authoritative.”

**Runs**

- Time, caller, template/version, tenant token, purpose, status, rows, bytes, duration, mask version.
- Detail: parameters hash, policy decision, connector timing, error code.
- No row contents in the admin UI by default. A separate privileged, audited de-tokenization flow if
  ever needed.

**Health**

- Connector up/down, replica lag, query error rate, p95 latency, timeouts, rate-limited requests.

### Frontend states

- Loading skeletons, empty states, inline validation, permission-denied page.
- Editor warns when required columns have no mask rule.
- Test results show masked output and “would mask” indicators; never show raw production rows.

## 13. Security requirements

- Separate service, network and database; no shared credentials with ai-gateway.
- Read-only DB users; least privilege; replica preferred.
- Secrets encrypted at rest and never returned by APIs.
- SQL templates reviewed and AST-checked; no agent-authored SQL.
- Parameterized queries only; no dynamic table/column names from params.
- Tenant filter mandatory and verified.
- Row/byte/time/concurrency limits; rate limit per caller/template.
- No raw rows/PHI in logs, traces, metrics, errors or admin UI.
- Audit every run and policy denial.
- Token vault access audited; de-tokenization requires a separate privileged role.
- SSRF/network restrictions for connectors; no arbitrary host from request.
- Treat DB error text as sensitive; map to safe codes.
- Prompt injection is not an SQL path here: the agent only chooses allowed template IDs.

## 14. Tests

- Unit: template parser, tenant extraction, parameter validation, mask rules, token determinism.
- Integration: MySQL/Postgres containers with synthetic data.
- Security: `UNION`, comments, multi-statements, `INTO OUTFILE`, `LOAD_FILE`, `SLEEP`,
  tenant-switch attempts, SQL injection in params, wildcard scans, oversized results.
- Policy: caller/template/tenant/purpose matrix; default deny.
- Masking: raw PHI patterns never appear in responses; free-text misses measured.
- Connector: timeout, cancellation, replica lag, connection drop.
- Load: concurrent query runs; rate limits; memory bounds.
- UI: validate/test/publish/approve, masked previews, permission states.
- End-to-end: app calls broker → masked rows → gateway task uses them (no direct DB).

## 15. Deployment

Recommended:

- Go service with `database/sql` connectors, Postgres metadata, React admin console (or reuse the
  existing console stack in a separate app).
- Separate Compose project; Postgres metadata DB; read-only network path to data sources.
- Secrets from files/Docker secrets or a KMS-backed store.
- `/healthz`, `/readyz`, `/metrics` (separate listener), structured logs with request/run IDs.
- Migrations forward-only.
- Default disabled until a template is approved.

## 16. Build phases

### Phase 1 — the usable core

- Postgres metadata schema.
- MySQL connector (Bugzilla).
- Template YAML/JSON registry + validation.
- Runtime `GET templates`, `POST query-runs`.
- Column masking + patterns; token vault.
- Audit and query-run records.
- Admin API/CLI for templates; minimal UI optional.

### Phase 2 — safe operations

- Admin console (sources/templates/policies/runs/health).
- Approvals/version diff.
- PostgreSQL connector.
- Masking evaluation harness.
- Rate limits, connector health, metrics.

### Phase 3 — scale

- SQL Server connector.
- Caching (masked, TTL, tenant-scoped).
- More granular policies and data classes.
- De-tokenization workflow with dual approval.
- SDKs for apps.

## 17. Acceptance criteria

- An app can list allowed templates without seeing SQL.
- An app can execute a template with tenant/params/purpose and receive masked rows.
- No API enables arbitrary SQL from an agent or app.
- Tenant A cannot retrieve tenant B rows through params, template or policy.
- Raw PHI never appears in responses, logs, audit or metrics.
- Every run is auditable with template version and mask version.
- A new database connector can be added without changing the runtime API.
- The gateway is untouched; apps pass masked results to it.

## 18. Decisions needed

1. Go service vs a library inside an app for phase 1.
2. Separate admin console vs embed in an existing platform console.
3. Broker credentials: dedicated keys now, OAuth2 client credentials later.
4. Token vault key management (local KMS/file secret; rotation policy).
5. Result retention (none by default; short TTL cache?).
6. Read replicas and network paths for each database.
7. Tenant mapping (`entity_rid`) source and ownership.
8. First approved query templates and their reviewers.
9. Accepted masking miss rate and privacy sign-off.
