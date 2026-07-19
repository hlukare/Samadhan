"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import {
  ArrowRight,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Circle,
  Loader2,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import type { Playbook, PlaybookStep } from "@/lib/api";
import { checkPlaybookStepWithToast } from "@/app/(app)/tickets/[id]/actions";

// The resolution playbook — the data-driven "next-best actions" checklist for a
// complaint category. Steps tick automatically from ticket state (reply sent,
// ops action completed, 4-eyes, status…); manual steps are checked by the
// handler. `collapsible` renders a compact card (progress + the single next
// step) for the ticket right-rail; the full list expands on demand. The
// incident view uses the non-collapsible full list.
export function PlaybookCard({
  playbook,
  ticketId,
  canCheck = false,
  collapsible = false,
  caseFacts = null,
}: {
  playbook: Playbook;
  ticketId?: string;
  canCheck?: boolean;
  collapsible?: boolean;
  // Deterministic per-ticket facts (RRN · amount · status · circular ref).
  // Grounds the generic per-category SOP in this case. null on the incident
  // view (no single transaction) — block is hidden.
  caseFacts?: string | null;
}) {
  const steps = playbook.steps ?? [];
  const currentIdx = steps.findIndex((s) => !s.done);
  const doneCount = steps.filter((s) => s.done).length;
  const allDone = doneCount === steps.length;
  const [open, setOpen] = useState(!collapsible);

  return (
    <Card>
      <CardHeader className="pb-2">
        <div className="flex items-center justify-between gap-2">
          <CardTitle className="text-sm">Resolution playbook</CardTitle>
          <Badge variant={allDone ? "success" : "muted"}>
            {doneCount}/{steps.length}
          </Badge>
        </div>
        {!collapsible ? (
          <p className="mt-0.5 text-2xs text-muted-foreground">
            {playbook.title} · Class {playbook.resolution_class} — the next-best
            actions to resolve this. Steps tick automatically as you act.
          </p>
        ) : null}
      </CardHeader>
      <CardContent className="pt-0">
        {/* Per-ticket grounding: the bank's generic category SOP, anchored to
            this case's verified facts. */}
        {caseFacts ? (
          <div className="mb-2.5 rounded-md border border-border bg-surface-muted/60 px-2.5 py-1.5">
            <p className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
              This case
            </p>
            <p className="mt-0.5 font-mono text-xs text-foreground">{caseFacts}</p>
          </div>
        ) : null}

        {/* Compact summary (collapsed): just the current next step. */}
        {collapsible && !open ? (
          <div className="space-y-2">
            {currentIdx >= 0 ? (
              <NextStepSummary
                step={steps[currentIdx]}
                ticketId={ticketId}
                canCheck={canCheck}
              />
            ) : (
              <p className="inline-flex items-center gap-1.5 text-xs text-success">
                <CheckCircle2 className="h-3.5 w-3.5" /> All steps complete
              </p>
            )}
          </div>
        ) : (
          <ol className="space-y-2">
            {steps.map((s, i) => (
              <StepItem
                key={s.key}
                step={s}
                isCurrent={i === currentIdx}
                ticketId={ticketId}
                canCheck={canCheck}
              />
            ))}
          </ol>
        )}

        {collapsible ? (
          <button
            type="button"
            onClick={() => setOpen((o) => !o)}
            className="mt-2.5 inline-flex items-center gap-1 text-2xs font-medium text-primary hover:underline"
          >
            {open ? (
              <ChevronDown className="h-3 w-3" />
            ) : (
              <ChevronRight className="h-3 w-3" />
            )}
            {open ? "Hide steps" : `Show all ${steps.length} steps`}
          </button>
        ) : null}
      </CardContent>
    </Card>
  );
}

// The collapsed-view one-liner for the current step + its action.
function NextStepSummary({
  step,
  ticketId,
  canCheck,
}: {
  step: PlaybookStep;
  ticketId?: string;
  canCheck: boolean;
}) {
  return (
    <div>
      <div className="flex items-start gap-1.5">
        <ArrowRight className="mt-0.5 h-3.5 w-3.5 shrink-0 text-primary" />
        <div className="min-w-0">
          <span className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
            Next
          </span>
          <p className="text-xs font-medium text-foreground">{step.label}</p>
        </div>
      </div>
      {canCheck && ticketId && !step.done ? (
        <div className="mt-1 pl-5">
          <MarkButton ticketId={ticketId} stepKey={step.key} done={false} />
        </div>
      ) : null}
    </div>
  );
}

function StepItem({
  step,
  isCurrent,
  ticketId,
  canCheck,
}: {
  step: PlaybookStep;
  isCurrent: boolean;
  ticketId?: string;
  canCheck: boolean;
}) {
  // Auto-completed steps reflect reality — no manual undo. Manual check-offs can
  // be undone. Any not-done step can be ticked (covers conditional / N/A steps).
  const showMarkDone = canCheck && ticketId && !step.done;
  const showUndo = canCheck && ticketId && step.done && step.done_via === "manual";

  return (
    <li className="flex items-start gap-2.5">
      <span className="mt-0.5 shrink-0">
        {step.done ? (
          <CheckCircle2 className="h-4 w-4 text-success" />
        ) : isCurrent ? (
          <ArrowRight className="h-4 w-4 text-primary" />
        ) : (
          <Circle className="h-4 w-4 text-muted-foreground/40" />
        )}
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-1.5">
          <span
            className={cn(
              "text-sm",
              step.done
                ? "text-muted-foreground line-through"
                : isCurrent
                  ? "font-medium text-foreground"
                  : "text-foreground",
            )}
          >
            {step.label}
          </span>
          <Badge variant="outline">{step.role}</Badge>
          {isCurrent && !step.done ? <Badge variant="primary">next</Badge> : null}
        </div>
        {step.detail ? (
          <p className="mt-0.5 text-2xs text-muted-foreground">{step.detail}</p>
        ) : null}
        {showMarkDone || showUndo ? (
          <div className="mt-1">
            <MarkButton ticketId={ticketId!} stepKey={step.key} done={!!showUndo} />
          </div>
        ) : null}
      </div>
    </li>
  );
}

// Shared mark-done / undo control. `done` = the step's current done state, so
// the click toggles to the opposite.
function MarkButton({
  ticketId,
  stepKey,
  done,
}: {
  ticketId: string;
  stepKey: string;
  done: boolean;
}) {
  const router = useRouter();
  const [pending, start] = useTransition();
  const toggle = () =>
    start(async () => {
      const res = await checkPlaybookStepWithToast(ticketId, stepKey, !done);
      if (res.ok) {
        toast.success(res.message);
        router.refresh();
      } else {
        toast.error(res.message);
      }
    });
  return (
    <button
      type="button"
      disabled={pending}
      onClick={toggle}
      className="inline-flex items-center gap-1 text-2xs font-medium text-primary hover:underline disabled:opacity-60"
    >
      {pending ? <Loader2 className="h-3 w-3 animate-spin" /> : null}
      {done ? "Undo" : "Mark done"}
    </button>
  );
}
