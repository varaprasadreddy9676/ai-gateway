# Frontend guide

The console is a React + TypeScript single page app in `web/src`. `router.tsx` declares routes below `/console` and lazy-loads screen modules; screen components live in `ui/Console.tsx`; `api.ts` is the only HTTP client and normalizes gateway error envelopes; React Query owns remote state. `styles.css` is the semantic light/dark theme and component layer. `target-editor.ts` contains pure ordered-target helpers. Keep admin credentials in browser storage only; never commit credentials or bundle provider secrets. Build output goes to `web/dist` and is embedded by `web/console.go`; retain `web/dist/NOT_BUILT.txt` for unbuilt checkouts.

## Conventions and adding a screen

Use strict TypeScript, query hooks for server state, URL search state for shareable filters, RHF + Zod for nontrivial forms, and semantic CSS variables. Every screen needs loading skeletons, actionable empty states, inline errors, and explicit unavailable/degraded states. Status always has an icon and text. Use drawers for inspection and dialogs for short flows. Keep partial stream output on error; cancel streams and requests when leaving. Do not present missing API values as zero or add controls without a real endpoint.

To add a screen: add a lazy-capable screen component in `ui/` (split `Console.tsx` when it grows), register its route in `router.tsx`, add its grouped navigation link, query through `api.ts`, and use the design tokens in `styles.css`. Add focused Vitest coverage for pure logic/API handling and a mocked Playwright journey for the main operator path. Run `npm run build`, `npm test`, and `npm run test:e2e`.

## Pinned direct dependencies and licenses

All versions below are exact in `package-lock.json`. Runtime: React 19.3.1 (MIT), React DOM 19.3.1 (MIT), Vite 8.4.2 (MIT), Tailwind CSS Vite 4.3.5 (MIT), Base UI 1.9.0 (MIT; shadcn-style primitive base), TanStack Router 1.171.0 / Query 5.108.7 / Table 9.3.1 (MIT), Recharts 3.11.3 (MIT), React Markdown 10.1.0 and remark-gfm 4.0.1 (MIT), Lucide React 1.89.0 (ISC), React Hook Form 7.93.0 (MIT), Zod 4.6.7 (MIT), resolvers 7.0.13 (MIT), Sonner 2.0.8 (MIT), Geist Sans and Geist Mono font files 5.3.1 (SIL OFL 1.1). Development: TypeScript 5.9.3 (Apache-2.0), Vitest 5.1.2 (MIT), Playwright 1.65.2 (Apache-2.0), Vite React plugin 6.3.1 (MIT), jsdom 31.0.1 (MIT), React type packages 19.3.2 / 19.2.3 (MIT).
