"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Loader2, ShieldCheck, StickyNote } from "lucide-react";
import { toast } from "sonner";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import type { TicketDetail } from "@/lib/api";

import {
  addNoteWithToast,
  requestFourEyesWithToast,
} from "./actions";

const FOUR_EYES_ACTIONS = [
  { value: "large_refund", label: "Large refund (> ₹50k)" },
  { value: "close_without_reply", label: "Close without reply" },
  { value: "manual_merge_override", label: "Override AI merge" },
  { value: "audit_redaction_edit", label: "Audit-redaction edit" },
  { value: "class_b_auto_send_borderline", label: "Borderline auto-send" },
];

// The manual agent workspace: the compensation calculator, 4-eyes requests, and
// internal notes. Status change lives in the right-rail control panel
// (StatusControl); the reply surface lives in the Conversation tab.
export function TicketWorkspace({ ticket }: { ticket: TicketDetail }) {
  return (
    <div className="space-y-4">
      {ticket.four_eyes_pending ? (
        <div className="flex items-start gap-2 rounded-md border border-warning/40 bg-warning-soft px-3 py-2 text-xs text-warning">
          <ShieldCheck className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>
            Awaiting 4-eyes co-sign
            {ticket.four_eyes_pending_action
              ? ` for "${ticket.four_eyes_pending_action.replace(/_/g, " ")}"`
              : ""}
            . Resolving or marking a reply final is blocked until a
            supervisor approves or denies the request.
          </span>
        </div>
      ) : null}
      <CompensationCalculator ticket={ticket} />
      <FourEyesRequestCard ticket={ticket} />
      <NotesPanel ticket={ticket} />
    </div>
  );
}

// Compensation calculator (RB-IOS / RBI TAT framework). ponytail: pure
// client-side calc that records the breakdown as an audited internal note —
// no money movement, no structured compensation record (MVP). Upgrade path:
// a backend endpoint writing an ops_action + initiating the actual refund.
function CompensationCalculator({ ticket }: { ticket: TicketDetail }) {
  const router = useRouter();
  const [amount, setAmount] = useState("");
  const [days, setDays] = useState("");
  const [harassment, setHarassment] = useState("");
  const [pending, startTransition] = useTransition();

  const refund = Math.min(Number(amount) || 0, 2_000_000); // ₹20L actual-loss ceiling
  const penalty = (Number(days) || 0) * 100; // RBI ₹100/day delay
  const harass = Math.min(Number(harassment) || 0, 100_000); // ₹1L time/harassment ceiling
  const total = refund + penalty + harass;
  const inr = (n: number) => `₹${n.toLocaleString("en-IN")}`;

  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">Compensation calculator</CardTitle>
        <p className="mt-0.5 text-2xs text-muted-foreground">
          Refund + ₹100/day delay penalty, capped at ₹20L actual loss and ₹1L
          for time/harassment (RB-IOS award ceilings).
        </p>
      </CardHeader>
      <CardContent className="space-y-2 pt-0">
        <div className="flex flex-wrap gap-2">
          <input
            type="number"
            value={amount}
            onChange={(e) => setAmount(e.target.value)}
            placeholder="Disputed amount ₹"
            className="w-36 rounded-md border border-input bg-background px-2 py-1 text-xs"
          />
          <input
            type="number"
            value={days}
            onChange={(e) => setDays(e.target.value)}
            placeholder="Days delayed"
            className="w-28 rounded-md border border-input bg-background px-2 py-1 text-xs"
          />
          <input
            type="number"
            value={harassment}
            onChange={(e) => setHarassment(e.target.value)}
            placeholder="Harassment ₹ (opt)"
            className="w-36 rounded-md border border-input bg-background px-2 py-1 text-xs"
          />
        </div>
        <div className="rounded-md bg-surface-muted/60 p-2 text-xs">
          <Row label="Refund (≤ ₹20L)" value={inr(refund)} />
          <Row label="Delay penalty (₹100/day)" value={inr(penalty)} />
          <Row label="Harassment (≤ ₹1L)" value={inr(harass)} />
          <div className="mt-1 flex justify-between border-t border-border pt-1 font-medium text-foreground">
            <span>Total compensation</span>
            <span className="font-mono">{inr(total)}</span>
          </div>
        </div>
        <div className="flex justify-end">
          <button
            type="button"
            disabled={pending || total <= 0}
            onClick={() =>
              startTransition(async () => {
                const note =
                  `Compensation computed (RBI): refund ${inr(refund)} + delay penalty ${inr(penalty)} ` +
                  `(${Number(days) || 0} days × ₹100) + harassment ${inr(harass)} = total ${inr(total)}.`;
                const res = await addNoteWithToast(ticket.id, note);
                if (res.ok) {
                  toast.success("Compensation recorded as internal note");
                  router.refresh();
                } else {
                  toast.error(res.message);
                }
              })
            }
            className="inline-flex items-center gap-1.5 rounded-md border border-input bg-background px-2.5 py-1 text-xs font-medium hover:bg-surface-muted disabled:opacity-60"
          >
            Record as internal note
          </button>
        </div>
      </CardContent>
    </Card>
  );
}

