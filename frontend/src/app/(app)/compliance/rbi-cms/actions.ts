// Server Actions for the RBI CMS submissions page.

"use server";

import { revalidatePath } from "next/cache";

import { syncRBICMS } from "@/lib/api";

export type SyncResult =
  | { ok: true; status: string }
  | { ok: false; message: string };

export async function syncRBICMSAction(submissionID: string): Promise<SyncResult> {
  try {
    const res = await syncRBICMS(submissionID);
    revalidatePath("/compliance/rbi-cms");
    return { ok: true, status: res.status };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Sync failed" };
  }
}
