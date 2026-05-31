import Link from "next/link";
import { MapPin, ShieldAlert } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  fetchIncidents,
  type GeoBucket,
  type IncidentListResponse,
  type IncidentListRow,
} from "@/lib/api";
import { cn } from "@/lib/utils";

export const dynamic = "force-dynamic";

type SearchParams = Promise<{ status?: string }>;

export default async function IncidentsPage({
  searchParams,
}: {
  searchParams: SearchParams;
}) {
  const sp = await searchParams;
  const status = sp.status ?? "";

  let data: IncidentListResponse | null = null;
  let error: string | null = null;
  try {
    data = await fetchIncidents(status);
  } catch (e) {
    error = (e as Error).message;
  }

  return (
    <div className="space-y-4">
      <header className="flex items-baseline justify-between">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">
            Surge incidents
          </h1>
          <p className="text-sm text-muted-foreground">
            Auto-clustered tickets grouped by category × geo × time window
            (cluster-detector, Ops Spec §5.3).
          </p>
        </div>
        <StatusFilterBar selected={status} />
      </header>

      {error ? (
        <Card>
          <CardContent className="p-6 text-sm">
            <p className="font-medium text-destructive">
              Failed to load incidents.
            </p>
            <p className="mt-1 font-mono text-xs text-muted-foreground">
              {error}
            </p>
          </CardContent>
        </Card>
      ) : (
        <div className="grid grid-cols-12 gap-4">
          <div className="col-span-12 lg:col-span-9">
            <IncidentTable rows={data?.incidents ?? []} />
          </div>
          <aside className="col-span-12 lg:col-span-3">
            <GeoSummary rows={data?.by_city ?? []} />
          </aside>
        </div>
      )}
    </div>
  );
}

// ----- Filter bar ---------------------------------------------------------

function StatusFilterBar({ selected }: { selected: string }) {
  const items: Array<{ value: string; label: string }> = [
    { value: "", label: "All" },
    { value: "open", label: "Open" },
    { value: "investigating", label: "Investigating" },
    { value: "resolved", label: "Resolved" },
    { value: "false_positive", label: "False positive" },
  ];
  return (
    <div className="inline-flex h-8 overflow-hidden rounded-md border border-input">
      {items.map((it, idx) => {
        const active = (selected ?? "") === it.value;
        const href = it.value ? `/incidents?status=${it.value}` : "/incidents";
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

// ----- Table --------------------------------------------------------------

function IncidentTable({ rows }: { rows: IncidentListRow[] }) {
  if (rows.length === 0) {
    return (
      <Card>
        <CardContent className="px-6 py-10 text-center text-sm text-muted-foreground">
          No incidents under the current filter.
        </CardContent>
      </Card>
    );
  }
  return (
    <section className="overflow-x-auto rounded-lg border border-border bg-card shadow-xs">
      <table className="min-w-full divide-y divide-border">
        <thead className="bg-surface-muted text-left text-2xs font-medium uppercase tracking-wider text-muted-foreground">
          <tr>
            <th className="px-4 py-2.5">Incident</th>
            <th className="px-4 py-2.5">Severity</th>
            <th className="px-4 py-2.5">Category</th>
            <th className="px-4 py-2.5">Geo</th>
            <th className="px-4 py-2.5">Tickets</th>
            <th className="px-4 py-2.5">Customers</th>
            <th className="px-4 py-2.5">Status</th>
            <th className="px-4 py-2.5">Detected</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-border text-sm">
          {rows.map((r) => (
            <tr key={r.id} className="transition-colors hover:bg-surface-muted">
              <td className="px-4 py-2.5">
                <Link
                  href={`/incidents/${r.id}`}
                  className="font-mono text-xs text-primary hover:underline"
                >
                  INC-{r.id.slice(0, 8)}
                </Link>
              </td>
              <td className="px-4 py-2.5">
                <SeverityBadge severity={r.severity} />
              </td>
              <td className="px-4 py-2.5">
                {r.affected_category
                  ? r.affected_category.replace(/_/g, " ")
                  : r.affected_product ?? "—"}
              </td>
              <td className="px-4 py-2.5">
                <span className="text-foreground">{r.geo_city ?? "—"}</span>
                <span className="ml-1 text-muted-foreground">
                  {r.geo_state ?? ""}
                </span>
              </td>
              <td className="px-4 py-2.5 font-mono tabular-nums">
                {r.affected_ticket_count}
              </td>
              <td className="px-4 py-2.5 font-mono tabular-nums">
                {r.affected_customer_count}
              </td>
              <td className="px-4 py-2.5">
                <StatusBadge status={r.status} />
              </td>
              <td className="px-4 py-2.5 text-xs text-muted-foreground">
                {new Date(r.detected_at).toLocaleString()}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  );
}

// ----- Geo summary sidebar ------------------------------------------------

function GeoSummary({ rows }: { rows: GeoBucket[] }) {
  const maxTotal = Math.max(...rows.map((r) => r.total), 1);
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="flex items-center gap-2 text-sm">
          <MapPin className="h-3.5 w-3.5 text-muted-foreground" />
          By city
        </CardTitle>
        <p className="text-xs text-muted-foreground">
          Open shown in destructive, resolved in muted
        </p>
      </CardHeader>
      <CardContent className="pt-0">
        {rows.length === 0 ? (
          <p className="rounded-md bg-surface-muted py-6 text-center text-xs text-muted-foreground">
            No geo-tagged incidents yet.
          </p>
        ) : (
          <ul className="space-y-2.5">
            {rows.map((r) => {
              const openPct = (r.open / maxTotal) * 100;
              const totalPct = (r.total / maxTotal) * 100;
              return (
                <li key={`${r.city}-${r.state}`}>
                  <div className="flex items-baseline justify-between text-xs">
                    <span className="text-foreground">{r.city}</span>
                    <span className="tabular-nums text-muted-foreground">
                      {r.open} open · {r.total} total
                    </span>
                  </div>
                  <div className="relative mt-1 h-1.5 overflow-hidden rounded-full bg-muted">
                    <div
                      className="absolute inset-y-0 left-0 bg-muted-foreground/40"
                      style={{ width: `${totalPct}%` }}
                    />
                    <div
                      className="absolute inset-y-0 left-0 bg-destructive"
                      style={{ width: `${openPct}%` }}
                    />
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}

// ----- Pills --------------------------------------------------------------

function SeverityBadge({ severity }: { severity: string }) {
  if (severity === "P0") return <Badge variant="destructive">{severity}</Badge>;
  if (severity === "P1" || severity === "P2")
    return <Badge variant="warning">{severity}</Badge>;
  return <Badge variant="muted">{severity}</Badge>;
}

function StatusBadge({ status }: { status: string }) {
  if (status === "open")
    return (
      <Badge variant="warning">
        <ShieldAlert className="h-3 w-3" />
        open
      </Badge>
    );
  if (status === "investigating") return <Badge variant="primary">investigating</Badge>;
  if (status === "resolved") return <Badge variant="success">resolved</Badge>;
  return <Badge variant="muted">{status.replace(/_/g, " ")}</Badge>;
}
