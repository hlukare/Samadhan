// Server Actions invoked from the ticket detail page.

"use server";

import { revalidatePath } from "next/cache";

import {
  addTicketNote,
  changeTicketStatus,
  checkPlaybookStep,
  draftReplyWithAI,
  fetchReplyTemplates,
  generateAnnexure,
  reassignTicket,
  requestFourEyes,
  sendDraft,
  sendManualReply,
  submitToRBICMS,
  type ReplyTemplate,
} from "@/lib/api";

export type ActionResult =
  | { ok: true; message: string }
  | { ok: false; message: string };

// Resolution template library — lazy-loaded by the reply composer. Never
// throws; an empty list just means no templates / a fetch error.
export async function listReplyTemplatesAction(
  category?: string,
): Promise<ReplyTemplate[]> {
  try {
    return await fetchReplyTemplates(category);
  } catch {
    return [];
  }
}

// Manual agent workspace actions ------------------------------------------

export async function sendManualReplyWithToast(
  ticketId: string,
  body: string,
  opts: { markFinal?: boolean; baseDraftID?: string; channel?: string } = {},
): Promise<ActionResult> {
  if (!body.trim()) return { ok: false, message: "Reply body is required" };
  try {
    await sendManualReply(ticketId, body.trim(), opts);
    revalidatePath(`/tickets/${ticketId}`);
    return {
      ok: true,
      message: opts.markFinal ? "Reply sent · ticket resolved" : "Reply sent",
    };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to send reply" };
  }
}

// On-demand "Draft with AI" for the reply composer. Returns the drafted text
// for the client to drop into the textarea (never throws — the composer shows
// the message via toast and the agent can still type their own reply).
export type DraftResult =
  | { ok: true; body: string; subject: string | null }
  | { ok: false; message: string };

export async function draftReplyWithAIAction(
  ticketId: string,
  instruction?: string,
): Promise<DraftResult> {
  try {
    const draft = await draftReplyWithAI(ticketId, instruction);
    return { ok: true, body: draft.body, subject: draft.subject };
  } catch (e) {
    return {
      ok: false,
      message: e instanceof Error ? e.message : "Failed to draft with AI",
    };
  }
}

export async function checkPlaybookStepWithToast(
  ticketId: string,
  stepKey: string,
  done: boolean,
): Promise<ActionResult> {
  try {
    await checkPlaybookStep(ticketId, stepKey, done);
    revalidatePath(`/tickets/${ticketId}`);
    return { ok: true, message: done ? "Step marked done" : "Step reopened" };
  } catch (e) {
    return {
      ok: false,
      message: e instanceof Error ? e.message : "Failed to update step",
    };
  }
}

export async function addNoteWithToast(
  ticketId: string,
  body: string,
): Promise<ActionResult> {
  if (!body.trim()) return { ok: false, message: "Note body is required" };
  try {
    await addTicketNote(ticketId, body.trim());
    revalidatePath(`/tickets/${ticketId}`);
    return { ok: true, message: "Note added" };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to add note" };
  }
}

export async function changeStatusWithToast(
  ticketId: string,
  status: string,
  reason?: string,
): Promise<ActionResult> {
  try {
    await changeTicketStatus(ticketId, status, reason);
    revalidatePath(`/tickets/${ticketId}`);
    return { ok: true, message: `Status changed to ${status.replace(/_/g, " ")}` };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to change status" };
  }
}

export async function reassignTicketWithToast(
  ticketId: string,
  agentId: string,
  reason?: string,
): Promise<ActionResult> {
  if (!agentId) return { ok: false, message: "Pick an agent to reassign to" };
  try {
    await reassignTicket(ticketId, agentId, reason);
    revalidatePath(`/tickets/${ticketId}`);
    return { ok: true, message: "Ticket reassigned" };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to reassign" };
  }
}

export async function requestFourEyesWithToast(
  ticketId: string,
  actionType: string,
  detail: string,
  amount?: number,
): Promise<ActionResult> {
  try {
    await requestFourEyes(ticketId, actionType, detail, amount);
    revalidatePath(`/tickets/${ticketId}`);
    return { ok: true, message: "4-eyes approval requested — pending a checker" };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to request approval" };
  }
}

// Form-action variant used by `<form action={generateAnnexureAction}>` —
// kept for non-JS fallback; throws on failure so Next surfaces it.
export async function generateAnnexureAction(formData: FormData): Promise<void> {
  const ticketId = String(formData.get("ticket_id") ?? "");
  if (!ticketId) {
    throw new Error("ticket_id is required");
  }
  await generateAnnexure(ticketId);
  revalidatePath(`/tickets/${ticketId}`);
}

// RBI CMS two-way: submit the latest Annexure-A to the regulator. Form-action
// style (throws on failure so Next surfaces it), matching the generate button.
export async function submitToRBICMSFormAction(formData: FormData): Promise<void> {
  const ticketId = String(formData.get("ticket_id") ?? "");
  if (!ticketId) {
    throw new Error("ticket_id is required");
  }
  await submitToRBICMS(ticketId);
  revalidatePath(`/tickets/${ticketId}`);
}

// Client-friendly variant — never throws; returns a result the caller
// can hand to a toast. Used by the quick-action button (M17).
export async function generateAnnexureWithToast(
  ticketId: string,
): Promise<ActionResult> {
  if (!ticketId) {
    return { ok: false, message: "ticket_id is required" };
  }
  try {
    await generateAnnexure(ticketId);
    revalidatePath(`/tickets/${ticketId}`);
    return { ok: true, message: "Annexure-A generated and audit-chained" };
  } catch (e) {
    return {
      ok: false,
      message: e instanceof Error ? e.message : "Failed to generate Annexure-A",
    };
  }
}

// M18: HITL "Send draft" action. Forwards to the gateway which proxies to
// notification-dispatcher. Idempotent — repeat clicks return already_sent.
export async function sendDraftWithToast(
  ticketId: string,
  markFinal: boolean,
): Promise<ActionResult> {
  if (!ticketId) {
    return { ok: false, message: "ticket_id is required" };
  }
  try {
    const res = await sendDraft(ticketId, { markFinal });
    revalidatePath(`/tickets/${ticketId}`);
    if (res.already_sent) {
      return {
        ok: true,
        message: `Already sent · ${res.external_message_id ?? res.outbound_message_id}`,
      };
    }
    if (res.status === "failed") {
      return {
        ok: false,
        message: `Send failed · ${res.error_code ?? "adapter_error"}${
          res.error_message ? " · " + res.error_message : ""
        }`,
      };
    }
    return {
      ok: true,
      message: `Reply sent · ${res.external_message_id ?? res.outbound_message_id}`,
    };
  } catch (e) {
    return {
      ok: false,
      message: e instanceof Error ? e.message : "Failed to send reply",
    };
  }
}
