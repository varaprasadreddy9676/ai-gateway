# Changelog

Format: Added / Changed / Deprecated / Removed / Fixed. Breaking changes are listed under Removed or Changed with a migration note and appear in `api/breaking-exceptions.txt`.

## Unreleased

### Added
- `POST /v1/responses` (stateless Responses API adapter), `POST /v1/batches` and related routes, `POST /v1/rerank`, `POST /v1/audio/translations`, `POST /v1/audio/speech`, `POST /v1/moderations`, `POST /v1/images/edits`, `GET /v1/correlations/{id}`, `DELETE /v1/cache`, `POST /v1/profiles/{profile}/preflight`, `/v1/snapshots`, `/v1/operations/{key}`.
- Opt-in response caching, durable idempotency, deadline propagation, spend reservations, payload retention, execution-mode routing policy, embedding vector-space pinning, profile revisions with rollback.

### Changed
- Strict structured output now fails closed (`invalid_model_output`, `output_truncated`, `model_refusal`) instead of returning unvalidated text.
- Stream errors are framed as SSE `data:` events. Usage rows are written even when the client disconnects.
- Content tracing (`GW_TRACE_BODIES`) is opt-in.
