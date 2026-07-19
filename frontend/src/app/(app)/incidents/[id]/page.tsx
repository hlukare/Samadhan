import Link from "next/link";
import { notFound } from "next/navigation";
import { ShieldAlert, Users } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { PlaybookCard } from "@/components/PlaybookCard";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import {
  fetchIncident,
  fetchMe,
  type IncidentDetail,
  type IncidentTicketRow,
} from "@/lib/api";

import { IncidentStatusControl } from "./IncidentStatusControl";
import { ResolveIncidentButton } from "./ResolveIncidentButton";

export const dynamic = "force-dynamic";

const OPEN_TICKET_STATUSES = new Set([
  "open",
  "triaged",
  "assigned",
  "in_review",
  "awaiting_customer",
  "awaiting_third_party",
  "escalated",
]);

type PageProps = { params: Promise<{ id: string }> };

export default async function IncidentDetailPage({ params }: PageProps) {
  const { id } = await params;
  let incident: IncidentDetail | null = null;
  let error: string | null = null;
  try {
    incident = await fetchIncident(id);
  } catch (e) {
    error = (e as Error).message;
  }
  if (!error && !incident) notFound();

  // Only supervisor/compliance can bulk-resolve (the gateway enforces this);
  // gate the button so other roles don't see an action that 403s on submit.
  let canResolve = false;
  try {
    const me = await fetchMe();
    canResolve = me.roles.some((r) => ["supervisor", "compliance"].includes(r));
  } catch {
    canResolve = false;
  }

  if (error) {
    return (
      <Card>
        <CardContent className="p-6 text-sm">
          <p className="font-medium text-destructive">
            Failed to load incident.
          </p>
          <p className="mt-1 font-mono text-xs text-muted-foreground">{error}</p>
        </CardContent>
      </Card>
    );
  }

  const inc = incident!;
  const openTickets = inc.affected_tickets.filter((t) =>
    OPEN_TICKET_STATUSES.has(t.status),
  );
  return (
    <div className="grid grid-cols-12 gap-4">
      <div className="col-span-12 space-y-4 lg:col-span-9">
        <header className="space-y-2">
          <Link
            href="/incidents"
            className="inline-flex items-center text-xs text-primary hover:underline"
          >
            ← Back to incidents
          </Link>
          <div className="flex flex-wrap items-baseline gap-3">
            <h1 className="font-mono text-xl font-semibold tracking-tight text-foreground">
              INC-{inc.id.slice(0, 8)}
            </h1>
            <SeverityBadge severity={inc.severity} />
            <StatusBadge status={inc.status} />
            {inc.detection_method ? (
              <Badge variant="muted">{inc.detection_method.replace(/_/g, " ")}</Badge>
            ) : null}
          </div>
          <p className="text-xs text-muted-foreground">
            Detected {new Date(inc.detected_at).toLocaleString()}
            {inc.first_ticket_at
              ? ` · first ticket ${new Date(inc.first_ticket_at).toLocaleString()}`
              : ""}
          </p>
        </header>

        {inc.root_cause_hypothesis ? (
          <Card className="border-warning/40 bg-warning-soft">
            <CardContent className="p-4 text-sm">
              <span className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
                Root cause hypothesis
              </span>
              <p className="mt-1 text-foreground">{inc.root_cause_hypothesis}</p>
            </CardContent>
          </Card>
        ) : null}

        {inc.playbook ? <PlaybookCard playbook={inc.playbook} /> : null}

        {canResolve &&
        inc.status !== "resolved" &&
        inc.status !== "false_positive" ? (
          <ResolveIncidentButton
            incidentId={inc.id}
            openTicketCount={openTickets.length}
            cosignStatus={inc.group_cosign_status}
            repTicketId={openTickets[0]?.id ?? null}
          />
        ) : null}

        <Card>
          <CardHeader className="pb-2">
            <CardTitle className="text-sm">
              Affected tickets · {inc.affected_tickets.length}
            </CardTitle>
          </CardHeader>
          <CardContent className="pt-0">
            <AffectedTicketsTable rows={inc.affected_tickets} />
          </CardContent>
        </Card>

        {inc.resolution_notes ? (
          <Card>
            <CardHeader className="pb-2">
              <CardTitle className="text-sm">Resolution notes</CardTitle>
            </CardHeader>
            <CardContent className="pt-0 text-sm text-foreground">
              {inc.resolution_notes}
            </CardContent>
          </Card>
        ) : null}
      </div>

      <aside className="col-span-12 lg:col-span-3">
        <div className="sticky top-4 space-y-3">
          {canResolve ? (
            <IncidentStatusControl incidentId={inc.id} status={inc.status} />
          ) : null}
          <Card>
            <CardHeader className="pb-2">
              <CardTitle className="text-sm">Impact</CardTitle>
            </CardHeader>
            <CardContent className="space-y-2 pt-0 text-xs">
              <FactRow
                icon={<ShieldAlert className="h-3 w-3 text-destructive" />}
                label="Tickets"
                value={String(inc.affected_ticket_count)}
              />
              <FactRow
                icon={<Users className="h-3 w-3 text-primary" />}
                label="Customers"
                value={String(inc.affected_customer_count)}
              />
              <Separator className="my-1" />
              <FactRow label="City" value={inc.geo_city ?? "—"} />
              <FactRow label="State" value={inc.geo_state ?? "—"} />
              {inc.geo_pincode ? (
                <FactRow label="Pincode" value={inc.geo_pincode} mono />
              ) : null}
              <Separator className="my-1" />
              <FactRow
                label="Category"
                value={inc.affected_category?.replace(/_/g, " ") ?? "—"}
              />
              <FactRow
                label="Product"
                value={inc.affected_product ?? "—"}
              />
            </CardContent>
          </Card>

          <Card>
            <CardHeader className="pb-2">
              <CardTitle className="text-sm">Lifecycle</CardTitle>
            </CardHeader>
            <CardContent className="space-y-2 pt-0 text-xs">
              <FactRow
                label="Detected"
                value={new Date(inc.detected_at).toLocaleString()}
              />
              <FactRow
                label="Created"
                value={new Date(inc.created_at).toLocaleString()}
              />
              <FactRow
                label="Updated"
                value={new Date(inc.updated_at).toLocaleString()}
              />
              {inc.resolved_at ? (
                <FactRow
                  label="Resolved"
                  value={new Date(inc.resolved_at).toLocaleString()}
                />
              ) : null}
            </CardContent>
          </Card>
        </div>
      </aside>
    </div>
  );
}

