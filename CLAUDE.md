# SAMADHAN — AI Collaboration Guide

> **What:** Gen-AI complaint-resolution platform for Union Bank of India (Hackathon PS5). On-prem agentic AI that unifies 8-channel customer complaints, drafts RBI-citation-grounded replies, generates Ombudsman Annexure-A in one click.
>
> **Audience of this file:** any AI assistant (or new contributor) joining a conversation about this repo. **This file is pure navigation — never put content here, only pointers.**

---

## Repo Map

```
/
├── CLAUDE.md                       ← you are here (navigation only)
├── Makefile                        ← canonical command surface
├── docker-compose.yml              ← stack (Postgres, Kafka, Qdrant, Redis, Neo4j, MinIO, Dex)
├── .env.example                    ← env-var template
│
├── docs/
│   ├── SAMADHAN-Master-Plan.md     ← business + architecture (21 sections, READ FIRST)
│   ├── SAMADHAN-Operations-Spec.md ← runtime authority: ingest → dedup → triage → route → resolve rules + 10 case flows
│   ├── SAMADHAN-System-Guide.md    ← presentation walkthrough: every flow (why/how/usage) + architecture + screen guide + demo script
│   ├── SAMADHAN-Known-Gaps.md      ← honest audit: real vs mock vs incomplete vs bug, with file:line + demo framing
│   ├── SAMADHAN-Competitive-Analysis.md ← practicality/usability + PS-compliance + gaps vs banking/CRM/Gen-AI systems (RBI FREE-AI, RB-IOS)
│   ├── CONVENTIONS.md              ← universal rules + index to language docs
│   └── conventions/
│       ├── go.md                   ← Go service patterns (Dev A)
│       ├── python.md               ← FastAPI + LLM patterns (Dev B)
│       └── frontend.md             ← Next.js patterns
│
├── contracts/                      ← single source of truth for inter-service shapes
│   ├── README.md                   ← versioning + governance rules
│   ├── schema.sql                  ← 27-table Postgres DDL
│   ├── kafka/                      ← 12 event schemas + common envelope
│   └── openapi/ai-service.v1.yaml  ← Python AI service REST API
│
├── backend/                     ← Go services (gateway, ingestion, ticket, sla, audit, etc.)
│   ├── cmd/                        ← one folder per service
│   ├── internal/                   ← shared libs (contracts, db, kafka, auth, log, httpx)
│   └── migrations/                 ← SQL migrations applied via golang-migrate
│
├── ai-service/                  ← Python FastAPI AI service (triage, embed, rag, draft, agent)
│   └── app/                        ← routers, llm/, rag/, agent/, contracts/ (generated)
│
├── frontend/                       ← Next.js 14 dashboard (agent, supervisor, compliance, admin)
│
├── mocks/                          ← stubbed UBI internal systems (Finacle, NPCI, CRM, RBI CMS)
│
├── seed/                           ← synthetic seed data (customers, txns, RBI circulars)
│
└── ops/                            ← shell scripts (validate-contracts.sh, ngrok-tunnel.sh)
```

---

## To Onboard in a New Conversation

Read in this order (skip what you've already seen):

1. **`docs/SAMADHAN-Master-Plan.md`** §1–§8 — problem, solution, USPs, architecture
2. **`docs/SAMADHAN-Operations-Spec.md`** — operational rules (ingest, dedup, triage, routing, escalation, resolution); read whenever your change touches runtime behaviour
3. **`contracts/README.md`** — how interfaces work
4. **`contracts/schema.sql`** — data model (skim the table comments)
5. **`docs/CONVENTIONS.md`** — universal rules + which language file to load next
6. **`docs/conventions/<lang>.md`** — only the language(s) your task touches
7. **`Makefile`** (or `make help`) — command surface

For a specific task, also read:
- **Editing an event:** the relevant `contracts/kafka/<topic>.v1.schema.json` and the producer/consumer (`grep -r "EventType" backend/cmd/`)
- **Adding a REST endpoint:** `contracts/openapi/ai-service.v1.yaml` and one existing handler (`ai-service/app/api/triage.py` is a canonical example)
- **DB change:** master plan §10 + Ops Spec Appendix A + `contracts/schema.sql` + the latest migration in `backend/migrations/`
- **Routing / escalation / dedup / triage / auto-send logic:** Ops Spec §1–§11 is authoritative
- **Auth question:** master plan §16

---

## Rules Every Conversation Must Follow

1. **Contracts first.** Touch `contracts/` before any service code. Run `make codegen` and `make validate` after every contract change.
2. **Never hand-edit generated files** (`*.gen.go`, generated `events.py` / `api.py` / `api.d.ts`, `sqlc.gen/`). CI fails on diff.
3. **One Makefile command per task.** No ad-hoc `docker run`, `psql -c`, `npx`, `pip install` in PRs. If the command isn't in the Makefile, either add it or use an existing target.
4. **Read the right convention file before writing code.** Universal rules + index in `docs/CONVENTIONS.md`; language skeletons in `docs/conventions/<lang>.md` — load only what your task needs.
5. **Trace IDs everywhere.** Every log line, every Kafka event, every HTTP response carries `trace_id`. Code that lacks it is rejected.
6. **No secrets in code, ever.** `.env.example` only; real `.env` is gitignored.
7. **Tests use real Postgres** (testcontainers). DB mocks are banned.

---

## Mental Model of the Data Flow

```
customer (any channel) ──► channel adapter (Go) ──► complaints.raw ──► identity-svc
   ──► complaints.identified ──► dedup-svc ──► complaints.unified
   ──► ai-service.triage ──► complaints.triaged ──► ai-service.agent (LangGraph)
   ──► replies.ready ──► (auto-send OR HITL queue) ──► notification-dispatcher
   ──► replies.sent ──► customer (same channel)
                                   │
                                   └► audit.events (hash-chained, append-only)
```

For the full reference: master plan §6 (high-level flow) + §8 (architecture). For the rules each stage must enforce (idempotency, dedup precedence, A/B/C classes, auto-send gate, escalation ladder) see [`docs/SAMADHAN-Operations-Spec.md`](docs/SAMADHAN-Operations-Spec.md).

---

## Common Commands

```bash
make help          # list every target
make up            # docker compose up -d --wait
make codegen       # regenerate Go/Python/TS types from contracts/
make validate      # JSON schema + DDL apply + enum cross-check
make lint          # golangci-lint + ruff + mypy + eslint
make test          # all tests (uses testcontainers)
make reset         # wipe volumes, re-up, re-seed (DESTRUCTIVE for local data)
```

---

## When You're Stuck

- Architectural question → master plan §8 (component responsibilities) + §6 (flow)
- "What rule fires when X happens at runtime?" → Ops Spec §1–§11; for a worked example → Ops Spec §12 (10 cases)
- "Where is X handled?" → grep `backend/cmd/` for the service name, then read `cmd/<svc>/main.go`
- "What's the shape of event Y?" → `contracts/kafka/Y.v1.schema.json` is authoritative
- "What's the DB column for Z?" → `contracts/schema.sql` (table comments explain *why*); for tables/columns still pending → Ops Spec Appendix A
- "How is auth wired?" → master plan §16 + `backend/internal/auth/`

---

**File ownership:** this file is updated whenever a top-level directory is added, a major doc is added, or the data-flow diagram changes. Otherwise — don't touch it. Keep it short.
