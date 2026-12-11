# 8. Webhook reliability

Status: proposed. Priority: follow-up.

## Goal

Application callbacks are delivered at least once with visible status, bounded retries and a dead
letter. Signing secrets can be rotated without losing deliveries. This remains generic: event types
are data, not app code.

## Backend

### Delivery ledger

```sql
CREATE TABLE webhook_deliveries (
  id bigserial PRIMARY KEY,
  application_id text NOT NULL,
  event text NOT NULL,                 -- task.succeeded, task.failed, budget.alert, ...
  task_id text,
  payload jsonb NOT NULL,
  status text NOT NULL,                -- pending | delivering | retry | delivered | dead
  attempts int NOT NULL DEFAULT 0,
  next_attempt_at timestamptz,
  last_status_code int,
  last_error text,
  created_at timestamptz NOT NULL DEFAULT now(),
  delivered_at timestamptz
);
```

- Unique `(application_id, event, task_id, payload_hash)` for idempotency where applicable.
- Retries: exponential backoff (e.g. 1s, 5s, 30s, 2m, 10m, 1h; max 8 attempts), then `dead`.
- Timeout per attempt (10s), response body capped/truncated.
- 2xx = delivered; 4xx (except 408/429) = dead immediately; 5xx/network = retry.
- Sign with a key ID header; support two active signing keys during rotation.
- Never include app keys/credentials in payloads. Redact errors.

### API

- `GET /admin/v1/applications/{id}/webhooks/deliveries?status=&event=&limit=&cursor=`
- `GET /admin/v1/applications/{id}/webhooks/deliveries/{deliveryID}`
- `POST /admin/v1/applications/{id}/webhooks/deliveries/{deliveryID}/retry`
- `POST /admin/v1/applications/{id}/webhooks/rotate-secret` (returns new secret once; old key valid
  for a configurable overlap).
- `GET /admin/v1/applications/{id}/webhooks/health` (counts, last success, dead count).

### Config

`GW_WEBHOOK_RETRY_MAX`, `GW_WEBHOOK_TIMEOUT_MS`, `GW_WEBHOOK_SECRET_OVERLAP_HOURS`,
`GW_WEBHOOK_RETENTION_DAYS`.

## Frontend

App detail → Webhooks tab:

- Endpoint URL, status, last delivery, success/failure counts, dead count.
- Delivery table: event, task, status, attempts, last code/error, next attempt; row detail sheet with
  request headers (redacted), payload preview and response snippet.
- Retry action; rotate secret with confirmation and one-time reveal; copy.
- Empty/error/loading; filter by status/event; cursor pagination.
- A dead delivery shows a clear "Retry" and "Why it stopped" explanation.

## Tests

- 2xx delivered once; 5xx retries with backoff; 4xx dead; timeout retry.
- Dead letter visible and retryable; idempotency prevents duplicate task callbacks.
- Secret rotation accepts old/new signature during overlap; rejects after.
- Payload/error redaction; UI states.

## Rollout

1. Ledger + worker (deliveries recorded).
2. Retry/backoff/dead.
3. API + UI.
4. Secret rotation.
