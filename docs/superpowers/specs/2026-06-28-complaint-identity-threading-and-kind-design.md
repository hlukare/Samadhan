# SAMADHAN — Complaint Identity, Threading & Kind

> **Status:** Draft for review · **Date:** 2026-06-28
> **Scope:** Two coupled defects in how inbound messages become (and re-join) tickets, and how a *query* is distinguished from a *complaint*.
> **Out of scope (sibling spec):** Identity = CIF + authentication + multi-account disambiguation (the "family phone" / "which account" problem). Noted at the end; not designed here.

---

## 1. Problem

Two symptoms, **one root cause**: the system *computes* the right signals (thread linkage, alleged deficiency, resolution class) but treats them as **runtime behaviour**, never as **identity**. So:

1. **A customer reply spawns a new ticket** instead of continuing the conversation — on email it's a fully separate ticket; on Telegram it's a new-then-merged ticket with the reply stranded on the child.
2. **A query is treated as a complaint** — every inbound becomes a "complaint" ticket; the A/B/C class only toggles auto-send, nothing structural.

### Current behaviour (evidence)

- `ticket-svc.createTicket` (`backend/cmd/ticket-svc/handler.go:213`) **always `INSERT`s a new ticket**; no thread lookup before insert.
- Thread-append rules (Ops Spec §3 Rule 1/2) were **deferred** (M19) to *post-triage*; `applyMergeDecision` (`triage_handler.go:222`) marks the already-created ticket `merged` and links a parent — the row still exists.
- `emailThreadID` (`backend/cmd/ingestion-email/main.go:466`) returns `In-Reply-To` first → on a reply-back that's **our** `<…@samadhan.in>` id → matches nothing. `References` fallback can't fire: the **IMAP path never captures `References`**.
- Dedup rules are **topic-blind** and short-circuit the semantic rule: `evaluate_pre_cosine` (`ai-service/app/dedup/rules.py:183`) runs handle-based Rule 2 / reopen *before* cosine Rule 3, top-wins. For Telegram/WhatsApp `external_thread_id` is a **per-customer-channel constant** (`chat_id`/`wa_id`), so it always matches → Rule 3 never runs → unrelated complaints merge/reopen.
- No ticket-level `kind`. The `tickets` comment literally reads *"Canonical complaint."* Class A only changes auto-send (`auto_send.py:63`); a query still gets a `SAM-…` number, queue slot, SLA clock, and is counted as a complaint. `rbi_reportable` is stored but only *splits a count*, never *excludes* (`rbi_cms.go`).
- The classifier picks class from the **topic intent code**, with **no deficiency detector** — so "my balance is wrong, money missing" can land as `account_query` (Class A) and be auto-answered as a benign lookup.

---

## 2. Principles (grounded in real systems)

From a survey of RBI CMS / RB-IOS, SBI, HDFC, Zendesk, Salesforce Service Cloud, Freshdesk + ITIL:

1. **A ticket = one grievance/issue**, never a chat session or a customer. Different topic → different ticket, linked. *(Universal; RBI strictest: one alleged deficiency = one complaint number.)*
2. **Threading is by an explicit per-ticket token**, embedded in outbound and read back on inbound — never a bare per-customer channel handle. Banks: the complaint **reference number** (customer cites it). CRMs: a hidden token (Salesforce `thread::…::`, Zendesk encoded id, Freshdesk hidden id) + RFC `Message-ID`/`References` as fallback. Salesforce's token default exists *specifically to prevent duplicate cases*.
3. **Two terminal states.** A *soft* "resolved" state with a **short** grace window (hours–days) where a same-topic reply reopens; a *hard* "closed" state where any reply creates a **new, linked follow-up** — not a reopen. Banks are stricter still: a settled complaint is essentially never reopened (RBI re-filing the same settled subject is "non-maintainable") — re-contact gets a **new linked number**.
4. **Topic gates append/reopen.** Same channel + recency is necessary, never sufficient. Different topic → new linked ticket.
5. **The 30-day RBI figure is the response/escalation deadline, not a reopen window.** Reopen windows, where they exist, are short (e.g. 48h / 4 days).
6. **Query/request ≠ complaint, and it's regulator-mandated.** A complaint *requires an alleged deficiency in service*; pure queries/requests are non-maintainable as complaints (contact-centre business). SBI/HDFC carry distinct Request vs Complaint record types; ITIL splits Service Request vs Incident.

