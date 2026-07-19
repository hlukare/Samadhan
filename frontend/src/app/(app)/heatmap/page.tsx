import { AlertOctagon } from "lucide-react";

import { AnalyticsFilterBar } from "@/components/analytics/FilterBar";
import { Panel } from "@/components/analytics/primitives";
import { TimeSeriesChart } from "@/components/charts/charts";
import { C } from "@/components/charts/theme";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import {
  fetchAnalyticsDimensions,
  fetchHeatmap,
  type AnalyticsDimensions,
  type HeatmapResponse,
} from "@/lib/api";
import { parseFiltersFromObject } from "@/lib/analytics-filters";

export const dynamic = "force-dynamic";

// Geo×category complaint heatmap — the ops "where is it hurting right now"
// view. Cities × categories matrix with single-hue intensity by volume, city
// totals with surge badges, and a 24h volume area chart.
export default async function HeatmapPage({
  searchParams,
}: {
  searchParams: Record<string, string | string[] | undefined>;
}) {
  const filters = parseFiltersFromObject(searchParams);
  let data: HeatmapResponse | null = null;
  let dims: AnalyticsDimensions | null = null;
  let error: string | null = null;
  try {
    data = await fetchHeatmap(filters);
  } catch (e) {
    error = (e as Error).message;
  }
  try {
    dims = await fetchAnalyticsDimensions();
  } catch {
    dims = null;
  }

  if (error || !data) {
    return (
      <Card>
        <CardContent className="p-6 text-sm">
          <p className="font-medium text-destructive">Failed to load heatmap.</p>
          <p className="mt-1 font-mono text-xs text-muted-foreground">{error}</p>
        </CardContent>
      </Card>
    );
  }

  const categories = [...data.categories].sort();
  const cellMap = new Map<string, number>();
  let max = 0;
  for (const cell of data.cells) {
    cellMap.set(`${cell.city}|${cell.category}`, cell.count);
    if (cell.count > max) max = cell.count;
  }

  return (
    <div className="space-y-6">
      {dims ? <AnalyticsFilterBar dimensions={dims} /> : null}
      <header className="space-y-1">
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          Complaint heatmap
        </h1>
        <p className="text-sm text-muted-foreground">
          Live volume by city × category. Darker = more complaints. Cities with an
          active surge incident are flagged.
        </p>
      </header>

      <Panel
        title="City × category intensity"
        subtitle="Open + recent complaints in the current window"
        meta={<HeatScale max={max} />}
        contentClassName="overflow-x-auto p-3"
      >
        <table className="min-w-full border-separate border-spacing-1">
          <thead>
            <tr>
              <th className="px-2 py-1 text-left text-2xs font-medium uppercase tracking-wider text-muted-foreground">
                City
              </th>
              {categories.map((cat) => (
                <th
                  key={cat}
                  className="px-2 py-1 text-center text-2xs font-medium uppercase tracking-wider text-muted-foreground"
                >
                  {cat.replace(/_/g, " ")}
                </th>
              ))}
              <th className="px-2 py-1 text-right text-2xs font-medium uppercase tracking-wider text-muted-foreground">
                Total
              </th>
            </tr>
          </thead>
          <tbody>
            {data.cities.map((city) => (
              <tr key={city.city}>
                <td className="whitespace-nowrap px-2 py-1 text-sm font-medium text-foreground">
                  {city.has_active_incident ? (
                    <AlertOctagon className="mr-1 inline h-3 w-3 text-destructive" />
                  ) : null}
                  {city.city}
                </td>
                {categories.map((cat) => {
                  const n = cellMap.get(`${city.city}|${cat}`) ?? 0;
                  return (
                    <td key={cat} className="p-0">
                      <Cell count={n} max={max} />
                    </td>
                  );
                })}
                <td className="whitespace-nowrap px-2 py-1 text-right">
                  <span className="font-mono text-sm font-semibold tabular-nums text-foreground">
                    {city.total}
                  </span>
                  {city.at_risk > 0 ? (
                    <Badge variant="warning" className="ml-1.5">
                      {city.at_risk} at risk
                    </Badge>
                  ) : null}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </Panel>

      <Panel title="Volume · last 24h" subtitle="Complaints received per hour">
        <TimeSeriesChart
          data={data.hourly}
          xKey="hour"
          height={140}
          series={[
            { key: "count", label: "Complaints", color: C.primary, kind: "area" },
          ]}
        />
      </Panel>
    </div>
  );
}

// Single-hue heat: transparent (0) → brand at full intensity, via the --brand
// token so it themes light/dark instead of a hard-coded red literal.
function Cell({ count, max }: { count: number; max: number }) {
  const intensity = max > 0 ? count / max : 0;
  const alpha = count === 0 ? 0 : 0.12 + intensity * 0.78;
  return (
    <div
      className="flex h-9 min-w-[3rem] items-center justify-center rounded text-xs font-medium tabular-nums"
      style={{
        backgroundColor: count === 0 ? "transparent" : `hsl(var(--brand) / ${alpha})`,
        color: intensity > 0.55 ? "hsl(var(--brand-foreground))" : "inherit",
        border: count === 0 ? "1px dashed hsl(var(--border))" : "none",
      }}
    >
      {count > 0 ? count : ""}
    </div>
  );
}

// Legend ramp: 0 → max, shown as five swatches at increasing intensity.
function HeatScale({ max }: { max: number }) {
  const steps = [0.12, 0.32, 0.52, 0.72, 0.9];
  return (
    <span className="inline-flex items-center gap-1.5">
      <span>0</span>
      <span className="flex overflow-hidden rounded-sm">
        {steps.map((a) => (
          <span
            key={a}
            className="h-3 w-4"
            style={{ backgroundColor: `hsl(var(--brand) / ${a})` }}
          />
        ))}
      </span>
      <span className="tabular-nums">{max}</span>
    </span>
  );
}
