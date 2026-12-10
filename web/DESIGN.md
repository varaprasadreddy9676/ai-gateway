# Gateway Console Design System

Unified Soft 2 design system for the `ai-gateway` console (`web/src/`), built on [`designme.dev`](https://designme.dev/) (`data-style="soft"`) and [`libraries.dev`](https://libraries.dev/) (`thinking-orbs`, `border-beam`).

## 1. Themes & Tokens (`web/src/components/designme/designme.css` + `web/src/styles/tokens.css`)

- **Theme modes**: `system` (default), `dark`, `light`, persisted under `gateway.theme` and resolved before first paint in `index.html` and `lib/useTheme.ts`.
- **Style attribute**: `<html data-style="soft">` with `<html data-theme="light|dark">` and `color-scheme: light dark`.
- **Surfaces**:
  - Light: `--dm-page` (`#f7f7f7`), `--dm-stage` (`#fafafa`), `--dm-surface` (`#ffffff`), `--dm-raised` (`#ffffff`).
  - Dark: `--dm-page` (`#111111`), `--dm-stage` (`#1c1c1c`), `--dm-surface` (`#262626`), `--dm-raised` (`#363636`).
- **Elevation & Borders**: Hairline shadows (`--dm-shadow` on cards, `--dm-shadow-lift` on interactive hover, `--dm-shadow-pop` on popovers/dialogs); neutral field edges (`--dm-field-line` stepping up to `--dm-field-line-strong` on focus) and neutral grey keyboard focus rings (`--dm-focus`).
- **Accent**: Native Soft 2 blue (`--dm-accent: #116ff8`, `--dm-on-accent: #ffffff`, `--dm-accent-fg`, `--dm-accent-mark`, `--dm-accent-bg`) reserved for primary actions, active toggles/tabs, and selected states.
- **Status colours**: `--dm-ok`, `--dm-warn`, `--dm-bad` (and `-bg` / `-mark` variants) always paired with an icon and text label.
- **Typography**: Self-hosted Geist Variable / Inter fallback (`--dm-sans`); Geist Mono Variable (`--dm-mono`) for code, tokens, and IDs, with tabular numerals (`.dm-num`).
- **Geometry**: 4px spacing scale; squircle corners (`@supports (corner-shape: squircle)`) scaled consistently across both `.dm-*` and `.g-*` surfaces.

## 2. Components (`web/src/components/index.ts`)

- **Designme.dev AI & Operational Components (`web/src/components/designme/`)**:
  - `LiveStatusPill` (`status-pill`), `Thinking` (`thinking`), `TraceView` (`trace-view`), `HealthScore` (`health-score`), `TerminalStream` (`terminal-stream`), `Banner` (`banner`), `AnswerActionBar` (`answer-action-bar`), `Composer`, `LiveAnswer`, `AttachmentTray`, `SegmentedControl`, `SearchInput`, `StatCards`, `Tooltip`.
- **Libraries.dev AI Effects**:
  - `ThinkingOrb` (`thinking-orbs`): Used strictly for active operations waiting `>= 2s` (Playground waiting state, active Task Trace, active login/test checks, active Home queue).
  - `BorderBeam` (`border-beam`): Used strictly on the working Playground composer when a run exceeds `3s`, respecting `prefers-reduced-motion` and explicit light/dark `theme`. Never placed on the same or neighbouring element as `ThinkingOrb`.
- **Gateway Console Primitives (`web/src/components/*.tsx`)**:
  - `Button`, `IconButton`, `Card`, `PageHeader`, `Sheet`, `Dialog`, `ConfirmDialog`, `Field`, `TextInput`, `SearchInput`, `Select`, `SegmentedControl`, `Switch`, `Badge`, `StatusPill`, `Skeleton`, `EmptyState`, `ErrorCard`, `StatCard`, `Sparkline`, `CodeBlock`, `CopyText`, `ProviderMark`, `MarkdownView`, `Kbd`, `Tabs`.

## 3. Motion & Accessibility Rules

- Respect `prefers-reduced-motion` across CSS (`tokens.css`), Motion (`<MotionConfig reducedMotion="user">`), `designme.dev` hooks, and `BorderBeam`.
- Skip-to-content link (`#main-content`), distinct `<nav>` landmarks (`Primary`, `Mobile`), and synchronized document titles (`<Page> | gateway console`).
- One primary action per screen; human-readable names first with copyable IDs via `CopyText`; no horizontal overflow across `375 / 768 / 1024 / 1440` px.
