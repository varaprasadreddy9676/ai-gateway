# Execution templates (`/v1/templates`)

A template is a named, versioned recipe: a profile, instruction text with typed `{{parameters}}`, an optional output schema and the mount aliases it requires. The caller writes the domain instructions; the gateway only substitutes validated values.

Lifecycle: `POST /v1/templates` (creates the template and draft version 1), `POST /v1/templates/{id}/versions` (new draft), `.../versions/{n}/validate`, `.../publish`, `.../retire`, `GET /v1/templates[/{id}]`. A published version is immutable (a database trigger refuses edits) and a retired one cannot be revived.

Running: `POST /v1/tasks` with `{"template":{"id"|name,"version"?,"parameters":{...}},"input":{"workspaces":[...]}}`.

- The version is resolved **before queuing**; only published versions run. Without `version` the highest published one is used, so **rollback for new requests is retiring the bad version**. Pin `version` to be unaffected by later publishes.
- `profile`, `input.instructions` and `output_schema` cannot be supplied alongside a template (`template_override`). The only inputs are declared parameters (unknown, missing, mistyped or over-long values are 400) and the workspace mounts the template names (a missing or extra alias is 400). There is no task field through which a template request could add tools, network access or privileges.
- Substitution is single-pass: a value containing `{{other}}` stays literal text.
- The task input records `template: {id, version, template_digest, effective_digest}`; the effective digest covers the definition and the rendered instructions.

Not done: per-template limits (timeout, cost ceiling) beyond what the profile enforces, the digest on attempts and artifacts (it is on the task input only), a migration helper for inline clients, template-level output-schema evolution rules, a console editor.

## Limits, provenance and migration

**Per-template limits.** A version may carry `limits: {max_runs_per_hour, max_mount_bytes}` (zero or absent means no template limit; gateway-wide limits still apply). They are part of the immutable, digested definition. `max_runs_per_hour` counts this application's tasks from the template in the last hour and returns `429 template_rate_limited` with `Retry-After: 3600`; `max_mount_bytes` rejects a submission whose mounted workspaces exceed it with `413 template_mounts_too_large`. Both are checked before anything is queued.

**Provenance.** Every task from a template stores `input.template` (`id`, `version`, `template_digest`, `effective_digest`). `GET /v1/tasks/{id}/artifacts` returns the same values as `X-Template-Id`, `X-Template-Version`, `X-Template-Digest` and `X-Template-Effective-Digest` headers, and the admin task detail includes a `template` field, so an output can be traced to the exact recipe and rendered instructions. Attempts do not carry a separate copy: they belong to one task and so to one template reference.

**Migration helper.** `GET /v1/templates/{id}/diff?from=N&to=M` reports `backward_compatible`, the `breaking` changes (new required parameter or mount, removed parameter or mount, changed type, newly required parameter, smaller `max_length`) and other `changes`. A caller written for `from` works against `to` only when `breaking` is empty. It does not rewrite callers.
