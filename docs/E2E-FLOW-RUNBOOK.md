# SAMADHAN — End-to-End Flow Runbook

> Inject a message, watch it move through the pipeline, verify the outcome.
> Every case below is **inject → expect → verify**, ordered simplest to hardest.
>
> `INGEST → IDENTIFY → TRIAGE → ROUTE → RESOLVE → DISPATCH → CLOSE`

**Two surfaces:** the **terminal** creates cases (curl injects + SQL checks); the **dashboard** is where an agent acts on them (it holds the auth and the exact buttons).

**Legend:** **Expect** = automatic outcome · **Action** = you click in the dashboard · **Note** = gotcha / safety rail.

---

## Phase 0 — Setup & ground rules

Bring the stack up and loaded (from `/home/ue/IdeaHackathon`):

```bash
make up        # start every service (~2–3 min)
make seed      # branches, queues, customers, RBI circulars, categories, mock txns (RRNs)
```

Dashboard: <http://localhost:3000> — login `agent` / `samadhan` (also `supervisor`, `compliance`, `admin`; all password `samadhan`).

| Channel | Inject endpoint (host) | Auth in dev | Thread key |
|---|---|---|---|
| Email | `POST :8082/webhook/email` | open | per-thread (mergeable) |
| RBI CMS | `POST :8083/cms/intake` | open | cms_complaint_id |
| WhatsApp | `POST :8081/webhook/whatsapp` | open (no secret) | wa_id (per-customer) |
| Telegram | long-poll | needs bot token | chat_id (per-customer) |
| Twitter DM | `POST :8086/webhook/twitter` | open | sender id |
| Branch | `POST :8085/branch/walk-in` | JWT | recorded-by |

**Email & RBI-CMS are the no-token curl paths** — use them for everything here. WhatsApp/Telegram need real provider tokens for live delivery.

> **Note — reading replies during the demo.** Outbound SMTP defaults to real Gmail, and demo customers use non-routable `@example.invalid` addresses — so you won't *receive* replies. Read what the bank sent (acks, OTP codes, balances) straight from the recorded conversation touch:
>
> ```bash
> docker compose exec -T postgres psql -U samadhan -d samadhan -c "
> SELECT ct.direction, left(ct.raw_content,90) AS body, ct.received_at
> FROM channel_touches ct JOIN conversations c ON c.id=ct.conversation_id
> JOIN identities i ON i.customer_id=c.customer_id
> WHERE i.value='demo-user1@example.invalid'
> ORDER BY ct.received_at DESC LIMIT 4;"
> ```
>
> Prefer a browser? Point SMTP at Mailpit (`SMTP_ADDR=mailpit:1025`, blank `SMTP_USER/PASS` in `.env`, then `docker compose up -d notification-dispatcher`) and read everything at <http://localhost:8025>.

---

## Phase 0.5 — Driving it on real channels

Every `text` / `body` in the curl injects below is **exactly what a customer types** on the real app. To send it for real instead of via curl, you only need to (a) wire your handle to a known customer and (b) know where the reply lands.

### Wire your handle → a known customer
`seed/demo_real_channels.sql` maps a named customer ("Tanmay Tambat (Demo)", `CIF-DEMO-0001`) to **your** real phone + email, so a live round-trip resolves to a real person (not an anonymous stub) and survives `make reset`.

```sql
-- in seed/demo_real_channels.sql — replace with your own, then `make seed`
('phone', '918669530755'),            -- 91 + 10 digits, exactly as Telegram shares on contact-share
('phone', '8669530755'),              -- bare 10-digit fallback
('email', 'tanmaytambat01@gmail.com') -- the address you'll send FROM
```

> **Note — balance flow needs an account.** `CIF-DEMO-0001` has no account seeded, so a live "what's my balance" verifies then fails closed (nothing to disclose). Give it one first — **dashboard (admin) → demo customers → CIF-DEMO-0001 → add account**, or a one-liner:
> ```bash
> docker compose exec -T postgres psql -U samadhan -d samadhan -c "
> INSERT INTO mock_accounts (cif, account_number, balance_paise, source)
> VALUES ('CIF-DEMO-0001','505000000071', 7500000, 'demo_real_channels');"  # ₹75,000, …0071
> ```

### Telegram — the easy live channel *(token already set)*
Long-poll, no public URL — works on a laptop behind NAT.
1. Open your bot in Telegram → **/start** → tap **"Share my number"** (the bot needs the contact-share to map you to your customer row).
2. Type the message for any case (e.g. `what is my account balance?`).
3. **Replies arrive in the chat** — the OTP code, the balance, the deflect, the ack. No DB query needed; just read the chat. Reply with the 6-digit code in-line to finish the balance flow.

