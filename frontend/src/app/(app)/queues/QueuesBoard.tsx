"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Loader2 } from "lucide-react";
import { toast } from "sonner";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import type { Agent, Queue } from "@/lib/api";

import { claimNextAction, setPresenceAction } from "./actions";

const PRESENCE_OPTIONS = ["available", "busy", "away", "offline"] as const;

const presenceVariant: Record<string, "success" | "warning" | "muted"> = {
  available: "success",
  busy: "warning",
  away: "warning",
  offline: "muted",
};

export function QueuesBoard({
  queues,
  agents,
  canClaim,
  myPresence,
}: {
  queues: Queue[];
  agents: Agent[] | null;
  canClaim: boolean;
  myPresence: string;
}) {
  return (
    <div className="space-y-6">
      <PresenceToggle current={myPresence} />

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">Queues</CardTitle>
        </CardHeader>
        <CardContent className="pt-0">
          {queues.length === 0 ? (
            <p className="text-xs text-muted-foreground">No active queues.</p>
          ) : (
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-border text-2xs uppercase tracking-wider text-muted-foreground">
                  <th className="py-2 text-left font-medium">Queue</th>
                  <th className="py-2 text-left font-medium">Scope</th>
                  <th className="py-2 text-right font-medium">Unassigned</th>
                  <th className="py-2 text-right font-medium">Open</th>
                  {canClaim ? <th className="py-2 text-right font-medium">Action</th> : null}
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {queues.map((q) => (
                  <QueueRow key={q.id} queue={q} canClaim={canClaim} />
                ))}
              </tbody>
            </table>
          )}
        </CardContent>
      </Card>

      {agents ? (
        <Card>
          <CardHeader className="pb-2">
            <CardTitle className="text-sm">Agent availability</CardTitle>
          </CardHeader>
          <CardContent className="pt-0">
            {agents.length === 0 ? (
              <p className="text-xs text-muted-foreground">No active agents.</p>
            ) : (
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b border-border text-2xs uppercase tracking-wider text-muted-foreground">
                    <th className="py-2 text-left font-medium">Agent</th>
                    <th className="py-2 text-left font-medium">Presence</th>
                    <th className="py-2 text-right font-medium">Workload</th>
                    <th className="py-2 text-right font-medium">Capacity</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {agents.map((a) => {
                    const over = a.workload >= a.capacity && a.capacity > 0;
                    return (
                      <tr key={a.id} className="hover:bg-surface-muted">
                        <td className="py-2">
                          <span className="font-medium text-foreground">{a.display_name}</span>
                          <span className="ml-1.5 text-2xs text-muted-foreground">@{a.username}</span>
                        </td>
                        <td className="py-2">
                          <Badge variant={presenceVariant[a.presence] ?? "muted"}>{a.presence}</Badge>
                        </td>
                        <td className={cn("py-2 text-right tabular-nums", over && "font-semibold text-destructive")}>
                          {a.workload}
                        </td>
                        <td className="py-2 text-right tabular-nums text-muted-foreground">{a.capacity}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            )}
          </CardContent>
        </Card>
      ) : null}
    </div>
  );
}

function QueueRow({ queue, canClaim }: { queue: Queue; canClaim: boolean }) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();

  const claim = () =>
    startTransition(async () => {
      const res = await claimNextAction(queue.id);
      if (res.ok) {
        toast.success(`Claimed ${res.ticketNo}`);
        router.push(`/tickets/${res.ticketId}`);
      } else {
        toast.error(res.message);
      }
    });

  return (
    <tr className="hover:bg-surface-muted">
      <td className="py-2 font-medium text-foreground">{queue.name}</td>
      <td className="py-2 text-xs text-muted-foreground">
        {queue.scope}
        {queue.branch_code ? ` · ${queue.branch_code}` : ""}
      </td>
      <td className="py-2 text-right tabular-nums">
        {queue.depth > 0 ? (
          <span className="font-semibold text-foreground">{queue.depth}</span>
        ) : (
          <span className="text-muted-foreground">0</span>
        )}
      </td>
      <td className="py-2 text-right tabular-nums text-muted-foreground">{queue.open_total}</td>
      {canClaim ? (
        <td className="py-2 text-right">
          <Button size="sm" variant="outline" onClick={claim} disabled={pending || queue.depth === 0}>
            {pending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : "Claim next"}
          </Button>
        </td>
      ) : null}
    </tr>
  );
}

function PresenceToggle({ current }: { current: string }) {
  const router = useRouter();
  const [status, setStatus] = useState(current);
  const [pending, startTransition] = useTransition();

  const set = (next: string) =>
    startTransition(async () => {
      const res = await setPresenceAction(next);
      if (res.ok) {
        setStatus(next);
        toast.success(res.message);
        router.refresh();
      } else {
        toast.error(res.message);
      }
    });

  return (
    <div className="flex items-center gap-2">
      <span className="text-2xs uppercase tracking-wider text-muted-foreground">My presence</span>
      <div className="flex gap-1">
        {PRESENCE_OPTIONS.map((opt) => (
          <Button
            key={opt}
            size="sm"
            variant={status === opt ? "brand" : "ghost"}
            onClick={() => set(opt)}
            disabled={pending}
          >
            {opt}
          </Button>
        ))}
      </div>
      {pending ? <Loader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" /> : null}
    </div>
  );
}
