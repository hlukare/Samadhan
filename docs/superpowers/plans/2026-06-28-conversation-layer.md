# Conversation Layer Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make SAMADHAN conversation-first — a message becomes a ticket only when it is a genuine grievance; chit-chat and inline requests (balance/OTP/deflect) are handled in-thread with no ticket.

**Architecture:** A new `conversations` table becomes the home for every `channel_touch` (so `channel_touches.ticket_id` becomes nullable). `ticket-svc`'s `classified_handler` is refactored into a conversation router that resolves/creates a conversation, then branches on `triage.kind` ∈ {`complaint`,`request`,`chitchat`}: chit-chat and requests are ticketless; complaints mint a grievance ticket (conversation-scoped dedup). Verification (OTP/VERIFIED) moves from the ticket onto the conversation.

**Tech Stack:** Go (ticket-svc, dispatch), Python/FastAPI (ai-service triage), Postgres (golang-migrate), Kafka contracts (JSON schema + codegen). Tests: Go `go test` against real Postgres via `TEST_PG_DSN`; ai-service `pytest`.

## Global Constraints

- **Contracts-first:** edit `contracts/` before any service code; run `make codegen` then `make validate` after every contract change. (CLAUDE.md rule 1)
- **Never hand-edit generated files:** `backend/internal/contracts/events/events.go`, ai-service generated `events.py`. Regenerate via `make codegen`. (rule 2)
- **trace_id everywhere:** every log line / event / response carries `trace_id`. (rule 5)
- **Real Postgres tests only** (testcontainers / `TEST_PG_DSN`); DB mocks banned. (rule 7)
- **Migrations:** new file is `025_*`; `.up.sql` must use `IF NOT EXISTS` / guarded backfill so a re-run is a no-op.
- **Commit after every task.** Branch: `feat/complaint-threading-and-kind` (already checked out).
- **Decisions locked:** full model fix; `kind` gains `chitchat`; per-channel conversations keyed `(customer_id, channel, external_thread_id)`; 7-day idle window; requests fully ticketless; `system-chat` replies templated.

---

### Task 1: Contracts — add `chitchat` kind + `conversations` shape to schema

**Files:**
- Modify: `contracts/schema.sql` (tickets kind CHECK :379; channel_touches :449-467; tickets :370; auth_challenges :923-942) and add the `conversations` table.
- Modify: `contracts/kafka/complaints.classified.v1.schema.json:196-198` (kind enum).

