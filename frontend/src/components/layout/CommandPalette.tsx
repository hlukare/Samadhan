"use client";

import * as React from "react";
import { useRouter } from "next/navigation";
import {
  AlertOctagon,
  FileText,
  Inbox,
  LayoutDashboard,
  ListChecks,
  ShieldCheck,
  Sun,
  Moon,
  Settings,
  TrendingUp,
  Users,
} from "lucide-react";
import { useTheme } from "next-themes";

import {
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
  CommandShortcut,
} from "@/components/ui/command";

type NavItem = {
  label: string;
  href: string;
  icon: React.ComponentType<{ className?: string }>;
};

const NAV: NavItem[] = [
  { label: "Dashboard",          href: "/dashboard",            icon: LayoutDashboard },
  { label: "Tickets",            href: "/tickets",              icon: Inbox },
  { label: "Incidents",          href: "/incidents",            icon: AlertOctagon },
  { label: "Trends & root-cause", href: "/trends",              icon: TrendingUp },
  { label: "Compliance",         href: "/compliance",           icon: ShieldCheck },
  { label: "Erasure requests",   href: "/compliance/erasure",   icon: FileText },
  { label: "Internal Ombudsman", href: "/compliance/io-reviews",icon: ListChecks },
  { label: "Queues",             href: "/queues",               icon: Users },
  { label: "Settings",           href: "/settings",             icon: Settings },
];

export function CommandPalette() {
  const [open, setOpen] = React.useState(false);
  const router = useRouter();
  const { setTheme } = useTheme();

  React.useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const meta = e.metaKey || e.ctrlKey;
      if (meta && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen((v) => !v);
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  const go = React.useCallback(
    (href: string) => {
      setOpen(false);
      router.push(href);
    },
    [router],
  );

  return (
    <CommandDialog open={open} onOpenChange={setOpen}>
      <CommandInput placeholder="Jump to page, ticket, or action…" />
      <CommandList>
        <CommandEmpty>No results.</CommandEmpty>
        <CommandGroup heading="Navigate">
          {NAV.map((item) => {
            const Icon = item.icon;
            return (
              <CommandItem key={item.href} onSelect={() => go(item.href)}>
                <Icon />
                <span>{item.label}</span>
              </CommandItem>
            );
          })}
        </CommandGroup>
        <CommandSeparator />
        <CommandGroup heading="Appearance">
          <CommandItem
            onSelect={() => {
              setTheme("light");
              setOpen(false);
            }}
          >
            <Sun />
            <span>Switch to light mode</span>
          </CommandItem>
          <CommandItem
            onSelect={() => {
              setTheme("dark");
              setOpen(false);
            }}
          >
            <Moon />
            <span>Switch to dark mode</span>
          </CommandItem>
          <CommandItem
            onSelect={() => {
              setTheme("system");
              setOpen(false);
            }}
          >
            <Settings />
            <span>Use system preference</span>
          </CommandItem>
        </CommandGroup>
      </CommandList>
      <div className="flex items-center justify-between border-t border-border px-3 py-2 text-2xs text-muted-foreground">
        <span>
          Press <CommandShortcut className="ml-0 mr-1">↑↓</CommandShortcut> to navigate
        </span>
        <span>
          <CommandShortcut className="ml-0 mr-1">esc</CommandShortcut> to close
        </span>
      </div>
    </CommandDialog>
  );
}
