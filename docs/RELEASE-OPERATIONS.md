# Deploying, upgrading, rolling back and monitoring

Related: [OPERATIONS](OPERATIONS.md), [SECURITY](SECURITY.md), the
[deployment test plan](GATEWAY-DEPLOYMENT-TEST-PLAN.md) and the
[consumer guide](CONSUMER-GUIDE.md).

## Database migrations

`gw migrate` applies the application and queue migrations. `gw serve` also applies them at
startup. This release adds no migrations, so the previous release runs on the same schema.

```sh
docker compose -f deploy/compose/compose.yaml run --rm gw-migrate
```

Take a backup first:

```sh
docker compose -f deploy/compose/compose.yaml exec -T postgres pg_dump -U gw -Fc gw > gw-backup.dump
```

## Deploy

```sh
./scripts/init-admin-token.sh
docker compose -f deploy/compose/compose.yaml up -d --build --wait
curl -fsS http://127.0.0.1:8080/readyz
```

Deploy the API and worker from the same build. Record the image digests, the Git commit and
the CLI versions in the runner image.

## Behaviour changes to check before upgrading

| Change | Effect on an existing caller |
| --- | --- |
| `output_schema` is validated in every workspace mode | A task whose answer does not match now fails with `invalid_output` after one repair attempt. It used to succeed. |
| An unusable `output_schema` is rejected | `400 invalid_schema` at submit. |
| Claude Code ignores project settings, hooks and MCP servers in the working directory | Set `GW_ALLOW_PROJECT_CONFIG=true` on the worker only if every allowed workspace is trusted. |
| Session tasks no longer fall back to another account | The provider failure is returned. Start a new session to use another account. |
| `source_revision` with `direct_write` is rejected | The revision was never verified in that mode. |
| Expired files are refused at once | They were previously usable until the cleanup run. |

## Rollback

1. Stop new submissions at the caller or proxy.
2. Wait for running tasks to finish, or cancel them.
3. Check out the previous release and rebuild the API and worker:

```sh
git checkout <previous-commit>
docker compose -f deploy/compose/compose.yaml up -d --build --wait gw gw-worker
```

4. Verify `/readyz`, fetch an old task by ID, and submit one new task.

Callers using the new routes (`/cancel`, `/capabilities`, `/sessions/{id}/messages`) get
`404` or `405` from the previous release. `DELETE /v1/tasks/{id}` and `POST /v1/tasks` work
on both. Do not use `docker compose down -v`: it deletes the database and files.

## Monitoring

| Signal | Where | Act when |
| --- | --- | --- |
| Liveness and readiness | `/healthz`, `/readyz` | Not `ok`. Set `GW_READY_REQUIRE_WORKER=true` to include the worker. |
| Prometheus metrics | Separate listener, `GW_METRICS_LISTEN` (default `127.0.0.1:9090`), path `/metrics` | Failures or queue depth keep growing. |
| Traces | `OTEL_EXPORTER_OTLP_ENDPOINT` | Optional. |
| Accounts | Console, Accounts | An account is down or cooling down. |
| Tasks | Console, Activity | Repeated `auth`, `rate_limited`, `workspace_error` or `worker_lost`. |

The cooldown the gateway reports is its own back-off. It is not a provider quota reset.

## Troubleshooting by error code

Every `error_code` and the caller's next step are listed in the
[consumer guide](CONSUMER-GUIDE.md). The task events (`GET /v1/tasks/{id}/events`) carry the
sanitized CLI diagnostics for `engine` and `unknown` failures.

## Verifying a release

A tag `v*` runs `.github/workflows/release.yml`, which builds the binary and image with the version and commit stamped in (`gw version`, image labels `org.opencontainers.image.revision`), then publishes `SHA256SUMS`, a CycloneDX SBOM, and a GitHub build-provenance attestation signed by the workflow identity.

```
sha256sum -c SHA256SUMS                               # any modified artifact fails here
gh attestation verify gw-linux-amd64 --repo varaprasadreddy9676/ai-gateway
gw version                                             # commit must equal the tag's commit
```

Status: the workflow is written but has **not been run** (it needs a tag push on GitHub), so the commands above are unverified until the first tagged release.

## Backup, restore and upgrade playbook

What to back up, together: the PostgreSQL database (`pg_dump -Fc`), the files volume (`GW_FILES_DIR`), and the **master key** (`GW_MASTER_KEY_FILE`, stored separately from the database; without it encrypted API credentials are unrecoverable). Runner account volumes hold subscription sign-in state and are re-creatable by signing in again.

Upgrade: take a backup; stop accepting traffic (or scale API to 0); drain workers (`SIGTERM`, they finish in-flight tasks within `GW_SHUTDOWN_TIMEOUT`, and anything left is re-queued by recovery); run `gw migrate` once; start the new version. Migrations are forward-only in practice: `Down` scripts exist but drop data (for example `049` removes cached responses, `050` removes profile revisions), so rolling back across a migration means restoring the backup taken before the upgrade.

Restore order: database, then files volume, then master key in place, then `gw migrate` (no-op if at the same version), then start API and workers. A restored clone carries the source `gw.instance` identifier; give it a fresh one before running workers against it (see the F-09 note in [SECURITY.md](SECURITY.md)) so it cannot adopt or clean up the original's runner containers. Queued tasks resume; tasks that were running are re-queued by recovery and may run again, so consumers that cause side effects must use idempotency keys.

Not drilled: the isolated upgrade-and-restore drill with synthetic data required by #44 has not been executed; this section is the procedure it would follow.