### Email — real inbox *(IMAP poller on)*
Send a normal email **from your wired address** (`tanmaytambat01@gmail.com`) to the monitored mailbox; the body is the message. The bank's replies are delivered by SMTP back to that inbox — read them there.

### WhatsApp — needs Meta setup
Tokens are empty by default. Follow `docs/whatsapp-setup.md` (Meta app + ngrok + webhook), then text the business number; replies are delivered to your phone.

### What to type, per case
The message is the same on any channel; verification differs only in where you *read* the reply (in-chat for Telegram/WhatsApp, inbox for email, DB for curl).

| Case | Type this on the real app |
|---|---|
| 1.1 chit-chat | `thanks!` |
| 1.2 plain query | `what are your branch timings tomorrow?` |
| 1.3 balance | `what is my account balance?` → then the 6-digit code it replies with |
| 1.4 multi-account | `my balance please` → code → then the account's `last-4` (e.g. `0071`) |
| 1.5 complaint | `My UPI payment failed but ₹1,500 was debited. RRN UPI-2026-100001.` |
| 1.6 follow-up | `Any update on SAM-2026-0000NN? Still no refund.` (cite the real number) |
| 1.7 cross-channel | `what is my balance` (send from a *second* channel) |
| 5.1 fraud | `Someone made an unauthorised transfer of ₹2,00,000 from my account.` |

---

## Phase 1 — The new conversation layer

The headline change: **not every message becomes a ticket.** Triage assigns each inbound a `kind` — **chitchat**, **request**, or **complaint** — and the router decides ticket-or-not.

### 1.1 Chit-chat → no ticket  *(kind: chitchat)*
**Tests:** a social message gets a friendly reply and creates **zero** tickets.

```bash
curl -s -X POST localhost:8082/webhook/email -H 'Content-Type: application/json' -d '{
  "message_id":"rb-chat-1@demo","from":"demo-user1@example.invalid",
  "subject":"hi","text":"thanks!"}'
```
> **Expect:** No ticket. A `system-chat` reply on the conversation. Logs: `ticket-svc` → *"conversation reply queued" tag=chat*; `notification-dispatcher` → *"conversation reply sent"*.

```bash
docker compose exec -T postgres psql -U samadhan -d samadhan -c "
SELECT count(*) AS tickets FROM tickets t JOIN identities i ON i.customer_id=t.customer_id
WHERE i.value='demo-user1@example.invalid';"   # → 0
```

### 1.2 Plain query → deflect, no ticket  *(kind: request)*
**Tests:** a non-account question is answered in-thread (self-service deflect) with no ticket.

```bash
curl -s -X POST localhost:8082/webhook/email -H 'Content-Type: application/json' -d '{
  "message_id":"rb-req-1@demo","from":"demo-user1@example.invalid",
  "subject":"query","text":"what are your branch timings tomorrow?"}'
```
> **Expect:** No ticket; a `deflect` reply. `ticket-svc` log: *"conversation reply queued" tag=deflect*.

### 1.3 Balance request → OTP → verified balance  *(kind: request · auth)*
**Tests:** an account-data request from a known customer triggers verification on the **conversation** (no ticket), then discloses the balance once verified.

Inject — from a customer who has a CIF (CIF-DEMO-OFF-01, account …1001 = ₹52,310.75):
```bash
curl -s -X POST localhost:8082/webhook/email -H 'Content-Type: application/json' -d '{
  "message_id":"rb-bal-1@demo","from":"demo-user1@example.invalid",
  "subject":"balance","text":"what is my account balance?"}'
```
> **Expect:** No ticket. An `otp` reply containing a 6-digit code. `ticket-svc` log: *"auth challenge issued (account-data request)"*.

Read the code (it rode the channel):
```bash
docker compose exec -T postgres psql -U samadhan -d samadhan -tAc "
SELECT ct.raw_content FROM channel_touches ct JOIN conversations c ON c.id=ct.conversation_id
JOIN identities i ON i.customer_id=c.customer_id
WHERE i.value='demo-user1@example.invalid' AND ct.direction='out'
ORDER BY ct.received_at DESC LIMIT 1;"   # → "...one-time code is 123456..."
```

