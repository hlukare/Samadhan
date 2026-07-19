"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { CheckCircle2, Loader2, ShieldCheck, Sparkles } from "lucide-react";
import { toast } from "sonner";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";

import {
  authoriseCosignAction,
  draftNarrativeAction,
  resolveIncidentAction,
} from "./actions";

// "Fix once, reply to all" control (Ops Spec §9 surge handling). The operator
// writes one root-cause narrative; submitting fans it out as a personalised
// reply to every still-open linked ticket and resolves the incident.
//
// Bulk-send is gated by a bulk_group_reply four-eyes co-sign: until one is
// approved, this shows the "authorise" step instead of the narrative form.
export function ResolveIncidentButton({
  incidentId,
  openTicketCount,
  cosignStatus,
  repTicketId,
}: {
  incidentId: string;
  openTicketCount: number;
  cosignStatus: "none" | "pending" | "approved";
  repTicketId: string | null;
}) {
  const router = useRouter();
  const [narrative, setNarrative] = useState("");
  const [pending, startTransition] = useTransition();
  const [drafting, startDraft] = useTransition();

  // Co-sign gate: bulk-resolve can't fire until an approved co-sign exists.
  if (cosignStatus !== "approved") {
    return (
      <Card className="border-warning/40 bg-warning-soft">
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">Authorise bulk send (four-eyes co-sign)</CardTitle>
          <p className="mt-0.5 text-2xs text-muted-foreground">
            Sending one reply to all {openTicketCount} affected customer
            {openTicketCount === 1 ? "" : "s"} needs a maker-checker co-sign. As
            supervisor/compliance you can raise and approve it yourself.
            {cosignStatus === "pending" ? " A request is already pending." : ""}
          </p>
        </CardHeader>
        <CardContent className="pt-0">
          <div className="flex justify-end">
            <button
              type="button"
              disabled={pending}
              onClick={() =>
                startTransition(async () => {
                  const res = await authoriseCosignAction(incidentId);
                  if (res.ok) {
                    toast.success(res.message);
                    router.refresh();
                  } else {
                    toast.error(res.message);
                  }
                })
              }
              className="inline-flex items-center gap-2 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground transition-colors hover:opacity-90 disabled:opacity-60"
            >
              {pending ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <ShieldCheck className="h-3.5 w-3.5" />
              )}
              Authorise bulk send
            </button>
          </div>
        </CardContent>
      </Card>
    );
  }

  return (
    <Card className="border-primary/40">
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">Resolve incident — fix once, reply to all</CardTitle>
        <p className="mt-0.5 text-2xs text-muted-foreground">
          Authors one narrative and sends a personalised reply to each of the{" "}
          {openTicketCount} still-open ticket{openTicketCount === 1 ? "" : "s"}, then
          marks the incident resolved.
        </p>
      </CardHeader>
      <CardContent className="space-y-3 pt-0">
        <textarea
          value={narrative}
          onChange={(e) => setNarrative(e.target.value)}
          rows={4}
          placeholder="e.g. A UPI switch outage between 14:00–14:20 caused these failures. All debited amounts have been auto-reversed and will reflect within 24 hours."
          className="w-full rounded-md border border-input bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring"
        />
        <div className="flex items-center justify-between gap-2">
          {repTicketId ? (
            <button
              type="button"
              disabled={drafting}
              onClick={() =>
                startDraft(async () => {
                  const res = await draftNarrativeAction(repTicketId);
                  if (res.ok) {
                    setNarrative(res.body);
                    toast.success("AI draft ready — trim it to the root-cause narrative");
                  } else {
                    toast.error(res.message);
                  }
                })
              }
              className="inline-flex items-center gap-1.5 rounded-md border border-input bg-background px-2.5 py-1.5 text-xs font-medium hover:bg-surface-muted disabled:opacity-60"
            >
              {drafting ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Sparkles className="h-3.5 w-3.5 text-primary" />
              )}
              Draft with AI
            </button>
          ) : (
            <span />
          )}
          <button
            type="button"
            disabled={pending || !narrative.trim() || openTicketCount === 0}
            onClick={() =>
              startTransition(async () => {
                const res = await resolveIncidentAction(incidentId, narrative);
                if (res.ok) {
                  toast.success(
                    `Resolved ${res.result.tickets_resolved} ticket(s)` +
                      (res.result.tickets_failed
                        ? `, ${res.result.tickets_failed} failed`
                        : ""),
                  );
                  setNarrative("");
                  router.refresh();
                } else {
                  toast.error(res.message);
                }
              })
            }
            className="inline-flex items-center gap-2 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground transition-colors hover:opacity-90 disabled:opacity-60"
          >
            {pending ? (
              <>
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                Resolving…
              </>
            ) : (
              <>
                <CheckCircle2 className="h-3.5 w-3.5" />
                Resolve &amp; reply to all
              </>
            )}
          </button>
        </div>
      </CardContent>
    </Card>
  );
}
