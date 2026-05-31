// Route-group layout for every page that lives inside the AppShell.
// `/login` and the `/api/*` route handlers stay outside the group so they
// keep their own minimal chrome (and don't pay for the shell render).

import { redirect } from "next/navigation";
import { getServerSession } from "next-auth";

import { AppShell, type ShellUser } from "@/components/layout/AppShell";
import { authOptions } from "@/lib/auth";
import { fetchMe } from "@/lib/api";

export const dynamic = "force-dynamic";

type Role = "agent" | "supervisor" | "compliance" | "admin" | "ops";

const ALLOWED_ROLES = new Set<Role>([
  "agent",
  "supervisor",
  "compliance",
  "admin",
  "ops",
]);

export default async function AppGroupLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const session = await getServerSession(authOptions);
  if (!session) {
    redirect("/login");
  }

  // Role lookup goes through the gateway (single source of truth for
  // RBAC). If it fails we keep going with an empty role set — pages
  // still render but role-gated nav items are hidden.
  let user: ShellUser;
  try {
    const me = await fetchMe();
    const roles = (me.roles ?? []).filter((r): r is Role =>
      ALLOWED_ROLES.has(r as Role),
    );
    const effectiveRole = ALLOWED_ROLES.has(me.effective_role as Role)
      ? (me.effective_role as Role)
      : "";
    user = {
      username: me.username,
      email: me.email,
      roles,
      effectiveRole,
    };
  } catch {
    user = {
      username: session.user?.name ?? "user",
      email: session.user?.email ?? "",
      roles: [],
      effectiveRole: "",
    };
  }

  return <AppShell user={user}>{children}</AppShell>;
}
