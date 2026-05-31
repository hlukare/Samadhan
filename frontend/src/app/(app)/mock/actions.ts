"use server";

// Server actions for the /mock customer-channel UI.
//
// Each action shapes the canonical payload its target ingestion adapter
// expects, POSTs from the Next.js server (so the browser never needs the
// adapter URLs / cross-origin), and returns a typed result the form
// renders. Bodies are read back so we can show the adapter's response
// inline — useful for debugging and as a demo "look, idempotency".

import { revalidatePath } from "next/cache";

export type MockChannel = "whatsapp" | "email" | "rbi_cms" | "twitter_dm";

export type MockResult =
  | {
      ok: true;
      channel: MockChannel;
      status: number;
      adapterBody: unknown;
      messageId: string;
      hint: string;
    }
  | {
      ok: false;
      channel: MockChannel;
      status: number;
      message: string;
      adapterBody?: unknown;
    };

// ---------- helpers --------------------------------------------------------

function adapterURL(channel: MockChannel): string {
  switch (channel) {
    case "whatsapp":
      return (
        process.env.MOCK_WHATSAPP_URL ??
        "http://ingestion-whatsapp:8080/webhook/whatsapp"
      );
    case "email":
      return (
        process.env.MOCK_EMAIL_URL ??
        "http://ingestion-email:8080/webhook/email"
      );
    case "rbi_cms":
      return (
        process.env.MOCK_RBI_CMS_URL ??
        "http://ingestion-rbi-cms:8080/cms/intake"
      );
    case "twitter_dm":
      return (
        process.env.MOCK_TWITTER_URL ??
        "http://ingestion-twitter:8080/webhook/twitter"
      );
  }
}

async function postJSON(
  channel: MockChannel,
  body: unknown,
  messageId: string,
  hint: string,
): Promise<MockResult> {
  const url = adapterURL(channel);
  try {
    const res = await fetch(url, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(body),
      // Adapters acknowledge fast; if one hangs we don't want the action to.
      signal: AbortSignal.timeout(8_000),
    });
    const text = await res.text();
    let parsed: unknown = text;
    try {
      parsed = text ? JSON.parse(text) : null;
    } catch {
      // adapter returned non-JSON (rare) — keep raw text.
    }
    if (!res.ok) {
      return {
        ok: false,
        channel,
        status: res.status,
        message: `${channel} adapter returned ${res.status}`,
        adapterBody: parsed,
      };
    }
    // /tickets feeds off the gateway list — invalidate so a snappy refresh
    // shows the freshly-ingested message once the pipeline catches up.
    revalidatePath("/tickets");
    revalidatePath("/dashboard");
    return {
      ok: true,
      channel,
      status: res.status,
      adapterBody: parsed,
      messageId,
      hint,
    };
  } catch (e) {
    return {
      ok: false,
      channel,
      status: 0,
      message:
        e instanceof Error
          ? `request failed: ${e.message}`
          : "request failed: unknown error",
    };
  }
}

function randomSuffix(): string {
  // Adapter idempotency keys hash on (channel, external_message_id) — make
  // every form submit a fresh raw event so each click creates work even
  // when the form text didn't change.
  return Math.random().toString(36).slice(2, 10);
}

// ---------- WhatsApp -------------------------------------------------------

export type MockWhatsAppInput = {
  waId: string; // phone in international format, no + (e.g. "9100000001")
  profileName: string;
  body: string;
};

export async function postMockWhatsApp(
  input: MockWhatsAppInput,
): Promise<MockResult> {
  if (!input.waId.trim() || !input.body.trim()) {
    return {
      ok: false,
      channel: "whatsapp",
      status: 0,
      message: "phone (wa_id) and message body are required",
    };
  }
  const messageId = `wamid.MOCK-${Date.now()}-${randomSuffix()}`;
  // Canonical Meta Cloud API inbound shape — same payload the adapter
  // would receive from a real webhook subscription.
  const payload = {
    object: "whatsapp_business_account",
    entry: [
      {
        id: "0",
        changes: [
          {
            value: {
              messaging_product: "whatsapp",
              metadata: {
                display_phone_number: "15550001111",
                phone_number_id: "PNID-1",
              },
              contacts: [
                {
                  profile: { name: input.profileName || "Demo Customer" },
                  wa_id: input.waId.trim(),
                },
              ],
              messages: [
                {
                  from: input.waId.trim(),
                  id: messageId,
                  timestamp: Math.floor(Date.now() / 1000).toString(),
                  type: "text",
                  text: { body: input.body.trim() },
                },
              ],
            },
            field: "messages",
          },
        ],
      },
    ],
  };
  return postJSON(
    "whatsapp",
    payload,
    messageId,
    "Watch /tickets — the WhatsApp ticket should appear within ~10s.",
  );
}

// ---------- Email ----------------------------------------------------------

export type MockEmailInput = {
  from: string;
  subject: string;
  text: string;
};