**Interfaces:**
- Produces: SQL shape `conversations(id, customer_id, channel, external_thread_id, status, assurance_tier, verified_until, opened_at, last_activity_at, created_at, updated_at)`; `channel_touches.conversation_id` (NOT NULL post-backfill) + nullable `ticket_id`; `tickets.conversation_id`; `auth_challenges.conversation_id` + nullable `ticket_id`. The `kind` enum/CHECK gains `chitchat`. **`events.KindChitchat = "chitchat"` is hand-added** to `backend/internal/contracts/events/events.go` (that file is hand-written — header says so — NOT a `.gen.go`, so editing it is correct and required; `make validate`'s enum cross-check binds it to the JSON schema).

**Host toolchain note:** `datamodel-codegen` (codegen-py) is NOT installed on this host, so `make codegen` fails at the Python step. The binding gate for this task is **`make validate`** (`ops/validate-contracts.sh`: JSON parse + DDL apply + enum cross-check). Run `make codegen-go` and `make codegen-sql` (tools present); if `make codegen-py`/`codegen-ts` tooling is unavailable, report it (do not fail the task) — regenerating `ai-service/app/contracts/events.py` is a CI step and is not on the runtime path (the triage worker emits `kind` as a plain string).

- [ ] **Step 1: Edit the `kind` CHECK in `contracts/schema.sql`**

Replace line 379:
```sql
                            CHECK (kind IN ('complaint','request','chitchat')),
```

- [ ] **Step 2: Make `channel_touches.ticket_id` nullable + add `conversation_id`**

In `contracts/schema.sql`, replace line 451:
```sql
    ticket_id               UUID REFERENCES tickets(id) ON DELETE CASCADE,   -- NULL for ticketless touches (chit-chat / request)
    conversation_id         UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
```

- [ ] **Step 3: Add `conversation_id` to `tickets`**

In `contracts/schema.sql`, after line 400 (`external_thread_id ...`) add:
```sql
    conversation_id         UUID REFERENCES conversations(id) ON DELETE SET NULL,  -- the conversation the grievance was raised in
```

- [ ] **Step 4: Re-key `auth_challenges` onto the conversation**

In `contracts/schema.sql` replace line 925 and the unique index at line 942:
```sql
    ticket_id        UUID REFERENCES tickets(id) ON DELETE CASCADE,    -- nullable: request flow has no ticket
    conversation_id  UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
```
```sql
CREATE UNIQUE INDEX uq_auth_challenge_live ON auth_challenges(conversation_id) WHERE status = 'pending';
```

- [ ] **Step 5: Add the `conversations` table** (place it immediately BEFORE `CREATE TABLE channel_touches` at line 449 so the FK resolves)

```sql
-- Conversation layer: the chat session a customer holds on one channel. Tickets
-- are grievances raised *within* a conversation; chit-chat / requests are
-- ticketless touches on it. Key: (customer_id, channel, external_thread_id),
-- reused within a 7-day idle window.
CREATE TABLE conversations (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id         UUID NOT NULL REFERENCES customers(id) ON DELETE RESTRICT,
    channel             VARCHAR(40) NOT NULL,
    external_thread_id  VARCHAR(255),                       -- chat_id / wa_id / email token; NULL for IVR/branch
    status              VARCHAR(20) NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active','idle')),
    assurance_tier      VARCHAR(20) NOT NULL DEFAULT 'STUB'
                        CHECK (assurance_tier IN ('ANONYMOUS','STUB','VERIFIED')),
    verified_until      TIMESTAMPTZ,                        -- VERIFIED expiry (moved off tickets)
    opened_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_activity_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON TABLE conversations IS
    'Per-channel chat session. Holds verification (assurance_tier/verified_until). Tickets link via tickets.conversation_id; touches via channel_touches.conversation_id.';
CREATE INDEX idx_conversations_lookup ON conversations(customer_id, channel, external_thread_id, last_activity_at DESC);
```

- [ ] **Step 6: Add `chitchat` to the Kafka contract**

In `contracts/kafka/complaints.classified.v1.schema.json`, change the `kind` enum (≈ line 197):
```json
  "enum": ["complaint", "request", "chitchat"],
```

- [ ] **Step 7: Hand-add `KindChitchat` to the hand-written events package**

In `backend/internal/contracts/events/events.go`, in the `Kind*` const block (≈ lines 270-274), add the third constant:
```go
// Ticket kind (design §4). Empty/absent → KindComplaint (bias to complaint).
const (
	KindComplaint = "complaint"
	KindRequest   = "request"
	KindChitchat  = "chitchat"
)
```

- [ ] **Step 8: Regenerate what's available, then validate (the binding gate)**

Run: `make codegen-go && make codegen-sql && make validate`
Expected: `make validate` PASS (enum cross-check sees `chitchat` in the JSON schema, the `tickets.kind` CHECK, and `events.go`). If `make codegen-py` or `make codegen-ts` are needed, run them too — but if `datamodel-codegen`/`npx` are unavailable on this host, note it in the report and proceed (not a task failure; `make validate` is the gate).

- [ ] **Step 9: Commit**

```bash
git add contracts/ backend/internal/contracts/ ai-service/app/contracts/ 2>/dev/null
git commit -m "feat(contracts): conversations table + chitchat kind"
```

---

### Task 2: Migration 025 — create `conversations`, alter tables, backfill

**Files:**
- Create: `backend/migrations/025_conversations.up.sql`
- Create: `backend/migrations/025_conversations.down.sql`
- Test: `backend/cmd/ticket-svc/conversation_migration_test.go`

**Interfaces:**
- Consumes: the DDL shapes from Task 1.
- Produces: a migrated DB where `conversations` exists, every existing `channel_touch` has a `conversation_id`, and `channel_touches.ticket_id` is nullable.

- [ ] **Step 1: Write `025_conversations.up.sql`**

```sql
-- Conversation layer (re-runnable).
CREATE TABLE IF NOT EXISTS conversations (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id         UUID NOT NULL REFERENCES customers(id) ON DELETE RESTRICT,
    channel             VARCHAR(40) NOT NULL,
    external_thread_id  VARCHAR(255),
    status              VARCHAR(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active','idle')),
    assurance_tier      VARCHAR(20) NOT NULL DEFAULT 'STUB' CHECK (assurance_tier IN ('ANONYMOUS','STUB','VERIFIED')),
    verified_until      TIMESTAMPTZ,
    opened_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_activity_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_conversations_lookup ON conversations(customer_id, channel, external_thread_id, last_activity_at DESC);

ALTER TABLE channel_touches ADD COLUMN IF NOT EXISTS conversation_id UUID REFERENCES conversations(id) ON DELETE CASCADE;
ALTER TABLE tickets          ADD COLUMN IF NOT EXISTS conversation_id UUID REFERENCES conversations(id) ON DELETE SET NULL;
ALTER TABLE auth_challenges  ADD COLUMN IF NOT EXISTS conversation_id UUID REFERENCES conversations(id) ON DELETE CASCADE;

-- kind CHECK +chitchat
ALTER TABLE tickets DROP CONSTRAINT IF EXISTS tickets_kind_check;
ALTER TABLE tickets ADD  CONSTRAINT tickets_kind_check CHECK (kind IN ('complaint','request','chitchat'));

-- Backfill: one conversation per (customer, channel, thread) seen in touches.
INSERT INTO conversations (customer_id, channel, external_thread_id, status, assurance_tier, opened_at, last_activity_at)
SELECT t.customer_id, ct.channel, ct.external_thread_id, 'idle', 'STUB', MIN(ct.received_at), MAX(ct.received_at)
FROM channel_touches ct JOIN tickets t ON t.id = ct.ticket_id
WHERE ct.conversation_id IS NULL
GROUP BY t.customer_id, ct.channel, ct.external_thread_id;

UPDATE channel_touches ct SET conversation_id = c.id
FROM conversations c, tickets t
WHERE ct.conversation_id IS NULL AND ct.ticket_id = t.id
  AND c.customer_id = t.customer_id AND c.channel = ct.channel
  AND c.external_thread_id IS NOT DISTINCT FROM ct.external_thread_id;

UPDATE tickets t SET conversation_id = sub.conversation_id
FROM (SELECT DISTINCT ON (ticket_id) ticket_id, conversation_id
        FROM channel_touches WHERE ticket_id IS NOT NULL
       ORDER BY ticket_id, received_at ASC) sub
WHERE t.conversation_id IS NULL AND t.id = sub.ticket_id;

-- Now enforce: every touch belongs to a conversation; ticket_id may be null.
ALTER TABLE channel_touches ALTER COLUMN conversation_id SET NOT NULL;
ALTER TABLE channel_touches ALTER COLUMN ticket_id DROP NOT NULL;
ALTER TABLE auth_challenges ALTER COLUMN ticket_id DROP NOT NULL;

-- Re-key the live-challenge uniqueness onto the conversation.
DROP INDEX IF EXISTS uq_auth_challenge_live;
CREATE UNIQUE INDEX uq_auth_challenge_live ON auth_challenges(conversation_id) WHERE status = 'pending';
```

- [ ] **Step 2: Write `025_conversations.down.sql`**

```sql
DROP INDEX IF EXISTS uq_auth_challenge_live;
CREATE UNIQUE INDEX uq_auth_challenge_live ON auth_challenges(ticket_id) WHERE status = 'pending';
ALTER TABLE auth_challenges ALTER COLUMN ticket_id SET NOT NULL;
ALTER TABLE auth_challenges DROP COLUMN IF EXISTS conversation_id;
ALTER TABLE channel_touches ALTER COLUMN ticket_id SET NOT NULL;
ALTER TABLE channel_touches DROP COLUMN IF EXISTS conversation_id;
ALTER TABLE tickets DROP COLUMN IF EXISTS conversation_id;
ALTER TABLE tickets DROP CONSTRAINT IF EXISTS tickets_kind_check;
ALTER TABLE tickets ADD  CONSTRAINT tickets_kind_check CHECK (kind IN ('complaint','request'));
DROP TABLE IF EXISTS conversations;
```

- [ ] **Step 3: Apply the migration to the running + test DB**

Run (applies the new `.up.sql` to the dockerized Postgres that `TEST_PG_DSN` points at):
```bash
docker compose exec -T postgres psql -U samadhan -d samadhan -v ON_ERROR_STOP=1 -f - < backend/migrations/025_conversations.up.sql
```
Expected: `INSERT`/`UPDATE`/`ALTER`/`CREATE` with no error. (Canonical path: golang-migrate picks `025_*` up on the next `make up`/migrate; this direct apply is for the test DB.)

- [ ] **Step 4: Write the migration test**

`backend/cmd/ticket-svc/conversation_migration_test.go`:
```go
package main

import (
	"context"
	"testing"
)

func TestMigration025Applied(t *testing.T) {
	pool, _ := testPool(t)
	ctx := context.Background()

	var ok bool
	if err := pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name='conversations')`).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("conversations table missing — apply migration 025")
	}

	var nullable string
	if err := pool.QueryRow(ctx,
		`SELECT is_nullable FROM information_schema.columns WHERE table_name='channel_touches' AND column_name='ticket_id'`).Scan(&nullable); err != nil {
		t.Fatal(err)
	}
	if nullable != "YES" {
		t.Fatalf("channel_touches.ticket_id should be nullable, got is_nullable=%s", nullable)
	}

	// Backfill: no touch left without a conversation.
	var orphans int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM channel_touches WHERE conversation_id IS NULL`).Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if orphans != 0 {
		t.Fatalf("backfill incomplete: %d touches without conversation_id", orphans)
	}
}
```

