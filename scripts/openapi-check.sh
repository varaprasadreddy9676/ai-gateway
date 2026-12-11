#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

printf '==> OpenAPI lint\n'
(cd web && npx @redocly/cli lint ../api/openapi.yaml)

printf '\n==> OpenAPI route parity and contract tests\n'
go test -count=1 ./internal/api -run TestOpenAPI

printf '\n==> Web OpenAPI typecheck and generated client freshness\n'
(cd web && npm run api:check && npm run typecheck && npm run test -- src/api/client.test.ts)

printf '\nOpenAPI checks passed.\n'
