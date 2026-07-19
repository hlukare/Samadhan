"use server";

import { revalidatePath } from "next/cache";

import {
  createDemoCustomer,
  updateDemoCustomer,
  deleteDemoCustomer,
  type DemoCustomerRequest,
} from "@/lib/api";

export type SaveResult =
  | { ok: true; message: string }
  | { ok: false; message: string };

// Shared client-side-friendly validation + call. Never throws; the manager
// renders a toast from the result. The gateway stays authoritative.
function validate(req: DemoCustomerRequest): string | null {
  if (!req.name?.trim()) return "Name is required";
  if (!req.home_branch_code?.trim()) return "Home branch is required";
  const ids = (req.identities ?? []).filter((i) => i.value.trim());
  if (ids.length === 0) return "Add at least one phone or email";
  for (const i of ids) {
    if (i.type === "email" && !i.value.includes("@")) {
      return `"${i.value}" is not a valid email`;
    }
  }
  return null;
}

export async function createDemoCustomerAction(
  req: DemoCustomerRequest,
): Promise<SaveResult> {
  const err = validate(req);
  if (err) return { ok: false, message: err };
  try {
    const res = await createDemoCustomer(req);
    revalidatePath("/customers");
    return { ok: true, message: `Added ${req.name.trim()} · ${res.cif}` };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to add customer" };
  }
}

export async function updateDemoCustomerAction(
  id: string,
  req: DemoCustomerRequest,
): Promise<SaveResult> {
  const err = validate(req);
  if (err) return { ok: false, message: err };
  try {
    await updateDemoCustomer(id, req);
    revalidatePath("/customers");
    return { ok: true, message: `Saved ${req.name.trim()}` };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to save customer" };
  }
}

export async function deleteDemoCustomerAction(id: string): Promise<SaveResult> {
  try {
    await deleteDemoCustomer(id);
    revalidatePath("/customers");
    return { ok: true, message: "Customer removed" };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to remove customer" };
  }
}
