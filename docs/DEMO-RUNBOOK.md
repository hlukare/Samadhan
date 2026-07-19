# SAMADHAN — Demo Runbook

> One-page click-path for a live demo. Assumes the stack is up and staged:
> `make up && make seed && make demo-full` (wipe + inject + stage), or on an
> existing set `make demo && make demo-stage`. Re-stage any time with
> `make demo-stage` (idempotent).

## Logins (Dex, all password `samadhan`)
`agent` · `supervisor` · `compliance` · `admin` — at `/login`. Role drives what's
visible; switch role to show a beat from the right seat.

## Demo customers (editable — for live channel beats)
`make seed` loads 6 editable demo customers (admin → **Demo customers**, CIFs
`CIF-DEMO-OFF-01..06`) with placeholder phone/email + seeded accounts/balances:
- **off-01** STANDARD, 1 acct (₹52,310.75) · **off-02** WEALTH · **off-03** VIP
- **off-04** STANDARD, **2 accounts** (last-4 `4001`/`4002`) → account-pick demo
- **off-05 + off-06** share **one phone** → **multi-CIF** demo (last-4 `5551`/`6662`)

Before a live balance demo, open admin → **Demo customers**, edit a customer's
**phone** to a real WhatsApp number you control (for the shared-phone pair, set
both off-05 and off-06 to the *same* number). Then message that number.

## Suggested narrative (≈8–10 min)

| # | Beat | Open as | Where | Concrete ticket | Talking point / expected on screen |
|---|------|---------|-------|-----------------|-----------------------------------|
| 1 | Ops overview | supervisor | `/dashboard` | — | 24h KPIs, class A/B/C split, SLA-at-risk, active incidents — all populated |
| 2 | Geo heatmap | supervisor | `/heatmap` | — | city × category matrix, at-risk + active-incident flags, 24h volume strip |
| 3 | Unified ticket + triage | agent | `/tickets` → open one | SAM-2026-000005 | classification, severity, RBI-reportable, queue routing, conversation thread |
| 4 | LangGraph agent loop | agent | ticket → **AI** tab | **SAM-2026-000005** (run succeeded) | tool-call trace (check_transaction / fetch_customer / retrieve_policy), findings, next-steps |
| 5 | RBI-grounded draft + HITL | agent | ticket → **Workspace** | any Class-B (e.g. SAM-2026-000004) | edit AI draft / write reply / internal note / manual status |
| 6 | Query vs complaint (`kind`) | agent | `/tickets` | the Hindi branch-hours query | badged **"query"**, auto-closed with a deflect, **excluded** from grievance queues/counts/RBI (Slice 2) — a query is not a complaint |
| 6b | Authenticated balance (pre-staged) | agent | `/tickets` | **SAM-2026-DEMOBAL** | a VERIFIED, resolved balance disclosure (off-01, ₹52,310.75) — the completed OTP-verified answer, no live round-trip needed |
| 7 | Dedup / merge rollup | agent | ticket → **Conversation** | any parent with merged children | re-contacts merged into one thread (6 merged children in the set) |
| 8 | SLA + pause + business hours | supervisor | ticket right-rail + `/dashboard` | an escalated ticket | SLA countdown, breach → escalation timeline; "paused" badge on `awaiting_customer` |
| 9 | Surge incident | supervisor | `/incidents` → open | the seeded incident | clustered tickets by category × geo; **bulk-resolve** fans one narrative to all |
| 10 | 4-eyes maker-checker | supervisor | `/compliance/four-eyes` | **SAM-2026-000007** (₹75k) | approve the pending large-refund; approver ≠ maker enforced |
| 11 | Internal Ombudsman | compliance | `/compliance/io-reviews` | **SAM-2026-000002** | pending IO review in the queue |
| 12 | **Annexure-A → RBI CMS (hero)** | compliance | ticket → **Annexure** tab | **SAM-2026-000006** | generate RB-IOS PDF → **Submit to RBI CMS** → badge shows CMS ref |
| 13 | RBI CMS two-way + DSB | compliance | `/compliance/rbi-cms` | — | submissions table + **Sync** (status advances); monthly DSB/MIS return card |
| 14 | MIS reports | supervisor | `/reports` | — | SLA compliance **83%**, FCR **70%**, aging spread, 3-agent productivity |
| 15 | Queues + workspace ops | agent | `/queues` | — | queue depth + **Claim next**; agent availability + **presence** toggle; reassign from a ticket |
| 16 | Audit chain | compliance | `/compliance/audit` | — | hash-chained, append-only; every action above is recorded |

## Live: authenticated balance & multi-CIF (Slice 3 — hero, optional)
Needs a real WhatsApp number wired to a demo customer (see *Demo customers* above)
and the WhatsApp channel live.
1. From the wired number, send **"what is my balance?"** → bot replies *"we sent a
   6-digit code…"* (simulated OTP — in this build the code rides the channel; prod
   sends it out-of-band to the registered mobile).
2. Reply with the **code** → bot returns the **real balance + masked account**
   (e.g. *"…1001 has an available balance of ₹52,310.75"*). The ticket goes
   `awaiting_customer` during the wait, then `resolved`; the disclosure is audited.
3. **Two accounts** (off-04): after the code, bot asks *"reply the last 4 digits"* →
   answer `4001` vs `4002` to pick the account.
4. **Multi-CIF** (off-05/06, one shared phone): after the code, the last-4 (`5551`
   vs `6662`) binds to the right *person's* account — one number, two CIFs.

A balance/account query from an **un-verifiable** sender (no CIF on file) just gets
the safe self-service deflect — no data leaves the bank unverified.

## Notes / known constraints
- **Agent loop status:** SAM-2026-000005 is the run that *succeeded* — use it for the trace beat. Others may show `timeout` (LLM is slow on the local/free-tier provider); the trace still renders. Lead with -000005.
- **`kind` (Slice 2):** the one auto-injected query (Hindi branch-hours) is classified `kind=request`, auto-closed, and **excluded** from grievance counts/RBI — so the dashboard totals count complaints only. Balance/statement queries are *not* auto-injected (they need an account + OTP — do those live).
- **Auth (Slice 3):** the on-channel OTP is a **demo stand-in** (prod sends it out-of-band to the registered mobile); the swappable delivery function is the only change for prod. `SAM-2026-DEMOBAL` is the always-present pre-staged verified-balance example.
- **Incident** is in `resolved` state (bulk-resolve already exercised). To show a fresh surge, inject ≥10 same-city UPI tickets (`DEMO_TICKETS=12 make demo`) so the cluster-detector fires.
- The two **RBI CMS** submissions (SAM-2026-000006, -000012) re-mint a CMS ref each `make demo-stage` run — cosmetic; one row per ticket.

## Reset between runs
- `make demo-stage` — re-stage the current set (idempotent).
- `make demo-full` — full reset: wipe tickets, re-inject, re-stage.
