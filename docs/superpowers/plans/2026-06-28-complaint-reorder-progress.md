# Complaint Identity / Threading / Kind — Progress & Resume

> **Resume tracker** for the work designed in
> [`../specs/2026-06-28-complaint-identity-threading-and-kind-design.md`](../specs/2026-06-28-complaint-identity-threading-and-kind-design.md).
> Read the design for the *why*; this file is *what's done, what's left, where to pick up*.
>
> **Branch:** `feat/complaint-threading-and-kind` (unpushed) · **Date:** 2026-06-28

---

**Decisions, principles, data model:** see the design spec (§3.5 reorder, §3.6 two-stage ack, §7 locked decisions) — not repeated here.

---

## Slices

| Slice | Scope | State |
|---|---|---|
| **1** | Identity / threading / pre-create reorder | ✅ **done & verified** (committed `f2acb12`→`9e4d804`) |
| **2** | `kind` = complaint vs request (deficiency-based, structural) | ✅ **done & verified** (steps 1–7; see below) |
| **3** | Identity = CIF + auth + multi-account + **authenticated balance-fetch** | ✅ **done & live-verified** (3a + 3b); [spec](../specs/2026-06-28-slice3-identity-auth-balance-design.md) |

---

## Slice 1 — done & verified (committed)

| Commit | What | Verified by |
|---|---|---|
| `e2c4d55` | design doc | — |
| `b27deae` | ingestion-email: self-sent **loop guard** + stable **root-based email thread key** (capture `References` on IMAP; `emailThreadID` → normalised conversation root, ignores our `@samadhan.in` In-Reply-To) | `go test ./cmd/ingestion-email/` (loop + thread-key tests) |
| `de476c3` | ticket-svc: class-neutral **lodgement ack** copy | build |
| `f737fed` | contracts: **`complaints.classified.v1`** schema + Go mirror (`events.go`) | `make validate` |
| `64ebb4e` | ai-service: **topic-gated dedup** (token vs handle) + **pre-create-ready rules** (drop `current_ticket_id` self-exclusion; 72h reopen; resolved-vs-closed) + worker passes `channel` | **7 tests vs real PG** (`ai-service/tests/test_dedup_rules.py`) |

These already fix the reported bugs: email infinite loop, email reply→new-ticket, "balance query called a complaint" (ack), and the KYC→UPI wrong-merge/reopen.

---

## Slice 1 — pipeline reorder: ✅ LANDED & verified end-to-end (uncommitted)

The reorder shipped as one unit. Flow is now:
`identified → triage_worker (classify + dedup + carry vector) → complaints.classified → ticket-svc materialize → complaints.triaged (real ticket_id) → agent + indexer`. `complaints.unified` is now orphaned (unused; left in place).

1. ✅ **ai-service worker** — `triage_worker.py`: consumes `complaints.identified.v1` (reads `raw_content_text`, no ticket_id); classifies pre-ticket; `evaluate_pre_cosine` (no ticket_id) + cosine; emits **`complaints.classified.v1`** with classification + `merge_decision` + **`intent_vector`** + carry-through (customer_id, channel, content_text, external_thread_id, received_at=propagated occurred_at, raw_metadata, attachments). Vector computed when the message will be NEW (`merge_decision is None` or `action=="related"`). Qdrant upsert removed (→ indexer).

2. ✅ **ticket-svc consumer wrapper** — `classified_handler.go`: consumes `complaints.classified.v1`, calls `materialize()`, then for **new tickets only** does the publishing side — numbered lodgement ack (reuse `sendAcknowledgement`), event escalations, class-B `ops.action.requested`, and a post-materialize **`complaints.triaged.v1`** carrying the real `ticket_id` + `customer_id` + `intent_vector` + `is_new_ticket`. Append/reopen → recorded touch, no ack, no emit. `main.go` dropped the old identified+triaged consumers (kept ops-completed); dead `handle`/`newHandler`/`newTriageHandler`/`applyMergeDecision` deleted. (`materialize()` itself was already done — `materialize.go`, 4 ephemeral-PG tests still green.)

3. ✅ **Two-stage ack** — (a) numbered ack after materialize (ticket-svc, suppressed for append/reopen); (b) instant **numberless intake receipt** — `notification-dispatcher/intake_receipt.go`: a second consumer on `complaints.identified.v1` (group `notification-dispatcher-intake-receipt`, **StartFromLatest** so a fresh deploy never replays history) sends a numberless "we've received it" via the existing channel adapters, before triage/materialise. Ticketless, recipient resolved by customer_id from `identities` (telegram → external_thread_id). At-least-once (no idempotency log — a rare duplicate receipt on redelivery is benign). Needed a new `StartOffset`/`StartFromLatest` knob on `kafka.ConsumerConfig` (zero-value = earliest, unchanged for all other consumers).

4. ✅ **Indexer** — `indexer_worker.py`: consumes `complaints.triaged.v1` (own group `ai-service-indexer`), upserts Qdrant keyed by the **real ticket_id** for `is_new_ticket` events with a carried `intent_vector`. Wired in `main.py` lifespan (gated on Qdrant up; no new flag).

