"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Loader2, NotebookPen, Send, ShieldCheck, StickyNote } from "lucide-react";
import { toast } from "sonner";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import type { TicketDetail } from "@/lib/api";

import {
  addNoteWithToast,
  changeStatusWithToast,
  requestFourEyesWithToast,
  sendManualReplyWithToast,
} from "./actions";

const FOUR_EYES_ACTIONS = [
  { value: "large_refund", label: "Large refund (> ₹50k)" },
  { value: "close_without_reply", label: "Close without reply" },
  { value: "manual_merge_override", label: "Override AI merge" },
  { value: "audit_redaction_edit", label: "Audit-redaction edit" },
  { value: "class_b_auto_send_borderline", label: "Borderline auto-send" },
];

const STATUSES = [
  "triaged",
  "assigned",
  "in_review",
  "awaiting_customer",
  "awaiting_third_party",
  "escalated",
  "resolved",
  "closed",
];

// The manual agent workspace: change status, compose/edit a reply, and add
// internal notes. All three were missing — an agent could previously only
// send the AI draft verbatim with no way to edit, comment, or hand-manage
// the ticket.
export function TicketWorkspace({ ticket }: { ticket: TicketDetail }) {
  return (
    <div className="space-y-4">
      <StatusControl ticket={ticket} />
      <ReplyComposer ticket={ticket} />
      <FourEyesRequestCard ticket={ticket} />
      <NotesPanel ticket={ticket} />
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

function StatusControl({ ticket }: { ticket: TicketDetail }) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  const [target, setTarget] = useState("");

  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">Status</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-wrap items-center gap-2 pt-0">
        <span className="rounded-md bg-surface-muted px-2 py-1 text-xs font-medium capitalize">
          {ticket.status.replace(/_/g, " ")}
        </span>
        <span className="text-muted-foreground">→</span>
        <select
          value={target}
          onChange={(e) => setTarget(e.target.value)}
          className="rounded-md border border-input bg-background px-2 py-1 text-xs"
        >
          <option value="">Change to…</option>
          {STATUSES.filter((s) => s !== ticket.status).map((s) => (
            <option key={s} value={s}>
              {s.replace(/_/g, " ")}
            </option>
          ))}
        </select>
        <button
          type="button"
          disabled={!target || pending}
          onClick={() =>
            startTransition(async () => {
              const res = await changeStatusWithToast(ticket.id, target);
              if (res.ok) {
                toast.success(res.message);
                setTarget("");
                router.refresh();
              } else {
                toast.error(res.message);
              }
            })
          }
          className="inline-flex items-center gap-1.5 rounded-md border border-input bg-background px-2.5 py-1 text-xs font-medium hover:bg-surface-muted disabled:opacity-60"
        >
          {pending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <NotebookPen className="h-3.5 w-3.5" />}
          Apply
        </button>
      </CardContent>
    </Card>
  );
}

function ReplyComposer({ ticket }: { ticket: TicketDetail }) {
  const router = useRouter();
  const draft = ticket.latest_draft;
  const [body, setBody] = useState(draft?.body ?? "");
  const [markFinal, setMarkFinal] = useState(true);
  const [pending, startTransition] = useTransition();

  const editedFromDraft = Boolean(draft && body.trim() !== (draft.body ?? "").trim());

  return (
    <Card>
      <CardHeader className="pb-2">
        <div className="flex items-center justify-between gap-2">
          <CardTitle className="text-sm">Reply to customer</CardTitle>
          {draft ? (
            <button
              type="button"
              onClick={() => setBody(draft.body ?? "")}
              className="text-2xs text-primary hover:underline"
            >
              Reset to AI draft
            </button>
          ) : null}
        </div>
        <p className="mt-0.5 text-2xs text-muted-foreground">
          {draft
            ? `Prefilled from the AI draft (${draft.channel} · ${draft.language}). Edit freely or write your own.`
            : "Write a reply. It will be sent on the customer's channel."}
        </p>
      </CardHeader>
      <CardContent className="space-y-3 pt-0">
        <textarea
          value={body}
          onChange={(e) => setBody(e.target.value)}
          rows={6}
          placeholder="Type your reply to the customer…"
          className="w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-ring"
        />
        <div className="flex flex-wrap items-center justify-between gap-3">
          <label className="inline-flex items-center gap-2 text-xs text-muted-foreground">
            <input
              type="checkbox"
              checked={markFinal}
              onChange={(e) => setMarkFinal(e.target.checked)}
              className="h-3.5 w-3.5"
            />
            Mark final (resolve ticket on send)
          </label>
          <button
            type="button"
            disabled={!body.trim() || pending}
            onClick={() =>
              startTransition(async () => {
                const res = await sendManualReplyWithToast(ticket.id, body, {
                  markFinal,
                  baseDraftID: editedFromDraft && draft ? draft.id : undefined,
                });
                if (res.ok) {
                  toast.success(res.message);
                  router.refresh();
                } else {
                  toast.error(res.message);
                }
              })
            }
            className={cn(
              "inline-flex items-center gap-2 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground hover:opacity-90 disabled:opacity-60",
            )}
          >
            {pending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Send className="h-3.5 w-3.5" />}
            {editedFromDraft ? "Send edited reply" : "Send reply"}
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
