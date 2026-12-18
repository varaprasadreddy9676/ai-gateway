# Document preparation adapters (`/v1/document-adapters`, `/v1/workspaces/{id}/derive`)

Adapters turn a file in a workspace into a normalized **text artifact** with lineage. They run locally in the gateway process; the interface version is 1 and is advertised by `GET /v1/document-adapters` (accepted types, outputs, availability, limits, pricing).

| Adapter | Input | Output | Notes |
| --- | --- | --- | --- |
| `pdf-text` | `.pdf` | text + page map | Text layer only. A page without one is reported `empty` / `no_text_layer` (likely scanned); there is **no OCR**. Text positions rely on the PDF's font metrics, so exotic encodings may join or split words. |
| `csv` | `.csv` | text + cell map | |
| `xlsx` | `.xlsx` | text + cell map | Reads cached values; formulas are not evaluated. |
| `docx` | `.docx` | text + part map (`body`, `table:N`) | Body paragraphs and tables; tables become `a | b` rows. Headers, footers, comments, text boxes and embedded images are not read: an images-only document is `empty` / `images_only_requires_ocr`, text with images adds an `images` unit `embedded_images_not_read`. A legacy or password-protected file (an OLE container) is `failed` / `password_protected_or_legacy_format`; a corrupt file is a 422 `document_unreadable`. |
| `log` | `.log` | text (`L<n>: line`) + 1000-line parts | Line numbers equal source line numbers. Binary content (NUL bytes) is `failed` / `binary_content`; invalid UTF-8 is replaced and the part is `failed` / `invalid_utf8_replaced`; `max_lines` stops early and reports `max_lines_reached`. |
| `ocr`, `audio-transcript` | images, scanned PDF; `.wav`, `.mp3` | text + part map | **Remote, operator-approved only.** Available only when `GW_ADAPTER_OCR_URL` / `GW_ADAPTER_AUDIO_URL` is set; otherwise listed as an extension point. See below. |

An artifact records `source_sha256`, `adapter`, `adapter_revision`, `parameters`, the text, a `map` from line ranges to a page or sheet, per-unit `units` (`ok`/`empty`/`failed` with a reason), and, for sheets, `cells`. **Failures are never dropped silently**: any non-`ok` unit makes `complete` false. Text is marked `untrusted_content: true`; nothing in a document is interpreted as an instruction or execution policy, and the original file is never modified.

Reuse and invalidation: derivations are keyed by workspace, path, source digest, adapter, adapter revision and parameters, so a changed file, a new adapter revision or different parameters cannot reuse an old artifact (`GET .../derivations/{id}` answers `410 derivation_stale` once the source changed). Reuse never crosses workspaces, so it never crosses an authorization boundary. Artifacts expire after `GW_DERIVED_TTL_SECONDS` (7 days), are capped at `GW_DERIVED_MAX_PER_WORKSPACE` (100) and are deleted with the workspace.

Bounds: input `GW_ADAPTER_MAX_BYTES` (32 MiB), 500 pages, 200000 cells, and a `GW_ADAPTER_TIMEOUT_SECONDS` (30) deadline; a parse that ignores the deadline is abandoned and nothing is stored.

Evidence: with a derived artifact, `POST /v1/evidence/verify` can check `page` and xlsx `cell` anchors, and for a docx a `part` anchor (`{"type":"part","part":"body"|"table:N"|"header:N"|"footer:N"}`) or a `line` anchor over the derived text, each with an optional excerpt (see [EVIDENCE.md](EVIDENCE.md)). A log is checked by `line` against the file itself. Without a derived artifact they stay `unverifiable`.

## Parameters

A derive request may carry `parameters`, validated per adapter (an unknown or mistyped one is 400 `invalid_parameters`; nothing is ignored silently): `pdf-text` `first_page`/`last_page`; `xlsx` `sheets` (a requested sheet that does not exist is reported `sheet_not_found`, so the artifact is incomplete); `csv` `delimiter`; `docx` `include_tables` and `include_headers_footers` (both default true; headers and footers are mapped as `header:N`/`footer:N` parts after the body, so body line numbers never move; docx adapter revision is now 2, so older docx artifacts are re-derived); `log` `max_lines`; `ocr`/`audio-transcript` `language`. The normalized parameters are stored in the artifact and hashed into the reuse key (order-insensitive for lists), so different parameters never share an artifact.

## Remote adapters (OCR, audio)

The gateway has no OCR or speech engine of its own. An operator may point `GW_ADAPTER_OCR_URL` or `GW_ADAPTER_AUDIO_URL` at an approved service. **The document bytes are then sent to that service**, so these adapters are reported `local: false` with operator-defined pricing, exist only when configured, and the endpoint is operator configuration, never a request value. The gateway POSTs the raw bytes (`application/octet-stream`, `X-Language` if given) and expects `{"units":[{"page":1,"part":"","status":"ok|empty|failed","reason":"","text":"..."}]}` (answer capped at 16 MiB, redirects not followed, 5-minute ceiling plus the derive deadline). A transport error, a non-200, an unreadable answer, an empty unit list or an unknown status fails the derivation (nothing is stored); unit-level `failed`/`empty` results make the artifact incomplete. The returned text is untrusted like all document text. Cost, retention and data handling are the endpoint's; the gateway does not evaluate them. Tested only against a fake endpoint (`httptest`), not a real OCR or transcription service.

## Usage

A new derivation returns a `usage` object (`bytes_in`, `duration_ms`, `local`, `units`) and logs `document derived` (workspace, adapter, revision, bytes, duration, locality, completeness; never content). There is no billing record or Prometheus series for derivations yet.

## Adding an adapter

Implement an extractor with the signature `Extract(ctx, data, limits) (Artifact, error)` in `internal/docadapt`, add it to `Registry()` with a revision (bump the revision whenever output could change; it is part of the reuse key), honour `ctx`, enforce limits, report unreadable units instead of skipping them, and add a synthetic fixture test. A remote adapter must additionally be operator-approved and must say so in its `local: false` registry entry.

Not done: a bundled OCR or speech engine (only the operator-approved endpoint hook, tested against a fake); docx comments, footnotes and reading the text inside images (images are reported `embedded_images_not_read`; OCR needs the operator endpoint); billing records or metrics for derivations; fixtures other than synthetic ones built in tests (`BuildPDF`, `BuildXLSX`, `BuildDOCX`).