- [ ] **Step 5: Run the test**

Run: `cd backend && TEST_PG_DSN=postgres://samadhan:$POSTGRES_PASSWORD@localhost:15432/samadhan go test ./cmd/ticket-svc/ -run TestMigration025Applied -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add backend/migrations/025_conversations.up.sql backend/migrations/025_conversations.down.sql backend/cmd/ticket-svc/conversation_migration_test.go
git commit -m "feat(migrate): 025 conversations table + backfill"
```

---

### Task 3: ai-service — `infer_kind` returns `chitchat` for non-actionable messages

**Files:**
- Modify: `ai-service/app/kind.py:18-61`
- Test: `ai-service/tests/test_kind.py` (extend)

**Interfaces:**
- Produces: `infer_kind(text, sentiment)` may now return `"chitchat"`. Order: deficiency → chitchat → query → default complaint. `CHITCHAT = "chitchat"` constant exported. (The triage worker already emits `result.kind` verbatim, so no other Python change is needed.)

- [ ] **Step 1: Write the failing tests** (append to `ai-service/tests/test_kind.py`)

```python
CHITCHAT = [
    ("hi", "neutral"),
    ("hello there", "polite"),
    ("thanks!", "neutral"),
    ("thank you so much", "polite"),
    ("ok", "neutral"),
    ("👍", "neutral"),
]

@pytest.mark.parametrize("text,sentiment", CHITCHAT)
def test_chitchat_is_chitchat(text, sentiment):
    assert infer_kind(text, sentiment=sentiment) == "chitchat"

def test_thanks_with_deficiency_is_still_complaint():
    # deficiency must win over a chit-chat greeting word
    assert infer_kind("thanks but my money is still missing", sentiment="angry") == "complaint"
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd ai-service && PYTHONPATH=. python3 -m pytest tests/test_kind.py --noconftest -q`
Expected: FAIL (chitchat cases return `complaint`/`request`).

- [ ] **Step 3: Implement chit-chat detection in `kind.py`**

Add the constant + regex after line 19:
```python
CHITCHAT = "chitchat"

# Non-actionable social messages: greetings, thanks, acks, emoji-only.
_CHITCHAT = re.compile(
    r"^\W*(hi|hii+|hey|hello|hola|namaste|namaskar|good (morning|afternoon|evening)|"
    r"thanks?|thank you|thx|ty|ok(ay)?|k|cool|great|nice|got it|noted|"
    r"bye|goodbye|see you)\W*$"
)
_EMOJI_ONLY = re.compile(r"^[\W_]+$")  # punctuation/emoji only, no letters/digits
```

