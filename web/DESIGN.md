# Gateway Console Design System

Plain-CSS, dark-first design system for the `ai-gateway` console (`web/src/`). All utility/component classes are prefixed with `g-` so they never collide with legacy styles.

## 1. Themes & Tokens (`web/src/styles/tokens.css`)

- **Theme modes**: `system` (default), `dark`, `light`, persisted under `gateway.theme` and resolved before first paint in `index.html` and `lib/useTheme.ts`.
- **Surfaces**:
  - Dark: `--surface-0` (`#0B1020`), `--surface-1` (`#11172A`), `--surface-2` (`#171F36`), `--surface-3` (`#1E2845`), `--surface-glass` (translucent blur).
  - Light: `--surface-0` (`#F8FAFC`), `--surface-1` (`#FFFFFF`), `--surface-2` (`#F1F5F9`), `--surface-3` (`#E2E8F0`).
- **Borders**: 1px hairline borders via `--border`, `--border-subtle`, `--border-strong`.
- **Text & Contrast**: `--text`, `--text-2`, `--text-3` calibrated to maintain `>= 4.5:1` contrast across surfaces in both themes.
- **Accent**: Electric indigo -> violet gradient (`--accent-gradient`) reserved for primary actions, active navigation/tab indicators, and focus rings (`--ring`).
- **Status colours**: `--success`, `--warn`, `--danger`, `--info` used strictly for status, always paired with an icon and text label (never colour alone).
- **Typography**: Inter with Geist Variable / system fallback (`--font-sans`); Geist Mono (`--font-mono`) for code, tokens, and IDs. Scale: `12 / 13 / 14 / 16 / 20 / 28` px.
- **Spacing & Radii**: 4/8 px spacing (`4, 8, 12, 16, 20, 24, 32`); radii `8 / 12 / 16` px (`--radius-sm/md/lg`).

## 2. Components (`web/src/components/index.ts`)

- **Actions**: `Button` (`primary | secondary | ghost | danger`), `IconButton` (requires `aria-label`).
- **Containers**: `Card` (`plain | interactive | hero-gradient`), `PageHeader` (title, description, breadcrumbs, action slot).
- **Overlays**: `Sheet` (right-side drawer via Base UI Dialog + spring), `Dialog`, `ConfirmDialog` (replaces `window.confirm`).
- **Forms**: `Field`, `TextInput` (supports `allowReveal`), `SearchInput`, `Select` (Base UI combobox + listbox), `SegmentedControl`, `Switch`.
- **Status & Feedback**: `Badge`, `StatusPill` (icon + label + dot; pulse only when `running`), `Skeleton` / `SkeletonList`, `EmptyState`, `ErrorCard` (inline card + retry).
- **Data & Code**: `StatCard` (count-up animation + delta + sparkline), `Sparkline` (Recharts, no axes), `CodeBlock` (tabs + copy feedback), `CopyText`, `ProviderMark`, `Kbd`, `Tabs`.

## 3. Motion Rules

- Keep durations between `150–300 ms` with `ease-out` entrances (`cubic-bezier(0.16, 1, 0.3, 1)`).
- Page transitions: 180 ms fade + 6 px rise; never block pointer or keyboard input.
- Interactive cards lift `-1px` with elevated shadow on hover.
- Tab underlines, segmented pills, and active sidebar indicators share `motion` `layoutId`.
- Sheets and dialogs enter with spring physics; status dots pulse **only** for `running`.
- Always honour `prefers-reduced-motion` via `<MotionConfig reducedMotion="user">` and CSS overrides in `tokens.css`.

## 4. Writing & Simplicity Rules

- **One primary action per screen**; secondary actions use `secondary` or `ghost` buttons.
- **Names first**: show human-readable names on every row; render IDs only as small copyable `CopyText`.
- **Plain language**: explain any technical concept in one clear line; errors state the cause and offer a Retry action.
- **Empty states**: always explain what the section is for and provide the next action.
- **Prefer sheets over modal stacks** and cards over wide overflowing tables.
- **No horizontal scroll** at `375 / 768 / 1024 / 1440` px; mobile (`< 768px`) uses a 5-tab bottom bar + More sheet.
