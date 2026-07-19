# Analytics Revamp — Dense MIS Terminal

**Date:** 2026-06-30
**Scope:** Visual + structural overhaul of all four analytics pages — `dashboard`, `heatmap`, `reports`, `trends` — to read as production-grade banking MIS rather than a generic AI-generated template. Data flow and backend APIs are unchanged; this is a presentation pass plus shared viz primitives.

---

## Problem

The current pages are functional but read as "AI slop / college project". The data and architecture are sound — the backend already serves rich time-series (volume, sentiment, SLA, channel mix), aging buckets, FCR/CSAT, agent productivity, a geo×category matrix, and root-cause clusters. The presentation is the problem. Concretely:

1. **Rainbow color.** 14 hardcoded `CHANNEL_COLORS`, a 3-hue sentiment stack, and raw `rgba(220,38,38,α)` heatmap cells. Indiscriminate color is the strongest "AI-generated" tell. Production bank MIS is restrained: neutral grays + one accent + semantic status only.
2. **Toy charts.** Bars float with no axis, no baseline, no scale ticks, no value labels, and no target/reference lines (e.g. no visible "SLA target 95%"). Looks like a demo, not an instrument.
3. **Card-grid sameness.** Every section is the same rounded card at the same visual weight — no hierarchy, no hero KPI strip, no dense reporting tables.
4. **Numbers without context.** KPIs lack targets, clear period-over-period framing, and good/bad cues.
5. **Ad-hoc spacing/typography** — `text-2xs`/`text-3xl` and `p-5`/`gap-3` scattered per-file with no codified scale.

## Goals

- Dense **MIS-terminal** aesthetic: high data density, tabular numbers, compact rows, minimal chrome, restrained mono-accent.
- Proper charts: axes, gridlines, tooltips, target/reference lines.
- Clear visual hierarchy: a KPI strip, then dense data panels/tables.
- Consistency: all four pages share a small set of primitives so they look like one product.
- Preserve dark mode, accessibility (axis labels, aria, focus), and existing server-fetch + revalidate behavior.

## Non-goals (deliberate)

- **No India geographic map** — needs a geo/topojson dependency; the existing geo×category matrix conveys geography. Skipped. *(Approved.)*
- **No backend/API changes.** Work with the data the gateway already returns.
- **No refactor of unrelated pages** (tickets, incidents, playbooks).

## Decisions (locked with user)

| Decision | Choice |
|---|---|
| Aesthetic | Dense MIS terminal |
| Charting | Add **Recharts** (new frontend dependency) |
| Rollout | All four pages, via shared primitives built once |
| Geographic map | Skipped |
| Channel mix | Collapse to **Top-5 + "Other"** |

---

## Foundations (built once, shared)

### 1. Palette discipline — `frontend/src/app/globals.css`

Extend the existing HSL-triplet token system (light + dark):

- `--chart-grid`, `--chart-axis` — gridline + axis stroke colors, subtle in light, dimmer in dark.
- `--cat-1` … `--cat-5` — a restrained categorical ramp (muted slate / teal / steel tones, NOT rainbow) for the few genuinely categorical series (channel mix Top-5).
- A **sequential single-hue ramp** for the heatmap, expressed as alpha over `--brand` (or a neutral→brand interpolation) — replaces the literal `rgba(220,38,38,α)`.

Rules applied in code:
- **Sentiment** uses only semantic tokens: `--success` (positive), `--muted-foreground` (neutral), `--destructive` (negative). No new hues.
- **Channel mix** → Top-5 channels by volume + an aggregated "Other", colored from `--cat-1…5` + muted. The grouping is a pure helper (see Testing).

### 2. Chart components — `frontend/src/components/charts/`

Recharts leaves, client components (`"use client"`), themed by reading CSS variables (axis/grid/series stroke + fill via `hsl(var(--token))`). Pages stay server components that fetch data and pass it as props.

- `chart-theme.ts` — shared axis/grid/tooltip/font config + a helper to resolve token colors, so every chart is consistent and dark-mode-correct.
- `TimeSeriesChart` — line/area with real X/Y axes, gridlines, tooltip, and optional `ReferenceLine` (SLA target, period average). Powers: trends volume, trends SLA-breach %, heatmap hourly volume.
- `StackedBars` — vertical stacked bars with axis + compact legend. Powers: sentiment, channel mix.
- `HBars` — horizontal bars with axis. Powers: category movers, reports aging buckets.
- All wrapped in Recharts `ResponsiveContainer` for fluid sizing.

