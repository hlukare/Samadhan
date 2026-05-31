"use server";

import { revalidatePath } from "next/cache";

import {
  submitWalkIn,
  uploadWalkInAttachment,
  type UploadAttachmentResponse,
  type WalkInRequest,
} from "@/lib/api";

export type WalkInActionResult =
  | { ok: true; message: string; channelMessageID: string }
  | { ok: false; message: string };

// Client-friendly variant — never throws. The page renders the toast from
// the returned result and resets the form.
export async function submitWalkInWithToast(
  req: WalkInRequest,
): Promise<WalkInActionResult> {
  if (!req.complaint_text?.trim()) {
    return { ok: false, message: "Complaint text is required" };
  }
  const { phone, email, account_number } = req.customer ?? {};
  if (!phone?.trim() && !email?.trim() && !account_number?.trim()) {
    return {
      ok: false,
      message: "At least one of phone / email / account number is required",
    };
  }
  try {
    const res = await submitWalkIn(req);
    revalidatePath("/tickets");
    return {
      ok: true,
      message: `Walk-in recorded · ${res.channel_message_id}`,
      channelMessageID: res.channel_message_id,
    };
  } catch (e) {
    return {
      ok: false,
      message: e instanceof Error ? e.message : "Failed to record walk-in",
    };
  }
}

export type UploadActionResult =
  | { ok: true; ref: UploadAttachmentResponse }
  | { ok: false; message: string };

// P1b — upload one staged attachment. Runs as a server action so the
// bearer token never reaches the browser. The client posts a FormData
// containing a single "file" entry; we re-marshal into a fetch to the
// gateway. Errors come back typed so the form can surface them.
export async function uploadAttachmentAction(
  formData: FormData,
): Promise<UploadActionResult> {
  const file = formData.get("file");
  if (!(file instanceof File)) {
    return { ok: false, message: "no file provided" };
  }
  try {
    const ref = await uploadWalkInAttachment(file);
    return { ok: true, ref };
  } catch (e) {
    return {
      ok: false,
      message: e instanceof Error ? e.message : "upload failed",
    };
  }
}