export async function postMockEmail(input: MockEmailInput): Promise<MockResult> {
  if (!input.from.trim() || !input.text.trim()) {
    return {
      ok: false,
      channel: "email",
      status: 0,
      message: "from-address and body are required",
    };
  }
  const messageId = `<mock-${Date.now()}-${randomSuffix()}@samadhan.local>`;
  const payload = {
    message_id: messageId,
    from: input.from.trim(),
    to: "complaints@samadhan.in",
    subject: input.subject.trim() || "(no subject)",
    text: input.text.trim(),
    received_at: new Date().toISOString(),
  };
  return postJSON(
    "email",
    payload,
    messageId,
    "Watch /tickets — the email ticket should appear within ~10s.",
  );
}

// ---------- RBI CMS --------------------------------------------------------

export type MockRbiCmsInput = {
  complainantName: string;
  phone: string;
  email: string;
  category: string;
  text: string;
};

export async function postMockRbiCms(
  input: MockRbiCmsInput,
): Promise<MockResult> {
  if (!input.text.trim()) {
    return {
      ok: false,
      channel: "rbi_cms",
      status: 0,
      message: "complaint_text is required",
    };
  }
  if (!input.phone.trim() && !input.email.trim()) {
    return {
      ok: false,
      channel: "rbi_cms",
      status: 0,
      message: "phone or email is required so identity-svc can resolve a CIF",
    };
  }
  const cmsId = `RBICMS-${new Date().getFullYear()}-MOCK-${Date.now()}`;
  const payload = {
    cms_complaint_id: cmsId,
    filed_at: new Date().toISOString(),
    complainant: {
      name: input.complainantName.trim() || "Demo Complainant",
      phone: input.phone.trim() || undefined,
      email: input.email.trim() || undefined,
    },
    category: input.category.trim() || "upi_dispute",
    complaint_text: input.text.trim(),
  };
  return postJSON(
    "rbi_cms",
    payload,
    cmsId,
    "RBI CMS forces rbi_reportable=YES on the resulting ticket.",
  );
}

// ---------- Twitter DM -----------------------------------------------------

export type MockTwitterInput = {
  senderId: string;
  screenName: string;
  text: string;
};

export async function postMockTwitter(
  input: MockTwitterInput,
): Promise<MockResult> {
  if (!input.senderId.trim() || !input.text.trim()) {
    return {
      ok: false,
      channel: "twitter_dm",
      status: 0,
      message: "sender numeric id and DM text are required",
    };
  }
  const eventId = `mock-tw-${Date.now()}-${randomSuffix()}`;
  // Twitter Account Activity API DM event shape — matches what the
  // ingestion-twitter adapter expects.
  const payload = {
    for_user_id: "999999",
    direct_message_events: [
      {
        type: "message_create",
        id: eventId,
        created_timestamp: Date.now().toString(),
        message_create: {
          sender_id: input.senderId.trim(),
          target: { recipient_id: "999999" },
          message_data: { text: input.text.trim() },
        },
      },
    ],
    users: {
      [input.senderId.trim()]: {
        id: input.senderId.trim(),
        screen_name: input.screenName.trim() || "demo_user",
        name: input.screenName.trim() || "Demo User",
      },
    },
  };
  return postJSON(
    "twitter_dm",
    payload,
    eventId,
    "Twitter DMs land as channel=twitter_dm tickets on /tickets.",
  );
}

// ---------- Scenarios ------------------------------------------------------
//
// One-click multi-message sequences that demonstrate the dedup / grouping
// taxonomy end-to-end. Each fires a scripted set of messages through the
// real adapters; the worker triages them in arrival order (single Kafka
// partition) so dedup sees earlier tickets before later ones. Customer
// identities below are real M11 seed rows (Mumbai) so identity-svc links
// same-customer messages and the cluster-detector groups same-city ones.

export type ScenarioStep = {
  channel: MockChannel;
  label: string;
  result: MockResult;
};

export type ScenarioResult = {
  ok: boolean;
  scenario: string;
  expectation: string;
  steps: ScenarioStep[];
};

// A seeded Mumbai customer with phone + email + vpa — used for the
// same-customer scenarios so all three channels resolve to one CIF.
const UNIFY_CUST = {
  name: "Aadhya Patel",
  phone: "91000002390",
  email: "aadhya.patel2390@example.in",
};
// A second seeded Mumbai customer for the intent-expansion scenario, kept
// distinct so its tickets don't collide with the unification run.
const EXPAND_CUST = {
  name: "Aadhya Patel",
  phone: "91000002630",
  email: "aadhya.patel2630@example.in",
};
// Six distinct seeded Mumbai customers for the surge — different CIFs so
// they never dedup; same city + category so the cluster-detector fires.
const SURGE_CUSTS: { name: string; phone: string; rrn: string }[] = [
  { name: "Arjun Rao", phone: "91000000005", rrn: "UPI-2026-110001" },
  { name: "Ishaan Banerjee", phone: "91000000010", rrn: "UPI-2026-110002" },
  { name: "Aarohi Rao", phone: "91000000015", rrn: "UPI-2026-110003" },
  { name: "Myra Banerjee", phone: "91000000020", rrn: "UPI-2026-110004" },
  { name: "Aarav Sharma", phone: "91000000025", rrn: "UPI-2026-110005" },
  { name: "Sai Nair", phone: "91000000030", rrn: "UPI-2026-110006" },
];

