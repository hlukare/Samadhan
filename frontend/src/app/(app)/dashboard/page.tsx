import Link from "next/link";
import {
  Activity,
  Bot,
  Clock,
  Gauge,
  Inbox,
  ShieldAlert,
  Timer,
  Users,
} from "lucide-react";

import { DrillBreakdown } from "@/components/analytics/DrillBreakdown";
import { AnalyticsFilterBar } from "@/components/analytics/FilterBar";
import { KpiTile, Panel } from "@/components/analytics/primitives";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import {
  fetchAnalyticsDimensions,
  fetchBreakdown,
  fetchDashboardSummary,
  fetchMe,
  fetchScopeKPIs,
  type ActivityRow,
  type AnalyticsDimensions,
  type BreakdownResponse,
  type DashboardSummary,
  type P0IncidentRow,
  type ScopeKPIs,
  type SLAAtRiskRow,
} from "@/lib/api";
import {
  GROUP_BY_FIELD,
  parseFiltersFromObject,
  type AnalyticsFilters,
} from "@/lib/analytics-filters";
import { cn } from "@/lib/utils";

export const dynamic = "force-dynamic";

const MGMT_ROLES = ["supervisor", "compliance", "admin"];

export default async function DashboardPage({
  searchParams,
}: {
  searchParams: Record<string, string | string[] | undefined>;
}) {
  let summary: DashboardSummary | null = null;
  let error: string | null = null;

  try {
    summary = await fetchDashboardSummary();
  } catch (e) {
    error = (e as Error).message;
  }

  if (error || !summary) {
    return (
      <div className="space-y-6">
        <PageHeader />
        <Card>
          <CardContent className="p-6 text-sm">
            <p className="font-medium text-destructive">
              Failed to load dashboard.
            </p>
            <p className="mt-1 font-mono text-xs text-muted-foreground">
              {error ?? "unknown error"}
            </p>
          </CardContent>
        </Card>
      </div>
    );
  }

  const { kpis, sparklines, sla_at_risk, p0_incidents, activity } = summary;

  // Analytics BI section (filter / drill / export) — management roles only; the
  // gateway gates these endpoints, so agents/ops just see the live-ops view.
  const filters = parseFiltersFromObject(searchParams);
  const rawGb = typeof searchParams.gb === "string" ? searchParams.gb : "city";
  const groupBy = rawGb in GROUP_BY_FIELD ? rawGb : "city";

  let isMgmt = false;
  try {
    const me = await fetchMe();
    isMgmt = me.roles.some((r) => MGMT_ROLES.includes(r));
  } catch {
    isMgmt = false;
  }

  let dims: AnalyticsDimensions | null = null;
  let scope: ScopeKPIs | null = null;
  let breakdown: BreakdownResponse | null = null;
  if (isMgmt) {
    try {
      [dims, scope, breakdown] = await Promise.all([
        fetchAnalyticsDimensions(),
        fetchScopeKPIs(filters),
        fetchBreakdown(filters, groupBy),
      ]);
    } catch {
      // analytics section degrades to hidden rather than breaking the dashboard
    }
  }

  return (
    <div className="space-y-6">
      <PageHeader generatedAt={summary.generated_at} />

      {isMgmt && dims && scope && breakdown ? (
        <AnalyticsScope
          dims={dims}
          scope={scope}
          breakdown={breakdown}
          groupBy={groupBy}
          filters={filters}
        />
      ) : null}

      <section className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <KpiTile
          label="Tickets · 24h"
          value={kpis.tickets_opened_24h}
          icon={<Inbox className="h-4 w-4" />}
          tone="primary"
          delta={kpis.tickets_opened_24h - kpis.tickets_opened_24_48h}
          higherIsBad
          hint="opened in the last 24h · vs prior 24h"
          spark={sparklines.opened_hourly}
        />
        <KpiTile
          label="Resolved · 24h"
          value={kpis.tickets_resolved_24h}
          icon={<Bot className="h-4 w-4" />}
          tone="success"
          delta={kpis.tickets_resolved_24h - kpis.tickets_resolved_24_48h}
          higherIsBad={false}
          hint={`${kpis.auto_resolved_24h} auto-resolved (Class A)`}
          spark={sparklines.resolved_hourly}
        />
        <KpiTile
          label="SLA at risk"
          value={kpis.sla_at_risk_count}
          icon={<Clock className="h-4 w-4" />}
          tone={kpis.sla_at_risk_count > 0 ? "warning" : "muted"}
          hint="deadline within 4h"
        />
        <KpiTile
          label="Active incidents"
          value={kpis.active_incidents}
          icon={<ShieldAlert className="h-4 w-4" />}
          tone={kpis.active_incidents > 0 ? "brand" : "muted"}
          hint={`${kpis.escalated_open} escalated · ${kpis.awaiting_triage} awaiting triage`}
        />
      </section>

      <section className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <ClassMixPanel
          a={kpis.class_a_24h}
          b={kpis.class_b_24h}
          c={kpis.class_c_24h}
        />
        <SLAAtRiskPanel rows={sla_at_risk} />
        <P0IncidentsPanel rows={p0_incidents} />
      </section>

      <ActivityFeedPanel rows={activity} />
    </div>
  );
}