5. ✅ **agent_worker** — **no code change needed**: topic name `complaints.triaged.v1` is preserved; only the producer flipped (ai-service → ticket-svc). It now consumes ticket-svc's post-materialize event with a real ticket_id, transparently.

**Contracts:** added `intent_vector` to `complaints.classified.v1`; added `customer_id`/`is_new_ticket`/`intent_vector` to `complaints.triaged.v1` + flipped its x-producers→ticket-svc. Go mirrors updated in `events.go`. `make validate` green.

**Fresh-stack fix:** `complaints.classified.v1` added to the `kafka-init` topic list (docker-compose.yml) — without it, consumers subscribe before the topic exists and miss the first message until a rejoin (hit twice during verification).

**Dedup-link audit restored:** `materialize.go` `auditDedupDecision()` re-adds the forensic audit (Ops Spec §11.4) that the deleted `applyMergeDecision` carried — `merged_into_parent` / `child_linked` on merge/append/link, best-effort.

### Verified (2026-06-28, live stack)
`make validate` ✓ · `go build/vet/test ./...` ✓ · materialize ephemeral-PG tests ✓ (incl. audit path) · `py_compile` ✓ · **end-to-end:** injected whatsapp complaints → 3 tickets across classes A/B/C (SAM-2026-000009/10/11), each `classified→materialized→triaged→indexed`; Qdrant point confirmed keyed by real ticket_id with carried vector; dedup ran. **Two-stage ack:** instant numberless receipt fires on `complaints.identified` (`intake receipt sent`, ticketless) + numbered ack post-materialize.

> **Env caveat (not a reorder bug):** no GROQ/GEMINI key → `LLM_PROVIDER=ollama-local` (qwen2.5:14b on host). Class-B/C **agent** runs time out (0 tool calls) and serialize ai-service's shared event loop, so triage throughput is LLM-bound. The old flow ran the same agents — orthogonal to the reorder.

---

## Slice 2 — plan: `kind` = complaint vs request (design §4)

**Decisions (locked 2026-06-28):** scope = **`kind` only** (no `external_thread_id`→`conversation_token`/`channel_address` rename — that stays as-is); queries get a **safe deflect** reply, not a real answer; **real balance-fetch is deferred to Slice 3** (needs auth — returning a balance on phone-match alone is an account-disclosure risk: shared phone / SIM-swap / spoofed sender).

1. ✅ **Classifier** (`ai-service/app/kind.py`): deterministic deficiency detector → `kind ∈ {complaint, request}`, bias to complaint. Wired into `TriageService.classify` (`TriageResult.kind`). **12 unit tests** (`tests/test_kind.py`). Commit `feat(slice2): classify kind…`.
2. ✅ **Contract**: `kind` on `complaints.classified.v1` + `events.go` mirror (`KindComplaint`/`KindRequest`); emitted by triage_worker; `make validate` ✓.
3. ✅ **Migration**: `tickets.kind` CHECK(`complaint`,`request`) NOT NULL DEFAULT `complaint` (`022_ticket_kind` + `schema.sql`).
4. ✅ **ticket-svc materialize**: `request` → persist triage (360/audit), `kind=request`, auto-close (`status=closed`), **skip queue routing**; classifiedHandler skips ack/escalation/ops/triaged-emit. `complaint` unchanged. **TestMaterializeRequest** (ephemeral PG).
5. ✅ **Safe deflect reply** (`handler.go` `sendRequestDeflect` via shared `queueAutoReply`): self-service deflect for account look-ups + "reply if something's wrong → we'll register a complaint". Replaces the empty INFORMATIONAL non-answer for requests.
6. ✅ **Auto-send guard** (`drafter/auto_send.py`): `decide()` refuses auto-send when `has_deficiency_signal` fires (shared with the classifier), even for Class A — defense-in-depth. `tests/test_auto_send.py`.
7. ✅ **Exclusions**: `kind='complaint'` filter on the queries that count tickets regardless of open-status — RBI DSB returns (`rbi_cms.go`, compliance), dashboard opened/resolved/class/auto/hourly, trends (shared `baseFilter` + clusters), reports SLA/FCR, analytics heatmaps. Status-gated queries (open worklists, queue depth, at-risk, aging, agent capacity) left unchanged — requests are auto-closed/unassigned, already excluded. `handlers.go` exposes `kind` on ticket list+detail; frontend shows a "query" badge (`TicketRow.kind` + `TicketQueueClient`).

## Slice 2 — ✅ DONE & verified (committed)

Steps 1–7 landed in 5 commits + docs. **Verified:** `go build/vet ./...` ✓ · `tsc --noEmit` ✓ · 17 ai-service unit tests (`test_kind` + `test_auto_send`) ✓ · `TestMaterializeRequest` ephemeral-PG ✓ · `make validate` ✓ · **live:** balance query → `kind=request` → SAM-2026-000016 auto-closed/unrouted → deflect dispatched (`wamid.OUT-…`); month base predicate counts 12 complaints, **excludes** 1 request. Gateway + ai-service + ticket-svc rebuilt on the running stack.