function AffectedTicketsTable({ rows }: { rows: IncidentTicketRow[] }) {
  if (rows.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">No tickets linked yet.</p>
    );
  }
  return (
    <table className="min-w-full divide-y divide-border">
      <thead className="text-left text-2xs font-medium uppercase tracking-wider text-muted-foreground">
        <tr>
          <th className="py-2">Ticket</th>
          <th className="py-2">Status</th>
          <th className="py-2">Severity</th>
          <th className="py-2">Category</th>
          <th className="py-2">Queue</th>
          <th className="py-2">Opened</th>
        </tr>
      </thead>
      <tbody className="divide-y divide-border text-sm">
        {rows.map((t) => (
          <tr key={t.id} className="transition-colors hover:bg-surface-muted">
            <td className="py-2 font-mono text-xs">
              <Link href={`/tickets/${t.id}`} className="text-primary hover:underline">
                {t.ticket_no}
              </Link>
            </td>
            <td className="py-2 capitalize text-foreground">
              {t.status.replace(/_/g, " ")}
            </td>
            <td className="py-2 font-mono text-xs text-muted-foreground">
              {t.severity ?? "—"}
            </td>
            <td className="py-2 text-muted-foreground">
              {t.category ?? "—"}
            </td>
            <td className="py-2 text-xs">
              {t.queue_name ? (
                <span className="font-mono text-foreground">{t.queue_name}</span>
              ) : (
                "—"
              )}
              {t.branch_code ? (
                <span className="ml-1 text-muted-foreground">
                  · {t.branch_code}
                </span>
              ) : null}
            </td>
            <td className="py-2 text-xs text-muted-foreground">
              {new Date(t.opened_at).toLocaleString()}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function FactRow({
  icon,
  label,
  value,
  mono,
}: {
  icon?: React.ReactNode;
  label: string;
  value: string;
  mono?: boolean;
}) {
  return (
    <div className="flex items-baseline justify-between gap-2">
      <span className="inline-flex items-center gap-1.5 text-muted-foreground">
        {icon}
        {label}
      </span>
      <span className={`text-right text-foreground ${mono ? "font-mono" : ""}`}>
        {value}
      </span>
    </div>
  );
}

function SeverityBadge({ severity }: { severity: string }) {
  if (severity === "P0") return <Badge variant="destructive">{severity}</Badge>;
  if (severity === "P1" || severity === "P2")
    return <Badge variant="warning">{severity}</Badge>;
  return <Badge variant="muted">{severity}</Badge>;
}

function StatusBadge({ status }: { status: string }) {
  if (status === "open") return <Badge variant="warning">open</Badge>;
  if (status === "investigating") return <Badge variant="primary">investigating</Badge>;
  if (status === "resolved") return <Badge variant="success">resolved</Badge>;
  return <Badge variant="muted">{status.replace(/_/g, " ")}</Badge>;
}