function PageHeader({ generatedAt }: { generatedAt?: string }) {
  return (
    <header className="flex items-baseline justify-between">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          Dashboard
        </h1>
        <p className="text-sm text-muted-foreground">
          Operations overview — last 24 hours, ranked by what needs attention.
        </p>
      </div>
      {generatedAt ? (
        <p className="text-2xs uppercase tracking-wider text-muted-foreground">
          as of {new Date(generatedAt).toLocaleTimeString()}
        </p>
      ) : null}
    </header>
  );
}

// ----- Analytics BI scope (filter + KPIs + drill) -------------------------

function AnalyticsScope({
  dims,
  scope,
  breakdown,
  groupBy,
  filters,
}: {
  dims: AnalyticsDimensions;
  scope: ScopeKPIs;
  breakdown: BreakdownResponse;
  groupBy: string;
  filters: AnalyticsFilters;
}) {
  const resolvedPct =
    scope.total > 0 ? Math.round((scope.resolved / scope.total) * 100) : 0;
  const avgRes =
    scope.avg_resolution_hours >= 48
      ? `${(scope.avg_resolution_hours / 24).toFixed(1)}d`
      : `${scope.avg_resolution_hours.toFixed(1)}h`;
  return (
    <section className="space-y-3">
      <AnalyticsFilterBar dimensions={dims} />
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
        <KpiTile
          label="Complaints"
          value={scope.total.toLocaleString()}
          icon={<Inbox className="h-4 w-4" />}
          tone="primary"
          hint={`over last ${scope.window_days}d in scope`}
        />
        <KpiTile
          label="Resolved"
          value={`${resolvedPct}%`}
          icon={<Bot className="h-4 w-4" />}
          tone="success"
          hint={`${scope.resolved.toLocaleString()} of ${scope.total.toLocaleString()}`}
        />
        <KpiTile
          label="SLA breached"
          value={`${scope.breached_pct.toFixed(1)}%`}
          icon={<Timer className="h-4 w-4" />}
          tone="warning"
          valueTone={scope.breached_pct > 10 ? "destructive" : undefined}
          hint="of in-scope complaints"
        />
        <KpiTile
          label="Avg resolution"
          value={avgRes}
          icon={<Gauge className="h-4 w-4" />}
          tone="muted"
          hint="open → resolved"
        />
        <KpiTile
          label="Customers"
          value={scope.customers.toLocaleString()}
          icon={<Users className="h-4 w-4" />}
          tone="muted"
          hint="distinct complainants"
        />
        <KpiTile
          label="Wealth / VIP"
          value={scope.wealth_vip.toLocaleString()}
          icon={<ShieldAlert className="h-4 w-4" />}
          tone={scope.wealth_vip > 0 ? "brand" : "muted"}
          hint="priority-tier complaints"
        />
      </div>
      <DrillBreakdown
        rows={breakdown.rows}
        groupBy={groupBy}
        filters={filters}
        total={breakdown.total}
      />
    </section>
  );
}

// ----- Class A/B/C mix ----------------------------------------------------

function ClassMixPanel({ a, b, c }: { a: number; b: number; c: number }) {
  const total = a + b + c;
  const pct = (n: number) => (total === 0 ? 0 : Math.round((n / total) * 100));
  return (
    <Panel title="Resolution mix · 24h" subtitle={`${total} tickets categorised`}>
      <div className="space-y-3">
        <MixRow label="A · AI auto-resolvable" count={a} pct={pct(a)} tone="success" />
        <MixRow label="B · AI ack + ops action" count={b} pct={pct(b)} tone="primary" />
        <MixRow label="C · always HITL" count={c} pct={pct(c)} tone="brand" />
      </div>
    </Panel>
  );
}

