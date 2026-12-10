# Console design system

## Direction

The console follows **Quiet Infrastructure**: restrained, information-dense, and calm under operational pressure. It uses neutral surfaces, clear alignment, and subtle borders. Provider identity may use provider colors; every other color communicates a semantic state. The interface remains independent of consuming applications.

Avoid gradients, glow, glass effects, oversized cards, decorative icons, nested cards, gratuitous pills, excess whitespace, marketing copy, and animation that does not explain a state change.

## Tokens

Use semantic CSS variables. Components must not hard-code palette values.

| Token | Light | Dark |
| --- | --- | --- |
| canvas | `#FAFAFA` | `#101113` |
| surface | `#FFFFFF` | `#18191C` |
| surface-2 | `#F4F4F5` | `#202125` |
| border | `#E4E4E7` | `#2C2E33` |
| text | `#18181B` | `#F4F4F5` |
| text-2 | `#71717A` | `#A1A1AA` |
| primary | `#202329` | `#F4F4F5` |

Status tokens are semantic: success (green), warning (amber), error (red), running/info (blue), inactive (grey), tuned for AA contrast in both themes. Provider identity colors are reserved for provider marks. Theme preference offers Light, Dark, and System; System follows `prefers-color-scheme`.

## Type

Use Geist Sans for interface text and Geist Mono for endpoints, IDs, code, JSON, logs, configuration, and token counts. Use tabular numerals for metrics.

| Element | Size / weight |
| --- | --- |
| Page heading | 24 / 600 |
| Section heading | 16–18 / 600 |
| Dialog heading | 18 / 600 |
| Body | 14 / 400 |
| Navigation | 13–14 / 500 |
| Table | 13 / 400 |
| Label | 13 / 500 |
| Metadata | 12 / 400 |
| Metric | 26–30 / 600 |

## Spacing and shape

Use a 4 px base scale. Page padding is 24–32 px; section spacing 24 px; component gaps 8, 12, or 16 px. Header height is 52 px. Sidebar width is 220 px expanded and 56 px collapsed. Navigation rows are 34–36 px; buttons 36 px; inputs 36–40 px; table rows 42–44 px (36 px compact). Drawers are 480–640 px. Use 6–8 px radius for controls and 10–12 px for dialogs.

## Components

- **ApplicationShell / SidebarNavigation:** 52 px header, grouped routes, remembered collapsed state, mobile navigation drawer, theme control, command palette, health state, admin menu.
- **PageHeader:** title, short operational description, one primary action, aligned filters; breadcrumbs only on nested detail pages.
- **StatusIndicator:** icon and readable label; never color alone. Separate authentication status from execution health.
- **ProviderIcon:** small simple SVG marks for Codex, Claude Code, and Antigravity; generic neutral mark for unknown providers.
- **DataTable / FilterBar:** consistent row heights, keyboard reachable sorting and actions, sticky heading where useful, horizontal scrolling on narrow screens, server-backed filters where available.
- **EmptyState / ErrorState:** explain the condition and give a useful next action. Errors retain the backend reason, affected operation, and recovery guidance; technical details may be expanded.
- **DetailDrawer / ConfirmDialog:** drawers for inspection, dialogs for brief actions. Do not nest modals. Destructive confirmation names the consequence.
- **CodeBlock / JSONViewer:** monospace, copy action with accessible label, bounded scrolling, secrets never displayed again.
- **ExecutionTimeline:** real event sequence only; verbose payloads collapsed. Preserve partial output when a stream fails and label it incomplete.
- **ConversationComposer:** multiline prompt, attachments where supported, keyboard submission, Stop while running, disabled duplicate submission.

Compose small primitives rather than creating highly configurable all-in-one components. Use TanStack Query for server state and URL state for shareable filters. Keep forms' input on failure and warn before discarding edits.

## Interaction and states

Use 120–200 ms transitions for menus, drawers, dialogs, sidebar, and status changes; respect reduced motion. Toasts are for short confirmations only. Important failures remain inline. Long operations show named stages; percentages appear only when the backend reports them. Loading uses skeletons, background refreshes do not blank a populated view, and every empty state offers a next action. Degraded states distinguish database, worker, provider, authentication, network, rate-limit, and partial outage conditions. Unsupported operations are clearly unavailable and have no fake action button.

### Round 2 screen patterns

- Use Base UI Select controls at a consistent 36 px height for theme, filters, and form choices. Keep helper text below its field label.
- The desktop sidebar remains pinned from the 52 px header to the bottom of the viewport, including on long pages. Mobile uses the navigation drawer.
- Display provider engines as Codex, Claude Code, and Antigravity. Account connection labels are Connected, Authentication required, Rate-limited, Cooling down, Unreachable, Disabled, and Unknown. A missing system endpoint means health is Unknown in amber; red is reserved for a confirmed unhealthy result.
- Applications use detail tabs for General, Allowed accounts, API keys, Integration, and Activity. Full API key material appears only in the create response and is never reloaded from the API.
- Activity task inspection is a drawer with backend-reported events and attempts. Usage time series and dimensional bars use only returned records; an absent endpoint or dimension is labeled Unavailable.
- The first-run wizard stores its current step in browser storage, offers a skip action at each step, and links to the real account, profile, playground, and application workflows.
- The overview and account detail pages prefer the admin detail endpoints. A 404 is an explicit unavailable state, not a zero-valued metric.

## Accessibility

Target WCAG 2.2 AA. Provide keyboard navigation, visible focus, managed dialog focus, live status announcements, sufficient contrast in both themes, and reduced-motion behavior. Drag reorder must also have Move up / Move down controls. Every icon-only button has an accessible name and tooltip. Tables, status, errors, and progress remain understandable without color.

## Do / don't

**Do:** use semantic tokens; keep operational information scannable; show real API results; label unknown and unavailable states honestly; preserve partial stream output; use provider marks only to identify providers.

**Don't:** fabricate metrics, engine capabilities, progress, health, or service actions; expose provider secrets in frontend JavaScript; use color as the sole status cue; add decorative gradients, illustrations, or generic sparkle iconography to operational screens.
