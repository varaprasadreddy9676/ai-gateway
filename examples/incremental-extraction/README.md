# Incremental extraction (example for #60)

Reprocess a daily folder of forms without redoing unchanged work. A page result is reused only when its normalized text (so a whitespace-only rescan counts as unchanged), the schema, prompt and model revision and the authorization scope all match and policy allows reuse. A replaced page triggers exactly one extraction and the document total, which depends on every accepted page, is recomputed. Unreadable and low-confidence pages are escalated with their `doc/page` location and kept out of totals.

```sh
go test ./examples/incremental-extraction/
```

The extractor here is a synthetic parser, not a model. Not shown: real model extraction, the cost comparison against whole-folder reprocessing, rescan detection by image similarity, and persistence of the manifest.