function MixRow({
  label,
  count,
  pct,
  tone,
}: {
  label: string;
  count: number;
  pct: number;
  tone: "success" | "primary" | "brand";
}) {
  const bar = {
    success: "bg-success",
    primary: "bg-primary",
    brand: "bg-destructive",
  }[tone];
  return (
    <div>
      <div className="flex items-center justify-between text-xs">
        <span className="text-muted-foreground">{label}</span>
        <span className="tabular-nums text-foreground">
          {count} <span className="text-muted-foreground">· {pct}%</span>
        </span>
      </div>
      <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-muted">
        <div className={cn("h-full rounded-full", bar)} style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

// ----- shared table chrome ------------------------------------------------

const TH = "py-1.5 text-left text-2xs font-medium uppercase tracking-wider text-muted-foreground";
const TD = "py-2 align-middle";

function EmptyRow({ children }: { children: React.ReactNode }) {
  return (
    <p className="rounded-md bg-surface-muted py-6 text-center text-xs text-muted-foreground">
      {children}
    </p>
  );
}

// ----- SLA-at-risk widget -------------------------------------------------

function SLAAtRiskPanel({ rows }: { rows: SLAAtRiskRow[] }) {
  return (
    <Panel
      title="SLA at risk"
      subtitle="Deadline within 4h, unresolved"
      icon={<Clock className="h-3.5 w-3.5 text-warning" />}
    >
      {rows.length === 0 ? (
        <EmptyRow>All clear — no tickets nearing SLA.</EmptyRow>
      ) : (
        <table className="w-full text-xs">
          <thead>
            <tr className="border-b border-border">
              <th className={TH}>Ticket</th>
              <th className={TH}>Category</th>
              <th className={cn(TH, "text-right")}>Left</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-border">
            {rows.map((r) => (
              <tr key={r.id} className="hover:bg-surface-muted">
                <td className={TD}>
                  <Link
                    href={`/tickets/${r.id}`}
                    className="font-mono text-primary hover:underline"
                  >
                    {r.ticket_no}
                  </Link>
                  {r.severity ? (
                    <span className="ml-1.5 font-mono text-2xs text-muted-foreground">
                      {r.severity}
                    </span>
                  ) : null}
                </td>
                <td className={cn(TD, "max-w-0 truncate pr-2 text-muted-foreground")}>
                  {r.category_label ?? r.category ?? "—"}
                </td>
                <td className={cn(TD, "text-right")}>
                  <span
                    className={cn(
                      "rounded-sm px-1.5 py-0.5 font-mono text-2xs tabular-nums",
                      r.minutes_left <= 60
                        ? "bg-brand-soft text-destructive"
                        : "bg-warning-soft text-warning",
                    )}
                  >
                    {formatMinutes(r.minutes_left)}
                  </span>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Panel>
  );
}

function severityToVariant(s: string): "destructive" | "warning" | "muted" {
  if (s === "P0") return "destructive";
  if (s === "P1" || s === "P2") return "warning";
  return "muted";
}

function formatMinutes(m: number): string {
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  const rest = m % 60;
  return rest === 0 ? `${h}h` : `${h}h ${rest}m`;
}

// ----- P0 incidents widget ------------------------------------------------

function P0IncidentsPanel({ rows }: { rows: P0IncidentRow[] }) {
  return (
    <Panel
      title="Active surge incidents"
      subtitle="Open or investigating, worst first"
      icon={<ShieldAlert className="h-3.5 w-3.5 text-destructive" />}
    >
      {rows.length === 0 ? (
        <EmptyRow>No active surge incidents.</EmptyRow>
      ) : (
        <table className="w-full text-xs">
          <thead>
            <tr className="border-b border-border">
              <th className={TH}>Incident</th>
              <th className={TH}>Scope</th>
              <th className={cn(TH, "text-right")}>Cust.</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-border">
            {rows.map((r) => (
              <tr key={r.id} className="hover:bg-surface-muted">
                <td className={TD}>
                  <span className="font-mono text-foreground">INC-{r.id.slice(0, 6)}</span>
                  <Badge variant={severityToVariant(r.severity)} className="ml-1.5">
                    {r.severity}
                  </Badge>
                </td>
                <td className={cn(TD, "max-w-0 truncate pr-2 text-muted-foreground")}>
                  {(r.affected_category ?? r.affected_product ?? "—") +
                    " · " +
                    (r.geo_city ?? "—")}
                </td>
                <td className={cn(TD, "text-right tabular-nums")}>
                  <span className="inline-flex items-center gap-1">
                    <Users className="h-3 w-3 text-muted-foreground" />
                    {r.affected_customer_count}
                  </span>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Panel>
  );
}

// ----- Activity feed ------------------------------------------------------

function ActivityFeedPanel({ rows }: { rows: ActivityRow[] }) {
  return (
    <Panel
      title="Recent activity"
      subtitle="Last 20 audit-chained events"
      icon={<Activity className="h-3.5 w-3.5 text-muted-foreground" />}
      contentClassName="p-0"
    >
      {rows.length === 0 ? (
        <div className="p-4">
          <EmptyRow>No audit events yet.</EmptyRow>
        </div>
      ) : (
        <ul className="divide-y divide-border">
          {rows.map((r) => (
            <li
              key={r.id}
              className="flex items-center justify-between gap-4 px-4 py-2 text-xs hover:bg-surface-muted"
            >
              <div className="flex min-w-0 items-center gap-3">
                <Badge variant="muted" className="shrink-0">
                  {r.actor_type}
                </Badge>
                <span className="truncate font-mono text-foreground">{r.action}</span>
                {r.ticket_no ? (
                  <Link
                    href={`/tickets/${r.ticket_id}`}
                    className="font-mono text-primary hover:underline"
                  >
                    {r.ticket_no}
                  </Link>
                ) : (
                  <span className="text-muted-foreground/40">—</span>
                )}
                {r.reason ? (
                  <span className="truncate text-muted-foreground">{r.reason}</span>
                ) : null}
              </div>
              <time className="shrink-0 tabular-nums text-muted-foreground">
                {new Date(r.at).toLocaleTimeString()}
              </time>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}
