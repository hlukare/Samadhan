import { redirect } from "next/navigation";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { fetchMe, fetchQueues, fetchUsers } from "@/lib/api";

import { UsersManager } from "./UsersManager";

export const dynamic = "force-dynamic";

// /users is the superadmin staff-provisioning screen. Creating a user mints
// both the Auth0 login and the Postgres users + role row in one action, so the
// new person can sign in (with MFA) and immediately holds their role. Roles
// resolve by email local-part, so that is the username. Admin-only; the
// gateway re-enforces the gate.
export default async function UsersPage() {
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

  const [users, queues] = await Promise.all([fetchUsers(), fetchQueues()]);

  return (
    <div className="mx-auto max-w-4xl space-y-4">
      <header className="space-y-1">
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          Staff &amp; roles
        </h1>
        <p className="text-xs text-muted-foreground">
          Create a staff member: this provisions their sign-in (Auth0, with MFA
          on first login) and assigns their role in one step. The username is the
          part before <code className="rounded bg-muted px-1">@</code> in their
          email. Self-service sign-up is disabled — this screen is the only way
          in. In production, sign-in is provisioned by UBI AD / Entra.
        </p>
      </header>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">Roster</CardTitle>
        </CardHeader>
        <CardContent className="pt-0">
          <UsersManager initialUsers={users} queues={queues} />
        </CardContent>
      </Card>
    </div>
  );
}
