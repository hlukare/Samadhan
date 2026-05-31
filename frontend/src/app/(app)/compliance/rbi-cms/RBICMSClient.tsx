"use client";

import { useTransition } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { Loader2, RefreshCw } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { RBICMSSubmission } from "@/lib/api";

import { syncRBICMSAction } from "./actions";

const statusVariant: Record<string, "muted" | "warning" | "primary" | "success"> = {
  submitted: "primary",
  received: "primary",
  under_review: "warning",
  resolved: "success",
  closed: "success",
  failed: "destructive" as "muted",
};

export function RBICMSSubmissions({ submissions }: { submissions: RBICMSSubmission[] }) {
  if (submissions.length === 0) {
    return (
      <p className="rounded-md border border-border bg-card p-6 text-center text-sm text-muted-foreground">
        No Annexure-A has been submitted to the RBI CMS yet. Submit one from a ticket&apos;s Annexure tab.
      </p>
    );
  }
  return (
    <table className="w-full text-sm">
      <thead>
        <tr className="border-b border-border text-2xs uppercase tracking-wider text-muted-foreground">
          <th className="py-2 text-left font-medium">Ticket</th>
          <th className="py-2 text-left font-medium">CMS reference</th>
          <th className="py-2 text-left font-medium">Status</th>
          <th className="py-2 text-left font-medium">Submitted</th>
          <th className="py-2 text-left font-medium">Last synced</th>
          <th className="py-2 text-right font-medium">Action</th>
        </tr>
      </thead>
      <tbody className="divide-y divide-border">
        {submissions.map((s) => (
          <Row key={s.id} sub={s} />
        ))}
      </tbody>
    </table>
  );
}

function Row({ sub }: { sub: RBICMSSubmission }) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();

  const sync = () =>
    startTransition(async () => {
      const res = await syncRBICMSAction(sub.id);
      if (res.ok) {
        toast.success(`Status: ${res.status.replace(/_/g, " ")}`);
        router.refresh();
      } else {
        toast.error(res.message);
      }
    });

  return (
    <tr className="hover:bg-surface-muted">
      <td className="py-2">
        <Link href={`/tickets/${sub.ticket_id}`} className="font-mono text-xs text-primary hover:underline">
          {sub.ticket_no}
        </Link>
      </td>
      <td className="py-2 font-mono text-xs text-foreground">{sub.cms_submission_id ?? "—"}</td>
      <td className="py-2">
        <Badge variant={statusVariant[sub.status] ?? "muted"}>{sub.status.replace(/_/g, " ")}</Badge>
      </td>
      <td className="py-2 text-xs text-muted-foreground">
        {new Date(sub.submitted_at).toLocaleString()}
      </td>
      <td className="py-2 text-xs text-muted-foreground">
        {sub.last_synced_at ? new Date(sub.last_synced_at).toLocaleString() : "—"}
      </td>
      <td className="py-2 text-right">
        <Button size="sm" variant="outline" onClick={sync} disabled={pending}>
          {pending ? (
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <>
              <RefreshCw className="mr-1 h-3.5 w-3.5" /> Sync
            </>
          )}
        </Button>
      </td>
    </tr>
  );
}
