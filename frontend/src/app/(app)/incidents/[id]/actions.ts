"use server";

import { revalidatePath } from "next/cache";

import {
  changeIncidentStatus,
  draftReplyWithAI,
  requestGroupCosign,
  resolveIncident,
  type ResolveIncidentResult,
} from "@/lib/api";

export type ResolveActionResult =
  | { ok: true; result: ResolveIncidentResult }
  | { ok: false; message: string };

export async function resolveIncidentAction(
  id: string,
  narrative: string,
): Promise<ResolveActionResult> {
  if (!narrative.trim()) {
    return { ok: false, message: "A resolution narrative is required" };
  }
  try {
    const result = await resolveIncident(id, narrative.trim());
    revalidatePath(`/incidents/${id}`);
    revalidatePath("/incidents");
    revalidatePath("/tickets");
    return { ok: true, result };
  } catch (e) {
    return {
      ok: false,
      message: e instanceof Error ? e.message : "Failed to resolve incident",
    };
  }
}

type ActionResult = { ok: true; message: string } | { ok: false; message: string };

// Self co-sign: raise + approve the bulk_group_reply gate in one step so the
// supervisor can unblock bulk-resolve in a single-user setting.
export async function authoriseCosignAction(id: string): Promise<ActionResult> {
  try {
    const res = await requestGroupCosign(id, true);
    revalidatePath(`/incidents/${id}`);
    return {
      ok: true,
      message: res.status === "approved" ? "Bulk send authorised" : "Co-sign requested",
    };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to co-sign" };
  }
}

export async function changeIncidentStatusAction(
  id: string,
  status: string,
): Promise<ActionResult> {
  try {
    await changeIncidentStatus(id, status);
    revalidatePath(`/incidents/${id}`);
    revalidatePath("/incidents");
    return { ok: true, message: `Status changed to ${status.replace(/_/g, " ")}` };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to change status" };
  }
}

// AI-draft a resolution narrative by reusing the per-ticket RAG drafter on a
// representative affected ticket; the operator edits it down to the shared
// root-cause narrative before sending.
// ponytail: reuses /tickets/{id}/draft-reply rather than a new incident drafter;
// it leaves a draft row on that ticket (unsent, harmless) and returns a full
// reply the operator trims. Add a dedicated endpoint only if this proves rough.
export async function draftNarrativeAction(
  ticketId: string,
): Promise<{ ok: true; body: string } | { ok: false; message: string }> {
  try {
    const draft = await draftReplyWithAI(ticketId);
    return { ok: true, body: draft.body };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "AI draft failed" };
  }
}
