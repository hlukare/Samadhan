"use client";

import { useState, useTransition, type ReactNode } from "react";
import { useRouter } from "next/navigation";
import { Loader2, Pencil, Plus, Trash2, UserPlus, X } from "lucide-react";
import { toast } from "sonner";

import { cn } from "@/lib/utils";
import type { AdminBranch, CustomerTier, DemoCustomer, DemoIdentity, DemoAccount } from "@/lib/api";

import {
  createDemoCustomerAction,
  updateDemoCustomerAction,
  deleteDemoCustomerAction,
} from "./actions";

const TIERS: CustomerTier[] = ["STANDARD", "WEALTH", "VIP"];

type IdentityRow = { type: "phone" | "email"; value: string };
// Slice 3: balance kept as a string while editing; parsed to a number on submit.
type AccountRow = { account_number: string; account_type: string; balance: string };
const ACCOUNT_TYPES = ["savings", "current", "loan", "deposit"] as const;

const emptyIdentities = (): IdentityRow[] => [{ type: "phone", value: "" }];

export function DemoCustomersManager({
  branches,
  initialCustomers,
}: {
  branches: AdminBranch[];
  initialCustomers: DemoCustomer[];
}) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();

  const [editingId, setEditingId] = useState<string | null>(null);
  const [name, setName] = useState("");
  const [cif, setCif] = useState("");
  const [tier, setTier] = useState<CustomerTier>("STANDARD");
  const [branchCode, setBranchCode] = useState("");
  const [identities, setIdentities] = useState<IdentityRow[]>(emptyIdentities());
  const [accounts, setAccounts] = useState<AccountRow[]>([]);

  const ready =
    name.trim().length > 0 &&
    branchCode.trim().length > 0 &&
    identities.some((i) => i.value.trim().length > 0);

  const reset = () => {
    setEditingId(null);
    setName("");
    setCif("");
    setTier("STANDARD");
    setBranchCode("");
    setIdentities(emptyIdentities());
    setAccounts([]);
  };

  const startEdit = (c: DemoCustomer) => {
    setEditingId(c.id);
    setName(c.name);
    setCif(c.cif);
    setTier(c.tier);
    setBranchCode(c.home_branch_code ?? "");
    setIdentities(
      c.identities.length
        ? c.identities.map((i) => ({ type: i.type, value: i.value }))
        : emptyIdentities(),
    );
    setAccounts(
      (c.accounts ?? []).map((a) => ({
        account_number: a.account_number,
        account_type: a.account_type,
        balance: String(a.balance_rupees),
      })),
    );
    if (typeof window !== "undefined") window.scrollTo({ top: 0, behavior: "smooth" });
  };

  const submit = () => {
    if (!ready) return;
    const req = {
      cif: cif.trim() || undefined,
      name: name.trim(),
      tier,
      home_branch_code: branchCode.trim(),
      identities: identities
        .filter((i) => i.value.trim())
        .map<DemoIdentity>((i) => ({ type: i.type, value: i.value.trim() })),
      accounts: accounts
        .filter((a) => a.account_number.trim())
        .map<DemoAccount>((a) => ({
          account_number: a.account_number.trim(),
          account_type: a.account_type,
          balance_rupees: Number(a.balance) || 0,
        })),
    };
    startTransition(async () => {
      const res = editingId
        ? await updateDemoCustomerAction(editingId, req)
        : await createDemoCustomerAction(req);
      if (res.ok) {
        toast.success(res.message);
        reset();
        router.refresh();
      } else {
        toast.error(res.message);
      }
    });
  };

  const remove = (c: DemoCustomer) => {
    if (!window.confirm(`Remove ${c.name || c.cif}? This cannot be undone.`)) return;
    startTransition(async () => {
      const res = await deleteDemoCustomerAction(c.id);
      if (res.ok) {
        toast.success(res.message);
        if (editingId === c.id) reset();
        router.refresh();
      } else {
        toast.error(res.message);
      }
    });
  };

  return (
    <div className="space-y-6">
      {/* ----- Form ----- */}
      <form
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
        className="space-y-4 rounded-md border border-border bg-surface-subtle/40 p-4"
      >
        <div className="flex items-center justify-between">
          <h3 className="text-sm font-medium text-foreground">
            {editingId ? "Edit customer" : "Add a customer"}
          </h3>
          {editingId ? (
            <button
              type="button"
              onClick={reset}
              className="text-2xs text-muted-foreground hover:text-foreground"
            >
              Cancel edit
            </button>
          ) : null}
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field label="Name" hint="Shown across the dashboards" value={name} onChange={setName} autoFocus />
          <Field
            label="CIF"
            hint={editingId ? "Immutable once created" : "Optional — auto-generated when blank"}
            value={cif}
            onChange={setCif}
            disabled={Boolean(editingId)}
          />
          <div className="space-y-1">
            <Label>Tier</Label>
            <Select value={tier} onChange={(v) => setTier(v as CustomerTier)}>
              {TIERS.map((t) => (
                <option key={t} value={t}>
                  {t}
                </option>
              ))}
            </Select>
          </div>
          <div className="space-y-1">
            <Label>Home branch</Label>
            <Select value={branchCode} onChange={setBranchCode}>
              <option value="">Select branch…</option>
              {branches.map((b) => (
                <option key={b.id} value={b.code}>
                  {b.name} ({b.city})
                </option>
              ))}
            </Select>
          </div>
        </div>

        {/* Identities */}
        <div className="space-y-2">
          <div className="flex items-center justify-between">
            <Label>Channels (phone / email)</Label>
            <p className="text-2xs text-muted-foreground">
              The handle a live demo round-trip must match
            </p>
          </div>
          <div className="space-y-2">
            {identities.map((row, idx) => (
              <div key={idx} className="flex items-center gap-2">
                <Select
                  value={row.type}
                  onChange={(v) =>
                    setIdentities((prev) =>
                      prev.map((r, i) => (i === idx ? { ...r, type: v as "phone" | "email" } : r)),
                    )
                  }
                  className="w-28 shrink-0"
                >
                  <option value="phone">Phone</option>
                  <option value="email">Email</option>
                </Select>
                <input
                  value={row.value}
                  onChange={(e) =>
                    setIdentities((prev) =>
                      prev.map((r, i) => (i === idx ? { ...r, value: e.target.value } : r)),
                    )
                  }
                  placeholder={row.type === "phone" ? "919876543210" : "person@example.com"}
                  className="w-full rounded-md border border-input bg-background px-3 py-1.5 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring"
                />
                <button
                  type="button"
                  onClick={() =>
                    setIdentities((prev) =>
                      prev.length > 1 ? prev.filter((_, i) => i !== idx) : prev,
                    )
                  }
                  disabled={identities.length === 1}
                  aria-label="Remove channel"
                  className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-40"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
            ))}
          </div>
          <button
            type="button"
            onClick={() => setIdentities((prev) => [...prev, { type: "phone", value: "" }])}
            className="inline-flex items-center gap-1.5 text-2xs font-medium text-muted-foreground hover:text-foreground"
          >
            <Plus className="h-3.5 w-3.5" /> Add channel
          </button>
        </div>

        {/* Accounts (Slice 3): balances returned after OTP verification */}
        <div className="space-y-2">
          <div className="flex items-center justify-between">
            <Label>Accounts (for authenticated balance)</Label>
            <p className="text-2xs text-muted-foreground">
              Returned after the customer verifies via OTP
            </p>
          </div>
          <div className="space-y-2">
            {accounts.map((row, idx) => (
              <div key={idx} className="flex items-center gap-2">
                <input
                  value={row.account_number}
                  onChange={(e) =>
                    setAccounts((prev) =>
                      prev.map((r, i) => (i === idx ? { ...r, account_number: e.target.value } : r)),
                    )
                  }
                  placeholder="Account number"
                  className="w-full rounded-md border border-input bg-background px-3 py-1.5 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring"
                />
                <Select
                  value={row.account_type}
                  onChange={(v) =>
                    setAccounts((prev) => prev.map((r, i) => (i === idx ? { ...r, account_type: v } : r)))
                  }
                  className="w-28 shrink-0"
                >
                  {ACCOUNT_TYPES.map((t) => (
                    <option key={t} value={t}>
                      {t}
                    </option>
                  ))}
                </Select>
                <input
                  value={row.balance}
                  onChange={(e) =>
                    setAccounts((prev) => prev.map((r, i) => (i === idx ? { ...r, balance: e.target.value } : r)))
                  }
                  inputMode="decimal"
                  placeholder="₹ balance"
                  className="w-32 shrink-0 rounded-md border border-input bg-background px-3 py-1.5 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring"
                />
                <button
                  type="button"
                  onClick={() => setAccounts((prev) => prev.filter((_, i) => i !== idx))}
                  aria-label="Remove account"
                  className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
            ))}
          </div>
          <button
            type="button"
            onClick={() =>
              setAccounts((prev) => [...prev, { account_number: "", account_type: "savings", balance: "" }])
            }
            className="inline-flex items-center gap-1.5 text-2xs font-medium text-muted-foreground hover:text-foreground"
          >
            <Plus className="h-3.5 w-3.5" /> Add account
          </button>
        </div>

        <div className="flex items-center justify-end gap-3">
          <button
            type="submit"
            disabled={!ready || pending}
            className="inline-flex items-center gap-2 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground transition-colors hover:opacity-90 disabled:opacity-60"
          >
            {pending ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <UserPlus className="h-3.5 w-3.5" />
            )}
            {editingId ? "Save changes" : "Add customer"}
          </button>
        </div>
      </form>

      {/* ----- Roster ----- */}
      {initialCustomers.length === 0 ? (
        <p className="text-center text-xs text-muted-foreground">
          No demo customers yet. Add the people you&apos;ll show the demo on above.
        </p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b border-border text-left text-2xs uppercase tracking-wider text-muted-foreground">
                <th className="py-2 pr-3 font-medium">Name</th>
                <th className="py-2 pr-3 font-medium">Tier</th>
                <th className="py-2 pr-3 font-medium">Branch</th>
                <th className="py-2 pr-3 font-medium">Channels</th>
                <th className="py-2 pr-3 font-medium">CIF</th>
                <th className="py-2 font-medium" />
              </tr>
            </thead>
            <tbody>
              {initialCustomers.map((c) => (
                <tr key={c.id} className="border-b border-border/60 align-top">
                  <td className="py-2 pr-3 font-medium text-foreground">{c.name || "—"}</td>
                  <td className="py-2 pr-3 text-muted-foreground">{c.tier}</td>
                  <td className="py-2 pr-3 text-muted-foreground">
                    {c.home_branch_name ?? c.home_branch_code ?? "—"}
                  </td>
                  <td className="py-2 pr-3">
                    <div className="flex flex-wrap gap-1">
                      {c.identities.map((i) => (
                        <span
                          key={`${i.type}:${i.value}`}
                          className="rounded bg-muted px-1.5 py-0.5 text-2xs text-foreground"
                          title={i.type}
                        >
                          {i.value}
                        </span>
                      ))}
                    </div>
                  </td>
                  <td className="py-2 pr-3 font-mono text-2xs text-muted-foreground">{c.cif}</td>
                  <td className="py-2">
                    <div className="flex items-center justify-end gap-1">
                      <button
                        type="button"
                        onClick={() => startEdit(c)}
                        disabled={pending}
                        aria-label={`Edit ${c.name}`}
                        className="rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-40"
                      >
                        <Pencil className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => remove(c)}
                        disabled={pending}
                        aria-label={`Remove ${c.name}`}
                        className="rounded p-1.5 text-muted-foreground hover:bg-destructive/10 hover:text-destructive disabled:opacity-40"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function Label({ children }: { children: ReactNode }) {
  return (
    <label className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
      {children}
    </label>
  );
}

function Field({
  label,
  hint,
  value,
  onChange,
  autoFocus,
  disabled,
}: {
  label: string;
  hint?: string;
  value: string;
  onChange: (v: string) => void;
  autoFocus?: boolean;
  disabled?: boolean;
}) {
  return (
    <div className="space-y-1">
      <Label>{label}</Label>
      <input
        value={value}
        onChange={(e) => onChange(e.target.value)}
        autoFocus={autoFocus}
        disabled={disabled}
        className="w-full rounded-md border border-input bg-background px-3 py-1.5 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring disabled:opacity-60"
      />
      {hint ? <p className="text-2xs text-muted-foreground">{hint}</p> : null}
    </div>
  );
}

function Select({
  value,
  onChange,
  children,
  className,
}: {
  value: string;
  onChange: (v: string) => void;
  children: ReactNode;
  className?: string;
}) {
  return (
    <select
      value={value}
      onChange={(e) => onChange(e.target.value)}
      className={cn(
        "w-full rounded-md border border-input bg-background px-3 py-1.5 text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-ring",
        className,
      )}
    >
      {children}
    </select>
  );
}
