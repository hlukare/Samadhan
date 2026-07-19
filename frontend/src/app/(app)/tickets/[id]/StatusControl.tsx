"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Loader2, NotebookPen } from "lucide-react";
import { toast } from "sonner";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import type { TicketDetail } from "@/lib/api";

import { changeStatusWithToast } from "./actions";

const STATUSES = [
  "triaged",
  "assigned",
  "in_review",
  "awaiting_customer",
  "awaiting_third_party",
  "escalated",
  "resolved",
  "closed",
];

const ACTIVE_STATUSES = new Set([
  "open",
  "triaged",
  "assigned",
  "in_review",
  "awaiting_customer",
  "awaiting_third_party",
  "escalated",
]);

// Mirror of the gateway's validManualTransition — keeps the dropdown in step
// with what the backend will accept (otherwise the option just 409s). From an
// active state move to any active state or finalize; from resolved finalize or
// re-open; from closed re-open only; terminal states offer nothing.
function allowedTargets(from: string): string[] {
  if (ACTIVE_STATUSES.has(from)) {
    return STATUSES.filter(
      (s) => ACTIVE_STATUSES.has(s) || s === "resolved" || s === "closed",
    );
  }
  if (from === "resolved") return ["closed", "triaged", "in_review", "escalated"];
  if (from === "closed") return ["triaged", "in_review"];
  return [];
}

// Status control — lives in the ticket's right-rail control panel (next to SLA
// and key facts). Change the workflow state with the same transition rules the
// gateway enforces; a pending 4-eyes co-sign blocks resolve/close.
export function StatusControl({ ticket }: { ticket: TicketDetail }) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  const [target, setTarget] = useState("");

  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">Status</CardTitle>
      </CardHeader>
      <CardContent className="space-y-2 pt-0">
        <div className="flex items-center gap-2 text-xs">
          <span className="rounded-md bg-surface-muted px-2 py-1 font-medium capitalize">
            {ticket.status.replace(/_/g, " ")}
          </span>
        </div>
        <select
          value={target}
          onChange={(e) => setTarget(e.target.value)}
          className="w-full rounded-md border border-input bg-background px-2 py-1 text-xs"
          aria-label="Change status"
        >
          <option value="">Change to…</option>
          {allowedTargets(ticket.status)
            .filter((s) => s !== ticket.status)
            .map((s) => {
              // Maker-checker: a pending co-sign blocks resolving/closing.
              const blocked =
                ticket.four_eyes_pending && (s === "resolved" || s === "closed");
              // Moving a resolved/closed ticket back to an active state is a re-open.
              const reopen =
                (ticket.status === "resolved" || ticket.status === "closed") &&
                ACTIVE_STATUSES.has(s);
              return (
                <option key={s} value={s} disabled={blocked}>
                  {s.replace(/_/g, " ")}
                  {reopen ? " (re-open)" : ""}
                  {blocked ? " (needs co-sign)" : ""}
                </option>
              );
            })}
        </select>
        <button
          type="button"
          disabled={!target || pending}
          onClick={() =>
            startTransition(async () => {
              const res = await changeStatusWithToast(ticket.id, target);
              if (res.ok) {
                toast.success(res.message);
                setTarget("");
                router.refresh();
              } else {
                toast.error(res.message);
              }
            })
          }
          className="inline-flex w-full items-center justify-center gap-1.5 rounded-md border border-input bg-background px-2.5 py-1.5 text-xs font-medium hover:bg-surface-muted disabled:opacity-60"
        >
          {pending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <NotebookPen className="h-3.5 w-3.5" />}
          Apply
        </button>
      </CardContent>
    </Card>
  );
}
