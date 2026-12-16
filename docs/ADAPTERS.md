# Provider adapter contract

Status: the contract below describes how the gateway extends **today**. A shared, versioned Go interface with a reusable conformance suite (issue #41) is **not** implemented yet; this page is the inventory and the rules new adapters follow until then.

## Inventory

| Kind | Where | Declares capability by | Operations |
| --- | --- | --- | --- |
| Agent CLI engines | `internal/engines` registry; custom engines in [CUSTOM-ENGINES.md](CUSTOM-ENGINES.md) | `EngineCapabilities` matrix (`tools`, `vision`, `structuredOutput`, `sessions`, ...) and per-model overrides in `account_models` | tasks, sessions |
| Model backend | `internal/modelgw` `Backend` interface (Bifrost implementation) | per-model overrides (`vision`, `tools`, `structured_output`) | chat, chat stream, embeddings |
| Direct media adapters | `internal/api/media*.go`, `rerank.go` (OpenAI-compatible HTTP) | explicit account `config` flags: `supports_rerank`, `supports_translation`, `supports_speech`, `supports_moderation`, `supports_image_edit`, ... | images, transcription, translation, speech, moderation, image edits, rerank |

## Rules every adapter follows

1. **Declare, don't guess.** An operation exists for a target only if the target declares it (matrix or account flag). Anything else fails with `400 unsupported_capability` **before** content is sent. Never convert one operation into another (an edit is never a generation, a translation is never a transcription).
2. **Normalised errors.** Provider failures map to the gateway error envelope: retryable (`429`, `5xx`, timeouts) vs not; a provider failure is never a successful empty result (moderation returns `moderation_unavailable`, structured output returns `invalid_model_output`).
3. **Usage is explicit.** Record units and the unit name (`tokens`, `images`, `characters`, `documents`, `audio_bytes`); unknown cost is NULL, never zero. Usage is written even if the client disconnects.
4. **Cancellation.** Propagate the request context upstream; a disconnect or deadline ends the provider call.
5. **Shared path.** Authentication, routing policy, budget reservation, idempotency, deadlines, correlation ids and telemetry are applied by the gateway; adapters must not re-implement them.
6. **Bounded.** Enforce input and response size limits and bounded buffering.

## Adding an operation (checklist)

Handler under `internal/api`, route in `server.go`, path in `api/openapi.yaml` (parity test), account flag documented in [API.md](API.md), tests with a deterministic fake upstream that cover supported use, each rejection before dispatch, provider failure and usage. A new adapter implementing only some operations must reject the rest; the per-operation flags make that the default.

## Deprecation

Account flags and operation behaviour follow the policy in [COMPATIBILITY.md](COMPATIBILITY.md). Renaming a flag keeps the old name working for at least two releases.

## Not done for #41

A single Go interface with capability declaration, validation, execution, usage and cancellation for all three kinds; a reference adapter; a conformance harness (ordering, throttling, timeouts, partial failures); explicit live-test skip accounting in CI.
