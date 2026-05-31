import Link from "next/link";
import { redirect } from "next/navigation";
import { CheckCircle2, ChevronLeft, ChevronRight, ShieldAlert } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import {
  fetchAuditPage,
  fetchMe,
  type AuditPageResponse,
  type AuditPageRow,
} from "@/lib/api";
import { cn } from "@/lib/utils";

export const dynamic = "force-dynamic";

type SearchParams = Promise<{ page?: string }>;

const PAGE_SIZE = 50;

export default async function AuditExplorerPage({
  searchParams,
}: {
  searchParams: SearchParams;
}) {
  // Gateway gates GET /v1/compliance/audit to the compliance role.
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
  const page = Math.max(1, Number(sp.page ?? "1"));

  let data: AuditPageResponse | null = null;
  let error: string | null = null;
  try {
    data = await fetchAuditPage(page, PAGE_SIZE);
  } catch (e) {
    error = (e as Error).message;
  }

  return (
    <div className="space-y-4">
      <header>
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          Audit chain
        </h1>
        <p className="text-sm text-muted-foreground">
          SHA-256 hash-chained <code className="font-mono">audit_events</code> log.
          Each row points to the previous row&apos;s hash so any tampering shows
          as a chain break.
        </p>
      </header>

      {error ? (
        <Card>
          <CardContent className="p-6 text-sm">
            <p className="font-medium text-destructive">
              Failed to load audit events.
            </p>
            <p className="mt-1 font-mono text-xs text-muted-foreground">
              {error}
            </p>
          </CardContent>
        </Card>
      ) : (
        <>
          <ChainBanner events={data?.events ?? []} />
          <AuditTable events={data?.events ?? []} />
          <Pagination
            page={data?.page ?? 1}
            pageSize={data?.page_size ?? PAGE_SIZE}
            total={data?.total ?? 0}
          />
        </>
      )}
    </div>
  );
}

function ChainBanner({ events }: { events: AuditPageRow[] }) {
  const intact = verifyPage(events);
  return (
    <Card className={cn(intact ? "border-success/40" : "border-destructive/40")}>
      <CardContent className="flex items-center gap-3 p-3 text-sm">
        {intact ? (
          <CheckCircle2 className="h-4 w-4 text-success" />
        ) : (
          <ShieldAlert className="h-4 w-4 text-destructive" />
        )}
        <span className="font-medium text-foreground">
          {intact
            ? "Chain intact across this page"
            : "Chain mismatch detected"}
        </span>
        <span className="ml-auto text-xs text-muted-foreground">
          Verifies prev_hash → this_hash continuity inside the current page.
        </span>
      </CardContent>
    </Card>
  );
}

function verifyPage(events: AuditPageRow[]): boolean {
  for (let i = 1; i < events.length; i++) {
    if (events[i].prev_hash !== events[i - 1].this_hash) return false;
  }
  return true;
}

function AuditTable({ events }: { events: AuditPageRow[] }) {
  if (events.length === 0) {
    return (
      <Card>
        <CardContent className="px-6 py-10 text-center text-sm text-muted-foreground">
          No audit events on this page.
        </CardContent>
      </Card>
    );
  }
  return (
    <section className="overflow-hidden rounded-lg border border-border bg-card shadow-xs">
      <table className="min-w-full divide-y divide-border">
        <thead className="bg-surface-muted text-left text-2xs font-medium uppercase tracking-wider text-muted-foreground">
          <tr>
            <th className="px-5 py-2.5">When</th>
            <th className="px-5 py-2.5">Actor</th>
            <th className="px-5 py-2.5">Action</th>
            <th className="px-5 py-2.5">Scope</th>
            <th className="px-5 py-2.5">Ticket</th>
            <th className="px-5 py-2.5">prev → this</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-border text-sm">
          {events.map((e) => (
            <tr key={e.id} className="transition-colors hover:bg-surface-muted">
              <td className="px-5 py-2 text-xs text-muted-foreground">
                {new Date(e.at).toLocaleString()}
              </td>
              <td className="px-5 py-2">
                <Badge variant="muted">{e.actor_type}</Badge>
              </td>
              <td className="px-5 py-2 font-mono text-xs text-foreground">
                {e.action}
              </td>
              <td className="px-5 py-2">
                <Badge variant="outline">{e.scope}</Badge>
              </td>
              <td className="px-5 py-2 font-mono text-xs">
                {e.ticket_no && e.ticket_id ? (
                  <Link
                    href={`/tickets/${e.ticket_id}`}
                    className="text-primary hover:underline"
                  >
                    {e.ticket_no}
                  </Link>
                ) : (
                  <span className="text-muted-foreground/40">—</span>
                )}
              </td>
              <td className="px-5 py-2 font-mono text-2xs text-muted-foreground">
                <span title={e.prev_hash}>{e.prev_hash.slice(0, 10)}…</span>
                <ChevronRight className="mx-1 inline h-3 w-3" />
                <span className="text-foreground" title={e.this_hash}>
                  {e.this_hash.slice(0, 10)}…
                </span>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  );
}

function Pagination({
  page,
  pageSize,
  total,
}: {
  page: number;
  pageSize: number;
  total: number;
}) {
  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  const prev = page > 1 ? page - 1 : null;
  const next = page < totalPages ? page + 1 : null;
  const start = total === 0 ? 0 : (page - 1) * pageSize + 1;
  const end = Math.min(page * pageSize, total);
  return (
    <div className="flex items-center justify-between text-xs text-muted-foreground">
      <span className="tabular-nums">
        {start.toLocaleString()}–{end.toLocaleString()} of {total.toLocaleString()}
      </span>
      <div className="inline-flex items-center gap-1">
        <PaginationLink href={prev ? `?page=${prev}` : null}>
          <ChevronLeft className="h-3 w-3" />
          Previous
        </PaginationLink>
        <span className="tabular-nums">
          page {page} / {totalPages}
        </span>
        <PaginationLink href={next ? `?page=${next}` : null}>
          Next
          <ChevronRight className="h-3 w-3" />
        </PaginationLink>
      </div>
    </div>
  );
}

function PaginationLink({
  href,
  children,
}: {
  href: string | null;
  children: React.ReactNode;
}) {
  const base =
    "inline-flex items-center gap-1 rounded-md border border-input px-2 py-1";
  if (!href) {
    return (
      <span className={cn(base, "cursor-not-allowed opacity-40")}>{children}</span>
    );
  }
  return (
    <Link
      href={href}
      className={cn(
        base,
        "bg-background hover:bg-surface-muted hover:text-foreground",
      )}
    >
      {children}
    </Link>
  );
}
