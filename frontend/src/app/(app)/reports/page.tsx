import { redirect } from "next/navigation";

import { AnalyticsFilterBar } from "@/components/analytics/FilterBar";
import { KpiTile, Panel } from "@/components/analytics/primitives";
import { HBars, Legend } from "@/components/charts/charts";
import { C } from "@/components/charts/theme";
import { Card, CardContent } from "@/components/ui/card";
import {
  fetchAnalyticsDimensions,
  fetchMe,
  fetchReports,
  type AgingBucket,
  type AnalyticsDimensions,
  type ReportsResponse,
} from "@/lib/api";
import { parseFiltersFromObject } from "@/lib/analytics-filters";
import { cn } from "@/lib/utils";

// Reports / MIS — read-only management view: ticket aging, SLA compliance,
// first-contact-resolution, and per-agent productivity.

export const dynamic = "force-dynamic";

export default async function ReportsPage({
  searchParams,
}: {
  searchParams: Record<string, string | string[] | undefined>;
}) {
  // fetchReports gates to supervisor/compliance/admin server-side. Redirect
  // others (agent/ops) rather than rendering a raw 403 from the data fetch.
  let allowed = false;
  try {
    const me = await fetchMe();
    allowed = me.roles.some((r) => ["supervisor", "compliance", "admin"].includes(r));
  } catch {
    allowed = false;
  }
  if (!allowed) redirect("/dashboard");

  const filters = parseFiltersFromObject(searchParams);
  let data: ReportsResponse | null = null;
  let dims: AnalyticsDimensions | null = null;
  let error: string | null = null;
  try {
    [data, dims] = await Promise.all([
      fetchReports(filters),
      fetchAnalyticsDimensions(),
    ]);
  } catch (e) {
    error = (e as Error).message;
  }

  if (error || !data) {
    return (
      <Card>
        <CardContent className="p-6 text-sm">
          <p className="font-medium text-destructive">Failed to load reports.</p>
          <p className="mt-1 font-mono text-xs text-muted-foreground">{error}</p>
        </CardContent>
      </Card>
    );
  }

  const { sla_compliance: sla, fcr, csat, aging, agents } = data;

  return (
    <div className="space-y-6">
      {dims ? <AnalyticsFilterBar dimensions={dims} /> : null}
      <header className="flex items-baseline justify-between">
        <div className="space-y-1">
          <h1 className="text-xl font-semibold tracking-tight text-foreground">
            Reports
          </h1>
          <p className="text-sm text-muted-foreground">
            Operations MIS — resolution metrics over the last {data.window_days} days,
            plus a live view of open-ticket aging.
          </p>
        </div>
        <p className="text-2xs uppercase tracking-wider text-muted-foreground">
          as of {new Date(data.generated_at).toLocaleTimeString()}
        </p>
      </header>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <KpiTile
          label="SLA compliance"
          value={`${sla.compliance_pct}%`}
          valueTone={tone(sla.compliance_pct, 95, 85)}
          hint={`${sla.met}/${sla.with_sla} within SLA · target 95%`}
        />
        <KpiTile
          label="First-contact resolution"
          value={`${fcr.fcr_pct}%`}
          valueTone={tone(fcr.fcr_pct, 70, 50)}
          hint={`${fcr.fcr}/${fcr.resolved} resolved · target 70%`}
        />
        <KpiTile
          label="Reopen rate"
          value={`${fcr.reopen_pct}%`}
          valueTone={tone(100 - fcr.reopen_pct, 90, 80)}
          hint={`${fcr.reopened}/${fcr.resolved} re-contacted · target ≤10%`}
        />
        <KpiTile
          label="CSAT"
          value={csat.count > 0 ? `${csat.avg_rating}/5` : "—"}
          valueTone={csat.count > 0 ? tone(csat.avg_rating * 20, 80, 60) : undefined}
          hint={`${csat.count} customer rating${csat.count === 1 ? "" : "s"} · target 4.0`}
        />
      </div>

      <Panel title="Open-ticket aging" subtitle="By age band — share within SLA vs breached">
        <AgingChart buckets={aging} />
      </Panel>

      <Panel title="Agent productivity" subtitle={`${agents.length} active over ${data.window_days}d`} contentClassName="p-0">
        {agents.length === 0 ? (
          <p className="p-4 text-xs text-muted-foreground">No active agents.</p>
        ) : (
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b border-border text-2xs uppercase tracking-wider text-muted-foreground">
                <th className="px-4 py-2 text-left font-medium">Agent</th>
                <th className="px-4 py-2 text-right font-medium">Resolved</th>
                <th className="px-4 py-2 text-right font-medium">Avg hrs</th>
                <th className="px-4 py-2 text-right font-medium">SLA met</th>
                <th className="px-4 py-2 text-right font-medium">Compliance</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {agents.map((a) => (
                <tr key={a.username} className="hover:bg-surface-muted">
                  <td className="px-4 py-2">
                    <span className="font-medium text-foreground">{a.display_name}</span>
                    <span className="ml-1.5 text-2xs text-muted-foreground">@{a.username}</span>
                  </td>
                  <td className="px-4 py-2 text-right tabular-nums">{a.resolved}</td>
                  <td className="px-4 py-2 text-right tabular-nums text-muted-foreground">
                    {a.resolved > 0 ? a.avg_hours.toFixed(1) : "—"}
                  </td>
                  <td className="px-4 py-2 text-right tabular-nums text-muted-foreground">
                    {a.sla_met}
                  </td>
                  <td className="px-4 py-2">
                    {a.resolved > 0 ? (
                      <ComplianceCell pct={a.compliance_pct} />
                    ) : (
                      <span className="block text-right text-muted-foreground">—</span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Panel>
    </div>
  );
}

type Tone = "success" | "warning" | "destructive";

// tone returns success/warning/destructive given good/ok thresholds (higher = better).
function tone(value: number, good: number, ok: number): Tone {
  if (value >= good) return "success";
  if (value >= ok) return "warning";
  return "destructive";
}

const barClass: Record<Tone, string> = {
  success: "bg-success",
  warning: "bg-warning",
  destructive: "bg-destructive",
};
const textClass: Record<Tone, string> = {
  success: "text-success",
  warning: "text-warning",
  destructive: "text-destructive",
};

// Compliance %: a right-aligned value over a thin proportional bar — reads as
// a gauge at a glance without a full chart.
function ComplianceCell({ pct }: { pct: number }) {
  const t = tone(pct, 90, 75);
  return (
    <div className="ml-auto w-24">
      <span className={cn("block text-right text-xs font-medium tabular-nums", textClass[t])}>
        {pct}%
      </span>
      <div className="mt-1 h-1 overflow-hidden rounded-full bg-muted">
        <div className={cn("h-full rounded-full", barClass[t])} style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

function AgingChart({ buckets }: { buckets: AgingBucket[] }) {
  const total = buckets.reduce((s, b) => s + b.count, 0);
  if (total === 0) {
    return <p className="text-xs text-muted-foreground">No open tickets.</p>;
  }
  const rows = buckets.map((b) => ({
    bucket: b.bucket,
    onTime: b.count - b.breached,
    breached: b.breached,
  }));
  return (
    <div>
      <HBars
        data={rows}
        categoryKey="bucket"
        height={Math.max(120, rows.length * 34)}
        categoryWidth={56}
        series={[
          { key: "onTime", label: "Within SLA", color: C.primary },
          { key: "breached", label: "Breached", color: C.destructive },
        ]}
      />
      <div className="mt-2 flex items-center justify-between">
        <Legend
          series={[
            { key: "onTime", label: "Within SLA", color: C.primary },
            { key: "breached", label: "Breached", color: C.destructive },
          ]}
        />
        <span className="text-2xs text-muted-foreground">{total} open total</span>
      </div>
    </div>
  );
}
