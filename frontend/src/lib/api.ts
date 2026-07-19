// Server-side gateway client. Used only from Server Components / route handlers;
// `API_BASE_URL` points to the gateway's docker-network name and is NOT exposed
// to the browser.

import { getServerSession } from "next-auth";

import { authOptions } from "@/lib/auth";
import { toQuery, type AnalyticsFilters } from "@/lib/analytics-filters";

export type ResolutionClass = "A" | "B" | "C";

export type CustomerTier = "STANDARD" | "WEALTH" | "VIP";
export type QueueScope = "central" | "branch" | "regional" | "zonal" | "ho";

export type TicketRow = {
  id: string;
  ticket_no: string;
  status: string;
  // Design §4: "complaint" (grievance) | "request" (pure query, auto-closed).
  kind: string;
  category: string | null;
  category_label: string | null;
  resolution_class: ResolutionClass | null;
  product: string | null;
  severity: string | null;
  sentiment: string | null;
  rbi_reportable: boolean;
  opened_at: string;
  customer_id: string | null;
  customer_phone: string | null;
  customer_tier: CustomerTier | null;
  queue_name: string | null;
  queue_scope: QueueScope | null;
  branch_code: string | null;
  incident_id: string | null;
};

// M11 cluster-detector surfaces this on tickets that are part of a surge.
export type Incident = {
  id: string;
  severity: "P0" | "P1" | "P2" | "P3" | "P4";
  status: string;
  affected_product: string | null;
  affected_category: string | null;
  affected_ticket_count: number;
  affected_customer_count: number;
  geo_city: string | null;
  geo_state: string | null;
  detection_method: string | null;
  detected_at: string;
  root_cause_hypothesis: string | null;
};

export type OpsActionStatus =
  | "requested"
  | "authorised"
  | "in_progress"
  | "completed"
  | "failed"
  | "cancelled";

export type OpsAction = {
  id: string;
  kind: string;
  status: OpsActionStatus;
  requested_at: string;
  completed_at: string | null;
  failed_reason: string | null;
  request_payload: Record<string, unknown> | null;
  result_payload: Record<string, unknown> | null;
};

export type TicketLink = {
  id: string;
  ticket_no: string;
  status: string;
  category: string | null;
  severity: string | null;
};

export type Escalation = {
  id: string;
  reason: string;
  escalation_to_role: string | null;
  escalation_level: number;
  reason_detail: string | null;
  at: string;
};

export type IOReview = {
  id: string;
  decision: "pending" | "upheld" | "reversed" | "partially_reversed" | null;
  rationale: string | null;
  requested_at: string;
  decided_at: string | null;
  customer_notified_at: string | null;
};

// M8: LangGraph agent run surfaced on ticket detail.
export type AgentTraceStep = {
  step: number;
  kind: "input" | "llm" | "tool_call" | "tool_result";
  tool_name?: string | null;
  input?: Record<string, unknown> | null;
  output?: Record<string, unknown> | string | null;
  content?: string | null;
  tool_call_id?: string | null;
};

export type AgentRun = {
  id: string;
  status: "pending" | "running" | "succeeded" | "failed" | "timeout";
  started_at: string;
  completed_at: string | null;
  tool_calls: number;
  tokens_input: number;
  tokens_output: number;
  confidence: number | null;
  rationale: string | null;
  error: string | null;
  triggered_by: "kafka" | "manual" | "api";
  findings?: Record<string, unknown> | null;
  trace?: AgentTraceStep[] | null;
};

// M9: drafted reply surfaced on ticket detail.
export type DraftCitation = {
  id: string;
  circular_id: string | null;
  sop_id: string | null;
  passage: string;
  paragraph_ref: string | null;
  relevance: number | null;
  source_title: string | null;
};

export type DraftReply = {
  id: string;
  body: string;
  subject: string | null;
  language: string;
  channel: string;
  confidence: number;
  auto_send: boolean;
  auto_send_threshold: number | null;
  sent: boolean;
  sent_at: string | null;
  created_at: string;
  model_name: string | null;
  model_version: string | null;
  prompt_version: string | null;
  provider: string | null;
  review?: {
    grounded: boolean;
    safe: boolean;
    resolves: boolean;
    issues: string[];
    verdict: "pass" | "revise" | "escalate" | "skipped";
  } | null;
  citations: DraftCitation[];
};

// M10: Annexure-A report (RBI RB-IOS 2021 final-response PDF).
export type AnnexureReport = {
  id: string;
  file_path: string;
  file_hash: string;
  generated_at: string;
  submitted_to_rbi: boolean;
  submitted_at: string | null;
  rbi_acknowledgement_no: string | null;
};

// Attachment metadata as persisted in channel_touches.attachments (JSONB).
// Bytes are fetched on demand via /api/attachments?uri=<uri>.
export type Attachment = {
  uri: string;
  content_type?: string | null;
  size_bytes?: number | null;
  sha256?: string | null;
  filename?: string | null;
};

// M15: channel_touches surfaced on ticket detail for the Conversation tab.
export type ChannelTouch = {
  id: string;
  channel:
    | "whatsapp"
    | "email"
    | "ivr"
    | "rbi_cms"
    | "twitter"
    | "branch"
    | "letter"
    | "internet_banking"
    | "mobile_app"
    | "atm"
    | "sms"
    | "twitter_dm"
    | "ivr_callback"
    | "telegram";
  direction: "in" | "out";
  external_message_id: string | null;
  raw_content: string;
  language: string | null;
  assurance_tier: "ANONYMOUS" | "STUB" | "VERIFIED" | null;
  delivery_status:
    | "queued"
    | "sent"
    | "delivered"
    | "read"
    | "failed"
    | "received"
    | null;
  attachments?: Attachment[] | null;
  received_at: string;
  // Set only when this touch arrived on a ticket merged into the one being
  // viewed (dedup unification). Lets the Conversation tab label it.
  source_ticket_no?: string | null;
};

// M15: hash-chained audit_events surfaced on ticket detail for the Audit tab.
export type AuditEvent = {
  id: string;
  at: string;
  scope: "ticket" | "system" | "auth" | "config" | "ai_decision";
  action: string;
  actor_type:
    | "ai"
    | "agent"
    | "supervisor"
    | "compliance"
    | "admin"
    | "system"
    | "customer";
  actor_id: string | null;
  reason: string | null;
  before_state?: Record<string, unknown> | null;
  after_state?: Record<string, unknown> | null;
  prev_hash: string;
  this_hash: string;
};

