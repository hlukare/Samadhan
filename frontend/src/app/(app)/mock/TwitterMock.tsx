"use client";

import { useState, useTransition } from "react";
import { AtSign, Loader2 } from "lucide-react";
import { toast } from "sonner";

import { cn } from "@/lib/utils";

import { postMockTwitter, type MockResult } from "./actions";
import { Field, PresetPicker, ResultBanner, Textarea } from "./MockShared";

type Preset = { sender_id: string; screen_name: string; text: string };

const PRESETS: { id: string; label: string; tone?: "warn" | "danger"; payload: Preset }[] = [
  {
    id: "card-block",
    label: "Card block (Class B)",
    tone: "warn",
    payload: {
      sender_id: "8810000001",
      screen_name: "rohan_b",
      text: "My debit card was used at an unfamiliar merchant. Please block card 1234XXXX5678 immediately.",
    },
  },
  {
    id: "branch-rude",
    label: "Branch staff complaint (Class B)",
    tone: "warn",
    payload: {
      sender_id: "8810000002",
      screen_name: "anya_s",
      text: "The MUM-001 branch staff were rude and refused to help me with a passbook update yesterday.",
    },
  },
  {
    id: "public-fraud",
    label: "Fraud accusation, public DM (Class C)",
    tone: "danger",
    payload: {
      sender_id: "8810000003",
      screen_name: "complainer123",
      text: "@UnionBankOfIndia INR 50000 stolen from my account, going public if not refunded by tomorrow.",
    },
  },
];

export function TwitterMock() {
  const [senderId, setSenderId] = useState("8810000001");
  const [screenName, setScreenName] = useState("rohan_b");
  const [text, setText] = useState(
    "My debit card was used at an unfamiliar merchant. Please block card 1234XXXX5678 immediately.",
  );
  const [result, setResult] = useState<MockResult | null>(null);
  const [pending, startTransition] = useTransition();

  const ready = senderId.trim().length > 0 && text.trim().length > 0;

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (!ready) return;
        startTransition(async () => {
          const r = await postMockTwitter({
            senderId,
            screenName,
            text,
          });
          setResult(r);
          if (r.ok) {
            toast.success(`Twitter DM delivered · ${r.messageId.slice(0, 24)}…`);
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
          setSenderId(p.sender_id);
          setScreenName(p.screen_name);
          setText(p.text);
          setResult(null);
        }}
      />

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field
          label="Sender numeric id"
          hint="Twitter's stable numeric account id — dedup keys off this"
          value={senderId}
          onChange={setSenderId}
        />
        <Field
          label="Screen name"
          hint="Display handle only"
          value={screenName}
          onChange={setScreenName}
        />
      </div>

      <Textarea
        label="DM text"
        rows={4}
        value={text}
        onChange={setText}
        placeholder="Type the customer's DM…"
      />

      <div className="rounded-md border border-sky-500/40 bg-sky-500/5 px-3 py-2 text-2xs text-sky-700">
        Twitter DMs arrive as identity-unknown senders. Identity-svc creates
        a stub customer unless a prior identity row maps the screen name.
      </div>

      <div className="flex items-center justify-end gap-3">
        <button
          type="submit"
          disabled={!ready || pending}
          className={cn(
            "inline-flex items-center gap-2 rounded-md bg-sky-600 px-3 py-1.5 text-xs font-medium text-white transition-colors hover:opacity-90 disabled:opacity-60",
          )}
        >
          {pending ? (
            <>
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              Sending…
            </>
          ) : (
            <>
              <AtSign className="h-3.5 w-3.5" />
              Send DM
            </>
          )}
        </button>
      </div>

      <ResultBanner result={result} />
    </form>
  );
}
