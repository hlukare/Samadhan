import Link from "next/link";
import {
  AlertOctagon,
  ArrowDownRight,
  ArrowUpRight,
  Banknote,
  Bot,
  MapPin,
  Sparkles,
  Users,
} from "lucide-react";

import { Sparkline } from "@/components/dashboard/Sparkline";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import type {
  CategoryMover,
  ChannelPoint,
  RootCauseCluster,
  SLAPoint,
  SentimentPoint,
  TrendPoint,
  TrendsResponse,
} from "@/lib/api";
import { cn } from "@/lib/utils";

import { RefreshButton } from "./RefreshButton";

const WINDOWS = [
  { days: 7, label: "7 days" },
  { days: 30, label: "30 days" },
  { days: 90, label: "90 days" },
];

// Channel → colour (inline, like the heatmap cells — finite vocabulary).
const CHANNEL_COLORS: Record<string, string> = {
  whatsapp: "#22c55e",
  email: "#6366f1",
  ivr: "#f59e0b",
  ivr_callback: "#f97316",
  rbi_cms: "#ef4444",
  twitter: "#0ea5e9",
  twitter_dm: "#38bdf8",
  branch: "#10b981",
  letter: "#a855f7",
  internet_banking: "#3b82f6",
  mobile_app: "#14b8a6",
  atm: "#eab308",
  sms: "#8b5cf6",
  unknown: "#9ca3af",
};

export function TrendsView({
  data,
  days,
  canRefresh,
}: {
  data: TrendsResponse;
  days: number;
  canRefresh: boolean;
}) {
  return (
    <div className="space-y-6">
      <header className="flex flex-wrap items-baseline justify-between gap-3">
        <div className="space-y-1">
          <h1 className="text-xl font-semibold tracking-tight text-foreground">
            Trends &amp; Root-Cause
          </h1>
          <p className="text-sm text-muted-foreground">
            What&apos;s changing across complaints, and the shared causes behind
            clusters of them.
          </p>
        </div>
        <WindowSelector days={days} />
      </header>

      <SummaryTiles summary={data.summary} volume={data.volume} />

      <section className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <VolumeCard volume={data.volume} bucket={data.bucket} />
        <CategoryMoversCard movers={data.category_movers} />
        <SentimentCard points={data.sentiment} />
        <SLACard points={data.sla} />
        <div className="lg:col-span-2">
          <ChannelCard points={data.channel} />
        </div>
      </section>

      <RootCauseSection clusters={data.clusters} canRefresh={canRefresh} days={days} />
    </div>
  );
}

// ===== Window selector =====================================================

function WindowSelector({ days }: { days: number }) {
  return (
    <div className="inline-flex overflow-hidden rounded-md border border-input">
      {WINDOWS.map((w, i) => (
        <Link
          key={w.days}
          href={`/trends?days=${w.days}`}
          className={cn(
            "px-3 py-1.5 text-xs transition-colors",
            i > 0 && "border-l border-input",
            w.days === days
              ? "bg-surface-muted font-medium text-foreground"
              : "bg-background text-muted-foreground hover:text-foreground",
          )}
        >
          {w.label}
        </Link>
      ))}
    </div>
  );
}

// ===== Summary tiles =======================================================

function SummaryTiles({
  summary,
  volume,
}: {
  summary: TrendsResponse["summary"];
  volume: TrendPoint[];
}) {
  const spark = volume.map((v) => v.count);
  return (
    <section className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
      <Tile
        label="Complaint volume"
        value={String(Math.round(summary.volume.current))}
        delta={summary.volume.current - summary.volume.prior}
        unit=""
        higherIsBad
        spark={spark}
      />
      <Tile
        label="SLA breach rate"
        value={fmtPct(summary.breach_pct.current)}
        delta={summary.breach_pct.current - summary.breach_pct.prior}
        unit="pp"
        higherIsBad
      />
      <Tile
        label="Negative sentiment"
        value={fmtPct(summary.negative_pct.current)}
        delta={summary.negative_pct.current - summary.negative_pct.prior}
        unit="pp"
        higherIsBad
      />
      <Tile
        label="Auto-resolution rate"
        value={fmtPct(summary.auto_resolve_pct.current)}
        delta={summary.auto_resolve_pct.current - summary.auto_resolve_pct.prior}
        unit="pp"
        higherIsBad={false}
      />
    </section>
  );
}

