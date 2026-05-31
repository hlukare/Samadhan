import { notFound } from "next/navigation";

import { Card, CardContent } from "@/components/ui/card";
import { fetchAgents, fetchMe, fetchTicket, type Agent, type TicketDetail } from "@/lib/api";

import { TicketDetailClient } from "./TicketDetailClient";

export const dynamic = "force-dynamic";

type PageProps = {
  params: Promise<{ id: string }>;
};

export default async function TicketDetailPage({ params }: PageProps) {
  const { id } = await params;
  let ticket: TicketDetail | null = null;
  let error: string | null = null;
  let isCompliance = false;
  let canSend = false;
  let agents: Agent[] | null = null;
  try {
    ticket = await fetchTicket(id);
  } catch (e) {
    error = (e as Error).message;
  }
  try {
    const me = await fetchMe();
    isCompliance = me.roles.includes("compliance");
    // M18: any staff role may HITL-send. Auth & queue-scoping happen
    // server-side; this gate just keeps the button out of read-only views.
    canSend = me.roles.some((r) =>
      ["agent", "supervisor", "compliance"].includes(r),
    );
    // Reassign is management-only (matches the gateway gate); fetch the agent
    // roster only for those roles so the dropdown can populate.
    if (me.roles.some((r) => ["supervisor", "compliance", "admin"].includes(r))) {
      try {
        agents = await fetchAgents();
      } catch {
        agents = null;
      }
    }
  } catch {
    // Best-effort: the Annexure + Send buttons just stay hidden.
  }

  if (!error && !ticket) {
    notFound();
  }

  if (error) {
    return (
      <Card>
        <CardContent className="p-6 text-sm">
          <p className="font-medium text-destructive">Failed to load ticket.</p>
          <p className="mt-1 font-mono text-xs text-muted-foreground">
            {error}
          </p>
        </CardContent>
      </Card>
    );
  }

  return (
    <TicketDetailClient
      ticket={ticket!}
      isCompliance={isCompliance}
      canSend={canSend}
      agents={agents}
    />
  );
}