Replace `infer_kind` (lines 55-61) with:
```python
def infer_kind(text: str, *, sentiment: str = "neutral") -> str:
    """Return COMPLAINT, REQUEST, or CHITCHAT. Bias to COMPLAINT on doubt
    (design §4.1); deficiency always wins over a social greeting."""
    if has_deficiency_signal(text, sentiment=sentiment):
        return COMPLAINT
    t = (text or "").strip().lower()
    if _CHITCHAT.match(t) or _EMOJI_ONLY.match(t):
        return CHITCHAT
    if _QUERY.search(t):
        return REQUEST
    return COMPLAINT
```

- [ ] **Step 4: Run to verify all pass**

Run: `cd ai-service && PYTHONPATH=. python3 -m pytest tests/test_kind.py --noconftest -q`
Expected: PASS (all, including the pre-existing request/complaint cases).

- [ ] **Step 5: Commit**

```bash
git add ai-service/app/kind.py ai-service/tests/test_kind.py
git commit -m "feat(triage): infer_kind detects chitchat"
```

---

### Task 4: ticket-svc — conversation resolve/create + ticketless touch helpers

**Files:**
- Create: `backend/cmd/ticket-svc/conversation.go`
- Test: `backend/cmd/ticket-svc/conversation_test.go`

**Interfaces:**
- Produces:
  - `resolveOrCreateConversation(ctx, q rowQuerier, customerID uuid.UUID, channel string, threadID *string) (uuid.UUID, error)` — reuses the active conversation within `convoIdleDays` (=7), else creates one; bumps `last_activity_at`. (`rowQuerier` is the existing interface at `materialize.go:26` — `*pgxpool.Pool` and `pgx.Tx` both satisfy it.)
  - `recordConversationTouch(ctx, q rowQuerier, convoID uuid.UUID, channel, direction, content string, threadID *string, attachmentsJSON []byte, receivedAt time.Time) (uuid.UUID, error)` — inserts a `channel_touch` with `conversation_id` set and `ticket_id` NULL.
  - `const convoIdleDays = 7`.
- Consumes: `pgxpool.Pool`.

- [ ] **Step 1: Write the failing test**

`backend/cmd/ticket-svc/conversation_test.go`:
```go
package main

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestResolveOrCreateConversation_ReusesWithinWindow(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	cust := uuid.MustParse(customer)
	thread := _matPrefix + uuid.NewString()

	id1, err := resolveOrCreateConversation(ctx, pool, cust, "telegram", &thread)
	if err != nil { t.Fatal(err) }
	id2, err := resolveOrCreateConversation(ctx, pool, cust, "telegram", &thread)
	if err != nil { t.Fatal(err) }
	if id1 != id2 {
		t.Fatalf("expected same conversation reused, got %s and %s", id1, id2)
	}
	// Different channel → different conversation.
	id3, err := resolveOrCreateConversation(ctx, pool, cust, "email", &thread)
	if err != nil { t.Fatal(err) }
	if id3 == id1 {
		t.Fatal("email must be a separate conversation from telegram")
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM conversations WHERE id = ANY($1)", []uuid.UUID{id1, id3})
	})
}

func TestRecordConversationTouch_IsTicketless(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	cust := uuid.MustParse(customer)
	thread := _matPrefix + uuid.NewString()
	convo, err := resolveOrCreateConversation(ctx, pool, cust, "telegram", &thread)
	if err != nil { t.Fatal(err) }

	touchID, err := recordConversationTouch(ctx, pool, convo, "telegram", "in", "hi", &thread, nil, timeNowUTC())
	if err != nil { t.Fatal(err) }

	var ticketID *uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT ticket_id FROM channel_touches WHERE id=$1", touchID).Scan(&ticketID); err != nil {
		t.Fatal(err)
	}
	if ticketID != nil {
		t.Fatalf("expected ticketless touch, got ticket_id=%v", ticketID)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, "DELETE FROM conversations WHERE id=$1", convo) })
}
```
(Add a tiny `timeNowUTC()` helper or use `time.Now().UTC()` inline — import `time`.)

- [ ] **Step 2: Run to verify it fails**

Run: `cd backend && TEST_PG_DSN=... go test ./cmd/ticket-svc/ -run TestResolveOrCreateConversation -v`
Expected: FAIL (undefined: resolveOrCreateConversation).

- [ ] **Step 3: Implement `conversation.go`**