export type TicketNote = {
  id: string;
  body: string;
  author_role: string | null;
  created_at: string;
};

// Resolution playbook — the data-driven next-steps checklist for a category.
export type PlaybookStep = {
  key: string;
  label: string;
  role: string;
  signal: string;
  detail: string;
  done: boolean;
  done_via?: "auto" | "manual";
};

export type Playbook = {
  category: string;
  resolution_class: string;
  title: string;
  steps: PlaybookStep[];
};

export type TicketDetail = TicketRow & {
  customer_name: string | null;
  customer_cif: string | null;
  key_issues: string[] | null;
  playbook: Playbook | null;
  sub_category: string | null;
  primary_language: string | null;
  parent_ticket_id: string | null;
  related_ticket_id: string | null;
  secondary_intents: string[] | null;
  ambiguous_identity: boolean;
  assurance_tier: "ANONYMOUS" | "STUB" | "VERIFIED";
  classification: Record<string, unknown> | null;
  confidence: number | null;
  rationale: string | null;
  root_cause_hypothesis: string | null;
  detected_language: string | null;
  model_name: string | null;
  model_version: string | null;
  prompt_version: string | null;
  provider: string | null;
  ops_actions: OpsAction[];
  children: TicketLink[];
  related_tickets: TicketLink[];
  escalations: Escalation[];
  io_reviews: IOReview[];
  channel_touches: ChannelTouch[];
  notes: TicketNote[];
  audit_events: AuditEvent[];
  assigned_to_name?: string | null;
  assigned_to_username?: string | null;
  sla_resolution_deadline?: string | null;
  sla_response_deadline?: string | null;
  sla_paused_at?: string | null;
  sla_breach_count: number;
  resolved_at?: string | null;
  latest_agent_run?: AgentRun | null;
  latest_draft?: DraftReply | null;
  latest_annexure_a?: AnnexureReport | null;
  incident?: Incident | null;
  four_eyes_pending: boolean;
  four_eyes_pending_action?: string | null;
};


export type TicketListResponse = {
  tickets: TicketRow[];
  count: number;
  total: number;
  page: number;
  page_size: number;
};

// Mirrors the gateway's /v1/tickets query params (filter + sort + paginate).
export type TicketQuery = {
  page?: number;
  page_size?: number;
  sort?: string;
  dir?: "asc" | "desc";
  status?: string;
  class?: string;
  severity?: string;
  queue_scope?: string;
  customer_id?: string;
  rbi?: boolean;
  incident?: boolean;
  search?: string;
};

function gatewayBase(): string {
  return process.env.API_BASE_URL ?? "http://gateway:8080";
}

async function bearer(): Promise<string | null> {
  const session = await getServerSession(authOptions);
  return session?.idToken ?? null;
}

// ----- Geo heatmap ---------------------------------------------------------

export type HeatmapCell = { city: string; category: string; count: number; open: number };
export type HeatmapCity = {
  city: string;
  total: number;
  open: number;
  at_risk: number;
  has_active_incident: boolean;
};
export type HeatmapResponse = {
  cities: HeatmapCity[];
  categories: string[];
  cells: HeatmapCell[];
  hourly: { hour: string; count: number }[];
};

export async function fetchHeatmap(
  f?: AnalyticsFilters,
): Promise<HeatmapResponse> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const q = f ? toQuery(f) : "";
  const res = await fetch(
    `${gatewayBase()}/v1/analytics/heatmap${q ? `?${q}` : ""}`,
    {
      headers: { Authorization: `Bearer ${token}` },
      cache: "no-store",
    },
  );
  if (!res.ok) throw new Error(`heatmap returned ${res.status}`);
  return (await res.json()) as HeatmapResponse;
}

// ----- Reports / MIS -------------------------------------------------------

export type AgingBucket = { bucket: string; count: number; breached: number };
export type SLACompliance = {
  with_sla: number;
  met: number;
  breached: number;
  compliance_pct: number;
};
export type FCRStats = {
  resolved: number;
  fcr: number;
  reopened: number;
  fcr_pct: number;
  reopen_pct: number;
};
export type AgentProductivity = {
  username: string;
  display_name: string;
  resolved: number;
  avg_hours: number;
  sla_met: number;
  compliance_pct: number;
};
export type CSATStats = { count: number; avg_rating: number };
export type ReportsResponse = {
  generated_at: string;
  window_days: number;
  aging: AgingBucket[];
  sla_compliance: SLACompliance;
  fcr: FCRStats;
  csat: CSATStats;
  agents: AgentProductivity[];
};

export async function submitPublicFeedback(
  ref: string,
  phoneLast4: string,
  rating: number,
  comment?: string,
): Promise<void> {
  const res = await fetch(`${gatewayBase()}/v1/public/complaint-feedback`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ref, phone_last4: phoneLast4, rating, comment }),
    cache: "no-store",
  });
  if (res.status === 409) throw new Error("Feedback can be given once your complaint is resolved");
  if (!res.ok) throw new Error(`feedback returned ${res.status}`);
}

export async function fetchReports(
  f?: AnalyticsFilters,
): Promise<ReportsResponse> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const q = f ? toQuery(f) : "";
  const res = await fetch(
    `${gatewayBase()}/v1/analytics/reports${q ? `?${q}` : ""}`,
    {
      headers: { Authorization: `Bearer ${token}` },
      cache: "no-store",
    },
  );
  if (!res.ok) throw new Error(`reports returned ${res.status}`);
  return (await res.json()) as ReportsResponse;
}

// ----- Trends & Root-Cause -------------------------------------------------

export type MetricDelta = { current: number; prior: number };

export type TrendSummary = {
  volume: MetricDelta;
  breach_pct: MetricDelta;
  negative_pct: MetricDelta;
  auto_resolve_pct: MetricDelta;
};

export type TrendPoint = { bucket: string; count: number };
export type CategoryMover = {
  category: string;
  label: string;
  curr: number;
  prev: number;
  pct_change: number;
};
export type SentimentPoint = {
  bucket: string;
  negative: number;
  neutral: number;
  positive: number;
};
export type SLAPoint = { bucket: string; breached: number; total: number };
export type ChannelPoint = { bucket: string; channel: string; count: number };
export type SampleTicket = { id: string; ticket_no: string };

export type RootCauseSignal = "geo_category" | "shared_beneficiary" | "incident";

