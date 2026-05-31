"use client";

import { useState, useTransition } from "react";
import { Loader2, Mail } from "lucide-react";
import { toast } from "sonner";

import { cn } from "@/lib/utils";

import { postMockEmail, type MockResult } from "./actions";
import { Field, PresetPicker, ResultBanner, Textarea } from "./MockShared";

type Preset = { from: string; subject: string; text: string };

const PRESETS: { id: string; label: string; tone?: "warn" | "danger"; payload: Preset }[] = [
  {
    id: "neft",
    label: "NEFT not credited (Class B)",
    tone: "warn",
    payload: {
      from: "demo+102@samadhan.local",
      subject: "NEFT not credited",
      text: "I initiated NEFT-2026-300003 for INR 30000 yesterday. Beneficiary not credited. Please confirm status.",
    },
  },
  {
    id: "refund",
    label: "E-commerce refund pending (Class B)",
    tone: "warn",
    payload: {
      from: "demo+088@samadhan.local",
      subject: "Refund pending",
      text: "My order on a shopping site cancelled (txn ECOM-2026-500008). The merchant says refund issued but my card not credited yet.",
    },
  },
  {
    id: "emi",
    label: "EMI date enquiry (Class A)",
    payload: {
      from: "demo+012@samadhan.local",
      subject: "EMI date enquiry",
      text: "Hi, please confirm the EMI debit date for my home-loan account. Thanks.",
    },
  },
  {
    id: "lock",
    label: "Account locked (Class C)",
    tone: "danger",
    payload: {
      from: "demo+200@samadhan.local",
      subject: "Account locked without notice",
      text: "My account has been locked. I think there was unauthorised access. Please investigate urgently.",
    },
  },
  {
    id: "court",
    label: "Consumer-court threat (Class C)",
    tone: "danger",
    payload: {
      from: "demo+500@samadhan.local",
      subject: "Card cloned — consumer court",
      text: "My debit card was cloned at an ATM. INR 30000 stolen. If the bank does not refund I will go to consumer court.",
    },
  },
];

export function EmailMock() {
  const [from, setFrom] = useState("demo+102@samadhan.local");
  const [subject, setSubject] = useState("NEFT not credited");
  const [text, setText] = useState(
    "I initiated NEFT-2026-300003 for INR 30000 yesterday. Beneficiary not credited. Please confirm status.",
  );
  const [result, setResult] = useState<MockResult | null>(null);
  const [pending, startTransition] = useTransition();

  const ready = from.trim().length > 0 && text.trim().length > 0;

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (!ready) return;
        startTransition(async () => {
          const r = await postMockEmail({ from, subject, text });
          setResult(r);
          if (r.ok) {
            toast.success(`Email delivered · ${r.messageId.slice(0, 28)}…`);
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
          setFrom(p.from);
          setSubject(p.subject);
          setText(p.text);
          setResult(null);
        }}
      />

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field
          label="From"
          type="email"
          hint="Seeded range: demo+001@samadhan.local … demo+5000@samadhan.local"
          value={from}
          onChange={setFrom}
        />
        <Field
          label="Subject"
          value={subject}
          onChange={setSubject}
        />
      </div>

      <Textarea
        label="Body"
        rows={6}
        value={text}
        onChange={setText}
        placeholder="Type the customer's email body…"
      />

      <div className="flex items-center justify-end gap-3">
        <button
          type="submit"
          disabled={!ready || pending}
          className={cn(
            "inline-flex items-center gap-2 rounded-md bg-blue-600 px-3 py-1.5 text-xs font-medium text-white transition-colors hover:opacity-90 disabled:opacity-60",
          )}
        >
          {pending ? (
            <>
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              Sending…
            </>
          ) : (
            <>
              <Mail className="h-3.5 w-3.5" />
              Send email
            </>
          )}
        </button>
      </div>

      <ResultBanner result={result} />
    </form>
  );
}
