# Incident timeline from sanitized logs (example for #57)

Normalize before inference: correct each service's known clock skew, collapse exact duplicate lines (keeping every original `file:line` reference), report unparseable lines instead of dropping them, summarize repeated events with first/last references, and rank hypotheses by supporting minus contrary evidence with the cited lines. Suggested checks are read-only strings; nothing is executed.

```sh
go test ./examples/incident-timeline/
```

The synthetic incident spans rotated files, a worker clock 90 s ahead, one duplicated line and one garbled line, with a recent deploy as a misleading explanation. Not shown: a model writing the narrative, discovering the skew automatically, or any comparison of arms (#47); no such numbers exist.
