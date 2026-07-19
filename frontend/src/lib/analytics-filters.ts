// Analytics BI filter lens — the single source of truth for the URL <-> filter
// mapping shared by the dashboard, trends, reports and heatmap pages.
//
// This MIRRORS the Go gateway's analyticsFilters (backend/cmd/gateway/
// analytics_filter.go) exactly: same param names, same {7,30,90} day buckets.
// The URL query string IS the state, so every view is shareable, bookmarkable
// and back-button-correct.

export type AnalyticsFilters = {
  days: number;
  from?: string; // YYYY-MM-DD, explicit range start (overrides days)
  to?: string; // YYYY-MM-DD, explicit range end (inclusive)
  state?: string;
  city?: string;
  branch?: string; // branch UUID
  agent?: string; // user UUID
  customer?: string; // customer UUID
  tier?: string; // STANDARD | WEALTH | VIP
  category?: string;
  sub?: string; // sub_category
  channel?: string;
  severity?: string;
};

// The categorical (non-date) filter fields, in display order.
export const FILTER_KEYS = [
  "state",
  "city",
  "branch",
  "agent",
  "customer",
  "tier",
  "category",
  "sub",
  "channel",
  "severity",
] as const;
export type FilterKey = (typeof FILTER_KEYS)[number];

// clampDays mirrors the backend: anything resolves to one of {7,30,90}, default 30.
export function clampDays(v: string | number | undefined | null): number {
  if (v === undefined || v === null || v === "") return 30;
  const n = typeof v === "number" ? v : parseInt(v, 10);
  if (Number.isNaN(n)) return 30;
  if (n <= 7) return 7;
  if (n <= 30) return 30;
  return 90;
}

type Getter = (key: string) => string | undefined;

const YMD = /^\d{4}-\d{2}-\d{2}$/;
const ymd = (v: string | undefined): string | undefined =>
  v && YMD.test(v.trim()) ? v.trim() : undefined;

function parseWith(get: Getter): AnalyticsFilters {
  const f: AnalyticsFilters = { days: clampDays(get("days")) };
  const from = ymd(get("from"));
  const to = ymd(get("to"));
  // only honour an explicit range when BOTH ends are valid
  if (from && to) {
    f.from = from;
    f.to = to;
  }
  for (const k of FILTER_KEYS) {
    const v = get(k)?.trim();
    if (v) f[k] = v;
  }
  return f;
}

// Server components receive `searchParams` as a plain object.
export function parseFiltersFromObject(
  sp: Record<string, string | string[] | undefined>,
): AnalyticsFilters {
  return parseWith((k) => {
    const v = sp[k];
    return Array.isArray(v) ? v[0] : v;
  });
}

// Client components read filters from a URLSearchParams / ReadonlyURLSearchParams.
export function parseFiltersFromParams(sp: {
  get(key: string): string | null;
}): AnalyticsFilters {
  return parseWith((k) => sp.get(k) ?? undefined);
}

// toQuery serialises a lens back to a query string (no leading "?"), omitting
// empty values. Stable key order keeps URLs tidy and diff-friendly.
export function toQuery(f: AnalyticsFilters): string {
  const p = new URLSearchParams();
  // an explicit range wins over the rolling-days preset
  if (f.from && f.to) {
    p.set("from", f.from);
    p.set("to", f.to);
  } else if (f.days && f.days !== 30) {
    p.set("days", String(f.days));
  }
  for (const k of FILTER_KEYS) {
    const v = f[k];
    if (v) p.set(k, v);
  }
  return p.toString();
}

export function countActive(f: AnalyticsFilters): number {
  return FILTER_KEYS.reduce((n, k) => (f[k] ? n + 1 : n), 0);
}

// ---- drill-down hierarchy --------------------------------------------------
//
// Clicking a chart bar grouped by dimension X sets the matching filter field to
// the clicked value and advances the grouping one level down its hierarchy:
//   geo:      state -> city -> branch -> agent -> customer
//   category: category -> sub_category
// Flat dimensions (channel/severity/tier/sentiment/status) just cross-filter.

// Maps a group-by dimension to the AnalyticsFilters field its key sets.
export const GROUP_BY_FIELD: Record<string, FilterKey | null> = {
  state: "state",
  city: "city",
  branch: "branch",
  agent: "agent",
  customer: "customer",
  category: "category",
  sub_category: "sub",
  channel: "channel",
  severity: "severity",
  tier: "tier",
  sentiment: null,
  status: null,
};

// The next grouping level after drilling into a value of this dimension.
export const DRILL_NEXT: Record<string, string | null> = {
  state: "city",
  city: "branch",
  branch: "agent",
  agent: "customer",
  customer: null,
  category: "sub_category",
  sub_category: null,
  channel: null,
  severity: null,
  tier: null,
  sentiment: null,
  status: null,
};

// applyDrill returns the new lens after clicking `key` in a chart grouped by
// `groupBy`. The matching filter field is set; flat dims still cross-filter.
export function applyDrill(
  f: AnalyticsFilters,
  groupBy: string,
  key: string,
): AnalyticsFilters {
  const field = GROUP_BY_FIELD[groupBy];
  if (!field) return f;
  return { ...f, [field]: key };
}

// Human label for a group-by dimension (used in selectors / headings).
export const GROUP_BY_LABEL: Record<string, string> = {
  state: "State",
  city: "City",
  branch: "Branch",
  agent: "Agent",
  customer: "Customer",
  category: "Category",
  sub_category: "Sub-category",
  channel: "Channel",
  severity: "Severity",
  tier: "Tier",
  sentiment: "Sentiment",
  status: "Status",
};
