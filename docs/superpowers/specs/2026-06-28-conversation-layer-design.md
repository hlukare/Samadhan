# Conversation Layer — Design Spec

> **Date:** 2026-06-28 · **Status:** approved (design); pending implementation plan
> **Owner discussion:** brainstormed with the user; two decisions locked by direct choice (see §3).

---

## 1. Problem

SAMADHAN is **ticket-first**: every inbound message is funnelled through `ticket-svc`'s
`classified_handler → materialize`, which **always** creates a ticket row (or merges into one).
Even a `kind=request` is created-then-auto-closed (`materialize.go:170-179`), and a
non-grievance has nowhere else to live — `channel_touches.ticket_id` is **NOT NULL** and there
is **no conversation/session/thread table** in the schema.

User-facing symptom (a real chat, customer `1386802245`, tickets SAM-2026-000022..000025):
asking a question feels like *filing a complaint* — each message becomes a ticket, a balance
query merged across channels into an unrelated complaint and was silently dropped (no reply),
and acks took 3–4 minutes because they're gated behind the triage LLM.

The fix is the standard **conversation-first** model used by in-app help bots (Amazon, Zepto,
Swiggy): the chat is the container; a **case/ticket is created only for a genuine, trackable
grievance**. Everything else (FAQ-style requests, chit-chat, OTP replies) is handled in-thread
with no ticket.

## 2. Goals / Non-goals

**Goals**
- A message can exist **without** a ticket. Tickets are minted **only** for genuine grievances.
- Inline requests (balance, statement) answered in-thread, no ticket (reuse the existing
  OTP/balance/deflect flow).
- Chit-chat (greeting / "thanks" / "ok" / emoji) gets a friendly reply, no ticket.
- A grievance ticket and the human agent's resolution reply live in the **same** chat thread
  ("connecting you to an associate…" — handoff, not a screen switch).
- Conversation-scoped dedup, which **fixes the cross-channel over-merge** (000025).

**Non-goals (this spec)**
- Rewriting ai-service dedup to be conversation-native (we *constrain* it in the router instead).
- Cross-channel "customer-360 thread" blending (Telegram + email stay separate conversations).
- Free-form LLM chit-chat answers (`system-chat` is a small templated reply set).
- Customer-side quick-reply button menus (future; PS is agent-facing).
- **Gating ticket resolution on the actual remedy** — recorded as a follow-up TODO in §13.

## 3. Locked decisions

1. **Full model fix** (user-selected): new `conversations` table; `channel_touches.ticket_id`
   becomes nullable + gains `conversation_id`; a router decides ticket-or-not. Non-grievances
   create **no** ticket row at all.
2. **Chit-chat via triage `kind`** (user-selected): ai-service triage adds a third value
   `chitchat` to `kind ∈ {complaint, request, chitchat}`. The router reads `kind`.

Defaulted (open to change during review):
- **Per-channel** conversations; key `(customer_id, channel, external_thread_id)` (fallback
  `(customer_id, channel)` when no thread id).
- **Idle window = 7 days**: reuse the active conversation if `last_activity_at` is within 7d,
  else open a fresh conversation.
- **Requests are fully ticketless** (no audit-only closed row).
- **`system-chat` replies are templated**, not LLM-generated.

## 4. Approach

Refactor `classified_handler` into a **conversation router** inside `ticket-svc` (where the DB
writer, `materialize`, and the existing auth pre-check already live). We generalize the existing
`loadLiveChallengeByThread(channel, external_thread_id)` bypass — which already catches OTP
replies before `materialize` so a 6-digit code never becomes a ticket — into a full router.

Rejected alternatives: a dedicated `conversation-svc` (new service + Kafka wiring — overkill for
a hackathon); putting it in ai-service (not the DB writer; would split conversation state across
services).

ai-service's only change: emit `kind=chitchat`.

## 5. Data model

