# API compatibility, versioning and deprecation

## Policy

The public HTTP API (everything under `/v1`, plus the documented `/admin/v1` routes) is described by `api/openapi.yaml`. Within a major version we only make **additive** changes: new endpoints, new optional request fields, new response fields, new error `type` values for new situations. Clients must ignore unknown response fields.

Breaking changes are: removing an operation or schema property, making a parameter or schema property required, removing a documented success response, changing the meaning of an existing field. They require a deprecation period and an entry in `api/breaking-exceptions.txt`.

## How CI enforces it

`TestOpenAPICompatibility` compares the live spec with `api/openapi.baseline.json` (a snapshot of operations, required parameters, success codes and schema properties). A breaking difference fails the build unless `api/breaking-exceptions.txt` lists it verbatim with a deprecation date and migration note. `TestBreakingChangeDetectorCatchesFixtureChanges` proves the detector with a deliberately broken fixture. After a release, refresh the baseline: `UPDATE_OPENAPI_BASELINE=1 go test -run TestOpenAPICompatibility ./internal/api`.

## Deprecation process

1. Announce in `CHANGELOG.md` under "Deprecated" with the replacement and a removal date at least two releases (or 90 days) away.
2. Mark the operation `deprecated: true` in the spec and keep it working.
3. On removal, add the exact change line to `api/breaking-exceptions.txt` with `| deprecated since | removal date | migration note`, and list it under "Removed" in the changelog.

## Retries, request IDs and idempotency (summary)

Every response carries `X-Request-ID`; quote it in support requests. `429`, `502`, `503` and `504` are retryable with backoff (honour `Retry-After`); `4xx` other than 429 are not. Billable operations accept `Idempotency-Key`: retrying with the same key and body replays or reports the original outcome, and a different body returns `409 idempotency_conflict`. Details in [RELIABILITY.md](RELIABILITY.md).

## Feature matrix (tested)

| Capability | Chat | Responses | Embeddings | Images | Audio | Batches | Tasks |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Streaming | yes | yes | n/a | no | speech only | no | SSE events |
| Structured output (strict) | yes | yes | n/a | n/a | n/a | via chat items | output schema |
| File inputs | images | `input_file`, images | n/a | edits (inline) | upload | no | file ids |
| Idempotency-Key | yes | yes | yes | yes | yes (not speech) | yes | yes |
| Cancellation | disconnect | disconnect | disconnect | disconnect | disconnect | explicit | explicit |

SDKs exercised in CI without paid credentials: OpenAI Python `openai==1.109.1` (chat and Responses, `TestOpenAIPythonSDKResponses`, set `GW_SDK_TESTS=1`). TypeScript, Java and LangChain clients are **not** yet part of CI; examples for them live in `examples/` untested and must be treated as such.
