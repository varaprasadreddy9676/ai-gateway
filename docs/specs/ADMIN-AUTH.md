# Admin authentication and roles

Status: proposed. Priority: before broad multi-operator use.

## Goal

Replace the single shared admin token as the only operator identity with OIDC/SSO and scoped roles,
while keeping a break-glass admin token for recovery. Application keys are unchanged; apps never use
operator auth.

## Backend

### Roles

| Role | Read | Manage accounts | Manage apps/keys/profiles | Manage budgets/settings | Audit | Break-glass |
| --- | --- | --- | --- | --- | --- | --- |
| `viewer` | yes | no | no | no | read | no |
| `operator` | yes | yes | yes | no | read | no |
| `admin` | yes | yes | yes | yes | read | yes |
| `app-owner` (optional) | own app | no | own app keys/allowlist | no | own app | no |

- Default with no OIDC: existing admin token maps to `admin` for compatibility.
- `GW_ADMIN_TOKEN_BREAK_GLASS=true|false`; token only accepted when enabled and audited.
- Group→role mapping from OIDC claims (`groups`, configurable); default deny.
- Role checks live in middleware/handlers, not only the UI.
- The audit actor is the OIDC subject/email, not `admin`.

### OIDC

Config:

```text
GW_OIDC_ISSUER
GW_OIDC_CLIENT_ID
GW_OIDC_CLIENT_SECRET
GW_OIDC_REDIRECT_URL
GW_OIDC_SCOPES=openid profile email groups
GW_OIDC_GROUP_CLAIM=groups
GW_OIDC_ROLE_MAP={"gateway-admins":"admin","gateway-operators":"operator","gateway-viewers":"viewer"}
GW_SESSION_SECRET
GW_SESSION_TTL_HOURS=12
```

Use Authorization Code + PKCE; validate issuer/audience/nonce/state; store only the session ID in an
HttpOnly, Secure, SameSite=Lax cookie. CSRF token for state-changing browser requests. Rate-limit
login/callback. No OIDC tokens in browser localStorage.

### Sessions API

- `GET /admin/v1/me` → `{ subject, email, name, role, auth_method, expires_at }`.
- `POST /admin/v1/auth/logout`.
- `GET /admin/v1/auth/config` → `{ oidc_enabled, break_glass_enabled }` (public, no secrets).
- Existing admin token path remains for CLI/API; it is `admin` and audited as `auth_method=token`.

### Enforcement

- `viewer`: GET only; all writes 403 `forbidden`.
- `operator`: account/app/key/profile writes; no settings/budget/OIDC config.
- `admin`: all.
- `app-owner`: scoped by `applications.id`; deny cross-app reads/writes; never access accounts.
- Deny by default for unknown roles.

## Frontend

- Login page: "Sign in with SSO" when configured; break-glass token field only if enabled; clear
  error states for callback failure/expired session.
- User menu: name/email, role badge, sign out.
- Route guards: redirect unauthenticated to `/login`; 403 page for missing role.
- Hide/disable actions the role cannot perform; never rely on hiding for security.
- `viewer` sees read-only pages; `operator` hides budget/settings; `app-owner` only own app routes.
- Session expiry: show a banner and re-auth without losing unsaved form state where practical.
- Audit page shows actor as email/subject, not `admin`.

## Tests

- OIDC happy path, invalid state/nonce, expired session, group→role mapping.
- Role matrix per endpoint (table-driven); 403 for writes; scoped app-owner.
- Break-glass enabled/disabled; audit actor.
- CSRF rejection; cookie flags; no token in URL after callback.
- Frontend guards and disabled actions; session expiry.

## Rollout

1. Role middleware + `viewer`/`operator`/`admin` with token compatibility.
2. OIDC login and session.
3. Console login/user menu/guards.
4. Optional app-owner scope.
5. Disable token by default only after break-glass procedure is documented.
