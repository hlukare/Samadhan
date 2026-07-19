"use client";

import * as React from "react";
import Link from "next/link";
import { usePathname, useSearchParams } from "next/navigation";
import {
  Activity,
  AlertOctagon,
  BarChart3,
  Beaker,
  ChevronsLeft,
  ChevronsRight,
  Cpu,
  FileText,
  Flame,
  Inbox,
  Landmark,
  LayoutDashboard,
  ListChecks,
  PenLine,
  Settings,
  ShieldCheck,
  TrendingUp,
  UserCheck,
  UserCog,
  UserPlus,
  Users,
  X,
} from "lucide-react";

import { Logomark, Wordmark } from "@/components/brand/Logomark";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";

type Role = "agent" | "supervisor" | "compliance" | "admin" | "ops";

type NavItem = {
  label: string;
  href: string;
  icon: React.ComponentType<{ className?: string }>;
  /** Roles allowed to see this item. `undefined` = everyone. */
  allowed?: Role[];
};

type NavSection = {
  heading: string;
  items: NavItem[];
};

// The four analytics pages share one filter lens carried in the URL query.
const ANALYTICS_ROUTES = new Set(["/dashboard", "/heatmap", "/reports", "/trends"]);

const SECTIONS: NavSection[] = [
  {
    heading: "Workspace",
    items: [
      { label: "Dashboard", href: "/dashboard", icon: LayoutDashboard },
      { label: "Tickets",   href: "/tickets",   icon: Inbox },
      { label: "Incidents", href: "/incidents", icon: AlertOctagon },
      { label: "Heatmap",   href: "/heatmap",   icon: Flame },
      { label: "Reports",   href: "/reports",   icon: BarChart3,
        allowed: ["supervisor", "compliance", "admin"] },
      { label: "Trends",    href: "/trends",    icon: TrendingUp,
        allowed: ["supervisor", "compliance", "admin"] },
      { label: "Walk-in",   href: "/walk-in/new", icon: PenLine,
        allowed: ["agent", "supervisor", "compliance"] },
      { label: "Mock channels", href: "/mock", icon: Beaker,
        allowed: ["agent", "supervisor", "compliance", "admin"] },
    ],
  },
  {
    heading: "Compliance",
    items: [
      // Role lists mirror the gateway gates exactly so no visible link 404s/403s:
      //   erasure, io-reviews, rbi-cms, audit → RequireRole(compliance) (compliance only)
      //   four-eyes (handleListFourEyes) → supervisor or compliance
      // admin is NOT a superuser in the backend (HasAnyRole is exact-match), so it
      // is intentionally absent here — see /reports + /queues for admin-visible items.
      { label: "Erasure",        href: "/compliance/erasure",   icon: FileText,    allowed: ["compliance"] },
      { label: "4-eyes",         href: "/compliance/four-eyes", icon: UserCheck,   allowed: ["compliance", "supervisor"] },
      { label: "IO reviews",     href: "/compliance/io-reviews",icon: ListChecks,  allowed: ["compliance"] },
      { label: "RBI CMS",        href: "/compliance/rbi-cms",   icon: Landmark,    allowed: ["compliance"] },
      { label: "Audit chain",    href: "/compliance/audit",     icon: ShieldCheck, allowed: ["compliance"] },
      { label: "AI governance",  href: "/compliance/ai-governance", icon: Cpu,     allowed: ["compliance"] },
    ],
  },
  {
    heading: "Admin",
    items: [
      { label: "Queues",   href: "/queues",   icon: Users,    allowed: ["admin", "supervisor", "agent"] },
      { label: "Demo customers", href: "/customers", icon: UserPlus, allowed: ["admin"] },
      { label: "Staff & roles", href: "/users", icon: UserCog, allowed: ["admin"] },
      { label: "Auth activity", href: "/auth-activity", icon: Activity, allowed: ["admin", "supervisor"] },
      { label: "Settings", href: "/settings", icon: Settings, allowed: ["admin"] },
    ],
  },
];

const COLLAPSED_KEY = "samadhan:sidebar-collapsed";

