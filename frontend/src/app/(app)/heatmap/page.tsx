import { AlertOctagon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { fetchHeatmap, type HeatmapResponse } from "@/lib/api";

export const dynamic = "force-dynamic";

// Geo×category complaint heatmap — the ops "where is it hurting right now"
// view. Cities × categories matrix with colour intensity by volume, city
// totals with surge badges, and a 24h volume strip.
export default async function HeatmapPage() {
  let data: HeatmapResponse | null = null;
  let error: string | null = null;
  try {
    data = await fetchHeatmap();
  } catch (e) {
    error = (e as Error).message;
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
  const maxHourly = Math.max(1, ...data.hourly.map((h) => h.count));

  return (
    <div className="space-y-4">
      <header className="space-y-1">
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          Complaint heatmap
        </h1>
        <p className="text-xs text-muted-foreground">
          Live volume by city × category. Darker = more complaints. Cities with
          an active surge incident are flagged.
        </p>
      </header>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">City × category intensity</CardTitle>
        </CardHeader>
        <CardContent className="overflow-x-auto pt-0">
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
                <th className="px-2 py-1 text-center text-2xs font-medium uppercase tracking-wider text-muted-foreground">
                  Total
                </th>
              </tr>
            </thead>
            <tbody>
              {data.cities.map((city) => (
                <tr key={city.city}>
                  <td className="whitespace-nowrap px-2 py-1 text-sm font-medium text-foreground">
                    {city.city}
                    {city.has_active_incident ? (
                      <AlertOctagon className="ml-1 inline h-3 w-3 text-destructive" />
                    ) : null}
                  </td>
                  {categories.map((cat) => {
                    const n = cellMap.get(`${city.city}|${cat}`) ?? 0;
                    return (
                      <td key={cat} className="p-0">
                        <Cell count={n} max={max} />
                      </td>
                    );
                  })}
                  <td className="px-2 py-1 text-center">
                    <span className="font-mono text-sm font-semibold text-foreground">
                      {city.total}
                    </span>
                    {city.at_risk > 0 ? (
                      <Badge variant="warning" className="ml-1">
                        {city.at_risk} at risk
                      </Badge>
                    ) : null}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">Volume · last 24h</CardTitle>
        </CardHeader>
        <CardContent className="pt-0">
          {data.hourly.length === 0 ? (
            <p className="text-xs text-muted-foreground">No tickets in the last 24h.</p>
          ) : (
            <div className="flex items-end gap-1" style={{ height: 80 }}>
              {data.hourly.map((h) => (
                <div key={h.hour} className="flex flex-1 flex-col items-center gap-1">
                  <div
                    className="w-full rounded-t bg-primary"
                    style={{ height: `${(h.count / maxHourly) * 64}px` }}
                    title={`${h.hour}: ${h.count}`}
                  />
                  <span className="text-2xs text-muted-foreground">{h.hour}</span>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

// Cell shades from transparent (0) to solid destructive (max) via inline
// alpha so it reads as a true heat gradient without per-shade Tailwind classes.
function Cell({ count, max }: { count: number; max: number }) {
  const intensity = max > 0 ? count / max : 0;
  const alpha = count === 0 ? 0 : 0.15 + intensity * 0.7;
  return (
    <div
      className="flex h-9 min-w-[3rem] items-center justify-center rounded text-xs font-medium"
      style={{
        backgroundColor: count === 0 ? "transparent" : `rgba(220, 38, 38, ${alpha})`,
        color: intensity > 0.5 ? "white" : "inherit",
        border: count === 0 ? "1px dashed hsl(var(--border))" : "none",
      }}
    >
      {count > 0 ? count : ""}
    </div>
  );
}
