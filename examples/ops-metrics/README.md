# Operational metrics with reproducible evidence (example for #54)

Turnaround time by site and month, computed deterministically: months are bucketed in each site's **local** time zone (a record starting 2026-03-01T02:00Z in New York is February), records with no end time are counted as `missing_end` and never imputed, cohorts under 5 are flagged `low_n`, and every row carries the filter that reproduces it. The change in the overall mean splits exactly into a within-site part and a mix-shift part (they sum to the change) over sites present in both months; others are listed, not forced in. Coincident releases are returned as `association_only` with the evidence that would be needed to claim a cause. A site filter recomputes its denominator.

```sh
go test ./examples/ops-metrics/
```

Failure example: a site with an unknown time zone is an error rather than silently UTC. Not shown: a model explaining the results, the matched comparison against other arms (numeric accuracy, unsupported explanations, analyst time; no numbers exist). The model half and any hypothesis generation are untested.
