import { fetchPublicComplaintStatus, type PublicComplaintStatus } from "@/lib/api";

import { StatusFeedback } from "./StatusFeedback";

export const dynamic = "force-dynamic";

// Customer-facing labels — never expose the internal status enum.
const STATUS_LABEL: Record<string, string> = {
  open: "Received",
  triaged: "Received",
  assigned: "Assigned to an officer",
  in_review: "Under review",
  awaiting_customer: "Awaiting your response",
  awaiting_third_party: "Awaiting a third party",
  escalated: "Escalated for senior review",
  resolved: "Resolved",
  closed: "Closed",
  merged: "Merged with a related complaint",
  withdrawn: "Withdrawn",
  rejected: "Reviewed",
};

function fmt(d: string | null): string {
  return d ? new Date(d).toLocaleString() : "—";
}

export default async function StatusPage({
  searchParams,
}: {
  searchParams: Promise<{ ref?: string; phone?: string }>;
}) {
  const sp = await searchParams;
  const ref = (sp.ref ?? "").trim();
  const phone = (sp.phone ?? "").trim();

  let result: PublicComplaintStatus | null = null;
  let searched = false;
  let error = false;
  if (ref && /^\d{4}$/.test(phone)) {
    searched = true;
    try {
      result = await fetchPublicComplaintStatus(ref, phone);
    } catch {
      error = true;
    }
  }

  return (
    <main className="mx-auto max-w-md px-4 py-12">
      <h1 className="text-2xl font-semibold tracking-tight text-foreground">
        Track your complaint
      </h1>
      <p className="mt-1 text-sm text-muted-foreground">
        Union Bank of India · Enter your complaint reference and the last 4
        digits of your registered mobile number.
      </p>

      <form method="get" action="/status" className="mt-6 space-y-3">
        <input
          name="ref"
          defaultValue={ref}
          placeholder="Reference (e.g. SAM-2026-000123)"
          required
          className="w-full rounded-md border border-input bg-background px-3 py-2 text-sm"
        />
        <input
          name="phone"
          defaultValue={phone}
          placeholder="Last 4 digits of mobile"
          inputMode="numeric"
          maxLength={4}
          pattern="\d{4}"
          required
          className="w-full rounded-md border border-input bg-background px-3 py-2 text-sm"
        />
        <button
          type="submit"
          className="w-full rounded-md bg-primary px-3 py-2 text-sm font-medium text-primary-foreground hover:opacity-90"
        >
          Check status
        </button>
      </form>

      {searched ? (
        <div className="mt-6">
          {error ? (
            <p className="text-sm text-destructive">
              Something went wrong. Please try again.
            </p>
          ) : result ? (
            <div className="rounded-lg border border-border bg-card p-4 text-sm">
              <div className="font-mono text-xs text-muted-foreground">
                {result.ticket_no}
              </div>
              <div className="mt-1 text-lg font-semibold text-foreground">
                {STATUS_LABEL[result.status] ?? "In progress"}
              </div>
              <dl className="mt-3 space-y-1 text-xs text-muted-foreground">
                <Row label="Registered on" value={fmt(result.opened_at)} />
                {result.resolved_at ? (
                  <Row label="Resolved on" value={fmt(result.resolved_at)} />
                ) : (
                  <Row label="Expected by" value={fmt(result.resolution_deadline)} />
                )}
              </dl>
              {result.rbi_reportable ? (
                <p className="mt-3 text-xs text-muted-foreground">
                  This complaint is tracked under the RBI Integrated Ombudsman
                  Scheme. If unresolved within 30 days, you may approach the RBI
                  Ombudsman at cms.rbi.org.in.
                </p>
              ) : null}
              {result.status === "resolved" || result.status === "closed" ? (
                <StatusFeedback ref_={ref} phone={phone} />
              ) : null}
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">
              No complaint matches that reference and mobile number. Please
              check the details and try again.
            </p>
          )}
        </div>
      ) : null}
    </main>
  );
}

function Row({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex justify-between gap-3">
      <dt>{label}</dt>
      <dd className="text-foreground">{value}</dd>
    </div>
  );
}