Reply with the code (same sender = same conversation):
```bash
curl -s -X POST localhost:8082/webhook/email -H 'Content-Type: application/json' -d '{
  "message_id":"rb-bal-2@demo","from":"demo-user1@example.invalid",
  "subject":"re","text":"123456"}'   # ← paste the real code
```
> **Expect:** A `balance` reply: *"…account …1001 has an available balance of ₹52,310.75…"*. The **conversation** is now `assurance_tier=VERIFIED` (time-boxed) — still no ticket.
>
> **Note:** Verification lives on the conversation, not a ticket. Within the verified window a follow-up balance query answers directly; after it expires, OTP again.
>
> **Note — what counts as a balance question.** The gate is a *deflect-list*, not a keyword allowlist: a balance-type ask ("what's my balance", "how much money is in my account") runs verify→balance, but account-number / statement / passbook / cheque-book / IFSC requests **deflect** (no balance disclosed). So "money in my account" gets the balance; "what's my account number" gets a deflect.

### 1.4 Multi-account / multi-CIF → knowledge step  *(disambiguation)*
**Tests:** when the verified handle fronts more than one account, the bot asks a last-4 question to bind the right one.

Variant A — one customer, two accounts (CIF-DEMO-OFF-04: …4001 & …4002):
```bash
curl -s -X POST localhost:8082/webhook/email -H 'Content-Type: application/json' -d '{
  "message_id":"rb-multi-1@demo","from":"demo-user4@example.invalid",
  "subject":"balance","text":"my balance please"}'
```
> **Expect:** OTP → after the correct code, instead of a balance you get *"…reply the last 4 digits of the account…"*. Answer `4002` → balance for that account (₹5,00,000.00).

Variant B — one phone, two CIFs (CIF-DEMO-OFF-05 & CIF-DEMO-OFF-06 share phone `9000000056`): same shape over WhatsApp using `wa_id:"9000000056"` — verification surfaces both CIFs, last-4 binds to one (see Phase 2 for the WhatsApp payload).

### 1.5 Real complaint → a ticket  *(kind: complaint)*
**Tests:** a deficiency mints a numbered grievance ticket, linked to the conversation, with a lodgement ack.

```bash
curl -s -X POST localhost:8082/webhook/email -H 'Content-Type: application/json' -d '{
  "message_id":"rb-cmpl-1@demo","from":"demo-user1@example.invalid",
  "subject":"help","text":"My UPI payment failed but ₹1,500 was debited. RRN UPI-2026-100001."}'
```
> **Expect:** A ticket `SAM-2026-0000NN` (kind=complaint), a numbered ack, and it appears in the dashboard queue.

```bash
docker compose exec -T postgres psql -U samadhan -d samadhan -c "
SELECT ticket_no,kind,category,severity,status FROM tickets
WHERE conversation_id IS NOT NULL ORDER BY created_at DESC LIMIT 1;"
```
**Dashboard:** open localhost:3000 → the ticket is in the queue; its **Conversation** tab shows the inbound + ack.

### 1.6 Follow-up on the same chat → appends, no new ticket
**Tests:** a follow-up referencing the open grievance attaches to it instead of spawning a duplicate.

Inject (cite the ticket number from 1.5):
```bash
curl -s -X POST localhost:8082/webhook/email -H 'Content-Type: application/json' -d '{
  "message_id":"rb-cmpl-2@demo","from":"demo-user1@example.invalid",
  "subject":"re","text":"Any update on SAM-2026-0000NN? Still no refund.",
  "references":"rb-cmpl-1@demo"}'
```
> **Expect:** No new ticket — appended as a touch on the existing one (explicit-reference dedup, Rule 1). Ticket count for the customer stays the same.

### 1.7 Different channel = different conversation  *(scoped merge)*
**Tests:** the bug we fixed — a balance query on a *second* channel is its own conversation, never swallowed into an unrelated complaint.

```bash
curl -s -X POST localhost:8081/webhook/whatsapp -H 'Content-Type: application/json' -d '{
 "object":"whatsapp_business_account","entry":[{"id":"e1","changes":[{"field":"messages","value":{
  "metadata":{"display_phone_number":"15550001111","phone_number_id":"PNID-1"},
  "contacts":[{"profile":{"name":"Aarav"},"wa_id":"9000000001"}],
  "messages":[{"from":"9000000001","id":"wamid.rb-x1","timestamp":"1700000000",
    "type":"text","text":{"body":"what is my balance"}}]}}]}]}'
```
> **Expect:** A separate WhatsApp conversation handles it as a `request` (OTP→balance) — it does **not** merge into the email complaint. Two conversations, one ticket.

---

