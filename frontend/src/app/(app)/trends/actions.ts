"use server";

import { revalidatePath } from "next/cache";

import { refreshRootCause } from "@/lib/api";

export type RefreshResult =
  | { ok: true; message: string }
  | { ok: false; message: string };

export async function refreshRootCauseAction(days: number): Promise<RefreshResult> {
  try {
    const r = await refreshRootCause(days);
    revalidatePath("/trends");
    return {
      ok: true,
      message: `Narratives refreshed · ${r.generated} generated · ${r.skipped} skipped · ${r.failed} failed`,
    };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Refresh failed" };
  }
}
