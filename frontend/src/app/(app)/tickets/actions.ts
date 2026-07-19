"use server";

import { revalidatePath } from "next/cache";

import { bulkChangeStatus } from "@/lib/api";

export type BulkResult = { ok: true; message: string } | { ok: false; message: string };

export async function bulkStatusAction(
  ticketIds: string[],
  status: string,
): Promise<BulkResult> {
  if (ticketIds.length === 0) return { ok: false, message: "No tickets selected" };
  try {
    const res = await bulkChangeStatus(ticketIds, status);
    revalidatePath("/tickets");
    const label = status.replace(/_/g, " ");
    const parts = [`${res.updated.length} set to ${label}`];
    if (res.blocked.length) parts.push(`${res.blocked.length} blocked (4-eyes pending)`);
    if (res.failed.length) parts.push(`${res.failed.length} failed`);
    return { ok: true, message: parts.join(" · ") };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Bulk update failed" };
  }
}
