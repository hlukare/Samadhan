import { redirect } from "next/navigation";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { fetchAdminBranches, fetchDemoCustomers, fetchMe } from "@/lib/api";

import { DemoCustomersManager } from "./DemoCustomersManager";

export const dynamic = "force-dynamic";

// /customers is the admin setup screen for demo people: enter the real users a
// live demo will run on (named, non-stub customers wired to their actual
// phone/email), then snapshot them into a seed file with `make export-customers`
// so they survive `make reset`. Admin-only; the gateway re-enforces the gate.
export default async function CustomersPage() {
  let isAdmin = false;
  try {
    const me = await fetchMe();
    isAdmin = me.roles.includes("admin");
  } catch {
    isAdmin = false;
  }
  if (!isAdmin) {
    redirect("/dashboard");
  }

  const [branches, customers] = await Promise.all([
    fetchAdminBranches(),
    fetchDemoCustomers(),
  ]);

  return (
    <div className="mx-auto max-w-4xl space-y-4">
      <header className="space-y-1">
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          Demo customers
        </h1>
        <p className="text-xs text-muted-foreground">
          Enter the real people you&apos;ll show the demo on — name, tier, home
          branch, and their actual phone / email. They become known (non-stub)
          customers immediately, so a live Telegram or email round-trip resolves
          to the right person. Indian phones are stored with and without the{" "}
          <code className="rounded bg-muted px-1">91</code> country code
          automatically. When you&apos;re happy with the list, run{" "}
          <code className="rounded bg-muted px-1">make export-customers</code> to
          snapshot it into <code className="rounded bg-muted px-1">seed/demo_ui_customers.sql</code>{" "}
          (committable, survives <code className="rounded bg-muted px-1">make reset</code>).
        </p>
      </header>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">Customer roster</CardTitle>
        </CardHeader>
        <CardContent className="pt-0">
          <DemoCustomersManager branches={branches} initialCustomers={customers} />
        </CardContent>
      </Card>
    </div>
  );
}
