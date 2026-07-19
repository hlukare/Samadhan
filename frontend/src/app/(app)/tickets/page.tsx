import { fetchTickets, type TicketListResponse, type TicketQuery } from "@/lib/api";

import { TicketQueueClient } from "./TicketQueueClient";

export const dynamic = "force-dynamic";

// Server-side filter + sort + pagination: the URL is the single source of
// truth. Every filter/sort/page control navigates (?page=…&status=… etc.),
// the server re-queries the gateway, and the client just renders the result.
function parseQuery(
  sp: Record<string, string | string[] | undefined>,
): TicketQuery {
  const one = (k: string) => (Array.isArray(sp[k]) ? sp[k]?.[0] : sp[k]) || undefined;
  const page = Number(one("page"));
  return {
    page: Number.isFinite(page) && page > 1 ? page : undefined,
    sort: one("sort"),
    dir: one("dir") === "asc" ? "asc" : one("dir") === "desc" ? "desc" : undefined,
    status: one("status"),
    class: one("class"),
    severity: one("severity"),
    queue_scope: one("queue_scope"),
    customer_id: one("customer_id"),
    rbi: one("rbi") === "true" || undefined,
    incident: one("incident") === "true" || undefined,
    search: one("search"),
  };
}

export default async function TicketsPage({
  searchParams,
}: {
  searchParams: Record<string, string | string[] | undefined>;
}) {
  const query = parseQuery(searchParams);
  let data: TicketListResponse | null = null;
  let error: string | null = null;
  try {
    data = await fetchTickets(query);
  } catch (e) {
    error = (e as Error).message;
  }

  return (
    <div className="space-y-4">
      <header className="flex items-baseline justify-between">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">
            Ticket queue
          </h1>
          <p className="text-sm text-muted-foreground">
            Class A auto-resolvable · B ops action · C HITL.
          </p>
        </div>
      </header>

      {error ? (
        <div className="rounded-lg border border-destructive/30 bg-card p-6 text-sm text-destructive">
          <p className="font-medium">Failed to load tickets.</p>
          <p className="mt-1 font-mono text-xs">{error}</p>
        </div>
      ) : (
        <TicketQueueClient
          tickets={data!.tickets}
          total={data!.total}
          page={data!.page}
          pageSize={data!.page_size}
          query={query}
        />
      )}
    </div>
  );
}
