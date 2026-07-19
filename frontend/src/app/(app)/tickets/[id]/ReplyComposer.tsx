"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Loader2, Send, Sparkles } from "lucide-react";
import { toast } from "sonner";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import type { ReplyTemplate, TicketDetail } from "@/lib/api";

import {
  draftReplyWithAIAction,
  listReplyTemplatesAction,
  sendManualReplyWithToast,
} from "./actions";

// The agent's reply surface — lives in the Conversation tab, directly under the
// message thread, so an agent reads the customer's history and replies in the
// same place. Prefills from the AI draft (editable) or starts blank, supports
// resolution templates, and "mark final" (resolve-on-send) gated by 4-eyes.
export function ReplyComposer({ ticket }: { ticket: TicketDetail }) {
  const router = useRouter();
  const draft = ticket.latest_draft;
  const [body, setBody] = useState(draft?.body ?? "");
  // Default OFF: sending a reply should not silently resolve the ticket. The
  // agent opts in to "mark final" explicitly (matches the AI send-draft path).
  const [markFinal, setMarkFinal] = useState(false);
  const [pending, startTransition] = useTransition();

  const editedFromDraft = Boolean(draft && body.trim() !== (draft.body ?? "").trim());
  // Maker-checker: marking final resolves the ticket — block while a co-sign
  // is pending. A non-final reply can still be sent.
  const blockFinal = ticket.four_eyes_pending;
  // Resolution template library — lazy-loaded the first time the picker opens.
  const [templates, setTemplates] = useState<ReplyTemplate[] | null>(null);
  const [tplLoading, startTpl] = useTransition();
  // On-demand AI draft (separate from the post-triage auto-draft `draft`).
  const [aiDrafting, startAIDraft] = useTransition();

  // instruction set → AI writes the reply for that resolution-template intent;
  // omitted → generic grounded draft (the "Draft with AI" button).
  const draftWithAI = (instruction?: string) =>
    startAIDraft(async () => {
      const res = await draftReplyWithAIAction(ticket.id, instruction);
      if (res.ok) {
        setBody(res.body);
        toast.success("AI draft ready — review and edit before sending");
      } else {
        toast.error(res.message);
      }
    });

  return (
    <Card>
      <CardHeader className="pb-2">
        <div className="flex items-center justify-between gap-2">
          <CardTitle className="text-sm">Reply to customer</CardTitle>
          <div className="flex items-center gap-3">
            {draft ? (
              <button
                type="button"
                onClick={() => setBody(draft.body ?? "")}
                className="text-2xs text-primary hover:underline"
              >
                Reset to AI draft
              </button>
            ) : null}
            <button
              type="button"
              onClick={() => draftWithAI()}
              disabled={aiDrafting}
              className="inline-flex items-center gap-1 text-2xs font-medium text-primary hover:underline disabled:opacity-60"
            >
              {aiDrafting ? (
                <Loader2 className="h-3 w-3 animate-spin" />
              ) : (
                <Sparkles className="h-3 w-3" />
              )}
              {aiDrafting ? "Drafting…" : "Draft with AI"}
            </button>
          </div>
        </div>
        <p className="mt-0.5 text-2xs text-muted-foreground">
          {draft
            ? `Prefilled from the AI draft (${draft.channel} · ${draft.language}). Edit freely or write your own.`
            : "Write a reply, pick a template for AI to draft, or let the AI draft a grounded response — then edit before sending."}
        </p>
      </CardHeader>
      <CardContent className="space-y-3 pt-0">
        <select
          defaultValue=""
          onFocus={() => {
            if (templates === null)
              startTpl(async () =>
                setTemplates(await listReplyTemplatesAction(ticket.category ?? undefined)),
              );
          }}
          onChange={(e) => {
            const t = templates?.find((x) => x.id === e.target.value);
            // Use the template as an intent: AI writes a personalised reply for
            // it, grounded in the ticket — not a static macro insert.
            if (t) draftWithAI(`${t.title}. ${t.body}`);
            e.currentTarget.selectedIndex = 0;
          }}
          disabled={aiDrafting}
          className="w-full rounded-md border border-input bg-background px-2 py-1.5 text-xs text-muted-foreground disabled:opacity-60"
          aria-label="Generate a reply from a resolution template"
        >
          <option value="">
            {tplLoading
              ? "Loading templates…"
              : aiDrafting
                ? "Generating…"
                : "Generate a reply from a template…"}
          </option>
          {(templates ?? []).map((t) => (
            <option key={t.id} value={t.id}>
              {t.title}
              {t.category ? ` · ${t.category.replace(/_/g, " ")}` : ""}
            </option>
          ))}
        </select>
        <textarea
          value={body}
          onChange={(e) => setBody(e.target.value)}
          rows={6}
          placeholder="Type your reply to the customer…"
          className="w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-ring"
        />
        <div className="flex flex-wrap items-center justify-between gap-3">
          <label
            className={cn(
              "inline-flex items-center gap-2 text-xs text-muted-foreground",
              blockFinal && "opacity-50",
            )}
          >
            <input
              type="checkbox"
              checked={markFinal && !blockFinal}
              disabled={blockFinal}
              onChange={(e) => setMarkFinal(e.target.checked)}
              className="h-3.5 w-3.5"
            />
            {blockFinal
              ? "Mark final blocked — 4-eyes co-sign pending"
              : "Mark final (resolve ticket on send)"}
          </label>
          <button
            type="button"
            disabled={!body.trim() || pending}
            onClick={() =>
              startTransition(async () => {
                const res = await sendManualReplyWithToast(ticket.id, body, {
                  markFinal: markFinal && !blockFinal,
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