The existing tiny inline `Sparkline.tsx` (120px, zero-dep) **stays as-is** — no reason to pull Recharts into a KPI-tile sparkline.

### 3. Layout / typography primitives — `frontend/src/components/analytics/`

- `KpiTile` — single component for every KPI strip (dashboard, reports, trends summary): uppercase label, large tabular-nums value, delta-vs-prior, optional target + status dot (good/ok/bad), optional inline `Sparkline`.
- `Panel` — lower-chrome replacement for the uniform `Card`: thinner border, tighter padding, a title row with right-aligned meta. Less rounded, denser. Wraps the shadcn `Card` internally so we keep its a11y/semantics.
- `DataTable` treatment — a shared table style (component or class set): tabular-nums, right-aligned numerics, sticky header, zebra/hover, compact rows. Used by agent productivity, SLA-at-risk, and P0 incidents lists (which become tables).
- Codify the scattered type sizes into ~4 intent classes (label / metric / metric-sm / caption) so sizing stops being ad-hoc per file.

---

## Per-page application

### Dashboard — `app/(app)/dashboard/page.tsx` (+ `loading.tsx`)
- Dense `KpiTile` strip (Tickets 24h, Resolved 24h, SLA at risk, Active incidents) with deltas + status dots.
- Operational panels: resolution mix as a labeled proportion bar; **SLA-at-risk and P0 incidents become compact `DataTable`s** (countdown, severity) instead of loose lists.
- Activity feed tightened into a denser timeline.
- `loading.tsx` skeleton updated to match the new structure.

### Heatmap — `app/(app)/heatmap/page.tsx`
- Geo×category matrix restyled with the **sequential single-hue ramp** + a **legend scale** (0 → max), axis/column labels, totals column, and surge flags retained.
- Hourly volume → `TimeSeriesChart` area with a peak marker.

### Reports — `app/(app)/reports/page.tsx`
- `KpiTile` strip with **targets** (SLA 95%, FCR, reopen rate, CSAT) and good/ok/bad coloring driven by thresholds.
- Aging buckets → `HBars` (or axis'd stacked bar) with on-time vs breached.
- Agent productivity → polished `DataTable` with a compliance-% heat cue.

### Trends — `app/(app)/trends/TrendsView.tsx`
- Summary → `KpiTile` (delta + sparkline).
- Volume → `TimeSeriesChart` line+area with a period-average reference line.
- Sentiment → `StackedBars` using semantic tokens only.
- SLA breach % → `TimeSeriesChart` with a **95% reference line**.
- Channel mix → `StackedBars`, **Top-5 + Other**, restrained palette + legend.
- Root-cause cluster cards tightened: solid `Panel` background (no 60%-opacity wash), clear single-row metric strip, severity-driven left accent, AI-narrative block with clear provenance label. Refresh/revalidate behavior unchanged.

---

## Architecture / data flow

Unchanged: each page is an async server component that fetches via `lib/api.ts` and renders. The only structural change is that chart rendering moves into **client leaf components** under `components/charts/` (Recharts needs the browser for `ResponsiveContainer`), fed entirely by props serialized from the server fetch. No client-side data fetching is introduced.

## Dependency change

Add `recharts` (React 18 / Next 14.2 compatible) to `frontend/package.json`. Per repo convention, prefer adding the install to the Makefile/`make` surface rather than ad-hoc; if a frontend install target doesn't exist, document the `npm i recharts` step in the PR.

## Error / loading states

- Keep existing server error boundaries; each `Panel` degrades to an empty-state row ("No data for this window") rather than a blank box.
- Charts render a flat baseline / empty-state for empty or single-point series (matching current Sparkline behavior).

## Testing

- Charts are visual → verify with `next build` (no SSR/client errors) and by running the app in light + dark mode.
- The only real logic is the **channel Top-5 + Other grouping + palette mapping** → one small `assert`-based self-check (`test_*` or a `demo()`), no framework.

## Risks

- Recharts SSR: must mark chart components `"use client"`; pages stay server components. Mitigated by the leaf-component boundary above.
- Dark-mode theming: Recharts takes colors as props, not classes → the `chart-theme` helper must resolve CSS-variable colors at render; verify both themes.