function Tile({
  label,
  value,
  delta,
  unit,
  higherIsBad,
  spark,
}: {
  label: string;
  value: string;
  delta: number;
  unit: string;
  higherIsBad: boolean;
  spark?: number[];
}) {
  return (
    <Card className="overflow-hidden">
      <CardContent className="p-5">
        <span className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
          {label}
        </span>
        <div className="mt-2 flex items-baseline gap-2">
          <span className="text-3xl font-semibold tabular-nums tracking-tight text-foreground">
            {value}
          </span>
          <DeltaPill delta={delta} unit={unit} higherIsBad={higherIsBad} />
        </div>
        <p className="mt-1 text-2xs text-muted-foreground">vs prior period</p>
        {spark && spark.length > 1 ? (
          <div className="mt-3 -mx-1 h-8">
            <Sparkline values={spark} className="block h-8 w-full" />
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}

function DeltaPill({
  delta,
  unit,
  higherIsBad,
}: {
  delta: number;
  unit: string;
  higherIsBad: boolean;
}) {
  const rounded = Math.round(delta * 10) / 10;
  if (rounded === 0) {
    return <span className="text-2xs text-muted-foreground">no change</span>;
  }
  const up = rounded > 0;
  const bad = higherIsBad ? up : !up;
  const Icon = up ? ArrowUpRight : ArrowDownRight;
  return (
    <span
      className={cn(
        "inline-flex items-center gap-0.5 rounded-sm px-1 py-0.5 font-mono text-2xs",
        bad ? "bg-brand-soft text-destructive" : "bg-success-soft text-success",
      )}
    >
      <Icon className="h-3 w-3" />
      {up ? "+" : ""}
      {rounded}
      {unit}
    </span>
  );
}

// ===== Volume over time ====================================================

function VolumeCard({ volume, bucket }: { volume: TrendPoint[]; bucket: string }) {
  const max = Math.max(1, ...volume.map((v) => v.count));
  return (
    <ChartCard title="Complaint volume" subtitle={`per ${bucket}`}>
      {volume.length === 0 ? (
        <Empty />
      ) : (
        <div className="flex items-end gap-1" style={{ height: 120 }}>
          {volume.map((v) => (
            <div key={v.bucket} className="flex flex-1 flex-col items-center gap-1">
              <div
                className="w-full rounded-t bg-primary"
                style={{ height: `${(v.count / max) * 96}px` }}
                title={`${v.bucket}: ${v.count}`}
              />
              <span className="text-[9px] text-muted-foreground">
                {shortBucket(v.bucket)}
              </span>
            </div>
          ))}
        </div>
      )}
    </ChartCard>
  );
}

// ===== Category top-movers =================================================

function CategoryMoversCard({ movers }: { movers: CategoryMover[] }) {
  const max = Math.max(1, ...movers.map((m) => m.curr));
  return (
    <ChartCard title="Category top-movers" subtitle="biggest shifts vs prior period">
      {movers.length === 0 ? (
        <Empty />
      ) : (
        <ul className="space-y-2.5">
          {movers.map((m) => (
            <li key={m.category} className="text-xs">
              <div className="flex items-center justify-between gap-2">
                <span className="truncate text-foreground">{m.label}</span>
                <span className="flex items-center gap-2">
                  <span className="tabular-nums text-muted-foreground">{m.curr}</span>
                  <MoverBadge pct={m.pct_change} prev={m.prev} />
                </span>
              </div>
              <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-muted">
                <div
                  className="h-full rounded-full bg-primary"
                  style={{ width: `${(m.curr / max) * 100}%` }}
                />
              </div>
            </li>
          ))}
        </ul>
      )}
    </ChartCard>
  );
}

function MoverBadge({ pct, prev }: { pct: number; prev: number }) {
  if (prev === 0 && pct >= 100) {
    return <Badge variant="warning">new</Badge>;
  }
  const rounded = Math.round(pct);
  if (rounded === 0) return <span className="text-2xs text-muted-foreground">flat</span>;
  const up = rounded > 0;
  return (
    <span
      className={cn(
        "inline-flex items-center gap-0.5 font-mono text-2xs",
        up ? "text-destructive" : "text-success",
      )}
    >
      {up ? <ArrowUpRight className="h-3 w-3" /> : <ArrowDownRight className="h-3 w-3" />}
      {up ? "+" : ""}
      {rounded}%
    </span>
  );
}

// ===== Sentiment trend =====================================================

function SentimentCard({ points }: { points: SentimentPoint[] }) {
  const max = Math.max(
    1,
    ...points.map((p) => p.negative + p.neutral + p.positive),
  );
  return (
    <ChartCard title="Sentiment trend" subtitle="negative / neutral / positive">
      {points.length === 0 ? (
        <Empty />
      ) : (
        <>
          <div className="flex items-end gap-1" style={{ height: 120 }}>
            {points.map((p) => {
              const total = p.negative + p.neutral + p.positive;
              return (
                <div
                  key={p.bucket}
                  className="flex flex-1 flex-col items-center gap-1"
                  title={`${p.bucket} · ${p.negative} neg / ${p.neutral} neu / ${p.positive} pos`}
                >
                  <div
                    className="flex w-full flex-col-reverse overflow-hidden rounded-t"
                    style={{ height: `${(total / max) * 96}px` }}
                  >
                    <div className="bg-destructive" style={{ flexGrow: p.negative }} />
                    <div className="bg-muted-foreground/40" style={{ flexGrow: p.neutral }} />
                    <div className="bg-success" style={{ flexGrow: p.positive }} />
                  </div>
                  <span className="text-[9px] text-muted-foreground">
                    {shortBucket(p.bucket)}
                  </span>
                </div>
              );
            })}
          </div>
          <Legend
            items={[
              { label: "negative", className: "bg-destructive" },
              { label: "neutral", className: "bg-muted-foreground/40" },
              { label: "positive", className: "bg-success" },
            ]}
          />
        </>
      )}
    </ChartCard>
  );
}

// ===== SLA breach-rate trend ===============================================

function SLACard({ points }: { points: SLAPoint[] }) {
  return (
    <ChartCard title="SLA breach rate" subtitle="share of SLA-bound tickets breached">
      {points.length === 0 ? (
        <Empty />
      ) : (
        <div className="flex items-end gap-1" style={{ height: 120 }}>
          {points.map((p) => {
            const rate = p.total > 0 ? (p.breached / p.total) * 100 : 0;
            const tone =
              rate >= 20 ? "bg-destructive" : rate >= 5 ? "bg-warning" : "bg-success";
            return (
              <div key={p.bucket} className="flex flex-1 flex-col items-center gap-1">
                <div
                  className={cn("w-full rounded-t", tone)}
                  style={{ height: `${Math.max(2, (rate / 100) * 96)}px` }}
                  title={`${p.bucket}: ${rate.toFixed(0)}% (${p.breached}/${p.total})`}
                />
                <span className="text-[9px] text-muted-foreground">
                  {shortBucket(p.bucket)}
                </span>
              </div>
            );
          })}
        </div>
      )}
    </ChartCard>
  );
}

// ===== Channel mix =========================================================

function ChannelCard({ points }: { points: ChannelPoint[] }) {
  // Pivot the flat (bucket, channel, count) rows into per-bucket stacks.
  const buckets: string[] = [];
  const channels = new Set<string>();
  const byBucket = new Map<string, Map<string, number>>();
  for (const p of points) {
    if (!byBucket.has(p.bucket)) {
      byBucket.set(p.bucket, new Map());
      buckets.push(p.bucket);
    }
    byBucket.get(p.bucket)!.set(p.channel, p.count);
    channels.add(p.channel);
  }
  const channelList = Array.from(channels).sort();
  const max = Math.max(
    1,
    ...buckets.map((b) =>
      Array.from(byBucket.get(b)!.values()).reduce((a, c) => a + c, 0),
    ),
  );
  return (
    <ChartCard title="Channel mix over time" subtitle="which channels are growing">
      {buckets.length === 0 ? (
        <Empty />
      ) : (
        <>
          <div className="flex items-end gap-1" style={{ height: 120 }}>
            {buckets.map((b) => {
              const m = byBucket.get(b)!;
              const total = Array.from(m.values()).reduce((a, c) => a + c, 0);
              return (
                <div key={b} className="flex flex-1 flex-col items-center gap-1">
                  <div
                    className="flex w-full flex-col-reverse overflow-hidden rounded-t"
                    style={{ height: `${(total / max) * 96}px` }}
                    title={`${b}: ${total}`}
                  >
                    {channelList.map((c) => {
                      const n = m.get(c) ?? 0;
                      if (n === 0) return null;
                      return (
                        <div
                          key={c}
                          style={{
                            flexGrow: n,
                            backgroundColor: CHANNEL_COLORS[c] ?? CHANNEL_COLORS.unknown,
                          }}
                        />
                      );
                    })}
                  </div>
                  <span className="text-[9px] text-muted-foreground">
                    {shortBucket(b)}
                  </span>
                </div>
              );
            })}
          </div>
          <Legend
            items={channelList.map((c) => ({
              label: c.replace(/_/g, " "),
              color: CHANNEL_COLORS[c] ?? CHANNEL_COLORS.unknown,
            }))}
          />
        </>
      )}
    </ChartCard>
  );
}

// ===== Root-cause clusters =================================================

function RootCauseSection({
  clusters,
  canRefresh,
  days,
}: {
  clusters: RootCauseCluster[];
  canRefresh: boolean;
  days: number;
}) {
  return (
    <section className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <AlertOctagon className="h-4 w-4 text-warning" />
          <h2 className="text-base font-semibold text-foreground">
            Root-cause clusters
          </h2>
          <span className="text-xs text-muted-foreground">
            patterns across {clusters.length} cluster{clusters.length === 1 ? "" : "s"}
          </span>
        </div>
        {canRefresh ? <RefreshButton days={days} /> : null}
      </div>

      {clusters.length === 0 ? (
        <Card>
          <CardContent className="px-6 py-10 text-center text-sm text-muted-foreground">
            No clusters in this window. Patterns surface once ≥3 complaints share a
            signal (same geo×category, same failed beneficiary, or an active
            incident).
          </CardContent>
        </Card>
      ) : (
        <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
          {clusters.map((c) => (
            <ClusterCard key={c.signature} cluster={c} />
          ))}
        </div>
      )}
    </section>
  );
}

function ClusterCard({ cluster: c }: { cluster: RootCauseCluster }) {
  return (
    <Card className="border-l-2 border-l-warning">
      <CardContent className="space-y-3 p-4">
        <div className="flex items-start justify-between gap-2">
          <div className="space-y-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <SignalBadge signal={c.signal_type} />
              {c.worst_severity ? <SeverityBadge severity={c.worst_severity} /> : null}
            </div>
            <p className="text-sm font-medium text-foreground">{c.label}</p>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
          <span className="inline-flex items-center gap-1">
            <AlertOctagon className="h-3 w-3" />
            {c.ticket_count} complaints
          </span>
          <span className="inline-flex items-center gap-1">
            <Users className="h-3 w-3" />
            {c.customer_count} customers
          </span>
          {c.amount_paise > 0 ? (
            <span className="inline-flex items-center gap-1">
              <Banknote className="h-3 w-3" />
              {fmtRupees(c.amount_paise)}
            </span>
          ) : null}
          {c.geo_city ? (
            <span className="inline-flex items-center gap-1">
              <MapPin className="h-3 w-3" />
              {c.geo_city}
            </span>
          ) : null}
        </div>

        {c.narrative ? (
          <div className="rounded-md border border-border bg-surface-muted/60 p-3">
            <div className="mb-1 flex items-center gap-1.5 text-2xs font-medium uppercase tracking-wider text-muted-foreground">
              <Sparkles className="h-3 w-3 text-primary" />
              {c.narrative_model === "incident-detector"
                ? "Detector hypothesis"
                : "Gen-AI root-cause"}
            </div>
            <p className="text-sm leading-relaxed text-foreground">{c.narrative}</p>
            {c.narrative_model && c.narrative_model !== "incident-detector" ? (
              <p className="mt-1.5 flex items-center gap-1 text-2xs text-muted-foreground/70">
                <Bot className="h-3 w-3" />
                {c.narrative_model}
              </p>
            ) : null}
          </div>
        ) : (
          <p className="text-2xs italic text-muted-foreground">
            No narrative cached yet — showing the deterministic pattern. Use
            &ldquo;Regenerate narratives&rdquo; to author one.
          </p>
        )}

        <div className="flex flex-wrap items-center gap-1.5">
          {c.incident_id ? (
            <Link
              href={`/incidents/${c.incident_id}`}
              className="rounded border border-border bg-background px-1.5 py-0.5 font-mono text-2xs text-primary hover:underline"
            >
              INC-{c.incident_id.slice(0, 8)}
            </Link>
          ) : null}
          {c.sample_tickets.map((s) => (
            <Link
              key={s.id}
              href={`/tickets/${s.id}`}
              className="rounded border border-border bg-background px-1.5 py-0.5 font-mono text-2xs text-primary hover:underline"
            >
              {s.ticket_no}
            </Link>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}

function SignalBadge({ signal }: { signal: RootCauseCluster["signal_type"] }) {
  const map: Record<
    RootCauseCluster["signal_type"],
    { label: string; variant: "primary" | "warning" | "destructive" }
  > = {
    geo_category: { label: "emerging · geo×category", variant: "primary" },
    shared_beneficiary: { label: "shared beneficiary", variant: "warning" },
    incident: { label: "incident cluster", variant: "destructive" },
  };
  const m = map[signal];
  return <Badge variant={m.variant}>{m.label}</Badge>;
}

function SeverityBadge({ severity }: { severity: string }) {
  if (severity === "P0") return <Badge variant="destructive">{severity}</Badge>;
  if (severity === "P1" || severity === "P2")
    return <Badge variant="warning">{severity}</Badge>;
  return <Badge variant="muted">{severity}</Badge>;
}

// ===== Shared building blocks ==============================================

function ChartCard({
  title,
  subtitle,
  children,
}: {
  title: string;
  subtitle?: string;
  children: React.ReactNode;
}) {
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">{title}</CardTitle>
        {subtitle ? (
          <p className="text-xs text-muted-foreground">{subtitle}</p>
        ) : null}
      </CardHeader>
      <CardContent className="pt-0">{children}</CardContent>
    </Card>
  );
}

function Legend({
  items,
}: {
  items: { label: string; className?: string; color?: string }[];
}) {
  return (
    <div className="mt-3 flex flex-wrap gap-x-3 gap-y-1">
      {items.map((it) => (
        <span key={it.label} className="inline-flex items-center gap-1 text-2xs text-muted-foreground">
          <span
            className={cn("h-2 w-2 rounded-sm", it.className)}
            style={it.color ? { backgroundColor: it.color } : undefined}
          />
          {it.label}
        </span>
      ))}
    </div>
  );
}

function Empty() {
  return (
    <p className="py-8 text-center text-xs text-muted-foreground">
      No data in this window.
    </p>
  );
}

// ===== formatters ==========================================================

function fmtPct(n: number): string {
  return `${(Math.round(n * 10) / 10).toFixed(1)}%`;
}

function fmtRupees(paise: number): string {
  return `₹${(paise / 100).toLocaleString("en-IN")}`;
}

// 'YYYY-MM-DD' → 'MM-DD' for compact axis labels.
function shortBucket(b: string): string {
  return b.length >= 10 ? b.slice(5) : b;
}
