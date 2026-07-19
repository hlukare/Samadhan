// Shared analytics layout primitives. Server-safe (pure presentational, no
// client hooks) so pages stay server components.
//
// Panel  — lower-chrome container with a header-divider, the "instrument
//          panel" look that reads denser than a floating card.
// KpiTile — one KPI tile for every strip (dashboard, reports, trends): label,
//          big tabular value, optional delta-vs-prior, hint, sparkline.

import { ArrowDownRight, ArrowUpRight } from "lucide-react";

import { Sparkline } from "@/components/dashboard/Sparkline";
import { cn } from "@/lib/utils";

// ----- Panel ---------------------------------------------------------------

export function Panel({
  title,
  subtitle,
  icon,
  meta,
  children,
  className,
  contentClassName,
}: {
  title?: React.ReactNode;
  subtitle?: React.ReactNode;
  icon?: React.ReactNode;
  meta?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
  contentClassName?: string;
}) {
  return (
    <section className={cn("rounded-lg border border-border bg-card", className)}>
      {title || meta ? (
        <header className="flex items-start justify-between gap-3 border-b border-border px-4 py-2.5">
          <div className="min-w-0">
            <h3 className="flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wide text-foreground">
              {icon}
              {title}
            </h3>
            {subtitle ? (
              <p className="mt-0.5 text-2xs text-muted-foreground">{subtitle}</p>
            ) : null}
          </div>
          {meta ? <div className="shrink-0 text-2xs text-muted-foreground">{meta}</div> : null}
        </header>
      ) : null}
      <div className={cn("p-4", contentClassName)}>{children}</div>
    </section>
  );
}

// ----- KpiTile -------------------------------------------------------------

export type KpiTone = "primary" | "success" | "warning" | "brand" | "muted";

const toneStroke: Record<KpiTone, string> = {
  primary: "stroke-primary",
  success: "stroke-success",
  warning: "stroke-warning",
  brand: "stroke-destructive",
  muted: "stroke-muted-foreground",
};
const toneFill: Record<KpiTone, string> = {
  primary: "fill-primary/10",
  success: "fill-success/10",
  warning: "fill-warning/10",
  brand: "fill-destructive/10",
  muted: "fill-muted",
};
const toneIcon: Record<KpiTone, string> = {
  primary: "text-primary",
  success: "text-success",
  warning: "text-warning",
  brand: "text-destructive",
  muted: "text-muted-foreground",
};

const valueToneClass: Record<string, string> = {
  success: "text-success",
  warning: "text-warning",
  destructive: "text-destructive",
};

export function KpiTile({
  label,
  value,
  icon,
  tone = "muted",
  valueTone,
  delta,
  deltaUnit = "",
  higherIsBad = true,
  hint,
  spark,
}: {
  label: string;
  value: string | number;
  icon?: React.ReactNode;
  tone?: KpiTone;
  valueTone?: "success" | "warning" | "destructive";
  delta?: number;
  deltaUnit?: string;
  higherIsBad?: boolean;
  hint?: string;
  spark?: number[];
}) {
  return (
    <div className="rounded-lg border border-border bg-card p-4">
      <div className="flex items-center justify-between">
        <span className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
          {label}
        </span>
        {icon ? <span className={toneIcon[tone]}>{icon}</span> : null}
      </div>
      <div className="mt-3 flex items-baseline gap-2">
        <span
          className={cn(
            "text-[1.7rem] font-semibold leading-none tabular-nums tracking-tight",
            valueTone ? valueToneClass[valueTone] : "text-foreground",
          )}
        >
          {value}
        </span>
        {typeof delta === "number" ? (
          <DeltaPill delta={delta} unit={deltaUnit} higherIsBad={higherIsBad} />
        ) : null}
      </div>
      {hint ? <p className="mt-1.5 text-2xs text-muted-foreground">{hint}</p> : null}
      {spark && spark.length > 1 ? (
        <div className="mt-3 -mx-1 h-8">
          <Sparkline
            values={spark}
            strokeClassName={toneStroke[tone]}
            fillClassName={toneFill[tone]}
            className="block h-8 w-full"
          />
        </div>
      ) : null}
    </div>
  );
}

export function DeltaPill({
  delta,
  unit = "",
  higherIsBad = true,
}: {
  delta: number;
  unit?: string;
  higherIsBad?: boolean;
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
