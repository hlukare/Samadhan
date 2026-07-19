# Slice 3 — Identity, Authentication & Authenticated Balance-Fetch — Design

> **Scope:** prove *who* the system is talking to, then safely act on their account (return a real balance/statement). The sibling spec to [`2026-06-28-complaint-identity-threading-and-kind-design.md`](2026-06-28-complaint-identity-threading-and-kind-design.md) (Slices 1–2).
>
> **Branch:** `feat/complaint-threading-and-kind` (continues) · **Date:** 2026-06-28 · **Status:** designed, approved — ready for implementation plan.

---

## 1. Problem & goal

Slices 1–2 resolve identity by **channel-handle matching only** ("this phone/email/chat_id → customer X"). There is **no authentication**: anyone messaging from a matched (or shared/spoofed) handle is treated as that customer. That is acceptable for *lodging a complaint*, but unsafe for *disclosing account data* — which is exactly why a balance query today gets the Slice-2 safe deflect rather than a real answer.

**Goal:** add a verification step so a conversation can be raised to **VERIFIED**, and an authenticated balance/statement answer can be returned — including the real-world case where **one phone number maps to several CIFs/accounts** (shared family phone, joint holders, one CIF with multiple accounts).

---

## 2. Locked decisions

| # | Decision |
|---|----------|
| D1 | **Auth realism = simulated OTP.** System generates a code, "sends" it on the channel, customer replies with it. Delivery is a single swappable function — prod sends out-of-band SMS to the registered mobile. |
| D2 | **Architecture = ticket-anchored (approach A).** Challenge state in DB keyed to the conversation/ticket; OTP sent via the existing reply path; the threaded reply is caught by an intake pre-check and routed to the auth handler. Reuses Slice-1 threading + Slice-2 reply plumbing. |
| D3 | **Multi-CIF auth strength = OTP + last-4 knowledge factor.** OTP proves *number control*; with >1 CIF behind the number, a last-4-of-account knowledge factor binds to exactly one CIF/account. Single-CIF = OTP only. |
| D4 | **Accounts live in the admin demo-customer flow.** The existing "Demo customers" admin screen (which already creates customer + CIF + identities) is extended to capture accounts + balances → `mock_accounts`. Not a static seed. |
| D5 | **No ai-service / LLM in the auth+balance path.** All of it is deterministic and lives in ticket-svc (state owner + reply path). Balance is a `mock_accounts` DB read. |
| D6 | **Trigger uses existing triage output** — no new field. ticket-svc reads `kind=request` + `primary_intent ∈ {account_query, statement_request}` off `complaints.classified`. |
| D7 | **VERIFIED is conversation-scoped + time-boxed** (`tickets.assurance_tier='VERIFIED'` + `verified_until ≈ now()+15m`). |

---

## 3. Flow

**Trigger:** an account-data `request` (balance/statement) from a conversation that is not currently VERIFIED. This **branches the Slice-2 request lifecycle**: an account-data request from a handle with ≥1 candidate CIF takes the auth path below — the request ticket is created and **parked `awaiting_customer`, not auto-closed/deflected**; every other request keeps the Slice-2 deflect + auto-close.

**Single-CIF (happy path):**
1. Inbound balance query → triage: `kind=request`, `primary_intent=account_query`.
2. ticket-svc: account-data + unverified → look up candidate CIFs by number. ≥1 → write an `auth_challenges` row (OTP hash, candidate CIFs, expiry, `stage=otp`), park ticket `awaiting_customer`, send "we sent a 6-digit code…" via `queueAutoReply` (tag `otp`). **No balance yet.**
3. Customer replies with the code → Slice-1 threading lands it on the **same ticket**.
4. **Intake pre-check** (top of ticket-svc classified handler) sees a live challenge for this conversation → routes the inbound to the auth handler, bypassing normal materialize/dedup.
5. Code matches, single CIF → `assurance_tier=VERIFIED`, `verified_until=now()+15m` → read `balance_paise` from `mock_accounts` → reply with masked account + balance (tag `balance`) → resolve/close.

**Multi-CIF (shared number):**
- Candidate lookup returns >1 CIF → set `tickets.ambiguous_identity=true`.
- OTP match → advance `stage=knowledge`, reply "reply the last 4 digits of your account."
- Next inbound (caught by the same pre-check) → match last-4 against `mock_accounts.account_number` for the candidate CIFs → bind to exactly one CIF+account → VERIFIED → balance.

**Failure:** wrong code → `attempts++`; ≥3 → fail closed (escalate to human, no disclosure). Expired → offer retry / fail closed. **0 candidate CIFs** (stub/unknown number) → fall back to the Slice-2 deflect, unchanged.

---

## 4. Data model

