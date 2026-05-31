"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { CheckCircle2, Loader2 } from "lucide-react";
import { toast } from "sonner";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";

import { resolveIncidentAction } from "./actions";

// "Fix once, reply to all" control (Ops Spec §9 surge handling). The
// operator writes one root-cause narrative; submitting fans it out as a
// personalised reply to every still-open linked ticket and resolves the
// incident. Hidden once the incident is resolved.
export function ResolveIncidentButton({
  incidentId,
  openTicketCount,
}: {
  incidentId: string;
  openTicketCount: number;
}) {
  const router = useRouter();
  const [narrative, setNarrative] = useState("");
  const [pending, startTransition] = useTransition();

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
        <div className="flex justify-end">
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