export type RootCauseCluster = {
  signature: string;
  signal_type: RootCauseSignal;
  label: string;
  category: string | null;
  product: string | null;
  geo_city: string | null;
  ticket_count: number;
  customer_count: number;
  amount_paise: number;
  worst_severity: string | null;
  incident_id: string | null;
  first_at: string;
  last_at: string;
  sample_tickets: SampleTicket[];
  narrative: string | null;
  narrative_model: string | null;
  narrative_generated_at: string | null;
};

export type TrendsResponse = {
  generated_at: string;
  window_days: number;
  bucket: "day" | "week";
  summary: TrendSummary;
  volume: TrendPoint[];
  category_movers: CategoryMover[];
  sentiment: SentimentPoint[];
  sla: SLAPoint[];
  channel: ChannelPoint[];
  clusters: RootCauseCluster[];
};

export async function fetchTrends(
  f?: AnalyticsFilters,
): Promise<TrendsResponse> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const q = f ? toQuery(f) : "";
  const res = await fetch(
    `${gatewayBase()}/v1/analytics/trends${q ? `?${q}` : ""}`,
    {
      headers: { Authorization: `Bearer ${token}` },
      cache: "no-store",
    },
  );
  if (res.status === 403) throw new Error("forbidden");
  if (!res.ok) throw new Error(`trends returned ${res.status}`);
  return (await res.json()) as TrendsResponse;
}

export type RefreshRootCauseResult = {
  clusters: number;
  generated: number;
  skipped: number;
  failed: number;
};

// Precompute/refresh the Gen-AI root-cause narratives (compliance/admin). The
// gateway recomputes clusters, calls ai-service to narrate each, and caches.
export async function refreshRootCause(days = 30): Promise<RefreshRootCauseResult> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/analytics/root-cause/refresh?days=${days}`,
    { method: "POST", headers: { Authorization: `Bearer ${token}` }, cache: "no-store" },
  );
  if (res.status === 403) throw new Error("Only compliance/admin can refresh narratives");
  if (!res.ok) throw new Error(`root-cause refresh returned ${res.status}`);
  return (await res.json()) as RefreshRootCauseResult;
}

// ----- 4-eyes maker-checker ------------------------------------------------

export type FourEyesRequest = {
  id: string;
  ticket_id: string;
  ticket_no: string;
  action_type: string;
  action_payload: Record<string, unknown>;
  requested_by: string;
  status: string;
  requested_at: string;
};

export async function fetchFourEyes(status = "pending"): Promise<FourEyesRequest[]> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/four-eyes?status=${encodeURIComponent(status)}`,
    { headers: { Authorization: `Bearer ${token}` }, cache: "no-store" },
  );
  if (res.status === 403) throw new Error("forbidden");
  if (!res.ok) throw new Error(`four-eyes returned ${res.status}`);
  return ((await res.json()).requests ?? []) as FourEyesRequest[];
}

export async function requestFourEyes(
  ticketID: string,
  actionType: string,
  detail: string,
  amount?: number,
): Promise<void> {
  await postTicketAction(ticketID, "four-eyes", {
    action_type: actionType,
    detail,
    amount,
  });
}

export async function decideFourEyes(
  requestID: string,
  decision: "approve" | "deny",
  note?: string,
): Promise<void> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/four-eyes/${encodeURIComponent(requestID)}/decision`,
    {
      method: "POST",
      headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
      body: JSON.stringify({ decision, note }),
      cache: "no-store",
    },
  );
  if (res.status === 409) throw new Error("Already decided, or you are the maker (need a different approver)");
  if (res.status === 403) throw new Error("Only supervisor/compliance can decide");
  if (!res.ok) throw new Error(`decision returned ${res.status}`);
}

async function postTicketAction(
  ticketID: string,
  path: string,
  body: Record<string, unknown>,
): Promise<unknown> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/tickets/${encodeURIComponent(ticketID)}/${path}`,
    {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        "Content-Type": "application/json",
      },
      body: JSON.stringify(body),
      cache: "no-store",
    },
  );
  if (res.status === 403) throw new Error("You don't have permission for this action");
  if (!res.ok) throw new Error(`${path} returned ${res.status}`);
  return res.json();
}

// Manual reply: edit the AI draft or write fresh, then dispatch. mark_final
// resolves the ticket.
export async function sendManualReply(
  ticketID: string,
  body: string,
  opts: { markFinal?: boolean; baseDraftID?: string; channel?: string } = {},
): Promise<void> {
  await postTicketAction(ticketID, "reply", {
    body,
    mark_final: opts.markFinal ?? false,
    base_draft_id: opts.baseDraftID,
    channel: opts.channel,
  });
}

export async function addTicketNote(ticketID: string, body: string): Promise<void> {
  await postTicketAction(ticketID, "notes", { body });
}

// Check / uncheck a manual playbook step. Auto-signalled steps derive their
// state from ticket facts and don't use this.
export async function checkPlaybookStep(
  ticketID: string,
  stepKey: string,
  done: boolean,
  note?: string,
): Promise<void> {
  await postTicketAction(ticketID, `playbook/${encodeURIComponent(stepKey)}`, {
    done,
    note,
  });
}

// On-demand AI draft for the reply composer. Proxies to ai-service's drafter
// via the gateway and returns the text for the agent to edit. Surfaces the
// gateway's friendly message on error (e.g. no AI context yet).
export type AIDraft = {
  body: string;
  subject: string | null;
  language: string;
  confidence: number;
};

export async function draftReplyWithAI(
  ticketID: string,
  instruction?: string,
): Promise<AIDraft> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/tickets/${encodeURIComponent(ticketID)}/draft-reply`,
    {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        "Content-Type": "application/json",
      },
      body: JSON.stringify(instruction ? { instruction } : {}),
      cache: "no-store",
    },
  );
  if (!res.ok) {
    let message = `AI draft failed (${res.status})`;
    try {
      const err = (await res.json()) as { message?: string };
      if (err.message) message = err.message;
    } catch {
      /* non-JSON error body — keep the status message */
    }
    throw new Error(message);
  }
  return (await res.json()) as AIDraft;
}

export async function changeTicketStatus(
  ticketID: string,
  status: string,
  reason?: string,
): Promise<void> {
  await postTicketAction(ticketID, "status", { status, reason });
}

// ----- Agent workspace: assignment, claim-next, presence -------------------

export type Agent = {
  id: string;
  username: string;
  display_name: string;
  presence: string; // available | busy | away | offline
  capacity: number;
  workload: number;
};

export type Queue = {
  id: string;
  name: string;
  scope: string;
  branch_code: string | null;
  depth: number; // unassigned, claimable
  open_total: number;
};

export async function fetchAgents(): Promise<Agent[]> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/agents`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`agents returned ${res.status}`);
  return ((await res.json()) as { agents: Agent[] }).agents;
}

