# Design: Real Telegram + Email Round-Trip for Live Demo

**Date:** 2026-06-27
**Status:** Approved (Approach A), ready to implement
**Goal:** Replace the mock/seed feed with two *real, free, self-contained* channels so the demo shows a genuine end-to-end loop: a person sends a message → it becomes a ticket → the AI drafts a reply → an agent approves it → the reply is delivered back to that person on the same channel.

---

## 1. Key insight (why this is small)

The pipeline is **already real and channel-agnostic** from `complaints.raw` onward (identity → triage → AI draft → four-eyes → dispatch). Outbound email is **already genuine SMTP** (`backend/internal/dispatch/channels/email.go`), and the dispatcher already resolves the customer's email from the `identities` table (`backend/internal/dispatch/repo.go:221`).

So "going real" is **connecting accounts + thin glue**, not building pipeline:

| Channel | Inbound today | Outbound today | Work needed |
|---|---|---|---|
| **Email** | `ingestion-email` accepts standard inbound JSON, full dedup/attachments — but nothing feeds it | Real SMTP (no TLS/auth) | Feed it (IMAP poll) + add env-gated STARTTLS/auth |
| **Telegram** | none | none | New inbound poller + outbound adapter + one contract change + one migration |

**No public URL / ngrok needed.** Telegram uses long-poll (`getUpdates`); email uses IMAP poll. Both run fine on a laptop behind NAT.

Everything downstream is untouched. The Python drafter already defaults gracefully on unknown channels (`assembler.py:55`, `:166` use `.get(channel, default)`), so `telegram` flows through with no code change there.

---

## 2. Scope

**In scope:** Telegram (inbound + outbound, full round-trip), Email (inbound feed + real external delivery), config/env, demo wiring.
**Phasing:** **Telegram first** (lowest external-account friction, fully self-contained), Email second. If time runs short, Telegram alone is a complete real demo.
**Out of scope (deliberate `ponytail:` deferrals — see §7).**

---

## 3. Telegram

### 3.1 Inbound — new service `backend/cmd/ingestion-telegram`

A long-poll loop (not an HTTP server), modeled on the publish half of the existing adapters.

- Loop: `GET https://api.telegram.org/bot<TOKEN>/getUpdates?offset=<last+1>&timeout=30` (long-poll; no public URL). Advance `offset` past each handled `update_id`.
- For each `message`:
  - `chat_id := update.message.chat.id` (stringified) — **this is the routing key for replying back.**
  - `channel_message_id := update.message.message_id` (dedup anchor).
  - Build `events.ComplaintsRawPayload`:
    - `Channel = "telegram"`
    - `ChannelMessageID = message_id`
    - `ReceivedAt = update.message.date` (RFC3339)
    - `Sender.TelegramID = chat_id` (new sender field — see §3.3) → identity-svc turns this into a real `telegram` identity (§3.3). `Sender.RawDisplayName = from.first_name + username`
    - `ExternalThreadID = chat_id` (dedup/conversation grouping per Ops Spec §3 Rule 2, `schema.sql:387-389` — routing back uses the identity, not this)
    - `Content.Text = message.text`
    - `Content.Attachments`: photos/documents fetched + scanned (§3.5)
  - Reuse verbatim: `ingest.DedupKey`/`ClaimDedupKey`/`RecordShadow`, `ingest.CheckSpamPolicy`, `events.Envelope`, `producer.Publish(ctx, events.TopicComplaintsRaw, envelope)`.