**⚠ Migration note:** migrations are NOT auto-applied to a running stack — `seed/run.sh` (`make seed`) applies them, or apply by hand. Migration 022 (`tickets.kind`) was applied to the live PG during verification; a clean `make reset` picks it up automatically.

**Balance-fetch (real number)** remains deferred to **Slice 3** (needs auth/OTP + balance mock + tool); today a balance query gets the safe deflect.

---

## Slice 3a — ✅ done & live-verified (authenticated balance-fetch)

Spec: [`../specs/2026-06-28-slice3-identity-auth-balance-design.md`](../specs/2026-06-28-slice3-identity-auth-balance-design.md). Built in 6 commits:

1. **Schema** (`023_slice3_auth_accounts` + schema.sql) — `auth_challenges`, `mock_accounts`, `tickets.verified_until`.
2. **ticket-svc** `auth_challenge.go` — OTP/knowledge state machine (issue/verify/advance/bind), candidate-CIF lookup, `mock_accounts` balance read; **4 ephemeral-PG tests**. Classified handler: intake pre-check routes an OTP/last-4 reply to auth (bypassing materialize/dedup); account-data request from a known CIF → OTP challenge (parks `awaiting_customer`) instead of deflect; on verify → masked balance reply, VERIFIED+`verified_until`, ticket resolved, disclosure audited.
3. **Admin** (`admin_customers.go`) — create/update/list gain `accounts[]` → `mock_accounts`; `export_customers.sh` dumps them (reset-safe).
4. **Frontend** — accounts sub-form on the "Demo customers" screen.
5. **fix** — dispatch must NOT auto-resolve on `system-otp`/`system-auth` prompts (they're mid-conversation); only ack was excepted before.

**Verified live:** seeded CIF000000001 + account …1234 (₹73,500.75) → whatsapp "what is my balance?" → `kind=request`/`account_query` → OTP challenge, ticket `awaiting_customer` → replied code `468653` (intake pre-check caught it) → **"available balance of ₹73500.75"** returned, disclosure audited. `go build/vet` ✓, `tsc` ✓, `make validate` ✓.

**3b — ✅ done & live-verified (multi-CIF / shared number):** relaxed `identities` `UNIQUE(type,value)` → `UNIQUE(customer_id,type,value)` (migration 024 + schema.sql + index on (type,value)) so one phone fronts several CIFs. identity-svc resolves the ticket to one deterministically (non-stub then oldest); fixed every `ON CONFLICT (type,value)` site — identity-svc (×3), admin `replaceIdentities` (claim-from-stub-then-share), `export_customers.sh`, `demo_customers.sql`. `TestAuthMultiCIFSharedPhone` (ephemeral PG); **live:** two customers share one phone after migration 024 + rebuild. ⚠ `demo_real_channels.sql` needs the same `ON CONFLICT` fix but is **left uncommitted** (carries local real phone/email that must stay out of git) — commit that one hunk by hand.

**⚠ Migration note:** 022 & 023 were applied to the live PG by hand during verification (migrations aren't auto-applied to a running stack — `make seed`/`make reset` applies them).

## How to verify / resume

- **Contracts:** `make validate` (docker). `events.go` is **hand-written** (mirror schema changes there too); generated `events.py` is produced by ai-service codegen but **ai-service hand-builds event dicts**, so codegen is NOT on the critical path.
- **ai-service tests vs real PG** (host is Python 3.10; project is 3.12 → use a container):
  ```
  PW=$(grep '^POSTGRES_PASSWORD=' .env | cut -d= -f2)
  docker run --rm --network samadhan -v "$PWD/ai-service:/src" -w /src \
    -e TEST_PG_DSN="postgresql://samadhan:$PW@postgres:5432/samadhan" python:3.12-slim \
    bash -lc "pip install -q asyncpg structlog pydantic pydantic-settings pytest pytest-asyncio && PYTHONPATH=/src python -m pytest tests/ -q"
  ```
- **Go write-tests vs PG:** `ops/test-svc-pg.sh ./cmd/ticket-svc/ -run TestMaterialize -v` (ephemeral throwaway DB). **Never** point `TEST_PG_DSN` at the dev/compose PG — `audit_events` is append-only + ticket FKs are RESTRICT, so audit-writing tests can't be cleaned up there.
- **Running container caveat:** services run code baked at build — rebuild (`docker compose up -d --build <svc>`) to pick up branch changes.
- **Stack:** `make up`; PG creds in `.env` (`samadhan`/`samadhan`, port 15432); docker network `samadhan`.

**Pre-existing uncommitted changes** in the tree (`.gitignore`, `Makefile`, `gateway/main.go`, `Sidebar.tsx`, `api.ts`, `seed/*`, `admin_customers*`, `customers/`) are **not ours** — leave them.
