# Change review with project history (example for #59)

Inputs are immutable and in memory, so the review needs no write permission. A recorded design decision (`D-12`: "IDs are returned sorted because billing binary-searches them") is checked against the changed code; when the function stops satisfying it the finding cites the changed line, the decision, and the callers in **unchanged** files that rely on it. Findings carry a fingerprint, so a warning already marked resolved stays closed. Tests are reported as passed only with a supplied report that has evidence (`ClaimPassed` refuses otherwise); tests the review suggests are listed separately as proposed and not run.

```sh
go test ./examples/change-review/
```

Failure examples: a test with no evidence, a failed test and a test that never ran are refused; a change that keeps the invariant produces no finding. Detection here is a regex invariant plus call-site search, standing in for what a model would do. Not shown: a model reviewing a real repository, valid findings per review, false-positive rate or reviewer time against diff-only prompting (no numbers exist).
