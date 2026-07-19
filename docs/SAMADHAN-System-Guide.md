# SAMADHAN — System Guide

> **What this is:** a presentation-grade walkthrough of *everything the platform actually does* — every flow, why it exists, how it works (with code references), and who uses it. Paired with [`SAMADHAN-Known-Gaps.md`](SAMADHAN-Known-Gaps.md), which is the honest "what's real vs. stubbed vs. unfinished" audit.
>
> **For deeper authority:** business case → [`SAMADHAN-Master-Plan.md`](SAMADHAN-Master-Plan.md); runtime rules → [`SAMADHAN-Operations-Spec.md`](SAMADHAN-Operations-Spec.md).

---

## 0. The 60-second pitch

**Problem (RBI PS5):** Union Bank receives complaints across 8 channels. Today they're triaged and answered by hand — slow, inconsistent, and every RBI Ombudsman "Annexure-A" final response is ~20 person-days/month of manual drafting.

**SAMADHAN:** an on-prem, agentic AI complaint-resolution platform that:
1. **Unifies** all 8 channels into one deduplicated complaint pipeline.
2. **Triages** each complaint into a resolution class (A/B/C) with a rule-driven severity and RBI-reportable flag.
3. **Drafts** an RBI-circular-grounded reply using a real LangGraph agent + RAG, then either **auto-sends** (safe Class A) or routes to a **human-in-the-loop** queue.
4. **Governs** everything with business-hours SLAs, an escalation ladder, maker-checker (4-eyes) controls, and a **tamper-evident hash-chained audit trail**.
5. **Closes the regulatory loop** — one-click Annexure-A PDF, two-way RBI CMS integration, DPDP erasure, and surge/incident clustering.

**The honest one-liner for judges:** *the AI pipeline and governance are real and running over Kafka; the bank's external systems (Finacle, NPCI, CRM, RBI CMS) are integration-shaped mocks by design.*

---

## 1. Architecture at a glance

### 1.1 The complaint journey (end-to-end data flow)

```
Customer ── 8 channels: WhatsApp · Email · RBI CMS · Twitter · Branch walk-in · (IVR/letter/app)
   │
   ▼  ingestion-{whatsapp,email,rbi-cms,twitter,branch}        [Go]
   │   HMAC verify · sha256 idempotency · spam/auto-reply gate · ClamAV attachment scan
   ▼ ── complaints.raw ─────────────────────────────────────────────────────────────────►
   │
   ▼  identity-svc                                              [Go]
   │   match identities(phone/email) → else create stub + round-robin home branch
   ▼ ── complaints.identified ──────────────────────────────────────────────────────────►
   │
   ▼  ticket-svc                                                [Go]
   │   create ticket SAM-YYYY-NNNNNN + inbound channel_touch
   ▼ ── complaints.unified ────────────────────────────────────────────────────────────►
   │
   ▼  ai-service · triage worker                                [Python]
   │   LLM proposes → RULE ENGINE decides class A/B/C, severity, RBI-reportable + dedup decision
   ▼ ── complaints.triaged ───────────────────────────────────────────────────────────►
   │            │
   │            └─► ticket-svc applies merge + routes to queue + (Class B) ops.action.requested
   │  (Class B/C only)
   ▼  ai-service · agent worker                                 [Python · real LangGraph]
   │   tools: check_transaction · fetch_customer · retrieve_policy(RAG)
   ▼ ── agent.completed ───────────────────────────────────────────────────────────────►
   │
   ▼  ai-service · drafter                                      [Python]
   │   TEMPLATE-assembled 7-section reply + RAG citation + translate → auto-send gate
   ▼ ── replies.ready (auto_send: true|false) ─────────────────────────────────────────►
   │
   ├─ auto_send=true (Class A) ─► notification-dispatcher ─► customer ─► replies.sent
   └─ auto_send=false (B/C)    ─► HITL queue → agent reviews on /tickets/[id] → send ─► replies.sent

CROSS-CUTTING (always on):
   • scheduler        → business-hours SLA clocks, breach/warn, auto-escalate, auto-close
   • cluster-detector → geo×category surge detection → incidents.detected
   • audit_events     → every state transition, SHA-256 hash-chained, append-only (DB triggers)
```