```
conversations (NEW)
  id                 uuid PK
  customer_id        uuid  FK customers
  channel            varchar
  external_thread_id varchar NULL          -- chat_id / wa_id / email-token; NULL for IVR/branch
  status             varchar               -- 'active' | 'idle'
  assurance_tier     varchar               -- 'UNVERIFIED' | 'VERIFIED'  (moved off tickets)
  verified_until     timestamptz NULL      -- (moved off tickets)
  opened_at          timestamptz
  last_activity_at   timestamptz
  created_at, updated_at
  -- active-lookup: WHERE customer_id=? AND channel=? AND external_thread_id IS NOT DISTINCT FROM ?
  --               AND last_activity_at > now() - '7 days'

channel_touches
  + conversation_id  uuid NOT NULL  FK conversations
  ~ ticket_id        uuid NULL       (was NOT NULL)   -- a touch may have no ticket

tickets
  + conversation_id  uuid NULL  FK conversations       -- the convo a grievance was raised in
  -- assurance_tier / verified_until remain for non-chat tickets; chat flow reads the conversation

auth_challenges
  + conversation_id  uuid           -- verification is a conversation property
  ~ ticket_id        uuid NULL      -- nullable: a request flow has no ticket
```

Contract touchpoints (Contracts-first, per CLAUDE.md):
- `contracts/schema.sql` — add `conversations`, alter the three tables.
- `backend/migrations/` — new migration (see §10).
- `contracts/kafka/complaints.classified.v1.schema.json` + triage output — add `chitchat` to the
  `kind` enum (and any `kind` CHECK constraint). Run `make codegen` + `make validate`.

## 6. Conversation keying & lifecycle

- **Handle channels** (Telegram `chat_id`, WhatsApp `wa_id`): `external_thread_id` is already a
  stable per-customer handle — the conversation key.
- **Token channels** (email In-Reply-To/References, RBI-CMS `cms_complaint_id`): per-thread token
  — the conversation key.
- **No-thread channels** (IVR/branch/letter/SMS): key on `(customer_id, channel)`.
- **Lifecycle:** find the active conversation within the 7-day idle window; reuse it, else open a
  new one. `last_activity_at` bumped on every touch. A nightly/periodic job flips stale `active`
  → `idle` (reuse the scheduler).

## 7. Router flow (replaces `classified_handler.handle`)

```
1. Resolve-or-create conversation  (customer + channel + thread, 7d idle window)
2. Record inbound touch            (conversation_id set; ticket_id NULL for now)
3. Auth pre-check (existing)        OTP / last-4 reply → verify on the CONVERSATION, no ticket
4. Branch on triage.kind:
   • chitchat  → friendly templated reply ("system-chat"), NO ticket
   • request   → existing inline flow:
                   account_query/statement + CIF  → OTP challenge → answerBalance (no ticket)
                   else                            → deflect (no ticket)
   • complaint → GRIEVANCE:
                   honor merge_decision ONLY if parent ticket is in THIS conversation:
                     follow-up → append touch to that open ticket
                     else      → create ticket, link conversation_id, numbered ack
```

## 8. Behavior changes beyond "add a table"

1. **Requests become ticketless.** Drop the create-then-close in `materialize.go:170-179` for
   `kind=request`. The touch lives on the conversation; the inline flow answers.
2. **Verification moves to the conversation.** `maybeIssueAuthChallenge` / `answerBalance` /
   `submitOTP` operate on `conversations.assurance_tier` + `verified_until` + an
   `auth_challenges.conversation_id`, so balance/OTP works without a ticket. This is the riskiest
   edit (Slice-3 auth flow) — covered by tests.
3. **Merges are conversation-scoped.** The router honors a `merge_decision` only when the parent
   ticket's `conversation_id` matches the current conversation; a cross-conversation /
   cross-channel merge is **dropped → new ticket**. **This kills the 000025 bug**: an email
   "balance" can no longer merge into a Telegram complaint — it's its own email conversation,
   routed as a `request`, and answered.

## 9. ai-service change

`triage` adds `kind=chitchat`. The LLM prompt + the `TriageResult.kind` field + the classified
payload enum gain the third value. Robust across languages (Hindi/regional greetings) because it
rides the existing LLM call — no keyword list. No new Kafka topic.