## Phase 2 — Omnichannel ingest

Each adapter normalises to `complaints.raw`; identity-svc resolves the sender to one customer (phone/email/handle), so the same person is unified across channels.

### 2.1 RBI CMS intake  *(regulator)*
**Tests:** a regulator-filed complaint; `rbi_reportable` is forced true and the CMS id is stamped on the ticket.

```bash
curl -s -X POST localhost:8083/cms/intake -H 'Content-Type: application/json' -d '{
  "cms_complaint_id":"RBICMS-2026-RB0001","filed_at":"2026-06-29T10:00:00Z",
  "complainant":{"name":"Aarav Sharma","phone":"9000000001"},
  "category":"upi_dispute","complaint_text":"UPI failed, amount debited, no reversal."}'
```
> **Expect:** A complaint ticket flagged `rbi_reportable=true`; `tickets.rbi_cms_complaint_id` = the CMS reference.

### 2.2 Instant intake receipt
**Tests:** the two-stage ack — an instant "we've received it" the moment a message is identified, before triage finishes.

After a **first-contact** inject on email/WhatsApp/Telegram, `notification-dispatcher` logs *"intake receipt sent"* within ~1s — independent of the (LLM) triage that follows.

> **Note — it's first-contact-only.** The receipt is suppressed for chit-chat (pure greetings/thanks/emoji → log *"intake receipt skipped (chit-chat)"*) and for any follow-up turn on an existing conversation (7-day idle window → *"intake receipt skipped (existing conversation)"*). So a new customer or a new complaint thread gets exactly one receipt; mid-conversation turns and OTP replies get none. (Earlier a "thanks!" double-replied; fixed.)

### 2.3 Branch walk-in & Twitter DM
Branch walk-ins are logged by staff from the dashboard (**/walk-in/new**, agent role) — JWT-gated, so use the UI. Twitter DMs post to `:8086/webhook/twitter` (Account-Activity shape); the handle is a per-customer thread (defers to cosine dedup).

---

## Phase 3 — Classify & de-duplicate

Triage sets category, severity (objective bucket), `rbi_reportable`, and resolution class A/B/C. Dedup then decides new vs append vs link.

### 3.1 See the triage verdict
```bash
docker compose exec -T postgres psql -U samadhan -d samadhan -x -c "
SELECT t.ticket_no, tr.classification->>'category' cat,
       tr.classification->>'severity' sev, tr.classification->>'resolution_class' class,
       t.rbi_reportable, tr.confidence
FROM tickets t JOIN triage tr ON tr.ticket_id=t.id
ORDER BY t.created_at DESC LIMIT 3;"
```
> **Expect:** UPI/ATM/card/NEFT disputes → `class B`; fraud → `class C` + P0 + reportable; balance/branch info would have been `request` (no ticket).

### 3.2 Explicit-reference merge (Rule 1)
**Tests:** any message quoting `SAM-YYYY-NNNNNN` appends to that ticket (covered live in 1.6).

### 3.3 Reopen vs related (re-contact)
**Tests:** re-contacting a *resolved* ticket on the same email thread reopens it within a 72h grace, else opens a linked "related" ticket.

After resolving a ticket (Phase 5), re-send on the same thread:
```bash
curl -s -X POST localhost:8082/webhook/email -H 'Content-Type: application/json' -d '{
  "message_id":"rb-reopen-1@demo","from":"demo-user1@example.invalid",
  "subject":"re","text":"The refund still has not arrived.","references":"rb-cmpl-1@demo"}'
```
> **Expect:** <72h since resolve → status flips back to `triaged` (reopened). Older/closed → a new ticket with `related_ticket_id` set.

### 3.4 Semantic merge (Rule 3, cosine)
**Tests:** two same-customer complaints with the same intent (no shared reference/thread) merge on intent-vector cosine ≥ 0.85.

Send two near-identical UPI-dispute complaints from the same customer on a *handle* channel (WhatsApp). The second merges into the first; the dashboard hides merged children and shows the parent/child link on detail.

---

## Phase 4 — Investigate & draft

For a Class B/C complaint, the LangGraph agent runs read-only tools, then the drafter writes an RBI-cited reply. Auto-send only for the safe class; everything else waits for a human.

### 4.1 Agent investigation (tools)
**Tests:** the agent calls `check_transaction` on the RRN, `fetch_customer`, and `retrieve_policy` (RBI circulars), then emits findings.