### 1.2 Services (14 Go binaries + 1 Python service)

| Service | Lang | Role |
|---|---|---|
| `ingestion-whatsapp` / `-email` / `-rbi-cms` / `-twitter` / `-branch` | Go | Per-channel adapters → `complaints.raw` |
| `identity-svc` | Go | Customer resolution + assurance + home-branch assignment |
| `ticket-svc` | Go | Ticket creation, triage apply, dedup/merge apply, queue routing, escalation detection |
| `ai-service` | Python/FastAPI | Triage, LangGraph agent, RAG, draft, Annexure-A, analytics narration |
| `notification-dispatcher` | Go | Idempotent outbound send + ticket resolution + `replies.sent` |
| `scheduler` | Go | SLA clocks, breach/warn, class-C-unpicked, auto-close (ticker, no HTTP) |
| `cluster-detector` | Go | Surge detection → `incidents` + `incidents.detected` |
| `ops-actioner` | Go | Consumes `ops.action.requested` (Class B back-office actions) |
| `redaction-job` | Go | DPDP erasure sweep (one-shot, `make m6-redact`) |
| `mock-rbi-cms` | Go | In-memory stand-in for the RBI CMS portal |
| `gateway` | Go | The single authenticated REST API the dashboard talks to |
| `frontend` | Next.js 14 | The staff dashboard |

**Infra (docker-compose):** Postgres (system of record) · Kafka (event bus) · Qdrant (vector search) · MinIO (PDF/attachment object store) · Redis (rate-limit buckets) · ClamAV (attachment AV) · Dex (OIDC) · Mailpit (email capture for demo).

**System mocks (by design):** `mocks/{finacle,npci,crm,rbi-cms}` — stand-ins for UBI's core-banking, payments, CRM, and regulator systems.

### 1.3 Event bus (16 Kafka topics)

`complaints.raw` → `complaints.identified` → `complaints.unified` → `complaints.triaged` → `agent.completed` → `replies.ready` → `replies.sent`. Side channels: `ops.action.requested`/`.completed`, `incidents.detected`, `tickets.assigned`/`.escalated`/`.resolved`, `audit.events`, `auth.events`. (Note: several of the `tickets.*`, `audit.events`, `auth.events` topics have schemas but the producing path writes directly to Postgres — see Known-Gaps.)

---

## 2. The complaint journey — flow by flow

### Part A · Intake pipeline

#### A1. 8-channel ingestion
**Why:** RBI's grievance framework requires every customer touchpoint to land in one pipeline, with a hard guarantee that a webhook retry never spawns a duplicate complaint.
**How:** Each channel is its own Go binary. WhatsApp verifies Meta's `X-Hub-Signature-256` HMAC before parsing. Idempotency = `sha256("<channel>:<external_message_id>")` inserted `ON CONFLICT DO NOTHING` into `complaints_raw_dedup`; a duplicate is shadow-logged and dropped. A spam/auto-reply gate (Redis two-tier token bucket + RFC-3834 header/body check, fail-open) runs *before* the dedup claim; `branch`/`rbi_cms` are trusted skips. Attachments get a 10 MB cap + MIME whitelist + ClamAV scan. Survivors publish `complaints.raw.v1`. (`backend/cmd/ingestion-*`, `backend/internal/ingest/`)
**Who/usage:** Triggered by external systems (webhooks, branch agent typing into `ingestion-branch`, or the in-app `/walk-in/new` form). No direct UI; dropped events land in `complaints_shadow`.
**Data:** out `complaints.raw.v1`; tables `complaints_raw_dedup`, `complaints_shadow`, MinIO.

