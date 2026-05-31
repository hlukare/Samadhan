import {
  fetchErasureRequests,
  fetchMe,
  type ErasureRequest,
  type MeResponse,
} from "@/lib/api";

export const dynamic = "force-dynamic";

// /compliance/erasure — compliance-only console for DPDP erasure
// (Ops Spec §11.3). Shows pending + recently-completed requests with the
// per-customer redaction count.

export default async function ErasurePage() {
  let me: MeResponse | null = null;
  let requests: ErasureRequest[] = [];
  let error: string | null = null;
  try {
    me = await fetchMe();
    if (!me.roles.includes("compliance")) {
      return <ForbiddenPanel role={me.effective_role} />;
    }
    const data = await fetchErasureRequests();
    requests = data.erasure_requests;
  } catch (e) {
    error = (e as Error).message;
  }

  return (
    <div className="space-y-4">
      <header>
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          DPDP erasure
        </h1>
        <p className="text-sm text-muted-foreground">
          Compliance console · Ops Spec §11.3
        </p>
      </header>

      <section className="overflow-hidden rounded-lg border border-border bg-card shadow-xs">
        {error ? (
          <ErrorPanel message={error} />
        ) : requests.length === 0 ? (
          <EmptyState />
        ) : (
          <ErasureTable requests={requests} />
        )}
      </section>

      <p className="text-xs text-muted-foreground">
        Pending requests appear at the top. Run{" "}
        <code className="rounded bg-muted px-1 py-0.5 font-mono">
          make m6-redact
        </code>{" "}
        to sweep eligible customers — the legal-hold window is configurable via{" "}
        <code className="rounded bg-muted px-1 py-0.5 font-mono">
          LEGAL_HOLD_DAYS
        </code>
        .
      </p>
    </div>
  );
}

function ErasureTable({ requests }: { requests: ErasureRequest[] }) {
  return (
    <table className="min-w-full divide-y divide-border">
      <thead className="bg-surface-muted text-left text-2xs font-medium uppercase tracking-wider text-muted-foreground">
        <tr>
          <th className="px-5 py-2.5">Customer</th>
          <th className="px-5 py-2.5">CIF</th>
          <th className="px-5 py-2.5">Requested</th>
          <th className="px-5 py-2.5">Status</th>
          <th className="px-5 py-2.5">Redaction events</th>
          <th className="px-5 py-2.5">Completed</th>
        </tr>
      </thead>
      <tbody className="divide-y divide-border text-sm">
        {requests.map((req) => (
          <tr
            key={req.customer_id}
            className="transition-colors hover:bg-surface-muted"
          >
            <td className="px-5 py-2.5">
              <div className="font-medium text-foreground">
                {req.name ?? (
                  <span className="italic text-muted-foreground">redacted</span>
                )}
              </div>
              <div className="font-mono text-2xs text-muted-foreground">
                {req.customer_id}
              </div>
            </td>
            <td className="px-5 py-2.5 font-mono text-xs">
              {req.cif ?? (
                <span className="text-muted-foreground/40">—</span>
              )}
            </td>
            <td className="px-5 py-2.5 text-xs text-muted-foreground">
              {new Date(req.erasure_requested_at).toLocaleString()}
            </td>
            <td className="px-5 py-2.5">
              <StatusBadge completedAt={req.erasure_completed_at} />
            </td>
            <td className="px-5 py-2.5 font-mono text-xs">
              {req.redaction_events}
            </td>
            <td className="px-5 py-2.5 text-xs text-muted-foreground">
              {req.erasure_completed_at
                ? new Date(req.erasure_completed_at).toLocaleString()
                : "—"}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function StatusBadge({ completedAt }: { completedAt: string | null }) {
  if (completedAt) {
    return (
      <span className="rounded-sm bg-success-soft px-1.5 py-0.5 text-2xs font-medium uppercase tracking-wide text-success">
        completed
      </span>
    );
  }
  return (
    <span className="rounded-sm bg-warning-soft px-1.5 py-0.5 text-2xs font-medium uppercase tracking-wide text-warning">
      pending
    </span>
  );
}

function EmptyState() {
  return (
    <div className="px-6 py-12 text-center text-sm">
      <p className="font-medium text-foreground">No erasure requests on file.</p>
      <p className="mt-1 text-muted-foreground">
        A request is created by{" "}
        <code className="rounded bg-muted px-1 py-0.5 font-mono">
          POST /v1/customers/&#123;id&#125;/erasure-request
        </code>{" "}
        (compliance-only).
      </p>
    </div>
  );
}

function ForbiddenPanel({ role }: { role: string }) {
  return (
    <div className="mx-auto max-w-2xl rounded-lg border border-destructive/30 bg-card p-8 shadow-xs">
      <h1 className="text-lg font-semibold text-destructive">
        Compliance role required
      </h1>
      <p className="mt-2 text-sm text-muted-foreground">
        DPDP erasure tooling is restricted to the <code>compliance</code> role
        (Ops Spec §11.1). Your current role is{" "}
        <code className="rounded bg-muted px-1 py-0.5 font-mono">
          {role || "none"}
        </code>
        .
      </p>
    </div>
  );
}

function ErrorPanel({ message }: { message: string }) {
  return (
    <div className="px-6 py-12 text-center text-sm text-destructive">
      <p className="font-medium">Failed to load erasure requests.</p>
      <p className="mt-1 font-mono text-xs">{message}</p>
    </div>
  );
}
