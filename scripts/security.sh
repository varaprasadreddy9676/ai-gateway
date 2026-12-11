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
# Fail on vulnerabilities this code actually calls AND that have a fixed version (upgrade the
# dependency or Go toolchain). Advisories with no fix yet are listed so they stay visible but do
# not block; they are re-checked on every run.
vuln_report=$(mktemp)
govulncheck -format json ./... > "$vuln_report" || true
if [ ! -s "$vuln_report" ]; then
  printf 'govulncheck produced no report\n' >&2
  exit 1
fi
unfixed=$(jq -r 'select(.finding != null) | select((.finding.trace[0].function // "") != "") | select((.finding.fixed_version // "") == "") | .finding.osv' "$vuln_report" | sort -u)
fixable=$(jq -r 'select(.finding != null) | select((.finding.trace[0].function // "") != "") | select((.finding.fixed_version // "") != "") | "\(.finding.osv) (fixed in \(.finding.fixed_version))"' "$vuln_report" | sort -u)
rm -f "$vuln_report"
if [ -n "$unfixed" ]; then
  printf 'Called vulnerabilities with no fix available yet (not blocking):\n%s\n' "$unfixed"
fi
if [ -n "$fixable" ]; then
  printf 'Called vulnerabilities that have a fix (upgrade needed):\n%s\n' "$fixable" >&2
  exit 1
fi
printf 'govulncheck: no fixable vulnerabilities\n'

printf '\n==> go-licenses check ./...\n'
GOTOOLCHAIN=local go-licenses check ./... --allowed_licenses=Apache-2.0,MIT,BSD-2-Clause,BSD-3-Clause,ISC,MPL-2.0

if [ -f web/package-lock.json ]; then
  printf '\n==> npm audit --omit=dev --audit-level=high\n'
  (cd web && npm audit --omit=dev --audit-level=high)
else
  echo 'Skipping npm audit: web/package-lock.json is absent.'
fi
