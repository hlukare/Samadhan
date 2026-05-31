# SAMADHAN — Production-Grade Backlog & Build State

> **Purpose:** a resumable record of (a) what a real bank prod-grade complaint
> platform has that we're still missing, and (b) the running state of the
> hardening work, so any future conversation can pick up without re-deriving.
>
> **How to resume:** read this file + `docs/SAMADHAN-Operations-Spec.md` §10.5
> (milestone ledger). Update the "Build state" section as items land.

---

## Build state (most recent first)

### Done this push (committed, verified live)
- **Demo staging pass** — `seed/demo_stage.sh` (+ `make demo-stage` / `make demo-full`): runs after `make demo` and fast-forwards lifecycle to a fully-populated, realistic state so every analytics surface shows real numbers — adds 2 more demo agents + presence, distributes tickets across agents (resolved / active / unassigned), back-dates opened_at/resolved_at + sets SLA deadlines (one breached), and generates 2 real Annexure-A PDFs + 1 RBI CMS submission. Deterministic + idempotent (stable `ticket_no` bucketing). Verified: SLA 83.3%, FCR 70%/reopen 30%, 3-agent productivity, aging spread, 2 CMS submissions, DSB return.
- **RBI CMS two-way + monthly DSB returns** — new mock regulator service (`backend/cmd/mock-rbi-cms`, accepts Annexure-A submit + time-advancing status). Migration 015 `rbi_cms_submissions`. Gateway (compliance-only): submit latest Annexure-A → mints CMS ref + syncs `annexure_a_reports` stub columns; `/sync` polls status; `GET /v1/rbi-cms/submissions`; `GET /v1/analytics/dsb-returns` monthly MIS. `/compliance/rbi-cms` page (DSB return card + submissions table with per-row sync) + nav + ticket Annexure "Submit to RBI CMS". Verified live: submit→list→sync, stub columns updated, DSB aggregate, agent 403.
- **Agent workspace ops** — reassign/transfer (`POST /v1/tickets/{id}/reassign`), claim-next (`POST /v1/queues/{id}/claim-next`, FOR UPDATE SKIP LOCKED), presence (`agent_presence` migration 014 + `POST /v1/me/presence`), agent roster + live workload (`GET /v1/agents`), queue depth (`GET /v1/queues`). Ticket detail shows assigned agent + reassign dropdown; real `/queues` board (depth + claim + availability + presence toggle) replaces the placeholder. Verified live: claim, reassign, presence upsert, workload, role gates.
- **Reports / MIS dashboard** — `GET /v1/analytics/reports?days=N` (`backend/cmd/gateway/reports.go`, gated to supervisor/compliance/admin): open-ticket **aging** buckets (0-1d/1-3d/3-7d/7-30d/30d+ with breached split), **SLA-compliance** % (met vs breached over window), **FCR** (no-reopen + ≤2 inbound touches) with reopen rate, and per-agent **productivity** (resolved count, avg resolution hours, SLA compliance). New `/reports` page (KPI strip + hand-rolled aging bars + agent table) + sidebar nav (management-gated). Read-only, additive — no schema change. Verified live: supervisor 200 (well-formed JSON), agent 403, all four queries valid against live DB.
- **SLA pause + business-hours/holiday calendar** (Ops Spec §4) — new `backend/internal/bizcal` (business-time arithmetic: add-business-minutes / minutes-between, weekend + holiday aware; unit-tested). Migration 013 adds `tickets.sla_paused_at`, `tickets.sla_warn_at`, `business_holidays` (seeded 2026 bank holidays). Scheduler now: derives response/resolution/warn deadlines in **business time** (Asia/Kolkata 9-18, Mon-Fri, holidays skipped); **pauses** the clock when a ticket sits in `awaiting_customer` and **resumes** it (pushing every deadline forward by the lost business minutes) when it leaves — both emit `sla_events` + audit; warn/breach key off `sla_warn_at`/`sla_resolution_deadline` and skip paused tickets; breach now increments `sla_breach_count`. **Consistency fix:** scheduler previously wrote `sla_deadline` while gateway/dashboard/analytics/FE all read the never-populated `sla_resolution_deadline` — SLA card + at-risk widgets were silently always empty; scheduler now populates the columns everyone reads (`sla_deadline` reserved for the 30-day RB-IOS regulatory clock). FE ticket detail shows a "Paused — awaiting customer" badge. Verified live: back-filled 10 tickets, pause→resume round-trip with events + audit.
- `57411d4` **scheduler** (`backend/cmd/scheduler`) — SLA clocks start/75%-warn/breach, Class-C-unpicked escalation, auto-close of resolved tickets. DB-only, idempotent per tick.
- `2e14660` **Class A auto-resolve** — informational tickets run an `agent_informational_run` (no LLM) → drafter → auto-send → resolved.
- `e5962f8` **Incident bulk-resolve** — `POST /v1/incidents/{id}/resolve` fans one narrative out as personalised replies to all linked tickets + marks incident resolved. UI button on incident detail.
- `dfe6d61` **Close/reopen lifecycle** — dedup `reopen` (≤30d, parent `resolved`→`triaged`, transient merged in) + `related` (>30d, new ticket linked via `related_ticket_id`). New merge actions threaded through contract enum, Go events, dedup rules, agent worker, ticket-svc.
- Earlier this session: mock channel UI `/mock` (`7c5502f`), real WhatsApp Cloud API outbound (`2220846`), Conversation-tab merged-child rollup (`5384e2b`), dedup/grouping Scenarios tab (`8e4e282`).