#### A2. Identity resolution & assurance
**Why:** Every complaint must attach to a customer record so routing, PII masking, and Annexure-A work — even for non-customers (who get a stub).
**How:** `identity-svc` consumes `complaints.raw`, matches `identities(type,value)` by phone then email; on no match it creates a `customers` stub (`is_stub=true`, no CIF) and assigns a `home_branch_id` by **round-robin** (branch with fewest customers). Emits `complaints.identified` with `matched_via`. The `UNIQUE(type,value)` constraint resolves stub-merge races via `ON CONFLICT DO NOTHING`. (`backend/cmd/identity-svc/handler.go`)
**Who/usage:** System (Kafka). Surfaces indirectly as the `assurance_tier` field on ticket detail.
**Data:** in `complaints.raw`, out `complaints.identified`; tables `customers`, `identities`, `branches`.

#### A3. Deduplication & merge
**Why:** A customer complaining on WhatsApp + email + RBI CMS about *one* UPI failure must converge to *one* ticket — not three.
**How (note: runs *after* triage, not before ticket creation):** `ticket-svc` immediately creates a ticket on `complaints.identified`. The triage worker then computes a `merge_decision`: **Rule 1** (explicit `SAM-…` ref), **Rule 2** (channel thread match within 14d), **reopen/related** (≤30d / >30d on a closed ticket), and **Rule 3** (Qdrant cosine on an intent vector: ≥0.85 → merge, 0.55–0.85 → child, else none). `ticket-svc` applies it atomically and hash-chain-audits every merge — **no AI silent-merge**, satisfying the Ops Spec §3 guard. (`ai-service/app/workers/triage_worker.py`, `dedup/rules.py`; `backend/cmd/ticket-svc/triage_handler.go`)
**Who/usage:** System. Merged/child tickets are hidden from the queue; parent/child links show on detail.
**Data:** in `complaints.unified`, out `complaints.triaged` (carries `merge_decision`); tables `tickets` (`parent_ticket_id`, `related_ticket_id`), Qdrant `ticket_intent_vectors`.

### Part B · AI resolution core

#### B1. Triage & classification
**Why:** Turns free text into a structured, multi-label classification with an objective severity and the A/B/C class that gates everything downstream.
**How:** The LLM produces only a *proposal*. A **deterministic rule engine** then computes the binding fields: `resolution_class` and severity floor come from a 16-category table (A = account_query, fees, statement, general; C = kyc_issue, fraud, other; rest B), `severity` is the max of (category floor, LLM hint, Class-C floor P1, fraud P0, monetary buckets, regulator-keyword P1), and `rbi_reportable` is rule-driven. The model can only *raise* severity, never decide class. `ticket-svc` is the single DB writer (upserts `triage`, denorms onto `tickets`, hash-chain audits). (`ai-service/app/triage_svc.py`, `backend/cmd/ticket-svc/triage_handler.go`)
**Who/usage:** Automatic; shown as the class/severity/RBI badges + rationale on ticket detail. Manual re-run: `POST /v1/triage`.
**Data:** in `complaints.unified`, out `complaints.triaged` + `ops.action.requested` (Class B); tables `triage`, `tickets`, `ops_actions`.

#### B2. LangGraph agent loop
**Why:** For Class B/C, gather the facts a reply needs (transaction status, customer profile, grounding policy) — without writing the reply or moving money.
**How:** A **real LangGraph `StateGraph`** (`agent` ↔ `tools` nodes) backed by ChatGroq/Gemini/Ollama with three real tools hitting Postgres/Qdrant: `check_transaction(rrn)`, `fetch_customer(customer_id)`, `retrieve_policy(query)`. Guards: ≤4 tool calls, ≤60s, recursion limit. Persists one `agent_runs` row (status, trace, findings, confidence). Class A skips the LLM (informational). (`ai-service/app/agent/graph.py`, `tools.py`)
**Who/usage:** Automatic per Class B/C ticket; rendered as the "AI assistant" card (status, findings, collapsible tool-trace — trace now behind the staff "technical details" toggle). Manual: `POST /v1/agent/run`.
**Data:** in `complaints.triaged`, out `agent.completed`; table `agent_runs`, reads `mock_transactions`/`customers`.

