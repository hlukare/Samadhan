"use client";

// Global analytics filter bar — one lens across dashboard / trends / reports /
// heatmap. The URL query string IS the state (parseFiltersFromParams /
// toQuery), so filters are shareable and survive reload + back/forward. Changes
// apply through a transition so the server components re-render without a
// full-page flash.

import { Download, FileText, X } from "lucide-react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useTransition } from "react";

import { CustomerSearch } from "@/components/analytics/CustomerSearch";
import { DateRangeControl } from "@/components/analytics/DateRangeControl";
import { FilterCombobox } from "@/components/analytics/FilterCombobox";
import type { AnalyticsDimensions, DimOption } from "@/lib/api";
import {
  countActive,
  FILTER_KEYS,
  parseFiltersFromParams,
  toQuery,
  type AnalyticsFilters,
  type FilterKey,
} from "@/lib/analytics-filters";
import { cn } from "@/lib/utils";


// Short labels for active-filter chips.
const KEY_LABEL: Record<FilterKey, string> = {
  state: "State",
  city: "City",
  branch: "Branch",
  agent: "Agent",
  customer: "Customer",
  tier: "Tier",
  category: "Category",
  sub: "Sub-cat",
  channel: "Channel",
  severity: "Severity",
};

export function AnalyticsFilterBar({
  dimensions,
}: {
  dimensions: AnalyticsDimensions;
}) {
  const router = useRouter();
  const pathname = usePathname();
  const sp = useSearchParams();
  const [pending, startTransition] = useTransition();
  const f = parseFiltersFromParams(sp);

  const apply = (next: AnalyticsFilters) => {
    const q = toQuery(next);
    startTransition(() =>
      router.replace(q ? `${pathname}?${q}` : pathname, { scroll: false }),
    );
  };
  const setField = (k: FilterKey, v: string) =>
    apply({ ...f, [k]: v || undefined });
  // selecting a preset clears any custom range
  const setDays = (d: number) =>
    apply({ ...f, days: d, from: undefined, to: undefined });
  const clearAll = () => apply({ days: f.days });

  // Resolve a chip's human value (UUID filters need a label lookup).
  const labelFor = (k: FilterKey, v: string): string => {
    const find = (opts: DimOption[]) => opts.find((o) => o.value === v)?.label;
    if (k === "branch") return find(dimensions.branches) ?? v;
    if (k === "agent") return find(dimensions.agents) ?? v;
    if (k === "category") return find(dimensions.categories) ?? v;
    return v;
  };

  const q = toQuery(f);
  const active = countActive(f);

  return (
    <div
      className={cn(
        "sticky top-0 z-20 -mx-4 mb-2 border-b border-border bg-background/95 px-4 py-2.5 backdrop-blur supports-[backdrop-filter]:bg-background/80 print:hidden",
        pending && "opacity-70",
      )}
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        {/* date window: presets or custom range, one control */}
        <DateRangeControl
          days={f.days}
          from={f.from}
          to={f.to}
          onPreset={setDays}
          onApplyRange={(from, to) => apply({ ...f, from, to })}
          onClear={() => apply({ ...f, from: undefined, to: undefined })}
        />

        <FilterCombobox label="City" value={f.city ?? ""} onChange={(v) => setField("city", v)} options={dimensions.cities} />
        <FilterCombobox label="Branch" value={f.branch ?? ""} onChange={(v) => setField("branch", v)} options={dimensions.branches} />
        <FilterCombobox label="Category" value={f.category ?? ""} onChange={(v) => setField("category", v)} options={dimensions.categories} />
        <FilterCombobox label="Channel" value={f.channel ?? ""} onChange={(v) => setField("channel", v)} options={dimensions.channels} />
        <FilterCombobox label="Severity" value={f.severity ?? ""} onChange={(v) => setField("severity", v)} options={dimensions.severities} />
        <FilterCombobox label="Tier" value={f.tier ?? ""} onChange={(v) => setField("tier", v)} options={dimensions.tiers} />
        <FilterCombobox label="Agent" value={f.agent ?? ""} onChange={(v) => setField("agent", v)} options={dimensions.agents} />
        <CustomerSearch value={f.customer} onChange={(v) => setField("customer", v)} />

        <div className="ml-auto flex items-center gap-2">
          {/* export */}
          <details className="group relative">
            <summary className="flex cursor-pointer list-none items-center gap-1.5 rounded-md border border-border px-2.5 py-1.5 text-xs font-medium text-foreground hover:bg-surface-muted">
              <Download className="h-3.5 w-3.5" /> Export
            </summary>
            <div className="absolute right-0 z-30 mt-1 w-44 overflow-hidden rounded-md border border-border bg-popover shadow-md">
              <a
                href={`/api/analytics/export${q ? `?${q}` : ""}`}
                className="flex items-center gap-2 px-3 py-2 text-xs hover:bg-surface-muted"
              >
                <Download className="h-3.5 w-3.5 text-muted-foreground" /> CSV (rows)
              </a>
              <a
                href={`/analytics/print${q ? `?${q}` : ""}`}
                target="_blank"
                className="flex items-center gap-2 border-t border-border px-3 py-2 text-xs hover:bg-surface-muted"
              >
                <FileText className="h-3.5 w-3.5 text-muted-foreground" /> PDF report
              </a>
            </div>
          </details>
        </div>
      </div>

      {/* active filter chips */}
      {active > 0 && (
        <div className="mt-2 flex flex-wrap items-center gap-1.5">
          {FILTER_KEYS.filter((k) => f[k] && k !== "customer").map((k) => (
            <button
              key={k}
              onClick={() => setField(k, "")}
              className="inline-flex items-center gap-1 rounded-full bg-surface-muted px-2 py-0.5 text-2xs text-foreground hover:bg-muted"
            >
              <span className="text-muted-foreground">{KEY_LABEL[k]}:</span>
              {labelFor(k, f[k] as string)}
              <X className="h-3 w-3 text-muted-foreground" />
            </button>
          ))}
          <button
            onClick={clearAll}
            className="ml-1 text-2xs font-medium text-primary hover:underline"
          >
            Clear all
          </button>
        </div>
      )}
    </div>
  );
}
