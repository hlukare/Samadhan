# Analytics BI Layer — Filters · Drill-down · Scoped Export

**Date:** 2026-06-30
**Branch:** `feat/analytics-bi-layer`
**Builds on:** `2026-06-30-analytics-revamp-design.md` (the visual/MIS pass — already done). This spec adds the **interaction layer**: a PowerBI-style global filter, hierarchy drill-down, and entity-scoped export across all four analytics pages.

---

## Problem

The four analytics pages (`dashboard`, `trends`, `reports`, `heatmap`) look like bank MIS now, but they are **static**: each is one pre-baked summary fetched with a single `days` param. No filtering, no drill-down, no export-by-entity. The core PS (the dashboard) needs to answer "show me UPI complaints in Pune for WEALTH customers, last 30 days, drill to the branch, then to the customer, then export that" — none of which is possible today.

The data model already supports all of it: `tickets` carries `category, sub_category, product, severity, channel, assigned_to, geo_state, geo_city, branch_id, customer_id`; `branches(city, state, region, parent_id)` gives a geo hierarchy; `customers(tier, home_branch_id, home_city)` gives segmentation. The gap is purely the API + frontend interaction layer.

## Goals

- One **global filter lens** (URL = state) shared across all four pages.
- **Hierarchy drill-down** by clicking chart elements (cross-filter + level-descent).
- **Entity-scoped export**: PDF (print) + CSV for the current filter scope (a branch, a city's branches, an agent, a customer, a tier segment).
- Server-side, injection-safe filtering. Consistent, reusable primitives so all four pages behave identically.

## Non-goals (YAGNI)

- Churn / "flight-risk" heuristic — **deferred** to a future spec (customer drill + tier segment ARE in scope; the scoring model is not).
- Saved filter presets / per-user dashboards.
- Real-time push (existing `force-dynamic` / revalidate stays).
- India geo map (the geo×category matrix conveys geography).
- New chart library (Recharts `^3.9.0` already installed).

---

## Decisions (locked with user)

| Decision | Choice |
|---|---|
| Data architecture | **Server-side filter params**; URL query string is the single source of truth |
| Filter scope | **Global shared filter bar** across all 4 pages (persists via URL) |
| Dimensions | date · geo(`state→city→branch`) · `agent` · `customer` · `tier` · `category(→sub_category)` · `channel` · `severity` |
| Drill | **cross-filter + hierarchy drill**; terminal level → ticket/customer list |
| Export | **PDF** (print-optimized route + `window.print()`) + **CSV** (Go stream), both scoped to current filters |
| Customer level | tier as segment filter + customer as deepest drill level (no churn model) |
| Sequencing | **dashboard-first vertical slice** → trends → reports + heatmap |

### Export decision — revised after reading the code

The Annexure-A PDF path is **reportlab in the Python `ai-service`** (a fixed-format regulatory doc uploaded to MinIO). Reusing it for analytics would mean re-implementing every analytics SQL query + chart in Python — inconsistent and large. **Instead: PDF export = a print-optimized frontend route (`/<page>/print?<filters>`) + `window.print()`.** The PDF *is* the on-screen report (same Recharts, same fonts), zero new dependencies. CSV is a trivial Go stream from the gateway.

---

## Architecture

### Filter model (single source of truth)

A typed `AnalyticsFilters` object ⇄ URL query string, e.g. `?days=30&state=Maharashtra&city=Pune&branch=<id>&category=upi&sub=...&channel=whatsapp&severity=P0&agent=<id>&customer=<id>&tier=WEALTH`.

- **Frontend:** one parse/serialize module (`lib/analytics-filters.ts`) — `parse(searchParams) → AnalyticsFilters` and `toQuery(filters) → string`. Round-trip tested.
- **Backend:** mirror parser `parseFilters(r *http.Request) → filters` + `whereClause(f) → (sqlFragment string, args []any)` that every analytics query AND-composes. **Parameterized args only (`$1,$2…`)** — no string interpolation. `group_by` resolves through a **whitelist** map (column name → SQL expression); unknown values rejected.

### Backend (Go gateway)

New shared file `backend/cmd/gateway/analytics_filter.go`:
- `analyticsFilters` struct + `parseFilters(r)`.
- `whereClause(f, startArgIdx) (sql string, args []any)` — composable predicate.
- `groupByColumn(key string) (sqlExpr string, ok bool)` — whitelist: `state|city|branch|agent|customer|category|sub_category|channel|severity`.
- Go test (`analytics_filter_test.go`, testcontainers per convention): filtered query returns the correct subset; non-whitelisted `group_by` is rejected.

Endpoints:
- Existing `dashboard/summary`, `analytics/trends`, `analytics/reports`, `analytics/heatmap` gain the filter params + (where relevant) `group_by` for drill grain.
- New `GET /v1/analytics/dimensions` → distinct values for dropdowns (states, cities, branches-by-city, categories, channels, severities, agents, tiers). Cheap, cacheable.
- New `GET /v1/analytics/export.csv?<filters>` → streams filtered ticket rows (`text/csv`, `Content-Disposition: attachment`).
- All behind existing `verifier.Middleware`; all carry `trace_id`.

### Frontend (Next.js App Router)

- **Route group** `app/(app)/(analytics)/layout.tsx` wrapping the four pages (URLs unchanged). Hosts the **`<FilterBar/>`** so it persists and does not remount as you move dashboard ↔ trends ↔ reports ↔ heatmap.
- **`<FilterBar/>`** (client): reads `useSearchParams`, writes via `router.push` inside `useTransition` → filters apply with no full-page flash. Dropdown options come from `/v1/analytics/dimensions`. Active-filter chips with individual ✕ and a "Clear all".
- **Pages stay server components**: `async Page({ searchParams })` → parse filters → fetch with them → render. Re-render automatically on URL change.
- **`useDrill()` hook** (client): chart leaves call it from Recharts `onClick`; it pushes the clicked dimension value into the URL. **Drill grain is derived from filters** — a geo chart shows "one level below the deepest geo filter set" (no city → cities; `city=Pune` → Pune's branches; `branch=X` → that branch's agents/customers). No separate drill state.
- **Drill-to-rows:** deepest level shows "Drill to tickets →" → `/tickets?<mapped filters>`.
- **Export:** an `[Export ▾]` control → **CSV** (link to `/v1/analytics/export.csv?<filters>`) and **PDF** (open `/<page>/print?<filters>`, which renders a print-CSS layout and calls `window.print()`).

### Per-page application

- **Dashboard (Phase 1):** add a drillable **"Complaints by [dimension]"** hero bar panel (the PowerBI centerpiece, grain follows drill) + make the existing KPI strip / SLA-at-risk / P0 / class-mix panels filter-aware. Export control in header.
- **Trends (Phase 2):** all time-series + sentiment + channel-mix + category-movers respect filters; volume/category charts become drillable.
- **Reports (Phase 3):** KPI strip + aging + agent-productivity respect filters; agent table drillable to agent scope.
- **Heatmap (Phase 3):** geo×category matrix respects filters; clicking a cell cross-filters (geo+category) and descends the geo level.

## Seed backfill (prerequisite)

Tickets are seeded **without** `geo_city/geo_state/branch_id`, so geo drill-down would be empty. Fix: `seed/analytics_backfill.sql` (idempotent `UPDATE`) deriving each ticket's geo/branch from its customer's `home_branch_id` → `branches`, with a spread across the seeded cities (Mumbai/Pune/Delhi/Bangalore/Chennai/Kolkata) so drill-down looks rich. Documented in `seed/ANALYTICS_BACKFILL.md` (what/why/one command to re-run). Applied to the running DB and committed.

## Error / loading / a11y

- Each panel degrades to an empty-state row ("No data for this lens") rather than a blank box.
- Filter changes use `useTransition` (no flash); `loading.tsx` skeletons retained.
- FilterBar controls are keyboard-navigable, labelled; chips have accessible remove buttons.
- Invalid/unknown filter values are ignored server-side; `group_by` whitelist prevents injection.

## Testing (each phase once, live)

Stack is up → live smoke per phase: apply seed, rebuild/restart gateway+frontend, load each page, exercise filter + drill + export, `curl` the new endpoints. Plus: `go build ./...`, `go test` (whereClause/group_by), `next build` + `tsc`, and the `AnalyticsFilters` ⇄ URL round-trip assert.

## Risks

- **Drill grain ambiguity** → derived strictly from "deepest geo filter set"; documented and tested.
- **SQL injection via group_by** → whitelist map, never interpolate raw input.
- **Container rebuild churn** → rebuild only gateway/frontend, smoke-test, per phase.
