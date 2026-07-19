"use server";

import { submitPublicFeedback } from "@/lib/api";

export type FeedbackResult = { ok: true } | { ok: false; message: string };

export async function submitFeedbackAction(
  ref: string,
  phoneLast4: string,
  rating: number,
  comment: string,
): Promise<FeedbackResult> {
  try {
    await submitPublicFeedback(ref, phoneLast4, rating, comment || undefined);
    return { ok: true };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to submit feedback" };
  }
}