#### B3. RAG citation grounding
**Why:** Anchor every reply in a citable RBI master-circular paragraph so the response is defensible.
**How:** 7 RBI circulars, paragraph-chunked into Qdrant (`rbi_circular_chunks`). `RagSearchService.search()` embeds the query with fastembed (`multilingual-e5-large`, 1024-dim) and does a single cosine search; passage/paragraph/title are mirrored into the Qdrant payload so the hot path is DB-free. (`ai-service/app/rag/service.py`)
**Who/usage:** Internal (agent tool + drafter). Citations render with paragraph refs under the draft.
**Data:** Qdrant `rbi_circular_chunks`; output → `citations` rows.

#### B4. Draft generation
**Why:** Produce a personalised, multilingual reply — **template-assembled, never one-shot LLM generation** (defensibility).
**How:** The drafter loads ticket + customer + the latest succeeded agent run, then `assemble()` builds the seven sections (salutation, acknowledgement, body, **facts pulled from `check_transaction` output — never LLM memory**, promise, citation, close), applies per-channel length caps, and Groq-translates to the customer's language. Confidence is *borrowed from the agent run*. Persists `draft_replies` + `citations`, publishes `replies.ready`. (`ai-service/app/drafter/`)
**Who/usage:** Automatic; "Reply draft" card. Manual: `POST /v1/draft`.
**Data:** in `agent.completed`, out `replies.ready`; tables `draft_replies`, `citations`.

#### B5. Auto-send gate (A/B/C)
**Why:** Decide auto-send vs. human review — the core safety gate.
**How:** Auto-send fires **iff all of**: (a) class == A (B/C *always* HITL); (b) confidence ≥ 0.85; (c) no hard-block keyword (`fraud|ombudsman|rbi|legal notice|deceased|court`) in the customer text; (d) `assurance_tier == VERIFIED` **or** the reply is informational-only. Every failed condition is recorded so the dashboard shows *why* a reply was held. (`ai-service/app/drafter/auto_send.py`)
**Who/usage:** Automatic; the badge shows sent / ready·auto-send / ready·awaiting HITL.
**Data:** `draft_replies.auto_send`; `replies.ready.payload.auto_send`.

#### B6. Dispatch & idempotent send
**Why:** Send the outbound exactly once, resolve the ticket, and write the audit/`replies.sent` trail.
**How:** `notification-dispatcher` consumes `replies.ready` and auto-sends only `auto_send=true`. `Dispatch()` is idempotent on `IdempotencyKey(ticket_id, draft_id, channel)` — an already-sent message short-circuits. On success it marks the outbound row sent, **flips the ticket to `resolved` when `AutoSent || MarkFinal`**, hash-chain audits, and emits `replies.sent`. The HITL path calls the same `Dispatch()` from the gateway with the agent's user id. (`backend/internal/dispatch/core.go`)
**Who/usage:** Auto = Kafka (Class A); HITL = agent clicks Send / Send-as-final on ticket detail.
**Data:** in `replies.ready`, out `replies.sent`; tables `outbound_messages`, `tickets`, `channel_touches`.

### Part C · Governance & controls

#### C1. SLA tracking (business-hours, pause, breach)
**Why:** RB-IOS timelines must count only agent-controllable, business-hours time — not weekends, holidays, or time the customer is the blocker.
**How:** The `scheduler` service (ticker, no HTTP) owns all SLA columns. It builds a business calendar (Asia/Kolkata, 09:00–18:00, Mon–Fri, minus `business_holidays`) and every 30s runs 7 jobs: start clocks (business-minute deadlines), **pause** on `awaiting_customer`, **resume** (adds back only the *business* minutes lost), **warn** at 75%, **breach** (increments count, flips to `escalated`), class-C-unpicked, auto-close. Severity→minutes is an **in-code map** (P0–P4). (`backend/cmd/scheduler/main.go`, `backend/internal/bizcal/`)
**Who/usage:** Fully autonomous; surfaces as SLA countdown badges on ticket detail + dashboard "at-risk" list.
**Data:** `tickets` (deadlines, `sla_paused_at`, `sla_breach_count`), `sla_events`, `business_holidays`, `escalations`.