export async function runScenario(id: string): Promise<ScenarioResult> {
  switch (id) {
    case "unify-3ch":
      return runUnify3ch();
    case "intent-expand":
      return runIntentExpand();
    case "surge":
      return runSurge();
    default:
      return {
        ok: false,
        scenario: id,
        expectation: "unknown scenario",
        steps: [],
      };
  }
}

// Same customer complains on WhatsApp + email + RBI CMS about one UPI
// failure. Identity links all three to one CIF; rule-3 cosine >= 0.85
// merges the later two into the first -> one ticket, three touches.
async function runUnify3ch(): Promise<ScenarioResult> {
  const steps: ScenarioStep[] = [];
  steps.push({
    channel: "whatsapp",
    label: "WhatsApp",
    result: await postMockWhatsApp({
      waId: UNIFY_CUST.phone,
      profileName: UNIFY_CUST.name,
      body: "My UPI payment UPI-2026-100005 failed but INR 2000 was debited from my account. Please refund.",
    }),
  });
  steps.push({
    channel: "email",
    label: "Email",
    result: await postMockEmail({
      from: UNIFY_CUST.email,
      subject: "UPI debit but payment failed",
      text: "I tried a UPI payment (ref UPI-2026-100005) for INR 2000 and it failed, but the money was debited. Please refund it.",
    }),
  });
  steps.push({
    channel: "rbi_cms",
    label: "RBI CMS",
    result: await postMockRbiCms({
      complainantName: UNIFY_CUST.name,
      phone: UNIFY_CUST.phone,
      email: UNIFY_CUST.email,
      category: "upi_dispute",
      text: "UPI payment UPI-2026-100005 failed, INR 2000 debited, not yet refunded by the bank.",
    }),
  });
  return {
    ok: steps.every((s) => s.result.ok),
    scenario: "Unify across channels (same customer)",
    expectation:
      "Identity links all three to Aadhya Patel; rule-3 cosine >= 0.85 merges them into ONE ticket with three channel-touches (WhatsApp + email + RBI CMS) in the Conversation tab.",
    steps,
  };
}

// Same customer, cross-channel so rules 1/2 (thread) don't short-circuit.
// First a UPI dispute (X), then a follow-up that repeats the UPI issue AND
// adds a branch-staff complaint (X+Y). Partial overlap (0.55-0.85) ->
// child_of: a linked child ticket rather than a silent merge.
async function runIntentExpand(): Promise<ScenarioResult> {
  const steps: ScenarioStep[] = [];
  steps.push({
    channel: "whatsapp",
    label: "WhatsApp · complaint X",
    result: await postMockWhatsApp({
      waId: EXPAND_CUST.phone,
      profileName: EXPAND_CUST.name,
      body: "My UPI payment UPI-2026-100099 failed and INR 3500 was debited. Please refund.",
    }),
  });
  steps.push({
    channel: "email",
    label: "Email · complaint X + Y",
    result: await postMockEmail({
      from: EXPAND_CUST.email,
      subject: "UPI refund pending and a complaint about branch staff",
      text: "I am still waiting on my UPI refund for UPI-2026-100099. Separately, the staff at the Mumbai branch were extremely rude to me when I visited to follow up. I want this addressed too.",
    }),
  });
  return {
    ok: steps.every((s) => s.result.ok),
    scenario: "Intent expansion (X then X+Y)",
    expectation:
      "Same customer, two channels. The second message overlaps on the UPI issue but adds a branch-staff complaint -> cosine lands in 0.55-0.85 -> child_of: a linked CHILD ticket (parent_ticket_id), shown as a child link on the parent, not folded into its thread. (Outcome is score-dependent; if cosine >= 0.85 it merges instead.)",
    steps,
  };
}

// Six DIFFERENT customers, all in Mumbai, all reporting a UPI failure in
// the same window. No dedup (customer-scoped) -> six tickets. The
// cluster-detector groups (Mumbai, upi_dispute) and fires an incident at
// threshold 5.
async function runSurge(): Promise<ScenarioResult> {
  const steps: ScenarioStep[] = [];
  for (const cust of SURGE_CUSTS) {
    steps.push({
      channel: "whatsapp",
      label: cust.name,
      result: await postMockWhatsApp({
        waId: cust.phone,
        profileName: cust.name,
        body: `My UPI payment ${cust.rrn} failed but the money INR 2500 was debited. Please refund urgently.`,
      }),
    });
  }
  return {
    ok: steps.every((s) => s.result.ok),
    scenario: "Surge (different customers, same complaint)",
    expectation:
      "Six different Mumbai customers each get their own ticket (no dedup across customers). The cluster-detector groups them by (Mumbai, upi_dispute) and raises an INCIDENT on /incidents at threshold 5 — provided all six triage within the 10-minute scan window (bump CLUSTER_WINDOW_MINUTES if your LLM is slow).",
    steps,
  };
}