### Done (analytics + governance) — verified live
- **Geo heatmap** — `GET /v1/analytics/heatmap` (city×category matrix + city totals + at-risk + active-incident flag + 24h hourly); `/heatmap` page (colour-scaled matrix + volume strip) + sidebar nav. Verified: 5 cities / 4 categories / 7 cells.
- **4-eyes maker-checker** (Ops Spec §8) — `four_eyes_requests` wired: `POST /v1/tickets/{id}/four-eyes` (maker), `GET /v1/four-eyes` + `POST /v1/four-eyes/{id}/decision` (checker, approver≠maker enforced); audit-chained. Ticket Workspace "Request 4-eyes approval" card + `/compliance/four-eyes` queue page. Verified: agent raised ₹75k large_refund → supervisor approved → agent blocked (403).

### Done (manual agent workspace) — verified live
- **Ticket "Workspace" tab** (agent/supervisor/compliance): migration 012 `internal_notes`; gateway `POST /v1/tickets/{id}/{reply,notes,status}`; ticket detail returns `notes[]`. Reply composer edits the AI draft or writes fresh (captures `draft_edits` on edit) → dispatch (+ mark_final resolves); internal notes; manual status change (audit-chained). Verified: note added, status `triaged→awaiting_customer`, manual reply → resolved + outbound.

### Known fix-forward items from this push (cosmetic)
- `related_ticket_id` not rendered on ticket detail (the >30d "related" link).
- No explicit "reopened" / "auto-closed" status badges (generic status only).

---

## Prod-grade gap list (real bank platform vs. ours)

Status: **Missing** = no code · **Partial** = exists but not production-real · **Built** = done.

### Agent workspace & HITL
- Manual reply composer / free-text — **Missing** *(building now)*
- Edit AI draft before send — **Missing** *(building now)*
- Internal notes / private comments — **Missing** *(building now)*
- Manual status change / hold / snooze — **Missing** *(building now)*
- Canned-response / template library for agents — **Missing**
- Manual reassign / transfer between queues — **Built** (`POST /v1/tickets/{id}/reassign` + reassign dropdown on ticket detail)
- Pull-from-top / claim-next — **Built** (`POST /v1/queues/{id}/claim-next`, FOR UPDATE SKIP LOCKED; claim buttons on the queues board) *(idle auto-release still Missing)*
- Agent presence / availability / workload balancing — **Built** (`agent_presence` + `POST /v1/me/presence`; `GET /v1/agents` shows live workload; queues board availability table)