#### C2. Escalation ladder
**Why:** Mirror RBI's grievance hierarchy (agent → … → internal_ombudsman → external RBI IO), including the Internal Ombudsman large banks must run.
**How:** Triggers fire from two places. **Event-based (triage):** `ticket-svc` scans for regulator keywords (→ compliance L5), legal keywords (L5), supervisor-request (L3), `fraud_suspected` (L2), low AI confidence <0.5 (L2). **Time-based (scheduler):** SLA breach-imminent (L3), breach (L4), class-C-unpicked (L2). Customer rejection opens a level-7 IO escalation. (`backend/cmd/ticket-svc/escalation.go`, `scheduler/main.go`)
**Who/usage:** Event/time-driven; rendered as a colour-coded escalation timeline on the Audit tab.
**Data:** `escalations`, `internal_ombudsman_reviews`, `tickets.status`, `audit_events`.

#### C3. Four-eyes maker-checker
**Why:** A banking control requiring a second approver on high-risk actions (merge override, close-without-reply, audit-redaction edit, refund > ₹50k, borderline Class-B auto-send).
**How:** Maker raises a request (`POST /v1/tickets/{id}/four-eyes`); checker approves/denies (`POST /v1/four-eyes/{id}/decision`). The maker≠checker rule is enforced *inline in the SQL UPDATE* (`WHERE status='pending' AND requested_by <> approver`). **A pending co-sign now blocks resolution** — `blockIfFourEyesPending` guards all three manual resolve paths (status→resolved/closed, reply mark-final, send-draft mark-final) with a 409, and the ticket payload carries `four_eyes_pending` so the workspace disables resolve/mark-final. (`backend/cmd/gateway/four_eyes.go`) *Still open: approving a request doesn't auto-execute the gated action; the auto-send Kafka path isn't guarded — see Known-Gaps.*
**Who/usage:** Maker = any staff on the ticket workspace; checker = supervisor/compliance on `/compliance/four-eyes`.
**Data:** `four_eyes_requests`, `audit_events`.

#### C4. Hash-chained audit trail
**Why:** Every state transition lands in a tamper-evident, append-only log — a bank must be able to prove a record wasn't altered.
**How:** `audit.AppendInTx` takes a transaction advisory lock, reads the latest `this_hash`, and inserts a row whose `this_hash = SHA-256(prev_hash ‖ scope ‖ actor ‖ action ‖ ticket ‖ before ‖ after ‖ timestamp)`. **Append-only is DB-enforced** via `BEFORE UPDATE/DELETE` triggers that raise an error. Go and Python share the same hash layout + lock key, so both extend one chain. (`backend/internal/audit/audit.go`, `contracts/schema.sql` triggers)
**Who/usage:** Every governance writer appends. Compliance reads the chain on the Audit tab + `/compliance/audit`, with a **client-side** chain-integrity check (prev→this).
**Data:** `audit_events` + advisory lock.

### Part D · Compliance & regulatory

#### D1. Annexure-A final response
**Why:** RB-IOS 2021 requires a structured "final response" before a complainant can escalate to the external Banking Ombudsman — and the customer must be told of their 30-day appeal right.
**How:** Compliance clicks Generate → `ai-service` renders a **real 10-section A4 PDF (reportlab)** from ticket/customer/agent-findings/draft/IO-review, SHA-256 hashes it, uploads to MinIO, and hash-chain audits it. Idempotent (regenerate only with `?regenerate=true`). Download streams via a server-side proxy so the JWT never reaches the browser. (`ai-service/app/annexure/`)
**Who/usage:** Compliance; ticket detail → Annexure-A tab → Generate/Download/Submit-to-CMS.
**Data:** `annexure_a_reports`, MinIO, `audit_events`.

