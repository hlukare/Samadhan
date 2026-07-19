# SAMADHAN — Known Gaps & Honest Audit

> **Purpose:** the candid "what's real vs. stubbed vs. unfinished" map. Every item here was *verified in code* (file:line), not guessed. Use it to (a) decide what to fix before the demo, and (b) answer the judges' inevitable *"is this real?"* with confidence instead of hand-waving.
>
> Companion to [`SAMADHAN-System-Guide.md`](SAMADHAN-System-Guide.md).

## How to read the tags

| Tag | Meaning |
|---|---|
| **VERIFIED** | Implemented, correct, and (where noted) tested. Lead with these. |
| **MOCK** | A deliberate stand-in for a UBI production system. Not a bug — *say so out loud.* |
| **INCOMPLETE** | Built partway / deferred. Often has a roadmap line admitting it. |
| **DIVERGENCE** | Code differs from what a doc or contract claims. Usually still functional. |
| **BUG** | A genuine logic error or inconsistency that can produce wrong behaviour. |

---

## 1. What is genuinely real (verified) — lead with this

These are implemented and correct; several are unit-tested. This is the spine of the pitch.

- **The full pipeline runs end-to-end over Kafka** — triage → agent → drafter → dispatch are separate consumers/producers with idempotent publishing.
- **The LangGraph agent is real**, not a script — a compiled `StateGraph` with a `ToolNode` and three tools hitting real Postgres/Qdrant; LLM calls are real (Groq/Gemini/Ollama).
- **Triage is rule-firewalled** — the LLM only *proposes*; class (A/B/C), severity, and RBI-reportable are computed by a deterministic rule engine. The model can raise severity, never decide it.
- **Channel intake is robust** — sha256 idempotency + shadow-logging, fail-open spam gate, ClamAV attachment scanning, and stub-merge-race resolution via `ON CONFLICT (type,value)`.
- **Dedup Rules 1/2/reopen/related are correct and audited** — every merge writes a hash-chained event; there is no AI silent-merge.
- **Dispatch is idempotent** on `(ticket, draft, channel)`, resolves the ticket on send, and audits it.
- **Annexure-A is a genuine 10-section reportlab PDF** — SHA-256 hashed, stored in MinIO, downloaded via a JWT-safe server proxy.
- **DPDP erasure actually wipes PII** (channel content, draft bodies, identities hard-deleted, customer soft-deleted) with per-column `redaction_log` tombstones.
- **Incident clustering is genuinely automatic** — a timer service writing `incidents` from live SQL aggregates, not seeded.
- **SLA business-hours math is sound and tested** — half-open windows, weekend/holiday skip, correct pause/resume (adds back only business minutes), warn/breach skip paused tickets.
- **Four-eyes maker≠checker is atomic** (enforced in the SQL `WHERE`), and the resolve-blocking guard is now implemented across all three manual resolve paths.
- **The audit log is append-only at the DB level** — `BEFORE UPDATE/DELETE` triggers reject mutation; Go and Python share one hash chain.
- **PII masking is consistent and complete** across every endpoint that returns a phone; unit-tested.
- **Auth is real OIDC** — PKCE, JWT signature/aud/exp validation, fail-closed on issuer unreachable, roles from the DB (not the token).
- **Navbar gating matches the backend gates** item-for-item (verified table in the platform audit).
- **MIS reports and Trends/RCA are real SQL aggregations**, not placeholder data.

---

## 2. Before you demo — prioritized checklist

Ranked by demo impact. The top three can each silently break a live demo.

| # | Item | Tag | Impact on demo | Effort |
|---|---|---|---|---|
| 1 | **Default LLM provider is `stub`** | DIVERGENCE | With default config, triage runs on canned output and the **agent + drafter workers never start** (they self-disable without real creds). The AI pipeline looks dead. | Set `LLM_PROVIDER` + key (Groq/Gemini) in `.env` before demoing. |
| 2 | **Assurance tier is never written → every ticket is `STUB`** | INCOMPLETE | The auto-send "VERIFIED" path can never fire; only the *informational* branch auto-sends. Fine if you demo Class A informational, but don't claim OTP-verified auto-send. | Frame around informational auto-send, or seed a VERIFIED ticket. |
| 3 | **IO review decisions can't be recorded** | INCOMPLETE | `/compliance/io-reviews` shows only `pending` rows; there's no endpoint/button to uphold/reverse. The IO queue is a dead-end on screen. | Demo it as the review *intake*; or add the decision endpoint (small). |
| 4 | **Erasure page has no "request" button** | INCOMPLETE | You can't initiate an erasure from the UI; requests must be seeded/curl'd, and the sweep is CLI-only (`make m6-redact`). | Pre-seed a request; run the sweep from terminal during the demo. |
| 5 | **`§16.2` security controls over-claimed** | DIVERGENCE | MFA, rate-limiting, OPA/ABAC, JTI logout blocklist, CSP/HSTS — **none are built**. Don't list them on a slide. | Pitch only what's real: RBAC, OIDC, JWT, PII masking, 4-eyes, audit chain. |
| 6 | **Settings page is a "Coming Soon" stub** | INCOMPLETE | Clicking it shows nothing. | Skip it in the demo path. |