export function Sidebar({
  roles,
  mobileOpen = false,
  onMobileClose,
}: {
  roles: Role[];
  mobileOpen?: boolean;
  onMobileClose?: () => void;
}) {
  const pathname = usePathname();
  const searchParams = useSearchParams();
  // Carry the analytics filter lens across the four analytics pages so the
  // global filter persists when navigating dashboard <-> trends <-> reports
  // <-> heatmap (the URL query string is the lens — see lib/analytics-filters).
  const carryQS = ANALYTICS_ROUTES.has(pathname) ? searchParams.toString() : "";
  const [collapsed, setCollapsed] = React.useState(false);

  React.useEffect(() => {
    try {
      setCollapsed(window.localStorage.getItem(COLLAPSED_KEY) === "1");
    } catch {
      // localStorage unavailable (private mode); default to expanded.
    }
  }, []);

  const toggle = React.useCallback(() => {
    setCollapsed((prev) => {
      const next = !prev;
      try {
        window.localStorage.setItem(COLLAPSED_KEY, next ? "1" : "0");
      } catch {
        // ignore
      }
      return next;
    });
  }, []);

  const visibleSections = SECTIONS.map((s) => ({
    ...s,
    items: s.items.filter(
      (i) => !i.allowed || i.allowed.some((r) => roles.includes(r)),
    ),
  })).filter((s) => s.items.length > 0);

  return (
    <TooltipProvider delayDuration={150}>
      {/* Mobile backdrop — clicking it closes the drawer. */}
      {mobileOpen ? (
        <button
          type="button"
          aria-label="Close navigation"
          onClick={onMobileClose}
          className="fixed inset-0 z-40 bg-background/70 backdrop-blur-sm lg:hidden"
        />
      ) : null}
      <aside
        className={cn(
          "flex h-screen shrink-0 flex-col border-r border-border bg-surface-subtle transition-[width,transform] duration-200 print:hidden",
          // Desktop: sticky at viewport top, width-toggled by collapsed.
          // (lg:sticky overrides the mobile `fixed` at lg+; no lg:static — it
          // would collide with lg:sticky under tailwind-merge and win, leaving
          // the sidebar in normal flow so it scrolls away with the page.)
          "lg:sticky lg:top-0",
          collapsed ? "lg:w-[64px]" : "lg:w-[240px]",
          // Mobile: fixed off-canvas drawer at full nav width, slid in/out.
          "fixed inset-y-0 left-0 z-50 w-[260px]",
          mobileOpen ? "translate-x-0" : "-translate-x-full lg:translate-x-0",
        )}
      >
        <div
          className={cn(
            "flex h-14 items-center gap-2 border-b border-border px-3",
            collapsed && "lg:justify-center lg:px-0",
          )}
        >
          <Link href="/dashboard" className="flex items-center gap-2">
            <Logomark className="h-7 w-7" />
            {(!collapsed || mobileOpen) && <Wordmark className="text-base" />}
          </Link>
          {/* Close button on mobile only. */}
          <button
            type="button"
            onClick={onMobileClose}
            aria-label="Close navigation"
            className="ml-auto rounded-md p-1 text-muted-foreground hover:bg-muted hover:text-foreground lg:hidden"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <nav className="flex-1 overflow-y-auto px-2 py-3">
          {visibleSections.map((section) => (
            <div key={section.heading} className="mb-4 last:mb-0">
              <div
                className={cn(
                  "px-2 pb-1 text-2xs font-semibold uppercase tracking-wider text-muted-foreground",
                  // Hide the heading on desktop when collapsed; always show
                  // in the mobile drawer (which is always full-width).
                  collapsed && "lg:hidden",
                )}
              >
                {section.heading}
              </div>
              <ul className="flex flex-col gap-0.5">
                {section.items.map((item) => (
                  <NavLink
                    key={item.href}
                    item={item}
                    active={isActive(pathname, item.href)}
                    collapsed={collapsed}
                    hrefOverride={
                      carryQS && ANALYTICS_ROUTES.has(item.href)
                        ? `${item.href}?${carryQS}`
                        : undefined
                    }
                  />
                ))}
              </ul>
            </div>
          ))}
        </nav>

        <button
          type="button"
          onClick={toggle}
          aria-label={collapsed ? "Expand sidebar" : "Collapse sidebar"}
          className={cn(
            // Desktop-only toggle; the mobile drawer has its own X button.
            "mx-2 mb-3 hidden h-9 items-center gap-2 rounded-md px-2 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground lg:flex",
            collapsed ? "justify-center" : "justify-start",
          )}
        >
          {collapsed ? (
            <ChevronsRight className="h-4 w-4" />
          ) : (
            <>
              <ChevronsLeft className="h-4 w-4" />
              <span>Collapse</span>
            </>
          )}
        </button>
      </aside>
    </TooltipProvider>
  );
}

function NavLink({
  item,
  active,
  collapsed,
  hrefOverride,
}: {
  item: NavItem;
  active: boolean;
  collapsed: boolean;
  hrefOverride?: string;
}) {
  const Icon = item.icon;
  const link = (
    <Link
      href={hrefOverride ?? item.href}
      className={cn(
        "flex h-9 items-center gap-2.5 rounded-md px-2 text-sm transition-colors",
        active
          ? "bg-secondary font-medium text-foreground"
          : "text-muted-foreground hover:bg-muted hover:text-foreground",
        // On desktop only, collapse to icon-only.
        collapsed && "lg:justify-center lg:px-0",
      )}
    >
      <Icon className="h-4 w-4 shrink-0" />
      <span className={cn("truncate", collapsed && "lg:hidden")}>
        {item.label}
      </span>
    </Link>
  );
  if (!collapsed) {
    return <li>{link}</li>;
  }
  return (
    <li>
      <Tooltip>
        <TooltipTrigger asChild>{link}</TooltipTrigger>
        <TooltipContent side="right" className="hidden lg:block">
          {item.label}
        </TooltipContent>
      </Tooltip>
    </li>
  );
}

function isActive(pathname: string | null, href: string): boolean {
  if (!pathname) return false;
  if (href === "/dashboard") return pathname === "/dashboard";
  return pathname === href || pathname.startsWith(href + "/");
}
