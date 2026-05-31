import Link from "next/link";
import {
  AlertTriangle,
  Bot,
  Clock,
  Inbox,
  ShieldAlert,
  Users,
} from "lucide-react";

import { Sparkline } from "@/components/dashboard/Sparkline";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  fetchDashboardSummary,
  type ActivityRow,
  type DashboardSummary,
  type P0IncidentRow,
  type SLAAtRiskRow,
} from "@/lib/api";
import { cn } from "@/lib/utils";

export const dynamic = "force-dynamic";

export default async function DashboardPage() {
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

  return (
    <div className="space-y-6">
      <PageHeader generatedAt={summary.generated_at} />

      <section className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <KPICard
          label="Tickets · 24h"
          value={kpis.tickets_opened_24h}
          delta={kpis.tickets_opened_24h - kpis.tickets_opened_24_48h}
          hint="opened in the last 24h"
          icon={<Inbox className="h-4 w-4" />}
          spark={sparklines.opened_hourly}
          tone="primary"
        />
        <KPICard
          label="Resolved · 24h"
          value={kpis.tickets_resolved_24h}
          delta={kpis.tickets_resolved_24h - kpis.tickets_resolved_24_48h}
          hint={`${kpis.auto_resolved_24h} auto-resolved (Class A)`}
          icon={<Bot className="h-4 w-4" />}
          spark={sparklines.resolved_hourly}
          tone="success"
        />
        <KPICard
          label="SLA at risk"
          value={kpis.sla_at_risk_count}
          hint="deadline within 4h"
          icon={<Clock className="h-4 w-4" />}
          tone={kpis.sla_at_risk_count > 0 ? "warning" : "muted"}
        />
        <KPICard
          label="Active incidents"
          value={kpis.active_incidents}
          hint={`${kpis.escalated_open} escalated · ${kpis.awaiting_triage} awaiting triage`}
          icon={<ShieldAlert className="h-4 w-4" />}
          tone={kpis.active_incidents > 0 ? "brand" : "muted"}
        />
      </section>

      <section className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <ClassMixCard
          a={kpis.class_a_24h}
          b={kpis.class_b_24h}
          c={kpis.class_c_24h}
        />
        <SLAAtRiskCard rows={sla_at_risk} />
        <P0IncidentsCard rows={p0_incidents} />
      </section>

      <section>
        <ActivityFeedCard rows={activity} />
      </section>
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

// ----- KPI card -----------------------------------------------------------

type Tone = "primary" | "success" | "warning" | "brand" | "muted";

const toneStroke: Record<Tone, string> = {
  primary: "stroke-primary",
  success: "stroke-success",
  warning: "stroke-warning",
  brand:   "stroke-destructive",
  muted:   "stroke-muted-foreground",
};
const toneFill: Record<Tone, string> = {
  primary: "fill-primary/10",
  success: "fill-success/10",
  warning: "fill-warning/10",
  brand:   "fill-destructive/10",
  muted:   "fill-muted",
};
const toneIcon: Record<Tone, string> = {
  primary: "text-primary",
  success: "text-success",
  warning: "text-warning",
  brand:   "text-destructive",
  muted:   "text-muted-foreground",
};

function KPICard({
  label,
  value,
  delta,
  hint,
  icon,
  spark,
  tone,
}: {
  label: string;
  value: number;
  delta?: number;
  hint: string;
  icon: React.ReactNode;
  spark?: number[];
  tone: Tone;
}) {
  return (
    <Card className="overflow-hidden">
      <CardContent className="p-5">
        <div className="flex items-center justify-between">
          <span className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
            {label}
          </span>
          <span className={cn(toneIcon[tone])}>{icon}</span>
        </div>
        <div className="mt-3 flex items-baseline gap-2">
          <span className="text-3xl font-semibold tabular-nums tracking-tight text-foreground">
            {value}
          </span>
          {typeof delta === "number" && delta !== 0 ? (
            <DeltaPill delta={delta} />
          ) : null}
        </div>
        <p className="mt-1 text-xs text-muted-foreground">{hint}</p>
        {spark && spark.length > 0 ? (
          <div className="mt-4 -mx-1 h-9">
            <Sparkline
              values={spark}
              strokeClassName={toneStroke[tone]}
              fillClassName={toneFill[tone]}
              className="block h-9 w-full"
            />
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}

function DeltaPill({ delta }: { delta: number }) {
  const sign = delta > 0 ? "+" : "";
  const positive = delta > 0;
  // For "opened" a rising count is bad-ish, for "resolved" it's good. We
  // keep it tone-neutral here — the parent's tone communicates direction.
  return (
    <span
      className={cn(
        "rounded-sm px-1 py-0.5 font-mono text-2xs",
        positive
          ? "bg-warning-soft text-warning"
          : "bg-success-soft text-success",
      )}
    >
      {sign}
      {delta} vs 24h prior
    </span>
  );
}

// ----- Class A/B/C mix ----------------------------------------------------

function ClassMixCard({ a, b, c }: { a: number; b: number; c: number }) {
  const total = a + b + c;
  const pct = (n: number) => (total === 0 ? 0 : Math.round((n / total) * 100));
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle>Resolution mix · 24h</CardTitle>
        <p className="text-xs text-muted-foreground">
          {total} tickets categorised
        </p>
      </CardHeader>
      <CardContent className="space-y-3">
        <MixRow label="A · AI auto-resolvable" count={a} pct={pct(a)} tone="success" />
        <MixRow label="B · AI ack + ops action" count={b} pct={pct(b)} tone="primary" />
        <MixRow label="C · always HITL"          count={c} pct={pct(c)} tone="brand" />
      </CardContent>
    </Card>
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
    brand:   "bg-destructive",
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

// ----- SLA-at-risk widget -------------------------------------------------

function SLAAtRiskCard({ rows }: { rows: SLAAtRiskRow[] }) {
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="flex items-center gap-2">
          <Clock className="h-4 w-4 text-warning" />
          SLA at risk
        </CardTitle>
        <p className="text-xs text-muted-foreground">
          Deadline within 4 hours, not yet resolved
        </p>
      </CardHeader>
      <CardContent className="pt-0">
        {rows.length === 0 ? (
          <p className="rounded-md bg-surface-muted py-6 text-center text-xs text-muted-foreground">
            All clear — no tickets nearing SLA.
          </p>
        ) : (
          <ul className="divide-y divide-border">
            {rows.map((r) => (
              <li key={r.id} className="py-2.5 text-xs">
                <div className="flex items-center justify-between">
                  <Link
                    href={`/tickets/${r.id}`}
                    className="font-mono text-primary hover:underline"
                  >
                    {r.ticket_no}
                  </Link>
                  <span
                    className={cn(
                      "rounded-sm px-1.5 py-0.5 font-mono text-2xs uppercase tracking-wide",
                      r.minutes_left <= 60
                        ? "bg-brand-soft text-destructive"
                        : "bg-warning-soft text-warning",
                    )}
                  >
                    {formatMinutes(r.minutes_left)}
                  </span>
                </div>
                <div className="mt-0.5 flex items-center justify-between text-muted-foreground">
                  <span className="truncate">
                    {r.category_label ?? r.category ?? "—"}
                  </span>
                  <span className="font-mono">{r.severity ?? "—"}</span>
                </div>
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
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

function P0IncidentsCard({ rows }: { rows: P0IncidentRow[] }) {
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="flex items-center gap-2">
          <ShieldAlert className="h-4 w-4 text-destructive" />
          Active surge incidents
        </CardTitle>
        <p className="text-xs text-muted-foreground">Open or investigating, highest severity first</p>
      </CardHeader>
      <CardContent className="pt-0">
        {rows.length === 0 ? (
          <p className="rounded-md bg-surface-muted py-6 text-center text-xs text-muted-foreground">
            No active surge incidents.
          </p>
        ) : (
          <ul className="divide-y divide-border">
            {rows.map((r) => (
              <li key={r.id} className="py-2.5 text-xs">
                <div className="flex items-center justify-between">
                  <span className="font-mono text-foreground">
                    INC-{r.id.slice(0, 6)}
                  </span>
                  <Badge variant={severityToVariant(r.severity)}>
                    {r.severity}
                  </Badge>
                </div>
                <div className="mt-0.5 flex items-center justify-between text-muted-foreground">
                  <span className="truncate">
                    {(r.affected_category ?? r.affected_product ?? "—") + " · " +
                      (r.geo_city ?? "—")}
                  </span>
                  <span className="flex items-center gap-1">
                    <Users className="h-3 w-3" />
                    <span className="tabular-nums">
                      {r.affected_customer_count}
                    </span>
                  </span>
                </div>
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}

// ----- Activity feed ------------------------------------------------------

function ActivityFeedCard({ rows }: { rows: ActivityRow[] }) {
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="flex items-center gap-2">
          <AlertTriangle className="h-4 w-4 text-muted-foreground" />
          Recent activity
        </CardTitle>
        <p className="text-xs text-muted-foreground">
          Last 20 audit-chained events
        </p>
      </CardHeader>
      <CardContent className="pt-0">
        {rows.length === 0 ? (
          <p className="rounded-md bg-surface-muted py-6 text-center text-xs text-muted-foreground">
            No audit events yet.
          </p>
        ) : (
          <ul className="divide-y divide-border">
            {rows.map((r) => (
              <li key={r.id} className="flex items-center justify-between gap-4 py-2 text-xs">
                <div className="flex min-w-0 items-center gap-3">
                  <Badge variant="muted" className="shrink-0">
                    {r.actor_type}
                  </Badge>
                  <span className="truncate font-mono text-foreground">
                    {r.action}
                  </span>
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
                    <span className="truncate text-muted-foreground">
                      {r.reason}
                    </span>
                  ) : null}
                </div>
                <time className="shrink-0 tabular-nums text-muted-foreground">
                  {new Date(r.at).toLocaleTimeString()}
                </time>
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}
