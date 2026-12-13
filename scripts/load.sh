#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

export GOCACHE=${GW_CI_GOCACHE:-/tmp/gw-ci-gocache}
export GOMODCACHE=${GW_CI_GOMODCACHE:-/tmp/gw-ci-gomodcache}
export GOPATH=${GW_CI_GOPATH:-/tmp/gw-ci-gopath}

printf '==> Running isolated Go load, chaos, and upgrade suite (./test/load/...)\n'
go test -v -count=1 ./test/load/...

if [ "${GW_LOAD_COMPOSE:-0}" = "1" ]; then
  printf '\n==> Running isolated Compose chaos smoke (project gw-load)\n'
  "$root/scripts/init-admin-token.sh"
  master_key_file=$(mktemp "${TMPDIR:-/tmp}/gw-load-master-key.XXXXXX")
  openssl rand -base64 32 > "$master_key_file"
  chmod 644 "$master_key_file"
  cleanup_load_compose() {
    COMPOSE_PROJECT_NAME=gw-load \
    COMPOSE_FILE="$root/deploy/compose/compose.yaml:$root/test/load/compose.load.yaml" \
    GW_LOAD_MASTER_KEY_FILE="$master_key_file" \
      docker compose down -v >/dev/null 2>&1 || true
    rm -f "$master_key_file"
  }
  trap cleanup_load_compose EXIT HUP INT TERM

  export COMPOSE_PROJECT_NAME=gw-load
  export COMPOSE_FILE="$root/deploy/compose/compose.yaml:$root/test/load/compose.load.yaml"
  export GW_LOAD_MASTER_KEY_FILE="$master_key_file"
  export GW_RUNNER_IMAGE=${GW_RUNNER_IMAGE:-ai-gateway-fakecli:local}

  wait_for_ready() {
    attempts=0
    while [ "$attempts" -lt 60 ]; do
      ready=$(curl --connect-timeout 2 --max-time 3 -fsS "$base/readyz" 2>/dev/null || true)
      if printf '%s' "$ready" | grep -q '"database":"ok"' &&
        printf '%s' "$ready" | grep -q '"worker":"ok"'; then
        return 0
      fi
      attempts=$((attempts + 1))
      sleep 1
    done
    printf 'Gateway did not report database and worker ready after restart.\n' >&2
    docker compose logs --no-color gw gw-worker >&2 || true
    return 1
  }

  docker compose up -d --build --wait
  admin_token=$(cat "$root/deploy/compose/secrets/admin-token")
  base="http://127.0.0.1:18280"

  # Bounce worker and API, waiting for fresh database and worker readiness after each restart.
  docker compose restart gw-worker
  wait_for_ready
  docker compose restart gw
  wait_for_ready
  curl -sf "$base/healthz" >/dev/null
  curl -sf "$base/readyz" >/dev/null
  curl -sf -H "Authorization: Bearer $admin_token" "$base/admin/v1/observability/summary?window=15m" | grep -q '"workers"'
  printf '==> Compose chaos smoke passed.\n'
fi

printf '\nLoad and chaos suite passed.\n'
