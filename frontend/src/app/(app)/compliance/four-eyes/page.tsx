import { redirect } from "next/navigation";

import { fetchFourEyes, fetchMe, type FourEyesRequest } from "@/lib/api";

import { FourEyesQueue } from "./FourEyesQueue";

export const dynamic = "force-dynamic";

// 4-eyes co-sign queue (Ops Spec §8). A maker (agent) raises a request from
// the ticket workspace; a different checker (supervisor/compliance) approves
// or denies here. The approver can never be the maker.
export default async function FourEyesPage() {
  let allowed = false;
  try {
    const me = await fetchMe();
    // handleListFourEyes gates to supervisor/compliance (admin is not admitted).
    allowed = me.roles.some((r) => ["supervisor", "compliance"].includes(r));
  } catch {
    allowed = false;
  }
  if (!allowed) redirect("/dashboard");

  let requests: FourEyesRequest[] = [];
  let error: string | null = null;
  try {
    requests = await fetchFourEyes("pending");
  } catch (e) {
    error = (e as Error).message;
  }

  return (
    <div className="mx-auto max-w-4xl space-y-4">
      <header className="space-y-1">
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          4-eyes approvals
        </h1>
        <p className="text-xs text-muted-foreground">
          Maker-checker co-sign for privileged actions (large refunds,
          close-without-reply, audit-redaction edits). You cannot approve a
          request you raised.
        </p>
      </header>
      {error ? (
        <p className="rounded-md border border-destructive/40 bg-destructive/5 p-4 text-sm text-destructive">
          {error}
        </p>
      ) : (
        <FourEyesQueue requests={requests} />
      )}
    </div>
  );
}