Use a **seeded RRN** so the lookup hits (e.g. the complaint in 1.5 used `UPI-2026-100001`). On ticket detail, the **AI** tab shows the agent run: status, findings, next-steps, and a collapsible tool-call trace.

```bash
docker compose exec -T postgres psql -U samadhan -d samadhan -x -c "
SELECT status, tool_calls, confidence, left(rationale,80) rationale
FROM agent_runs ORDER BY started_at DESC LIMIT 1;"
```
> **Note:** The agent is read-only (it investigates, never moves money). With the cloud LLM configured a run is seconds; if it shows `timeout`/`0 tool_calls`, the model endpoint is slow — re-run from the AI tab.

### 4.2 Drafted reply + citations
**Tests:** a multilingual draft assembled from the agent findings + RAG policy passages, with citations and an auto-send decision.

**Dashboard → ticket → Reply draft card:** body, language, confidence, the auto-send badge (*sent* / *ready·auto-send* / *ready·awaiting HITL*), and the RBI citation list with paragraph refs.

### 4.3 Send the draft (HITL)  *(agent action)*
**Tests:** a human sends the reply; it dispatches on the customer's channel and lands in the same conversation thread.

> **Action:** Dashboard (role `agent`) → open the ticket → **Send draft**. The reply is dispatched and mirrored to the **Conversation** tab; the ticket moves toward `resolved`.
>
> **Note:** This path was just fixed — `send-draft` now resolves your login to a user UUID for the audit trail. If it 500s, check `notification-dispatcher` logs.

---

## Phase 5 — Resolve, co-sign, remediate

Fraud and final sends need four-eyes. Class-B disputes raise a (mocked) banking action — chargeback, card block, NEFT trace.

### 5.1 Fraud → HITL only (never auto-sent)
**Tests:** a Class-C fraud ticket is hard-blocked from auto-send and routed to the central fraud queue.

```bash
curl -s -X POST localhost:8082/webhook/email -H 'Content-Type: application/json' -d '{
  "message_id":"rb-fraud-1@demo","from":"demo-user2@example.invalid",
  "subject":"fraud","text":"Someone made an unauthorised transfer of ₹2,00,000 from my account."}'
```
> **Expect:** Ticket: P0, `fraud_suspected`, `rbi_reportable=true`, queue `q_central_fraud`; the draft is **ready·awaiting HITL**, never auto-sent.

### 5.2 Four-eyes co-sign  *(two roles)*
**Tests:** a sensitive action (e.g. large refund, final fraud reply) requires a second approver.

> **Action:** **Maker** (login `agent`): on the fraud ticket, request co-sign / send-final → it parks as *pending four-eyes*. **Checker** (login `supervisor`): open the four-eyes / approvals queue → approve. Only then does the send go through.

### 5.3 Class-B ops action (chargeback)
**Tests:** a UPI dispute emits `ops.action.requested(chargeback)`; the mock actioner completes it.

```bash
docker compose exec -T postgres psql -U samadhan -d samadhan -c "
SELECT kind, status, result_payload FROM ops_actions ORDER BY requested_at DESC LIMIT 1;"
```
> **Expect:** A row `kind=chargeback` moving `requested → completed` (~3s) with a synthetic result. On detail, the ops action shows with a status pill.
>
> **Note:** The actioner is mocked — no real Finacle/NPCI call. Resolution today is "a reply was sent", not "the money is back" (a tracked follow-up).

### 5.4 Category → action map
| Complaint intent | Ops action |
|---|---|
| upi_dispute · atm_dispute · card_dispute | chargeback |
| neft_imps_dispute | neft_trace |
| loan_grievance | loan_review |
| deposit_grievance | deposit_review |
| internet_banking_issue · mobile_banking_issue | tech_investigation |
| branch_service | branch_followup |

---

## Phase 6 — SLA, escalation, incident clusters

Every ticket carries response + resolution deadlines; the scheduler pauses, warns, breaches, escalates. A geo-time surge becomes an incident.

### 6.1 SLA deadlines & pause/resume
```bash
docker compose exec -T postgres psql -U samadhan -d samadhan -c "
SELECT ticket_no,severity,status,sla_response_deadline,sla_resolution_deadline,sla_paused_at
FROM tickets WHERE status NOT IN ('closed') ORDER BY opened_at DESC LIMIT 5;"
```
> **Expect:** Deadlines set at triage (P0 ≈ 30min/4h; UPI ≈ 30min/12h). A ticket in `awaiting_customer` shows `sla_paused_at`; the clock resumes when it leaves that status.

### 6.2 Breach & escalation (compressed clock)
**Tests:** the escalation ladder fires on breach / unpicked Class-C.

