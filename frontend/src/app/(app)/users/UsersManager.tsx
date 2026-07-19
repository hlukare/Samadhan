"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Ban, CircleCheck, KeyRound, Loader2, Trash2, UserPlus } from "lucide-react";
import { toast } from "sonner";

import type { AdminUser, Queue, Role } from "@/lib/api";

import {
  changePasswordAction,
  createUserAction,
  deleteUserAction,
  setUserStatusAction,
  type SaveResult,
} from "./actions";

const ROLES: Role[] = ["agent", "supervisor", "compliance", "admin", "ops"];
const PRESENCES = ["available", "busy", "away", "offline"] as const;

const inputCls =
  "w-full rounded-md border border-input bg-background px-3 py-1.5 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring";

export function UsersManager({
  initialUsers,
  queues,
}: {
  initialUsers: AdminUser[];
  queues: Queue[];
}) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();

  const [email, setEmail] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [role, setRole] = useState<Role>("agent");
  const [password, setPassword] = useState("");

  // Agent placement — pre-filled defaults; only sent when role === "agent".
  const [queueIds, setQueueIds] = useState<string[]>([]);
  const [skill, setSkill] = useState(3);
  const [presence, setPresence] = useState<(typeof PRESENCES)[number]>("available");
  const [capacity, setCapacity] = useState(5);

  const ready = email.includes("@") && password.length >= 8;

  const reset = () => {
    setEmail("");
    setDisplayName("");
    setRole("agent");
    setPassword("");
    setQueueIds([]);
    setSkill(3);
    setPresence("available");
    setCapacity(5);
  };

  const toggleQueue = (id: string) =>
    setQueueIds((prev) => (prev.includes(id) ? prev.filter((q) => q !== id) : [...prev, id]));

  // Runs a server action, toasts the result, and refreshes the list.
  const run = (fn: () => Promise<SaveResult>) =>
    startTransition(async () => {
      const res = await fn();
      if (res.ok) {
        toast.success(res.message);
        router.refresh();
      } else {
        toast.error(res.message);
      }
    });

  const submit = () => {
    if (!ready) return;
    run(async () => {
      const res = await createUserAction({
        email: email.trim().toLowerCase(),
        display_name: displayName.trim(),
        role,
        password,
        ...(role === "agent"
          ? {
              queues: queueIds,
              skill_level: skill,
              presence_status: presence,
              capacity,
            }
          : {}),
      });
      if (res.ok) reset();
      return res;
    });
  };

  const toggleStatus = (u: AdminUser) =>
    run(() => setUserStatusAction(u.id, u.status === "active" ? "disabled" : "active"));

  const remove = (u: AdminUser) => {
    if (!window.confirm(`Remove ${u.username}? This deletes their login and revokes access.`)) return;
    run(() => deleteUserAction(u.id));
  };

  const resetPassword = (u: AdminUser) => {
    const pwd = window.prompt(`New password for ${u.username} (at least 8 characters):`);
    if (pwd == null) return; // cancelled
    run(() => changePasswordAction(u.id, pwd));
  };

  return (
    <div className="space-y-6">
      <div className="space-y-4 rounded-md border border-border bg-surface-subtle/40 p-4">
        <h3 className="text-sm font-medium text-foreground">Add staff member</h3>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <label className="space-y-1">
            <span className="text-2xs uppercase tracking-wider text-muted-foreground">Email</span>
            <input
              className={inputCls}
              type="email"
              placeholder="asha@samadhan.local"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
          </label>
          <label className="space-y-1">
            <span className="text-2xs uppercase tracking-wider text-muted-foreground">Display name</span>
            <input
              className={inputCls}
              placeholder="Asha Verma"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
            />
          </label>
          <label className="space-y-1">
            <span className="text-2xs uppercase tracking-wider text-muted-foreground">Role</span>
            <select className={inputCls} value={role} onChange={(e) => setRole(e.target.value as Role)}>
              {ROLES.map((r) => (
                <option key={r} value={r}>
                  {r}
                </option>
              ))}
            </select>
          </label>
          <label className="space-y-1">
            <span className="text-2xs uppercase tracking-wider text-muted-foreground">
              Initial password (≥ 8 chars)
            </span>
            <input
              className={inputCls}
              type="password"
              placeholder="they'll enroll MFA on first login"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </label>
        </div>

        {role === "agent" && (
          <div className="space-y-3 rounded-md border border-border/60 bg-background/40 p-3">
            <p className="text-2xs uppercase tracking-wider text-muted-foreground">
              Agent placement — queues route work to this agent. Defaults are filled; tweak if needed.
            </p>
            <div className="space-y-1">
              <span className="text-2xs text-muted-foreground">Queues</span>
              {queues.length === 0 ? (
                <p className="text-xs text-muted-foreground">No queues found.</p>
              ) : (
                <div className="max-h-40 space-y-1 overflow-y-auto rounded-md border border-input p-2">
                  {queues.map((q) => (
                    <label key={q.id} className="flex items-center gap-2 text-sm text-foreground">
                      <input
                        type="checkbox"
                        checked={queueIds.includes(q.id)}
                        onChange={() => toggleQueue(q.id)}
                      />
                      <span>{q.name}</span>
                      <span className="text-2xs text-muted-foreground">({q.scope})</span>
                    </label>
                  ))}
                </div>
              )}
              {queueIds.length === 0 && (
                <p className="text-2xs text-amber-600">
                  No queue selected — the agent won&apos;t receive auto-assigned tickets until you add one.
                </p>
              )}
            </div>
            <div className="grid grid-cols-3 gap-3">
              <label className="space-y-1">
                <span className="text-2xs text-muted-foreground">Skill (1–5)</span>
                <input
                  className={inputCls}
                  type="number"
                  min={1}
                  max={5}
                  value={skill}
                  onChange={(e) => setSkill(Number(e.target.value))}
                />
              </label>
              <label className="space-y-1">
                <span className="text-2xs text-muted-foreground">Presence</span>
                <select
                  className={inputCls}
                  value={presence}
                  onChange={(e) => setPresence(e.target.value as (typeof PRESENCES)[number])}
                >
                  {PRESENCES.map((p) => (
                    <option key={p} value={p}>
                      {p}
                    </option>
                  ))}
                </select>
              </label>
              <label className="space-y-1">
                <span className="text-2xs text-muted-foreground">Capacity</span>
                <input
                  className={inputCls}
                  type="number"
                  min={0}
                  value={capacity}
                  onChange={(e) => setCapacity(Number(e.target.value))}
                />
              </label>
            </div>
          </div>
        )}

        <button
          type="button"
          onClick={submit}
          disabled={!ready || pending}
          className="inline-flex items-center gap-2 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground transition-colors hover:opacity-90 disabled:opacity-60"
        >
          {pending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <UserPlus className="h-3.5 w-3.5" />}
          Create user
        </button>
      </div>

      {initialUsers.length === 0 ? (
        <p className="text-center text-xs text-muted-foreground">No users yet.</p>
      ) : (
        <table className="w-full text-sm">
          <thead>
            <tr className="border-b border-border text-left text-2xs uppercase tracking-wider text-muted-foreground">
              <th className="py-2 pr-3">Name</th>
              <th className="py-2 pr-3">Username</th>
              <th className="py-2 pr-3">Email</th>
              <th className="py-2 pr-3">Roles</th>
              <th className="py-2 pr-3">Status</th>
              <th className="py-2 pr-3">Last login</th>
              <th className="py-2 pr-3 text-right">Actions</th>
            </tr>
          </thead>
          <tbody>
            {initialUsers.map((u) => (
              <tr key={u.id} className="border-b border-border/60 align-top">
                <td className="py-2 pr-3 font-medium text-foreground">{u.display_name || "—"}</td>
                <td className="py-2 pr-3 text-muted-foreground">{u.username}</td>
                <td className="py-2 pr-3 text-muted-foreground">{u.email}</td>
                <td className="py-2 pr-3 text-muted-foreground">{u.roles.join(", ") || "—"}</td>
                <td className="py-2 pr-3 text-muted-foreground">{u.status}</td>
                <td className="py-2 pr-3 text-muted-foreground">
                  {u.last_login_at
                    ? new Date(u.last_login_at).toLocaleString()
                    : "Never"}
                </td>
                <td className="py-2 pl-3">
                  <div className="flex items-center justify-end gap-1">
                    <button
                      type="button"
                      title={u.status === "active" ? "Disable" : "Enable"}
                      onClick={() => toggleStatus(u)}
                      disabled={pending}
                      className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-40"
                    >
                      {u.status === "active" ? <Ban className="h-3.5 w-3.5" /> : <CircleCheck className="h-3.5 w-3.5" />}
                    </button>
                    <button
                      type="button"
                      title="Change password"
                      onClick={() => resetPassword(u)}
                      disabled={pending}
                      className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-40"
                    >
                      <KeyRound className="h-3.5 w-3.5" />
                    </button>
                    <button
                      type="button"
                      title="Remove"
                      onClick={() => remove(u)}
                      disabled={pending}
                      className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-destructive disabled:opacity-40"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