export async function fetchQueues(): Promise<Queue[]> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/queues`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`queues returned ${res.status}`);
  return ((await res.json()) as { queues: Queue[] }).queues;
}

export async function reassignTicket(
  ticketID: string,
  agentID: string,
  reason?: string,
): Promise<void> {
  await postTicketAction(ticketID, "reassign", { agent_id: agentID, reason });
}

export async function claimNext(
  queueID: string,
): Promise<{ ticket_id: string; ticket_no: string }> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/queues/${encodeURIComponent(queueID)}/claim-next`,
    { method: "POST", headers: { Authorization: `Bearer ${token}` }, cache: "no-store" },
  );
  if (res.status === 404) throw new Error("Queue is empty — no unassigned tickets");
  if (res.status === 403) throw new Error("You don't have permission to claim");
  if (!res.ok) throw new Error(`claim-next returned ${res.status}`);
  return (await res.json()) as { ticket_id: string; ticket_no: string };
}

export async function setPresence(status: string, capacity?: number): Promise<void> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/me/presence`, {
    method: "POST",
    headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
    body: JSON.stringify({ status, capacity }),
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`presence returned ${res.status}`);
}

// ----- RBI CMS two-way + monthly DSB return --------------------------------

export type RBICMSSubmission = {
  id: string;
  ticket_id: string;
  ticket_no: string;
  cms_submission_id: string | null;
  status: string;
  submitted_at: string;
  last_synced_at: string | null;
};

export type DSBReturn = {
  month: string;
  total_received: number;
  rbi_reportable: number;
  resolved: number;
  resolved_within_sla: number;
  pending: number;
  escalated_to_io: number;
  submitted_to_cms: number;
};

export async function fetchRBICMSSubmissions(): Promise<RBICMSSubmission[]> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/rbi-cms/submissions`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`rbi-cms submissions returned ${res.status}`);
  return ((await res.json()) as { submissions: RBICMSSubmission[] }).submissions;
}

export async function fetchDSBReturn(month?: string): Promise<DSBReturn> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const q = month ? `?month=${encodeURIComponent(month)}` : "";
  const res = await fetch(`${gatewayBase()}/v1/analytics/dsb-returns${q}`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`dsb-returns returned ${res.status}`);
  return (await res.json()) as DSBReturn;
}

export async function submitToRBICMS(ticketID: string): Promise<void> {
  await postTicketAction(ticketID, "rbi-cms/submit", {});
}

export async function syncRBICMS(submissionID: string): Promise<{ status: string }> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/rbi-cms/submissions/${encodeURIComponent(submissionID)}/sync`,
    { method: "POST", headers: { Authorization: `Bearer ${token}` }, cache: "no-store" },
  );
  if (!res.ok) throw new Error(`sync returned ${res.status}`);
  return (await res.json()) as { status: string };
}

export async function fetchTickets(
  query: TicketQuery = {},
): Promise<TicketListResponse> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const qs = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) {
    if (v !== undefined && v !== null && v !== "" && v !== false) {
      qs.set(k, String(v));
    }
  }
  const suffix = qs.toString() ? `?${qs}` : "";
  const res = await fetch(`${gatewayBase()}/v1/tickets${suffix}`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) {
    throw new Error(`gateway /v1/tickets returned ${res.status}`);
  }
  return (await res.json()) as TicketListResponse;
}

// ----- M14 — GET /v1/dashboard/summary ------------------------------------

export type DashboardKPIs = {
  tickets_opened_24h: number;
  tickets_opened_24_48h: number;
  tickets_resolved_24h: number;
  tickets_resolved_24_48h: number;
  awaiting_triage: number;
  escalated_open: number;
  sla_at_risk_count: number;
  active_incidents: number;
  class_a_24h: number;
  class_b_24h: number;
  class_c_24h: number;
  auto_resolved_24h: number;
};

export type DashboardSparklines = {
  opened_hourly: number[];
  resolved_hourly: number[];
};

export type SLAAtRiskRow = {
  id: string;
  ticket_no: string;
  status: string;
  severity: string | null;
  category: string | null;
  category_label: string | null;
  customer_phone: string | null;
  queue_name: string | null;
  branch_code: string | null;
  sla_resolution_deadline: string;
  minutes_left: number;
};

export type P0IncidentRow = {
  id: string;
  severity: "P0" | "P1" | "P2" | "P3" | "P4";
  status: string;
  affected_category: string | null;
  affected_product: string | null;
  geo_city: string | null;
  geo_state: string | null;
  affected_ticket_count: number;
  affected_customer_count: number;
  detected_at: string;
};

export type ActivityRow = {
  id: string;
  at: string;
  action: string;
  scope: string;
  actor_type: string;
  ticket_id: string | null;
  ticket_no: string | null;
  reason: string | null;
};

export type DashboardSummary = {
  generated_at: string;
  kpis: DashboardKPIs;
  sparklines: DashboardSparklines;
  sla_at_risk: SLAAtRiskRow[];
  p0_incidents: P0IncidentRow[];
  activity: ActivityRow[];
};

export async function fetchDashboardSummary(): Promise<DashboardSummary> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const res = await fetch(`${gatewayBase()}/v1/dashboard/summary`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) {
    throw new Error(`gateway /v1/dashboard/summary returned ${res.status}`);
  }
  return (await res.json()) as DashboardSummary;
}

export async function fetchTicket(id: string): Promise<TicketDetail | null> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const res = await fetch(`${gatewayBase()}/v1/tickets/${encodeURIComponent(id)}`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (res.status === 404) {
    return null;
  }
  if (!res.ok) {
    throw new Error(`gateway /v1/tickets/${id} returned ${res.status}`);
  }
  return (await res.json()) as TicketDetail;
}

// ----- M6 — DPDP erasure (Ops Spec §11.3) ----------------------------------

export type Role = "agent" | "supervisor" | "compliance" | "admin" | "ops";

export type MeResponse = {
  subject: string;
  username: string;
  email: string;
  roles: Role[];
  effective_role: Role | "";
};

export type ErasureRequest = {
  customer_id: string;
  cif: string | null;
  name: string | null;
  erasure_requested_at: string;
  erasure_completed_at: string | null;
  redaction_events: number;
};

type ErasureListResponse = {
  erasure_requests: ErasureRequest[];
  count: number;
};

export async function fetchMe(): Promise<MeResponse> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const res = await fetch(`${gatewayBase()}/v1/me`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) {
    throw new Error(`gateway /v1/me returned ${res.status}`);
  }
  return (await res.json()) as MeResponse;
}

// ----- M16 — incidents + compliance read endpoints ------------------------

export type IncidentListRow = {
  id: string;
  severity: "P0" | "P1" | "P2" | "P3" | "P4";
  status: "open" | "investigating" | "resolved" | "false_positive";
  affected_product: string | null;
  affected_category: string | null;
  geo_city: string | null;
  geo_state: string | null;
  affected_ticket_count: number;
  affected_customer_count: number;
  detection_method:
    | "geo_time_cluster"
    | "category_rate_anomaly"
    | "transaction_ref_overlap"
    | "manual"
    | null;
  detected_at: string;
  resolved_at: string | null;
  root_cause_hypothesis: string | null;
};

export type GeoBucket = {
  city: string;
  state: string;
  open: number;
  total: number;
  worst_severity: string;
};

export type IncidentListResponse = {
  incidents: IncidentListRow[];
  by_city: GeoBucket[];
  count: number;
};

export type IncidentTicketRow = {
  id: string;
  ticket_no: string;
  status: string;
  severity: string | null;
  category: string | null;
  opened_at: string;
  queue_name: string | null;
  branch_code: string | null;
};

export type IncidentDetail = IncidentListRow & {
  first_ticket_at: string | null;
  geo_pincode: string | null;
  resolution_notes: string | null;
  created_at: string;
  updated_at: string;
  affected_tickets: IncidentTicketRow[];
  playbook: Playbook | null;
  group_cosign_status: "none" | "pending" | "approved";
};

export async function fetchIncidents(
  status?: string,
): Promise<IncidentListResponse> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const url = new URL(`${gatewayBase()}/v1/incidents`);
  if (status) url.searchParams.set("status", status);
  const res = await fetch(url.toString(), {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`gateway /v1/incidents returned ${res.status}`);
  return (await res.json()) as IncidentListResponse;
}

export async function fetchIncident(id: string): Promise<IncidentDetail | null> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/incidents/${encodeURIComponent(id)}`,
    {
      headers: { Authorization: `Bearer ${token}` },
      cache: "no-store",
    },
  );
  if (res.status === 404) return null;
  if (!res.ok)
    throw new Error(`gateway /v1/incidents/${id} returned ${res.status}`);
  return (await res.json()) as IncidentDetail;
}

