import { redirect } from "next/navigation";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { fetchMe } from "@/lib/api";

import { WalkInForm } from "./WalkInForm";

export const dynamic = "force-dynamic";

// /walk-in/new is the staff form a branch agent uses while talking to a
// customer at the counter. Gating is server-side: any staff role may file,
// but a customer who somehow lands here gets a polite redirect to the
// dashboard. Gateway re-enforces the same gate.
export default async function WalkInNewPage() {
  let canFile = false;
  try {
    const me = await fetchMe();
    canFile = me.roles.some((r) =>
      ["agent", "supervisor", "compliance"].includes(r),
    );
  } catch {
    canFile = false;
  }

  if (!canFile) {
    redirect("/dashboard");
  }

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <header className="space-y-1">
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          Record a walk-in complaint
        </h1>
        <p className="text-xs text-muted-foreground">
          Capture a face-to-face complaint at the branch. Customer identity
          plus a free-text description is enough — triage, routing, and SLA
          deadlines run automatically on submit.
        </p>
      </header>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">Customer details</CardTitle>
        </CardHeader>
        <CardContent className="pt-0">
          <WalkInForm />
        </CardContent>
      </Card>
    </div>
  );
}
