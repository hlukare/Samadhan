"use client";

// Drillable complaint breakdown — the PowerBI-style centerpiece. Renders the
// current grouping as horizontal bars; clicking a bar cross-filters to that
// value AND descends one level down its hierarchy (city -> branch -> agent ->
// customer; category -> sub_category). The grouping dimension lives in the URL
// (`gb`) alongside the filter lens, so a drilled view is shareable too.

import { ChevronRight } from "lucide-react";
import { usePathname, useRouter } from "next/navigation";
import { useTransition } from "react";
import {
  Bar,
  BarChart,
  Cell,
  LabelList,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";

import { Panel } from "@/components/analytics/primitives";
import { C } from "@/components/charts/theme";
import {
  applyDrill,
  DRILL_NEXT,
  GROUP_BY_FIELD,
  GROUP_BY_LABEL,
  toQuery,
  type AnalyticsFilters,
} from "@/lib/analytics-filters";
import type { BreakdownRow } from "@/lib/api";
import { cn } from "@/lib/utils";

const GROUP_OPTIONS = [
  "city",
  "state",
  "branch",
  "agent",
  "customer",
  "category",
  "sub_category",
  "channel",
  "severity",
  "tier",
  "sentiment",
  "status",
];

export function DrillBreakdown({
  rows,
  groupBy,
  filters,
  total,
}: {
  rows: BreakdownRow[];
  groupBy: string;
  filters: AnalyticsFilters;
  total: number;
}) {
  const router = useRouter();
  const pathname = usePathname();
  const [pending, startTransition] = useTransition();

  const canDrill = DRILL_NEXT[groupBy] != null && GROUP_BY_FIELD[groupBy] != null;

  const navigate = (next: AnalyticsFilters, gb: string) => {
    const params = new URLSearchParams(toQuery(next));
    params.set("gb", gb);
    startTransition(() =>
      router.push(`${pathname}?${params.toString()}`, { scroll: false }),
    );
  };

  const drill = (key: string) => {
    if (!canDrill) return;
    navigate(applyDrill(filters, groupBy, key), DRILL_NEXT[groupBy] as string);
  };

  const height = Math.max(140, rows.length * 30 + 16);

  return (
    <Panel
      title="Complaints breakdown"
      subtitle={
        canDrill
          ? `By ${GROUP_BY_LABEL[groupBy].toLowerCase()} · click a bar to drill into ${GROUP_BY_LABEL[
              DRILL_NEXT[groupBy] as string
            ].toLowerCase()}`
          : `By ${GROUP_BY_LABEL[groupBy].toLowerCase()}`
      }
      contentClassName={cn(pending && "opacity-70")}
      meta={
        <label className="flex items-center gap-1.5 text-2xs text-muted-foreground">
          Group by
          <select
            value={groupBy}
            onChange={(e) => navigate(filters, e.target.value)}
            className="h-6 rounded border border-border bg-background px-1.5 text-2xs text-foreground focus:outline-none focus:ring-1 focus:ring-ring"
          >
            {GROUP_OPTIONS.map((g) => (
              <option key={g} value={g}>
                {GROUP_BY_LABEL[g]}
              </option>
            ))}
          </select>
        </label>
      }
    >
      {rows.length === 0 ? (
        <p className="rounded-md bg-surface-muted py-10 text-center text-xs text-muted-foreground">
          No complaints match this lens.
        </p>
      ) : (
        <ResponsiveContainer width="100%" height={height}>
          <BarChart
            layout="vertical"
            data={rows}
            margin={{ top: 0, right: 36, bottom: 0, left: 4 }}
            barCategoryGap="24%"
          >
            <XAxis type="number" hide />
            <YAxis
              type="category"
              dataKey="label"
              width={132}
              tick={{ fontSize: 11, fill: "hsl(var(--muted-foreground))" }}
              tickLine={false}
              axisLine={false}
              interval={0}
            />
            <Tooltip
              cursor={{ fill: "hsl(var(--muted-foreground) / 0.08)" }}
              formatter={(v) => [Number(v).toLocaleString(), "Complaints"]}
              contentStyle={{
                fontSize: 12,
                borderRadius: 8,
                border: "1px solid hsl(var(--border))",
                background: "hsl(var(--popover))",
                color: "hsl(var(--popover-foreground))",
              }}
            />
            <Bar
              dataKey="count"
              radius={[0, 3, 3, 0]}
              maxBarSize={20}
              isAnimationActive={false}
              cursor={canDrill ? "pointer" : "default"}
              onClick={(_data, index) => {
                const r = rows[index];
                if (r) drill(r.key);
              }}
            >
              {rows.map((r) => (
                <Cell key={r.key} fill={C.primary} />
              ))}
              <LabelList
                dataKey="count"
                position="right"
                className="fill-muted-foreground"
                style={{ fontSize: 11 }}
                formatter={(v) => Number(v).toLocaleString()}
              />
            </Bar>
          </BarChart>
        </ResponsiveContainer>
      )}
      <p className="mt-2 text-2xs text-muted-foreground">
        {total.toLocaleString()} complaints in scope
        {canDrill && rows.length > 0 ? (
          <span className="ml-1 inline-flex items-center text-primary">
            <ChevronRight className="h-3 w-3" /> drillable
          </span>
        ) : null}
      </p>
    </Panel>
  );
}