```go
package main

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const convoIdleDays = 7

// Reuse rowQuerier from materialize.go:26 (QueryRow only; *pgxpool.Pool and pgx.Tx satisfy it).

// resolveOrCreateConversation returns the active conversation for this
// (customer, channel, thread) within the idle window, creating one if none.
func resolveOrCreateConversation(ctx context.Context, q rowQuerier, customerID uuid.UUID, channel string, threadID *string) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `
		SELECT id FROM conversations
		 WHERE customer_id=$1 AND channel=$2
		   AND external_thread_id IS NOT DISTINCT FROM $3
		   AND last_activity_at > NOW() - ($4 * INTERVAL '1 day')
		 ORDER BY last_activity_at DESC LIMIT 1`,
		customerID, channel, threadID, convoIdleDays).Scan(&id)
	if err == nil {
		_ = q.QueryRow(ctx, `UPDATE conversations SET last_activity_at=NOW(), status='active', updated_at=NOW() WHERE id=$1 RETURNING id`, id).Scan(&id)
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	err = q.QueryRow(ctx, `
		INSERT INTO conversations (customer_id, channel, external_thread_id)
		VALUES ($1,$2,$3) RETURNING id`,
		customerID, channel, threadID).Scan(&id)
	return id, err
}

// recordConversationTouch inserts a ticketless inbound/outbound touch.
func recordConversationTouch(ctx context.Context, q rowQuerier, convoID uuid.UUID, channel, direction, content string, threadID *string, attachmentsJSON []byte, receivedAt time.Time) (uuid.UUID, error) {
	if len(attachmentsJSON) == 0 {
		attachmentsJSON = []byte("[]")
	}
	var id uuid.UUID
	err := q.QueryRow(ctx, `
		INSERT INTO channel_touches
		    (conversation_id, ticket_id, channel, direction, raw_content, received_at, external_thread_id, attachments)
		VALUES ($1, NULL, $2, $3, $4, $5, $6, $7::jsonb)
		RETURNING id`,
		convoID, channel, direction, content, receivedAt, threadID, attachmentsJSON).Scan(&id)
	return id, err
}

func timeNowUTC() time.Time { return time.Now().UTC() }
```

- [ ] **Step 4: Run to verify it passes**

Run: `cd backend && TEST_PG_DSN=... go test ./cmd/ticket-svc/ -run "TestResolveOrCreateConversation|TestRecordConversationTouch" -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add backend/cmd/ticket-svc/conversation.go backend/cmd/ticket-svc/conversation_test.go
git commit -m "feat(ticket-svc): conversation resolve/create + ticketless touch"
```

---

### Task 5: ticket-svc — re-key auth challenges onto the conversation

**Files:**
- Modify: `backend/cmd/ticket-svc/auth_challenge.go` (`authChallenge` struct :60-67; `issueChallenge` :71-84; `loadLiveChallenge` :89-106; `loadLiveChallengeByThread` :149-173; `submitOTP`/`submitKnowledge` reads)
- Test: `backend/cmd/ticket-svc/auth_challenge_test.go` (update helpers/assertions)

**Interfaces:**
- Produces:
  - `authChallenge.conversationID uuid.UUID` field (keep `ticketID *uuid.UUID` nullable for legacy).
  - `issueChallenge(ctx, pool, convoID uuid.UUID, channel string, cifs []string, code string, expiresAt time.Time) (uuid.UUID, error)` — inserts `conversation_id` (not ticket_id).
  - `loadLiveChallengeByThread(ctx, pool, channel, externalThreadID)` joins `conversations` instead of `tickets`.
- Consumes: `conversations` table (Task 2), `resolveOrCreateConversation` (Task 4).

- [ ] **Step 1: Update the struct + `issueChallenge`**

In `auth_challenge.go` replace the struct (lines 60-67):
```go
type authChallenge struct {
	id             uuid.UUID
	conversationID uuid.UUID
	ticketID       *uuid.UUID // legacy / optional
	channel        string
	candidateCIFs  []string
	stage          string
	attempts       int
}
```
Replace `issueChallenge` signature + INSERT (lines 71-84) to take `convoID uuid.UUID` and insert `conversation_id`:
```go
func issueChallenge(ctx context.Context, pool *pgxpool.Pool, convoID uuid.UUID, channel string, cifs []string, code string, expiresAt time.Time) (uuid.UUID, error) {
	cifsJSON, _ := json.Marshal(cifs)
	var id uuid.UUID
	err := pool.QueryRow(ctx, `
		INSERT INTO auth_challenges (conversation_id, channel, otp_hash, candidate_cifs, expires_at)
		VALUES ($1,$2,$3,$4::jsonb,$5) RETURNING id`,
		convoID, channel, hashOTP(code), cifsJSON, expiresAt).Scan(&id)
	return id, err
}
```
(Keep the existing `hashOTP` helper name — match whatever the current code uses.)

- [ ] **Step 2: Update `loadLiveChallengeByThread` to join conversations**

Replace the query (lines 155-163):
```go
	err := pool.QueryRow(ctx, `
		SELECT a.id, a.conversation_id, a.channel, a.candidate_cifs, a.stage, a.attempts
		  FROM auth_challenges a
		  JOIN conversations c ON c.id = a.conversation_id
		 WHERE a.status = 'pending' AND a.expires_at > NOW()
		   AND a.channel = $1 AND c.external_thread_id = $2
		 ORDER BY a.created_at DESC LIMIT 1`,
		channel, externalThreadID,
	).Scan(&ch.id, &ch.conversationID, &ch.channel, &cifsJSON, &ch.stage, &ch.attempts)
```
Apply the same `conversation_id` swap to `loadLiveChallenge` (line 95: `WHERE conversation_id = $1`) and any `submitOTP`/`submitKnowledge` UPDATEs that key on the challenge `id` (those use `ch.id`, unaffected).

- [ ] **Step 3: Update the test helpers**

In `auth_challenge_test.go`, replace `authTicket(...)` usage so challenges are issued against a conversation. Add:
```go
func authConversation(t *testing.T, pool *pgxpool.Pool, customerID string) uuid.UUID {
	t.Helper()
	id, err := resolveOrCreateConversation(context.Background(), pool,
		uuid.MustParse(customerID), "telegram", strptr(_matPrefix+uuid.NewString()))
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM conversations WHERE id=$1", id) })
	return id
}
func strptr(s string) *string { return &s }
```
Update each `issueChallenge(... ticketID ...)` call to pass the conversation id.

