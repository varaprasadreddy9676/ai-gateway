#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

export GOCACHE=${GW_CI_GOCACHE:-/tmp/gw-ci-gocache}
export GOMODCACHE=${GW_CI_GOMODCACHE:-/tmp/gw-ci-gomodcache}
export GOPATH=${GW_CI_GOPATH:-/tmp/gw-ci-gopath}
export GOTOOLCHAIN=${GW_CI_GOTOOLCHAIN:-auto}

step() {
  printf '\n==> %s\n' "$1"
}

step 'Build Go test images'
docker build -t gw-fakecli:test test/fakecli
docker build -t gw-fakelogin:test test/fakelogin

step 'Check Go formatting'
if [ -n "$(gofmt -l .)" ]; then
  gofmt -l .
  echo 'Go formatting check failed.' >&2
  exit 1
fi

step 'Go vet'
go vet ./...

step 'Go tests'
go test ./...

step 'Web install'
if [ -f web/package.json ]; then
  (cd web && npm ci)
  step 'Web typecheck'
  (cd web && npm run typecheck --if-present)
  step 'Web tests (Vitest)'
  (cd web && npm run test --if-present)
  step 'Web build'
  (cd web && npm run build --if-present)
else
  echo 'Skipping web checks: web/package.json is absent.'
fi

step 'End-to-end test (isolated Compose project gw-ci)'
master_key_file=$(mktemp "${TMPDIR:-/tmp}/gw-ci-master-key.XXXXXX")
admin_token_file=$root/deploy/compose/secrets/admin-token
remove_admin_token=0
if [ ! -e "$admin_token_file" ]; then
  remove_admin_token=1
fi
cleanup_e2e_files() {
  rm -f "$master_key_file"
  if [ "$remove_admin_token" -eq 1 ]; then
    rm -f "$admin_token_file"
  fi
}
trap cleanup_e2e_files EXIT HUP INT TERM
openssl rand -base64 32 > "$master_key_file"
chmod 644 "$master_key_file"
COMPOSE_PROJECT_NAME=gw-ci \
COMPOSE_FILE="$root/deploy/compose/compose.yaml:$root/scripts/compose.ci-local.yaml" \
GW_CI_MASTER_KEY_FILE="$master_key_file" \
GW_E2E_URL=http://127.0.0.1:18180 \
  "$root/scripts/e2e.sh"
cleanup_e2e_files
trap - EXIT HUP INT TERM

step 'Security and license checks'
"$root/scripts/security.sh"

printf '\nAll local checks passed.\n'