export type ResolveIncidentResult = {
  incident_id: string;
  tickets_resolved: number;
  tickets_failed: number;
  resolved_tickets: string[];
  failed_tickets?: string[];
};

// Bulk-resolve an incident: authors one narrative, fans it out as a
// personalised reply to every still-open linked ticket, marks the incident
// resolved. Gateway enforces supervisor/compliance.
export async function resolveIncident(
  id: string,
  narrative: string,
): Promise<ResolveIncidentResult> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/incidents/${encodeURIComponent(id)}/resolve`,
    {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ resolution_narrative: narrative }),
      cache: "no-store",
    },
  );
  if (res.status === 403) throw new Error("Only supervisor/compliance can resolve incidents");
  if (!res.ok) {
    // Surface the gateway's reason (e.g. fraud present, or co-sign needed).
    const msg = await res
      .json()
      .then((b) => (b as { message?: string }).message)
      .catch(() => null);
    throw new Error(msg || `resolve incident returned ${res.status}`);
  }
  return (await res.json()) as ResolveIncidentResult;
}

// Raise (and, for supervisor/compliance, self-approve) the bulk_group_reply
// co-sign that gates incident bulk-resolve. Returns the resulting status.
export async function requestGroupCosign(
  incidentID: string,
  approve = false,
  detail?: string,
): Promise<{ id: string; status: string }> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/incidents/${encodeURIComponent(incidentID)}/four-eyes`,
    {
      method: "POST",
      headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
      body: JSON.stringify({ approve, detail }),
      cache: "no-store",
    },
  );
  if (res.status === 403) throw new Error("You don't have permission to co-sign");
  if (!res.ok) throw new Error(`co-sign returned ${res.status}`);
  return (await res.json()) as { id: string; status: string };
}

// Manually move an incident through its lifecycle (supervisor/compliance only).
export async function changeIncidentStatus(
  incidentID: string,
  status: string,
): Promise<void> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/incidents/${encodeURIComponent(incidentID)}/status`,
    {
      method: "POST",
      headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
      body: JSON.stringify({ status }),
      cache: "no-store",
    },
  );
  if (res.status === 403) throw new Error("Only supervisor/compliance can change incident status");
  if (!res.ok) throw new Error(`incident status returned ${res.status}`);
}

export type AuditPageRow = {
  id: string;
  at: string;
  scope: string;
  action: string;
  actor_type: string;
  actor_id: string | null;
  reason: string | null;
  ticket_id: string | null;
  ticket_no: string | null;
  prev_hash: string;
  this_hash: string;
};

export type AuditPageResponse = {
  events: AuditPageRow[];
  page: number;
  page_size: number;
  total: number;
};

export async function fetchAuditPage(
  page: number,
  pageSize = 50,
): Promise<AuditPageResponse> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const url = new URL(`${gatewayBase()}/v1/compliance/audit`);
  url.searchParams.set("page", String(page));
  url.searchParams.set("page_size", String(pageSize));
  const res = await fetch(url.toString(), {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok)
    throw new Error(`gateway /v1/compliance/audit returned ${res.status}`);
  return (await res.json()) as AuditPageResponse;
}

export type IOReviewQueueRow = {
  id: string;
  ticket_id: string;
  ticket_no: string;
  category: string | null;
  severity: string | null;
  decision: "pending" | "upheld" | "reversed" | "partially_reversed" | null;
  requested_at: string;
  decided_at: string | null;
  customer_notified_at: string | null;
  rationale: string | null;
};

export type IOReviewListResponse = {
  reviews: IOReviewQueueRow[];
  count: number;
};

export type PublicComplaintStatus = {
  ticket_no: string;
  status: string;
  opened_at: string;
  resolved_at: string | null;
  resolution_deadline: string | null;
  rbi_reportable: boolean;
};

// Unauthenticated — used by the public /status page. Deliberately does NOT
// attach a bearer token. Returns null when nothing matches (generic 404).
export async function fetchPublicComplaintStatus(
  ref: string,
  phoneLast4: string,
): Promise<PublicComplaintStatus | null> {
  const url = new URL(`${gatewayBase()}/v1/public/complaint-status`);
  url.searchParams.set("ref", ref);
  url.searchParams.set("phone_last4", phoneLast4);
  const res = await fetch(url.toString(), { cache: "no-store" });
  if (res.status === 404) return null;
  if (!res.ok) throw new Error(`status lookup returned ${res.status}`);
  return (await res.json()) as PublicComplaintStatus;
}

export type BulkStatusResult = {
  updated: string[];
  blocked: string[];
  failed: string[];
};

export async function bulkChangeStatus(
  ticketIds: string[],
  status: string,
  reason?: string,
): Promise<BulkStatusResult> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/tickets/bulk-status`, {
    method: "POST",
    headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
    body: JSON.stringify({ ticket_ids: ticketIds, status, reason }),
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`bulk-status returned ${res.status}`);
  return (await res.json()) as BulkStatusResult;
}

