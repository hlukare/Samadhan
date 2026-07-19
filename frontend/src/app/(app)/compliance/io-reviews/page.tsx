import Link from "next/link";
import { redirect } from "next/navigation";

import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import {
  fetchIOReviews,
  fetchMe,
  type IOReviewListResponse,
  type IOReviewQueueRow,
} from "@/lib/api";
import { cn } from "@/lib/utils";

import { IODecisionControl } from "./IODecisionControl";

export const dynamic = "force-dynamic";

type SearchParams = Promise<{ decision?: string }>;

export default async function IOReviewsPage({
  searchParams,
}: {
  searchParams: SearchParams;
}) {
  // Gateway gates GET /v1/compliance/io-reviews to the compliance role.
  // Redirect non-compliance deep-links rather than rendering a raw 403.
  let allowed = false;
  try {
    const me = await fetchMe();
    allowed = me.roles.includes("compliance");
  } catch {
    allowed = false;
  }
  if (!allowed) redirect("/dashboard");

  const sp = await searchParams;
  const decision = sp.decision ?? "";

  let data: IOReviewListResponse | null = null;
  let error: string | null = null;
  try {
    data = await fetchIOReviews(decision);
  } catch (e) {
    error = (e as Error).message;
  }

  return (
    <div className="space-y-4">
      <header className="flex items-baseline justify-between">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">
            Internal Ombudsman reviews
          </h1>
          <p className="text-sm text-muted-foreground">
            RBI RB-IOS 2021 §17. Independent review of every complaint the bank
            intends to reject, before the final response is communicated.
          </p>
        </div>
        <FilterBar selected={decision} />
      </header>

      {error ? (
        <Card>
          <CardContent className="p-6 text-sm">
            <p className="font-medium text-destructive">
              Failed to load reviews.
            </p>
            <p className="mt-1 font-mono text-xs text-muted-foreground">
              {error}
            </p>
          </CardContent>
        </Card>
      ) : (
        <ReviewTable rows={data?.reviews ?? []} />
      )}
    </div>
  );
}

function FilterBar({ selected }: { selected: string }) {
  const items: Array<{ value: string; label: string }> = [
    { value: "", label: "All" },
    { value: "pending", label: "Pending" },
    { value: "upheld", label: "Upheld" },
    { value: "reversed", label: "Reversed" },
    { value: "partially_reversed", label: "Partially reversed" },
  ];
  return (
    <div className="inline-flex h-8 overflow-hidden rounded-md border border-input">
      {items.map((it, idx) => {
        const active = (selected ?? "") === it.value;
        const href = it.value
          ? `/compliance/io-reviews?decision=${it.value}`
          : "/compliance/io-reviews";
        return (
          <Link
            key={it.value || "all"}
            href={href}
            className={cn(
              "px-2.5 text-xs leading-8",
              idx > 0 && "border-l border-input",
              active
                ? "bg-surface-muted text-foreground"
                : "bg-background text-muted-foreground hover:text-foreground",
            )}
          >
            {it.label}
          </Link>
        );
      })}
    </div>
  );
}

function ReviewTable({ rows }: { rows: IOReviewQueueRow[] }) {
  if (rows.length === 0) {
    return (
      <Card>
        <CardContent className="px-6 py-10 text-center text-sm text-muted-foreground">
          No Internal Ombudsman reviews under the current filter.
        </CardContent>
      </Card>
    );
  }
  return (
    <section className="overflow-hidden rounded-lg border border-border bg-card shadow-xs">
      <table className="min-w-full divide-y divide-border">
        <thead className="bg-surface-muted text-left text-2xs font-medium uppercase tracking-wider text-muted-foreground">
          <tr>
            <th className="px-5 py-2.5">Ticket</th>
            <th className="px-5 py-2.5">Category</th>
            <th className="px-5 py-2.5">Severity</th>
            <th className="px-5 py-2.5">Decision</th>
            <th className="px-5 py-2.5">Requested</th>
            <th className="px-5 py-2.5">Decided</th>
            <th className="px-5 py-2.5">Customer notified</th>
            <th className="px-5 py-2.5">Action</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-border text-sm">
          {rows.map((r) => (
            <tr key={r.id} className="transition-colors hover:bg-surface-muted">
              <td className="px-5 py-2.5 font-mono text-xs">
                <Link
                  href={`/tickets/${r.ticket_id}`}
                  className="text-primary hover:underline"
                >
                  {r.ticket_no}
                </Link>
              </td>
              <td className="px-5 py-2.5">{r.category ?? "—"}</td>
              <td className="px-5 py-2.5 font-mono text-xs text-muted-foreground">
                {r.severity ?? "—"}
              </td>
              <td className="px-5 py-2.5">
                <DecisionBadge decision={r.decision} />
              </td>
              <td className="px-5 py-2.5 text-xs text-muted-foreground">
                {new Date(r.requested_at).toLocaleString()}
              </td>
              <td className="px-5 py-2.5 text-xs text-muted-foreground">
                {r.decided_at
                  ? new Date(r.decided_at).toLocaleString()
                  : "—"}
              </td>
              <td className="px-5 py-2.5 text-xs text-muted-foreground">
                {r.customer_notified_at
                  ? new Date(r.customer_notified_at).toLocaleString()
                  : "—"}
              </td>
              <td className="px-5 py-2.5">
                {!r.decision || r.decision === "pending" ? (
                  <IODecisionControl reviewID={r.id} />
                ) : (
                  <span className="text-2xs text-muted-foreground">decided</span>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  );
}

function DecisionBadge({ decision }: { decision: IOReviewQueueRow["decision"] }) {
  if (!decision || decision === "pending")
    return <Badge variant="warning">pending</Badge>;
  if (decision === "upheld") return <Badge variant="success">upheld</Badge>;
  if (decision === "reversed")
    return <Badge variant="destructive">reversed</Badge>;
  return <Badge variant="warning">partially reversed</Badge>;
}
