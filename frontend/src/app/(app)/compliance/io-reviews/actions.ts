"use server";

import { revalidatePath } from "next/cache";

import { decideIOReview } from "@/lib/api";

export type IODecisionResult = { ok: true; message: string } | { ok: false; message: string };

export async function decideIOReviewAction(
  reviewID: string,
  decision: "upheld" | "reversed" | "partially_reversed",
  rationale: string,
  notifyCustomer: boolean,
): Promise<IODecisionResult> {
  try {
    await decideIOReview(reviewID, decision, { rationale, notifyCustomer });
    revalidatePath("/compliance/io-reviews");
    return { ok: true, message: `Recorded: ${decision.replace(/_/g, " ")}` };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Decision failed" };
  }
}
