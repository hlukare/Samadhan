import { redirect } from "next/navigation";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  fetchDSBReturn,
  fetchMe,
  fetchRBICMSSubmissions,
  type DSBReturn,
  type RBICMSSubmission,
} from "@/lib/api";

import { RBICMSSubmissions } from "./RBICMSClient";

export const dynamic = "force-dynamic";

// RBI CMS two-way: submit Annexure-A to the regulator + sync status, plus the
// monthly DSB/MIS return. Compliance only (matches the gateway complianceOnly gate).
export default async function RBICMSPage() {
  let allowed = false;
  try {
    const me = await fetchMe();
    allowed = me.roles.includes("compliance");
  } catch {
    allowed = false;
  }
  if (!allowed) redirect("/dashboard");

  let submissions: RBICMSSubmission[] = [];
  let dsb: DSBReturn | null = null;
  let error: string | null = null;
  try {
    [submissions, dsb] = await Promise.all([fetchRBICMSSubmissions(), fetchDSBReturn()]);
  } catch (e) {
    error = (e as Error).message;
  }

  return (
    <div className="mx-auto max-w-5xl space-y-6">
      <header className="space-y-1">
        <h1 className="text-xl font-semibold tracking-tight text-foreground">RBI CMS</h1>
        <p className="text-xs text-muted-foreground">
          Two-way integration with the RBI Complaint Management System: submitted Annexure-A
          reports with synced status, plus this month&apos;s DSB/MIS regulatory return.
        </p>
      </header>

      {error ? (
        <p className="rounded-md border border-destructive/40 bg-destructive/5 p-4 text-sm text-destructive">
          {error}
        </p>
      ) : (
        <>
          {dsb ? <DSBCard dsb={dsb} /> : null}
          <Card>
            <CardHeader className="pb-2">
              <CardTitle className="text-sm">Submissions</CardTitle>
            </CardHeader>
            <CardContent className="pt-0">
              <RBICMSSubmissions submissions={submissions} />
            </CardContent>
          </Card>
        </>
      )}
    </div>
  );
}

function DSBCard({ dsb }: { dsb: DSBReturn }) {
  const cells: { label: string; value: number }[] = [
    { label: "Received", value: dsb.total_received },
    { label: "RBI-reportable", value: dsb.rbi_reportable },
    { label: "Resolved", value: dsb.resolved },
    { label: "Resolved within SLA", value: dsb.resolved_within_sla },
    { label: "Pending", value: dsb.pending },
    { label: "Escalated to IO", value: dsb.escalated_to_io },
    { label: "Submitted to CMS", value: dsb.submitted_to_cms },
  ];
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">DSB / MIS return · {dsb.month}</CardTitle>
      </CardHeader>
      <CardContent className="pt-0">
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 lg:grid-cols-7">
          {cells.map((c) => (
            <div key={c.label} className="rounded-md border border-border bg-surface-muted px-3 py-2">
              <p className="text-2xl font-semibold tabular-nums text-foreground">{c.value}</p>
              <p className="text-2xs uppercase tracking-wider text-muted-foreground">{c.label}</p>
            </div>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}