## 10. Agent handoff stays in the same thread (explicit)

When a grievance ticket is created and routed to a human (HITL), the agent's resolution reply is
dispatched as an **outbound touch on the same conversation** (and linked to the ticket). The
customer experiences one continuous chat — the "an associate is now helping you" moment — never a
context switch. Outbound touches already resolve the recipient from customer identities by
channel; we additionally stamp `conversation_id`.

## 11. Migration / backfill

One migration:
1. `CREATE TABLE conversations`.
2. `ALTER channel_touches ADD conversation_id` (nullable first), `ALTER ... DROP NOT NULL ticket_id`.
3. `ALTER tickets ADD conversation_id`; `ALTER auth_challenges ADD conversation_id`.
4. **Backfill:** one conversation per existing `(customer_id, channel, external_thread_id)`
   derived from existing tickets/touches; set `channel_touches.conversation_id` and
   `tickets.conversation_id`. Existing touches keep their `ticket_id`, so nothing breaks.
5. `ALTER channel_touches ALTER conversation_id SET NOT NULL` after backfill.
Re-runnable / idempotent (per repo demo-migration convention).

## 12. Out of scope

See §2 Non-goals. Also: notification-dispatcher changes are limited to stamping `conversation_id`
on outbound touches; recipient resolution is unchanged.

## 13. Follow-ups / TODO (AFTER this spec ships)

- **Gate ticket resolution on the actual remedy.** Today `resolved` fires when a non-ack reply is
  dispatched (`dispatch/core.go:286-300`) — it does **not** check that the
  reversal/chargeback/credit completed. A money-debited ticket can be "resolved" while the (mock)
  `ops_actions` remedy is pending or even failed; `promised_actions` is unused. Follow-up: don't
  let a Class-B monetary ticket resolve until its `ops_actions` row is `completed`, populate
  `promised_actions` so the SLA engine watches the credit deadline, and wire `ops-actioner` to
  real Finacle/NPCI (the mock is the integration seam). **Tracked as the next item after this.**
- Customer-side quick-reply buttons (Telegram/WhatsApp inline keyboards).
- Conversation-native dedup in ai-service (replace the router-side constraint in §8.3).

## 14. Testing

Real-Postgres (testcontainers; DB mocks banned per CLAUDE.md):
- chit-chat → reply, **no ticket row**.
- request (balance) → **no ticket**, OTP→balance answered, verification on the conversation.
- grievance → ticket created, linked `conversation_id`, numbered ack.
- follow-up within a conversation → append to the open ticket, no new ticket.
- **cross-channel no-merge regression** (the 000025 case): email "balance" + Telegram complaint =
  two conversations, two outcomes; the email is answered, not swallowed.
- migration backfill idempotency; `channel_touches.conversation_id` NOT NULL after backfill.

## 15. Risks

- `channel_touches.ticket_id` going nullable touches every reader assuming it's set — audit the
  dashboard "Conversation" tab, gateway, and dispatcher.
- Verification-state move (`tickets` → `conversations`) touches the Slice-3 auth flow — riskiest
  edit; gated by §14 tests.
- Backfill correctness for legacy multi-channel customers (one conversation per channel/thread).
- **SLA auto-resume interaction (by design, not a regression):** `awaiting_customer` resume keys
  on inbound touches *with a `ticket_id`*. A follow-up complaint touch still attaches to its
  ticket (§7) so resume works; a chit-chat/request touch (`ticket_id NULL`) correctly does **not**
  resume an unrelated grievance's clock. Verify the scheduler's resume query filters on `ticket_id`.

## 16. How this fixes the observed irregularities

- **000025 cross-channel over-merge + dropped reply** → §8.3 (conversation-scoped merge) + the
  email becoming its own answered `request`.
- **"every message becomes a ticket"** → §7 (chit-chat & requests are ticketless).
- **3–4 min acks gated on triage** → softened: chit-chat/requests no longer wait on grievance
  materialization; (the LLM latency itself was already fixed by moving to the cloud model).
