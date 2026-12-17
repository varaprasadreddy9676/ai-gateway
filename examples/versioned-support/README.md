# Versioned support answers (example for #52)

Filter by exact product version, feature and role *before* ranking; prefer published guidance over resolved cases; cite version and section; escalate with the specific missing facts instead of answering from a nearby version. `Baseline` is a version-blind keyword arm kept for comparison and shows what the filtering prevents.

```sh
go test ./examples/versioned-support/
```

Failure examples: a missing version/feature escalates, a version with no guidance (2.5) is not answered from 2.0 or 3.0, an admin-only section is never shown to a viewer. Not shown: a model phrasing the answer, an existing production retrieval system as the comparison arm, or any measured quality, cost or latency (no numbers exist). Matching is naive term overlap, chosen to be deterministic, not good.