---

## 3. Gaps by subsystem

### 3.1 Intake (channels · identity · dedup)

- **[DIVERGENCE] No `dedup-svc`; dedup runs *after* ticket creation, not merge-or-create.** The contract (`complaints.unified.v1`, x-producer `dedup-svc`) and Ops Spec §3 describe dedup before ticket creation; in code `ticket-svc` always creates a ticket, then triage computes the merge and `ticket-svc` applies it retroactively (`triage_handler.go`). Every duplicate burns a `ticket_no` and a triage audit row before being marked `merged`. Functionally correct (children hidden), but event semantics differ from the contract.
- **[INCOMPLETE] Assurance tiers (`ANONYMOUS`/`STUB`/`VERIFIED`) are never set.** Columns exist and are *read* by the auto-send gate, but no path writes them — every ticket stays `STUB`. No OTP/verification flow exists. (See checklist #2.)
- **[BUG] Qdrant ticket vectors are never updated on merge/close/resolve.** `upsert_ticket` always writes `status="open"` and nothing ever updates it, so the cosine-dedup `status="open"` filter can match already-closed/merged tickets — violating "OPEN tickets only." (Rules 1/2 query Postgres directly and are unaffected.) (`triage_worker.py`, `qdrant_db.py`)
- **[BUG] `tickets.secondary_intents` is computed by triage but never persisted** — the apply UPDATE omits the column, so multi-intent complaints lose their secondary labels. (`triage_handler.go`)
- **[DIVERGENCE] Dedup Rule 4 (same-category → append `secondary_intents`) isn't implemented** — the whole 0.55–0.85 band collapses into `child_of` regardless of category. (`triage_worker.py`)
- **[DIVERGENCE] No complaint-vs-service_request intent gate.** Ops Spec §1 wants inbound classified and only `complaint` flowing to tickets; in code every non-spam inbound becomes a ticket. The `service_requests` table exists but nothing writes to it from intake.
- **[INCOMPLETE] Multi-CIF ambiguity & `match_confidence` never set; mock-CRM lookup (resolution step ii) absent** — a real customer messaging from an unrecorded channel always becomes a stub. (`identity-svc/handler.go`)

### 3.2 AI resolution core

- **[DIVERGENCE] Default LLM provider is `stub`, with no hard production guard.** The stub returns canned triage JSON; with no real creds the agent + drafter workers silently disable (`main.py` logs `agent_drafter_disabled`). The docstring claims production refuses to start on stub — that guard doesn't exist. (See checklist #1.)
- **[DIVERGENCE] Embedding model is `multilingual-e5-large`, not BGE-M3** as the OpenAPI/docstrings state. Both are 1024-dim so it works, but the contract is inaccurate.
- **[DIVERGENCE] Confidence is the agent's self-reported number**, not an independently computed `auto_send_score`; Class A informational runs hardcode `0.9` so the gate passes. The 0.85 threshold is real and enforced — but the score is model self-assessment.
- **[DIVERGENCE] Auto-send hard-block matches `\brbi\b` against raw text** — many legitimate Class A complaints mention "RBI" and get held. Conservative-correct, but broader than the triage regulator set.
- **[DIVERGENCE] The auto-send Kafka path bypasses the four-eyes guard** (the guard is only on the manual gateway paths). Exposure is narrow — only Class A auto-sends, and borderline-Class-B co-sign isn't auto-routed — but a pending co-sign on a Class A ticket wouldn't block auto-resolve.
- **[INCOMPLETE] `/v1/agent/resolve` and the SSE `/resolve/stream` are in the OpenAPI but not implemented** — only `POST /v1/agent/run` exists. There's no live-trace SSE stream; the real flow is Kafka-driven.
- **[INCOMPLETE] `agent.completed.agent_run_id` is a fresh random UUID**, not the persisted `agent_runs.id` (harmless today — the drafter keys off ticket id).
- **[INCOMPLETE] Citations with no `source_id` are silently dropped** (table CHECK requires exactly one source set).
- **[INCOMPLETE] No backpressure / classification-only mode** (Ops Spec §11.2) — workers process serially regardless of queue depth.
- **[MINOR] Class B `ops.action.requested` is published outside the triage transaction** — a crash between commit and publish leaves no ops action; re-triage re-emits, but consumer-side dedup on `action_id` wasn't verified.

### 3.3 Governance & controls

- **[DIVERGENCE] The `sla_policies` table is dead.** SLA windows come from an in-code severity map; `sla_policies` is never read and not seeded, so the documented `(category, product, channel, severity)` matrix with priority tie-break does nothing — category/channel never affect deadlines. (`scheduler/main.go`)
- **[INCOMPLETE] Approving a four-eyes request does NOT auto-execute the gated action** — it only flips status + audits; the maker must still manually re-drive the action. (`four_eyes.go`)
- **[INCOMPLETE] The auto-send Kafka path is not four-eyes-guarded** (same item as AI-core; listed here for completeness).
- **[INCOMPLETE] No backend audit-chain verification.** The chain is *written* but nothing server-side recomputes it; tamper-evidence is latent (a `DISABLE TRIGGER` bypass would go undetected). Note: the **frontend** does a client-side prev→this integrity check on the ticket Audit tab and `/compliance/audit` — but there's no authoritative server verifier. (`backend/internal/audit/`)
- **[DIVERGENCE] The audit chain only extends from M6 forward** — M1–M5 / seed transitions aren't chained, so full-history verification hits a genesis gap.
- **[BUG-risk] Escalation keyword matching is naive substring.** `legalKeywords` includes the bare token `"court"` matched by `strings.Contains` — "courtesy", "Court Road" trip a `legal_threat` → compliance/L5 escalation. The regulator list guards with spaces; `legal`/`court` don't. (`escalation.go`)
- **[INCOMPLETE] Escalation reasons `reopen_repeated` and `severity_increase` are in the schema CHECK but no producer emits them.**
- **[INCOMPLETE] No dedup on the triage-time escalation producer** — re-triage inserts duplicate `regulatory_priority`/`fraud_suspected` rows (the scheduler producers *do* dedup).

### 3.4 Compliance & regulatory

- **[INCOMPLETE] No way to record an IO decision.** Reviews are only ever created `pending` and listed read-only; there's no endpoint to set upheld/reversed/partially-reversed, assign a reviewer, or stamp `decided_at`. The schema, Annexure renderer, DSB count, and UI filter all support the four states — but every review is stuck pending. (Roadmap M5 defers this.) (See checklist #3.)
- **[INCOMPLETE] Erasure page has no "request erasure" action** — it's a read-only table; the empty state literally tells you to call the raw endpoint. Sweep is CLI-only. (See checklist #4.)
- **[INCOMPLETE] Erasure default legal-hold is 0 days** (`redaction-job`), i.e. immediate eligibility — honest demo default, but production must set `LEGAL_HOLD_DAYS`.
- **[MOCK — by design] RBI CMS submission is fully mocked** — in-memory, wall-clock status progression; the stored `rbi_acknowledgement_no` is the mock's synthetic id. The source header says so. *Pitch it as an "integration-shaped stub."*
- **[INCOMPLETE] CMS submit has no failure handling** — an unreachable CMS aborts before writing any row; the `failed`/`pending` status + `error_message` columns exist but are never set, and there's no retry/queue.
- **[INCOMPLETE] Annexure-A action-taken/timeline sections are only as rich as the upstream agent run** — when `findings` lack `next_steps`/`promised_actions`, section 5 falls back to a generic line and section 6 is omitted. The PDF is real and complete; the content depends on the agent.
- **[INCOMPLETE] Incident lifecycle is partial** — only `geo_time_cluster` detection (the `category_rate_anomaly` / `transaction_ref_overlap` enum values are unimplemented); no auto-close on inflow stop; no `investigating`/`false_positive` transitions from the UI; `affected_product` is a category fallback.

### 3.5 Platform (auth · UI · reporting)

- **[DIVERGENCE] `§16.2` over-claims auth controls.** MFA/TOTP, rate-limiting, JTI/Redis logout blocklist, OPA/ABAC, and CSP/HSTS/X-Frame headers are listed as "built" but **none exist** (gateway sets only `Content-Type` + `X-Request-Id`; no headers block in `next.config`). Real: RBAC, OIDC, JWT validation, PII masking, 4-eyes, audit chain. (See checklist #5.)
- **[VERIFIED] Queue scoping on ticket actions.** Agents can only act on a ticket that is assigned to them, sits in one of their `queue_memberships`, or is not yet routed to any queue; supervisor/compliance act across all queues (oversight). Enforced via the `requireTicketQueueScope` wrapper on the per-ticket write routes (reply, send-draft, draft-reply, notes, playbook, status, reassign, reject-resolution, ticket four-eyes) and inline in `bulk-status` (body-supplied ids bypass the path wrapper). Out-of-scope → `403 out_of_queue_scope`. (`agent_assignment.go` `agentCanAccessTicket`)
- **[INCOMPLETE] Queue scoping covers *actions*, not *reads*.** `GET /v1/tickets/{id}`, the ticket list, and analytics are still bank-wide for any staff role — an agent can view (but not act on) other queues' tickets/PII. Deliberate: read-scoping risks breaking the dashboard/analytics and needs a visibility decision first.
- **[INCOMPLETE] `claim-next` is not membership-checked.** `POST /v1/queues/{queue_id}/claim-next` scopes by `queue_id` in the path but doesn't verify the caller is a member of that queue, so an agent could claim from another team's queue. Easy follow-up (same `queue_memberships` check, keyed by queue_id).
- **[VERIFIED] Audit `actor_id` is the internal `users.id`.** Earlier post-Auth0 divergence (some paths wrote the Auth0/Dex `sub` instead of the UUID) is normalized across erasure, incident resolve/status, and walk-in `recorded_by`/uploader — the hash chain now uses one `users`-joinable actor everywhere.
- **[PARTIAL] `auth_events` covers login/logout, not login-failure/MFA.** `login_success` (+ `users.last_login_at`) and `logout` are now written: NextAuth calls `POST /v1/auth/login` / `/v1/auth/logout` (Bearer id_token) at the login/logout moment (`frontend/src/lib/auth.ts`; `backend/cmd/gateway/auth_events.go`). Still missing: `login_failed`, `mfa_*`, `token_refresh` — those happen inside Dex/Auth0 and aren't visible to NextAuth; capturing them needs an Auth0 Log Stream → ingest.
- **[INCOMPLETE] Dev auth shim** — Dex uses static passwords (all `samadhan`), SQLite storage, `skipApprovalScreen`, and a literal dev client secret. It's real OIDC with dev creds — acceptable for a hackathon, and labeled as such.
- **[INCOMPLETE] Settings page is a stub** with no server-side role gate (harmless — it renders nothing). (See checklist #6.)
- **[DIVERGENCE — housekeeping] An in-progress ticket-detail UI refactor was abandoned.** The session-start git snapshot showed new `ReplyComposer.tsx`/`TicketControls.tsx` + a deletion of `TicketWorkspace.tsx`/`SendDraftButton.tsx`; the working tree was since reverted, so the shipped page is the tabbed `TicketDetailClient` + `TicketWorkspace` version (the one recently hardened with the 4-eyes guard, enum humanization, and the "technical details" toggle). Nothing is broken — just noting the discarded WIP so it isn't mistaken for missing code.

---

## 4. Honest framing for judges

- **"Is the AI real?"** → Yes. Real LangGraph agent, real tool calls against the DB, real RAG over RBI circulars, real LLM. The *only* caveat is the default config ships with a stub provider — set a key and it's live.
- **"Are you actually integrated with banks/RBI?"** → No, and by design. Finacle/NPCI/CRM/RBI-CMS are mocks shaped like the real integrations — the point of an on-prem hackathon build is to prove the *platform*, not to hold UBI's production credentials.
- **"Is the audit trail trustworthy?"** → It's append-only at the database level (triggers reject mutation) and SHA-256 hash-chained, with a client-side integrity check. The honest gap is there's no *server-side* re-verification job yet.
- **"What would you finish first for production?"** → (1) wire IO-decision recording, (2) the erasure request/sweep UI, (3) a server-side audit verifier, (4) the `sla_policies` matrix, (5) auto-execute on four-eyes approval. All are scoped, none are architectural.