---

## 3. Part A — Ticket identity & conversation threading

### 3.1 The thread token

- **Primary key = the ticket number**, embedded in **every** outbound message (we already do in the ack; extend to substantive replies) and parsed on every inbound. This is exactly today's Rule 1 (`SAM-…` regex) — promote it from a late dedup rule to the primary threading primitive.
- **Email fallback:** also capture and match `Message-ID` / `References` (root token). Requires capturing `References` on the **IMAP path** (parse from the raw RFC822 headers we already read in `extractEmailText`; go-imap's envelope omits it).
- **Demote `chat_id`/`wa_id`** from "the thread" to a *weak, short-window candidate-finder* only. It identifies the customer+channel, not the conversation.

### 3.2 Split the conflated field

`external_thread_id` today means two different things. Split into:

- `conversation_token` — stable per-ticket id (ticket number / email root / our embedded token). Used to **match a reply to its ticket**.
- `channel_address` — per-customer-channel handle (`chat_id`, `wa_id`, email address). Used for **reply routing only**, never for identity.

### 3.3 Status model

`open → pending(_customer/_ops) → resolved(soft) → closed(hard)`

- `resolved` carries a **72h grace window**. A same-topic reply within it → **reopen**.
- `closed` is terminal. Any reply → **new ticket, linked** (`related_ticket_id`) to the original.

### 3.4 The decision (made at intake, before/at ticket creation — not post-triage)

| Inbound message | Decision |
|---|---|
| Carries ticket no. / our thread token → resolves to a ticket | that ticket: append if open; if `resolved` & same topic & in grace → reopen; if `closed` → new linked |
| No token, **same topic** as an open ticket for this customer/channel | append |
| No token, same topic as a `resolved` ticket within grace | reopen |
| **Different topic**, or ticket `closed`, or grace elapsed | **new ticket, linked** (customer-360) |
| No candidate | new ticket |

**Topic gate = the semantic/intent check (today's Rule 3 + triage intent).** It must run for the candidate; handle rules must **not** short-circuit it. `chat_id`/`wa_id` only *surface candidates*; topic + state decide.

### 3.5 Pipeline reorder — identity decided *before* ticket creation

Classification runs **before** ticket identity, so the append/reopen/new decision is made before any ticket row exists. This removes cruft: no transient row, no `current_ticket_id` self-exclusion, no merge-then-reparent.

```
complaints.identified (customer resolved)
  → intake decision stage:
      1. Token lookup (no classify): SAM-… in text OR email conversation-root → existing ticket?
           active → append · resolved ≤72h & same-topic → reopen · closed/elapsed → new (linked)
      2. No token → classify here → topic-gated candidate match
           (cosine ≥ existing threshold AND same intent family; chat_id/wa_id = candidate only)
           → append / reopen / new
      3. Materialize: create ticket OR append channel_touch; persist triage; emit unified(+classification)
  → ack (see §3.6)
  → agent loop for new Class B/C (unchanged)
```

**Consequences:** dedup rules drop the `current_ticket_id` self-exclusion (pre-create, there is no self); `merge_decision` (create-then-merge) is replaced by a **direct append** at the decision stage. **Qdrant:** the dedup *search* runs pre-ticket (nothing to exclude); the intent-vector is **carried on `complaints.classified`**, forwarded by ticket-svc on the post-materialize event, and **upserted keyed by the real `ticket_id` for NEW tickets only** (append/reopen add no vector) by a small post-materialize indexer — no orphan points.

**Contracts (contract-first, `make codegen` + `make validate` after):** `ticket_id`/`ticket_no` become **non-required** on the pre-decision event and are stamped at materialization; the reshaped `complaints.unified` carries the **classification + decision (new/append/reopen)** so classification isn't a separate post-ticket round trip. Exact wire topology finalized in the contracts task.

### 3.6 Two-stage acknowledgement

- **Intake (instant):** a content-light receipt — *"We've received your message"* — with **no ticket number**, sent the moment the message lands. Preserves literal immediacy independent of classification latency.
- **Post-decision (numbered):** the lodgement ack carrying the reference number, after the identity decision. For a **token follow-up** on an open ticket (e.g. an email reply), the numbered ack is suppressed / replaced by a continuation note — no new number.

---

## 4. Part B — Query vs complaint as a first-class kind

### 4.1 Diff on *deficiency*, not *topic*

`kind ∈ {complaint, request}` becomes an **explicit triage output**, decided by the RBI test — *is a deficiency in service alleged / dissatisfaction expressed / redress sought?* — **independent of the topic intent**. (Same topic can be either: "what's my balance" = request; "my balance is wrong, money missing" = complaint.)

- **Bias to `complaint` on any doubt.** Misclassifying a complaint as a query (auto-replying to a real grievance) is far costlier than over-logging a query; RBI penalises missed complaints, not extra records.
- **Auto-send guard:** the `auto_send` gate additionally refuses to auto-resolve anything carrying a deficiency/anger signal, even if it slipped into Class A.

### 4.2 Make the difference structural

| | `request` (query) | `complaint` (grievance) |
|---|---|---|
| Lifecycle | auto-answer → auto-close | full grievance lifecycle |
| Grievance queue | excluded | included |
| Complaint counts / RBI reports | excluded | included (per `rbi_reportable`) |
| UI label | "Query" | "Complaint" |

The data already exists (`resolution_class`, `rbi_reportable`); this spec **uses** it to separate the entity instead of only gating auto-send. Add `tickets.kind`.

---

## 5. Data-model changes (summary)

- `tickets`: add `kind`; add `conversation_token` + `channel_address` (replacing the overloaded `external_thread_id`); formalise soft/hard status; reuse existing `parent_ticket_id` / `related_ticket_id`.
- `channel_touches`: append path must attach to an existing ticket (already supports `ticket_id`).
- Reuse `complaint_categories.resolution_class` / `rbi_reportable_default`; `kind` is the new axis layered on top.

---

## 6. Out of scope — sibling spec

**Identity = CIF + authentication + multi-account disambiguation.** Today phone *is* identity (`identities UNIQUE(type,value)`, 1 phone → 1 customer, no auth). The real-bank model — CIF as the anchor, phone as a handle, step-up auth graded by sensitivity, "which account?" inferred from `transaction_refs` then asked, `ambiguous_identity` → HITL — is a separate security-model change and gets its own spec.

---

## 7. Resolved decisions

1. **Reopen grace window** for soft-`resolved` tickets = **72h**.
2. **Queries persist as a full row** (`kind=request`, auto-closed) — keeps the audit trail + customer-360, stays out of complaint scope.
3. **Same issue after hard-`closed`** → **new linked ticket only**, never reopen (bank-faithful; RBI treats re-filing a settled subject as non-maintainable).
4. **"Same topic"** = `cosine ≥ the existing Rule-3 dedup threshold` **AND** same **intent family** (not exact intent code — a follow-up often lands on a sibling intent). Reuse the existing cosine constant; do not introduce a new one.
5. **Pipeline = full pre-create reorder** (§3.5): classify before deciding ticket identity; no transient row.
6. **Acknowledgement = two-stage** (§3.6): instant numberless receipt at intake + numbered ack after the decision.

---

## 8. Testing approach

- Unit: `emailThreadID`/token extraction (reply-back resolves to original; our own `@samadhan.in` id ignored; IMAP `References` root parsed).
- Unit: deficiency→`kind` classifier on the paired examples (balance lookup vs "balance is wrong").
- Integration (real Postgres, testcontainers): inbound → reply → reply-back appends (no new ticket); KYC-resolved + UPI on same Telegram chat → new linked ticket (not reopen); query → auto-closed, absent from grievance queue/counts.