- [ ] **Step 4: Run the auth tests**

Run: `cd backend && TEST_PG_DSN=... go test ./cmd/ticket-svc/ -run TestAuth -v` (and `-run Submit`/`Challenge` as named in the file)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add backend/cmd/ticket-svc/auth_challenge.go backend/cmd/ticket-svc/auth_challenge_test.go
git commit -m "feat(ticket-svc): auth challenges keyed on conversation"
```

---

### Task 6: ticket-svc — router chit-chat branch (ticketless `system-chat` reply)

**Files:**
- Modify: `backend/cmd/ticket-svc/classified_handler.go:52-152` (handle: resolve conversation + record touch + branch on kind)
- Modify: `backend/cmd/ticket-svc/handler.go` (add a conversation-scoped auto-reply path; `queueAutoReply` accepts a conversation id for ticketless replies — add `queueConversationReply`)
- Modify: `backend/internal/dispatch/core.go:32-36` (`nonResolvingReply`: add `"system-chat": true`)
- Test: `backend/cmd/ticket-svc/router_chitchat_test.go`

**Interfaces:**
- Consumes: `resolveOrCreateConversation`, `recordConversationTouch` (Task 4); `events.KindChitchat` (Task 1).
- Produces: `queueConversationReply(ctx, convoID uuid.UUID, p *events.ComplaintsIdentifiedPayload, env *events.Envelope, body, tag string)` — inserts a ticketless outbound draft+touch (model_name `system-`+tag). Router: a `kind=chitchat` classified event creates **no ticket**, one outbound `system-chat` touch on the conversation.

- [ ] **Step 1: Write the failing test**

`backend/cmd/ticket-svc/router_chitchat_test.go`:
```go
package main

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

func TestRouter_Chitchat_MakesNoTicket(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	thread := _matPrefix + uuid.NewString()

	p := classified(customer, "telegram", "thanks!", thread, "", "")
	p.Kind = "chitchat"

	l := zerolog.Nop()
	h := &classifiedHandler{pool: pool, logger: &l,
		mat: newMaterializer(pool, &l),
		tickets: &handler{pool: pool, logger: &l},
		triage: &triageHandler{pool: pool, logger: &l}}
	env := &events.Envelope{EventID: uuid.NewString(), TraceID: uuid.NewString(), OccurredAt: time.Now().UTC()}

	if err := h.handleClassified(ctx, p, env); err != nil { t.Fatal(err) }

	var tickets int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM tickets WHERE external_thread_id=$1`, thread).Scan(&tickets); err != nil { t.Fatal(err) }
	if tickets != 0 {
		t.Fatalf("chitchat must not create a ticket, found %d", tickets)
	}
	var outTouches int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM channel_touches ct JOIN conversations c ON c.id=ct.conversation_id
		WHERE c.external_thread_id=$1 AND ct.direction='out'`, thread).Scan(&outTouches); err != nil { t.Fatal(err) }
	if outTouches < 1 {
		t.Fatal("expected a system-chat reply touch on the conversation")
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, "DELETE FROM conversations WHERE external_thread_id=$1", thread) })
}
```
(Note: this introduces `handleClassified(ctx, payload, env)` — extract the body of `handle` into it so the producer-less path is testable, mirroring the materializer pattern. The Kafka `handle` unmarshals then calls `handleClassified`.)

- [ ] **Step 2: Run to verify it fails**

Run: `cd backend && TEST_PG_DSN=... go test ./cmd/ticket-svc/ -run TestRouter_Chitchat -v`
Expected: FAIL (undefined: handleClassified / chitchat untreated → ticket created).

- [ ] **Step 3: Refactor `handle` → `handleClassified` and add the chit-chat branch**

In `classified_handler.go`, after unmarshalling in `handle`, call `return h.handleClassified(ctx, &payload, &env)`. In `handleClassified`, FIRST resolve the conversation and record the inbound touch, then branch:
```go
func (h *classifiedHandler) handleClassified(ctx context.Context, payload *events.ComplaintsClassifiedPayload, env *events.Envelope) error {
	cust := uuid.MustParse(payload.CustomerID)
	thread := threadPtr(payload.ExternalThreadID)
	convoID, err := resolveOrCreateConversation(ctx, h.pool, cust, payload.Channel, thread)
	if err != nil { return fmt.Errorf("resolve conversation: %w", err) }

	// Auth pre-check (existing) — OTP/last-4 reply on this conversation.
	if ch, err := loadLiveChallengeByThread(ctx, h.pool, payload.Channel, payload.ExternalThreadID); err == nil && ch != nil {
		return h.handleAuthReply(ctx, ch, payload, env)
	}

	// chit-chat → ticketless friendly reply.
	if payload.Kind == events.KindChitchat {
		if _, err := recordConversationTouch(ctx, h.pool, convoID, payload.Channel, "in",
			payload.ContentText, thread, attachmentsJSON(payload.Attachments), env.OccurredAt); err != nil {
			return fmt.Errorf("record chitchat touch: %w", err)
		}
		h.tickets.queueConversationReply(ctx, convoID, classifiedToIdentified(payload), env,
			"Hello! 👋 I'm here whenever you need help with your accounts or want to raise an issue. — Union Bank of India", "chat")
		return nil
	}
	// ... existing request/complaint handling continues (Tasks 7-8) ...
	return h.materializeAndRoute(ctx, convoID, payload, env)
}
```

- [ ] **Step 4: Add `queueConversationReply` in `handler.go`**

Mirror `queueAutoReply` but write a ticketless draft + outbound touch (`conversation_id` set, `ticket_id` NULL, `model_name="system-"+tag`). Reuse the existing draft-insert SQL, swapping `ticket_id` for `conversation_id`/NULL. Add `"system-chat": true` to `nonResolvingReply` in `dispatch/core.go`.

- [ ] **Step 5: Run to verify it passes**

Run: `cd backend && TEST_PG_DSN=... go test ./cmd/ticket-svc/ -run TestRouter_Chitchat -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add backend/cmd/ticket-svc/classified_handler.go backend/cmd/ticket-svc/handler.go backend/internal/dispatch/core.go backend/cmd/ticket-svc/router_chitchat_test.go
git commit -m "feat(ticket-svc): router chitchat branch (ticketless)"
```

---

### Task 7: ticket-svc — request branch ticketless + verification on conversation

**Files:**
- Modify: `backend/cmd/ticket-svc/classified_handler.go` (`maybeIssueAuthChallenge` :167-211 → operate on conversation, no ticket; `answerBalance` :265-294 → set conversation tier, no ticket resolve; `handleAuthReply` :215-261)
- Modify: `backend/cmd/ticket-svc/materialize.go:167-180` (remove request create-then-close path)
- Test: `backend/cmd/ticket-svc/router_request_test.go`

**Interfaces:**
- Consumes: conversation helpers (Task 4); challenge re-key (Task 5).
- Produces: a `kind=request` classified event creates **no ticket**; `account_query`+CIF → OTP challenge on the conversation; on verify, `answerBalance` sets `conversations.assurance_tier='VERIFIED'`, `verified_until=NOW()+verifiedTTL`, sends a ticketless `system-balance` reply; non-account requests → ticketless `system-deflect`.

- [ ] **Step 1: Write the failing test** (balance happy-path)

`router_request_test.go` — seed a CIF+account for the test customer (reuse `seedAcct`/`mkCustomer` from `auth_challenge_test.go`), send a `kind=request` `account_query`, assert: 0 tickets on the thread; one `system-otp` out touch; then feed the OTP reply and assert a `system-balance` out touch + `conversations.assurance_tier='VERIFIED'`. (Model the OTP value by reading the issued challenge's plaintext via the same path `auth_challenge_test.go` uses.)

- [ ] **Step 2: Run to verify it fails**

Run: `cd backend && TEST_PG_DSN=... go test ./cmd/ticket-svc/ -run TestRouter_Request -v`
Expected: FAIL (request still creates a ticket).

- [ ] **Step 3: Make requests ticketless**

In `materialize.go`, delete the `if p.Kind == events.KindRequest { ... auto-close ... }` block (lines 170-179) — requests no longer reach `materialize`. In `handleClassified` (Task 6), add the request branch BEFORE `materializeAndRoute`:
```go
	if payload.Kind == events.KindRequest {
		if _, err := recordConversationTouch(ctx, h.pool, convoID, payload.Channel, "in",
			payload.ContentText, thread, attachmentsJSON(payload.Attachments), env.OccurredAt); err != nil {
			return fmt.Errorf("record request touch: %w", err)
		}
		if h.maybeIssueAuthChallenge(ctx, convoID, payload, env) {
			return nil
		}
		h.tickets.queueConversationReply(ctx, convoID, classifiedToIdentified(payload), env,
			deflectBody(), "deflect")
		return nil
	}
