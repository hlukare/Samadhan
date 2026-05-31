"use server";

import { revalidatePath } from "next/cache";

import { decideFourEyes } from "@/lib/api";

export type DecisionResult = { ok: true; message: string } | { ok: false; message: string };

export async function decideFourEyesAction(
  requestID: string,
  decision: "approve" | "deny",
  note?: string,
): Promise<DecisionResult> {
  try {
    await decideFourEyes(requestID, decision, note);
    revalidatePath("/compliance/four-eyes");
    return { ok: true, message: `Request ${decision === "approve" ? "approved" : "denied"}` };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Decision failed" };
  }
}
