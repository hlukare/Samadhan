import { redirect } from "next/navigation";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { fetchMe, fetchReports, type ReportsResponse, type AgingBucket } from "@/lib/api";
import { cn } from "@/lib/utils";

// Reports / MIS — read-only management view: ticket aging, SLA compliance,
// first-contact-resolution, and per-agent productivity. Mirrors the heatmap
// page (async server component, hand-rolled bars, no charting lib).

export const dynamic = "force-dynamic";

const WINDOW_DAYS = 30;

export default async function ReportsPage() {
  // handleReports gates to supervisor/compliance/admin. Redirect others
  // (agent/ops) rather than rendering a raw 403 from the data fetch.
  let allowed = false;
  try {
    const me = await fetchMe();
    allowed = me.roles.some((r) => ["supervisor", "compliance", "admin"].includes(r));
  } catch {
    allowed = false;
  }
  if (!allowed) redirect("/dashboard");

  let data: ReportsResponse | null = null;
  let error: string | null = null;
  try {
    data = await fetchReports(WINDOW_DAYS);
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

  const { sla_compliance: sla, fcr, aging, agents } = data;

  return (
    <div className="space-y-6">
      <header className="flex items-baseline justify-between">
        <div className="space-y-1">
          <h1 className="text-xl font-semibold tracking-tight text-foreground">
            Reports
          </h1>
          <p className="text-xs text-muted-foreground">
            Operations MIS — resolution metrics over the last {data.window_days} days,
            plus a live view of open-ticket aging.
          </p>
        </div>
        <p className="text-2xs uppercase tracking-wider text-muted-foreground">
          as of {new Date(data.generated_at).toLocaleTimeString()}
        </p>
      </header>

      {/* KPI strip */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
        <KpiCard
          label="SLA compliance"
          value={`${sla.compliance_pct}%`}
          sub={`${sla.met} met / ${sla.with_sla} with SLA · ${sla.breached} breached`}
          tone={tone(sla.compliance_pct, 90, 75)}
        />
        <KpiCard
          label="First-contact resolution"
          value={`${fcr.fcr_pct}%`}
          sub={`${fcr.fcr} of ${fcr.resolved} resolved, no reopen + ≤2 inbound`}
          tone={tone(fcr.fcr_pct, 70, 50)}
        />
        <KpiCard
          label="Reopen rate"
          value={`${fcr.reopen_pct}%`}
          sub={`${fcr.reopened} of ${fcr.resolved} resolved re-contacted`}
          tone={tone(100 - fcr.reopen_pct, 90, 80)}
        />
      </div>

      {/* Aging */}
      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">Open-ticket aging</CardTitle>
        </CardHeader>
        <CardContent className="pt-0">
          <AgingChart buckets={aging} />
        </CardContent>
      </Card>

      {/* Agent productivity */}
      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">Agent productivity</CardTitle>
        </CardHeader>
        <CardContent className="pt-0">
          {agents.length === 0 ? (
            <p className="text-xs text-muted-foreground">No active agents.</p>
          ) : (
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-border text-2xs uppercase tracking-wider text-muted-foreground">
                  <th className="py-2 text-left font-medium">Agent</th>
                  <th className="py-2 text-right font-medium">Resolved</th>
                  <th className="py-2 text-right font-medium">Avg hours</th>
                  <th className="py-2 text-right font-medium">SLA met</th>
                  <th className="py-2 text-right font-medium">Compliance</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {agents.map((a) => (
                  <tr key={a.username} className="hover:bg-surface-muted">
                    <td className="py-2">
                      <span className="font-medium text-foreground">{a.display_name}</span>
                      <span className="ml-1.5 text-2xs text-muted-foreground">@{a.username}</span>
                    </td>
                    <td className="py-2 text-right tabular-nums">{a.resolved}</td>
                    <td className="py-2 text-right tabular-nums text-muted-foreground">
                      {a.resolved > 0 ? a.avg_hours.toFixed(1) : "—"}
                    </td>
                    <td className="py-2 text-right tabular-nums text-muted-foreground">{a.sla_met}</td>
                    <td className="py-2 text-right tabular-nums">
                      {a.resolved > 0 ? (
                        <span className={cn("font-medium", toneText(tone(a.compliance_pct, 90, 75)))}>
                          {a.compliance_pct}%
                        </span>
                      ) : (
                        <span className="text-muted-foreground">—</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </CardContent>
      </Card>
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

function toneText(t: Tone): string {
  return t === "success" ? "text-success" : t === "warning" ? "text-warning" : "text-destructive";
}

function KpiCard({
  label,
  value,
  sub,
  tone,
}: {
  label: string;
  value: string;
  sub: string;
  tone: Tone;
}) {
  return (
    <Card>
      <CardContent className="space-y-1 p-4">
        <p className="text-2xs uppercase tracking-wider text-muted-foreground">{label}</p>
        <p className={cn("text-3xl font-semibold tabular-nums", toneText(tone))}>{value}</p>
        <p className="text-2xs text-muted-foreground">{sub}</p>
      </CardContent>
    </Card>
  );
}

function AgingChart({ buckets }: { buckets: AgingBucket[] }) {
  const max = Math.max(1, ...buckets.map((b) => b.count));
  const total = buckets.reduce((s, b) => s + b.count, 0);
  if (total === 0) {
    return <p className="text-xs text-muted-foreground">No open tickets.</p>;
  }
  return (
    <div className="space-y-2">
      {buckets.map((b) => {
        const okPart = b.count - b.breached;
        return (
          <div key={b.bucket} className="flex items-center gap-3">
            <span className="w-12 shrink-0 text-2xs uppercase tracking-wider text-muted-foreground">
              {b.bucket}
            </span>
            <div className="flex h-5 flex-1 items-stretch overflow-hidden rounded bg-surface-muted">
              <div
                className="bg-primary"
                style={{ width: `${(okPart / max) * 100}%` }}
                title={`${okPart} within SLA`}
              />
              {b.breached > 0 ? (
                <div
                  className="bg-destructive"
                  style={{ width: `${(b.breached / max) * 100}%` }}
                  title={`${b.breached} breached`}
                />
              ) : null}
            </div>
            <span className="w-16 shrink-0 text-right text-xs tabular-nums">
              {b.count}
              {b.breached > 0 ? (
                <span className="ml-1 text-2xs text-destructive">({b.breached})</span>
              ) : null}
            </span>
          </div>
        );
      })}
      <p className="pt-1 text-2xs text-muted-foreground">
        Bars scaled to the largest bucket. Red = SLA-breached. ({total} open total)
      </p>
    </div>
  );
}
