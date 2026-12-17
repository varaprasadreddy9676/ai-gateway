# Benchmarks (`scripts/bench.sh`, `cmd/gwbench`)

One command produces a machine-readable report:

```sh
GW_BENCH_BASE=http://127.0.0.1:8080 GW_BENCH_KEY_A=<tenant A key> GW_BENCH_KEY_B=<tenant B key> \
GW_BENCH_CHAT_PROFILE=<model profile> GW_BENCH_EMBED_PROFILE=<embedding profile> \
GW_BENCH_429_PROFILE=<profile whose provider returns 429> GW_BENCH_AGENT_PROFILE=<agent profile> \
scripts/bench.sh bench-report.json          # GW_BENCH_ENFORCE=1 exits 2 on a regression
```

The report (`schema_version` 1) carries the build (`version`, `commit`, `date`), host (OS, arch, CPUs, Go), the full workload configuration, SHA-256 digests of the request fixtures, per-workload results and a `regressions` list. Request bodies are a pure function of workload and index, so two runs with the same flags send identical fixtures (the digests prove it). Each workload makes one discarded warm-up request first.

| Workload | What it measures |
| --- | --- |
| `direct_inference`, `streamed_output` (first output = first data event), `embedding_batch` (16 inputs), `file_transcription` (100 ms silent WAV fixture) | p50/p95/p99 total time, first-output time, throughput, failures by kind |
| `mixed_tenant_a` / `_b` | two applications at the same time |
| `noisy_neighbor_baseline` / `noisy_neighbor` | tenant B alone vs while tenant A hammers; `p95_ratio_to_baseline` |
| `provider_429` | the gateway's behaviour when the provider answers 429; `http_429` failures are the expected outcome here |
| `mid_stream_disconnect` | clients hang up after the first event; afterwards the gateway must be healthy and serve a follow-up request |
| `cli_first_task`, `cli_subsequent_tasks` | agent tasks; **queue delay** is `started_at - created_at` from the task record; retries from `attempt - 1` |
| `webhook_backlog`, `worker_restart` | always reported `skipped`: they need control of the deployment. They are covered by `TestLoadWebhookStorm` and `TestChaosWorkerLeaderAndGatewayRestart` (`scripts/load.sh`, `GW_LOAD_COMPOSE=1`) |

A workload whose profile or key was not supplied is `status: "skipped"` with the reason, never silently absent and never counted as a pass.

## Thresholds
`bench/thresholds.json` holds per-workload `max_error_rate`, `max_p95_ms` and (noisy neighbor) `max_ratio_to_baseline`. **They are calibrated for the synthetic setup** (mock provider on the same host) to catch gateway regressions; they say nothing about a live provider. Recalibrate before enforcing against any other environment.

## What the numbers are not
- `provider_mode` (`synthetic` by default) is recorded. With a synthetic provider the results are gateway plus transport cost; real provider cost and latency need a live run, and cost is not reported by this tool.
- Latency is measured at the client. **Server resource use (CPU, memory) is not observed**; use the metrics endpoint or the load suite for that.
- Queue delay exists only for tasks. For direct requests it is absent, not zero.
- `cli_first_task` is "first task after the harness started", not a guaranteed cold start: it includes an image pull only if the worker had to pull one.

## Verification status
The suite is exercised end to end, including under `-race`, by `TestBenchmarkSuiteSmoke` against an in-process gateway with a synthetic provider (chat, streaming, mixed tenants, noisy neighbor, disconnect, skip reporting, regression detection, fixture determinism). It has **not** been run against a Compose stack, the mock provider container, real CLI tasks, a 429 profile or any live provider, and no published baseline numbers exist yet.
