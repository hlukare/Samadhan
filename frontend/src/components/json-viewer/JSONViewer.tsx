"use client";

// Minimal collapsible JSON viewer. M15.
//
// Renders an object / array with one-line summaries for nested values and a
// click-to-expand affordance. Strings/numbers/booleans render inline so the
// agent-trace tree reads like a folded code block rather than a huge JSON
// dump. Zero deps — no react-json-view, no syntax highlighter — to keep the
// frontend bundle lean.

import { ChevronDown, ChevronRight } from "lucide-react";
import { useState } from "react";

import { cn } from "@/lib/utils";

type Json = string | number | boolean | null | Json[] | { [k: string]: Json };

export function JSONViewer({
  value,
  initiallyExpanded = false,
  className,
}: {
  value: unknown;
  initiallyExpanded?: boolean;
  className?: string;
}) {
  return (
    <div className={cn("font-mono text-xs text-foreground", className)}>
      <Node value={value as Json} keyName={null} depth={0} initiallyExpanded={initiallyExpanded} />
    </div>
  );
}

function Node({
  keyName,
  value,
  depth,
  initiallyExpanded,
}: {
  keyName: string | null;
  value: Json;
  depth: number;
  initiallyExpanded: boolean;
}) {
  if (value === null) return <Leaf keyName={keyName} render="null" tone="muted" />;
  const t = typeof value;
  if (t === "string") return <Leaf keyName={keyName} render={`"${value as string}"`} tone="string" />;
  if (t === "number" || t === "boolean") return <Leaf keyName={keyName} render={String(value)} tone="primitive" />;
  if (Array.isArray(value)) {
    return <Collapsible keyName={keyName} value={value} depth={depth} initiallyExpanded={initiallyExpanded || depth === 0} />;
  }
  if (t === "object") {
    return (
      <Collapsible
        keyName={keyName}
        value={value as { [k: string]: Json }}
        depth={depth}
        initiallyExpanded={initiallyExpanded || depth === 0}
      />
    );
  }
  return <Leaf keyName={keyName} render={String(value)} tone="muted" />;
}

function Leaf({
  keyName,
  render,
  tone,
}: {
  keyName: string | null;
  render: string;
  tone: "string" | "primitive" | "muted";
}) {
  const toneCls =
    tone === "string"
      ? "text-success"
      : tone === "primitive"
        ? "text-primary"
        : "text-muted-foreground";
  return (
    <div className="flex flex-wrap items-baseline gap-1.5 py-0.5">
      {keyName !== null ? (
        <span className="text-muted-foreground">{keyName}:</span>
      ) : null}
      <span className={toneCls}>{render}</span>
    </div>
  );
}

function Collapsible({
  keyName,
  value,
  depth,
  initiallyExpanded,
}: {
  keyName: string | null;
  value: Json[] | { [k: string]: Json };
  depth: number;
  initiallyExpanded: boolean;
}) {
  const [open, setOpen] = useState(initiallyExpanded);
  const isArray = Array.isArray(value);
  const entries = isArray
    ? value.map((v, i) => [String(i), v] as const)
    : Object.entries(value);
  const count = entries.length;
  const summary = isArray ? `[${count}]` : `{${count}}`;

  return (
    <div className={cn(depth > 0 && "ml-4 border-l border-border/60 pl-3")}>
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        className="inline-flex items-center gap-1 py-0.5 text-left hover:text-primary"
      >
        {open ? (
          <ChevronDown className="h-3 w-3 shrink-0" />
        ) : (
          <ChevronRight className="h-3 w-3 shrink-0" />
        )}
        {keyName !== null ? (
          <span className="text-muted-foreground">{keyName}:</span>
        ) : null}
        <span className="text-muted-foreground/70">{summary}</span>
      </button>
      {open ? (
        <div>
          {entries.map(([k, v]) => (
            <Node
              key={k}
              keyName={isArray ? null : k}
              value={v}
              depth={depth + 1}
              initiallyExpanded={false}
            />
          ))}
        </div>
      ) : null}
    </div>
  );
}
