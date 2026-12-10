# Development

## Prerequisites

Install the latest Go 1.26 patch, Node.js 22 and npm, Docker with Compose v2, and `curl`, `jq` and `openssl`. Docker must be running for database integration tests and E2E.

## Tests and checks

Run `go test ./...` for Go tests. Tests that need PostgreSQL start `postgres:17` themselves; task and login tests also build `gw-fakecli:test` and `gw-fakelogin:test`. Run web checks with `cd web && npm ci && npm run test && npm run build`. The build runs TypeScript checking before Vite.

The E2E flow uses Compose and needs a base64-encoded 32-byte master key file. `scripts/check.sh` creates a temporary key, uses the isolated Compose project `gw-ci`, binds the gateway to `127.0.0.1:18180`, sets `GW_E2E_URL`, and removes files it created. For a direct `scripts/e2e.sh` run, set `GW_CI_MASTER_KEY_FILE`, `COMPOSE_PROJECT_NAME`, `COMPOSE_FILE` (including `scripts/compose.ci-local.yaml`), and `GW_E2E_URL` yourself. Avoid running Compose teardown without that project name.

Run `scripts/check.sh` for the ordered local CI checks, including formatting, vet, tests, web checks, E2E and security. Run `scripts/security.sh` alone for `govulncheck`, the Go license allow list and production dependency `npm audit`. The scripts stop on the first failure.

## CI

GitHub Actions runs on every push and pull request. Its Go job builds the test images, checks formatting, runs vet and tests; the web job installs from the lockfile, runs available typecheck/test/build scripts; E2E runs in a fresh hosted runner; and security checks Go vulnerabilities and licenses plus high and critical production npm advisories. Go modules and npm packages are cached.
