"use client";

import { useState, useTransition } from "react";
import { Loader2, Send } from "lucide-react";
import { toast } from "sonner";

import { cn } from "@/lib/utils";

import { postMockWhatsApp, type MockResult } from "./actions";
import { Field, PresetPicker, ResultBanner, Textarea } from "./MockShared";

// Seeded customers go 9100000001..9100005000. Picks below land on a real
// CIF + identity (from M11 seed) so triage / dedup / agent run against
// a hydrated customer instead of creating a stub.
type Preset = { profile: string; wa_id: string; body: string };

const PRESETS: { id: string; label: string; tone?: "warn" | "danger"; payload: Preset }[] = [
  {
    id: "balance",
    label: "Balance enquiry (Class A)",
    payload: {
      profile: "Aarav Sharma",
      wa_id: "9100000050",
      body: "What is the current balance in my savings account?",
    },
  },
  {
    id: "upi-fail",
    label: "UPI dispute (Class B)",
    tone: "warn",
    payload: {
      profile: "Raj Kumar",
      wa_id: "9100000001",
      body: "My UPI reference UPI-2026-100005 failed and INR 2000 was debited from my account. Please refund.",
    },
  },
  {
    id: "imps-trace",
    label: "IMPS trace (Class B)",
    tone: "warn",
    payload: {
      profile: "Reyansh Mehta",
      wa_id: "9100000076",
      body: "IMPS transfer IMPS-2026-200003 failed but my account was debited INR 50000. Trace please.",
    },
  },
  {
    id: "hindi-mini",
    label: "Mini-statement (Hindi · Class A)",
    payload: {
      profile: "Vivaan Verma",
      wa_id: "9100000151",
      body: "क्या आप मुझे पिछले 5 लेन-देन का मिनी स्टेटमेंट भेज सकते हैं?",
    },
  },
  {
    id: "fraud",
    label: "Fraud (Class C)",
    tone: "danger",
    payload: {
      profile: "Karan Bose",
      wa_id: "9100000100",
      body: "I have noticed a fraudulent transaction on my account for INR 25000 — I did not authorise this!",
    },
  },
  {
    id: "ombudsman",
    label: "Ombudsman threat (Class C)",
    tone: "danger",
    payload: {
      profile: "Pooja Kulkarni",
      wa_id: "9100000400",
      body: "I shared OTP with someone claiming to be RBI and lost INR 100000. I want to escalate to the Banking Ombudsman if this is not resolved.",
    },
  },
];

export function WhatsAppMock() {
  const [profile, setProfile] = useState("Raj Kumar");
  const [waId, setWaId] = useState("9100000001");
  const [body, setBody] = useState(
    "My UPI reference UPI-2026-100005 failed and INR 2000 was debited from my account. Please refund.",
  );
  const [result, setResult] = useState<MockResult | null>(null);
  const [pending, startTransition] = useTransition();

  const ready = waId.trim().length > 0 && body.trim().length > 0;

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (!ready) return;
        startTransition(async () => {
          const r = await postMockWhatsApp({
            waId,
            profileName: profile,
            body,
          });
          setResult(r);
          if (r.ok) {
            toast.success(`WhatsApp delivered · ${r.messageId.slice(0, 22)}…`);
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
          setProfile(p.profile);
          setWaId(p.wa_id);
          setBody(p.body);
          setResult(null);
        }}
      />

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field
          label="Display name"
          hint="Renders as the profile name in WhatsApp"
          value={profile}
          onChange={setProfile}
        />
        <Field
          label="WhatsApp number (wa_id)"
          hint="International format, no +. Seeded range: 9100000001..9100005000"
          value={waId}
          onChange={setWaId}
        />
      </div>

      <Textarea
        label="Message body"
        rows={4}
        value={body}
        onChange={setBody}
        placeholder="Type the customer's WhatsApp message…"
      />

      <div className="flex items-center justify-end gap-3">
        <button
          type="submit"
          disabled={!ready || pending}
          className={cn(
            "inline-flex items-center gap-2 rounded-md bg-[#25D366] px-3 py-1.5 text-xs font-medium text-white transition-colors hover:opacity-90 disabled:opacity-60",
          )}
        >
          {pending ? (
            <>
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              Sending…
            </>
          ) : (
            <>
              <Send className="h-3.5 w-3.5" />
              Send WhatsApp
            </>
          )}
        </button>
      </div>

      <ResultBanner result={result} />
    </form>
  );
}
