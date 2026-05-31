# SAMADHAN
## Unified Customer Complaint Communication Dashboard
### Master Plan & Architecture Document

> **Hackathon:** Union Bank of India — Idea Hackathon
> **Problem Statement:** PS5 — Unified Customer Complaint Communication Dashboard
> **Solution Name:** **SAMADHAN** *(Sentiment-Aware Multi-channel Agentic Dashboard for Holistic Adjudication of Notices)*
> **Team Size:** 2 developers
> **Submission Format:** Recorded video demo + pitch slides + public code repository
> **Status:** Planning / Pre-development
>
> **Companion document:** [`SAMADHAN-Operations-Spec.md`](./SAMADHAN-Operations-Spec.md) — the runtime authority for ingestion, dedup, triage, routing, escalation, and resolution rules. This Master Plan owns the vision, data model, auth, compliance, and build plan; the Ops Spec owns the operational behaviour. When the two differ, Ops Spec wins.

---

## Table of Contents

1. [Executive Summary](#1-executive-summary)
2. [The Problem (Decoded)](#2-the-problem-decoded)
3. [Our Solution](#3-our-solution)
4. [The 5 USPs](#4-the-5-usps)
5. [Feature Inventory](#5-feature-inventory)
6. [End-to-End Flow](#6-end-to-end-flow)
7. [Edge-Case Handling](#7-edge-case-handling)
8. [Architecture](#8-architecture)
9. [Tech Stack](#9-tech-stack)
10. [Data Model](#10-data-model)
11. [Mock & Integration Strategy](#11-mock--integration-strategy)
12. [LLM Strategy](#12-llm-strategy)
13. [Modularity & Future Plug-ins](#13-modularity--future-plug-ins)
14. [Build Plan (4 Weeks, 2 Developers)](#14-build-plan-4-weeks-2-developers)
15. [Demo Plan](#15-demo-plan)
16. [Authentication & Authorization](#16-authentication--authorization)
17. [Compliance & Security](#17-compliance--security)
18. [Engineering Standards & Optimization](#18-engineering-standards--optimization)
19. [Submission Deliverables](#19-submission-deliverables)
20. [Risks & Mitigation](#20-risks--mitigation)
21. [Open Questions / Next Steps](#21-open-questions--next-steps)

---

## 1. Executive Summary

Union Bank of India serves 120M+ customers across 8+ communication channels (WhatsApp, email, IVR, RBI CMS portal, Twitter/X, internet banking, branch, letter). Today, complaints arriving on these channels live in separate silos. A single customer may complain on three channels simultaneously, creating three duplicate tickets, three SLA timers, and three agents working in parallel — inflating turnaround time and triggering Reserve Bank of India SLA breaches under the Integrated Ombudsman Scheme (RB-IOS 2021).

**SAMADHAN** is a Gen-AI-powered, on-premise, agentic complaint operating system that:

- Ingests complaints from every channel and unifies them into **one canonical ticket per customer-per-issue**
- Uses **LangGraph-based agentic AI** with scoped banking tools to attempt first-touch resolution
- Grounds every reply in **retrieved RBI master circulars** for compliance-defensibility
- Auto-fills the **RBI Ombudsman Annexure-A** reply format with one click
- Operates under **confidence-gated human-in-the-loop** — only high-confidence cases are auto-sent
- Deploys entirely **on-premise within UBI's VPC** to comply with the DPDP Act 2023 and RBI cloud guidelines

The result: complaint TAT drops from ~45 minutes to ~12 minutes, SLA breaches fall by 80%+, and UBI's compliance team is freed from manual Ombudsman reply drafting.

---

## 2. The Problem (Decoded)

Stripping the buzzwords, PS5 demands **six concrete capabilities**:

| # | Capability | What "good" looks like at UBI scale |
|---|---|---|
| 1 | **Omni-channel ingestion** | WhatsApp, email, IVR voice, branch walk-in, RBI CMS/SACH portal, Twitter/X, internet banking, ATM screen, letters (OCR) |
| 2 | **Unification & dedup** | One customer + one issue = one ticket, even across 5 channels and 3 languages |
| 3 | **Gen-AI triage** | Category, product, severity, sentiment, regulator-reportable Y/N, language, intent, root-cause hypothesis |
| 4 | **Agent copilot** | Drafted reply (grounded in SOPs + RBI circulars), next-best-action, similar past tickets, full 360° timeline |
| 5 | **SLA + escalation + RBI reporting** | Auto-escalation, RB-IOS 2021 compliance, monthly DSB returns auto-generated |
| 6 | **Insights loop** | Trend clusters, root-cause attribution, prediction of incoming surges |

**Non-negotiables for a banking deployment:**
- ✅ Data localisation (DPDP Act 2023)
- ✅ Regulatory reporting (RB-IOS 2021)
- ✅ Auditability (every AI decision must be traceable)
- ✅ Indic language support (22 scheduled languages)
- ✅ Minimal change to UBI's existing core banking stack

---

## 3. Our Solution

### 3.1 One-line Pitch

> *"SAMADHAN is an on-prem, agentic-AI complaint operating system that turns a 7-channel customer scream into a single resolved ticket — grounded in RBI circulars, drafted in the customer's language, and reportable to the Ombudsman in one click."*

### 3.2 Why It Wins (vs typical hackathon submissions)

| Typical submission | SAMADHAN |
|---|---|
| GPT-wrapped ticket classifier | Agentic AI that actually *acts* (tool use) |
| Generic English replies | Grounded multilingual replies with RBI circular citations |
| "Auto-draft for agent" (2023 thinking) | Confidence-gated auto-resolution with HITL fallback (2026 thinking) |
| Vague "compliance-ready" claim | One-click RBI Annexure-A generation |
| Cloud LLM (won't deploy at a PSU bank) | Cloud-hosted dev abstraction → on-prem Indic LLM swap on Day 1 |

---

## 4. The 5 USPs

Every pitch slide repeats these:

1. **Agentic, not generative** — AI doesn't just classify; it calls tools (check transaction, look up policy, raise chargeback) and *resolves*.
2. **RAG-grounded replies with RBI citation** — every drafted reply cites the exact circular paragraph. Compliance-defensible by design.
3. **One-click Ombudsman reply** — auto-fills RB-IOS Annexure-A. Solves a real workflow that costs UBI 20 person-days/month.
4. **Confidence-gated HITL** — auto-send only when confidence ≥ 0.85. Else, route to agent with draft. The only honest answer to *"what if the AI is wrong about a banking dispute?"*
5. **On-prem + Indic-first** — designed for Sarvam-1 / IndicBERT, DPDP-compliant. No data leaves Indian soil.

---

## 5. Feature Inventory

Tiers: 🔥 **MUST-BUILD** · ⭐ **SHOULD-BUILD** · 💡 **ROADMAP (slide only)**

### 5.1 🔥 MUST-BUILD — Demo Core

| # | Feature | Why critical |
|---|---|---|
| 1 | **Multi-channel ingestion (3+ channels)** — WhatsApp + Email + RBI CMS form | Proves the "unified" claim |
| 2 | **Unification engine** — identity match + semantic dedup | Hardest, most defensible piece |
| 3 | **Gen-AI triage** — category + severity + sentiment + language + RBI-reportable flag | Direct ask in PS |
| 4 | **Agentic resolution loop** — LangGraph agent with mock NPCI / txn-check tools | Winning differentiator |
| 5 | **RAG over RBI circulars** — every reply cites the source | Unique in any hackathon |
| 6 | **Agent dashboard with 360° timeline** | Visual centrepiece |
| 7 | **SLA countdown (RB-IOS 30-day)** | Direct ask, shows banking depth |
| 8 | **One-click RBI Ombudsman reply** — Annexure-A auto-fill | Solves real UBI pain |
| 9 | **Confidence-gated automation** — auto-send ≥0.85, else HITL | Trust story |
| 10 | **Audit log (immutable)** | Banking = audit |

### 5.2 ⭐ SHOULD-BUILD — Polish

| # | Feature | Why it elevates |
|---|---|---|
| 11 | **Multilingual reply (Hindi + 1 regional)** | UBI serves 22 languages |
| 12 | **"Why this category?" explainability panel** | Builds agent trust |
| 13 | **Live complaint heatmap (geo × time)** | Visual punch |
| 14 | **Surge prediction / anomaly alert** | Memorable soundbite |
| 15 | **Similar past tickets sidebar (vector search)** | Cheap, high-value |
| 16 | **Auto-acknowledgement to customer in their language** | Closes the loop visually |
| 17 | **Role-based access (agent/supervisor/compliance)** | Enterprise readiness |

### 5.3 💡 ROADMAP — Slide Only

IVR voice ingestion · Letter OCR · Twitter/X webhook · Branch walk-in app · Monthly DSB XBRL · Feedback rating · Knowledge base CMS · gRPC between Go ↔ Python (use REST in prototype)

---

## 6. End-to-End Flow

### 6.1 The Canonical Pipeline

```
INGEST → IDENTIFY → DEDUP → TRIAGE → ROUTE → RESOLVE → DISPATCH → CLOSE
```

Every complaint walks this pipeline. The operational rules for each stage — including idempotency, intent gating, the 6-rule dedup precedence ladder, the A/B/C resolution classes, the auto-send gate, the geo-aware routing matrix, the escalation ladder up to the Internal Ombudsman, and the close/reopen rules — live in [`SAMADHAN-Operations-Spec.md`](./SAMADHAN-Operations-Spec.md). That document is the runtime authority.

### 6.2 Sequence Diagram

```mermaid
sequenceDiagram
    autonumber
    actor Customer
    participant CH as Channel Adapter (Go)
    participant K as Kafka
    participant ID as Identity Svc (Go)
    participant DD as Dedup Svc (Go)
    participant AI as AI Service (Python)
    participant LG as LangGraph Agent
    participant DB as Postgres
    participant AG as Agent
    participant CB as Mock Core Banking

    Customer->>CH: Complaint (WhatsApp/Email/CMS)
    CH->>K: complaints.raw
    K->>ID: consume
    ID->>DB: resolve CIF
    ID->>K: complaints.identified
    K->>DD: consume
    DD->>DD: embed + similarity search
    DD->>DB: create or merge ticket
    DD->>K: complaints.unified
    K->>AI: consume
    AI->>AI: classify, sentiment, lang
    AI->>LG: invoke agent
    LG->>CB: check_transaction (tool call)
    LG->>AI: retrieve_policy (RAG)
    LG-->>AI: draft reply + confidence
    AI->>DB: persist triage + draft
    AI->>K: complaints.triaged + replies.ready
    alt confidence >= 0.85
        K->>CH: Notification Dispatcher consumes replies.ready
        CH->>Customer: auto-reply sent
        CH->>DB: outbound_messages (idempotency key)
    else confidence < 0.85
        K->>AG: Routing Engine assigns to queue
        AG->>DB: review, edit draft
        AG->>CH: send reply
        CH->>Customer: response sent
        CH->>DB: outbound_messages (idempotency key)
    end
    Note over DB: audit_events written at every step (hash-chained)
```

---

## 7. Edge-Case Handling

The full catalogue of operational cases — multi-channel unification, surge incidents, intent expansion (X then X+Y), VIP routing, Internal Ombudsman escalation, re-contact after the 30-day RBI window, and more — lives in [`SAMADHAN-Operations-Spec.md` §12](./SAMADHAN-Operations-Spec.md#12-operational-cases). The reply channel matrix below is retained here as a quick reference.

### 7.1 Reply Channel Selection Matrix

| Customer reached out via | We reply on |
|---|---|
| WhatsApp | WhatsApp |
| Email | Email |
| IVR call | SMS + WhatsApp (callback if P0–P1) |
| Twitter/X (public) | DM if possible, else email; public ack only |
| RBI CMS portal | **RBI CMS** (regulatory mandate) + email courtesy |
| Branch walk-in | Email + SMS |
| Letter | Letter + email |

**Priority when multiple available:** `RBI CMS > Email > WhatsApp > SMS > Twitter DM`

---

## 8. Architecture

### 8.1 Guiding Principles

1. **Hexagonal (ports & adapters)** — channels and external systems are pluggable adapters; core logic is independent.
2. **Event-driven core** — Kafka topics are the contract between services.
3. **Go for I/O & orchestration · Python for AI** — split along the natural seam where ecosystems diverge.
4. **Stateless AI services** — scale on GPU nodes independently.
5. **Confidence-gated automation** — no hidden full-autonomy; every action is explainable.
6. **Audit everything** — every AI decision and agent edit lands in an append-only log.

### 8.2 Context Diagram

```mermaid
flowchart TB
    subgraph EXT["External Channels (real APIs)"]
        WA[WhatsApp Business Sandbox]
        EM[Gmail IMAP/SMTP]
        TW[Twilio IVR Sandbox]
    end

    subgraph MOCK["Mocked UBI Internal Systems"]
        FI[Mock Finacle / Core Banking]
        NP[Mock NPCI / UPI Switch]
        CRM[Mock CRM]
        AD[Mock AD/SSO]
        CMS[Mock RBI CMS Portal]
    end

    subgraph SAMADHAN["SAMADHAN Platform"]
        GW[API Gateway - Go]
        ING[Channel Adapters - Go]
        CORE[Core Services - Go]
        AI[AI Service - Python]
        UI[Dashboard - Next.js]
    end

    WA <--> ING
    EM <--> ING
    TW <--> ING
    CMS <--> ING
    UI --> GW
    GW --> CORE
    CORE <--> AI
    CORE -.read-only.-> FI
    CORE -.read-only.-> NP
    CORE -.read-only.-> CRM
    GW -.auth.-> AD
```

### 8.3 Layered Architecture

```mermaid
flowchart TB
    L8["L8 — EXPERIENCE: Agent Dashboard · Compliance Console · Admin · Customer Portal (Next.js)"]
    L7["L7 — API GATEWAY (Go): auth · RBAC · rate-limit · audit"]
    L6["L6 — CORE SERVICES (Go): Identity · Ticket · SLA · Audit · Routing · Notification · Reporting"]
    L5["L5 — EVENT BUS (Kafka): complaints.raw · complaints.identified · complaints.unified · complaints.triaged · replies.ready · replies.sent · tickets.escalated · tickets.resolved · incidents.detected · audit.events · auth.events"]
    L4["L4 — AI SERVICE MESH (Python/FastAPI): Triage · Embeddings · RAG · LangGraph Agent · Sentiment · Lang Detect"]
    L3["L3 — INGESTION ADAPTERS (Go): WhatsApp · Email · IVR · RBI CMS · Twitter · Branch · Letter"]
    L2["L2 — INTEGRATION ADAPTERS (Go): Mock Finacle · Mock NPCI · Mock CRM · Mock RBI CMS"]
    L1["L1 — DATA: Postgres · ClickHouse · Qdrant · Neo4j · Redis · MinIO"]

    L8 --> L7
    L7 --> L6
    L6 <--> L5
    L4 <--> L5
    L3 --> L5
    L6 <--> L2
    L6 --> L1
    L4 --> L1
```

### 8.4 Kafka Topic Catalog (the integration contract)

Every topic has a versioned JSON schema in `contracts/kafka/`. Producers and consumers reference the same schema files.

| Topic | Produced by | Consumed by | Purpose |
|---|---|---|---|
| `complaints.raw` | Channel Adapters (Go) | Identity Service | Canonical inbound event from any channel |
| `complaints.identified` | Identity Service | Dedup Service | After CIF resolved (or stub created) |
| `complaints.unified` | Dedup Service | AI Triage Service | After dedup decision (new or merged ticket) |
| `complaints.triaged` | AI Triage Service | Routing Engine, Analytics | Classification + sentiment + RBI flag |
| `replies.ready` | AI Service | Notification Dispatcher (auto) OR Routing Engine (HITL) | Draft + confidence + `auto_send` flag |
| `replies.sent` | Notification Dispatcher | Audit, Analytics | Outbound message dispatched |
| `tickets.assigned` | Routing Engine | Dashboard (WS) | Agent queue assignment |
| `tickets.escalated` | SLA Engine | Audit, Dashboard | Escalation event |
| `tickets.resolved` | Ticket Service | Analytics, **PS4 plug-in (future)** | Ticket closed |
| `incidents.detected` | Cluster Detector | Ops alerts, Dashboard | Surge detected |
| `ops.action.requested` | AI Service / Ticket Service | Mock Ops Actioner | Class B downstream action (chargeback, card-block, NEFT trace, …) |
| `ops.action.completed` | Mock Ops Actioner | Ticket Service, Audit | Closes the loop on Class B actions |
| `audit.events` | All services | Audit Service | Operational audit (hash-chained) |
| `auth.events` | Gateway | Audit Service | Authn/authz events |

**Schema versioning rule:** non-breaking changes increment minor (`v1` → `v1.1`); breaking changes require new topic (`complaints.unified.v2`).

### 8.5 Component Responsibilities

| Component | Language | Responsibility |
|---|---|---|
| **API Gateway** | Go | Single entry point, auth (OIDC), RBAC, rate limiting, request audit |
| **Channel Adapters** | Go | Per-channel adapters; normalise to canonical event schema; publish to Kafka |
| **Identity Service** | Go | Resolve phone/email/VPA → CIF; maintain identity graph (Neo4j) |
| **Ticket Service** | Go | CRUD on tickets; merging logic; channel-touch attachment |
| **Dedup Service** | Go (calls Python embed svc) | Semantic similarity check; ticket merge/create decision |
| **SLA Engine** | Go | RB-IOS 30-day clock + internal SLA policies; auto-escalation |
| **Routing Engine** | Go | Skill-based routing of HITL tickets to agent queues |
| **Notification Dispatcher** | Go | Outbound replies to channels; SMS/email/WhatsApp via channel adapters |
| **Reporting Service** | Go | Annexure-A PDF generation; DSB returns; audit log queries |
| **Triage Service** | Python | Multi-label classification (category × product × severity × sentiment) |
| **Embedding Service** | Python | BGE-M3 multilingual embeddings; used by dedup + RAG + similar-tickets |
| **RAG Service** | Python | Retrieves RBI master circulars + UBI SOPs; returns grounded passages |
| **Agent Service** | Python | LangGraph orchestrator; tool-calling loop; draft generation; confidence scoring |
| **Audit Service** | Go | Append-only audit log; immutable; hash-chained |
| **Dashboard** | Next.js + TypeScript + Tailwind + shadcn/ui | All UIs (agent, compliance, admin) |

---

## 9. Tech Stack

### 9.1 Backend (Go)

- **Framework:** Gin or Echo (HTTP), gRPC for inter-service (deferred — REST in prototype)
- **DB driver:** pgx (Postgres), neo4j-go-driver
- **Kafka:** confluent-kafka-go or Sarama
- **Auth:** OIDC via Dex (mocking UBI SSO)
- **Testing:** testify + ginkgo

### 9.2 AI Layer (Python)

- **Framework:** FastAPI
- **LLM orchestration:** LangGraph + LangChain (minimal use)
- **LLM access:** Cloud-hosted via abstraction layer (`LLMProvider` interface) — **Groq Llama-3.1-70B during dev** (free tier, fast inference for live demo); pitch Sarvam-1 / IndicBERT for on-prem production
- **Embeddings:** BGE-M3 (multilingual, open weights, runs locally)
- **Voice (stretch):** faster-whisper
- **OCR (stretch):** TrOCR (Hugging Face)

### 9.3 Frontend

- **Framework:** Next.js 14 (App Router)
- **UI kit:** shadcn/ui + Tailwind CSS
- **Charts:** Recharts (heatmap, trend lines)
- **State:** TanStack Query + Zustand
- **Realtime:** WebSocket (Gorilla on Go side)

### 9.4 Data Stores

| Store | Purpose |
|---|---|
| **Postgres 16** | System of record (tickets, customers, audit log, SLA policies) |
| **ClickHouse** | Analytics warehouse (heatmaps, trends, agent metrics) |
| **Qdrant** | Vector store (embeddings for dedup, RAG, similar tickets) |
| **Neo4j Community** | Identity graph (phone↔email↔VPA↔CIF) |
| **Redis** | Cache + SLA timer queue |
| **MinIO** | Attachments (letter scans, screenshots, audio) |
| **Kafka** | Event bus |

### 9.5 Infrastructure

- **Local dev:** Docker Compose (single `docker-compose.yml` brings up everything)
- **Demo deployment:** **Local laptop + ngrok tunnels** for WhatsApp/Gmail webhooks (zero cloud cost, full control during recording)
- **Production pitch:** K8s on UBI's private cloud, 1 GPU node (A100/L4), 1 namespace

---

## 10. Data Model

**27 tables** across five domains (25 logical entities + 2 RAG chunk tables for `rbi_circulars` and `internal_sops`). Postgres 16 is the system of record. ClickHouse is a denormalised analytical replica (Debezium CDC in prod; periodic ETL in hackathon). Full DDL lives in `contracts/schema.sql`.

### 10.1 Table Inventory

#### A. Operational Core (9)
- `customers` — customer master (real + stubs)
- `identities` — phone/email/VPA → customer mappings
- `tickets` — canonical complaint
- `channel_touches` — every inbound/outbound message on a ticket
- `triage` — AI classification output per ticket
- `draft_replies` — AI-generated reply candidates
- `citations` — circular references per draft
- `outbound_messages` — idempotency log for sent replies
- `incidents` — parent record for clustered complaints (surge events)

#### B. Identity & Access (4)
- `users` — internal staff (separate from `customers`)
- `roles` — role definitions
- `user_roles` — M:N user↔role
- `auth_events` — every login/logout/refresh/failure (separate from operational audit)

#### C. Operational State (6)
- `agent_queues` — routing targets (UPI-disputes, ATM, KYC, fraud, ...)
- `queue_memberships` — agents↔queues with skill levels
- `ticket_assignments` — current + historical assignment
- `escalations` — escalation events with from/to/reason
- `sla_policies` — configurable SLAs per (category × severity × channel)
- `sla_events` — timer started / paused / resumed / breached

#### D. AI & Knowledge (3 + 2 chunk tables)
- `rbi_circulars` — RAG corpus (public regulatory)
- `rbi_circular_chunks` — chunked passages; id is the Qdrant point key
- `internal_sops` — RAG corpus (UBI internal procedures; same shape, separate table)
- `internal_sop_chunks` — chunked passages; id is the Qdrant point key
- `llm_call_log` — every LLM call with model + tokens + cost + latency + prompt hash

#### E. Compliance & Customer Outcome (3)
- `customer_feedback` — post-resolution rating + comment
- `annexure_a_reports` — generated Ombudsman replies (hash + PDF path)
- `audit_events` — append-only operational audit log (hash-chained)

> **Schema deltas pending:** [`SAMADHAN-Operations-Spec.md` Appendix A](./SAMADHAN-Operations-Spec.md#appendix-a--schema-deltas) lists the additional tables and columns required by the operational rules (`branches`, `complaint_categories`, `promised_actions`, `ops_actions`, `service_requests`, `draft_edits`, `complaints_raw_dedup`, `complaints_shadow`, `internal_ombudsman_reviews`, plus `customers.tier` / `customers.home_branch_id` / `tickets.parent_ticket_id` / `tickets.related_ticket_id` / `agent_queues.scope` …). These will be applied to `contracts/schema.sql` when the implementation phase begins.

### 10.2 ER Diagram — Operational Core

```mermaid
erDiagram
    CUSTOMERS ||--o{ IDENTITIES : has
    CUSTOMERS ||--o{ TICKETS : files
    TICKETS ||--o{ CHANNEL_TOUCHES : contains
    TICKETS ||--o| TRIAGE : tagged_by
    TICKETS ||--o{ DRAFT_REPLIES : has
    TICKETS ||--o{ OUTBOUND_MESSAGES : sent
    TICKETS }o--o| INCIDENTS : linked_to
    DRAFT_REPLIES ||--o{ CITATIONS : grounds
    CITATIONS }o--|| RBI_CIRCULARS : references
    CITATIONS }o--|| INTERNAL_SOPS : references

    CUSTOMERS {
        uuid id PK
        string cif UK "nullable for stubs"
        boolean is_stub
        uuid merged_into FK "stub merge target"
        string name
        string preferred_language
        string home_city
        string home_state
        timestamp created_at
    }
    IDENTITIES {
        uuid id PK
        uuid customer_id FK
        string type "phone|email|vpa|account"
        string value
        string source "which channel proved it"
        timestamp verified_at
    }
    TICKETS {
        uuid id PK
        string ticket_no UK
        uuid customer_id FK
        string status
        string priority "P0..P4"
        string severity
        string category
        string product
        string sentiment
        string primary_language
        string geo_city
        string geo_state
        boolean rbi_reportable
        string rbi_cms_complaint_id
        uuid assigned_to FK
        timestamp assigned_at
        uuid incident_id FK
        timestamp opened_at
        timestamp sla_deadline
        timestamp closed_at
        text resolution_summary
    }
    CHANNEL_TOUCHES {
        uuid id PK
        uuid ticket_id FK
        string channel
        string direction "in|out"
        string external_message_id
        text raw_content
        string language
        string delivery_status
        timestamp received_at
    }
    TRIAGE {
        uuid ticket_id FK
        float confidence
        json classification
        string rationale
        string model_version
        string prompt_version
        timestamp created_at
    }
    DRAFT_REPLIES {
        uuid id PK
        uuid ticket_id FK
        text body
        string language
        float confidence
        boolean sent
        uuid sent_by_agent FK
        timestamp sent_at
        string delivery_status
        string model_used
        string prompt_version
        int tokens_used
    }
    CITATIONS {
        uuid id PK
        uuid draft_id FK
        uuid circular_id FK
        uuid sop_id FK
        text passage
        float relevance
    }
    OUTBOUND_MESSAGES {
        uuid id PK
        uuid ticket_id FK
        uuid draft_id FK
        string channel
        string idempotency_key UK
        string external_message_id
        string status
        timestamp sent_at
    }
    INCIDENTS {
        uuid id PK
        string root_cause
        string severity
        string geo_city
        string geo_state
        string product
        int affected_ticket_count
        timestamp detected_at
        timestamp resolved_at
    }
    RBI_CIRCULARS {
        uuid id PK
        string circular_no
        string title
        string source_url
        date issued
        text body
        int chunk_count
        timestamp embedded_at
    }
    INTERNAL_SOPS {
        uuid id PK
        string sop_no
        string title
        text body
        int chunk_count
        timestamp embedded_at
    }
```

### 10.3 ER Diagram — Identity, Queues, SLA & Audit

```mermaid
erDiagram
    USERS ||--o{ USER_ROLES : has
    ROLES ||--o{ USER_ROLES : assigned
    USERS ||--o{ QUEUE_MEMBERSHIPS : staffs
    AGENT_QUEUES ||--o{ QUEUE_MEMBERSHIPS : has
    USERS ||--o{ TICKET_ASSIGNMENTS : works
    USERS ||--o{ AUTH_EVENTS : generates
    TICKETS ||--o{ TICKET_ASSIGNMENTS : has
    TICKETS ||--o{ ESCALATIONS : has
    TICKETS ||--o{ SLA_EVENTS : tracks
    TICKETS ||--o{ AUDIT_EVENTS : logs
    TICKETS ||--o| CUSTOMER_FEEDBACK : receives
    TICKETS ||--o{ ANNEXURE_A_REPORTS : produces
    SLA_POLICIES ||--o{ SLA_EVENTS : governs
    DRAFT_REPLIES ||--o{ LLM_CALL_LOG : audited

    USERS {
        uuid id PK
        string username UK
        string display_name
        string email
        string status
        timestamp created_at
    }
    ROLES {
        uuid id PK
        string name UK "agent|supervisor|compliance|admin"
        json permissions
    }
    USER_ROLES {
        uuid user_id FK
        uuid role_id FK
    }
    AGENT_QUEUES {
        uuid id PK
        string name UK
        string category
        string product
    }
    QUEUE_MEMBERSHIPS {
        uuid user_id FK
        uuid queue_id FK
        int skill_level
    }
    TICKET_ASSIGNMENTS {
        uuid id PK
        uuid ticket_id FK
        uuid user_id FK
        timestamp assigned_at
        timestamp released_at
    }
    ESCALATIONS {
        uuid id PK
        uuid ticket_id FK
        uuid from_user FK
        uuid to_user FK
        string reason
        timestamp at
    }
    SLA_POLICIES {
        uuid id PK
        string category
        string severity
        string channel
        int response_minutes
        int resolution_minutes
        int regulatory_days
    }
    SLA_EVENTS {
        uuid id PK
        uuid ticket_id FK
        uuid policy_id FK
        string event_type "started|paused|resumed|breached|closed"
        timestamp at
    }
    AUTH_EVENTS {
        uuid id PK
        uuid user_id FK
        string event_type "login|logout|refresh|failed"
        string ip
        string user_agent
        json metadata
        timestamp at
    }
    AUDIT_EVENTS {
        uuid id PK
        uuid ticket_id FK "nullable"
        string scope "ticket|system|auth"
        string actor "ai|agent|system"
        uuid actor_id FK
        string action
        json before
        json after
        string prev_hash
        string this_hash
        timestamp at
    }
    LLM_CALL_LOG {
        uuid id PK
        uuid ticket_id FK
        string purpose "triage|draft|agent"
        string model
        string prompt_hash
        int input_tokens
        int output_tokens
        float latency_ms
        timestamp at
    }
    CUSTOMER_FEEDBACK {
        uuid ticket_id FK
        int rating
        text comment
        timestamp at
    }
    ANNEXURE_A_REPORTS {
        uuid id PK
        uuid ticket_id FK
        string file_path
        string file_hash
        uuid generated_by FK
        timestamp generated_at
    }
```

### 10.4 Critical Indexes (Day 1, non-negotiable)

```sql
CREATE INDEX idx_tickets_customer       ON tickets(customer_id);
CREATE INDEX idx_tickets_status         ON tickets(status);
CREATE INDEX idx_tickets_sla_deadline   ON tickets(sla_deadline)
                                       WHERE status NOT IN ('closed','resolved');
CREATE INDEX idx_tickets_geo            ON tickets(geo_state, geo_city);
CREATE INDEX idx_tickets_assigned       ON tickets(assigned_to) WHERE assigned_to IS NOT NULL;
CREATE INDEX idx_tickets_incident       ON tickets(incident_id) WHERE incident_id IS NOT NULL;
CREATE INDEX idx_tickets_rbi_flag       ON tickets(rbi_reportable) WHERE rbi_reportable = true;
CREATE INDEX idx_channel_touches_tkt    ON channel_touches(ticket_id, received_at);
CREATE UNIQUE INDEX uq_identities       ON identities(type, value);
CREATE INDEX idx_audit_ticket_at        ON audit_events(ticket_id, at);
CREATE INDEX idx_audit_scope_at         ON audit_events(scope, at);
CREATE INDEX idx_draft_replies_ticket   ON draft_replies(ticket_id, created_at);
CREATE UNIQUE INDEX uq_outbound_idem    ON outbound_messages(idempotency_key);
CREATE INDEX idx_auth_events_user_at    ON auth_events(user_id, at);
CREATE INDEX idx_llm_call_log_ticket    ON llm_call_log(ticket_id, at);
```

### 10.5 Key Schema Decisions (the "why" worth defending in Q&A)

- **`customers.is_stub` + `merged_into`** — first-time complainers get stub records; later merged into the real CIF when identity confirmed. No NOT NULL pain.
- **`audit_events.scope`** (`ticket | system | auth`) — `ticket_id` is nullable for system-level events; one table covers all audit needs.
- **Denormalised triage on `tickets`** — category/product/severity/sentiment also live on `tickets` for fast queue queries; full JSON kept on `triage` for audit fidelity.
- **`outbound_messages.idempotency_key` UNIQUE** — Notification Dispatcher computes key as `hash(ticket_id, draft_id, channel)`; double-send becomes impossible.
- **`model_version` + `prompt_version`** on every AI artifact — reproducibility for audit; pitch slide explicitly addresses RBI's "AI explainability" expectation.
- **Hash chain on `audit_events`** — `this_hash = SHA256(prev_hash || canonical(this_event))`. Offline integrity verification possible. Compliance console exposes a "Verify chain" button.
- **`incidents.affected_ticket_count`** materialised — updated by trigger or background job; avoids a count(*) on every dashboard refresh.
- **Two RAG tables (`rbi_circulars` + `internal_sops`)** — same shape, separate tables. Lets compliance team manage each corpus independently with different ownership.

---

## 11. Mock & Integration Strategy

**Principle:** Use real APIs wherever a free tier exists. Mock only what we can't access.

### 11.1 Real (free tier) — Use Actual APIs

| System | Real service used | Why |
|---|---|---|
| WhatsApp ingestion + reply | **Meta WhatsApp Cloud API** (official, free: 1,000 conv/month) | Live demo; webhook tunnel via ngrok; 5 pre-verified test recipient numbers. Webhook signature (`X-Hub-Signature-256`) validated even in dev. |
| Email ingestion + reply | Gmail IMAP/SMTP (dedicated test account) | Live demo |
| IVR voice (stretch) | Twilio Programmable Voice sandbox + faster-whisper | Live audio capture; transcription locally |
| Twitter/X (stretch) | X API Free tier | If credits permit; otherwise stubbed |
| RBI Master Circulars (RAG corpus) | Public PDFs from rbi.org.in | Real, free, defensibly real |

### 11.2 Mocked (UBI Internal) — Stub Services

| System | Mock implementation |
|---|---|
| Finacle / Core Banking | Go service exposing REST: `GET /customer/{cif}`, `GET /account/{accno}`. Reads from seeded Postgres. |
| NPCI / UPI Switch | Go service: `GET /txn/{rrn}` returns status (success/failed/pending), failure reason, merchant info. Seeded with realistic data. |
| CRM | Go service: `GET /customer-by-phone/{phone}` returns CIF. |
| AD/SSO | Dex IdP with hardcoded test users (agent/supervisor/compliance/admin). |
| RBI CMS Portal | Simple Next.js form mocking the CMS UI. **Form POSTs to the Go gateway**, which publishes to `complaints.raw` Kafka topic with `channel=rbi_cms`. Same ingestion path as every other channel — no DB write shortcut. |
| Ops Actioner | Go service that consumes `ops.action.requested`, simulates the downstream banking action (chargeback raise, card block, NEFT trace, beneficiary registration) after a configurable delay, and emits `ops.action.completed`. Demonstrates Class B resolution without touching real core-banking systems — see [Ops Spec §5](./SAMADHAN-Operations-Spec.md#5-resolution-classes). |

### 11.3 Seed Data (must prepare for demo)

- 5,000 synthetic customers (Indian names, multilingual contact preferences, varied account types)
- 50,000 synthetic transactions (with realistic UPI/IMPS/NEFT distribution)
- 30 hand-picked RBI master circulars (covering UPI disputes, ATM, debit card fraud, KYC, Ombudsman scheme)
- 500 historical "resolved" complaints (for similar-ticket retrieval to work in demo)
- 20 active demo complaints scripted across the must-build scenarios

---

## 12. LLM Strategy

### 12.1 Dev → Prod Path

```
Development:    Groq (Llama-3.1-70B-versatile)         (cloud, free tier, fast iteration)
                          ↓ same LLMProvider interface
Production:     Sarvam-1 8B / Llama-3.1-8B fine-tuned   (on-prem, DPDP-compliant)
```

**Why Groq for dev:**
- Free tier sufficient for hackathon (generous rate limits)
- ~300 tokens/sec inference — keeps the live demo snappy
- Llama-3.1-70B is open-weights, so the "swap to on-prem Sarvam/Llama" pitch is architecturally honest (same family, same prompt patterns)

### 12.2 The Abstraction

```python
# python_ai_service/llm/provider.py
class LLMProvider(Protocol):
    async def complete(self, system: str, messages: list[dict],
                       temperature: float = 0.2) -> LLMResponse: ...
    async def embed(self, texts: list[str]) -> list[list[float]]: ...

class AnthropicProvider(LLMProvider): ...   # dev
class GroqProvider(LLMProvider): ...        # dev fallback
class OllamaSarvamProvider(LLMProvider): ...# prod swap
```

Provider chosen via env var. Swapping LLMs is a config change, not a code change. **This is the slide we show judges when they ask "but Claude isn't on-prem".**

### 12.3 Where LLMs Are Used

| Task | Model class | Notes |
|---|---|---|
| Triage classification | Cloud LLM (small context) | Structured output via JSON mode |
| Embedding (dedup, RAG, similar) | BGE-M3 local | Runs CPU-fine; no LLM call |
| RAG-grounded draft reply | Cloud LLM (large context) | Retrieves top-k circular passages |
| Agent loop (tool calling) | Cloud LLM | LangGraph orchestrates |
| Sentiment | Light model / small LLM | Could even use a fine-tuned BERT |
| Language detection | fastText or cld3 | Non-LLM, fast |

---

## 13. Modularity & Future Plug-ins

We don't oversell modularity in the pitch — but the architecture is designed so **3 adjacent PSs from this hackathon** could plug in cleanly later via the Kafka event bus:

| PS | How it plugs in | What we demonstrate now |
|---|---|---|
| **PS3 — Fund Flow Tracking** | LangGraph agent tool calls PS3's graph API for disputed-txn trace evidence | Show tool registration point; mock the tool |
| **PS4 — Churn Prediction** | Subscribes to `complaints.resolved` Kafka topic; emits `churn.signals` we surface on customer 360° | Show topic schema; mock signal |
| **PS6 — Voice Translate** | Replaces our Whisper sidecar via same `audio→text+lang` contract | Show interface; current Whisper is the placeholder |

**PS1, PS2, PS7, PS8, PS9, PS10 are explicitly out of scope** — different domains, not natural complaint-platform plug-ins.

---

## 14. Build Plan (4 Weeks, 2 Developers)

### 14.1 Team Split

| Dev | Owns | Primary stack |
|---|---|---|
| **Dev A — "Platform"** | Go backend, channel adapters, core services, dashboard frontend, mock UBI systems | Go, TypeScript, Next.js |
| **Dev B — "Intelligence"** | Python AI service, LangGraph agent, RAG, embeddings, triage classifier, RBI circular ingestion | Python, FastAPI, LangGraph |

**Shared work:** Postgres schema, Kafka topic contracts, end-to-end integration, demo script, slide deck.

### 14.1A Day 1 Spikes (de-risk before sprint commit)

| Spike | Owner | Time | Decision gate |
|---|---|---|---|
| **Groq tool-calling + JSON-mode reliability** — fire 20 sample triage prompts and 5 LangGraph tool-calling flows | Dev B | 4 hrs | If failure rate > 10%, switch to Anthropic Claude Haiku (~$10 budget). Don't commit code to Groq until passed. |
| **WhatsApp Cloud API webhook + signature verification** — opt-in 2 test numbers, send/receive 5 messages each | Dev A | 4 hrs | If webhook flakes, fall back to Twilio sandbox. |
| **Kafka schema contracts** — write `complaints.raw.v1.json` + 11 other topic schemas + common envelope under `contracts/kafka/` | Both | 4 hrs | Block all service code until merged. |

### 14.1B Critical Dependencies

- **Dev B blocked by Dev A** on the mock NPCI + Finacle services for LangGraph tool execution. **Hard milestone: Dev A delivers mocks by end of Week 2 Day 3** (W2 D3). Until then Dev B uses local stubs returning canned JSON.
- **Both blocked by `contracts/` folder** — Kafka schemas + OpenAPI specs + Postgres DDL must be merged before any service writes code that crosses a service boundary.

### 14.2 Week-by-week

```mermaid
gantt
    title SAMADHAN — 4-Week Build Plan
    dateFormat YYYY-MM-DD
    axisFormat %d-%b

    section Day 1 Spikes
    Groq spike (Dev B)                      :s1, 2026-05-18, 1d
    WhatsApp spike (Dev A)                  :s2, 2026-05-18, 1d
    Kafka contracts + schemas (Both)        :s3, 2026-05-18, 1d

    section Dev A (Platform)
    Repo scaffold + Docker Compose          :a1, after s1, 2d
    Postgres schema + migrations            :a2, after a1, 2d
    WhatsApp adapter (real Cloud API)       :a3, after a2, 2d
    Email + RBI CMS form adapters           :a4, after a3, 2d
    Mock Finacle / NPCI / CRM (BLOCKS Dev B):a5, after a4, 3d
    Identity + Ticket + Dedup services      :a6, after a5, 3d
    SLA engine + Routing + Notification     :a7, after a6, 3d
    Dashboard (Next.js) - 360 + queue + heat:a8, after a7, 4d
    Auth (Dex + NextAuth + RBAC)            :a9, after a8, 2d
    Annexure-A PDF generation               :a10, after a9, 2d
    Demo polish + integration               :a11, after a10, 3d

    section Dev B (Intelligence)
    Python service scaffold + LLMProvider   :b1, after s1, 2d
    RBI circular ingestion + chunking       :b2, after b1, 2d
    Embedding service (BGE-M3)              :b3, after b2, 2d
    Triage classifier + synth eval data     :b4, after b3, 3d
    RAG service + citation linking          :b5, after b4, 3d
    LangGraph agent (needs a5 mocks)        :b6, after b5, 4d
    Confidence scoring + HITL routing       :b7, after b6, 2d
    Multilingual reply generation           :b8, after b7, 3d
    Demo polish + integration               :b9, after b8, 3d

    section Joint
    End-to-end integration test             :j1, 2026-06-08, 3d
    Demo video recording                    :j2, after j1, 2d
    Slide deck                              :j3, after j1, 3d
    Final submission                        :j4, after j3, 1d
```

### 14.3 Milestone Gates

| End of week | Demonstrable milestone |
|---|---|
| **W1** | A WhatsApp message and an email land in Postgres with a CIF resolved. RBI circulars chunked + embedded. |
| **W2** | A complaint passes through ingestion → unification → triage → DB. Dashboard shows it in a list. |
| **W3** | End-to-end happy path: WhatsApp complaint → agent loop → drafted reply (with citation) → confidence score → either auto-sent or in agent queue. |
| **W4** | Full demo flow polished: both edge cases (multi-channel same customer, surge incident), Annexure-A click, heatmap, multilingual reply. Video recorded. |

---

## 15. Demo Plan

### 15.1 The 90-second Story (Hero Demo)

> **Scene:** Raj scans a QR for ₹25,000. UPI fails. Money debited, merchant unpaid.
>
> 1. **(0:00–0:15)** Raj fires off a WhatsApp message in Hinglish ("Bhai paise kat gaye, dukaan wale ko nahi mile, 25000 wapas chahiye"). Within seconds an email follows. Two seconds later, an entry in the RBI CMS portal.
> 2. **(0:15:0:30)** SAMADHAN dashboard pops up — **ONE ticket #SAM-1234** with three channel-touches. Identity graph shows all three resolved to same CIF. Triage tags: P1 · UPI dispute · Sentiment: angry · Language: Hinglish · RBI-reportable: YES.
> 3. **(0:30–0:50)** Agent panel opens. LangGraph trace visible: agent called `check_transaction(rrn)` → confirmed failed-at-beneficiary. Called `retrieve_policy(upi dispute)` → cited RBI Master Direction on Digital Payments, Para 7.2. Draft reply is in Hinglish, citing the circular paragraph. Confidence: 0.91.
> 4. **(0:50–1:10)** Auto-send fires. WhatsApp reply lands on Raj's phone. Auto-ack on email too. Annexure-A reply ready in one click for the RBI CMS portal.
> 5. **(1:10–1:30)** Cut to the heatmap: surge cluster forming in Pune. SAMADHAN has already alerted ops *before* the call centre flood. Final shot: TAT counter — 45 min → 12 min.

### 15.2 Scenarios to Show

| # | Scenario | Demonstrates |
|---|---|---|
| 1 | **Hero: QR-fail UPI dispute** | Full happy path; agentic resolution |
| 2 | **Same customer, 3 channels** | Unification engine |
| 3 | **Pune UPI outage cluster** | Surge prediction + parent incident |
| 4 | **Low-confidence Hindi complaint** | HITL flow; agent dashboard 360° view |
| 5 | **Compliance officer view** | Annexure-A click + audit log + RBI report |

### 15.3 Fallback Plan

- Every external API call recorded as fixture; **demo runs from fixtures if internet fails**.
- LLM responses cached for the 5 demo complaints — if the cloud LLM is slow, cached responses kick in.
- Local Ollama warmed up as backup LLM.

---

## 16. Authentication & Authorization

Banking-grade auth. Mapped to **OWASP ASVS Level 3** and the **RBI Cyber Security Framework**. Built on **Dex** (open-source OIDC provider) during the hackathon — represents UBI's enterprise AD / Entra ID in the production pitch.

### 16.1 Threat Model (what we're defending against)

| Threat | Mitigation |
|---|---|
| Credential stuffing | MFA mandatory; rate limit 5/min/IP on `/auth/*`; lockout after 5 failures/15 min |
| Token theft | Short-lived access tokens (15 min); HttpOnly + Secure + SameSite=Strict cookies; refresh rotation |
| Session fixation | New session ID on every login; PKCE on OIDC flow |
| CSRF | Double-submit cookie via NextAuth |
| XSS → token exfil | Tokens in HttpOnly cookies (never localStorage); strict CSP blocks inline scripts |
| Privilege escalation | RBAC middleware on every route; ABAC for fine-grained access (OPA) |
| Replay attacks | JWT `jti` claim + Redis blocklist on logout |
| Insider abuse | 4-eyes approval on privileged actions; auth_events table audit |
| Service-to-service spoof | Production: mTLS between services. Dev: shared service token + Kafka ACLs |

### 16.2 Controls Built in Hackathon

| Capability | Implementation |
|---|---|
| OIDC provider | **Dex** in Docker; pitch: "swap to UBI AD/Entra ID via standard OIDC in prod" |
| MFA | TOTP via Dex connector; demo with Google Authenticator |
| Token format | JWT (RS256), 15-min access + 8-hr refresh (rotated on use) |
| Frontend auth | NextAuth.js with OIDC adapter; HttpOnly + Secure + SameSite=Strict cookies |
| Token revocation | Redis-backed JTI blocklist; logout actually logs out |
| Backend validation | Go middleware verifies signature + `iss` + `aud` + `exp` on every request |
| RBAC | 4 roles: `agent`, `supervisor`, `compliance`, `admin` — route-level middleware |
| ABAC | OPA sidecar with one demo rule (compliance reads only `rbi_reportable=true`) |
| CSRF | Double-submit cookie via NextAuth |
| Rate limiting | Go middleware + Redis token bucket — 5/min/IP on auth endpoints |
| Auth audit | Every login/logout/refresh/failed → `auth_events` table |
| Headers | strict CSP, HSTS, X-Frame-Options DENY, X-Content-Type-Options nosniff |
| Input validation | `go-playground/validator` (Go) + `pydantic` (Python) on every endpoint |
| SQL injection | `pgx` prepared statements only — string concat banned by lint rule |
| XSS | React auto-escape + strict CSP |
| 4-eyes approval | Override AI confidence / close-without-reply / edit audit log → supervisor co-sign |
| Secret handling | `.env` in dev (never committed, `.env.example` template only) |

### 16.3 Logging Hygiene (Non-Negotiable)

**Never log:** access tokens, refresh tokens, raw PII (PAN, Aadhaar, full account numbers), passwords, raw message bodies (mask phone numbers & emails).

Structured loggers (`zerolog` Go, `structlog` Python) include a **redaction layer** with regex patterns for PAN/Aadhaar/account numbers. Every log line carries `trace_id`, `user_id` (UUID, not name), `action`, `outcome`.

### 16.4 Production-Only Controls (Slide, Not Built)

- **mTLS between services** with cert rotation via SPIFFE/SPIRE
- **HashiCorp Vault** for secret management
- **WAF** (CloudArmor or ModSecurity) in front of gateway
- **IP allowlists** per environment + per role (admin only from corp network)
- **Session anomaly detection** (impossible travel, new device fingerprint)
- **Annual pen-test** + bug bounty
- **Hardware security module** (HSM) for signing keys

This is honest framing for judges: built X for demo, Y is production-only. Hand-waving "we built everything" loses points.

---

## 17. Compliance & Security

| Concern | How addressed |
|---|---|
| **Data localisation (DPDP Act 2023)** | All services run on-prem in pitch; no data leaves UBI VPC in prod |
| **RBI cloud guidelines (2023)** | Private cloud only; cloud LLM swapped to on-prem Sarvam/Llama at deployment |
| **RB-IOS 2021 compliance** | 30-day SLA tracking; Annexure-A auto-generation; CMS reply on correct channel |
| **PII handling** | Field-level encryption (AES-256) for PAN/Aadhaar; role-based masking in UI |
| **Auditability** | Append-only audit log; SHA-256 hash chain across events; every AI decision recorded with model+prompt+input+output |
| **Authn/Authz** | OIDC via UBI AD; RBAC roles (agent, supervisor, compliance, admin) |
| **Network isolation** | Lives in UBI VPC; outbound egress only to whitelisted channel APIs |
| **AI explainability** | "Why this category?" panel; RAG citations; confidence scores |

---

## 18. Engineering Standards & Optimization

### 18.1 General Discipline (enforced via CI)

| Category | Rule |
|---|---|
| **Linting** | Go: `gofmt` + `golangci-lint`. Python: `ruff` + `mypy --strict`. CI fails on lint errors. |
| **Concurrency** | Go: goroutines + channels, contexts for cancellation/deadlines. Python: FastAPI async + `httpx` async. |
| **DB** | Connection pooling (pgx pool, 25 default). Prepared statements only. Indexes on Day 1. `EXPLAIN ANALYZE` hot queries. |
| **Caching** | Redis layer for: LLM response cache, customer lookups, RAG retrievals, JWT blocklist, ticket aggregates. |
| **Batching** | Embed multiple texts per BGE-M3 call. Batch Kafka consumes in 100-msg windows. |
| **Observability** | Structured logs (`zerolog`/`structlog`). OpenTelemetry traces across Go↔Python. Prometheus metrics with histograms. |
| **Lifecycle** | `/health` (liveness) + `/ready` (readiness) on every service. Graceful shutdown on SIGTERM with 30s drain. |
| **External APIs** | Circuit breakers (`gobreaker` / `pybreaker`). Exponential backoff + jitter. Idempotency keys on all outbound. |
| **LLM cost** | Prompt cache in Redis (SHA-256 of prompt → response). Smaller models for sentiment/lang detection. Token counter to `llm_call_log`. |
| **Errors** | Go: errors as values, wrapped with context. Python: explicit exception types, no bare `except`. Every error logged with `trace_id`. |
| **Testing** | Go: table-driven. Python: pytest + hypothesis. Real Postgres via `testcontainers` (no DB mocks). Contract tests for Kafka + REST. |
| **Dependencies** | Lockfiles committed. CI scans via `govulncheck` + `pip-audit`. Renovate-friendly. |
| **Containers** | Multi-stage Dockerfiles. Distroless base for Go. Non-root user. No secrets baked in. Pre-baked BGE-M3 in AI image layer. |

### 18.2 Hackathon-Priority Optimizations (the 10 that matter)

1. **Redis LLM response cache** — same prompt twice = instant. Critical for retake-friendly demo recording.
2. **Embed batching at startup** — all RBI circular chunks processed in one pass.
3. **Postgres indexes Day 1** — per §10.4. Heatmap query without index will time out in demo.
4. **Async FastAPI for agent loop** — parallel tool calls (txn check + policy retrieval).
5. **Goroutine-per-channel-adapter** — supervised pool, parallel ingestion.
6. **WebSocket fan-out single broadcast goroutine** — not one per client.
7. **Trace IDs across services** — grep one ID, see whole path. Saves demo-day debugging.
8. **Graceful shutdown** — Ctrl+C in demo doesn't corrupt Kafka offsets or Postgres state.
9. **Pre-warmed LLM session** — fire a dummy request at startup so first real request is hot.
10. **`docker-compose up` in <30s** — BGE-M3 model pre-baked into AI image layer.

### 18.3 Anti-Patterns (Banned, enforced via lint or review)

- ❌ Mocking the database in tests (real Postgres via testcontainers)
- ❌ Bare `except:` / catching `Exception` silently
- ❌ Storing secrets in code or committed `.env`
- ❌ `SELECT *` in hot queries
- ❌ Blocking calls in async handlers
- ❌ Returning detailed errors to frontend (info leakage); log internally, return generic message + trace_id
- ❌ Trusting JWT claims without signature verification
- ❌ String-concatenated SQL anywhere
- ❌ Hardcoded URLs / configs — all via env vars
- ❌ Long-lived access tokens (> 15 min)
- ❌ Logging tokens, PII, or raw passwords

---

## 19. Submission Deliverables

1. **Demo video (5–7 min)**
   - 90-sec hero scenario
   - Each must-build feature shown
   - Architecture walkthrough
   - Compliance & USP recap
2. **Pitch deck (12–15 slides)** — see `docs/PitchDeck-Outline.md` (TBD)
3. **Public code repository** with:
   - Clean README + this master plan
   - Single-command setup (`docker-compose up`)
   - Architecture diagrams (this doc)
   - Seed data + demo scripts
   - API documentation (OpenAPI specs)
4. **Architecture document** — this file

---

## 20. Risks & Mitigation

| Risk | Likelihood | Impact | Mitigation |
|---|---|---|---|
| WhatsApp Cloud API webhook flaky in demo | Medium | High | Pre-record real run; have fixture-replay fallback |
| Cloud LLM rate limits during recording | Medium | High | Cache LLM outputs for demo complaints; Ollama as backup |
| LangGraph agent loops or hallucinates a tool call | Medium | Medium | Strict tool schemas; max-iterations cap; fallback to "agent review" path |
| RAG retrieval returns irrelevant circulars | Medium | High | Curate the 30 circulars; hand-test top queries; tune chunk size |
| Identity resolution false-merges two customers | Low | Critical | Conservative thresholds + customer_id ≠ null requirement before merge |
| 4-week timeline slips for 2 devs | Medium | High | W3 gate is the hard cut-off; W4 is polish only |
| Judges question on-prem viability | High | Medium | LLMProvider abstraction slide; Sarvam-1 specs ready |
| Demo internet fails | Low | Critical | Local-only mode pre-tested; fixtures pre-loaded |

---

## 21. Open Questions / Next Steps

### Resolved decisions ✅

- [x] Problem statement understood (PS5)
- [x] Solution name (SAMADHAN)
- [x] 5 USPs locked
- [x] Feature tiers (must / should / roadmap)
- [x] End-to-end flow (with `replies.ready` auto-send Kafka topic)
- [x] Edge cases (multi-channel, surge)
- [x] Architecture style (hexagonal, event-driven)
- [x] **Kafka topic catalog (12 topics, versioned schemas)**
- [x] Tech split (Go + Python + Next.js)
- [x] LLM strategy (Groq dev → on-prem prod via `LLMProvider` abstraction)
- [x] Mock strategy (real where free, mock UBI internals)
- [x] **WhatsApp = Meta Cloud API (official, free, 5 pre-verified test recipients)**
- [x] **Data model: 27 tables across 5 domains (25 entities + 2 RAG chunk tables); ER diagrams + indexes locked**
- [x] **Auth: Dex + OIDC + MFA + JWT + RBAC + OPA, banking-grade controls listed**
- [x] **Engineering standards + 10 hackathon-priority optimisations defined**
- [x] **Anti-patterns list (banned via lint/review)**
- [x] Modularity (PS3/4/6 only; rest dropped)
- [x] Team split (2 devs: Platform + Intelligence)
- [x] 4-week timeline + Day 1 spikes + dependency notes
- [x] Submission format (video + slides + repo)
- [x] Repo: GitHub private, judges invited
- [x] Demo hosting: local laptop + ngrok

### Settled before W1 ✅

- [x] **Hackathon deadline:** 4 weeks (matches plan, no compression needed)
- [x] **Cloud LLM provider:** Groq (Llama-3.1-70B-versatile) — free tier, fast inference
- [x] **Demo hosting:** Local laptop + ngrok tunnels (zero cloud cost)
- [x] **Repo hosting:** GitHub private repo, judges invited as collaborators

### Still deferrable (settle during W1 setup)

- [ ] WhatsApp Business sandbox account ownership — picked when we register the test number
- [ ] Gmail test account credentials — shared 1Password/Bitwarden vault between devs

### Next concrete action

Once the above 5 micro-decisions are made → scaffold the repository:

```
samadhan/
├── docker-compose.yml
├── README.md
├── docs/
│   └── SAMADHAN-Master-Plan.md       ← this file
├── backend/
│   ├── cmd/
│   │   ├── gateway/
│   │   ├── ingestion-whatsapp/
│   │   ├── ingestion-email/
│   │   ├── identity-svc/
│   │   ├── ticket-svc/
│   │   ├── sla-engine/
│   │   ├── notification-dispatcher/
│   │   └── audit-svc/
│   ├── internal/
│   │   ├── canonical/      # canonical event schema
│   │   ├── db/             # pgx helpers
│   │   ├── kafka/
│   │   └── audit/
│   └── go.mod
├── ai-service/
│   ├── app/
│   │   ├── triage/
│   │   ├── embeddings/
│   │   ├── rag/
│   │   ├── agent/          # LangGraph
│   │   └── llm/            # provider abstraction
│   ├── pyproject.toml
│   └── README.md
├── frontend/
│   └── (Next.js 14 app)
├── mocks/
│   ├── finacle/
│   ├── npci/
│   ├── crm/
│   └── rbi-cms/
├── seed/
│   ├── customers.sql
│   ├── transactions.sql
│   ├── rbi_circulars/      # 30 PDFs
│   └── demo_complaints.json
└── ops/
    ├── kafka-topics.sh
    └── ngrok-tunnel.sh
```

---

**Document status:** Complete. Aligned with all planning decisions + patches from re-analysis review as of 2026-05-17.
**Author:** SAMADHAN team
**Next document:** `contracts/` folder (Kafka schemas + OpenAPI specs + Postgres DDL) — the single highest-leverage starting artifact before service scaffolding.
**Followed by:** `PitchDeck-Outline.md` (drafted in W3 polish phase)
