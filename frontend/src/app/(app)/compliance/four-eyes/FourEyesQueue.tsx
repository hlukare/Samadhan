"use client";

import { useTransition } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { Check, Loader2, X } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import type { FourEyesRequest } from "@/lib/api";

import { decideFourEyesAction } from "./actions";

export function FourEyesQueue({ requests }: { requests: FourEyesRequest[] }) {
  if (requests.length === 0) {
    return (
      <p className="rounded-md border border-border bg-card p-6 text-center text-sm text-muted-foreground">
        No pending co-sign requests.
      </p>
    );
  }
  return (
    <ul className="space-y-2">
      {requests.map((r) => (
        <Row key={r.id} req={r} />
      ))}
    </ul>
  );
}

function Row({ req }: { req: FourEyesRequest }) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  const amount = (req.action_payload?.amount as number | undefined) ?? undefined;
  const detail = (req.action_payload?.detail as string | undefined) ?? "";

  const decide = (decision: "approve" | "deny") =>
    startTransition(async () => {
      const res = await decideFourEyesAction(req.id, decision);
      if (res.ok) {
        toast.success(res.message);
        router.refresh();
      } else {
        toast.error(res.message);
      }
    });

  return (
    <li className="rounded-lg border border-border bg-card p-3">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <Badge variant="warning">{req.action_type.replace(/_/g, " ")}</Badge>
        <Link href={`/tickets/${req.ticket_id}`} className="font-mono text-xs text-primary hover:underline">
          {req.ticket_no}
        </Link>
        {amount !== undefined ? (
          <span className="font-mono text-xs text-foreground">₹{amount.toLocaleString("en-IN")}</span>
        ) : null}
        <span className="text-xs text-muted-foreground">
          by {req.requested_by} · {new Date(req.requested_at).toLocaleString()}
        </span>
        <div className="ml-auto flex gap-2">
          <button
            type="button"
            disabled={pending}
            onClick={() => decide("approve")}
            className="inline-flex items-center gap-1 rounded-md bg-emerald-600 px-2.5 py-1 text-xs font-medium text-white hover:opacity-90 disabled:opacity-60"
          >
            {pending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Check className="h-3.5 w-3.5" />}
            Approve
          </button>
          <button
            type="button"
            disabled={pending}
            onClick={() => decide("deny")}
            className="inline-flex items-center gap-1 rounded-md border border-input bg-background px-2.5 py-1 text-xs font-medium hover:bg-surface-muted disabled:opacity-60"
          >
            <X className="h-3.5 w-3.5" />
            Deny
          </button>
        </div>
      </div>
      {detail ? <p className="mt-2 text-xs text-muted-foreground">{detail}</p> : null}
    </li>
  );
}
