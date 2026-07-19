import { redirect } from "next/navigation";

import { AutoPrint } from "@/components/analytics/AutoPrint";
import {
  fetchAnalyticsDimensions,
  fetchBreakdown,
  fetchMe,
  fetchScopeKPIs,
  fetchScopeTickets,
  type DimOption,
} from "@/lib/api";
import {
  FILTER_KEYS,
  GROUP_BY_FIELD,
  GROUP_BY_LABEL,
  parseFiltersFromObject,
  type FilterKey,
} from "@/lib/analytics-filters";

export const dynamic = "force-dynamic";

const MGMT_ROLES = ["supervisor", "compliance", "admin"];
const KEY_LABEL: Record<FilterKey, string> = {
  state: "State",
  city: "City",
  branch: "Branch",
  agent: "Agent",
  customer: "Customer",
  tier: "Tier",
  category: "Category",
  sub: "Sub-category",
  channel: "Channel",
  severity: "Severity",
};

export default async function DashboardPrintPage({
  searchParams,
}: {
  searchParams: Record<string, string | string[] | undefined>;
}) {
  let allowed = false;
  try {
    const me = await fetchMe();
    allowed = me.roles.some((r) => MGMT_ROLES.includes(r));
  } catch {
    allowed = false;
  }
  if (!allowed) redirect("/dashboard");

  const filters = parseFiltersFromObject(searchParams);
  const rawGb = typeof searchParams.gb === "string" ? searchParams.gb : "city";
  const groupBy = rawGb in GROUP_BY_FIELD ? rawGb : "city";

  const [dims, scope, breakdown, tickets] = await Promise.all([
    fetchAnalyticsDimensions(),
    fetchScopeKPIs(filters),
    fetchBreakdown(filters, groupBy),
    fetchScopeTickets(filters),
  ]);

  const labelFor = (k: FilterKey, v: string): string => {
    const find = (opts: DimOption[]) => opts.find((o) => o.value === v)?.label;
    if (k === "branch") return find(dims.branches) ?? v;
    if (k === "agent") return find(dims.agents) ?? v;
    if (k === "category") return find(dims.categories) ?? v;
    return v;
  };
  const customerName = tickets.customer_name;
  const activeFilters = FILTER_KEYS.filter((k) => filters[k] && k !== "customer").map(
    (k) => `${KEY_LABEL[k]}: ${labelFor(k, filters[k] as string)}`,
  );
  const windowLabel =
    filters.from && filters.to
      ? `${filters.from} → ${filters.to}`
      : `last ${scope.window_days} days`;

  const resolvedPct =
    scope.total > 0 ? Math.round((scope.resolved / scope.total) * 100) : 0;
  const avgRes =
    scope.avg_resolution_hours >= 48
      ? `${(scope.avg_resolution_hours / 24).toFixed(1)} days`
      : `${scope.avg_resolution_hours.toFixed(1)} hrs`;

  const kpis: [string, string][] = [
    ["Complaints", scope.total.toLocaleString()],
    ["Resolved", `${resolvedPct}% (${scope.resolved.toLocaleString()})`],
    ["SLA breached", `${scope.breached_pct.toFixed(1)}%`],
    ["Negative sentiment", `${scope.negative_pct.toFixed(1)}%`],
    ["Avg resolution", avgRes],
    ["Distinct customers", scope.customers.toLocaleString()],
    ["Wealth / VIP", scope.wealth_vip.toLocaleString()],
    ["Period", windowLabel],
  ];

  return (
    <div className="mx-auto max-w-3xl text-foreground print:max-w-none">
      <AutoPrint />

      <header className="border-b-2 border-foreground pb-3">
        <div className="flex items-baseline justify-between">
          <h1 className="text-xl font-bold tracking-tight">
            SAMADHAN — {customerName ? "Customer Report" : "Complaints MIS"}
          </h1>
          <span className="text-xs text-muted-foreground">Union Bank of India</span>
        </div>
        {customerName ? (
          <p className="mt-1 text-base font-semibold text-foreground">{customerName}</p>
        ) : null}
        {activeFilters.length > 0 ? (
          <p className="mt-1 text-sm text-muted-foreground">
            {activeFilters.join("  ·  ")}
          </p>
        ) : !customerName ? (
          <p className="mt-1 text-sm text-muted-foreground">All complaints</p>
        ) : null}
        <p className="mt-0.5 text-2xs text-muted-foreground">
          Generated {new Date(scope.generated_at).toLocaleString()} · {windowLabel}
        </p>
      </header>

      <section className="mt-5">
        <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
          Summary
        </h2>
        <div className="grid grid-cols-2 gap-x-8 gap-y-2 sm:grid-cols-4">
          {kpis.map(([k, v]) => (
            <div key={k} className="border-b border-border py-1">
              <div className="text-2xs uppercase tracking-wide text-muted-foreground">
                {k}
              </div>
              <div className="text-lg font-semibold tabular-nums">{v}</div>
            </div>
          ))}
        </div>
      </section>

      <section className="mt-6">
        <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
          Complaints by {GROUP_BY_LABEL[groupBy]?.toLowerCase() ?? groupBy}
        </h2>
        <table className="w-full text-sm">
          <thead>
            <tr className="border-b border-foreground text-left">
              <th className="py-1 font-medium">{GROUP_BY_LABEL[groupBy] ?? groupBy}</th>
              <th className="py-1 text-right font-medium">Complaints</th>
              <th className="py-1 text-right font-medium">Share</th>
            </tr>
          </thead>
          <tbody>
            {breakdown.rows.map((r) => (
              <tr key={r.key} className="border-b border-border">
                <td className="py-1">{r.label}</td>
                <td className="py-1 text-right tabular-nums">{r.count.toLocaleString()}</td>
                <td className="py-1 text-right tabular-nums text-muted-foreground">
                  {breakdown.total > 0
                    ? `${Math.round((r.count / breakdown.total) * 100)}%`
                    : "—"}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>

      {tickets.rows.length > 0 ? (
        <section className="mt-6">
          <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
            {customerName ? "Complaint history" : "Complaints"} ({tickets.rows.length})
          </h2>
          <table className="w-full text-xs">
            <thead>
              <tr className="border-b border-foreground text-left">
                <th className="py-1 font-medium">Ticket</th>
                <th className="py-1 font-medium">Opened</th>
                <th className="py-1 font-medium">Category</th>
                <th className="py-1 font-medium">Sev</th>
                <th className="py-1 font-medium">Status</th>
                <th className="py-1 font-medium">Channel</th>
                <th className="py-1 font-medium">Description</th>
              </tr>
            </thead>
            <tbody>
              {tickets.rows.map((t) => (
                <tr key={t.ticket_no} className="border-b border-border align-top">
                  <td className="py-1 pr-2 font-mono">{t.ticket_no}</td>
                  <td className="py-1 pr-2 tabular-nums text-muted-foreground">{t.opened_at}</td>
                  <td className="py-1 pr-2">{t.category}</td>
                  <td className="py-1 pr-2">{t.severity || "—"}</td>
                  <td className="py-1 pr-2">{t.status}</td>
                  <td className="py-1 pr-2 text-muted-foreground">{t.channel || "—"}</td>
                  <td className="py-1 max-w-[16rem] truncate text-muted-foreground">
                    {t.description}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {tickets.rows.length >= 200 ? (
            <p className="mt-1 text-2xs text-muted-foreground">
              Showing the most recent 200 complaints in scope.
            </p>
          ) : null}
        </section>
      ) : null}

      <footer className="mt-8 border-t border-border pt-2 text-2xs text-muted-foreground">
        SAMADHAN AI complaint-resolution platform · confidential — internal MIS
      </footer>
    </div>
  );
}