#### D2. RBI CMS two-way
**Why:** Complaints from the regulator's portal carry a mandate to respond on that channel; the bank must push its final response back.
**How:** **Inbound:** `ingestion-rbi-cms` accepts `/cms/intake`, force-flags `rbi_reportable`, stamps `rbi_cms_complaint_id`. **Outbound:** compliance submits the Annexure-A to the mock CMS, storing the acknowledgement on the report. **Sync** refreshes status; a monthly **DSB return** is computed from SQL aggregates. The CMS itself is an in-memory mock that advances `received → under_review → resolved` on wall-clock time. (`backend/cmd/gateway/rbi_cms.go`, `backend/cmd/mock-rbi-cms/main.go`)
**Who/usage:** Compliance; submit from the Annexure-A tab, monitor/sync on `/compliance/rbi-cms`.
**Data:** `rbi_cms_submissions`, `annexure_a_reports`, mock endpoints.

#### D3. Data erasure / RTBF
**Why:** DPDP Act 2023 right-to-erasure — redact PII after the legal-hold window while keeping the audit chain intact via tombstones.
**How:** `POST /v1/customers/{id}/erasure-request` marks the customer + hash-chain audits. The `redaction-job` sweep (CLI: `make m6-redact`) **actually wipes** PII (channel content, draft bodies, geo, names), hard-deletes `identities`, soft-deletes the customer (keeps CIF), and writes per-column `redaction_log` rows + a tombstone audit event. (`backend/cmd/gateway/erasure.go`, `backend/cmd/redaction-job/main.go`)
**Who/usage:** Compliance; `/compliance/erasure` is a read-only console (sweep is out-of-band).
**Data:** `customers`, `identities`, `channel_touches`, `draft_replies`, `redaction_log`, MinIO.

#### D4. Internal Ombudsman review
**Why:** RB-IOS mandates an Internal Ombudsman who independently reviews complaints the bank intends to reject, before the final response.
**How:** Customer rejection (`POST /v1/tickets/{id}/reject-resolution`) opens a level-7 escalation + an `internal_ombudsman_reviews` row (`decision='pending'`) + audit. Reviews surface read-only on `/compliance/io-reviews` and feed Annexure-A section 8 + the DSB count. (`backend/cmd/gateway/handlers.go`, `incidents.go`)
**Who/usage:** Compliance; `/compliance/io-reviews` queue. *Recording a decision is not yet wired — see Known-Gaps.*
**Data:** `internal_ombudsman_reviews`, `escalations`.

#### D5. Incident clustering & surge
**Why:** One outage spawns dozens of complaints; ops should fix once and be alerted before the call-centre floods.
**How:** `cluster-detector` ticks every 30s, groups last-N-minutes tickets by `(home_city, category)`, and fires an `incidents` row when a bucket ≥ threshold (default 5). Severity ramps P3→P0 by volume. Publishes `incidents.detected`. **Resolve "fix once, reply to all"** takes one operator narrative and fans out a personalised reply to every open child ticket via the dispatcher. (`backend/cmd/cluster-detector/main.go`, `backend/cmd/gateway/incident_resolve.go`)
**Who/usage:** Detection automatic; supervisor/compliance use the bulk-resolve narrative on `/incidents/[id]`.
**Data:** `incidents`, `tickets.incident_id`, Kafka `incidents.detected`.

---

## 3. Platform foundation

### 3.1 Authentication & RBAC
Real OIDC: **Dex** (dev users `agent`/`supervisor`/`compliance`/`admin`, all password `samadhan`) → NextAuth (PKCE, 8-hr JWT) forwards the Dex ID token as a Bearer to the Go gateway, which validates signature/aud/exp on every `/v1/*` route and **fails closed** if the issuer is unreachable. **Roles come from the DB**, not the token (joined per request). Enforced via `RequireRole(...)` middleware + inline `HasAnyRole(...)`. (`frontend/src/lib/auth.ts`, `backend/internal/auth/jwt.go`)

### 3.2 PII masking matrix
Single decision point `backend/internal/pii/`. Agent/supervisor/admin see **masked** phone (last-4) & email; **compliance sees full**. Applied at API egress on the only three endpoints that return a customer phone (ticket list, ticket detail, dashboard at-risk). Unit-tested. (`pii.go`, `pii_test.go`)

