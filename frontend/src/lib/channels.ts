import type { ChannelPoint } from "@/lib/api";

// Pivot the flat (bucket, channel, count) rows the gateway returns into the
// row-per-bucket shape Recharts stacked bars expect, collapsing everything
// past the top-N channels (by total volume) into a single "Other" series.
// Collapsing is what keeps the chart legible — 14 channels is a rainbow, the
// top 5 + Other tells the same story. Totals are preserved exactly.

export type ChannelSeries = { key: string; label: string };
export type ChannelRow = Record<string, string | number>;
export type ChannelPivot = { rows: ChannelRow[]; series: ChannelSeries[] };

const OTHER = "Other";

function prettyLabel(channel: string): string {
  return channel.replace(/_/g, " ");
}

export function pivotChannels(points: ChannelPoint[], topN = 5): ChannelPivot {
  // Total volume per channel → pick the top N.
  const totals = new Map<string, number>();
  const buckets: string[] = [];
  const seenBucket = new Set<string>();
  for (const p of points) {
    totals.set(p.channel, (totals.get(p.channel) ?? 0) + p.count);
    if (!seenBucket.has(p.bucket)) {
      seenBucket.add(p.bucket);
      buckets.push(p.bucket);
    }
  }

  const ranked = Array.from(totals.entries())
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .map(([channel]) => channel);
  const top = new Set(ranked.slice(0, topN));
  const hasOther = ranked.length > topN;

  // Bucket → channelKey → summed count (non-top folded into OTHER).
  const byBucket = new Map<string, Map<string, number>>();
  for (const b of buckets) byBucket.set(b, new Map());
  for (const p of points) {
    const key = top.has(p.channel) ? p.channel : OTHER;
    const m = byBucket.get(p.bucket)!;
    m.set(key, (m.get(key) ?? 0) + p.count);
  }

  const series: ChannelSeries[] = ranked
    .filter((c) => top.has(c))
    .map((c) => ({ key: c, label: prettyLabel(c) }));
  if (hasOther) series.push({ key: OTHER, label: OTHER });

  const rows: ChannelRow[] = buckets.map((bucket) => {
    const m = byBucket.get(bucket)!;
    const row: ChannelRow = { bucket };
    for (const s of series) row[s.key] = m.get(s.key) ?? 0;
    return row;
  });

  return { rows, series };
}