1. **`identities`** — drop `UNIQUE (type, value)`; add `UNIQUE (customer_id, type, value)` + non-unique index on `(type, value)`. One phone → several CIFs; a customer still can't hold the same identity twice.
2. **`auth_challenges`** (new) — `id`, `ticket_id` (FK; the conversation), `channel`, `otp_hash`, `candidate_cifs` jsonb, `stage` (`otp`|`knowledge`|`done`), `attempts` int, `status` (`pending`|`verified`|`failed`|`expired`), `verified_cif`, `verified_account`, `expires_at`, `created_at`. One live (`pending`) row per conversation.
3. **`mock_accounts`** (new; demo backing store, mirrors `mock_transactions` — "prod swaps for the Finacle RPC") — `cif`, `account_number` UNIQUE, `account_type`, `balance_paise` bigint, `currency`, `status`, `opened_at`, `source` (`admin_ui`|seed). A CIF may have several rows (multi-account).
4. **`tickets.verified_until`** TIMESTAMPTZ (new) — VERIFIED expiry; reuse existing `assurance_tier`.
5. **`tickets.ambiguous_identity`** — now actually *written* when a number resolves to >1 CIF (column already exists).

---

## 5. Auth mechanics (all in ticket-svc)

- **Where:** new `backend/cmd/ticket-svc/auth_challenge.go` (issue / verify / advance / expire, candidate-CIF lookup, `mock_accounts` read, replies via `queueAutoReply`). A request-path branch in the classified handler triggers issuance; an **intake pre-check** at the top of the handler catches replies.
- **Candidate CIFs:** keyed on the **inbound handle's identity** (phone for whatsapp/telegram, email for email): `SELECT DISTINCT c.cif, c.id FROM identities i JOIN customers c ON c.id=i.customer_id WHERE i.type=<handle_type> AND i.value=<handle_value>`.
- **Intake pre-check:** given (channel, external_thread_id/number) on the classified event, is there a `pending`, unexpired `auth_challenges` row whose ticket matches? If yes → auth response (append touch to the awaiting ticket, verify/advance), do **not** materialize a new complaint or run dedup. This is what stops an OTP code (e.g. "483920") from becoming a ticket or tripping the Slice-1 category guard.
- **OTP delivery** = one swappable `sendOTP(channel, recipient, code)` (demo: on-channel reply; prod: OOB SMS).
- **Verify:** hash compare; `attempts++` on miss; expiry + attempt ceilings enforced.

---

## 6. Security & edge cases

- On-channel OTP is a **flow stand-in, not a real boundary** (sender controls the channel); the real factor in the demo is **last-4** + fail-closed. Prod = OOB SMS (the swappable delivery function).
- OTP **hashed at rest**, ~5-min expiry, **≤3 attempts → fail closed** (escalate, never disclose).
- **Rate-limit** challenges per number/window — no OTP-flood / CIF enumeration.
- **No leakage on failure:** never reveal balance, account, CIF count/names, or whether a last-4 "exists" — generic copy only.
- **Mask** account numbers in all replies (`…1234`).
- **Audit** every issue / verify / fail **and the balance disclosure** to the hash-chained `audit_events` (a balance read is a sensitive action).
- **One live challenge** per conversation; a repeat account-data request while pending continues the existing challenge (no stacking).
- **VERIFIED reuse:** a 2nd balance query within `verified_until` skips re-auth; if the bound CIF has multiple accounts, ask which (last-4) without re-OTP.
- **Channels:** whatsapp / telegram / email (reply-capable set).

---

## 7. Components & scope

| Area | Change |
|------|--------|
| migrations + `schema.sql` | relax `identities` uniqueness; add `auth_challenges`, `mock_accounts`, `tickets.verified_until` |
| ticket-svc | request-path trigger branch; `auth_challenge.go`; intake pre-check; balance reply |
| gateway (admin) | `demoCustomerRequest` + create handler gain `accounts[]` → `mock_accounts`; list/detail expose accounts |
| frontend | "Demo customers" screen: accounts sub-form; show accounts on list/detail |
| seed | `export_customers.sh` also dumps `mock_accounts` |
| ai-service | **none** |
| triage | **none** (reuse `kind` + `primary_intent`) |

---

## 8. Testing

- **Go unit (ephemeral PG):** OTP issue/verify/expiry/≥3-attempts fail-closed; single-CIF → VERIFIED → balance; multi-CIF → knowledge → last-4 bind → balance; `verified_until` reuse; intake pre-check routes a code to auth (not a new complaint); `mock_accounts` balance read; account masking.
- **Identities relaxation:** same phone → two customers (shared-number fixture).
- **Live e2e:** admin-create customer(s) with phone + CIF + account + balance → balance query → OTP → (last-4) → real masked balance; shared-number multi-CIF disambiguation.

---

## 9. Plan phasing (one spec, ordered build)

- **3a** — schema (auth_challenges, mock_accounts, verified_until) + OTP flow + single-CIF balance + admin accounts sub-form. *The demo headline: "balance returns the real number, after verification."*
- **3b** — `identities` uniqueness relaxation + multi-CIF candidate lookup + last-4 knowledge binding + shared-number fixture.

Build 3a first so there is a working authenticated-balance path early; 3b adds the shared-number case.

---

## 10. Deferred / non-goals

- Real OOB OTP delivery (SMS gateway) — swappable function left for prod.
- Full CIF-based **identity-svc resolution overhaul** (resolution still picks the ticket's customer as today; multi-CIF lives in the auth handler).
- Statement/transaction-history fetch beyond balance (same pattern; add later if needed).
- Customer-record merge across CIFs (`customers.merged_into` exists but out of scope here).
