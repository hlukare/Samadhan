"use client";

import { useState, useTransition } from "react";
import Link from "next/link";
import { CheckCircle2, ExternalLink, Loader2, Play, XCircle } from "lucide-react";

import { cn } from "@/lib/utils";

import { runScenario, type ScenarioResult } from "./actions";

type ScenarioDef = {
  id: string;
  title: string;
  blurb: string;
  handled: string;
  watch: { href: string; label: string };
  tone: "merge" | "child" | "incident";
};

const SCENARIOS: ScenarioDef[] = [
  {
    id: "unify-3ch",
    title: "Unify across channels — same customer",
    blurb:
      "One customer (Aadhya Patel, Mumbai) files the same UPI failure on WhatsApp, email, and the RBI CMS portal.",
    handled:
      "identity-svc links phone + email to one CIF → dedup rule 3 (cosine ≥ 0.85) merges all three → one ticket, three channel-touches in the Conversation tab.",
    watch: { href: "/tickets", label: "Open /tickets" },
    tone: "merge",
  },
  {
    id: "intent-expand",
    title: "Intent expansion — X then X + Y",
    blurb:
      "Same customer: first a UPI dispute (X), then a follow-up that repeats it and adds a branch-staff complaint (Y), on a different channel.",
    handled:
      "cross-channel so the thread rules don't short-circuit → cosine lands in 0.55–0.85 → child_of: a linked CHILD ticket (distinct sub-complaint), surfaced as a child link on the parent.",
    watch: { href: "/tickets", label: "Open /tickets" },
    tone: "child",
  },
  {
    id: "surge",
    title: "Surge — different customers, same complaint",
    blurb:
      "Six different Mumbai customers each report a UPI failure within the same window.",
    handled:
      "no cross-customer dedup → six tickets; the cluster-detector groups (Mumbai, upi_dispute) and raises an INCIDENT at threshold 5.",
    watch: { href: "/incidents", label: "Open /incidents" },
    tone: "incident",
  },
];

export function ScenariosMock() {
  return (
    <div className="space-y-3">
      <p className="text-xs text-muted-foreground">
        One-click sequences that drive the real pipeline to show how dedup and
        grouping behave. Each uses seeded Mumbai customers. Allow ~10–30 s per
        message for triage to settle before checking the result.
      </p>
      {SCENARIOS.map((s) => (
        <ScenarioCard key={s.id} def={s} />
      ))}
    </div>
  );
}

function ScenarioCard({ def }: { def: ScenarioDef }) {
  const [pending, startTransition] = useTransition();
  const [result, setResult] = useState<ScenarioResult | null>(null);

  const accent =
    def.tone === "merge"
      ? "border-l-emerald-500"
      : def.tone === "child"
        ? "border-l-amber-500"
        : "border-l-rose-500";

  return (
    <div className={cn("rounded-lg border border-border border-l-4 bg-card p-4", accent)}>
      <div className="flex items-start justify-between gap-3">
        <div className="space-y-1">
          <h3 className="text-sm font-medium text-foreground">{def.title}</h3>
          <p className="text-xs text-muted-foreground">{def.blurb}</p>
        </div>
        <button
          type="button"
          disabled={pending}
          onClick={() =>
            startTransition(async () => {
              setResult(await runScenario(def.id));
            })
          }
          className="inline-flex shrink-0 items-center gap-2 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground transition-colors hover:opacity-90 disabled:opacity-60"
        >
          {pending ? (
            <>
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              Running…
            </>
          ) : (
            <>
              <Play className="h-3.5 w-3.5" />
              Run
            </>
          )}
        </button>
      </div>

      <p className="mt-2 text-2xs leading-relaxed text-muted-foreground">
        <span className="font-medium uppercase tracking-wider">Handled:</span>{" "}
        {def.handled}
      </p>

      {result ? (
        <div className="mt-3 space-y-2 rounded-md border border-border bg-surface-muted/40 p-3">
          <ul className="space-y-1">
            {result.steps.map((step, i) => (
              <li key={i} className="flex items-center gap-2 text-2xs">
                {step.result.ok ? (
                  <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-600" />
                ) : (
                  <XCircle className="h-3.5 w-3.5 shrink-0 text-rose-600" />
                )}
                <span className="font-medium">{step.label}</span>
                <span className="text-muted-foreground">
                  {step.result.ok
                    ? `· ${step.result.status} · ${step.result.messageId.slice(0, 26)}`
                    : `· ${step.result.message}`}
                </span>
              </li>
            ))}
          </ul>
          <p className="text-2xs leading-relaxed text-muted-foreground">
            <span className="font-medium uppercase tracking-wider">Expected:</span>{" "}
            {result.expectation}
          </p>
          <Link
            href={def.watch.href}
            className="inline-flex items-center gap-1 rounded-md border border-input bg-background px-2 py-1 text-2xs font-medium hover:bg-surface-muted"
          >
            {def.watch.label}
            <ExternalLink className="h-3 w-3" />
          </Link>
        </div>
      ) : null}
    </div>
  );
}