- `trace_id`: mint a UUID per update (no `httpx` middleware here since there's no HTTP server).
- Config via `os.Getenv`: `TELEGRAM_BOT_TOKEN`, `KAFKA_BROKERS`, `POSTGRES_DSN`, `REDIS_URL` (optional, fail-open), plus MinIO/ClamAV env for attachments — same pattern as the other adapters.
- **Single instance only** (`getUpdates` rejects concurrent pollers). Fine for demo; note in service comment.

### 3.2 Outbound — new adapter `backend/internal/dispatch/channels/telegram.go`

- `Send(ctx, Outbound) (Result, error)`: `POST https://api.telegram.org/bot<TOKEN>/sendMessage` with `{chat_id: msg.Recipient, text: msg.Body}`. Return Telegram's `result.message_id` as `ExternalMessageID`.
- Register in `backend/cmd/notification-dispatcher/main.go:131-151` registry under key `"telegram"`, gated on `TELEGRAM_BOT_TOKEN` (skip registration if unset, like the WhatsApp-creds gate at `main.go:156`).
- Resolve the recipient: add one branch to `resolveRecipient` (`backend/internal/dispatch/repo.go:207`), mirroring the **`email`** case — reads the customer's `telegram` identity (which holds the chat_id):
  ```go
  case "telegram":
      var v string
      err := pool.QueryRow(ctx, `
          SELECT i.value FROM identities i
            JOIN tickets t ON t.customer_id = i.customer_id
           WHERE t.id = $1 AND i.type = 'telegram'
           ORDER BY i.created_at ASC LIMIT 1`, draft.TicketID).Scan(&v)
      return v, err
  ```

### 3.3 Contract + schema changes

Per CLAUDE.md rule 1 (contracts first → `make codegen` → `make validate`):

- `contracts/kafka/complaints.raw.v1.schema.json`
  - channel enum (line ~22): add `"telegram"`.
  - sender `anyOf` (line ~67) + properties: add `telegram_id` (string). Bump schema minor version per its own comment.
- `contracts/kafka/replies.ready.v1.schema.json` **and** `replies.sent.v1.schema.json`
  - channel enum (line ~24): add `"telegram"` (the draft's `channel` = `telegram` flows into both events).
  - recipient object (line ~26): add `telegram_chat_id` (string) for completeness/auto-send path. *(HITL resolves from the `telegram` identity regardless — this field is only read on the Kafka auto-send path, `consumer.go:66`.)*
- Run `make codegen` → regenerates `backend/internal/contracts/events/events.go` (and Python/TS mirrors). **Never hand-edit** the generated file.
- **identity-svc** (`backend/cmd/identity-svc/handler.go:208`): add a `telegram` identity-insert block, copy-paste of the phone/email blocks, reading `p.Sender.TelegramID` → `INSERT … (type='telegram', value=chat_id) … ON CONFLICT (type,value) DO NOTHING`. Also add `telegram` to `senderToMap` (`handler.go:240`) so an existing customer can be **matched** by chat_id, not just stub-created.
- **Migration** `backend/migrations/NNN_telegram_channel.up.sql` (+ `.down.sql`): extend **both** affected CHECK constraints:
  ```sql
  -- channel enum (only channel CHECK in the schema)
  ALTER TABLE channel_touches DROP CONSTRAINT <name>;
  ALTER TABLE channel_touches ADD CONSTRAINT <name>
      CHECK (channel IN (... existing ..., 'telegram'));
  -- identity type enum (so telegram identities are insertable)
  ALTER TABLE identities DROP CONSTRAINT <name>;
  ALTER TABLE identities ADD CONSTRAINT <name>
      CHECK (type IN ('phone','email','vpa','account_number','twitter_handle','branch_walk_in_id','telegram'));
  ```
  *(Verified: `channel_touches.channel` at `schema.sql:442` is the only channel CHECK — `tickets`/`draft_replies`/`outbound_messages` channel columns are unconstrained. `identities.type` CHECK is at `schema.sql:318`.)*
- Mirror both enum additions into `contracts/schema.sql:318` and `:442` so a fresh `001_initial` + this migration agree.

### 3.4 Optional one-liner (Telegram message limit)

`ai-service/app/drafter/templates.py:55` `CHANNEL_MAX_CHARS`: add `"telegram": 4096` so drafts stay under Telegram's `sendMessage` hard limit. (Without it, `.get(channel, 0)` = no cap; only matters for unusually long drafts.) Optionally add a `CHANNEL_CLOSE["telegram"]` sign-off (else it reuses the WhatsApp close, which is acceptable).

### 3.5 Telegram attachments (photos / documents)

When an update carries `photo[]` (largest size) or `document`, the inbound adapter fetches the bytes and routes them through the **existing** attachment pipeline (the same one WhatsApp/email use), so they land in MinIO and ride on `content.attachments[]`:

- `GET /bot<TOKEN>/getFile?file_id=<id>` → `result.file_path`.
- Download `GET https://api.telegram.org/file/bot<TOKEN>/<file_path>` → bytes.
- Hand bytes + filename + MIME to the shared helpers used by the other adapters: `ingest/attachments.go` (size/type policy) → `ingest/clamd.go` (ClamAV scan, fail-closed) → `internal/storage` (MinIO upload) → append the resulting ref to `payload.Content.Attachments`.
- Downstream is already wired: `ticket-svc/handler.go:233` persists `attachments` on the inbound `channel_touch`, and the ticket-detail UI renders them — no further change.
- ClamAV + MinIO must be up (they're in `docker-compose.yml`); if absent, attachments fail closed (consistent with existing behavior).

---

## 4. Email

### 4.1 Inbound — IMAP poll goroutine inside `backend/cmd/ingestion-email`

Reuse the existing service (fewer files than a new one). Gated on `IMAP_HOST` being set; if unset, `ingestion-email` stays a pure webhook receiver exactly as today.

- On a ticker, IMAP-connect (`emersion/go-imap`, **new dependency** — IMAP is not a few-liner), `SELECT INBOX`, fetch `UNSEEN`, mark seen.
- Map each message → the **existing** inbound `emailWebhook` struct fields (`from`, `subject`, `text`, `Message-Id`, `In-Reply-To`, `References`) and call the existing internal publish path directly (the same function `POST /webhook/email` calls) — so dedup/threading/attachment logic is reused untouched. `Message-Id` is the `channel_message_id` dedup anchor.
- Config: `IMAP_HOST` (e.g. `imap.gmail.com:993`), `IMAP_USER`, `IMAP_PASS` (Gmail app password). `os.Getenv`, same pattern.

### 4.2 Outbound — env-gated TLS+auth in `channels/email.go`

`email.go:60` currently dials plain SMTP (no TLS, no auth — "out of scope for M18", targets Mailpit). For real Gmail/relay delivery, add an env-gated path:

- New `EmailConfig` fields `User`, `Pass` (from `SMTP_USER`/`SMTP_PASS`). When `User != ""`:
  - after `smtp.NewClient`, call `client.StartTLS(&tls.Config{ServerName: host})`
  - then `client.Auth(smtp.PlainAuth("", user, pass, host))`
- When unset → unchanged plain path (Mailpit dev still works). Stdlib `net/smtp` + `crypto/tls`, **no new dependency**.
- Point `SMTP_ADDR=smtp.gmail.com:587`, `SMTP_FROM=<the bank gmail>`, `SMTP_USER=<gmail>`, `SMTP_PASS=<app password>` in `.env`.
- Recipient resolution already works (`resolveRecipient` `case "email"` → `identities.value`), since `ingestion-email` writes the sender's `from` as an `email` identity via `identity-svc/handler.go:220`.

### 4.3 Email threading (In-Reply-To / References)

So replies land *in the original mail thread* rather than as a fresh message. The inbound `Message-Id` is dropped after `complaints.raw`, **but `tickets.external_thread_id` survives** (set at `ticket-svc/handler.go:213`) and — per `emailThreadID()` — for a first complaint it *is* the original Message-Id. So thread against that, no event-schema change:

- `loadDraft` (`backend/internal/dispatch/repo.go:57`): add `external_thread_id` to the query/`Draft` struct (join `tickets`).
- `channels.Outbound` struct (`channels/channels.go`): add a `ThreadID string` field; populate it in the dispatch core path.
- `channels/email.go:74`: when `channel == email` and `ThreadID != ""`, add headers `In-Reply-To: <ThreadID>` and `References: <ThreadID>`.
- `ponytail:` for a multi-message back-and-forth this threads against the conversation anchor, not the latest inbound message. Tightening to the newest inbound `Message-Id` would require persisting `channel_touches.external_message_id` (column exists, `schema.sql:444`) and propagating `channel_message_id` through `complaints.identified` — defer until a real multi-hop thread misbehaves.

---

## 5. Config / wiring

Add to `.env.example` (next to existing `WHATSAPP_*` / `SMTP_*`) and the relevant `docker-compose.yml` service `environment:` blocks:

- `ingestion-telegram` (new compose service, port mapped `${...:-8086}:8080` though it serves no HTTP — only needs egress): `TELEGRAM_BOT_TOKEN`, `KAFKA_BROKERS`, `POSTGRES_DSN`, `REDIS_URL`.
- `ingestion-email`: `IMAP_HOST`, `IMAP_USER`, `IMAP_PASS`.
- `notification-dispatcher`: `TELEGRAM_BOT_TOKEN`, `SMTP_USER`, `SMTP_PASS` (and switch `SMTP_ADDR`/`SMTP_FROM` for the demo).

---

## 6. Manual setup (no code — done once before the demo)

1. **Telegram bot:** message `@BotFather` → `/newbot` → copy token → `TELEGRAM_BOT_TOKEN`. (~2 min, free.)
2. **Email:** one Gmail (the "bank" inbox): enable 2FA → create an **App Password** → enable IMAP in settings. Use it for both `IMAP_*` (inbound) and `SMTP_USER/PASS` (outbound). Use a **second** address as the "customer." (~5 min, free.)

---

## 7. Deliberate simplifications (`ponytail:`)

*Now in scope (promoted out of deferral): email threading (§4.3), Telegram attachments (§3.5), Telegram as a real `identities.type` (§3.3). Still deferred:*

- **Email threading anchors on the conversation handle, not the newest inbound Message-Id.** Correct for the common single-complaint case; tightening needs per-message id propagation (see §4.3 `ponytail:`). *Add when a real multi-hop thread misbehaves.*
- **IMAP poll, not push webhook.** Self-contained, no ngrok. *Switch to a free Mailgun/SendGrid inbound webhook at the existing `/webhook/email` (zero Go code) if you'd rather not poll — needs a public tunnel.*
- **Telegram inbound is single-instance.** Fine for one demo laptop. *Use `setWebhook` + the existing HTTP-adapter pattern if you ever need HA.*

---

## 8. Demo script (the payoff)

1. On your phone, open the Telegram bot, send: *"My UPI payment of ₹2000 failed but money was debited."*
2. Dashboard: a new ticket appears (channel = Telegram), triaged, with an AI-drafted RBI-grounded reply.
3. Agent reviews, approves (four-eyes if configured), clicks send.
4. **The reply lands back in Telegram on your phone.** Round-trip, live, real.
5. Repeat via email: send to the bank Gmail from your "customer" address → ticket → approve → reply arrives in the customer inbox.

---

## 9. Change-list (this doubles as the implementation checklist)

**Contracts (do first):**
- [ ] `contracts/kafka/complaints.raw.v1.schema.json` — channel enum + `sender.telegram_id`
- [ ] `contracts/kafka/replies.ready.v1.schema.json` + `replies.sent.v1.schema.json` — channel enum + `recipient.telegram_chat_id`
- [ ] `contracts/schema.sql:442` — add `telegram` to `channel_touches.channel` CHECK; `contracts/schema.sql:318` — add `telegram` to `identities.type` CHECK
- [ ] `make codegen && make validate`

**Migration:**
- [ ] `backend/migrations/NNN_telegram_channel.{up,down}.sql` — extend **both** `channel_touches.channel` and `identities.type` CHECKs

**Go — Telegram:**
- [ ] `backend/cmd/ingestion-telegram/main.go` — long-poll → `complaints.raw` (text + attachments §3.5)
- [ ] `backend/cmd/identity-svc/handler.go:208` — `telegram` identity-insert block + `senderToMap` entry (§3.3)
- [ ] `backend/internal/dispatch/channels/telegram.go` — `sendMessage` adapter
- [ ] `backend/cmd/notification-dispatcher/main.go` — register `telegram` adapter (gated on token)
- [ ] `backend/internal/dispatch/repo.go:207` — `case "telegram"` resolver (reads `telegram` identity)

**Go — Email:**
- [ ] `backend/cmd/ingestion-email/main.go` — IMAP poll goroutine (gated on `IMAP_HOST`)
- [ ] `backend/internal/dispatch/channels/email.go` — env-gated STARTTLS + `PlainAuth`; In-Reply-To/References threading (§4.3)
- [ ] `backend/internal/dispatch/repo.go:57` + `channels/channels.go` — plumb `external_thread_id` → `Draft` → `Outbound.ThreadID`
- [ ] `backend/go.mod` — add `emersion/go-imap`

**Python (optional):**
- [ ] `ai-service/app/drafter/templates.py:55` — `CHANNEL_MAX_CHARS["telegram"] = 4096`

**Config:**
- [ ] `.env.example` + `docker-compose.yml` — `TELEGRAM_BOT_TOKEN`, `IMAP_*`, `SMTP_USER/PASS`, new `ingestion-telegram` service

**Verification (real Postgres / Kafka via testcontainers, per CLAUDE.md):**
- [ ] Telegram: a `getUpdates` payload fixture → asserts one `complaints.raw` event with `channel=telegram`, `sender.telegram_id=chat_id`, and `external_thread_id=chat_id`; a photo update → asserts an attachment ref on `content.attachments`.
- [ ] identity-svc creates a `telegram` identity from the event; `resolveRecipient("telegram")` returns that chat_id.
- [ ] `email.go`: STARTTLS+AUTH issued when `SMTP_USER` set (plain path unchanged when unset); In-Reply-To/References headers present when `ThreadID` set.
