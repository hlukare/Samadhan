"use server";

import { revalidatePath } from "next/cache";

import {
  createUser,
  deleteUser,
  setUserStatus,
  changeUserPassword,
  type CreateUserRequest,
} from "@/lib/api";

export type SaveResult =
  | { ok: true; message: string }
  | { ok: false; message: string };

// Client-friendly validation + call. Never throws; the manager renders a toast
// from the result. The gateway (and Auth0) stay authoritative.
export async function createUserAction(
  req: CreateUserRequest,
): Promise<SaveResult> {
  if (!req.email?.includes("@")) return { ok: false, message: "A valid email is required" };
  if (!req.role) return { ok: false, message: "Pick a role" };
  if ((req.password ?? "").length < 8) {
    return { ok: false, message: "Password must be at least 8 characters" };
  }
  try {
    const res = await createUser(req);
    revalidatePath("/users");
    return { ok: true, message: `Created ${res.username} · ${res.role}` };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to create user" };
  }
}

export async function deleteUserAction(id: string): Promise<SaveResult> {
  try {
    await deleteUser(id);
    revalidatePath("/users");
    return { ok: true, message: "User removed" };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to remove user" };
  }
}

export async function setUserStatusAction(
  id: string,
  status: "active" | "disabled",
): Promise<SaveResult> {
  try {
    await setUserStatus(id, status);
    revalidatePath("/users");
    return { ok: true, message: status === "disabled" ? "User disabled" : "User enabled" };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to update status" };
  }
}

export async function changePasswordAction(id: string, password: string): Promise<SaveResult> {
  if ((password ?? "").length < 8) {
    return { ok: false, message: "Password must be at least 8 characters" };
  }
  try {
    await changeUserPassword(id, password);
    revalidatePath("/users");
    return { ok: true, message: "Password updated" };
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : "Failed to update password" };
  }
}
