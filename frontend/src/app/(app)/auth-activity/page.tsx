import { redirect } from "next/navigation";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { fetchAuthEvents, fetchMe } from "@/lib/api";

export const dynamic = "force-dynamic";

// /auth-activity is the supervisor/admin sign-in log: recent login/logout
// events (auth_events), newest first. Read-only. The gateway re-enforces the
// supervisor-or-admin gate. login_failed / MFA events are not captured here —
// they live inside the IdP (see SAMADHAN-Known-Gaps.md).
export default async function AuthActivityPage() {
  let allowed = false;
  try {
    const me = await fetchMe();
    allowed = me.roles.includes("admin") || me.roles.includes("supervisor");
  } catch {
    allowed = false;
  }
  if (!allowed) {
    redirect("/dashboard");
  }

  const events = await fetchAuthEvents(200);

  return (
    <div className="mx-auto max-w-5xl space-y-4">
      <header className="space-y-1">
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          Auth activity
        </h1>
        <p className="text-xs text-muted-foreground">
          Recent staff sign-ins and sign-outs, newest first. Failed logins and
          MFA steps happen at the identity provider and are not shown here.
        </p>
      </header>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">Sign-in log</CardTitle>
        </CardHeader>
        <CardContent className="pt-0">
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-border text-left text-2xs uppercase tracking-wider text-muted-foreground">
                  <th className="py-2 pr-3">When</th>
                  <th className="py-2 pr-3">User</th>
                  <th className="py-2 pr-3">Event</th>
                  <th className="py-2 pr-3">IP</th>
                  <th className="py-2 pr-3">Device</th>
                </tr>
              </thead>
              <tbody>
                {events.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="py-6 text-center text-muted-foreground">
                      No sign-in activity yet.
                    </td>
                  </tr>
                ) : (
                  events.map((e) => (
                    <tr key={e.id} className="border-b border-border/60 align-top">
                      <td className="py-2 pr-3 text-muted-foreground">
                        {new Date(e.at).toLocaleString()}
                      </td>
                      <td className="py-2 pr-3 font-medium text-foreground">
                        {e.display_name || e.username || "—"}
                        {e.display_name && e.username ? (
                          <span className="ml-1 text-muted-foreground">
                            ({e.username})
                          </span>
                        ) : null}
                      </td>
                      <td className="py-2 pr-3 text-muted-foreground">
                        {e.type === "login_success"
                          ? "Login"
                          : e.type === "logout"
                            ? "Logout"
                            : e.type}
                        {e.success ? "" : " (failed)"}
                      </td>
                      <td className="py-2 pr-3 font-mono text-xs text-muted-foreground">
                        {e.ip}
                      </td>
                      <td
                        className="max-w-xs truncate py-2 pr-3 text-xs text-muted-foreground"
                        title={e.user_agent}
                      >
                        {e.user_agent}
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
