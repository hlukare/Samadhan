# Coding Conventions

> This is the **how-to-write-code** reference. It pairs with `docs/SAMADHAN-Master-Plan.md` (what + why) and `contracts/README.md` (interface governance).
>
> **Rule of thumb:** if you're about to write code that's not covered by a section here or in a language file, find the closest existing pattern and copy it. Consistency beats novelty.

---

## Index

This file contains **universal rules** (apply to every language). Language-specific patterns live in their own files — load only the one(s) you need:

| When you're writing… | Load |
|---|---|
| Go service / handler / Kafka code | `docs/conventions/go.md` |
| Python FastAPI / LLM / RAG / agent code | `docs/conventions/python.md` |
| Next.js dashboard code | `docs/conventions/frontend.md` |
| Anything that crosses a service boundary | `contracts/README.md` |
| Anything DB-shape related | `contracts/schema.sql` |

The sections below (repo-wide, testing, codegen, anti-patterns) **apply regardless of language**.

---

## 1. Repo-Wide Conventions

### 1.1 Names

| Layer | Convention | Example |
|---|---|---|
| Files | `snake_case.go`, `snake_case.py`, `kebab-case.ts/tsx` | `triage_handler.go`, `llm_provider.py`, `agent-trace.tsx` |
| Go packages | short lowercase noun | `audit`, `kafka`, `db` |
| Go types | `PascalCase` | `TriageRequest`, `KafkaConsumer` |
| Python classes | `PascalCase` | `LLMProvider`, `TriageService` |
| Python functions / vars | `snake_case` | `embed_texts`, `customer_id` |
| TS components | `PascalCase` | `TicketDetail`, `AgentTrace` |
| TS variables | `camelCase` | `ticketId`, `draftReplies` |
| HTTP paths | `/v1/snake_case` | `/v1/triage`, `/v1/agent/resolve` |
| HTTP headers | `Kebab-Case` | `Idempotency-Key`, `X-Request-Id` |
| DB tables/columns | `snake_case`, plural tables | `tickets`, `created_at` |
| Kafka topics | `domain.event.vN` | `complaints.unified.v1` |
| Env vars | `SCREAMING_SNAKE_CASE` | `GROQ_API_KEY`, `KAFKA_BROKERS` |

### 1.2 IDs, Money, Time

- **IDs:** UUID v4 strings in transit, `UUID` in DB. Never auto-increment ints.
- **Money:** integer paise; explicit `currency` field. Floats banned.
- **Time:** RFC 3339 UTC strings in transit, `TIMESTAMPTZ` in DB. Epoch ints banned.

### 1.3 Error Response Shape (every service)

```json
{
  "error_code": "validation_failed",
  "message": "human-readable, NEVER includes PII",
  "trace_id": "uuid",
  "details": { "field": "...", "...": "..." }
}
```

`error_code` is stable and documented. `message` is for humans. `details` is structured per code.

### 1.4 Logging

- Structured JSON only. Never `fmt.Println` / `print()`.
- Every log line carries: `trace_id`, `service`, `level`, `msg`, plus context fields.
- **Never log:** access tokens, refresh tokens, PII (PAN, Aadhaar, full account numbers), passwords, full message bodies (mask phone/email).

---

## 2. Testing Patterns

### 2.1 Universal Rules

- **No DB mocks.** Use real Postgres via `testcontainers` (Go: `testcontainers-go`; Python: `testcontainers-python`).
- **No HTTP mocks for our own services.** Stand them up in tests via `docker compose -f docker-compose.test.yml`.
- **No** `time.Sleep` or `asyncio.sleep` for synchronisation — use channels / events / poll-with-timeout helpers.

### 2.2 Go (Table-Driven)

```go
func TestClassifySeverity(t *testing.T) {
    cases := []struct {
        name string
        in   string
        want string
    }{
        {"fraud", "money stolen via UPI", "P0"},
        {"info",  "what is my balance", "P3"},
    }
    for _, c := range cases {
        t.Run(c.name, func(t *testing.T) {
            got := classifySeverity(c.in)
            if got != c.want {
                t.Errorf("got %q, want %q", got, c.want)
            }
        })
    }
}
```

### 2.3 Python (pytest + testcontainers)

```python
# tests/conftest.py
import pytest
from testcontainers.postgres import PostgresContainer

@pytest.fixture(scope="session")
def postgres():
    with PostgresContainer("postgres:16-alpine") as pg:
        # apply contracts/schema.sql
        yield pg.get_connection_url()

# tests/test_triage.py
async def test_triage_classifies_upi_dispute(postgres):
    result = await triage_service.classify(...)
    assert result.category == "upi_dispute"
```

### 2.4 Contract Tests

For every Kafka schema: round-trip JSON → struct → JSON. Tests live in `backend/internal/contracts/contracts_test.go` (auto-generated alongside structs).

---

## 3. Codegen Pipeline

```
contracts/kafka/*.schema.json
    ├─→ go-jsonschema      ─→ backend/internal/contracts/events.gen.go
    └─→ datamodel-codegen  ─→ ai-service/app/contracts/events.py

contracts/openapi/ai-service.v1.yaml
    ├─→ datamodel-codegen  ─→ ai-service/app/contracts/api.py
    └─→ openapi-typescript ─→ frontend/src/contracts/api.d.ts

contracts/schema.sql + backend/internal/db/queries/*.sql
    └─→ sqlc generate      ─→ backend/internal/db/sqlc.gen/
```

### Rules

1. **Never hand-edit a file ending in `.gen.go`, generated `.py`, `api.d.ts`, or `sqlc.gen/`.** CI fails on diff.
2. Run `make codegen` after every change to `contracts/`.
3. Generated files are **committed** (audit trail; CI verifies they match source).
4. Contracts change procedure: PR touches `contracts/` first → review → merge → `make codegen` → commit generated files in same PR.

---

## 4. Banned Anti-Patterns

Carry-over from master plan §18.3 — listed here for reference at code-write time.

- ❌ Mocking the database in tests (real Postgres via testcontainers)
- ❌ Bare `except:` / catching `Exception` silently
- ❌ Storing secrets in code or committed `.env`
- ❌ `SELECT *` in hot queries
- ❌ Blocking calls in async handlers
- ❌ Returning detailed errors to frontend (log internally, return generic + trace_id)
- ❌ Trusting JWT claims without signature verification
- ❌ String-concatenated SQL anywhere
- ❌ Hardcoded URLs / configs (always env)
- ❌ Long-lived access tokens (> 15 min)
- ❌ Logging tokens, PII, or raw passwords
- ❌ Hand-editing generated files
- ❌ `time.Sleep` / `asyncio.sleep` for synchronisation in tests
- ❌ `fmt.Println` / `print()` for logging
- ❌ Floats for money

---

**Last updated:** 2026-05-17 · Aligned with master plan v1 and `contracts/` v1.
