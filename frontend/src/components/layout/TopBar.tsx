"use client";

import * as React from "react";
import { signOut } from "next-auth/react";
import { LogOut, Menu, Search, User } from "lucide-react";

import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { ThemeToggle } from "@/components/theme/ThemeToggle";
import { cn } from "@/lib/utils";

type Role = "agent" | "supervisor" | "compliance" | "admin" | "ops";

export function TopBar({
  username,
  email,
  effectiveRole,
  onMobileOpen,
}: {
  username: string;
  email: string;
  effectiveRole: Role | "";
  onMobileOpen?: () => void;
}) {
  const initials = (username || email || "?")
    .split(/[.@_-]/)
    .slice(0, 2)
    .map((s) => s[0]?.toUpperCase())
    .join("") || "?";

  return (
    <header className="sticky top-0 z-30 flex h-14 items-center gap-3 border-b border-border bg-background/70 px-4 backdrop-blur supports-[backdrop-filter]:bg-background/60 sm:px-6 print:hidden">
      <button
        type="button"
        onClick={onMobileOpen}
        aria-label="Open navigation"
        className={cn(
          "rounded-md p-1.5 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground lg:hidden",
          "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2",
        )}
      >
        <Menu className="h-5 w-5" />
      </button>
      <CommandPaletteHint />
      <div className="ml-auto flex items-center gap-1">
        <ThemeToggle />
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <button
              type="button"
              className={cn(
                "flex items-center gap-2 rounded-md px-2 py-1.5 text-sm transition-colors hover:bg-muted",
                "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2",
              )}
              aria-label="Account menu"
            >
              <span className="grid h-7 w-7 place-items-center rounded-full bg-secondary text-2xs font-semibold uppercase">
                {initials}
              </span>
              <span className="hidden text-left leading-tight sm:block">
                <span className="block font-medium">{username || "user"}</span>
                <span className="block text-2xs uppercase tracking-wide text-muted-foreground">
                  {effectiveRole || "no role"}
                </span>
              </span>
            </button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-56">
            <DropdownMenuLabel>Signed in</DropdownMenuLabel>
            <DropdownMenuItem disabled>
              <User />
              <span className="truncate">{email}</span>
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => signOut({ callbackUrl: "/api/auth/federated-logout" })}>
              <LogOut />
              <span>Sign out</span>
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </header>
  );
}

// Visible hint that cmd+K opens the command palette. The palette listener
// itself lives in <CommandPalette /> mounted in the layout.
function CommandPaletteHint() {
  const [mounted, setMounted] = React.useState(false);
  React.useEffect(() => setMounted(true), []);

  // Best-effort meta key detection — only used for the visual hint.
  const isMac =
    mounted && typeof navigator !== "undefined"
      ? navigator.platform.toLowerCase().includes("mac")
      : false;
  const shortcut = isMac ? "⌘K" : "Ctrl K";

  return (
    <button
      type="button"
      onClick={() => {
        // Dispatch a synthetic cmd+K so the global listener in CommandPalette
        // catches it without us needing to plumb open-state through context.
        const e = new KeyboardEvent("keydown", {
          key: "k",
          metaKey: true,
          bubbles: true,
        });
        document.dispatchEvent(e);
      }}
      className={cn(
        "flex h-9 w-full max-w-[260px] items-center gap-2 rounded-md border border-border bg-surface-subtle px-3 text-sm text-muted-foreground transition-colors hover:bg-muted sm:w-[260px]",
        "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2",
      )}
      aria-label="Open command palette"
    >
      <Search className="h-4 w-4" />
      <span className="flex-1 text-left">Jump to…</span>
      <kbd className="rounded border border-border bg-background px-1.5 py-0.5 font-mono text-2xs tracking-wider">
        {shortcut}
      </kbd>
    </button>
  );
}

// Re-export Button so callers can compose their own TopBar trailing buttons.
export { Button };
