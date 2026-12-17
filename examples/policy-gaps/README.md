# Policy gap register (example for #56)

Requirements with clause anchors and effective dates are matched to evidence records. Dispositions are distinct: **supported**, **contradicted** (a person decides), **missing_evidence** (a referenced attachment is unavailable, or none exists) and **superseded** (a later clause replaces it; kept in the register for history, no decision needed). A revision rebuilds only the rows whose clause or evidence changed.

```sh
go test ./examples/policy-gaps/
```

Failure examples: a missing attachment and a contradicting incident record are separate from supported rows. Not shown: extracting clauses and judging evidence with a model, the review draft text, or comparison arms from #47 (no numbers exist). Effective-date handling is limited to carrying the date and the `Replaces` link; time-travel queries ("what applied on date X") are not implemented.
