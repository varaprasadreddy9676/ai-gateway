# Demand forecast backtest (example for #55)

Rolling-origin backtest of weekly volumes. Every forecast is built from `series[:origin]` and events already known at that origin, and a test proves it: corrupting later data and announcing later events leaves earlier predictions byte-identical. Models: `seasonal_naive` (baseline), `seasonal_mean` (statistical) and `event_adjusted` (the statistical model plus known-in-advance uplifts, scored as its own arm). Reported per horizon: MAE, bias (forecast minus actual) and coverage of the 80% interval, plus the lowest-MAE model per horizon, so the simple model is shown whenever it wins. Series shorter than two seasons plus one (cold start) and series with no volume in the last season are listed separately and excluded from error.

```sh
go test ./examples/forecast-backtest/
```

Not shown, and not claimed: explanation correctness (it needs a narrative checked independently; the report says so), the matched comparison against other arms (forecast error, explanation fidelity, decision preparation time; no numbers exist), intermittent-demand models, and any real data. Intervals assume roughly symmetric errors and are only as good as the in-sample residuals.
