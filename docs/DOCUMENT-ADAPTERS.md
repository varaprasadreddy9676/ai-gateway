# Document preparation adapters (`/v1/document-adapters`, `/v1/workspaces/{id}/derive`)

Adapters turn a file in a workspace into a normalized **text artifact** with lineage. They run locally in the gateway process; the interface version is 1 and is advertised by `GET /v1/document-adapters` (accepted types, outputs, availability, limits, pricing).

| Adapter | Input | Output | Notes |
| --- | --- | --- | --- |
| `pdf-text` | `.pdf` | text + page map | Text layer only. A page without one is reported `empty` / `no_text_layer` (likely scanned); there is **no OCR**. Text positions rely on the PDF's font metrics, so exotic encodings may join or split words. |
| `csv` | `.csv` | text + cell map | |
| `xlsx` | `.xlsx` | text + cell map | Reads cached values; formulas are not evaluated. |
| `ocr`, `docx`, `audio-transcript`, `log` | | | Listed with `extension_point: true`, not implemented. |

An artifact records `source_sha256`, `adapter`, `adapter_revision`, `parameters`, the text, a `map` from line ranges to a page or sheet, per-unit `units` (`ok`/`empty`/`failed` with a reason), and, for sheets, `cells`. **Failures are never dropped silently**: any non-`ok` unit makes `complete` false. Text is marked `untrusted_content: true`; nothing in a document is interpreted as an instruction or execution policy, and the original file is never modified.

Reuse and invalidation: derivations are keyed by workspace, path, source digest, adapter, adapter revision and parameters, so a changed file, a new adapter revision or different parameters cannot reuse an old artifact (`GET .../derivations/{id}` answers `410 derivation_stale` once the source changed). Reuse never crosses workspaces, so it never crosses an authorization boundary. Artifacts expire after `GW_DERIVED_TTL_SECONDS` (7 days), are capped at `GW_DERIVED_MAX_PER_WORKSPACE` (100) and are deleted with the workspace.

Bounds: input `GW_ADAPTER_MAX_BYTES` (32 MiB), 500 pages, 200000 cells, and a `GW_ADAPTER_TIMEOUT_SECONDS` (30) deadline; a parse that ignores the deadline is abandoned and nothing is stored.

Evidence: with a derived artifact, `POST /v1/evidence/verify` can check `page` and xlsx `cell` anchors and excerpts (see [EVIDENCE.md](EVIDENCE.md)). Without one they stay `unverifiable`.

## Adding an adapter

Implement an extractor with the signature `Extract(ctx, data, limits) (Artifact, error)` in `internal/docadapt`, add it to `Registry()` with a revision (bump the revision whenever output could change; it is part of the reuse key), honour `ctx`, enforce limits, report unreadable units instead of skipping them, and add a synthetic fixture test. A remote adapter must additionally be operator-approved and must say so in its `local: false` registry entry.

Not done: OCR, DOCX, audio and log adapters; per-adapter parameters (the parameter digest is currently always the empty set); usage/pricing records and telemetry for derivations; remote-adapter plumbing; fixtures other than synthetic ones built in tests (`BuildPDF`, `BuildXLSX`).