export type ModelInventoryRow = {
  component: "triage" | "agent" | "draft";
  model_name: string;
  model_version: string;
  prompt_version: string;
  provider: string;
  usage_count: number;
};

export type AIGovernance = {
  models: ModelInventoryRow[];
  learning: {
    total_drafts: number;
    edited_drafts: number;
    edit_rate: number;
    by_kind: { edit_kind: string; count: number }[];
  };
};

export async function fetchAIGovernance(): Promise<AIGovernance> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/compliance/ai-governance`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`ai-governance returned ${res.status}`);
  return (await res.json()) as AIGovernance;
}

export type ReplyTemplate = {
  id: string;
  title: string;
  category: string | null;
  language: string;
  body: string;
};

export async function fetchReplyTemplates(category?: string): Promise<ReplyTemplate[]> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const url = new URL(`${gatewayBase()}/v1/reply-templates`);
  if (category) url.searchParams.set("category", category);
  const res = await fetch(url.toString(), {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`reply-templates returned ${res.status}`);
  const data = (await res.json()) as { templates: ReplyTemplate[] };
  return data.templates ?? [];
}

export async function decideIOReview(
  reviewID: string,
  decision: "upheld" | "reversed" | "partially_reversed",
  opts?: { rationale?: string; notifyCustomer?: boolean },
): Promise<void> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/compliance/io-reviews/${encodeURIComponent(reviewID)}/decision`,
    {
      method: "POST",
      headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
      body: JSON.stringify({
        decision,
        rationale: opts?.rationale,
        notify_customer: opts?.notifyCustomer,
      }),
      cache: "no-store",
    },
  );
  if (res.status === 409) throw new Error("Review not found or already decided");
  if (res.status === 403) throw new Error("Only compliance can record an IO decision");
  if (!res.ok) throw new Error(`io decision returned ${res.status}`);
}

export async function fetchIOReviews(
  decision?: string,
): Promise<IOReviewListResponse> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const url = new URL(`${gatewayBase()}/v1/compliance/io-reviews`);
  if (decision) url.searchParams.set("decision", decision);
  const res = await fetch(url.toString(), {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok)
    throw new Error(`gateway /v1/compliance/io-reviews returned ${res.status}`);
  return (await res.json()) as IOReviewListResponse;
}

export async function fetchErasureRequests(): Promise<ErasureListResponse> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const res = await fetch(`${gatewayBase()}/v1/compliance/erasure-requests`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) {
    throw new Error(`gateway /v1/compliance/erasure-requests returned ${res.status}`);
  }
  return (await res.json()) as ErasureListResponse;
}

// ai-service base URL — the dashboard's server components call ai-service
// for the agent/drafter/annexure endpoints. In Docker the service name is
// `ai-service:8000`; on the host it's `localhost:8000`.
function aiServiceBase(): string {
  return process.env.AI_SERVICE_BASE_URL ?? "http://ai-service:8000";
}

export async function generateAnnexure(ticketId: string): Promise<void> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const res = await fetch(
    `${aiServiceBase()}/v1/tickets/${encodeURIComponent(ticketId)}/annexure-a`,
    {
      method: "POST",
      headers: { Authorization: `Bearer ${token}` },
      cache: "no-store",
    },
  );
  if (!res.ok) {
    throw new Error(`annexure-a generate returned ${res.status}`);
  }
}

export async function downloadAnnexure(reportId: string): Promise<{
  bytes: ArrayBuffer;
  contentType: string;
  filename: string;
}> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const res = await fetch(
    `${aiServiceBase()}/v1/annexure-a/${encodeURIComponent(reportId)}/download`,
    {
      headers: { Authorization: `Bearer ${token}` },
      cache: "no-store",
    },
  );
  if (!res.ok) {
    throw new Error(`annexure-a download returned ${res.status}`);
  }
  const bytes = await res.arrayBuffer();
  const contentType = res.headers.get("content-type") ?? "application/pdf";
  const disp = res.headers.get("content-disposition") ?? "";
  const match = /filename="([^"]+)"/.exec(disp);
  const filename = match ? match[1] : `annexure-a-${reportId}.pdf`;
  return { bytes, contentType, filename };
}

// Attachment viewer — pulls a complaint attachment through the gateway with
// the session's bearer token. Mirrors downloadAnnexure; the /api/attachments
// route handler re-streams the bytes to the browser.
export async function downloadAttachment(uri: string): Promise<{
  bytes: ArrayBuffer;
  contentType: string;
  filename: string;
}> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const res = await fetch(
    `${gatewayBase()}/v1/attachments/download?uri=${encodeURIComponent(uri)}`,
    { headers: { Authorization: `Bearer ${token}` }, cache: "no-store" },
  );
  if (!res.ok) {
    throw new Error(`attachment download returned ${res.status}`);
  }
  const bytes = await res.arrayBuffer();
  const contentType =
    res.headers.get("content-type") ?? "application/octet-stream";
  const disp = res.headers.get("content-disposition") ?? "";
  const match = /filename="([^"]+)"/.exec(disp);
  const filename = match ? match[1] : "attachment";
  return { bytes, contentType, filename };
}

