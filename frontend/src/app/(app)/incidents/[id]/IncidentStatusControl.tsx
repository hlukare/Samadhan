"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Loader2, NotebookPen } from "lucide-react";
import { toast } from "sonner";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";

import { changeIncidentStatusAction } from "./actions";

const STATUSES = ["open", "investigating", "resolved", "false_positive"];

// Manual incident lifecycle control (supervisor/compliance). The bulk-resolve
// flow still auto-sets status; this is for the cases it doesn't cover
// (re-open, mark a false positive, move to investigating).
export function IncidentStatusControl({
  incidentId,
  status,
}: {
  incidentId: string;
  status: string;
}) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  const [target, setTarget] = useState("");

  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">Status</CardTitle>
      </CardHeader>
      <CardContent className="space-y-2 pt-0">
        <span className="inline-block rounded-md bg-surface-muted px-2 py-1 text-xs font-medium capitalize">
          {status.replace(/_/g, " ")}
        </span>
        <select
          value={target}
          onChange={(e) => setTarget(e.target.value)}
          className="w-full rounded-md border border-input bg-background px-2 py-1 text-xs"
          aria-label="Change incident status"
        >
          <option value="">Change to…</option>
          {STATUSES.filter((s) => s !== status).map((s) => (
            <option key={s} value={s}>
              {s.replace(/_/g, " ")}
            </option>
          ))}
        </select>
        <button
          type="button"
          disabled={!target || pending}
          onClick={() =>
            startTransition(async () => {
              const res = await changeIncidentStatusAction(incidentId, target);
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
