# Live transcription stream (protocol v1)

Status: **protocol core implemented and tested; not available to clients.** `GET /v1/audio/transcriptions/stream/capabilities` reports `supported:false` and `POST /v1/audio/transcriptions/stream` answers `501 unsupported_provider` before reading any audio, because no configured provider offers streaming transcription and no transport (WebSocket/SSE) is wired yet. Use `POST /v1/audio/transcriptions` for recorded audio.

The provider-neutral core is `internal/livestream`:

- **Handshake** (`version`, `format{encoding,sample_rate,channels}`, `language` or `auto`, `operations` of `transcription` and/or `translation`, `target_languages`). It is validated against the adapter's declared capabilities before any audio: unsupported version, encoding, channel count, source language, automatic detection, language pair, or simultaneous transcription+translation each fail with the offending field.
- **Sequencing.** Chunks carry a per-channel `seq`. A retransmitted chunk is ignored and reported as `duplicate_ignored`; a jump is reported as a `gap` with its range, and processing continues. Events have a strictly monotonic `seq`, a stable `segment` id and a `revision` that increases for each hypothesis of that segment. A segment is `final` exactly once per operation.
- **Operations are distinct.** Transcription events keep the original text. Translation events carry `operation:"translation"`, their own `segment`, the `source_segment` they translate and the target `language`. A translation failure emits `translation_error` and can never replace or alter a finalized original caption.
- **Resume.** The session retains the last N events (default 1024). `Resume(cursor)` returns every event after the cursor exactly once, or `ErrResumeExpired` if the log no longer reaches that far, so loss is explicit. Resumability is advertised only when the adapter declares it.
- **Backpressure.** Each subscriber has a bounded queue. Partial events that do not fit are dropped and reported once as a `dropped` event (a later revision supersedes them). A final event that does not fit disconnects that subscriber with `ErrSlowConsumer`; it reconnects and resumes from its last cursor. The queue never grows beyond its capacity.
- **Usage** is counted per operation in audio milliseconds. Billing intent for combined output: each requested operation is metered separately, so transcription+translation of the same audio reports two usage lines.

Fixture results (`go test -v ./internal/livestream`, in-process synthetic adapter, so this is protocol-layer cost only, not provider latency): first partial about 22µs, first final about 43µs. These numbers say nothing about real providers.

Acceptance status for #33 (the issue stays open):

- Done in tests: gaps, duplicate chunks and reconnect with no duplicated final; slow-consumer bound; explicit refusal of unsupported pairs, languages and simultaneous output; translation failure not replacing originals; translations linked to source segments; usage by operation.
- Not done: any real provider adapter, heartbeat/idle timers and cancellation on a transport, the WebSocket/SSE transport, a minimal streaming client, a real two-channel audio and code-switching fixture, and published provider latency.
