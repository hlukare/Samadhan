"use server";

import { revalidatePath } from "next/cache";

import { resolveIncident, type ResolveIncidentResult } from "@/lib/api";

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
