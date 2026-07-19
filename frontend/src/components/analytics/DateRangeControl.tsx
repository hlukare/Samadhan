"use client";

// One date-window control: either a rolling preset (7/30/90d) OR a custom
// from→to range — mutually exclusive, grouped in a single segmented pill. The
// "Custom" segment opens a popover with the two date inputs; once a range is
// applied it becomes the active segment and the presets dim.

import { CalendarDays } from "lucide-react";
import { useEffect, useState } from "react";

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { cn } from "@/lib/utils";

const PRESETS = [7, 30, 90];
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

function short(d: string): string {
  const [, m, day] = d.split("-");
  return `${Number(day)} ${MONTHS[Number(m) - 1] ?? ""}`;
}

export function DateRangeControl({
  days,
  from,
  to,
  onPreset,
  onApplyRange,
  onClear,
}: {
  days: number;
  from?: string;
  to?: string;
  onPreset: (days: number) => void;
  onApplyRange: (from: string, to: string) => void;
  onClear: () => void;
}) {
  const custom = Boolean(from && to);
  const [open, setOpen] = useState(false);
  const [f, setF] = useState(from ?? "");
  const [t, setT] = useState(to ?? "");
  useEffect(() => {
    setF(from ?? "");
    setT(to ?? "");
  }, [from, to]);

  const seg = (active: boolean) =>
    cn(
      "rounded px-2 py-1 text-xs font-medium transition-colors",
      active
        ? "bg-primary text-primary-foreground"
        : "text-muted-foreground hover:text-foreground",
    );

  return (
    <div className="flex items-center rounded-md border border-border p-0.5">
      {PRESETS.map((d) => (
        <button
          key={d}
          onClick={() => onPreset(d)}
          className={cn(seg(!custom && days === d), "tabular-nums")}
        >
          {d}d
        </button>
      ))}
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <button className={cn(seg(custom), "flex items-center gap-1")}>
            <CalendarDays className="h-3.5 w-3.5" />
            {custom ? `${short(from!)} – ${short(to!)}` : "Custom"}
          </button>
        </PopoverTrigger>
        <PopoverContent className="w-auto p-3" align="start">
          <div className="flex flex-col gap-2.5">
            <label className="flex flex-col gap-1 text-2xs font-medium uppercase tracking-wide text-muted-foreground">
              From
              <input
                type="date"
                value={f}
                max={t || undefined}
                onChange={(e) => setF(e.target.value)}
                className="rounded-md border border-border bg-background px-2 py-1 text-xs text-foreground focus:outline-none focus:ring-1 focus:ring-ring [color-scheme:light] dark:[color-scheme:dark]"
              />
            </label>
            <label className="flex flex-col gap-1 text-2xs font-medium uppercase tracking-wide text-muted-foreground">
              To
              <input
                type="date"
                value={t}
                min={f || undefined}
                onChange={(e) => setT(e.target.value)}
                className="rounded-md border border-border bg-background px-2 py-1 text-xs text-foreground focus:outline-none focus:ring-1 focus:ring-ring [color-scheme:light] dark:[color-scheme:dark]"
              />
            </label>
            <div className="mt-0.5 flex items-center gap-2">
              <button
                disabled={!f || !t}
                onClick={() => {
                  onApplyRange(f, t);
                  setOpen(false);
                }}
                className="flex-1 rounded-md bg-primary px-2 py-1 text-xs font-medium text-primary-foreground transition-opacity hover:opacity-90 disabled:opacity-40"
              >
                Apply
              </button>
              {custom ? (
                <button
                  onClick={() => {
                    onClear();
                    setOpen(false);
                  }}
                  className="rounded-md border border-border px-2 py-1 text-xs text-muted-foreground hover:text-foreground"
                >
                  Clear
                </button>
              ) : null}
            </div>
          </div>
        </PopoverContent>
      </Popover>
    </div>
  );
}
