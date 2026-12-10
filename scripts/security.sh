#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

export GOCACHE=${GW_CI_GOCACHE:-/tmp/gw-ci-gocache}
export GOMODCACHE=${GW_CI_GOMODCACHE:-/tmp/gw-ci-gomodcache}
export GOPATH=${GW_CI_GOPATH:-/tmp/gw-ci-gopath}
export GOTOOLCHAIN=${GW_CI_GOTOOLCHAIN:-auto}

command -v go >/dev/null 2>&1 || { echo 'go is required.' >&2; exit 1; }
go env GOPATH >/dev/null

toolbin=${GW_CI_TOOLBIN:-/tmp/gw-ci-toolbin}
mkdir -p "$toolbin"
export PATH="$toolbin:$PATH"

install_tool() {
  tool=$1
  package=$2
  if ! command -v "$tool" >/dev/null 2>&1; then
    printf '\n==> Installing %s\n' "$tool"
    GOBIN="$toolbin" go install "$package"
  fi
}

install_tool govulncheck golang.org/x/vuln/cmd/govulncheck@latest
install_tool go-licenses github.com/google/go-licenses@latest

printf '\n==> govulncheck ./...\n'
govulncheck ./...

printf '\n==> go-licenses check ./...\n'
GOTOOLCHAIN=local go-licenses check ./... --allowed_licenses=Apache-2.0,MIT,BSD-2-Clause,BSD-3-Clause,ISC,MPL-2.0

if [ -f web/package-lock.json ]; then
  printf '\n==> npm audit --omit=dev --audit-level=high\n'
  (cd web && npm audit --omit=dev --audit-level=high)
else
  echo 'Skipping npm audit: web/package-lock.json is absent.'
fi
