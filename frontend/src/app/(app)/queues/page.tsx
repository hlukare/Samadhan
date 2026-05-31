import { Card, CardContent } from "@/components/ui/card";
import { fetchAgents, fetchMe, fetchQueues, type Agent, type Queue } from "@/lib/api";

import { QueuesBoard } from "./QueuesBoard";

export const dynamic = "force-dynamic";

export default async function QueuesPage() {
  let queues: Queue[] = [];
  let agents: Agent[] | null = null;
  let canClaim = false;
  let myPresence = "offline";
  let error: string | null = null;

  try {
    queues = await fetchQueues();
  } catch (e) {
    error = (e as Error).message;
  }

  try {
    const me = await fetchMe();
    canClaim = me.roles.some((r) => ["agent", "supervisor"].includes(r));
    // Agent availability board is management-only (matches the gateway gate).
    if (me.roles.some((r) => ["supervisor", "compliance", "admin"].includes(r))) {
      try {
        agents = await fetchAgents();
        const mine = agents.find((a) => a.username === me.username);
        if (mine) myPresence = mine.presence;
      } catch {
        agents = null;
      }
    }
  } catch {
    // best-effort
  }

  if (error) {
    return (
      <Card>
        <CardContent className="p-6 text-sm">
          <p className="font-medium text-destructive">Failed to load queues.</p>
          <p className="mt-1 font-mono text-xs text-muted-foreground">{error}</p>
        </CardContent>
      </Card>
    );
  }

  return (
    <div className="space-y-6">
      <header className="space-y-1">
        <h1 className="text-xl font-semibold tracking-tight text-foreground">Queues</h1>
        <p className="text-xs text-muted-foreground">
          Queue depth + claim-next, agent availability, and your own presence.
        </p>
      </header>
      <QueuesBoard queues={queues} agents={agents} canClaim={canClaim} myPresence={myPresence} />
    </div>
  );
}
