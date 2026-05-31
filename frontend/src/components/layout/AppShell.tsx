"use client";

import * as React from "react";
import { usePathname } from "next/navigation";

import { CommandPalette } from "@/components/layout/CommandPalette";
import { KeyboardShortcuts } from "@/components/layout/KeyboardShortcuts";
import { Sidebar } from "@/components/layout/Sidebar";
import { TopBar } from "@/components/layout/TopBar";

type Role = "agent" | "supervisor" | "compliance" | "admin" | "ops";

export type ShellUser = {
  username: string;
  email: string;
  roles: Role[];
  effectiveRole: Role | "";
};

export function AppShell({
  user,
  children,
}: {
  user: ShellUser;
  children: React.ReactNode;
}) {
  const [mobileOpen, setMobileOpen] = React.useState(false);
  const pathname = usePathname();

  // Auto-close the mobile drawer on route change.
  React.useEffect(() => {
    setMobileOpen(false);
  }, [pathname]);

  return (
    <div className="flex min-h-screen bg-background text-foreground">
      <Sidebar
        roles={user.roles}
        mobileOpen={mobileOpen}
        onMobileClose={() => setMobileOpen(false)}
      />
      <div className="flex min-w-0 flex-1 flex-col">
        <TopBar
          username={user.username}
          email={user.email}
          effectiveRole={user.effectiveRole}
          onMobileOpen={() => setMobileOpen(true)}
        />
        <main className="flex-1 px-4 py-6 sm:px-6">
          <div className="mx-auto w-full max-w-[1400px]">{children}</div>
        </main>
      </div>
      <CommandPalette />
      <KeyboardShortcuts />
    </div>
  );
}
