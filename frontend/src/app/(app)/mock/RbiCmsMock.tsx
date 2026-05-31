"use client";

import { useState, useTransition } from "react";
import { FileText, Loader2 } from "lucide-react";
import { toast } from "sonner";

import { cn } from "@/lib/utils";

import { postMockRbiCms, type MockResult } from "./actions";
import { Field, PresetPicker, ResultBanner, Textarea } from "./MockShared";

type Preset = {
  name: string;
  phone: string;
  email: string;
  category: string;
  text: string;
};

const PRESETS: { id: string; label: string; tone?: "warn" | "danger"; payload: Preset }[] = [
  {
    id: "upi-pending",
    label: "UPI dispute past 30 days (Class B)",
    tone: "warn",
    payload: {
      name: "Karan Bose",
      phone: "9100000421",
      email: "demo+421@samadhan.local",
      category: "upi_dispute",
      text: "Filed via RBI CMS. UPI dispute reference UPI-2026-100002 — bank has not resolved within 30 days.",
    },
  },
  {
    id: "kyc",
    label: "KYC mismatch (Class C)",
    tone: "danger",
    payload: {
      name: "Neha Sinha",
      phone: "9100000300",
      email: "demo+300@samadhan.local",
      category: "kyc_issue",
      text: "KYC mismatch — my Aadhaar update has not reflected and the branch is refusing to accept fresh documents. Please intervene.",
    },
  },
  {
    id: "atm",
    label: "ATM cash not dispensed (Class B)",
    tone: "warn",
    payload: {
      name: "Ayaan Reddy",
      phone: "9100000251",
      email: "demo+251@samadhan.local",
      category: "atm_dispute",
      text: "ATM transaction did not dispense cash but INR 10000 was debited. Bank branch not responding. Please intervene.",
    },
  },
];

export function RbiCmsMock() {
  const [name, setName] = useState("Karan Bose");
  const [phone, setPhone] = useState("9100000421");
  const [email, setEmail] = useState("demo+421@samadhan.local");
  const [category, setCategory] = useState("upi_dispute");
  const [text, setText] = useState(
    "Filed via RBI CMS. UPI dispute reference UPI-2026-100002 — bank has not resolved within 30 days.",
  );
  const [result, setResult] = useState<MockResult | null>(null);
  const [pending, startTransition] = useTransition();

  const ready =
    text.trim().length > 0 && (phone.trim().length > 0 || email.trim().length > 0);

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (!ready) return;
        startTransition(async () => {
          const r = await postMockRbiCms({
            complainantName: name,
            phone,
            email,
            category,
            text,
          });
          setResult(r);
          if (r.ok) {
            toast.success(`RBI CMS recorded · ${r.messageId}`);
          } else {
            toast.error(r.message);
          }
        });
      }}
      className="space-y-4"
    >
      <PresetPicker
        presets={PRESETS}
        onPick={(p) => {
          setName(p.name);
          setPhone(p.phone);
          setEmail(p.email);
          setCategory(p.category);
          setText(p.text);
          setResult(null);
        }}
      />

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field label="Complainant name" value={name} onChange={setName} />
        <Field
          label="Phone"
          hint="Phone or email required so identity-svc can resolve a CIF"
          value={phone}
          onChange={setPhone}
        />
        <Field label="Email" type="email" value={email} onChange={setEmail} />
        <Field
          label="Category"
          hint="upi_dispute · kyc_issue · atm_dispute · …"
          value={category}
          onChange={setCategory}
        />
      </div>

      <Textarea
        label="Complaint text"
        rows={6}
        value={text}
        onChange={setText}
        placeholder="Type the CMS-filed complaint…"
      />

      <div className="rounded-md border border-amber-500/40 bg-amber-500/5 px-3 py-2 text-2xs text-amber-700">
        Regulatory channel — every ticket from CMS is flagged
        <code className="mx-1 rounded bg-background px-1 py-0.5">rbi_reportable=true</code>
        regardless of triage outcome.
      </div>

      <div className="flex items-center justify-end gap-3">
        <button
          type="submit"
          disabled={!ready || pending}
          className={cn(
            "inline-flex items-center gap-2 rounded-md bg-amber-600 px-3 py-1.5 text-xs font-medium text-white transition-colors hover:opacity-90 disabled:opacity-60",
          )}
        >
          {pending ? (
            <>
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              Filing…
            </>
          ) : (
            <>
              <FileText className="h-3.5 w-3.5" />
              File complaint
            </>
          )}
        </button>
      </div>

      <ResultBanner result={result} />
    </form>
  );
}