```

- [ ] **Step 4: Re-point `maybeIssueAuthChallenge` / `answerBalance` at the conversation**

Change `maybeIssueAuthChallenge` to take `convoID uuid.UUID` (drop the `res *materializeResult`): park nothing on a ticket; `issueChallenge(ctx, pool, convoID, ...)`; reply via `queueConversationReply(... "otp")`. Change `answerBalance` to:
```go
	_, err := h.pool.Exec(ctx, `
		UPDATE conversations SET assurance_tier='VERIFIED', verified_until=$2, updated_at=NOW() WHERE id=$1`,
		convoID, time.Now().Add(verifiedTTL))
	// ... send queueConversationReply(... body ..., "balance"); audit balance_disclosed ...
```
`handleAuthReply` resolves `convoID` from `ch.conversationID` and replies via `queueConversationReply`.

- [ ] **Step 5: Run to verify it passes**

Run: `cd backend && TEST_PG_DSN=... go test ./cmd/ticket-svc/ -run TestRouter_Request -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add backend/cmd/ticket-svc/classified_handler.go backend/cmd/ticket-svc/materialize.go backend/cmd/ticket-svc/router_request_test.go
git commit -m "feat(ticket-svc): requests ticketless; verification on conversation"
```

---

### Task 8: ticket-svc — complaint branch links conversation + conversation-scoped merge

**Files:**
- Modify: `backend/cmd/ticket-svc/materialize.go:103-195` (set `tickets.conversation_id`; drop a merge whose parent is in a different conversation)
- Modify: `backend/cmd/ticket-svc/classified_handler.go` (`materializeAndRoute` passes `convoID`; record the inbound touch on both ticket + conversation)
- Test: `backend/cmd/ticket-svc/router_complaint_test.go`

**Interfaces:**
- Consumes: conversation id (Task 6).
- Produces: a `kind=complaint` event creates a ticket with `conversation_id` set; a `merge_decision` is honored **only if** the parent ticket's `conversation_id` equals the current conversation, else it degrades to a new ticket. `createTicket` sets `conversation_id` (add the column to its INSERT).

- [ ] **Step 1: Write the failing test (the 000025 regression)**

`router_complaint_test.go`: create a complaint on a `telegram` thread → ticket T1 (conversation C1). Then send a second classified event on an `email` thread for the same customer carrying `MergeDecision{Action:"merge_into", ParentTicketID: T1}`. Assert: it does **not** append to T1; a **new** ticket exists, and its `conversation_id != C1`. Also assert T1.conversation_id is set.

- [ ] **Step 2: Run to verify it fails**

Run: `cd backend && TEST_PG_DSN=... go test ./cmd/ticket-svc/ -run TestRouter_Complaint -v`
Expected: FAIL (cross-conversation merge still appends to T1).

- [ ] **Step 3: Add the conversation-scoped merge guard in `materialize`**

At the top of `materialize` after resolving `parent`, drop the merge if the parent is in another conversation:
```go
	if parent != nil {
		var parentConvo *uuid.UUID
		_ = m.pool.QueryRow(ctx, `SELECT conversation_id FROM tickets WHERE id=$1`, *parent).Scan(&parentConvo)
		if parentConvo == nil || *parentConvo != convoID {
			parent = nil
			action = events.MergeActionNone // cross-conversation → new ticket
		}
	}