function Row({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex justify-between">
      <span className="text-muted-foreground">{label}</span>
      <span className="font-mono">{value}</span>
    </div>
  );
}

// FourEyesRequestCard — the MAKER side of maker-checker. Raises a co-sign
// request that a supervisor/compliance approves at /compliance/four-eyes.
function FourEyesRequestCard({ ticket }: { ticket: TicketDetail }) {
  const router = useRouter();
  const [action, setAction] = useState(FOUR_EYES_ACTIONS[0].value);
  const [detail, setDetail] = useState("");
  const [amount, setAmount] = useState("");
  const [pending, startTransition] = useTransition();

  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">Request 4-eyes approval</CardTitle>
        <p className="mt-0.5 text-2xs text-muted-foreground">
          Privileged actions need a second approver. Raises a request for a
          supervisor/compliance to co-sign.
        </p>
      </CardHeader>
      <CardContent className="space-y-2 pt-0">
        <div className="flex flex-wrap gap-2">
          <select
            value={action}
            onChange={(e) => setAction(e.target.value)}
            className="rounded-md border border-input bg-background px-2 py-1 text-xs"
          >
            {FOUR_EYES_ACTIONS.map((a) => (
              <option key={a.value} value={a.value}>
                {a.label}
              </option>
            ))}
          </select>
          {action === "large_refund" ? (
            <input
              type="number"
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
              placeholder="Amount ₹"
              className="w-28 rounded-md border border-input bg-background px-2 py-1 text-xs"
            />
          ) : null}
        </div>
        <input
          value={detail}
          onChange={(e) => setDetail(e.target.value)}
          placeholder="Reason / detail for the approver"
          className="w-full rounded-md border border-input bg-background px-3 py-1.5 text-sm focus:outline-none focus:ring-2 focus:ring-ring"
        />
        <div className="flex justify-end">
          <button
            type="button"
            disabled={pending}
            onClick={() =>
              startTransition(async () => {
                const res = await requestFourEyesWithToast(
                  ticket.id,
                  action,
                  detail,
                  amount ? Number(amount) : undefined,
                );
                if (res.ok) {
                  toast.success(res.message);
                  setDetail("");
                  setAmount("");
                  router.refresh();
                } else {
                  toast.error(res.message);
                }
              })
            }
            className="inline-flex items-center gap-1.5 rounded-md border border-input bg-background px-2.5 py-1 text-xs font-medium hover:bg-surface-muted disabled:opacity-60"
          >
            {pending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <ShieldCheck className="h-3.5 w-3.5" />}
            Request approval
          </button>
        </div>
      </CardContent>
    </Card>
  );
}

function NotesPanel({ ticket }: { ticket: TicketDetail }) {
  const router = useRouter();
  const [note, setNote] = useState("");
  const [pending, startTransition] = useTransition();

  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="flex items-center gap-1.5 text-sm">
          <StickyNote className="h-3.5 w-3.5" />
          Internal notes · {ticket.notes.length}
        </CardTitle>
        <p className="mt-0.5 text-2xs text-muted-foreground">
          Agent-only. Never sent to the customer.
        </p>
      </CardHeader>
      <CardContent className="space-y-3 pt-0">
        {ticket.notes.length > 0 ? (
          <ul className="space-y-2">
            {ticket.notes.map((n) => (
              <li
                key={n.id}
                className="rounded-md border border-border bg-surface-muted/40 p-2 text-xs"
              >
                <div className="mb-1 flex items-center gap-2 text-2xs uppercase tracking-wider text-muted-foreground">
                  <span>{n.author_role ?? "staff"}</span>
                  <span className="ml-auto normal-case">
                    {new Date(n.created_at).toLocaleString()}
                  </span>
                </div>
                <p className="whitespace-pre-wrap text-foreground">{n.body}</p>
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-2xs text-muted-foreground">No notes yet.</p>
        )}
        <div className="flex items-end gap-2">
          <textarea
            value={note}
            onChange={(e) => setNote(e.target.value)}
            rows={2}
            placeholder="Add an internal note…"
            className="w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-ring"
          />
          <button
            type="button"
            disabled={!note.trim() || pending}
            onClick={() =>
              startTransition(async () => {
                const res = await addNoteWithToast(ticket.id, note);
                if (res.ok) {
                  toast.success(res.message);
                  setNote("");
                  router.refresh();
                } else {
                  toast.error(res.message);
                }
              })
            }
            className="inline-flex shrink-0 items-center gap-1.5 rounded-md border border-input bg-background px-2.5 py-1.5 text-xs font-medium hover:bg-surface-muted disabled:opacity-60"
          >
            {pending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
            Add
          </button>
        </div>
      </CardContent>
    </Card>
  );
}
