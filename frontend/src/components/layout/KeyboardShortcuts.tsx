"use client";

// Global keyboard shortcuts. M17.
//
//   g d   -> /dashboard
//   g t   -> /tickets
//   g i   -> /incidents
//   g c   -> /compliance
//   ?     -> open shortcuts cheatsheet
//   esc   -> close help dialog
//
// `g` is a "leader" key — pressing it alone arms the binding for the
// next ~1.2s, and the next letter routes. This mirrors the Linear /
// GitHub / Vim-style of two-key sequences without colliding with the
// existing cmd+K palette listener (which lives in CommandPalette.tsx).

import * as React from "react";
import { useRouter } from "next/navigation";

import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

const LEADER_TIMEOUT_MS = 1200;

type GoBinding = { key: string; href: string; label: string };

const GO_BINDINGS: GoBinding[] = [
  { key: "d", href: "/dashboard",  label: "Dashboard" },
  { key: "t", href: "/tickets",    label: "Tickets" },
  { key: "i", href: "/incidents",  label: "Incidents" },
  { key: "c", href: "/compliance", label: "Compliance" },
];

export function KeyboardShortcuts() {
  const router = useRouter();
  const [helpOpen, setHelpOpen] = React.useState(false);
  const armedRef = React.useRef(false);
  const timerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);

  const disarm = React.useCallback(() => {
    armedRef.current = false;
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  React.useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      // Never intercept when the user is typing into a form field.
      const t = e.target as HTMLElement | null;
      if (t && (
        t.tagName === "INPUT" ||
        t.tagName === "TEXTAREA" ||
        t.tagName === "SELECT" ||
        t.isContentEditable
      )) {
        return;
      }
      // Modifier keys belong to other shortcuts (cmd+K, browser controls, ...).
      if (e.metaKey || e.ctrlKey || e.altKey) return;

      // shift+/ is the "?" key on most layouts.
      if (e.key === "?") {
        e.preventDefault();
        disarm();
        setHelpOpen(true);
        return;
      }

      if (armedRef.current) {
        const binding = GO_BINDINGS.find((b) => b.key === e.key.toLowerCase());
        disarm();
        if (binding) {
          e.preventDefault();
          router.push(binding.href);
        }
        return;
      }

      if (e.key.toLowerCase() === "g") {
        e.preventDefault();
        armedRef.current = true;
        timerRef.current = setTimeout(disarm, LEADER_TIMEOUT_MS);
      }
    };
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
      disarm();
    };
  }, [router, disarm]);

  return (
    <Dialog open={helpOpen} onOpenChange={setHelpOpen}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>Keyboard shortcuts</DialogTitle>
        </DialogHeader>
        <div className="space-y-4 text-sm">
          <Section title="Navigate">
            <ShortcutRow keys={["g", "d"]} label="Go to dashboard" />
            <ShortcutRow keys={["g", "t"]} label="Go to tickets" />
            <ShortcutRow keys={["g", "i"]} label="Go to incidents" />
            <ShortcutRow keys={["g", "c"]} label="Go to compliance" />
          </Section>
          <Section title="Command">
            <ShortcutRow keys={["⌘", "K"]} label="Open command palette" />
            <ShortcutRow keys={["?"]} label="Show this help" />
            <ShortcutRow keys={["esc"]} label="Close any dialog" />
          </Section>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function Section({
  title,
  children,
}: {
  title: string;
  children: React.ReactNode;
}) {
  return (
    <section>
      <h3 className="mb-2 text-2xs font-semibold uppercase tracking-wider text-muted-foreground">
        {title}
      </h3>
      <ul className="space-y-1.5">{children}</ul>
    </section>
  );
}

function ShortcutRow({ keys, label }: { keys: string[]; label: string }) {
  return (
    <li className="flex items-center justify-between gap-2">
      <span className="text-foreground">{label}</span>
      <span className="flex items-center gap-1">
        {keys.map((k, i) => (
          <React.Fragment key={i}>
            <kbd className="rounded border border-border bg-surface-muted px-1.5 py-0.5 font-mono text-2xs text-foreground">
              {k}
            </kbd>
            {i < keys.length - 1 ? (
              <span className="text-muted-foreground">then</span>
            ) : null}
          </React.Fragment>
        ))}
      </span>
    </li>
  );
}