### 3.3 Role-based navigation
`Sidebar.tsx` filters nav by the user's roles, server-confirmed via `GET /v1/me`. The gating map matches the backend gates item-for-item (verified) — and pages re-gate server-side, the gateway re-gates again: defence in depth. `admin` is deliberately **not** a compliance superuser.

---

## 4. Screen-by-screen guide

| Page | Who | What it does |
|---|---|---|
| `/dashboard` | all | 24h ops overview: KPI cards, A/B/C mix, SLA-at-risk (phone masked), P0 incidents, activity feed. Real data. |
| `/tickets` | all | Work queue (50 most-recent parent tickets). Client-side filter/search/saved-views/density/sort. |
| `/tickets/[id]` | all view; staff act | Full workspace — tabs: Overview, Conversation, AI, Audit, Annexure-A, Workspace. Reply/resolve/notes/reassign/4-eyes/CMS. A staff-only **"Show technical details"** toggle hides model/JSON/hash internals from bankers by default. |
| `/incidents`, `/incidents/[id]` | all view; sup/comp resolve | Surge clusters; "fix once, reply to all" bulk resolve. |
| `/queues` | agents claim; mgmt monitor | Pull-based claim-next + agent presence/availability board. |
| `/compliance/four-eyes` | supervisor, compliance | Maker-checker approval queue (Approve/Deny). |
| `/compliance/erasure` | compliance | DPDP erasure console (read-only; sweep via CLI). |
| `/compliance/io-reviews` | compliance | Internal Ombudsman review queue. |
| `/compliance/rbi-cms` | compliance | RBI CMS submissions + status sync + monthly DSB return. |
| `/compliance/audit` | compliance | Paginated hash-chained audit explorer with integrity check. |
| `/reports` | sup/comp/admin | MIS: ticket aging, SLA compliance, FCR, agent productivity — real SQL. |
| `/trends` | sup/comp/admin read; comp/admin refresh | Trends over time + Gen-AI root-cause clustering (cached narratives). |
| `/heatmap` | all | Geo heatmap of complaint volume. |
| `/walk-in/new` | agent/sup/comp | Branch walk-in intake form (feeds `ingestion-branch`). |
| `/mock` | all-but-ops | Mock channel injectors for the demo. |
| `/settings` | admin | **Stub** ("Coming Soon"). |

---

## 5. How to run & demo

```bash
make up          # bring up the full stack (Postgres, Kafka, Qdrant, MinIO, Dex, all services) --wait
make seed        # synthetic customers, RBI circulars, complaint categories
make demo-full   # fully-populated, deterministic demo state (recommended for presenting)
make demo-trends # adds the trends/RCA demo data
# log in at the dashboard as compliance / samadhan to see everything
```

Other useful targets: `make logs`, `make reset` (wipe + re-seed, destructive), `make m6-redact` (run the erasure sweep), `make m18-mailpit` (view captured outbound email), `make validate` / `make lint` / `make test`.

### Suggested 5-minute demo narrative
1. **Intake → unification.** Inject the same complaint on two channels (`/mock`) → show they converge to one ticket with both channel touches (dedup).
2. **AI resolution.** Open a Class A ticket → show triage class/severity/RBI badge + rationale → the AI assistant's tool trace (toggle on "technical details") → the RAG-cited draft → **auto-sent**.
3. **Human-in-the-loop.** Open a Class C (fraud) ticket → draft is held "awaiting HITL" with the *reason* shown → agent edits and sends.
4. **Governance.** Request a 4-eyes co-sign → show resolve is now **blocked** → approve it on `/compliance/four-eyes` → resolve succeeds. Show the SLA countdown + the **hash-chained audit trail** (chain-intact badge).
5. **Regulatory close.** Compliance generates the **Annexure-A PDF** in one click → submits to RBI CMS → show the monthly DSB return. Then `/incidents` → "fix once, reply to all" → `/trends` root-cause narrative.

> Be ready for the inevitable judge question — *"is this real?"* — with [`SAMADHAN-Known-Gaps.md`](SAMADHAN-Known-Gaps.md): the pipeline, governance, audit chain, and Annexure-A PDF are real; the bank's external systems are deliberate mocks.
