# SAMADHAN — Contracts

This folder is the **single source of truth** for every interface that crosses a service boundary:

- **`kafka/`** — JSON Schema for every Kafka topic (12 event schemas + 1 shared envelope)
- **`openapi/`** — OpenAPI 3.1 specs for every REST API (only the Python AI service for now; Go services use Kafka primarily)
- **`schema.sql`** — full Postgres DDL (system of record)

> **Rule:** No service may publish, consume, or persist data using a shape not defined here. If you need a new field, add it here first, get a 2-line review, then implement.

---

## Why this folder exists

In a hybrid Go + Python codebase with event-driven communication, the #1 source of integration pain is silent contract drift. Centralising contracts here:

- Lets Dev A and Dev B work in parallel without integration meetings.
- Makes breaking changes obvious in PR review.
- Gives judges a single artifact to read for "how does this thing fit together?"

---

## Versioning Rules

### Kafka topics

- **Topic name carries major version:** `complaints.raw.v1`, `complaints.raw.v2`
- **Non-breaking additions** (new optional fields) → bump minor inside the schema's `$id` (e.g., `v1.0` → `v1.1`); same topic name.
- **Breaking changes** (rename, type change, removal, semantic shift) → new major version → new topic name. Old topic deprecated, not deleted, for one release cycle.
- **All consumers must tolerate unknown fields** (`additionalProperties: true` in extension blocks).

### REST APIs

- **Path-versioned:** `/v1/triage`, `/v2/triage`.
- **Minor additions** under same major version.
- **Deprecation period:** 90 days minimum before removing an old major.

### Postgres schema

- **Migration files** (when we add them, in `backend/migrations/`) are append-only and numbered.
- **Never edit a shipped migration** — write a new one to undo or alter.
- **Column additions** are non-breaking; **column drops / renames / type changes** are breaking and require a coordinated multi-step migration.

---

## Forward-Compatibility Principles (encoded throughout)

1. **All event envelopes carry tracing IDs** (`trace_id`, `correlation_id`, `causation_id`) — enables distributed tracing without retrofitting.
2. **All payloads include `metadata: object`** — escape hatch for forward-compatible additions.
3. **Enums encoded as strings with CHECK constraints / `enum` arrays** — new values can be added by updating the schema; no DB type alteration.
4. **`tenant_id` field reserved** — defaults to `"ubi"`; placeholder for multi-tenancy without retrofitting.
5. **Timestamps are RFC 3339 UTC strings** in transit, `TIMESTAMPTZ` in DB. Never epoch ints.
6. **IDs are UUID v4 strings** in transit, `UUID` in DB. (Migration to UUID v7 — time-sortable — is non-breaking; documented as a future optimisation.)
7. **Money values are integers in paise (1/100 INR)** with explicit `currency` field. Never floats.
8. **No service-specific fields leak into events** — events describe business facts, not implementation details.
9. **`schema_version` field in every event** — consumers can adapt behaviour by version.

---

## Naming Conventions

| Layer | Convention | Example |
|---|---|---|
| Kafka topic name | `domain.event.vN` (dot-separated, plural domain, past-tense event) | `complaints.unified.v1` |
| Kafka payload field | `snake_case` | `customer_id`, `received_at` |
| REST path | `/v{N}/resource` (singular or plural depending on operation) | `/v1/triage` |
| REST query param | `snake_case` | `?include_drafts=true` |
| REST header | `Kebab-Case` (per RFC 7230) | `Idempotency-Key`, `X-Request-Id` |
| Postgres table | plural `snake_case` | `tickets`, `audit_events` |
| Postgres column | `snake_case` | `created_at`, `is_stub` |
| JSON schema `$id` | URL-style, full path | `https://samadhan.ubi/contracts/kafka/complaints.raw.v1` |

---

## File Inventory

```
contracts/
├── README.md                                    ← you are here
├── kafka/
│   ├── _common.schema.json                      ← shared envelope
│   ├── complaints.raw.v1.schema.json
│   ├── complaints.identified.v1.schema.json
│   ├── complaints.unified.v1.schema.json
│   ├── complaints.triaged.v1.schema.json
│   ├── replies.ready.v1.schema.json
│   ├── replies.sent.v1.schema.json
│   ├── tickets.assigned.v1.schema.json
│   ├── tickets.escalated.v1.schema.json
│   ├── tickets.resolved.v1.schema.json
│   ├── incidents.detected.v1.schema.json
│   ├── audit.events.v1.schema.json
│   └── auth.events.v1.schema.json
├── openapi/
│   └── ai-service.v1.yaml                       ← Python AI service REST API
└── schema.sql                                   ← Postgres DDL (22 tables + indexes + triggers)
```

---

## How Services Consume These Contracts

### Go services
- Code-gen Go structs from Kafka schemas via `quicktype` or hand-written + `go:generate` directive in `backend/internal/contracts/`.
- Postgres DDL applied via `golang-migrate` migrations referencing this file.

### Python AI service
- `pydantic` models in `ai-service/app/contracts/` mirror Kafka payloads.
- FastAPI imports `openapi/ai-service.v1.yaml` for spec generation and validation.

### Frontend
- TypeScript types generated from OpenAPI via `openapi-typescript` in `frontend/src/contracts/`.

---

## Change Procedure

1. Open a PR touching only `contracts/` first.
2. Get review from the dev who consumes the contract.
3. Merge.
4. *Then* open implementation PRs in `backend/`, `ai-service/`, `frontend/`.

This sequencing prevents the classic failure mode of "the producer changed the contract; the consumer didn't know."

---

## Cross-References

- **Master plan §8.4** — Kafka topic catalog (producer/consumer matrix)
- **Master plan §10** — Data model + ER diagrams
- **Master plan §12** — LLM strategy + `LLMProvider` abstraction (consumed by OpenAPI spec)
- **Master plan §16** — Auth model (every API requires OAuth2 bearer)
