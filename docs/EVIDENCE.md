# Evidence verification (`POST /v1/evidence/verify`)

Lets a caller check what an agent cited, mechanically. The gateway verifies **sources and anchors**, never meaning: whether a claim follows from an excerpt stays with the caller.

| Check | Result when it fails |
| --- | --- |
| Workspace and file exist for this application | `invalid: source_not_in_scope` (another application's files look identical to missing ones) |
| `revision` equals the workspace's current revision | `invalid: revision_changed` |
| `digest` equals the file's SHA-256 | `invalid: digest_mismatch` |
| `line` anchor within the file; `excerpt` occurs in those lines (CRLF normalised) | `invalid: anchor_out_of_bounds` / `excerpt_mismatch` |
| `cell` anchor (A1) within a `.csv`; `excerpt` equals the cell | same |
| `page`, `timestamp`, non-CSV spreadsheets, binary files, files over 8 MiB | `unverifiable` with the reason, never a silent pass |

The response keeps three sets apart: `mounted` (from the task's pinned `workspace_mounts` when `task_id` is given), `model_cited` (what the request cited) and `observed_reads`. **`observed_reads` is always empty and `instrumentation.observed_reads` is false**: the gateway does not instrument which files an agent opened, so absence from that list proves nothing. Excerpt text is compared but never stored or echoed.

Page (PDF) and xlsx cell anchors are verified against a derived artifact when one exists ([DOCUMENT-ADAPTERS.md](DOCUMENT-ADAPTERS.md)). Not implemented: artifact lineage fields, timestamp verification (needs a transcript), observed-read instrumentation, and verification against snapshot files rather than workspaces.