// M18: HITL send. Gateway proxies to notification-dispatcher; the response
// is idempotent (re-clicks return the existing outbound_messages row).
export type SendDraftResponse = {
  ticket_id: string;
  draft_id: string;
  outbound_message_id: string;
  status: "sent" | "failed" | "already_sent";
  external_message_id?: string;
  already_sent: boolean;
  error_code?: string;
  error_message?: string;
};

export async function sendDraft(
  ticketId: string,
  opts: { markFinal?: boolean; draftId?: string } = {},
): Promise<SendDraftResponse> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const res = await fetch(
    `${gatewayBase()}/v1/tickets/${encodeURIComponent(ticketId)}/send-draft`,
    {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        "Content-Type": "application/json",
      },
      body: JSON.stringify({
        mark_final: Boolean(opts.markFinal),
        draft_id: opts.draftId ?? "",
      }),
      cache: "no-store",
    },
  );
  if (!res.ok && res.status !== 200 && res.status !== 201) {
    throw new Error(`send-draft returned ${res.status}`);
  }
  return (await res.json()) as SendDraftResponse;
}

// M20: branch walk-in intake. Gateway gates on agent/supervisor/compliance
// roles and forwards the JWT subject as recorded_by — no client trust.
export type WalkInAttachmentRef = {
  attachment_ref: string;
  filename: string;
  content_type: string;
};

export type WalkInRequest = {
  customer: {
    phone?: string;
    email?: string;
    account_number?: string;
    name?: string;
  };
  complaint_text: string;
  language?: string;
  branch_code?: string;
  // P1b — references to blobs already streamed via uploadWalkInAttachment.
  attachments?: WalkInAttachmentRef[];
};

export type WalkInResponse = {
  status: string;
  channel_message_id: string;
};

export async function submitWalkIn(req: WalkInRequest): Promise<WalkInResponse> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const res = await fetch(`${gatewayBase()}/v1/walk-in/intake`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${token}`,
      "Content-Type": "application/json",
    },
    body: JSON.stringify(req),
    cache: "no-store",
  });
  if (!res.ok) {
    let detail = `walk-in/intake returned ${res.status}`;
    try {
      const body = await res.json();
      if (body?.error_code) {
        detail += ` (${body.error_code})`;
      }
    } catch {
      /* non-json body — keep default detail */
    }
    throw new Error(detail);
  }
  return (await res.json()) as WalkInResponse;
}

// P1b — stream a single file to the gateway's staging route. The gateway
// stores it under attachments/_staging/<uuid> in MinIO and returns the ref
// the caller must include on the intake JSON. The 10 MB cap is enforced
// server-side; client-side validation is purely a UX nicety.
export type UploadAttachmentResponse = {
  attachment_ref: string;
  filename: string;
  content_type: string;
  size_bytes: number;
};

export async function uploadWalkInAttachment(
  file: File,
): Promise<UploadAttachmentResponse> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const form = new FormData();
  form.append("file", file, file.name);
  const res = await fetch(`${gatewayBase()}/v1/walk-in/attachment`, {
    method: "POST",
    headers: { Authorization: `Bearer ${token}` },
    body: form,
    cache: "no-store",
  });
  if (!res.ok) {
    let detail = `walk-in/attachment returned ${res.status}`;
    try {
      const body = await res.json();
      if (body?.error_code) detail += ` (${body.error_code})`;
    } catch {
      /* non-json body */
    }
    throw new Error(detail);
  }
  return (await res.json()) as UploadAttachmentResponse;
}

export async function requestErasure(customerId: string): Promise<void> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const res = await fetch(
    `${gatewayBase()}/v1/customers/${encodeURIComponent(customerId)}/erasure-request`,
    {
      method: "POST",
      headers: { Authorization: `Bearer ${token}` },
      cache: "no-store",
    },
  );
  if (!res.ok) {
    throw new Error(`erasure-request returned ${res.status}`);
  }
}

// ----- Admin: demo-customer setup ------------------------------------------
// Enter the real people a live demo runs on (named, non-stub customers wired
// to their phone/email). Admin-gated end to end; snapshot to a seed file with
// `make export-customers`.

export type AdminBranch = {
  id: string;
  code: string;
  name: string;
  city: string;
  state: string;
};

export type DemoIdentity = { type: "phone" | "email"; value: string };
// Slice 3: operator-entered demo account → mock_accounts (balance in rupees).
export type DemoAccount = { account_number: string; account_type: string; balance_rupees: number };

export type DemoCustomer = {
  id: string;
  cif: string;
  name: string;
  tier: CustomerTier;
  home_branch_code: string | null;
  home_branch_name: string | null;
  home_city: string | null;
  identities: DemoIdentity[];
  accounts: DemoAccount[];
};

export type DemoCustomerRequest = {
  cif?: string;
  name: string;
  tier: CustomerTier;
  home_branch_code: string;
  identities: DemoIdentity[];
  accounts: DemoAccount[];
};

export async function fetchAdminBranches(): Promise<AdminBranch[]> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/admin/branches`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`admin/branches returned ${res.status}`);
  return ((await res.json()).branches ?? []) as AdminBranch[];
}

export async function fetchDemoCustomers(): Promise<DemoCustomer[]> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/admin/customers`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`admin/customers returned ${res.status}`);
  return ((await res.json()).customers ?? []) as DemoCustomer[];
}

// errorDetail pulls the gateway's structured error_code onto a thrown message
// so the form can surface "cif_taken", "invalid_branch", etc.
async function errorDetail(res: Response, fallback: string): Promise<string> {
  let detail = `${fallback} returned ${res.status}`;
  try {
    const body = await res.json();
    if (body?.error_code) detail += ` (${body.error_code})`;
  } catch {
    /* non-json body */
  }
  return detail;
}

export async function createDemoCustomer(
  req: DemoCustomerRequest,
): Promise<{ id: string; cif: string }> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/admin/customers`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${token}`,
      "Content-Type": "application/json",
    },
    body: JSON.stringify(req),
    cache: "no-store",
  });
  if (!res.ok) throw new Error(await errorDetail(res, "admin/customers"));
  return (await res.json()) as { id: string; cif: string };
}

export async function updateDemoCustomer(
  id: string,
  req: DemoCustomerRequest,
): Promise<{ id: string }> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/admin/customers/${encodeURIComponent(id)}`,
    {
      method: "PUT",
      headers: {
        Authorization: `Bearer ${token}`,
        "Content-Type": "application/json",
      },
      body: JSON.stringify(req),
      cache: "no-store",
    },
  );
  if (!res.ok) throw new Error(await errorDetail(res, "admin/customers"));
  return (await res.json()) as { id: string };
}

