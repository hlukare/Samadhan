import Link from "next/link";
import { FileText, ListChecks, ShieldCheck } from "lucide-react";

import { fetchMe } from "@/lib/api";

export const dynamic = "force-dynamic";

export default async function ComplianceLandingPage() {
  let isCompliance = false;
  try {
    const me = await fetchMe();
    isCompliance =
      me.roles.includes("compliance") || me.roles.includes("admin");
  } catch {
    // best-effort; landing still renders, tiles link out
  }

  return (
    <div className="space-y-4">
      <header>
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          Compliance
        </h1>
        <p className="text-sm text-muted-foreground">
          DPDP erasure, audit-chain inspection, and Internal Ombudsman review.
          Restricted to the <code className="font-mono">compliance</code> and{" "}
          <code className="font-mono">admin</code> roles.
        </p>
      </header>

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
        <Tile
          href="/compliance/erasure"
          icon={FileText}
          title="DPDP erasure"
          description="Pending + completed customer erasure requests. Trigger the redaction sweep."
          enabled
        />
        <Tile
          href="/compliance/io-reviews"
          icon={ListChecks}
          title="Internal Ombudsman"
          description="Review queue for complaints the bank intends to reject (RBI RB-IOS 2021 §17)."
          enabled={isCompliance}
        />
        <Tile
          href="/compliance/audit"
          icon={ShieldCheck}
          title="Audit chain"
          description="Walk the hash-chained audit_events log and verify chain integrity."
          enabled={isCompliance}
        />
      </div>
    </div>
  );
}

function Tile({
  href,
  icon: Icon,
  title,
  description,
  enabled,
  milestone,
}: {
  href: string;
  icon: React.ComponentType<{ className?: string }>;
  title: string;
  description: string;
  enabled: boolean;
  milestone?: string;
}) {
  const body = (
    <div className="group flex h-full flex-col rounded-lg border border-border bg-card p-5 shadow-xs transition-colors hover:border-primary/30 hover:bg-surface-muted">
      <div className="mb-3 flex h-9 w-9 items-center justify-center rounded-md bg-info-soft text-primary">
        <Icon className="h-5 w-5" />
      </div>
      <div className="text-sm font-semibold text-foreground">{title}</div>
      <p className="mt-1 flex-1 text-xs text-muted-foreground">{description}</p>
      {milestone ? (
        <div className="mt-3 text-2xs font-medium uppercase tracking-wider text-muted-foreground">
          Lands in {milestone}
        </div>
      ) : null}
    </div>
  );
  if (!enabled) {
    return <div className="opacity-50">{body}</div>;
  }
  return <Link href={href}>{body}</Link>;
}
