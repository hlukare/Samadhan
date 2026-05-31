// Server-side gateway client. Used only from Server Components / route handlers;
// `API_BASE_URL` points to the gateway's docker-network name and is NOT exposed
// to the browser.

import { getServerSession } from "next-auth";

import { authOptions } from "@/lib/auth";

export type ResolutionClass = "A" | "B" | "C";

export type CustomerTier = "STANDARD" | "WEALTH" | "VIP";
export type QueueScope = "central" | "branch" | "regional" | "zonal" | "ho";

export type TicketRow = {
  id: string;
  ticket_no: string;
  status: string;
  category: string | null;
  category_label: string | null;
  resolution_class: ResolutionClass | null;
  product: string | null;
  severity: string | null;
  sentiment: string | null;
  rbi_reportable: boolean;
  opened_at: string;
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
    | "ivr_callback";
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
  attachments?: unknown[] | null;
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

export type TicketDetail = TicketRow & {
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
};


type TicketListResponse = {
  tickets: TicketRow[];
  count: number;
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

export async function fetchHeatmap(): Promise<HeatmapResponse> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/analytics/heatmap`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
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
export type ReportsResponse = {
  generated_at: string;
  window_days: number;
  aging: AgingBucket[];
  sla_compliance: SLACompliance;
  fcr: FCRStats;
  agents: AgentProductivity[];
};

export async function fetchReports(days = 30): Promise<ReportsResponse> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/analytics/reports?days=${days}`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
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

export async function fetchTrends(days = 30): Promise<TrendsResponse> {
  const token = await bearer();
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/analytics/trends?days=${days}`, {
    headers: { Authorization: `Bearer ${token}` },
    cache: "no-store",
  });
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

export async function fetchTickets(): Promise<TicketListResponse> {
  const token = await bearer();
  if (!token) {
    throw new Error("unauthenticated");
  }
  const res = await fetch(`${gatewayBase()}/v1/tickets`, {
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
  if (!res.ok) throw new Error(`resolve incident returned ${res.status}`);
  return (await res.json()) as ResolveIncidentResult;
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
