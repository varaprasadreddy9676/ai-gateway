# Console frontend

The console is a React + TypeScript single-page app in `web/`, embedded in the gateway binary (`web/console.go`) and served at `/console`.

## Layout

| Path | What lives there |
| --- | --- |
| `web/src/app/` | App frame: `Shell` (sidebar, top bar, status), `CommandPalette` (⌘K), `AdminGate` (admin-token sign-in). |
| `web/src/pages/` | One file per screen: Home, Accounts, Account detail, Apps, App detail, Profiles, Playground, Activity, Task trace, System. System has Services, Sessions, Logs, Settings (runtime configuration) and Setup tabs. Page-specific helpers sit in a folder next to the page. |
| `web/src/components/` | The reusable component library (buttons, cards, sheets, tabs, status pills, code blocks, …). Pages use only these. |
| `web/src/lib/` | Formatting helpers, engine/health labels, theme, admin-token storage. |
| `web/src/styles/` | `tokens.css` (design tokens, light and dark) and `app.css` (component styles). |
| `web/src/api.ts` | The only HTTP client. It normalises the gateway's error envelope. |
| `web/src/router.tsx` | Routes below `/console`; screens are lazy-loaded and warmed at start. |

The design system (direction, tokens, motion and writing rules) is in [web/DESIGN.md](../web/DESIGN.md). Follow it when adding or changing a screen.

## Working on it

- Install: `cd web && npm ci`. Run against a gateway on `127.0.0.1:8080`: `npx vite` (the dev server proxies `/admin` and `/v1`).
- Add a screen: create `web/src/pages/<Name>Page.tsx`, register its route in `router.tsx`, add a navigation entry in `app/Shell.tsx` and the command palette, query through `api.ts`, and build it from `components/`.
- Everything an operator needs should be reachable here: account sign-in, credentials, advanced config JSON, limits/priority, budgets, webhooks, workspace permissions, sessions, tasks, requests and runtime configuration. If a backend admin route has no console surface, treat that as a gap.
- Keep admin credentials in browser storage only. Never commit credentials or bundle provider secrets.
- Checks: `npm run build`, `npx tsc --noEmit`, `npm test` (Vitest) and `npm run test:e2e` (Playwright, mocked API). The e2e run also regenerates `web/screenshots/`.
- Build output goes to `web/dist` and is embedded by `web/console.go`; keep `web/dist/NOT_BUILT.txt` so unbuilt checkouts still compile.
