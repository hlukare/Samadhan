import { fetchTickets, type TicketRow } from "@/lib/api";

import { TicketQueueClient } from "./TicketQueueClient";

export const dynamic = "force-dynamic";

export default async function TicketsPage() {
  let tickets: TicketRow[] = [];
  let error: string | null = null;
  try {
    const data = await fetchTickets();
    tickets = data.tickets;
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
            Up to 50 most recent · Class A auto-resolvable · B ops action · C HITL.
          </p>
        </div>
      </header>

      {error ? (
        <div className="rounded-lg border border-destructive/30 bg-card p-6 text-sm text-destructive">
          <p className="font-medium">Failed to load tickets.</p>
          <p className="mt-1 font-mono text-xs">{error}</p>
        </div>
      ) : (
        <TicketQueueClient tickets={tickets} />
      )}
    </div>
  );
}
