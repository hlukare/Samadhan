import { redirect } from "next/navigation";

import { Card, CardContent } from "@/components/ui/card";
import {
  fetchAnalyticsDimensions,
  fetchMe,
  fetchTrends,
  type AnalyticsDimensions,
  type TrendsResponse,
} from "@/lib/api";
import { parseFiltersFromObject } from "@/lib/analytics-filters";

import { TrendsView } from "./TrendsView";

export const dynamic = "force-dynamic";

type SearchParams = Promise<Record<string, string | string[] | undefined>>;

// Trends & Root-Cause — management analytics. Gateway gates the data endpoint
// to supervisor/compliance/admin; we mirror that with a server redirect so a
// non-management deep-link lands on the dashboard instead of a raw 403.
export default async function TrendsPage({
  searchParams,
}: {
  searchParams: SearchParams;
}) {
  let allowed = false;
  let canRefresh = false;
  try {
    const me = await fetchMe();
    allowed = me.roles.some((r) => ["supervisor", "compliance", "admin"].includes(r));
    canRefresh = me.roles.some((r) => ["compliance", "admin"].includes(r));
  } catch {
    allowed = false;
  }
  if (!allowed) redirect("/dashboard");

  const sp = await searchParams;
  const filters = parseFiltersFromObject(sp);

  let dims: AnalyticsDimensions | null = null;
  let data: TrendsResponse | null = null;
  let error: string | null = null;
  try {
    [data, dims] = await Promise.all([
      fetchTrends(filters),
      fetchAnalyticsDimensions(),
    ]);
  } catch (e) {
    error = (e as Error).message;
  }

  if (error || !data) {
    return (
      <Card>
        <CardContent className="p-6 text-sm">
          <p className="font-medium text-destructive">Failed to load trends.</p>
          <p className="mt-1 font-mono text-xs text-muted-foreground">{error}</p>
        </CardContent>
      </Card>
    );
  }

  return (
    <TrendsView
      data={data}
      days={filters.days}
      canRefresh={canRefresh}
      dimensions={dims}
    />
  );
}