export async function deleteDemoCustomer(id: string): Promise<void> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/admin/customers/${encodeURIComponent(id)}`,
    {
      method: "DELETE",
      headers: { Authorization: `Bearer ${token}` },
      cache: "no-store",
    },
  );
  if (!res.ok) throw new Error(await errorDetail(res, "admin/customers"));
}

// ----- Admin user management -----------------------------------------------

export type AdminUser = {
  id: string;
  username: string;
  display_name: string;
  email: string;
  status: string;
  last_login_at: string | null;
  roles: string[];
};

export type CreateUserRequest = {
  email: string;
  display_name: string;
  role: Role;
  password: string;
  // Agent-only placement (server ignores for other roles). Defaults applied
  // server-side; the form ships them pre-filled.
  queues?: string[]; // agent_queues.id
  skill_level?: number; // 1..5
  presence_status?: "available" | "busy" | "away" | "offline";
  capacity?: number;
};

export async function fetchUsers(): Promise<AdminUser[]> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/admin/users`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`admin/users returned ${res.status}`);
  return ((await res.json()).users ?? []) as AdminUser[];
}

export type AuthEvent = {
  id: string;
  at: string;
  type: string;
  success: boolean;
  username: string;
  display_name: string;
  ip: string;
  user_agent: string;
  failure_reason: string;
};

export async function fetchAuthEvents(limit = 100): Promise<AuthEvent[]> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/auth-events?limit=${limit}`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`auth-events returned ${res.status}`);
  return ((await res.json()).auth_events ?? []) as AuthEvent[];
}

export async function createUser(
  req: CreateUserRequest,
): Promise<{ id: string; username: string; role: string }> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/admin/users`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${token}`,
      "Content-Type": "application/json",
    },
    body: JSON.stringify(req),
    cache: "no-store",
  });
  if (!res.ok) throw new Error(await errorDetail(res, "admin/users"));
  return (await res.json()) as { id: string; username: string; role: string };
}

export async function deleteUser(id: string): Promise<void> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/admin/users/${encodeURIComponent(id)}`, {
    method: "DELETE",
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(await errorDetail(res, "admin/users"));
}

export async function setUserStatus(
  id: string,
  status: "active" | "disabled",
): Promise<void> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/admin/users/${encodeURIComponent(id)}/status`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${token}`,
      "Content-Type": "application/json",
    },
    body: JSON.stringify({ status }),
    cache: "no-store",
  });
  if (!res.ok) throw new Error(await errorDetail(res, "admin/users"));
}

export async function changeUserPassword(id: string, password: string): Promise<void> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/admin/users/${encodeURIComponent(id)}/password`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${token}`,
      "Content-Type": "application/json",
    },
    body: JSON.stringify({ password }),
    cache: "no-store",
  });
  if (!res.ok) throw new Error(await errorDetail(res, "admin/users"));
}

// ----- Analytics BI layer (filter / drill / export) ------------------------

export type DimOption = { value: string; label: string; group?: string };
export type AnalyticsDimensions = {
  states: DimOption[];
  cities: DimOption[];
  branches: DimOption[];
  categories: DimOption[];
  channels: DimOption[];
  severities: DimOption[];
  tiers: DimOption[];
  agents: DimOption[];
};

export type ScopeKPIs = {
  generated_at: string;
  window_days: number;
  total: number;
  resolved: number;
  customers: number;
  breached_pct: number;
  negative_pct: number;
  avg_resolution_hours: number;
  wealth_vip: number;
};

export type BreakdownRow = { key: string; label: string; count: number };
export type BreakdownResponse = {
  generated_at: string;
  group_by: string;
  window_days: number;
  total: number;
  rows: BreakdownRow[];
};

async function analyticsGet<T>(path: string): Promise<T> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}${path}`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`${path} returned ${res.status}`);
  return (await res.json()) as T;
}

export function fetchAnalyticsDimensions(): Promise<AnalyticsDimensions> {
  return analyticsGet<AnalyticsDimensions>("/v1/analytics/dimensions");
}

// Typeahead customer search (name or CIF). Server-side; reached from the
// browser via the /api/analytics/customers proxy route.
export function searchCustomers(q: string): Promise<DimOption[]> {
  return analyticsGet<DimOption[]>(
    `/v1/analytics/customers/search?q=${encodeURIComponent(q)}`,
  );
}

export function fetchScopeKPIs(f: AnalyticsFilters): Promise<ScopeKPIs> {
  return analyticsGet<ScopeKPIs>(`/v1/analytics/scope?${toQuery(f)}`);
}

export function fetchBreakdown(
  f: AnalyticsFilters,
  groupBy: string,
): Promise<BreakdownResponse> {
  const q = toQuery(f);
  return analyticsGet<BreakdownResponse>(
    `/v1/analytics/breakdown?group_by=${encodeURIComponent(groupBy)}${q ? `&${q}` : ""}`,
  );
}

export type ScopeTicket = {
  ticket_no: string;
  opened_at: string;
  resolved_at: string;
  category: string;
  severity: string;
  status: string;
  channel: string;
  sentiment: string;
  description: string;
};
export type ScopeTicketsResponse = {
  generated_at: string;
  customer_name: string;
  rows: ScopeTicket[];
};

export function fetchScopeTickets(
  f: AnalyticsFilters,
): Promise<ScopeTicketsResponse> {
  return analyticsGet<ScopeTicketsResponse>(`/v1/analytics/tickets?${toQuery(f)}`);
}

// Streams the filtered CSV from the gateway (server-side, with the session
// token). Used by the /api/analytics/export route handler — the browser can't
// reach the gateway directly and we must not leak the Dex JWT client-side.
export async function downloadAnalyticsCSV(
  query: string,
): Promise<{ bytes: ArrayBuffer; filename: string }> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(
    `${gatewayBase()}/v1/analytics/export.csv${query ? `?${query}` : ""}`,
    { headers: { Authorization: `Bearer ${token}` }, cache: "no-store" },
  );
  if (!res.ok) throw new Error(`export returned ${res.status}`);
  const cd = res.headers.get("content-disposition") ?? "";
  const filename = cd.match(/filename="(.+?)"/)?.[1] ?? "samadhan-complaints.csv";
  return { bytes: await res.arrayBuffer(), filename };
}

