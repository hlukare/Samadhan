"use client";

// Shared chart primitives for the analytics pages. Recharts leaves, themed by
// passing `hsl(var(--token))` strings straight to SVG fill/stroke — the
// browser resolves the variable per theme, so light/dark needs no JS.
//
// Three primitives cover every analytics chart: TimeSeriesChart (volume, SLA
// rate, hourly), StackedBars (sentiment, channel mix), HBars (aging). All
// share one axis/grid/tooltip treatment so the pages read as one instrument.

import {
  Area,
  Bar,
  BarChart,
  CartesianGrid,
  ComposedChart,
  Line,
  ReferenceLine,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";

import { C, type RefLine, type Series } from "./theme";

export { C } from "./theme";
export type { RefLine, Series } from "./theme";

const TICK = { fill: C.ink, fontSize: 11 } as const;
const AXIS_LINE = { stroke: C.axis } as const;

type Row = Record<string, string | number>;

// ----- tooltip + frame -----------------------------------------------------

type TipPayload = { name: string; value: number; color: string; dataKey: string };

function ChartTooltip({
  active,
  payload,
  label,
  fmt,
  labelFmt,
}: {
  active?: boolean;
  payload?: TipPayload[];
  label?: string;
  fmt: (n: number) => string;
  labelFmt?: (s: string) => string;
}) {
  if (!active || !payload || payload.length === 0) return null;
  return (
    <div className="rounded-md border border-border bg-popover px-2.5 py-1.5 text-2xs shadow-md">
      <p className="mb-1 font-medium tabular-nums text-foreground">
        {labelFmt && typeof label === "string" ? labelFmt(label) : label}
      </p>
      <div className="space-y-0.5">
        {payload
          .filter((p) => p.value != null)
          .map((p) => (
            <div key={p.dataKey} className="flex items-center gap-2">
              <span
                className="h-2 w-2 shrink-0 rounded-[2px]"
                style={{ backgroundColor: p.color }}
              />
              <span className="text-muted-foreground">{p.name}</span>
              <span className="ml-auto pl-3 font-medium tabular-nums text-foreground">
                {fmt(p.value)}
              </span>
            </div>
          ))}
      </div>
    </div>
  );
}

function Empty({ height }: { height: number }) {
  return (
    <div
      style={{ height }}
      className="flex items-center justify-center text-2xs text-muted-foreground"
    >
      No data in this window.
    </div>
  );
}

const idNum = (s: string) => s.replace(/[^a-z0-9]/gi, "");

// ----- TimeSeriesChart -----------------------------------------------------

export function TimeSeriesChart({
  data,
  xKey,
  series,
  refLines = [],
  height = 168,
  xFmt,
  yFmt = (n) => String(n),
  valueFmt = (n) => String(n),
}: {
  data: Row[];
  xKey: string;
  series: Series[];
  refLines?: RefLine[];
  height?: number;
  xFmt?: (s: string) => string;
  yFmt?: (n: number) => string;
  valueFmt?: (n: number) => string;
}) {
  if (data.length === 0) return <Empty height={height} />;
  return (
    <ResponsiveContainer width="100%" height={height}>
      <ComposedChart data={data} margin={{ top: 8, right: 6, bottom: 0, left: -12 }}>
        <defs>
          {series.map((s) => (
            <linearGradient key={s.key} id={`g-${idNum(s.key)}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={s.color} stopOpacity={0.2} />
              <stop offset="100%" stopColor={s.color} stopOpacity={0.02} />
            </linearGradient>
          ))}
        </defs>
        <CartesianGrid stroke={C.grid} vertical={false} />
        <XAxis
          dataKey={xKey}
          tick={TICK}
          tickLine={false}
          axisLine={AXIS_LINE}
          tickFormatter={xFmt}
          minTickGap={16}
        />
        <YAxis
          tick={TICK}
          tickLine={false}
          axisLine={false}
          width={44}
          tickFormatter={yFmt}
          allowDecimals={false}
        />
        <Tooltip
          cursor={{ stroke: C.axis, strokeDasharray: "3 3" }}
          content={<ChartTooltip fmt={valueFmt} labelFmt={xFmt} />}
        />
        {refLines.map((r) => (
          <ReferenceLine
            key={r.label ?? r.y}
            y={r.y}
            stroke={r.color ?? C.axis}
            strokeDasharray="4 3"
            label={
              r.label
                ? { value: r.label, position: "right", fill: C.ink, fontSize: 10 }
                : undefined
            }
          />
        ))}
        {series.map((s) =>
          s.kind === "line" ? (
            <Line
              key={s.key}
              type="monotone"
              dataKey={s.key}
              name={s.label}
              stroke={s.color}
              strokeWidth={1.75}
              dot={false}
              activeDot={{ r: 3 }}
            />
          ) : (
            <Area
              key={s.key}
              type="monotone"
              dataKey={s.key}
              name={s.label}
              stroke={s.color}
              strokeWidth={1.75}
              fill={`url(#g-${idNum(s.key)})`}
              dot={false}
              activeDot={{ r: 3 }}
            />
          ),
        )}
      </ComposedChart>
    </ResponsiveContainer>
  );
}

// ----- StackedBars (vertical) ----------------------------------------------

export function StackedBars({
  data,
  xKey,
  series,
  height = 168,
  xFmt,
  valueFmt = (n) => String(n),
  showLegend = true,
}: {
  data: Row[];
  xKey: string;
  series: Series[];
  height?: number;
  xFmt?: (s: string) => string;
  valueFmt?: (n: number) => string;
  showLegend?: boolean;
}) {
  if (data.length === 0) return <Empty height={height} />;
  return (
    <div>
      <ResponsiveContainer width="100%" height={height}>
        <BarChart data={data} margin={{ top: 8, right: 6, bottom: 0, left: -12 }} barCategoryGap="22%">
          <CartesianGrid stroke={C.grid} vertical={false} />
          <XAxis
            dataKey={xKey}
            tick={TICK}
            tickLine={false}
            axisLine={AXIS_LINE}
            tickFormatter={xFmt}
            minTickGap={16}
          />
          <YAxis tick={TICK} tickLine={false} axisLine={false} width={44} allowDecimals={false} />
          <Tooltip
            cursor={{ fill: "hsl(var(--muted-foreground) / 0.08)" }}
            content={<ChartTooltip fmt={valueFmt} labelFmt={xFmt} />}
          />
          {series.map((s, i) => (
            <Bar
              key={s.key}
              dataKey={s.key}
              name={s.label}
              stackId="s"
              fill={s.color}
              radius={i === series.length - 1 ? [2, 2, 0, 0] : undefined}
              maxBarSize={48}
            />
          ))}
        </BarChart>
      </ResponsiveContainer>
      {showLegend ? <Legend series={series} /> : null}
    </div>
  );
}

// ----- HBars (horizontal, stacked) -----------------------------------------

export function HBars({
  data,
  categoryKey,
  series,
  height = 168,
  valueFmt = (n) => String(n),
  categoryWidth = 64,
}: {
  data: Row[];
  categoryKey: string;
  series: Series[];
  height?: number;
  valueFmt?: (n: number) => string;
  categoryWidth?: number;
}) {
  if (data.length === 0) return <Empty height={height} />;
  return (
    <ResponsiveContainer width="100%" height={height}>
      <BarChart
        layout="vertical"
        data={data}
        margin={{ top: 4, right: 12, bottom: 0, left: 0 }}
        barCategoryGap="28%"
      >
        <CartesianGrid stroke={C.grid} horizontal={false} />
        <XAxis type="number" tick={TICK} tickLine={false} axisLine={AXIS_LINE} allowDecimals={false} />
        <YAxis
          type="category"
          dataKey={categoryKey}
          tick={TICK}
          tickLine={false}
          axisLine={false}
          width={categoryWidth}
        />
        <Tooltip
          cursor={{ fill: "hsl(var(--muted-foreground) / 0.08)" }}
          content={<ChartTooltip fmt={valueFmt} />}
        />
        {series.map((s, i) => (
          <Bar
            key={s.key}
            dataKey={s.key}
            name={s.label}
            stackId="s"
            fill={s.color}
            radius={i === series.length - 1 ? [0, 2, 2, 0] : undefined}
            maxBarSize={22}
          />
        ))}
      </BarChart>
    </ResponsiveContainer>
  );
}

// ----- compact legend ------------------------------------------------------

export function Legend({ series }: { series: Series[] }) {
  return (
    <div className="mt-3 flex flex-wrap gap-x-3.5 gap-y-1">
      {series.map((s) => (
        <span
          key={s.key}
          className="inline-flex items-center gap-1.5 text-2xs text-muted-foreground"
        >
          <span
            className="h-2 w-2 rounded-[2px]"
            style={{ backgroundColor: s.color }}
          />
          {s.label}
        </span>
      ))}
    </div>
  );
}
