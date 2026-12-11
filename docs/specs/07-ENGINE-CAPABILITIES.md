# 7. Engine capabilities and target compatibility

Status: proposed. Priority: follow-up.

## Goal

Profiles only route to targets that can actually run the request: structured output, tools, vision,
context/output limits, reasoning effort, speed, sessions, writable workspace. The gateway rejects an
incompatible target before consuming provider quota, and the console shows why.

## Backend

Extend the engine registry descriptor (already has `kind`, config schema, capabilities):

```ts
type EngineCapabilities = {
  structuredOutput: boolean;
  tools: boolean;
  vision: boolean;
  sessions: boolean;
  interactiveInput: boolean;
  workspaceWrite: boolean;
  reasoningEffort: boolean;
  maxContextTokens?: number;
  maxOutputTokens?: number;
  speed?: boolean;
};
```

- Populate from adapter metadata, not app names.
- Account model records may add per-model overrides (`context_window`, `max_output`, `tools`, `vision`).
- `GET /v1/models` and `/admin/v1/models` return capabilities per model.
- Profile target creation/update validates the engine exists and supports the profile's requested
  capabilities; store the explicit requirement list.
- Task submission:
  - derive requirements from input (`output_schema` ⇒ structuredOutput, files/images ⇒ vision,
    tools, workspace_write, effort/speed),
  - filter targets by capability,
  - if none, return `422 incompatible_profile` with `details.required` and
    `details.missing_by_target` (no secrets).
- Fallback only across compatible targets.
- Session creation pins engine/account; if the session target is incompatible, fail at creation, not
  mid-run.

## Frontend

- Accounts/Models: capability badges (`JSON`, `Tools`, `Vision`, `Sessions`, `Long context`).
- Profile target editor: disable incompatible models; show a warning row listing missing capabilities.
- Profile validation before save; server errors rendered inline.
- Task submission error `422 incompatible_profile` explains the requirement and suggests compatible
  profiles/models.
- Playground: hide/disable tool/vision controls when the selected target lacks them.

## Tests

- Registry capability serialization and `/models`.
- Profile target validation rejects missing structured output/vision.
- Task with schema/vision/tools routes only compatible targets; no fallback to incompatible.
- Session pinning failure at create.
- Frontend disabled badges/errors; OpenAPI.

## Rollout

1. Descriptor + API fields (additive).
2. Validation and task rejection.
3. UI badges/editor.
4. Per-model overrides.
