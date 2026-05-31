"use client";

import * as React from "react";
import Link from "next/link";
import { CheckCircle2, ChevronRight, ExternalLink, XCircle } from "lucide-react";

import { cn } from "@/lib/utils";

import type { MockResult } from "./actions";

// Shared input field — same look used on the walk-in form so /mock blends
// in. Hint text is optional and lives below the input.
export function Field({
  label,
  hint,
  value,
  onChange,
  type = "text",
  autoFocus,
  placeholder,
}: {
  label: string;
  hint?: string;
  value: string;
  onChange: (v: string) => void;
  type?: string;
  autoFocus?: boolean;
  placeholder?: string;
}) {
  return (
    <div className="space-y-1">
      <label className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
        {label}
      </label>
      <input
        type={type}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        autoFocus={autoFocus}
        placeholder={placeholder}
        className="w-full rounded-md border border-input bg-background px-3 py-1.5 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring"
      />
      {hint ? <p className="text-2xs text-muted-foreground">{hint}</p> : null}
    </div>
  );
}

export function Textarea({
  label,
  value,
  onChange,
  rows = 5,
  placeholder,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  rows?: number;
  placeholder?: string;
}) {
  return (
    <div className="space-y-1">
      <label className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
        {label}
      </label>
      <textarea
        value={value}
        onChange={(e) => onChange(e.target.value)}
        rows={rows}
        placeholder={placeholder}
        className="w-full rounded-md border border-input bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring"
      />
    </div>
  );
}

// PresetPicker: pill-row of canned scenarios. Clicking one fires the
// supplied apply callback which rehydrates the form.
export function PresetPicker<T>({
  presets,
  onPick,
}: {
  presets: { id: string; label: string; tone?: "neutral" | "warn" | "danger"; payload: T }[];
  onPick: (payload: T) => void;
}) {
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <span className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
        Presets:
      </span>
      {presets.map((p) => (
        <button
          key={p.id}
          type="button"
          onClick={() => onPick(p.payload)}
          className={cn(
            "rounded-full border border-input px-2.5 py-0.5 text-2xs font-medium transition-colors hover:bg-surface-muted",
            p.tone === "warn" &&
              "border-amber-500/40 bg-amber-500/10 text-amber-700 hover:bg-amber-500/20",
            p.tone === "danger" &&
              "border-rose-500/40 bg-rose-500/10 text-rose-700 hover:bg-rose-500/20",
            (!p.tone || p.tone === "neutral") && "text-foreground",
          )}
        >
          {p.label}
        </button>
      ))}
    </div>
  );
}

// ResultBanner — renders inline below the form after each POST.
export function ResultBanner({ result }: { result: MockResult | null }) {
  const [open, setOpen] = React.useState(false);
  if (!result) return null;

  if (result.ok) {
    return (
      <div className="space-y-2 rounded-md border border-emerald-500/40 bg-emerald-500/5 p-3 text-xs">
        <div className="flex items-start gap-2">
          <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600" />
          <div className="flex-1 space-y-0.5">
            <p className="font-medium text-emerald-700">
              {result.status} · {result.channel} accepted
            </p>
            <p className="text-2xs text-muted-foreground">
              message_id:{" "}
              <code className="rounded bg-background px-1 py-0.5">
                {result.messageId}
              </code>
            </p>
            <p className="text-2xs text-muted-foreground">{result.hint}</p>
          </div>
          <Link
            href="/tickets"
            className="inline-flex items-center gap-1 rounded-md border border-input bg-background px-2 py-1 text-2xs font-medium hover:bg-surface-muted"
          >
            Open /tickets
            <ExternalLink className="h-3 w-3" />
          </Link>
        </div>
        <AdapterPayload open={open} setOpen={setOpen} body={result.adapterBody} />
      </div>
    );
  }

  return (
    <div className="space-y-2 rounded-md border border-rose-500/40 bg-rose-500/5 p-3 text-xs">
      <div className="flex items-start gap-2">
        <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-rose-600" />
        <div className="flex-1 space-y-0.5">
          <p className="font-medium text-rose-700">
            {result.status > 0
              ? `${result.status} · ${result.channel} rejected`
              : `${result.channel} request failed`}
          </p>
          <p className="text-2xs text-muted-foreground">{result.message}</p>
        </div>
      </div>
      {result.adapterBody !== undefined ? (
        <AdapterPayload open={open} setOpen={setOpen} body={result.adapterBody} />
      ) : null}
    </div>
  );
}

function AdapterPayload({
  open,
  setOpen,
  body,
}: {
  open: boolean;
  setOpen: (v: boolean) => void;
  body: unknown;
}) {
  return (
    <div>
      <button
        type="button"
        onClick={() => setOpen(!open)}
        className="inline-flex items-center gap-1 text-2xs text-muted-foreground hover:text-foreground"
      >
        <ChevronRight
          className={cn("h-3 w-3 transition-transform", open && "rotate-90")}
        />
        Adapter response
      </button>
      {open ? (
        <pre className="mt-1 max-h-48 overflow-auto rounded-md border border-input bg-background p-2 text-2xs leading-snug text-foreground">
          {JSON.stringify(body, null, 2)}
        </pre>
      ) : null}
    </div>
  );
}
