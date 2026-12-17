# Invoice and ledger reconciliation (example for #53)

A deterministic join with exact integer-cent arithmetic that produces an exception report (rule applied, source rows, possible explanation). Only exceptions are meant to reach an agent. It never posts adjustments.

```sh
go test ./examples/reconcile/
```

The seeded month covers a full match, a partial payment, a payment that settles after the period end (timing difference), a duplicated ledger row, an unpaid invoice, a payment that was later reversed, and a payment with no invoice. Totals match exactly: invoiced 540.00 minus settled 305.00 equals the unexplained 205.00 plus 30.00 settling next period. Amounts like `1,234.50` or `12.345` are rejected rather than guessed, and an invoice with no reference is an error (the failure example).

Not shown: the agent step (explaining exceptions from the report), the matched comparison against other arms from #47, reviewer minutes, or any model-quality number. The example supplies the deterministic half that must be right before a model is involved.
