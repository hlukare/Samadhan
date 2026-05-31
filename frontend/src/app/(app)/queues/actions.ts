// Server Actions for the queues / availability board.

"use server";

import { revalidatePath } from "next/cache";

import { claimNext, setPresence } from "@/lib/api";

export type ClaimResult =
  | { ok: true; ticketId: string; ticketNo: string }
  | { ok: false; message: string };

export async function claimNextAction(queueID: string): Promise<ClaimResult> {
  try {
    const res = await claimNext(queueID);
    revalidatePath("/queues");
    return { ok: true, ticketId: res.ticket_id, ticketNo: res.ticket_no };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to claim" };
  }
}

export type SimpleResult = { ok: true; message: string } | { ok: false; message: string };

export async function setPresenceAction(
  status: string,
  capacity?: number,
): Promise<SimpleResult> {
  try {
    await setPresence(status, capacity);
    revalidatePath("/queues");
    return { ok: true, message: `Presence set to ${status}` };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to set presence" };
  }
}
