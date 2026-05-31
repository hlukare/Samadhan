# SAMADHAN — Operations Spec

> **Purpose:** the runtime authority for *how* the platform behaves. Master Plan owns the *what* and *why* (vision, USPs, schema, auth, compliance). This document owns the operational rules every service must honour.
>
> **Audience:** engineers writing code; reviewers checking PRs; AI assistants making changes that touch ingestion, dedup, triage, routing, escalation, or resolution.
>
> **Status:** approved. Schema deltas (Appendix A) to be applied to `contracts/schema.sql` when implementation begins.

---

## Table of Contents

1. [Ingest](#1-ingest)
2. [Identify](#2-identify)
3. [Dedup & Unify](#3-dedup--unify)
4. [Triage](#4-triage)
5. [Resolution Classes](#5-resolution-classes)
6. [Confidence & Auto-send Gate](#6-confidence--auto-send-gate)
7. [Assignment (Routing Matrix)](#7-assignment-routing-matrix)
8. [Escalation](#8-escalation)
9. [Personalised Reply Assembly](#9-personalised-reply-assembly)
10. [Close / Reopen / Learn](#10-close--reopen--learn)
11. [Cross-cutting](#11-cross-cutting)
12. [Operational Cases (10 walkthroughs)](#12-operational-cases)
13. [Appendix A — Schema Deltas](#appendix-a--schema-deltas)
14. [Appendix B — Decision Log](#appendix-b--decision-log)

---

## 1. Ingest

| Rule | Detail |
|---|---|
| Idempotency | Every raw event carries `dedup_key = sha256(channel + external_message_id)`. Insert-or-skip on `complaints_raw_dedup`. Re-deliveries become no-ops. |
| Intent gate | Before any ticket is created, classify the inbound as `complaint` · `service_request` · `spam` · `auto_reply`. Only `complaint` flows down the pipeline. |
| Service requests | Logged to `service_requests`; answered directly by AI (read-only tool calls), never become tickets. |
| Spam cap | 10 raw events / 5 min / sender → excess routed to `complaints_shadow` for review; no ticket created. |
| Auto-replies | Detected by header (`Auto-Submitted: auto-replied`, `X-Autoreply`) and body signatures ("out of office", "automatic reply"); dropped to shadow. |
| Attachments | 10 MB cap, whitelist `[pdf, jpg, png, mp3, mp4]`, scanned via ClamAV sidecar, rejected silently with a customer-facing ack. |
| WhatsApp 24 h window | Outbound proactive replies outside the customer-service window must use a pre-approved Meta template; `outbound_messages.template_id` set accordingly. |

## 2. Identify

| Rule | Detail |
|---|---|
| Assurance tiers | `ANONYMOUS` (no CIF) · `STUB` (CIF guessed via identity match) · `VERIFIED` (OTP confirmed). Set on every `channel_touch`. |
| Stubs allowed | Non-customer complaints (e.g. fraud at a UBI ATM by a non-UBI customer) attach to a stub `customers` row (`is_stub=true`, `cif=null`). |
| Resolution order | (i) exact match on `identities(type,value)` → (ii) mock CRM lookup → (iii) create stub. |
| Multi-CIF | If multiple CIFs match a phone/email, pick most-recently-active and set `tickets.ambiguous_identity=true`; supervisor reviews before VERIFIED is granted. |
| Stub merge race | `identities(type, value)` is `UNIQUE`. Concurrent inserts: one wins; the loser inherits the winner's `customer_id`. Both raw events attach to the same ticket downstream via dedup. |

## 3. Dedup & Unify

**Search scope:** OPEN tickets only, same `customer_id`, opened within the last **14 days**.

**Rule precedence (top wins):**

1. **Explicit reference** — customer message contains an existing ticket no (e.g. `SAM-2026-000123`) → touch on that ticket.
2. **Active channel thread** — same channel + same `external_thread_id` within 14 d → touch.
3. **Intent overlap ≥ 0.85** — cosine over the *intent vector* (built from triage tags, not raw text) → touch.
4. **Partial overlap 0.55–0.85, same category** — touch + append to `tickets.secondary_intents[]`.
5. **Partial overlap 0.55–0.85, different category** — create **child ticket**, link via `parent_ticket_id`. Both render in a single 360 view.
6. **No match** — fall through to reopen lookup (§10) or create new ticket.

**Guards:**

- Cosine < 0.70 AND prior ticket has an assigned agent → merge requires supervisor co-sign.
- AI never silently merges. Every merge decision writes `audit_events` with the rule that fired.
- Closed tickets are never touched by dedup. They fall to §10's reopen lookup.

## 4. Triage

| Rule | Detail |
|---|---|
| Multi-label | `triage` produces `primary_intent`, `secondary_intents[]`, `categories[]`. |
| RBI-reportable | **Rule-driven, not model-driven.** Decided by `category × monetary_value × time_since_incident × customer_keywords` (Ombudsman, RBI, consumer court). Model proposes; rule decides. |
| Severity | Objective bucket: `₹ amount × VIP/tier × fraud_flag × regulator_flag × repeat_offender`. Customer-stated urgency is one feature, never decisive. |
| Adversarial robustness | Keyword triggers (`fraud`, `RBI`, `Ombudsman`) raise the severity *floor*, never the ceiling; they do not bypass classification. |
| Promised TAT | Computed at triage-end from `sla_policies` for the resolved `(category, severity, channel)` tuple. Written to `tickets.sla_deadline` and to `promised_actions` when the AI/agent commits a specific deferred action. |

## 5. Resolution Classes

Every category in `complaint_categories` carries one of three classes that gates everything downstream.

| Class | Behaviour | Examples |
|---|---|---|
| **A — Auto-resolvable** | AI loop attempts resolution; reply is informational only. | Balance enquiry, txn status, IFSC lookup, branch hours, statement download |
| **B — Auto-ack + ops action** | AI confirms receipt + emits a Kafka `ops.action.requested` event; a separate mocked ops actioner closes it after authorisation. | UPI dispute chargeback, card block, NEFT trace, beneficiary registration, cheque-book request |
| **C — Always HITL** | AI never sends outbound; draft visible to specialists only. | Fraud, KYC change, deceased account, court order, regulator-named, harassment by staff, legal-threat |

**Hard rule:** AI never moves money. AI may *request* a money-moving action via an ops event; the action is executed only after a human (mocked for demo) authorises it.

## 6. Confidence & Auto-send Gate

**Single score** `auto_send_score ∈ [0,1]` produced by the agent loop, combined with a deterministic hard-block list.

Auto-send fires iff **all** of:

- `auto_send_score ≥ 0.85`
- Category is **Class A**
- No keyword in the hard-block list (`fraud`, `Ombudsman`, `RBI`, `consumer court`, `legal notice`, `deceased`, `court`)
- Customer assurance tier is `VERIFIED`, OR the reply is purely informational (no PII echoed back)

Otherwise → HITL queue.

## 7. Assignment (Routing Matrix)

| Class | Initial queue | Escalation path |
|---|---|---|
| **A** | Central contact-centre, skill-matched | Supervisor → Ops Manager |
| **B** | Home-branch queue (from `customers.home_branch_id`) | Branch Mgr → RO Nodal → ZO Nodal → Principal Nodal Officer → Internal Ombudsman |
| **C** | Central specialist queue (Fraud, KYC, Legal) | Specialist Lead → Compliance → Principal Nodal Officer → Internal Ombudsman |
| **VIP override** | Wealth queue (per branch, separate `skill_tag=wealth`) | Wealth Lead → RO Nodal → … |

**Algorithm — pull-from-top, not free-grab:**

1. Tickets sit in their queue ordered by `priority DESC, opened_at ASC`.
2. Agent clicks "next ticket" → top of *their* queue is locked to them for 30 min idle.
3. Skill match via `queue_memberships.skill_level`. Fall-through to lower skill if no higher-skill agent is online.
4. Each queue has a `shift_window`. Off-hours, P0/P1 tickets page on-call; P2+ wait.
5. Anti-cherry-pick: agents cannot pick non-top tickets. Supervisor can manual-assign.
6. Agent away/sick → tickets auto-return to queue at original priority.

`agent_queues` carries `scope ∈ {central, branch, regional, zonal, ho}` plus `branch_id`, `region_id` foreign keys.

## 8. Escalation

**Ladder:** `agent → senior_agent → supervisor → ops_manager → compliance → branch_head → internal_ombudsman → (external RBI Banking Ombudsman)`

**Triggers — any one fires:**

- SLA 75% consumed
- Customer explicitly requests supervisor, or threatens legal/consumer-court action
- Class C ticket unpicked for > 15 min
- `auto_send_score < 0.5` on the AI loop
- Regulator-named keyword present
- Ticket reopened 2+ times
- Internal Ombudsman is auto-invoked when the bank's final response is rejected by the customer

**SLA clock pauses only when the customer is the blocker** (we asked for info, awaiting reply). Never on internal handoffs.

**4-eyes (supervisor co-sign) required on:**

- Manual ticket merge that overrides an AI dedup decision
- Close-without-reply
- Edit of an audit-log redaction
- Any refund or money-movement **> ₹50,000**
- Auto-send approval for a borderline Class B ticket

## 9. Personalised Reply Assembly

Replies are **template-assembled, never one-shot LLM generation**.

For each outbound the agent loop builds:

1. **Salutation** — `name` from CIF, `language` from `customers.preferred_language`.
2. **Acknowledgement** — one line: ticket no + the customer's own words summarised.
3. **Body** — RAG-grounded category template; slots filled with retrieved circular passages.
4. **Facts** — last txn ref / amount / date pulled at draft time via tool (never LLM memory).
5. **Promise** — if a deferred action is committed, explicit date — written to `promised_actions`.
6. **Citation** — RBI circular paragraph anchor.
7. **Channel-adapted close** — signature + regulatory disclaimer per channel.

**Length caps:** WhatsApp 600 chars · SMS 320 chars (truncate + "see email") · Email unlimited · Twitter DM 1000 chars · RBI CMS = Annexure-A format.

**Surge handling:** the parent incident holds the resolution narrative. Each child ticket still produces its own templated reply with the customer's name, txn ref, and preferred channel/language interpolated. No `Dear customer` broadcasts.

## 10. Close / Reopen / Learn

| State change | Rule |
|---|---|
| Auto-close | 7 days after the resolution reply, no further customer message. |
| Explicit close | Customer message containing "thanks", "resolved", "ok" (intent-classified as `closure_ack`). |
| Reopen ≤ 7 d | Same ticket; append touch; status flips back to `in_progress`. |
| Reopen 7 d – 30 d | Same ticket; reopen allowed (RBI IO scheme window). |
| Re-contact > 30 d | New ticket; `related_ticket_id` points to old; fresh RBI 30 d clock. |
| Feedback | Single 1–5 prompt 24 h after close. Never auto-followup if no response. |
| Learn | Agent edits to AI drafts captured to `draft_edits`. Weekly batch reviewed by the Intelligence dev; corrections labelled for the future fine-tune corpus. **No online learning.** |

## 11. Cross-cutting

### 11.1 PII visibility matrix

| Role | Sees |
|---|---|
| `agent` | Masked PAN/Aadhaar; full account no only on tickets assigned to them; no audit log |
| `supervisor` | + audit log scoped to their team |
| `compliance` | + full audit log; unmasked PII gated by 4-eyes |
| `admin` | System config only; no PII access by default |

### 11.2 Backpressure

- AI service queue depth > 1000 → drop the draft step, classification-only mode until depth recovers.
- Notification dispatcher rate-limited per channel; over-cap → in-memory queue + spill to Redis.
- Surge detector bypasses per-ticket AI loop and switches to incident-first handling earlier.

### 11.3 DPDP erasure

`customers.erasure_requested_at` is set on a verified erasure request. After the legal-hold window expires, a scheduled job redacts PII across `tickets`, `channel_touches`, `outbound_messages`. `audit_events` keeps the hash chain intact via tombstone events that record the redaction without the redacted content.

### 11.4 Always-on guarantees

- Every state transition writes `audit_events` (SHA-256 hash-chained, append-only).
- Every LLM call logged in `llm_call_log` (model, prompt hash, tokens, latency, cost).
- Every outbound carries an `idempotency_key`; double-send is impossible.
- Every Kafka event carries `trace_id`, `correlation_id`, `causation_id`; every log line carries `trace_id`.

---

## 12. Operational Cases

Each case follows the canonical pipeline:

```
INGEST → IDENTIFY → DEDUP → TRIAGE → ROUTE → RESOLVE → DISPATCH → CLOSE
```

Only the branches differ.

### Case 1 — UPI dispute (Class B, branch-actionable)

WhatsApp message → idempotent insert · intent=complaint · CIF resolved + OTP VERIFIED · no open ticket on UPI in 14 d → new ticket `SAM-2026-000123` · triage `category=upi_dispute · severity=P1 · class=B · rbi_reportable=YES` · agent loop calls `check_transaction(rrn)` (failed at beneficiary) and `retrieve_policy(upi)` (cites RBI MD Para 7.2) · emits `ops.action.requested` event `kind=chargeback` · drafts auto-ack with citation, score 0.91 · auto-send gate passes (Class B + VERIFIED + no hard-block) → WhatsApp ack sent · ticket lands in Pune-Camp branch queue · branch agent pulls top of queue, confirms ops event completed, sends resolution reply · 7-day auto-close timer starts.

### Case 2 — Balance enquiry on a complaint channel (Class A informational)

"What's my balance?" on WhatsApp → intent gate classifies as `service_request`, **not a complaint** · no ticket created · AI answers directly via read-only tool with masked output · entry written to `service_requests`.

### Case 3 — Fraud reported (Class C, never auto)

"Someone debited ₹2L from my account" → ticket created · triage `class=C · severity=P0 · rbi_reportable=YES` · **hard-block: auto-send refused regardless of score** · routed to Central Fraud Specialist queue (never branch) · AI generates draft visible to specialist only · specialist + supervisor 4-eyes → reply sent · parallel: `ops.action.requested kind=card_block` event emitted automatically (the one auto-action allowed in fraud).

### Case 4 — Same customer, three channels, same issue

WhatsApp + email + RBI CMS form arrive within 30 min · each ingested as separate raw event · identity-svc resolves all three to the same CIF · dedup: first creates ticket, second & third match open ticket (cosine ≥ 0.85) → touches · ticket has 3 `channel_touches`, single ticket id · short ack auto-sent on all 3 channels ("tracked under SAM-…") · full resolution sent on most-recently-used channel · RBI CMS gets the Annexure-A copy (regulatory mandate).

### Case 5 — Intent expansion (X then X+Y)

Day 1: UPI dispute filed → ticket `SAM-…123` open · Day 2: "and the branch staff was rude to me" arrives · dedup finds open ticket (cosine 0.62, different category) → **child ticket `SAM-…124` created**, `parent_ticket_id=…123` · both rendered in a single 360 view · child routes to grievance queue · parent stays in branch queue.

### Case 6 — Customer follow-up

"Any update on SAM-…123?" → explicit reference (rule 1) → touch on `…123`, no new ticket · if last agent reply unread → resend · else AI status template ("Your complaint is in `<status>`, next update by `<sla>`") · SLA clock not paused — we're the blocker.

### Case 7 — Surge incident

50 UPI failures from Pune in 10 min · each creates its own ticket (per-customer audit trail required) · cluster detector clusters by `category × geo × time` → `INC-…9` incident · tickets link to incident; child banner shown on agent UI · ops fixes root cause once · resolution narrative authored once on the incident · per child ticket: template + customer-specific facts (name, txn ref) → individual reply per channel/language · no broadcast.

### Case 8 — VIP / wealth customer

Same as Case 1 with a ROUTE-stage override: `customers.tier=WEALTH` detected · Class B routes to Branch-Wealth queue (`skill_tag=wealth`) · shorter SLA (P0 even if monetary value small) · supervisor notified at queue-entry, not at breach.

### Case 9 — Customer rejects resolution → Internal Ombudsman

Ticket closed, customer reopens within 30 d with "unsatisfied" · reopen rule fires · escalation trigger `customer_rejection` · ladder climbs: agent → branch mgr → RO Nodal → ZO Nodal → PNO → **Internal Ombudsman** · IO reviews independently, can reverse the bank's decision · if IO upholds the bank → customer receives Annexure-A and may approach the external RBI Banking Ombudsman (outside our system).

### Case 10 — Re-contact after the 30 d RBI window

Customer returns 45 days after close · reopen blocked (> 30 d) · new ticket created, `related_ticket_id` points to old · old resolution + audit auto-attached to the new ticket sidebar · fresh 30-day RBI clock starts.

---

## Appendix A — Schema Deltas

To be applied to `contracts/schema.sql` when implementation begins. **Do not apply prematurely** — wait until the implementation phase per the build plan.

### A.1 New columns

| Table | Column | Type | Purpose |
|---|---|---|---|
| `customers` | `tier` | text | `STANDARD \| WEALTH \| VIP` |
| `customers` | `home_branch_id` | uuid FK `branches` | Routing source-of-truth |
| `customers` | `erasure_requested_at` | timestamptz | DPDP erasure trigger |
| `tickets` | `parent_ticket_id` | uuid FK self | Child-ticket linkage (rule 5) |
| `tickets` | `related_ticket_id` | uuid FK self | Cross-30-day link (rule 6 fallback) |
| `tickets` | `secondary_intents` | jsonb | Multi-intent annotation |
| `tickets` | `ambiguous_identity` | boolean | Multi-CIF resolution flag |
| `tickets` | `assurance_tier` | text | `ANONYMOUS \| STUB \| VERIFIED` |
| `channel_touches` | `assurance_tier` | text | Per-touch identity assurance |
| `outbound_messages` | `template_id` | text | WhatsApp 24h-window template ref |
| `agent_queues` | `scope` | text | `central \| branch \| regional \| zonal \| ho` |
| `agent_queues` | `branch_id` | uuid FK `branches` | Nullable; set for branch-scoped queues |
| `agent_queues` | `region_id` | uuid | Nullable; set for regional/zonal scopes |
| `agent_queues` | `shift_window` | jsonb | `{start, end, days[]}` |
| `agent_queues` | `skill_tag` | text | `wealth`, `fraud`, `kyc`, … |

### A.2 New tables

| Table | Purpose |
|---|---|
| `branches` | `id, code, name, city, region_id, zonal_id, ho_id, type` |
| `complaint_categories` | `id, name, resolution_class (A\|B\|C), default_severity, rbi_reportable_rule_id` |
| `promised_actions` | `id, ticket_id, kind, deadline, status, fulfilled_at` |
| `service_requests` | `id, customer_id, channel, raw_text, fulfilled_at, masked_response_hash` |
| `draft_edits` | `id, draft_id, before_text, after_text, edited_by, at` |
| `ops_actions` | `id, ticket_id, kind, status, requested_at, authorised_by, completed_at` |
| `complaints_raw_dedup` | `dedup_key (PK), first_seen_at` — idempotency log |
| `complaints_shadow` | Dropped raw events (spam / auto-reply / over-rate) — reason + payload |
| `internal_ombudsman_reviews` | `id, ticket_id, reviewer_id, decision, decided_at, rationale` |

### A.3 New / changed indexes

| Index | Definition |
|---|---|
| `idx_tickets_parent` | `tickets(parent_ticket_id) WHERE parent_ticket_id IS NOT NULL` |
| `idx_tickets_related` | `tickets(related_ticket_id) WHERE related_ticket_id IS NOT NULL` |
| `idx_promised_deadline` | `promised_actions(deadline) WHERE status='pending'` |
| `idx_ops_actions_pending` | `ops_actions(ticket_id) WHERE status='pending'` |
| `uq_raw_dedup` | `complaints_raw_dedup(dedup_key)` — UNIQUE (PK already) |

### A.4 New Kafka events

| Topic | Producer | Consumer | Purpose |
|---|---|---|---|
| `ops.action.requested.v1` | ai-service / ticket-svc | mock ops-actioner | Class B downstream actions |
| `ops.action.completed.v1` | mock ops-actioner | ticket-svc, audit | Closes the loop on Class B |
| `incidents.detected.v1` | cluster detector | dashboard, ops | Already in Master Plan §8.4 |

### A.5 Phased application — what each milestone adds

Schema and event-bus deltas are applied incrementally, one milestone at a time. This table is the single source of truth for "what's already in `contracts/schema.sql` vs. still pending in this Appendix".

| Milestone | Applies | Defers |
|---|---|---|
| **M1 — Real Triage** ✅ *landed 2026-05-18* | `complaint_categories` table + 16 seeded categories · `tickets.category_id` FK · multi-label `primary_intent` + `secondary_intents[]` carried in `triage.classification` JSONB · objective severity bucket + rule-driven `rbi_reportable` in `triage_svc` · `complaints.triaged.v1` augmented with `resolution_class` · ai-service Kafka worker (`complaints.unified.v1` → `complaints.triaged.v1`) · ticket-svc triage applier (single writer to `tickets` + `triage`) · gateway `/v1/tickets[/:id]` surfaces class/severity/rbi/rationale | everything else below |
| **M2 — Class B ops flow** ✅ *landed 2026-05-18* | `ops_actions` + `promised_actions` tables · `ops.action.requested.v1` + `ops.action.completed.v1` Kafka topics + Go types · ticket-svc emits the request when triage assigns class=B (category→kind map: chargeback / neft_trace / loan_review / deposit_review / tech_investigation / branch_followup) · `ops-actioner` mock service consumes the request, simulates work with configurable delay, publishes the completion with kind-specific synthetic result_payload · ticket-svc consumes the completion and closes the `ops_actions` row · gateway `/v1/tickets/{id}` returns the ops_actions array · frontend detail page surfaces them with status pills, request/result payloads, failed_reason | geo, dedup hardening, IO |
| **M3 — Dedup hardening** ✅ *landed 2026-05-18* | BGE-M3 multilingual embeddings (fastembed, ONNX, 1024-dim) + `/v1/embed` · Qdrant `ticket_intent_vectors` collection auto-bootstrap · ai-service indexes intent vector on every triage · `complaints_raw_dedup` + ingestion-whatsapp idempotency (sha256 channel+external_id) · `complaints_shadow` for dropped events · `tickets.parent_ticket_id` / `related_ticket_id` / `secondary_intents` / `ambiguous_identity` / `assurance_tier` + `status='merged'` · post-triage Qdrant cosine search with 14-day customer-scoped window → `merge_decision` carried on `complaints.triaged.v1` → ticket-svc applies merge_into (≥0.85) / child_of (0.55–0.85) atomically · `service_requests` table available · dashboard hides merged + child tickets from queue and surfaces parent/child links on detail. **Deferred to follow-up:** Rule 1 (regex SAM-… in message body → touch on existing) and Rule 2 (same channel + external_thread_id → touch). These happen at ticket-creation time and need different infrastructure (intent gate + channel-thread tracking); rules 3–6 cover ≥80% of the dedup value. | geo, IO |
| **M4 — Geo routing + assignment** done 2026-05-18 | `branches` table (5 metro seed) + parent_id ladder for the section 8 escalation tree · `customers.home_branch_id` (round-robin assigned by identity-svc on stub creation) · `customers.tier` (STANDARD / WEALTH / VIP) · `agent_queues.scope` / `.branch_id` / `.shift_window` / `.skill_tag` · 13 seeded queues (3 central + 5 service + 5 wealth) · routing matrix in ticket-svc.routeToQueue applied at triage-apply time, skipped for merged children · gateway `/v1/tickets[/:id]` returns queue/scope/branch/tier · dashboard surfaces queue + tier on the list and a Routing card on detail. **Deferred to follow-up:** pull-from-top agent-claim flow with 30 min idle release, regional/zonal/HO queues, shift-window enforcement (skeleton column exists, no scheduler yet). | IO, escalation triggers |
| **M5 — Escalation + Internal Ombudsman** done 2026-05-18 | escalations widened to the section 8 ladder (level 1..7, escalation_to_role) · new tables `internal_ombudsman_reviews`, `four_eyes_requests`, `draft_edits` · event-based trigger engine in ticket-svc.escalation.go (regulatory_priority / legal_threat / customer_request / fraud_suspected / low_ai_confidence) · POST /v1/tickets/{id}/reject-resolution opens an IO review pass + level-7 escalation (idempotent on pending) · gateway detail returns escalations[] + io_reviews[] · dashboard shows colour-coded escalation timeline + IO review panel. **Deferred to follow-up:** time-based triggers (sla_breach_imminent, class_c_unpicked) needing a background scheduler; interactive 4-eyes co-sign UI (table + endpoints stubbed via `four_eyes_requests` schema); interactive IO reviewer flow (assign + set decision via gateway endpoint). | — |
| **M6 — DPDP + audit hardening** done 2026-05-18 | `customers.erasure_requested_at` + `customers.erasure_completed_at` · new `redaction_log` forensic table · `backend/internal/audit` SHA-256 hash-chain helper (advisory-lock serialised, genesis-aware) · `backend/internal/pii` masking primitives + `HighestRole` rank · gateway resolves roles from `user_roles ⨝ roles` per request, surfaces them on `/v1/me`, masks customer phone on `/v1/tickets` and `/v1/tickets/{id}` for non-compliance callers · `POST /v1/customers/{id}/erasure-request` (compliance-only, idempotent, writes a chained `audit_events` row) · `GET /v1/compliance/erasure-requests` for the dashboard · `cmd/redaction-job` one-shot binary: locks the customer, wipes `channel_touches` (raw_content / raw_metadata / attachments), `draft_replies` (body / subject / agent_trace), `tickets` (resolution_summary / geo), deletes `identities`, blanks `customers` (name / addresses), stamps `erasure_completed_at` + `deleted_at`, writes one tombstone audit_event linked from every redaction_log row · `make m6-redact` + `redaction` compose profile · `/compliance/erasure` Next.js page (compliance-role gated, ForbiddenPanel for other roles). **Deferred to follow-up:** retroactive audit_events writes across M1-M5 state transitions (chain currently extends from M6 events forward); 4-eyes co-sign UI for compliance-side unmasking of PAN/Aadhaar (the schema table exists from M5, no flow yet). | — |
| **M7 — RAG corpus (RBI circulars)** done 2026-05-18 | `seed/rbi_circulars.sql` with 7 master circulars (UPI/NEFT compensation, digital payment security, customer service, KYC, RB-IOS, fraud zero-liability, IO scheme) — paragraph-anchored bodies (`Para N.`) so every chunk carries a citable reference · `ai-service/app/rag/` package: `chunker.py` (paragraph-aware with window fallback), `qdrant_index.py` (new `rbi_circular_chunks` Qdrant collection bootstrapped in lifespan), `service.py` (Qdrant-only runtime path, never touches Postgres at request time) · one-shot `python -m app.rag.indexer` reads circulars+SOPs, re-chunks any document with `embedded_at < updated_at`, persists `rbi_circular_chunks` rows, mirrors payload (passage, paragraph_ref, source_title) into Qdrant, stamps `embedded_at` · idempotent: re-run on unchanged corpus is a no-op · `POST /v1/rag/search` per OpenAPI contract returns ranked hits with citable references · `make m7-rag-reindex` target. **Deferred to follow-up:** hybrid (semantic + BM25 keyword) retrieval; `category_filter` wiring (param accepted, not yet applied at search time); SOP corpus seed. | drafting consumer (M9), citation rows on draft_replies |
| **M8 — LangGraph agent loop** done 2026-05-18 | New `agent_runs` table (status, trace JSONB, findings JSONB, tokens, confidence, triggered_by) + `mock_transactions` seed (10 demo RRNs covering UPI/IMPS/NEFT/ATM/card paths) · `ai-service/app/agent/`: `tools.py` exposes three LangChain `@tool` wrappers (`check_transaction`, `fetch_customer`, `retrieve_policy`) sharing a contextvar-bound `AgentDeps` (asyncpg pool + RagSearchService) · `graph.py` builds a LangGraph `StateGraph` with `ChatGroq` bound to the tools, hard-cap on tool_calls + wall-clock per `settings.agent_max_*`, JSON-finding extraction from the final AIMessage · `service.py` orchestrates context-load → run → persist (single `agent_runs` row, updated in place) · Kafka worker (`workers/agent_worker.py`) consumes `complaints.triaged.v1`, skips Class A + merged-into children, runs the graph on Class B/C, publishes `agent.completed.v1` (new contract in `contracts/kafka/`) · `POST /v1/agent/run` for manual re-run from the dashboard · gateway returns `latest_agent_run` (status / findings / trace / confidence) on ticket detail · frontend ticket-detail page renders an "Agent loop (LangGraph)" card with status pill, findings summary, next-steps, promised-actions, and a collapsible tool-call trace · `kafka-init` pre-creates `agent.completed.v1`. **Deferred to follow-up:** SSE streaming endpoint (`/v1/agent/resolve/stream` in the OpenAPI contract); draft body output (M9 owns that); agent re-run history view (currently only latest run surfaced). | M9 drafter (consumes agent.completed.v1) |
| **M9 — Reply drafting (multilingual)** done 2026-05-18 | `ai-service/app/drafter/` package: `templates.py` defines per-category `CategoryTemplate` (UPI, NEFT/IMPS, ATM, card, fraud, KYC, branch service, loan/deposit grievance, informational, generic) + per-channel close blocks + length caps (WhatsApp 600 · SMS 320 · Twitter DM 1000 · email/RBI CMS unbounded); `assembler.py` composes the seven §9 sections (salutation, ack, body, facts from tool output, promise, citation, channel-close) and applies the cap; `translate.py` is a Groq-backed translator with an in-process body-hash cache, pass-through for `en-IN`, active support for `hi-IN` + `mr-IN`; `auto_send.py` implements the §6 four-condition gate (class=A · confidence ≥ threshold · no hard-block keyword · VERIFIED-or-informational) and returns every failed reason for dashboard surfacing; `service.py` loads triage + latest succeeded `agent_runs` + first inbound `channel_touches` + customer preferred_language, calls RAG with a category-tuned query, assembles, translates, persists to `draft_replies` + `citations`, returns a structured outcome · Kafka worker (`workers/drafter_worker.py`) consumes `agent.completed.v1` (skips non-succeeded), publishes `replies.ready.v1` · `POST /v1/draft` for manual re-draft from the dashboard · gateway returns `latest_draft` (body, language, channel, confidence, auto_send, citations[] joined to circular titles) on ticket detail · frontend renders a "Reply draft" card with auto-send badge (sent / ready·auto-send / ready·awaiting HITL), language + channel + confidence pills, the body in a preserved-whitespace block, subject for email, and collapsible citation list with paragraph refs + relevance. **Deferred to follow-up:** notification-dispatcher (replies.ready → channel adapter); inline draft editor; per-message tone selector (`empathetic`/`formal`/`concise`/`apologetic` from the OpenAPI contract); citation FK enforcement (citations rows currently dropped silently when the chunk lacks a circular_id+chunk_id pair — non-blocking). | one-click Annexure-A (M10), notification dispatcher |
| **M10 — One-click Annexure-A (RBI RB-IOS 2021)** done 2026-05-18 | New `ai-service/app/annexure/` package: `pdf.py` builds the 10-section Annexure-A document with reportlab (A4 portrait, metadata table for the complaint header, classification table, bank findings, action-taken list, committed-timeline table, regulatory citation lifted from the M9 draft body, Internal Ombudsman review block, bolded 30-day appeal-rights callout, PNO sign-off), `service.py` orchestrates context-load → render → MinIO upload → annexure_a_reports row + audit_events tombstone in a single tx · new `ai-service/app/storage/minio_store.py` (lazy `Minio` client, bucket bootstrap, sync calls wrapped in `asyncio.to_thread`) · new `ai-service/app/audit.py` (Python sibling of `backend/internal/audit/audit.go` — same SHA-256 layout, same advisory-lock key 0x534D444E41554454, same RFC3339-nano timestamp format, so events from Go and Python extend the same chain) · `ai-service/app/auth.py` enriched with role lookup mirroring the M6 gateway pattern, fed by the same asyncpg pool the agent/drafter share · `POST /v1/tickets/{id}/annexure-a` (compliance-only, idempotent unless `?regenerate=true`) returns the report row · `GET /v1/annexure-a/{id}/download` streams the bytes back from MinIO with a `Content-Disposition` filename · gateway returns `latest_annexure_a` on ticket detail · frontend renders an Annexure-A card on the detail page: shows the generated state (timestamp, short file_hash, submitted-to-RBI badge), a "Download PDF" link routed through a server-side Next route handler (`/api/annexure/[id]`) so the JWT never leaves the dashboard, and a compliance-only "Generate" / "Regenerate" button backed by a Server Action that calls ai-service then `revalidatePath`s the page. **Deferred to follow-up:** RBI CMS submission flow (`submitted_to_rbi` / `rbi_acknowledgement_no` columns exist + are surfaced, but the actual CMS upload is out of scope); inline preview embed (currently download-only); auto-generate on customer rejection (today requires a compliance click). | notification dispatcher, RBI CMS adapter |
| **M11 — Demo seed + cluster detector** done 2026-05-18 | `seed/demo_customers.sql` populates 5 000 customers + identities (phone / ~70% email / ~40% vpa), deterministic CIFs + phones (`9100…`) so smoke tests can hit a known phone, round-robin across the 5 metro branches, tier split 95/4/1 STANDARD/WEALTH/VIP, idempotent via `cif` UNIQUE · `identity-svc` now copies `branches.city` + `branches.state` into `customers.home_city` + `home_state` when creating a stub on first inbound so the cluster-detector can group by geo without a branch JOIN at query time · new `backend/cmd/cluster-detector/` Go service: 30 s tick (configurable), scans tickets opened in the last `CLUSTER_WINDOW_MINUTES` (default 10) grouped by (home_city, category) with COALESCE through `customers`, fires when bucket ≥ `CLUSTER_THRESHOLD` (default 5), either attaches to an open incident on the same (city, category) within `CLUSTER_INCIDENT_RECENCY_MINUTES` (default 30) or inserts a fresh `incidents` row, atomically links `tickets.incident_id` for every ticket in the bucket, maintains `affected_ticket_count` + `affected_customer_count`, publishes `incidents.detected.v1` (new topic auto-created by kafka-init) with sample_ticket_ids + detection_method=`geo_time_cluster` · severity ramps P3 → P2 (≥10) → P1 (≥20) → P0 (≥50) on cluster size · `kafka.Producer.PublishBytes(topic, key, body)` helper added for services that synthesise envelopes from SQL aggregates · gateway returns `incident` block on ticket detail (severity, status, geo, affected counts, root_cause_hypothesis) and `incident_id` on every list row · frontend renders an orange "Part of incident INC-..." banner above the ticket detail and a compact `INC-XXXX` pill in the status column of the list. **Deferred to follow-up:** transaction-RRN overlap detection method (`transaction_ref_overlap`); category_rate_anomaly heuristic; ops-dashboard incidents view (currently only inline on tickets); auto-close incident when no new tickets in N minutes. | M12 ingestion breadth (email, RBI CMS) |
| **M12 — Email + RBI CMS ingestion** done 2026-05-18 | New `backend/internal/ingest` shared package extracts the dedup-key, claim, and shadow-log helpers so every channel adapter uses the same idempotency path · new `backend/cmd/ingestion-email/` exposes `POST /webhook/email` accepting a provider-agnostic JSON shape (`message_id` + `from` + `subject` + `text` / `html`), strips HTML when only HTML is supplied, dedups on `email:<message_id>`, populates `Sender.Email`, surfaces `subject` + `to` in `raw_metadata`, publishes `complaints.raw.v1` with `channel=email` · new `backend/cmd/ingestion-rbi-cms/` exposes `POST /cms/intake` accepting `cms_complaint_id` + `complainant.{name,phone,email}` + `complaint_text`, dedups on `rbi_cms:<cms_complaint_id>`, populates both phone and email senders when supplied, sets `raw_metadata.rbi_cms_complaint_id` + `raw_metadata.rbi_reportable_forced=true` so triage hard-flags the ticket, returns 202 + the CMS reference for relay correlation · `ComplaintsIdentifiedPayload` extended with `raw_metadata` (no schema break — additionalProperties was already true on the wire) so identity-svc forwards channel-specific fields downstream · identity-svc now matches by email (in addition to phone) and inserts both phone + email identity rows on stub creation, `ON CONFLICT (type, value) DO NOTHING` keeps it idempotent against the demo seed · ticket-svc reads `raw_metadata.rbi_cms_complaint_id` for `channel=rbi_cms` and stamps it on `tickets.rbi_cms_complaint_id` at ticket creation · docker-compose adds `ingestion-email` (port 8082) + `ingestion-rbi-cms` (port 8083) with the same idempotency env. **Deferred to follow-up:** real SendGrid / Postmark multipart parsing (current JSON shape is provider-agnostic); IMAP poller for banks running their own mail server; bulk historical RBI CMS import; gateway surface for `rbi_cms_complaint_id` on ticket detail (column is stored but not yet rendered). | Twitter / IVR / OCR / branch walk-in (further channels), notification-dispatcher |

When a milestone lands, move the corresponding rows from "still pending" tables (A.1–A.4) into `contracts/schema.sql` and `contracts/kafka/`, and update this table to mark the milestone done. Anyone joining a fresh conversation can read this table and immediately know what's wired vs. spec-only.

**Frontend rebuild track (M13–M17)** is tracked in the project [README](../README.md#frontend-rebuild--banking-grade-design-pass-next-phase). Those milestones produce *no* schema or event-bus deltas — they're a UI replatform on top of the gateway contracts that already exist — so they intentionally don't appear in this Appendix.

---

## Appendix B — Decision Log

| Decision | Choice | Rationale |
|---|---|---|
| Dedup window | 14 days, OPEN tickets only | Long enough for multi-day disputes; closed tickets fall to reopen rule |
| Class-B ops actioner | Mocked for hackathon | Realistic enough for demo; real integration is post-hackathon |
| Reopen rule | ≤ 30 d same ticket, > 30 d new ticket with link | Matches RBI IO Scheme + most PSB policies |
| Confidence | Single score + hard-block list | Matches production banking AI; 3-score model was over-engineered |
| 4-eyes refund threshold | ₹50,000 | Mid-range of Indian bank thresholds (₹25K–₹5L) |
| VIP / Wealth track | Included | Standard at ICICI Imperia, HDFC Preferred, SBI Wealth |
| Internal Ombudsman layer | Included | RBI mandate for banks above the size threshold |
| Demo branch count | 5 (one per metro) | Sufficient to show geo-routing without inflating seed data |
| Auto-close window | 7 d | Defensible (HDFC's standard); ICICI 14 d and SBI 30 d also acceptable |
| Online learning | Disallowed | RBI ML governance prohibits |

---

**Document status:** approved 2026-05-18. Aligned with Master Plan §6, §7, §8, §16, §17. Any divergence resolved by treating this document as the operational authority.
