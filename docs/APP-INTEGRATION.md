# Integrating an application

The gateway has one job: execute an agent/model task reliably and return a result. Applications own
their product logic, prompts, schemas, workspaces and provider-specific adapters.

## The boundary

| The application owns | The gateway owns |
| --- | --- |
| Product UI and workflows | Account sign-in and credential storage |
| Prompts, output schemas, validation | Model/profile routing and fallback |
| Repository checkout, files and evidence | Sandboxed execution |
| GitLab/GitHub/Jira credentials | App keys, quotas, budgets and usage |
| App-side adapter or SDK | Task queue, cancellation and logs |
| App deployment and migrations | Gateway deployment, workers and database |

An application is a **tenant** of the gateway, represented by data:

- an application record and `gwk_...` key,
- one or more profiles,
- optional account allowlists, budgets and limits.

None of that requires gateway code.

## Adding an application

1. Create the application and key with the admin API or console.
2. Create a profile whose targets are the engines/accounts it may use.
3. Allow those accounts on the application if you use an allowlist.
4. Call `/v1/tasks` or `/v1/chat/completions` with the app key.
5. Keep any app-side adapter, SDK or bridge in the **application's repository**.

That is the whole integration. No gateway release is needed for a new app.

## Changing an application

Prompts, schemas, review policy, UI, data model, deployment and app-side adapters change entirely
inside the application repository. If the change still fits the task/model API, the gateway is
untouched.

Examples that **do not** require a gateway change:

- a new prompt or review workflow;
- a new output schema;
- a new repository layout or workspace path under the configured root;
- a new agent strategy inside the app (single/fallback/parallel);
- a new app-side SDK, bridge or command;
- another GitLab project, tenant or environment;
- a new app entirely.

## When a gateway change is legitimate

Only when the capability is **generic and useful to more than one app**, for example:

- a new engine or model provider;
- a new generic task capability (streaming, cancellation, artifacts);
- a new generic auth/quota/observability feature;
- a security or reliability fix.

App names, app-specific paths, prompts, schemas and one-off compatibility shims must not enter the
gateway codebase. Put them in the application.

## API contract

The public integration surface is:

- `/v1/tasks` — agent/CLI work with workspace, schema, session and cancellation;
- `/v1/chat/completions`, `/v1/embeddings`, image generation and transcription;
- `/v1/sessions`, `/v1/models`, files and artifacts;
- `/admin/v1/*` for operator provisioning only.

`/v1` is the compatibility boundary. Additive fields are safe. A breaking change needs a new version
or a migration plan; do not silently change request/result shapes.

Use `Idempotency-Key` on task submission and poll `GET /v1/tasks/{id}` (or stream events). The
synchronous `?wait=` form is capped at 120 seconds and is unsuitable for long agent runs.

## Workspaces

Workspace roots are deployment configuration, not app code:

- `GW_WORKSPACE_ROOT` is read-only;
- `GW_WORKSPACE_RW_ROOT` is writable;
- an app may only use workspaces if `allow_workspaces` is enabled;
- writable work also requires `allow_workspace_writes`.

The application owns the checkout and passes a path **relative** to the configured root. The agent
sees it at `/workspace`. Never put an app-specific workspace root or path into gateway source.

If the gateway and app run as different Unix users, grant read access to the app's workspace root
with an ACL or a shared group; do not copy the workspace into the gateway for every task.

## Profiles and accounts

Profiles are data, so an app can choose a model, effort, account order, timeout and fallback without
a gateway change. Use a distinct profile per app/purpose so budgets, concurrency and usage remain
attributable:

```text
app-review      → Codex subscription account
app-verify      → independent profile/account
app-chat        → API model
```

Keep provider credentials only in the gateway. The app should hold only its `gwk_...` key.

## App-side adapter rule

If an app needs an adapter, bridge, CLI wrapper or SDK, it lives in the app repository and talks to
the public API. The gateway repository contains no app names, app paths, prompts or adapters.

This keeps the gateway stable and lets each app change independently.

## Operational expectations

- The app should check `/readyz` and fail closed or degrade visibly.
- Treat 401/403 as configuration errors, 429 as capacity, and terminal task failures as execution
  failures.
- Record the gateway task ID in app logs so operators can correlate app and gateway traces.
- Keep app keys scoped to one application; never reuse a key between apps.
- Rotate app keys through the gateway console without changing gateway code.

## Anti-patterns

- Adding an app-specific endpoint or branch to the gateway.
- Putting an app's GitLab token, prompts or repository paths in gateway config.
- Hardcoding an app's account/profile in gateway source.
- Copying a repository per task when a read-only mount would do.
- Using the admin token from an application; apps only use `gwk_...` keys.