### Communication & channels
- Outbound attachments / rich text — **Missing**
- WhatsApp 24h-window template enforcement — **Partial** (`template_id` column unused)
- Delivery/read receipts surfaced in UI — **Partial** (`delivery_status` stored, not shown)
- IVR/voice, letter/OCR ingestion — **Missing** (5 of 8 channels)
- Customer self-service status portal — **Missing**

### SLA, routing & workflow
- SLA clocks / breach / escalation — **Built**
- SLA pause on customer-blocker + business-hours / holiday calendar — **Built** (`backend/internal/bizcal` + scheduler pause/resume; clock consumes business time, pauses on `awaiting_customer`)
- Promised-action / commitment tracking — **Partial** (`promised_actions` table unused)
- Follow-up reminders / tickler — **Missing**
- Bulk actions on tickets — **Missing** (only incident bulk-resolve)

### Regulatory / compliance
- RBI CMS **two-way** (submit + status sync) — **Built** (mock RBI CMS service + `POST /v1/tickets/{id}/rbi-cms/submit`, `POST /v1/rbi-cms/submissions/{id}/sync`, `GET /v1/rbi-cms/submissions`; `/compliance/rbi-cms` page + ticket Annexure "Submit to RBI CMS")
- Monthly DSB / regulatory MIS returns — **Built** (`GET /v1/analytics/dsb-returns?month=YYYY-MM`; surfaced on `/compliance/rbi-cms`)
- Nodal-officer / Internal-Ombudsman decision workflow — **Partial** (review opens, can't be decided in UI)
- 4-eyes / maker-checker on money + overrides — **Missing** (₹50k threshold defined, not enforced)
- CSAT / NPS post-resolution survey — **Missing** (`customer_feedback` table unused)
- Audit hash-chain — **Built** (cross-language hash divergence + missing verifier are gaps)

### Identity, security & access
- CIF resolution via CRM + VERIFIED/OTP tier — **Missing** (stub-only; auto-send VERIFIED condition unsatisfiable)
- MFA, OPA/ABAC, JTI logout revocation — **Missing** (basic JWT + RBAC only)
- PII masking (PAN/Aadhaar) + field-level encryption — **Partial** (phone only; PAN/Aadhaar helpers unused)

### Analytics & insight
- Geo×time heatmap — **Missing** (hero-demo beat)
- Aging / SLA-compliance / FCR / agent-productivity reports — **Built** (`GET /v1/analytics/reports` + `/reports` page; management-gated)
- Root-cause / trend mining — **Partial** (incident clustering only)

### Reliability / ops
- Kafka retries / dead-letter queue — **Missing**
- Backpressure (classification-only under load) — **Missing**
- Circuit breakers on external calls — **Missing**

### Mock infra (Master Plan §11.2 promised, never built)
- `mocks/{finacle,npci,crm}` are empty `.gitkeep` dirs — agent tools read a Postgres seed table instead of a mock REST service. (RBI CMS now has a real mock service at `backend/cmd/mock-rbi-cms`, port 8093.)
- No ClickHouse, no Neo4j identity graph (both in Master Plan tech stack).

---

## Highest-leverage next items
1. Mock Finacle/NPCI/CRM REST services (agent tools still read a Postgres seed).
2. CIF/VERIFIED-OTP identity tier (unblocks the auto-send VERIFIED condition).
3. Canned-response / template library for agents.
4. CSAT / NPS post-resolution survey (`customer_feedback` table unused).
5. Reliability: Kafka retries/DLQ, backpressure, circuit breakers.

(Done: 4-eyes maker-checker · geo heatmap · SLA pause + business-hours calendar · MIS reports · agent workspace ops (reassign/claim/presence) · RBI CMS two-way + DSB returns.)
