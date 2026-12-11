# 5. Usage and cost accounting

Status: proposed. Priority: follow-up.

## Goal

Every task/request exposes a consistent usage record: reported or estimated tokens, cost basis,
provider/account, and how the number was obtained. Budgets and per-app dashboards work for CLI
subscription tasks as well as API-key models.

The `/v1` result shape is unchanged; usage is additive in admin APIs and task detail.

## Backend

### Model

Add to the task/request usage read model (or a `usage_records` table keyed by request/task):

```text
app_id, profile, engine, account_id, model
input_tokens, output_tokens, cached_input_tokens, reasoning_tokens
cost_micros bigint          -- USD × 1,000,000; null when unknown
cost_basis text             -- provider_reported | computed | subscription | unknown
usage_source text           -- provider_event | cli_event | estimate | none
reported_at
```

Rules:

- API providers: prefer provider-reported usage; compute cost from a versioned price table
  (`model_prices`, effective_from). Never hardcode prices in handlers.
- CLI subscriptions: Codex/Claude JSON events may include usage; parse and store when present. When
  absent, set `cost_basis='subscription'`, `cost_micros=null` (do not pretend it is free) and record
  duration/wall time.
- Never mix estimated cost into budget spend unless the app/budget explicitly opts in
  (`budget_basis=reported_only|include_estimated`).
- Preserve `usage_source` so UI can label values.
- Backfill old requests with `unknown`, not zero.

### APIs

Extend admin usage/request responses:

```json
{
  "input_tokens": 1234,
  "output_tokens": 456,
  "cached_input_tokens": 0,
  "reasoning_tokens": 0,
  "cost_micros": 12000,
  "cost_basis": "computed",
  "usage_source": "provider_event"
}
```

Add:

- `GET /admin/v1/usage?group_by=app|profile|engine|account&window=24h&cost_basis=...`
- `GET /admin/v1/usage/prices` and admin CRUD for `model_prices` (admin only).
- Budget evaluation uses `cost_basis` policy; expose `budget_spend_micros`,
  `budget_included_estimated`.

### Task events

Add a `usage` event when a provider reports usage; it is already a supported event type. Include
tokens, cost basis and source, not prompts. The final result may include usage but must not break
clients that ignore it.

## Frontend

- Activity/Usage: show tokens and cost with a badge:
  - `provider reported` (green),
  - `computed` (neutral),
  - `subscription / not metered` (blue, "no per-token charge recorded"),
  - `unknown` (muted).
- App detail usage tab: input/output tokens, cost, budget progress; click a row to filter activity.
- Request/task detail: usage section with source and cost basis; do not show `$0` for unknown.
- Budget settings: choose whether estimated cost counts; display the effective basis.
- Empty state: "No usage reported for this window." Tooltip explains subscription tasks may not
  report tokens.

## Tests

- Provider event with usage → correct tokens/cost and budget inclusion.
- CLI task with no usage → null cost, subscription basis, duration recorded.
- Price versioning: old requests keep old price; new prices apply from effective date.
- Budget hard stop uses the chosen basis; alert webhook includes basis.
- UI labels/filters; no NaN/negative values.

## Rollout

1. Parse and store reported usage.
2. Add price table and computed API cost.
3. Budget basis + UI labels.
4. CLI event parsing; estimates only with explicit opt-in.