> **Action:** To watch it in demo time, set in `.env` before `make up`: `SCHED_TICK_INTERVAL_SECONDS=5`, `CLASS_C_UNPICKED_MINUTES=2`. Leave a fraud ticket unclaimed → it escalates; watch `sla_events`.

```bash
docker compose exec -T postgres psql -U samadhan -d samadhan -c "
SELECT ticket_id,event_type,at FROM sla_events ORDER BY at DESC LIMIT 8;"
```

### 6.3 Incident cluster
**Tests:** ≥5 same-city, same-category complaints in the window group into one incident.

Fire a surge — 6 UPI disputes:
```bash
for i in 1 2 3 4 5 6; do
  curl -s -o /dev/null -X POST localhost:8082/webhook/email -H 'Content-Type: application/json' \
   -d "{\"message_id\":\"rb-surge-$i@demo\",\"from\":\"surge$i@example.invalid\",
        \"subject\":\"upi\",\"text\":\"UPI payment failed but money was debited\"}"
done
```
> **Expect:** Within a tick, the cluster-detector opens an `incidents` row; affected tickets get an `incident_id` and the dashboard shows a "Part of incident INC-…" banner.

```bash
docker compose exec -T postgres psql -U samadhan -d samadhan -c "
SELECT id,geo_city,affected_category,affected_ticket_count,severity FROM incidents
ORDER BY created_at DESC LIMIT 3;"
```

---

## Phase 7 — Regulator & privacy

The compliance surface: one-click Ombudsman Annexure-A, DPDP erasure, PII masking, and the hash-chained audit log.

### 7.1 One-click Annexure-A  *(compliance)*
**Tests:** generate the RB-IOS Annexure-A PDF for an RBI-reportable ticket.

> **Action:** Login `compliance` → open a reportable ticket → **Annexure-A** card → **Generate** → **Download PDF**. The card then shows the file hash + a "submitted to RBI" badge slot.

### 7.2 PII masking by role
**Tests:** non-compliance roles see masked customer phone/PII; compliance sees full.

Open the same ticket as `agent` vs `compliance` — the customer phone is masked for the agent, unmasked for compliance.

### 7.3 DPDP erasure & audit chain
**Tests:** a compliance erasure request tombstones a customer's PII; every state change is in a SHA-256 hash-chained audit log.

> **Action:** Login `compliance` → **/compliance/erasure** → request erasure for a customer → run `make m6-redact` to execute the sweep.

```bash
docker compose exec -T postgres psql -U samadhan -d samadhan -c "
SELECT scope,action,actor_type,at FROM audit_events ORDER BY at DESC LIMIT 8;"
```

---

## Appendix

### Demo customers (for auth flows)
| Email / phone | CIF | Account …last4 | Balance | Use for |
|---|---|---|---|---|
| demo-user1@example.invalid · 9000000001 | CIF-DEMO-OFF-01 | …1001 | ₹52,310.75 | balance (single) |
| demo-user4@example.invalid · 9000000004 | CIF-DEMO-OFF-04 | …4001 · …4002 | ₹18,750.25 · ₹5,00,000 | multi-account knowledge step |
| 9000000056 (two CIFs) | CIF-DEMO-OFF-05 · -06 | …5551 · …6662 | ₹9,999 · ₹25,000 | multi-CIF disambiguation |

### Make targets
| Command | Effect |
|---|---|
| `make up` | start the stack |
| `make seed` | load base data (customers, queues, circulars, mock txns) |
| `make demo DEMO_TICKETS=12` | inject N complaints live through the adapters |
| `make demo-stage` | assign, back-date, generate annexures (pre-stage a demo) |
| `make wipe-tickets` | wipe all DB data + Qdrant index, re-seed (containers stay up) |
| `make reset` | wipe volumes + restart + reseed (full clean) |
| `make m18-mailpit` | open captured outbound email (if SMTP→Mailpit) |

### Reset between runs
```bash
make wipe-tickets   # wipe all DB data + Qdrant, re-seed (containers stay up — fast)
make reset          # nuke volumes + restart containers + re-seed (pristine)
```

> **If a flow stalls:** triage/agent run on the LLM — confirm `OLLAMA_MODEL` is the fast cloud model (`.env` sets `gpt-oss:120b-cloud`; the `qwen2.5:14b` default is CPU-slow and stalls the pipeline). Watch any flow end-to-end with:
> `docker compose logs -f ai-service ticket-svc notification-dispatcher`.
