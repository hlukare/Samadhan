"use client";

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

import { AnalyticsFilterBar } from "@/components/analytics/FilterBar";
import { KpiTile, Panel } from "@/components/analytics/primitives";
import { StackedBars, TimeSeriesChart } from "@/components/charts/charts";
import { C } from "@/components/charts/theme";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { pivotChannels } from "@/lib/channels";
import type {
  AnalyticsDimensions,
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

export function TrendsView({
  data,
  days,
  canRefresh,
  dimensions,
}: {
  data: TrendsResponse;
  days: number;
  canRefresh: boolean;
  dimensions?: AnalyticsDimensions | null;
}) {
  return (
    <div className="space-y-6">
      {dimensions ? <AnalyticsFilterBar dimensions={dimensions} /> : null}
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
      <KpiTile
        label="Complaint volume"
        value={Math.round(summary.volume.current)}
        delta={summary.volume.current - summary.volume.prior}
        higherIsBad
        tone="primary"
        hint="vs prior period"
        spark={spark}
      />
      <KpiTile
        label="SLA breach rate"
        value={fmtPct(summary.breach_pct.current)}
        delta={round1(summary.breach_pct.current - summary.breach_pct.prior)}
        deltaUnit="pp"
        higherIsBad
        hint="vs prior period"
      />
      <KpiTile
        label="Negative sentiment"
        value={fmtPct(summary.negative_pct.current)}
        delta={round1(summary.negative_pct.current - summary.negative_pct.prior)}
        deltaUnit="pp"
        higherIsBad
        hint="vs prior period"
      />
      <KpiTile
        label="Auto-resolution rate"
        value={fmtPct(summary.auto_resolve_pct.current)}
        delta={round1(summary.auto_resolve_pct.current - summary.auto_resolve_pct.prior)}
        deltaUnit="pp"
        higherIsBad={false}
        hint="vs prior period"
      />
    </section>
  );
}

// ===== Volume over time ====================================================

function VolumeCard({ volume, bucket }: { volume: TrendPoint[]; bucket: string }) {
  const avg =
    volume.length > 0
      ? Math.round(volume.reduce((s, v) => s + v.count, 0) / volume.length)
      : 0;
  return (
    <Panel title="Complaint volume" subtitle={`per ${bucket}`}>
      <TimeSeriesChart
        data={volume}
        xKey="bucket"
        xFmt={shortBucket}
        series={[{ key: "count", label: "Complaints", color: C.primary, kind: "area" }]}
        refLines={volume.length > 1 ? [{ y: avg, label: `avg ${avg}`, color: C.axis }] : []}
      />
    </Panel>
  );
}

// ===== Category top-movers =================================================

function CategoryMoversCard({ movers }: { movers: CategoryMover[] }) {
  const max = Math.max(1, ...movers.map((m) => m.curr));
  return (
    <Panel title="Category top-movers" subtitle="biggest shifts vs prior period">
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
    </Panel>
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
  return (
    <Panel title="Sentiment trend" subtitle="negative / neutral / positive">
      <StackedBars
        data={points}
        xKey="bucket"
        xFmt={shortBucket}
        series={[
          { key: "negative", label: "negative", color: C.destructive },
          { key: "neutral", label: "neutral", color: C.neutral },
          { key: "positive", label: "positive", color: C.success },
        ]}
      />
    </Panel>
  );
}

// ===== SLA breach-rate trend ===============================================

function SLACard({ points }: { points: SLAPoint[] }) {
  const rows = points.map((p) => ({
    bucket: p.bucket,
    rate: p.total > 0 ? Math.round((p.breached / p.total) * 1000) / 10 : 0,
  }));
  return (
    <Panel title="SLA breach rate" subtitle="share of SLA-bound tickets breached">
      <TimeSeriesChart
        data={rows}
        xKey="bucket"
        xFmt={shortBucket}
        yFmt={(n) => `${n}%`}
        valueFmt={(n) => `${n}%`}
        series={[{ key: "rate", label: "Breach rate", color: C.warning, kind: "line" }]}
        refLines={[{ y: 5, label: "target 5%", color: C.destructive }]}
      />
    </Panel>
  );
}

// ===== Channel mix =========================================================

function ChannelCard({ points }: { points: ChannelPoint[] }) {
  const { rows, series } = pivotChannels(points, 5);
  const colored = series.map((s, i) => ({ ...s, color: C.cat[i] ?? C.cat[C.cat.length - 1] }));
  return (
    <Panel title="Channel mix over time" subtitle="top 5 channels by volume + other">
      <StackedBars data={rows} xKey="bucket" xFmt={shortBucket} series={colored} />
    </Panel>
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
    <div className="rounded-lg border border-border border-l-2 border-l-warning bg-card">
      <div className="space-y-3 p-4">
        <div className="space-y-1">
          <div className="flex flex-wrap items-center gap-1.5">
            <SignalBadge signal={c.signal_type} />
            {c.worst_severity ? <SeverityBadge severity={c.worst_severity} /> : null}
          </div>
          <p className="text-sm font-medium text-foreground">{c.label}</p>
        </div>

        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
          <span className="inline-flex items-center gap-1">
            <AlertOctagon className="h-3 w-3" />
            <span className="tabular-nums">{c.ticket_count}</span> complaints
          </span>
          <span className="inline-flex items-center gap-1">
            <Users className="h-3 w-3" />
            <span className="tabular-nums">{c.customer_count}</span> customers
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
          <div className="rounded-md border border-border bg-surface-muted p-3">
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
      </div>
    </div>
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

// ===== shared =============================================================

function Empty() {
  return (
    <p className="py-8 text-center text-xs text-muted-foreground">
      No data in this window.
    </p>
  );
}

function round1(n: number): number {
  return Math.round(n * 10) / 10;
}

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