```
Thread `convoID` into `materialize(ctx, convoID, payload, occurredAt)` and into `createTicket` so the new ticket's INSERT sets `conversation_id`.

- [ ] **Step 4: Set `conversation_id` in `createTicket`**

Add `conversation_id` to the `INSERT INTO tickets (...)` column list + value in `handler.go createTicket`, plumbing a `convoID uuid.UUID` parameter.

- [ ] **Step 5: Run to verify it passes**

Run: `cd backend && TEST_PG_DSN=... go test ./cmd/ticket-svc/ -run TestRouter_Complaint -v`
Expected: PASS.

- [ ] **Step 6: Run the full ticket-svc + ai-service suites**

Run: `cd backend && TEST_PG_DSN=... go test ./cmd/ticket-svc/... && cd ../ai-service && pytest -q`
Expected: PASS (no regressions in `materialize_test.go`, `auth_challenge_test.go`).

- [ ] **Step 7: Commit**

```bash
git add backend/cmd/ticket-svc/materialize.go backend/cmd/ticket-svc/classified_handler.go backend/cmd/ticket-svc/handler.go backend/cmd/ticket-svc/router_complaint_test.go
git commit -m "feat(ticket-svc): complaint links conversation; conversation-scoped merge"
```

---

### Task 9: dispatch — stamp `conversation_id` on outbound (agent handoff in-thread)

**Files:**
- Modify: `backend/internal/dispatch/repo.go:162-171` (`markSent` outbound `channel_touches` INSERT)
- Test: `backend/internal/dispatch/repo_conversation_test.go` (or extend an existing dispatch test)

**Interfaces:**
- Consumes: `tickets.conversation_id` (Task 8).
- Produces: every outbound touch carries the ticket's `conversation_id`, so an agent's HITL resolution reply lands in the same chat thread.

- [ ] **Step 1: Write the failing test**

Create a ticket with a known `conversation_id`, call `markSent`, assert the resulting `direction='out'` `channel_touches` row has that `conversation_id`.

- [ ] **Step 2: Run to verify it fails**

Run: `cd backend && TEST_PG_DSN=... go test ./internal/dispatch/ -run Conversation -v`
Expected: FAIL (conversation_id NULL on outbound).

- [ ] **Step 3: Update the INSERT**

Replace the `markSent` outbound INSERT (repo.go:162-171) to source `conversation_id` from the ticket:
```go
	if _, err := tx.Exec(ctx, `
		INSERT INTO channel_touches (
			ticket_id, conversation_id, channel, direction, external_message_id,
			raw_content, language, delivery_status, received_at
		) VALUES ($1, (SELECT conversation_id FROM tickets WHERE id=$1), $2, 'out', $3, $4, $5, 'sent', $6)`,
		draft.TicketID, draft.Channel, externalMessageID,
		draft.Body, draft.Language, now,
	); err != nil {
		return fmt.Errorf("insert channel_touch: %w", err)
	}
```

- [ ] **Step 4: Run to verify it passes**

Run: `cd backend && TEST_PG_DSN=... go test ./internal/dispatch/ -run Conversation -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add backend/internal/dispatch/repo.go backend/internal/dispatch/repo_conversation_test.go
git commit -m "feat(dispatch): outbound touch stamped conversation_id"
```

---

## Follow-ups (separate plan, AFTER this — from spec §13)

- **Gate ticket resolution on the actual remedy** (the resolution≠remediation gap): don't resolve a Class-B monetary ticket until its `ops_actions` row is `completed`; populate `promised_actions`; wire `ops-actioner` to real Finacle/NPCI.
- Customer-side quick-reply buttons (Telegram/WhatsApp inline keyboards).
- Conversation-native dedup in ai-service (replace the router-side guard in Task 8).

## Notes for the implementer

- `make codegen`/`make validate` after Task 1 only; later tasks are code-only.
- The frontend "Conversation" tab + gateway read paths assume `channel_touches.ticket_id` is set — once Tasks 6-8 land, audit those readers to render ticketless touches (grep the frontend for `channel_touches`/`touches`). Out of scope for green tests but required before demo.
- Verify the scheduler's `awaiting_customer` resume query filters on `ticket_id` (ticketless touches must not resume a grievance clock) — spec §15.
