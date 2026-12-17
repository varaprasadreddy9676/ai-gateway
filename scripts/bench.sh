#!/bin/sh
# One command: build gwbench and run the suite against a gateway you point it at.
#   GW_BENCH_BASE=http://127.0.0.1:8080 GW_BENCH_KEY_A=... GW_BENCH_KEY_B=... \
#   GW_BENCH_CHAT_PROFILE=... scripts/bench.sh [report.json]
# Thresholds live in bench/thresholds.json and are CALIBRATED FOR THE SYNTHETIC (mock-provider) setup; they
# are not guidance for a live provider. Set GW_BENCH_ENFORCE=1 to fail the run on regression.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"
out=${1:-bench-report.json}
commit=$(git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)
go run -ldflags "-X github.com/varaprasadreddy9676/ai-gateway/internal/buildinfo.Commit=$commit" ./cmd/gwbench \
  --base "${GW_BENCH_BASE:-http://127.0.0.1:8080}" \
  --chat-profile "${GW_BENCH_CHAT_PROFILE:-}" --embed-profile "${GW_BENCH_EMBED_PROFILE:-}" \
  --rate429-profile "${GW_BENCH_429_PROFILE:-}" --agent-profile "${GW_BENCH_AGENT_PROFILE:-}" \
  --transcribe-profile "${GW_BENCH_TRANSCRIBE_PROFILE:-}" \
  --provider-mode "${GW_BENCH_PROVIDER_MODE:-synthetic}" \
  --thresholds bench/thresholds.json ${GW_BENCH_ENFORCE:+--enforce} --out "$out"
