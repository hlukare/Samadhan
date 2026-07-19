// Banker-facing labels for raw enum/code values surfaced in the UI.
//
// The detail screens are used by bank staff, not engineers — so ISO language
// codes, snake_case enums, and confidence floats get translated to plain
// language here instead of being printed raw. Anything genuinely technical
// (model names, hashes, JSON payloads) is hidden behind the "Show technical
// details" toggle on the ticket page rather than relabelled.

// humanize turns a snake_case enum into Title Case ("status_changed" →
// "Status Changed"). The fallback for codes that read fine once spaced out.
export function humanize(v: string | null | undefined): string {
  if (!v) return "—";
  return v.replace(/_/g, " ").replace(/\b\w/g, (c) => c.toUpperCase());
}

const LANGUAGES: Record<string, string> = {
  en: "English", hi: "Hindi", mr: "Marathi", ta: "Tamil", te: "Telugu",
  bn: "Bengali", gu: "Gujarati", kn: "Kannada", ml: "Malayalam",
  pa: "Punjabi", or: "Odia", as: "Assamese", ur: "Urdu",
};
export function languageLabel(code: string | null | undefined): string {
  if (!code) return "—";
  const base = code.toLowerCase().split("-")[0];
  return LANGUAGES[base] ?? code.toUpperCase();
}

const ASSURANCE: Record<string, string> = {
  ANONYMOUS: "Unverified caller",
  STUB: "Partially verified",
  VERIFIED: "Identity verified",
};
export function assuranceLabel(t: string | null | undefined): string {
  return t ? ASSURANCE[t] ?? humanize(t) : "—";
}

const SENTIMENT: Record<string, string> = {
  positive: "Positive", neutral: "Neutral", negative: "Negative",
  angry: "Angry", anxious: "Anxious", frustrated: "Frustrated",
};
export function sentimentLabel(s: string | null | undefined): string {
  return s ? SENTIMENT[s.toLowerCase()] ?? humanize(s) : "—";
}

// A banker reads "High" faster than "0.87". Bands, not raw floats.
export function confidenceLabel(n: number | null | undefined): string {
  if (n == null) return "—";
  if (n >= 0.85) return "High";
  if (n >= 0.6) return "Medium";
  return "Low";
}

const DELIVERY: Record<string, string> = {
  queued: "Queued", sent: "Sent", delivered: "Delivered",
  read: "Read", failed: "Failed", received: "Received",
};
export function deliveryLabel(s: string | null | undefined): string {
  return s ? DELIVERY[s] ?? humanize(s) : "—";
}

const ACTOR: Record<string, string> = {
  ai: "AI", system: "System", agent: "Agent", supervisor: "Supervisor",
  compliance: "Compliance", admin: "Admin", customer: "Customer",
};
export function actorLabel(a: string | null | undefined): string {
  return a ? ACTOR[a.toLowerCase()] ?? humanize(a) : "—";
}
