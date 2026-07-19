# SAMADHAN — Architecture, Explained From Scratch

> **Who this is for:** anyone who wants to *understand* SAMADHAN — not look up a rule, but build a mental model of why every piece exists, where it sits, and how a single complaint flows through the whole machine.
>
> **How to read it:** top to bottom, once. Each section assumes the one before it. Diagrams are [Mermaid](https://mermaid.js) and render on GitHub / VS Code / most Markdown viewers.
>
> **Honesty note:** this doc describes what is *actually wired up in the code*, and explicitly flags the bits that are pitched-but-not-built. Where the older docs (`CLAUDE.md`, the Master Plan) name a component that isn't in the running stack, I say so. The companion docs stay authoritative for their niches: [Master-Plan](SAMADHAN-Master-Plan.md) (business case), [Operations-Spec](SAMADHAN-Operations-Spec.md) (exact runtime rules), [Known-Gaps](SAMADHAN-Known-Gaps.md) (the real-vs-mock audit).

---

## Table of contents

1. [The 30-second version](#1-the-30-second-version)
2. [The problem (why this exists at all)](#2-the-problem-why-this-exists-at-all)
3. [The big picture (one diagram, five layers)](#3-the-big-picture-one-diagram-five-layers)
4. [The core mental model: an assembly line](#4-the-core-mental-model-an-assembly-line)
5. [Why an event bus? (Kafka, and why not just call each other)](#5-why-an-event-bus-kafka-and-why-not-just-call-each-other)
6. [Layer by layer — what / where / why / how](#6-layer-by-layer--what--where--why--how)
7. [The seven (well, eight) datastores — why so many?](#7-the-datastores--why-so-many)
8. [The data model — the tables that matter](#8-the-data-model--the-tables-that-matter)
9. [The brain: triage, RAG, and the LangGraph agent](#9-the-brain-triage-rag-and-the-langgraph-agent)
10. [The four rules that make it banking-grade](#10-the-four-rules-that-make-it-banking-grade)
11. [Worked examples (follow real complaints through)](#11-worked-examples)
12. [What's real vs. what's a mock](#12-whats-real-vs-whats-a-mock)
13. [Tech-choice cheat sheet (the "why this, not that")](#13-tech-choice-cheat-sheet)

---

## 1. The 30-second version

**SAMADHAN is a complaint-resolution assembly line for a bank.**

A customer complains on *any* channel (WhatsApp, email, the RBI portal, a branch walk-in…). The system:

1. **Catches** the message and gives it a fingerprint so the same message is never processed twice.
2. **Figures out who the customer is** and **whether this is the same complaint they already filed elsewhere** (so three messages about one problem become *one* ticket, not three).
3. **Classifies** it (what kind of problem, how serious, is it RBI-reportable).
4. Lets an **AI agent investigate** it — the agent actually *calls tools* (check this transaction, look up the relevant RBI rule) rather than just guessing.
5. **Drafts a reply in the customer's language, grounded in real RBI circulars** (so the answer is legally defensible).
6. **Auto-sends it only if the AI is confident AND the case is safe to automate** — otherwise a human reviews it first.
7. Records **every step in a tamper-evident audit log**, and can produce the **RBI Ombudsman compliance PDF** in one click.

Everything between steps is glued together by **events on a message bus**, so the stages don't call each other directly — they react to things that happened. That's the whole architecture in one breath. The rest of this doc is *why* each choice was made.

---

## 2. The problem (why this exists at all)

You can't appreciate the architecture until you feel the pain it removes.

A bank like Union Bank of India serves 120M+ customers. When one customer is angry — say their ₹25,000 UPI payment got debited but never reached the shopkeeper — they don't politely pick one channel. They blast **WhatsApp, email, *and* the RBI complaints portal** all at once.

**In a normal helpdesk, that becomes three separate tickets:**

```mermaid
flowchart LR
    C["😠 One angry customer<br/>one real problem"]
    C --> W["WhatsApp ticket #1<br/>⏱ 30-day clock"]
    C --> E["Email ticket #2<br/>⏱ 30-day clock"]
    C --> R["RBI portal ticket #3<br/>⏱ 30-day clock"]
    W --> A1["Agent A investigates"]
    E --> A2["Agent B investigates"]
    R --> A3["Agent C investigates"]
    A1 & A2 & A3 --> X["💸 3× the work<br/>3 SLA clocks<br/>3 different answers"]
```

Why this is *expensive*, not just annoying:

- **RBI's Integrated Ombudsman Scheme (RB-IOS 2021)** gives the bank a hard 30-day clock per complaint. Three tickets = three clocks ticking, three chances to breach and get penalised.
- **Three agents** redo the same investigation. Turnaround balloons.
- **Compliance** must file monthly regulatory returns and, when a customer escalates, produce a formal "Annexure-A" reply in RBI's exact format. Today that's ~20 person-days/month of manual drafting.
- **Language:** the bank serves 22 languages; manual replies are slow and English-only.

So the **two hardest, most valuable problems** SAMADHAN sets out to solve are:

> **(1) Unification** — collapse "one customer, one problem, many channels" into a single ticket with a single clock.
> **(2) Grounded automation** — draft a *correct, citation-backed* reply automatically, but only auto-send when it's genuinely safe.

Keep those two goals in mind. Almost every architectural decision traces back to one of them.

---

## 3. The big picture (one diagram, five layers)

Here is the entire system in five horizontal layers. Read it top (customer) to bottom (storage). Don't memorise it — just get the shape. We'll zoom into each box afterward.

```mermaid
flowchart TB
    subgraph L1["① CHANNELS — where complaints come from"]
        WA["WhatsApp"]; EM["Email"]; TW["Twitter/X"]; TG["Telegram"]; RBI["RBI CMS portal"]; BR["Branch walk-in"]
    end

    subgraph L2["② INGESTION — Go adapters, one per channel"]
        IW["ingestion-whatsapp"]; IE["ingestion-email"]; IT["ingestion-twitter"]; ITG["ingestion-telegram"]; IR["ingestion-rbi-cms"]; IB["ingestion-branch"]
    end

    BUS{{"③ KAFKA event bus — the spine<br/>(complaints.raw → … → replies.sent)"}}

    subgraph L3["④ PIPELINE — the assembly line"]
        ID["identity-svc<br/>(who is this?)"]
        AI["ai-service (Python)<br/>triage · dedup · agent · drafter"]
        TS["ticket-svc<br/>(create / merge / resolve ticket)"]
        ND["notification-dispatcher<br/>(send the reply)"]
    end

    subgraph L4["⑤ ALWAYS-ON HELPERS"]
        SLA["scheduler<br/>(SLA clocks)"]
        CL["cluster-detector<br/>(surge incidents)"]
        OPS["ops-actioner<br/>(chargeback/card-block mock)"]
        RJ["redaction-job<br/>(DPDP erasure)"]
    end

    subgraph L5["DATA — the memory"]
        PG[("Postgres<br/>system of record")]
        QD[("Qdrant<br/>vectors / RAG")]
        RD[("Redis<br/>cache + rate limits")]
        MN[("MinIO<br/>files + PDFs")]
    end

    GW["🚪 gateway (Go, JWT+RBAC)"]
    FE["🖥 frontend (Next.js)<br/>agent · supervisor · compliance · admin"]

    L1 --> L2 --> BUS
    BUS <--> ID & AI & TS & ND
    BUS <--> CL & OPS
    L3 --- L5
    SLA & CL & RJ --- PG
    AI --- QD
    FE --> GW --> PG
    GW --> AI
    ND --> L1
```

**The five layers, in one line each:**

| Layer | What it is | Language |
|---|---|---|
| ① **Channels** | The outside world — wherever a customer can complain | (external APIs) |
| ② **Ingestion** | One small Go adapter per channel that normalises the message | Go |
| ③ **Kafka bus** | The spine; every stage publishes/consumes events here | — |
| ④ **Pipeline** | The actual processing: identify → classify → resolve → send | Go + Python |
| ⑤ **Helpers + Data + UI** | Background timers, the 4 datastores, the dashboard | Go / Next.js |

> **Reality check on the diagram:** the older docs also mention a standalone *dedup-svc*, a *routing-engine*, an *audit-svc*, plus **Neo4j** and **ClickHouse**. In the code as it stands, **none of those four extra services exist as separate processes** and **Neo4j / ClickHouse are not in the running stack**. Dedup lives inside the AI service's triage worker; audit is a *shared library* every service calls; analytics runs as SQL on Postgres. I'll point this out again where it matters — it's a good example of "the slide deck ran ahead of the build," which is normal and fine to know.

---

## 4. The core mental model: an assembly line

Forget the services for a second. Conceptually, a complaint moves through **eight stations**, exactly like a factory line. This is the single most important picture in the whole doc.

```mermaid
flowchart LR
    A["1️⃣ INGEST<br/>fingerprint &amp;<br/>normalise"]
    B["2️⃣ IDENTIFY<br/>who is this<br/>customer?"]
    C["3️⃣ DEDUP<br/>same problem<br/>already open?"]
    D["4️⃣ TRIAGE<br/>what / how bad /<br/>reportable?"]
    E["5️⃣ ROUTE<br/>which class &amp;<br/>queue?"]
    F["6️⃣ RESOLVE<br/>AI agent<br/>investigates"]
    G["7️⃣ DISPATCH<br/>auto-send OR<br/>human review"]
    H["8️⃣ CLOSE<br/>resolve · reopen ·<br/>feedback"]
    A --> B --> C --> D --> E --> F --> G --> H
```

Each station has exactly one job and a clear question to answer:

| # | Station | The question it answers | Key rule |
|---|---|---|---|
| 1 | **Ingest** | "Have I seen this exact message before?" | Fingerprint = `sha256(channel + message-id)`; duplicates become no-ops |
| 2 | **Identify** | "Which customer is this?" | Resolve phone/email/VPA → CIF; make a *stub* customer if unknown |
| 3 | **Dedup** | "Is this the same issue they already raised?" | 14-day window, OPEN tickets only, cosine similarity of *intent* |
| 4 | **Triage** | "What kind of problem, how serious, RBI-reportable?" | LLM *proposes*, deterministic rules *decide* |
| 5 | **Route** | "Auto-handle, ops-action, or human-only?" | Every category is **Class A / B / C** |
| 6 | **Resolve** | "What's the actual answer?" | LangGraph agent calls tools + RAG, produces a draft + confidence |
| 7 | **Dispatch** | "Safe to send automatically?" | 4-condition AND-gate, else → human queue (HITL) |
| 8 | **Close** | "Are we done? Did they come back?" | Auto-close after 7 days; reopen rules by time window |

> ⚠️ **Conceptual order vs. code order.** The Operations-Spec teaches the line as `dedup → triage` (decide it's a duplicate, *then* classify). In the **actual code**, the order is flipped for engineering convenience: the AI service classifies first and runs the dedup rules in the *same* triage worker, and `ticket-svc` always creates a ticket row and then merges retroactively if dedup says so. The *observable behaviour* is the same; only the internal sequencing differs. (See [Known-Gaps §3.1](SAMADHAN-Known-Gaps.md).) For learning the system, the 8-station model above is the right mental picture.

---

## 5. Why an event bus? (Kafka, and why not just call each other)

This is the decision that shapes everything else, so it gets its own section.

**The naive design:** ingestion calls identity, which calls dedup, which calls triage, which calls the agent… a chain of direct HTTP/RPC calls.

```mermaid
flowchart LR
    I["ingest"] -->|"HTTP"| Id["identify"] -->|"HTTP"| T["triage"] -->|"HTTP"| Ag["agent"] -->|"HTTP"| Di["dispatch"]
    style I fill:#fdd
```

**Why that's bad here:**

- If the agent (an LLM call) is slow or down, the whole chain blocks back to the customer's WhatsApp webhook — which has a hard timeout.
- A spike of 50 complaints in 10 seconds (a real "surge" scenario) would hammer every service synchronously.
- You can't *replay* what happened for an audit — the calls are gone once they return.
- Adding a new consumer (say, an analytics sink) means editing the caller.

**The chosen design — publish/subscribe over Kafka:**

```mermaid
flowchart LR
    subgraph P["Producers"]
        I["ingestion-*"]; Id["identity-svc"]; AI["ai-service"]; TS["ticket-svc"]
    end
    BUS{{"Kafka topics<br/>complaints.raw · identified · classified ·<br/>triaged · replies.ready · replies.sent · …"}}
    subgraph Co["Consumers"]
        Id2["identity-svc"]; AI2["ai-service"]; TS2["ticket-svc"]; ND["dispatcher"]; CL["cluster-detector"]
    end
    P --> BUS --> Co
```

Each stage **publishes a fact** ("a raw complaint arrived", "this ticket was classified") and **subscribes to the facts it cares about**. Nobody calls anybody. This buys, for free, the four properties a bank actually needs:

| Property | How the bus gives it |
|---|---|
| **Decoupling** | A slow LLM never blocks the WhatsApp webhook — the webhook just publishes and returns. |
| **Resilience** | If a consumer crashes, Kafka **redelivers** the event when it restarts. No lost complaints. |
| **Replay / audit** | Events are a durable log; you can re-derive state or trace exactly what happened. |
| **Extensibility** | A new feature just subscribes to an existing topic. Zero changes to producers. |

**The envelope.** Every event is wrapped in one standard shape (`contracts/kafka/_common.schema.json`) carrying `event_id`, `event_type`, `trace_id`, `correlation_id`, `produced_by`, and the `payload`. The `trace_id` is the golden thread — it's stamped on every log line, every event, every HTTP response, so you can follow one complaint across all 15 services. (This is rule #5 in `CLAUDE.md`: *trace IDs everywhere*.)

**Idempotency** is the safety net that makes "redeliver on crash" safe. Because Kafka may deliver an event more than once, every stage that *does something external* keys its work on a unique fingerprint:
- Ingest: `complaints_raw_dedup(dedup_key)` — re-delivered webhook = no-op.
- Dispatch: `outbound_messages(idempotency_key = sha256(ticket || draft || channel))` — the same reply is never sent twice.

> **The event flow, concretely.** The ~18 topics chain like this:
> `complaints.raw` → **identity-svc** → `complaints.identified` → *(unify/embed)* → `complaints.unified` → **ai-service triage** → `complaints.classified` → **ticket-svc** (materialises the real ticket) → `complaints.triaged` → **ai-service agent + drafter** → `replies.ready` → **dispatcher** → `replies.sent`. Side-channels: `ops.action.requested/completed` (Class B actions), `incidents.detected` (surges), `agent.completed`, `audit.events`, `auth.events`.

---

## 6. Layer by layer — what / where / why / how

Now we zoom into each box. For every component: **what** it does, **where** it lives, **why** it exists, **how** it works.

### 6.1 Channels & ingestion (Go)

**What:** one tiny Go service per channel that turns a channel-specific message into the canonical `complaints.raw` event.

| Service | Port | Channel quirk it handles |
|---|---|---|
| `ingestion-whatsapp` | 8081 | Meta Cloud API webhook; **HMAC signature** verification; attachments → MinIO |
| `ingestion-email` | 8082 | SendGrid/Postmark webhook *or* IMAP polling; dedup on MIME `Message-Id` |
| `ingestion-rbi-cms` | 8083 | Two-way relay with the RBI portal (also sends the Annexure-A back) |
| `ingestion-branch` | 8085 | Trusted staff intake from the dashboard walk-in form |
| `ingestion-twitter` | 8086 | Account Activity API; CRC handshake for DMs |
| `ingestion-telegram` | — | Long-polls the Bot API (needs no public URL — handy for demos) |

**Why one service per channel, instead of one big "ingest" service?** Because each channel's API is a special snowflake (HMAC here, CRC handshake there, IMAP polling elsewhere). Isolating each one means **adding a 7th channel never risks breaking the other six**, and a flaky Twitter API can't take down email. This is the [Ladder rung "does this need to exist"](../CLAUDE.md) applied in reverse: the *variation* is real, so the separation earns its keep.

**How (the shared `internal/ingest` library does the heavy lifting):** every adapter, regardless of channel, runs the same four guards before publishing:
1. **Idempotency** — `sha256(channel + external_id)`; if seen, drop to `complaints_shadow` and stop.
2. **Spam cap** — 10 events / 5 min / sender (Redis token bucket); excess → shadow.
3. **Auto-reply detection** — `Auto-Submitted: auto-replied` headers / "out of office" bodies → shadow.
4. **Attachment policy** — ≤10 MB, whitelist `[pdf,jpg,png,mp3,mp4]`, **ClamAV virus scan**, store clean files in MinIO.

Only a clean, first-seen, human message becomes a `complaints.raw` event. Everything dropped is *shadow-logged* (not deleted) for forensics and tuning.

### 6.2 The gateway (Go, port 8080)

**What:** the single front door for the dashboard. The frontend never talks to internal services directly — only to the gateway.

**Why:** one place to enforce **authentication (validate the JWT from Dex), authorization (RBAC by role), and audit**. Internal services can then trust their inputs. It's the security boundary.

**How:** validates the OIDC JWT (signature/audience/expiry), looks up the user's roles **from the database, not from the token** (so a stolen/forged token can't grant itself `admin`), then proxies to the right internal service or runs the SQL query.

### 6.3 identity-svc (Go)

**What:** answers "who is this?" Consumes `complaints.raw`, resolves the sender to a customer, emits `complaints.identified`.

**Why it's not trivial:** the same human has a phone, an email, maybe a UPI VPA, and may or may not be a bank customer at all (e.g. fraud at a UBI ATM by a non-customer). Getting this wrong means either splitting one person into many records or merging two people into one.

**How:**
1. Exact match on `identities(type, value)` (e.g. `("phone","+9198…")`).
2. (Mock) CRM lookup.
3. If still unknown → create a **stub customer** (`is_stub=true, cif=null`) so the complaint isn't lost.

It also stamps an **assurance tier** on the contact — `ANONYMOUS` / `STUB` / `VERIFIED` — which later gates auto-send. The clever bit: `identities(type, value)` is **unique per-customer, not globally**, so one shared phone number can legitimately front multiple CIFs (a real banking situation), and a race between two concurrent inserts resolves cleanly via `ON CONFLICT`.

> **Where's Neo4j?** The Master Plan pitched an "identity graph" in Neo4j. In the running code, identity is plain Postgres rows in the `identities` table — which is plenty for the relationships this system actually needs. Neo4j is **not** in `docker-compose.yml`. Good to know before you go looking for it.

### 6.4 ai-service (Python / FastAPI, port 8000) — the brain

This one service wears several hats. It exposes a **REST API** (for the dashboard to trigger things on demand) *and* runs **Kafka worker loops** (for the automatic pipeline).

```mermaid
flowchart TB
    subgraph AISVC["ai-service (one Python process)"]
        direction TB
        subgraph API["REST routers (on-demand, called by gateway)"]
            R1["/v1/triage"]; R2["/v1/embed"]; R3["/v1/rag/search"]; R4["/v1/agent/run"]; R5["/v1/draft"]; R6["/v1/annexure"]
        end
        subgraph WK["Kafka workers (automatic pipeline)"]
            W1["triage_worker<br/>classify + dedup"]
            W2["agent_worker<br/>LangGraph investigation"]
            W3["drafter_worker<br/>assemble + translate + confidence"]
            W4["indexer_worker<br/>push vectors to Qdrant"]
        end
    end
    W1 -->|"complaints.classified"| K{{Kafka}}
    W2 -->|"agent.completed"| K
    W3 -->|"replies.ready"| K
```

We dig into the brain in [§9](#9-the-brain-triage-rag-and-the-langgraph-agent). For now: **triage classifies, the agent investigates, the drafter writes the reply, the indexer feeds the vector DB.**

**Why Python here (and Go everywhere else)?** The LLM/ML ecosystem — LangGraph, LangChain, embedding models, the provider SDKs — lives in Python. The I/O-heavy plumbing (webhooks, CRUD, dispatch) is in Go because goroutines handle thousands of concurrent connections cheaply and the type system catches bugs at compile time. **Right tool per job**: Go for concurrency-heavy glue, Python for AI.

### 6.5 ticket-svc (Go)

**What:** the system of record for tickets. Consumes `complaints.classified`, **materialises the canonical ticket** in Postgres, applies merge/dedup outcomes, and on the way out resolves the ticket when the reply is sent.

**Why separate from the AI service:** ticket *state* (open/assigned/escalated/resolved, SLA fields, merges) is transactional banking data that must be correct and durable — that's a Go + Postgres job, kept well away from the probabilistic AI code.

**How it handles Class B:** when triage says "this needs a real-world action" (a chargeback, a card block), ticket-svc emits `ops.action.requested` and waits for `ops.action.completed` before moving the ticket forward. **The AI never moves money** — it only *requests* an action that a (mocked) downstream system performs.

### 6.6 notification-dispatcher (Go, port 8084)

**What:** the **only** writer of outbound messages. Two ways in:
- **Kafka** (`replies.ready` with `auto_send=true`) → the automatic path.
- **HTTP** (`POST /v1/internal/dispatch`, called by the gateway) → the human-in-the-loop path, after an agent clicks "send".

**Why a single dispatcher with one writer:** so the idempotency guarantee ("never send the same reply twice") lives in exactly one place — `outbound_messages.idempotency_key`. It also owns the **reply-channel matrix**: a WhatsApp complaint gets answered on WhatsApp, an RBI-CMS complaint gets the Annexure-A back on the portal, etc.

**How:** picks the transport (Meta Graph API / Telegram / SMTP / RBI CMS / letter), sends, records the `external_message_id`, and emits `replies.sent`.

### 6.7 The always-on helpers (Go)

These aren't in the request path — they're background loops.

| Service | What it watches | Why it exists |
|---|---|---|
| **scheduler** | The SLA clock on every open ticket | RB-IOS 30-day compliance. Computes deadlines in **business hours** (skips weekends/holidays via `bizcal` + `business_holidays`), warns at 75%, breaches at 100%, and **pauses only when the *customer* is the blocker** (never on internal handoffs). |
| **cluster-detector** | Recent tickets, grouped by `(city, category)` | Spots a **surge** ("50 UPI failures in Pune in 10 min") and creates an `incident` so 50 customers are handled as one root cause, not 50 unrelated tickets. |
| **ops-actioner** | `ops.action.requested` | The **mock** downstream bank systems. Sleeps, then publishes a synthetic `ops.action.completed`. In production this is swapped for the real Finacle/NPCI connector — *no other code changes*. |
| **redaction-job** | (run on demand) | DPDP Act erasure. Wipes a customer's PII, hard-deletes identities, and writes tamper-evident **tombstones** to `redaction_log` so you can prove *what* was erased without keeping the data. |

### 6.8 frontend (Next.js 14)

**What:** the dashboard, with role-gated screens.

| Role | Sees | Key screens |
|---|---|---|
| **agent** | Their work queue | `/tickets`, `/tickets/[id]` (the resolution workspace), `/walk-in` |
| **supervisor** | Queues, reassignment, reports | `/dashboard`, `/queues`, `/reports`, `/incidents`, `/heatmap`, `/trends` |
| **compliance** | Regulatory tools | `/compliance/erasure`, `/compliance/io-reviews`, `/compliance/audit` |
| **admin** | Everything + demo setup | `/customers`, `/mock` |

**How auth works:** NextAuth → Dex (OIDC SSO) → JWT in the session → every protected page checks the session and asks the gateway "who am I and what are my roles?" Nav items and pages hide based on those roles, **mirroring the backend gates exactly** (the UI never relies on hiding alone — the gateway re-checks).

---

## 7. The datastores — why so many?

Eight infra containers, four of them datastores you'll touch constantly. The rule: **each store does the one thing it's best at.** Using Postgres for everything would be simpler to *spell*, but slow and awkward for vectors, caching, and files.

```mermaid
flowchart LR
    subgraph Stores
        PG[("🐘 Postgres 16")]
        QD[("🧭 Qdrant")]
        RD[("⚡ Redis")]
        MN[("🗄 MinIO")]
    end
    PG --- PGu["tickets, customers, audit log,<br/>SLA, drafts — the truth"]
    QD --- QDu["1024-dim embeddings —<br/>'find similar' &amp; RAG search"]
    RD --- RDu["cache + spam rate-limit<br/>token buckets"]
    MN --- MNu["attachments + Annexure-A PDFs<br/>(S3-compatible blobs)"]
```

| Store | Holds | **Why this and not Postgres?** |
|---|---|---|
| **Postgres 16** | The system of record: tickets, customers, identities, audit log, SLA state, drafts, everything transactional. | ACID guarantees on banking state are non-negotiable. Relational model fits the domain. JSON columns cover the semi-structured bits. |
| **Qdrant** (vector DB) | 1024-dim embeddings of complaint *intent* and of RBI circular chunks. | "Find the most *similar* past complaint / most *relevant* regulation" is a nearest-neighbour search in vector space. A SQL `WHERE` can't do semantic similarity; Qdrant's HNSW index does it in milliseconds. On-prem & open-source (matters for the data-residency story). |
| **Redis** | LLM/lookup cache; the spam-cap token buckets; session bits. | In-memory = microsecond reads. You don't want a disk round-trip on a rate-limit check that runs on *every* inbound message. |
| **MinIO** | Attachments (letter scans, screenshots, audio) and generated Annexure-A PDFs. | Big binary blobs don't belong in a relational DB. MinIO is S3-compatible, so the same code works against AWS S3 in prod — zero rewrite. |

The other four infra containers are supporting cast: **Kafka** (the bus, §5), **ClamAV** (virus-scans attachments), **Dex** (the OIDC identity provider — the JWT issuer), and **Mailpit** (a fake SMTP inbox so demo emails go *somewhere* visible instead of the real internet).

> **Not in the stack (despite the docs):** **ClickHouse** (pitched for analytics) and **Neo4j** (pitched for the identity graph) are *named in the Master Plan and `CLAUDE.md` header but are not in `docker-compose.yml`.* Analytics/heatmaps/trends run as plain **SQL aggregations on Postgres** — which is real and works. If you were told "we use Neo4j and ClickHouse," now you know the honest version.

---

## 8. The data model — the tables that matter

There are ~27 tables. You don't need all of them; you need the spine. Here's how they relate, grouped by what they're for.

```mermaid
erDiagram
    CUSTOMERS ||--o{ IDENTITIES : "has handles"
    CUSTOMERS ||--o{ CONVERSATIONS : "talks via"
    CONVERSATIONS ||--o{ TICKETS : "raises"
    TICKETS ||--o{ CHANNEL_TOUCHES : "accumulates messages"
    TICKETS ||--|| TRIAGE : "classified by"
    TICKETS ||--o{ AGENT_RUNS : "investigated by"
    TICKETS ||--o{ DRAFT_REPLIES : "answered by"
    DRAFT_REPLIES ||--o{ CITATIONS : "grounded in"
    TICKETS ||--o{ OPS_ACTIONS : "may trigger"
    TICKETS ||--o{ OUTBOUND_MESSAGES : "sent as"
    INCIDENTS ||--o{ TICKETS : "clusters"
    TICKETS ||--o{ AUDIT_EVENTS : "every change logged"
```

**The ones to actually understand:**

| Table | Its job | The "aha" detail |
|---|---|---|
| `customers` | The person. | A `is_stub` flag for people we inferred but haven't verified; `tier` (STANDARD/WEALTH/VIP) drives routing. |
| `identities` | A customer's handles (phone, email, VPA…). | Unique *per customer*, not globally → one phone can front several CIFs. |
| `conversations` | A per-channel chat session. | Holds the **assurance tier** (ANONYMOUS/STUB/VERIFIED) that gates auto-send. |
| `tickets` | The canonical complaint. | Carries dedup links (`parent_ticket_id`, `related_ticket_id`, `secondary_intents`), SLA fields, `incident_id`. Soft-deleted, never hard-deleted. |
| `channel_touches` | Every inbound/outbound message on a conversation. | This is what makes "3 channels, 1 ticket" visible — three touches, one ticket. |
| `triage` | The AI's classification (1:1 with ticket). | Stores `provider`/`model_name`/`prompt_version` so you can audit *which* model decided. |
| `agent_runs` | One row per LangGraph investigation. | Stores the full step-by-step `trace` — what tools it called and what they returned. |
| `draft_replies` + `citations` | The drafted answer + its RBI citations. | `auto_send` boolean + `confidence`; `review` JSON for the supervisor verdict. |
| `ops_actions` | Real-world actions (chargeback, card-block). | Lifecycle `requested → authorised → in_progress → completed`. AI requests; humans/systems execute. |
| `outbound_messages` | The send log. | `idempotency_key` = the "never send twice" guarantee. |
| `audit_events` | Append-only, **hash-chained** log of everything. | `this_hash = sha256(prev_hash ‖ event)`. A `BEFORE UPDATE/DELETE` trigger *rejects* mutation at the DB level. Tamper-evident by construction. |

The remaining tables fill in compliance (`annexure_a_reports`, `rbi_cms_submissions`, `internal_ombudsman_reviews`, `redaction_log`), knowledge (`rbi_circulars` + `*_chunks`, `internal_sops`), governance (`four_eyes_requests`, `escalations`, `sla_events`), and demo mocks (`mock_transactions`, `mock_accounts`).

---

## 9. The brain: triage, RAG, and the LangGraph agent

This is the AI heart. Three ideas, in order.

### 9.1 Triage — "the model proposes, the rules decide"

A pure-LLM classifier is dangerous in banking: prompt it with "this is an URGENT RBI FRAUD" and it'll happily mark a trivial query as a P0 regulatory fraud. So triage is **two-phase**:

```mermaid
flowchart LR
    T["complaint text"] --> LLM["① LLM proposes<br/>intent, sentiment,<br/>severity *hint*, language"]
    LLM --> RULES["② Deterministic rules decide<br/>class A/B/C, final severity,<br/>RBI-reportable"]
    RULES --> OUT["triage row"]
    KW["keywords like<br/>'fraud','RBI','Ombudsman'"] -.->|"raise the severity *floor*,<br/>never bypass the rules"| RULES
```

- **Phase 1 (LLM):** reads the text, suggests category, sentiment, a severity *hint*, detected language.
- **Phase 2 (rules):** the *deterministic* code maps category → **resolution class**, computes final severity from objective signals (₹ amount × VIP tier × fraud flag × regulator flag), and decides RBI-reportable.

The key safety property: **keywords can only raise the severity floor, never decide the outcome.** An attacker stuffing "RBI Ombudsman court" into a balance query gets a higher floor — not an automatic escalation that bypasses classification.

### 9.2 RAG — why replies cite real RBI circulars

A bank cannot send "the AI thinks you're probably entitled to a refund." It must say "per **RBI Master Direction on Digital Payments, Para 7.2**, …" That's **RAG (Retrieval-Augmented Generation)**:

```mermaid
flowchart LR
    Q["query<br/>('UPI failed at beneficiary')"] --> EMB["embed →<br/>1024-dim vector<br/>(multilingual-e5-large)"]
    EMB --> QD[("Qdrant<br/>rbi_circular_chunks")]
    QD --> TOP["top-k passages<br/>+ paragraph_ref<br/>+ relevance score"]
    TOP --> DRAFT["drafter slots the<br/>exact passage into<br/>the reply + citation"]
```

At startup the indexer chops RBI circulars and UBI SOPs into chunks, embeds each, and stores them in Qdrant. At draft time the system embeds the query, finds the closest chunks, and **the drafted reply quotes the actual paragraph** with a `citation` row linking back to it. Compliance-defensible by construction, not by hope.

> The embedding model is `intfloat/multilingual-e5-large` (1024-dim, multilingual). The docs sometimes say "BGE-M3" — same dimensionality, the code uses e5. Minor, but now you won't be confused.

### 9.3 The LangGraph agent — "agentic, not generative"

The headline USP. A normal chatbot *generates text*. This agent **acts** — it calls tools to gather facts before answering. It's a small state graph:

```mermaid
flowchart TB
    START(["complaint + context"]) --> AGENT
    AGENT["🧠 agent node (LLM)<br/>decides which tools to call"]
    AGENT -->|"wants tools"| TOOLS["🔧 tools node (runs in parallel)"]
    TOOLS --> AGENT
    AGENT -->|"no more tool calls"| END(["JSON: summary,<br/>next_steps, promised_actions,<br/>confidence 0–1"])

    subgraph TS["the three tools"]
        direction LR
        T1["check_transaction(rrn)<br/>→ status, amount, beneficiary"]
        T2["fetch_customer(cif)<br/>→ tier, language, history"]
        T3["retrieve_policy(query)<br/>→ RBI citations (RAG)"]
    end
    TOOLS -.-> TS
```

**How it runs (`ai-service/app/agent/graph.py`):**
- The `agent` node (an LLM — Groq / Gemini / Ollama) is told to emit *all relevant tool calls up front, in parallel* (no slow sequential chaining).
- The `tools` node executes them against **real Postgres** (`mock_transactions`, `customers`) and **real Qdrant** (RAG), and feeds results back.
- The loop is **hard-capped at 4 tool calls** so a confused model can't spin forever.
- It ends by emitting structured JSON: a summary, next steps, any promised actions (with deadlines), and a **confidence score 0–1**.
- The entire run — every step, every tool result — is persisted to `agent_runs.trace` for audit.

Then the **drafter** takes the agent's findings, assembles a templated reply (salutation → acknowledgement → RAG-grounded body → facts → promise → citation → channel-appropriate close), **translates it to the customer's language**, runs a critic for a confidence number, and decides `auto_send`.

> **Is the AI real?** Yes — real LangGraph, real tool calls against real Postgres/Qdrant, real LLM calls. **But** the default `LLM_PROVIDER` is `stub` (deterministic canned JSON). To see the real brain you set `LLM_PROVIDER=groq` (or `gemini`/`ollama-local`) and a key in `.env`. (See [Known-Gaps](SAMADHAN-Known-Gaps.md) — this is the #1 pre-demo step.)

---

## 10. The four rules that make it banking-grade

The architecture is plumbing; *these rules* are what make it trustworthy enough for a regulated bank. Each one exists to answer a skeptical question.

### 10.1 Dedup precedence — "same problem, one ticket"

Answers goal #1 (unification). When a new message arrives for a known customer, walk the rules **in order, first match wins** — searching only **OPEN tickets, same customer, last 14 days**:

```mermaid
flowchart TB
    M["new message"] --> R1{"contains a ticket no.<br/>e.g. SAM-2026-000123?"}
    R1 -->|yes| TOUCH1["→ attach to that ticket"]
    R1 -->|no| R2{"same channel thread<br/>within 14 days?"}
    R2 -->|yes| TOUCH2["→ attach (touch)"]
    R2 -->|no| R3{"intent cosine ≥ 0.85?"}
    R3 -->|yes| TOUCH3["→ attach to existing ticket"]
    R3 -->|no| R4{"0.55–0.85 cosine?"}
    R4 -->|"same category"| SEC["→ touch + add to secondary_intents"]
    R4 -->|"different category"| CHILD["→ create CHILD ticket<br/>linked to parent"]
    R4 -->|no match| NEW["→ check reopen rules,<br/>else NEW ticket"]
```

Crucially: **the AI never silently merges.** Every merge writes an `audit_event` naming the rule that fired, and a low-confidence merge onto an already-assigned ticket needs a **supervisor co-sign**.

### 10.2 The A / B / C classes — "what is this allowed to do?"

Every category is tagged with a resolution class. **This single tag decides automation.**

| Class | Meaning | AI is allowed to… | Examples |
|---|---|---|---|
| **A** | Auto-resolvable, informational only | …answer directly. No money moves. | balance enquiry, IFSC lookup, branch hours |
| **B** | Auto-acknowledge + request an ops action | …send an ack *and* request a chargeback/card-block — but a **human/system executes** it. | UPI dispute, card block, NEFT trace |
| **C** | Always human (HITL) | …draft for a specialist's eyes only. **Never auto-sends.** | fraud, KYC, deceased account, court order, legal threat |

> **The iron rule: the AI never moves money.** The most it does is *request* an action via `ops.action.requested`; execution happens only after authorisation. That single constraint is what lets a bank's risk officer sign off on this.

### 10.3 The auto-send gate — "is it safe to send without a human?"

Answers the skeptic's "what if the AI is wrong about someone's money?" Auto-send fires **only if ALL FOUR are true** (a hard AND-gate):

```mermaid
flowchart LR
    D["draft ready"] --> C1{"confidence<br/>≥ 0.85?"}
    C1 -->|no| H["🧑 HITL queue<br/>(human reviews &amp; sends)"]
    C1 -->|yes| C2{"Class A?"}
    C2 -->|no| H
    C2 -->|yes| C3{"no hard-block keyword?<br/>fraud / RBI / Ombudsman /<br/>court / deceased / legal"}
    C3 -->|no| H
    C3 -->|yes| C4{"VERIFIED tier<br/>OR purely informational?"}
    C4 -->|no| H
    C4 -->|yes| AUTO["🤖 auto-send"]
```

Fail any one → it goes to a human. This is "confidence-gated human-in-the-loop" — honest about the limits of automation. (Reality: in the demo, only **Class A informational** auto-send fires, because the `VERIFIED` tier path isn't fully wired — see [Known-Gaps](SAMADHAN-Known-Gaps.md).)

### 10.4 The audit chain + four-eyes — "prove nobody cheated"

- **Hash-chained audit log:** every state change appends a row whose hash includes the previous row's hash. Change any past row and every subsequent hash breaks. A DB trigger physically blocks UPDATE/DELETE. This is how the bank proves to RBI that the AI (or an insider) didn't quietly alter a decision.
- **Four-eyes (maker ≠ checker):** privileged actions — overriding a dedup merge, closing without reply, a refund > ₹50,000, editing an audit redaction — require a *second* person to co-sign. Enforced atomically in the SQL `WHERE` clause so the maker can't also be the checker.

---

## 11. Worked examples

Now watch real complaints flow through the machine. (These are 4 of the 10 canonical cases in the [Operations-Spec §12](SAMADHAN-Operations-Spec.md).)

### Example A — UPI dispute (Class B, the happy path)

> *Customer (WhatsApp): "₹5,000 debited to wrong UPI, not mine."*

```mermaid
sequenceDiagram
    participant Cu as Customer
    participant IW as ingestion-whatsapp
    participant K as Kafka
    participant ID as identity-svc
    participant AI as ai-service
    participant TS as ticket-svc
    participant OP as ops-actioner
    participant ND as dispatcher

    Cu->>IW: WhatsApp message
    IW->>K: complaints.raw (fingerprinted, scanned)
    K->>ID: 
    ID->>K: complaints.identified (CIF resolved, VERIFIED)
    K->>AI: triage → class=B, severity=P1, RBI-reportable
    Note over AI: dedup: no open UPI ticket in 14d → new
    AI->>K: complaints.classified
    K->>TS: materialise ticket SAM-…123
    TS->>K: complaints.triaged
    K->>AI: agent investigates
    Note over AI: check_transaction(rrn) → failed at beneficiary<br/>retrieve_policy(upi) → RBI MD Para 7.2<br/>confidence 0.91
    AI->>K: replies.ready (auto-ack) + ops.action.requested(chargeback)
    K->>ND: auto-send ack on WhatsApp ✅
    K->>OP: process chargeback (mock)
    OP->>K: ops.action.completed
    Note over TS: branch agent confirms, sends resolution, ticket closes
```

The customer gets an *immediate* acknowledgement with the RBI citation; the chargeback runs as a tracked ops action; a branch agent finalises. **One ticket, one clock.**

### Example B — Fraud (Class C, the AI is *not* allowed to auto-send)

> *Customer (email): "Someone debited ₹2,00,000 from my account."*

```mermaid
flowchart LR
    M["email: fraud, ₹2 lakh"] --> T["triage:<br/>class=C, severity=P0"]
    T --> HB["🚫 hard-block keyword 'fraud'<br/>→ auto-send REFUSED<br/>(even at 0.99 confidence)"]
    HB --> Q["routes to Fraud Specialist queue<br/>(never the branch)"]
    Q --> D["AI drafts — visible to specialist only"]
    D --> FE["four-eyes: specialist + supervisor<br/>co-sign → sent manually"]
    T -.->|"parallel, the one allowed auto-action"| CB["ops.action.requested:<br/>card_block"]
```

Notice the gate doing its job: high AI confidence is **irrelevant** here — the hard-block list and Class C override it. The only automatic action is blocking the card (protective, moves no money).

### Example C — Surge: 50 customers, one root cause

> *50 UPI failures from Pune in 10 minutes, all different customers.*

```mermaid
flowchart TB
    subgraph T["50 separate tickets (one per customer — needed for per-customer audit)"]
        t1["ticket 1"]; t2["ticket 2"]; t3["…"]; t50["ticket 50"]
    end
    CL["cluster-detector (runs every ~30s)<br/>groups by (Pune, upi_dispute)"] --> INC["creates INCIDENT INC-…9<br/>severity ramps P3→P2→P1→P0"]
    t1 & t2 & t3 & t50 -->|"incident_id = INC-…9"| INC
    INC --> NARR["root-cause narrative authored ONCE on the incident"]
    NARR --> REP["each ticket gets its OWN templated reply<br/>(customer's name, txn ref, channel, language)"]
    REP --> NB["🟠 orange incident banner on agent UI"]
```

The trick: **detect the pattern, fix the story once, but reply to each person individually** — no "Dear Customer" broadcast.

### Example D — Follow-up (dedup rule #1 in action)

> *Customer (WhatsApp): "Any update on SAM-2026-000123?"*

The explicit ticket reference matches **dedup rule #1** → the message attaches to the existing ticket as a touch (**no new ticket**). The AI replies with a status template. Critically, the **SLA clock does *not* pause** — the bank is the one responding, so the bank is the blocker, not the customer.

---

## 12. What's real vs. what's a mock

A teaching doc that pretends everything works isn't teaching — it's marketing. Here's the honest map (full detail in [Known-Gaps](SAMADHAN-Known-Gaps.md)).

```mermaid
flowchart LR
    subgraph REAL["✅ Genuinely real"]
        r1["Event pipeline (Kafka, idempotent)"]
        r2["LangGraph agent + tools + RAG"]
        r3["Triage rule engine (A/B/C, severity)"]
        r4["Dedup rules + hash-chained audit"]
        r5["SLA business-time math"]
        r6["Annexure-A PDF (reportlab + MinIO)"]
        r7["OIDC auth, RBAC, PII masking, four-eyes"]
        r8["DPDP erasure sweep"]
    end
    subgraph MOCK["🟡 Mocked (by design)"]
        m1["Finacle (core banking)"]
        m2["NPCI (payments)"]
        m3["CRM (customer lookup)"]
        m4["RBI CMS submission status"]
    end
    subgraph GAP["🔧 Pitched but not built"]
        g1["Neo4j identity graph → uses Postgres"]
        g2["ClickHouse analytics → uses Postgres SQL"]
        g3["MFA / OPA / rate-limit (auth §16.2 over-claim)"]
        g4["VERIFIED-tier auto-send path"]
        g5["IO-decision &amp; erasure-request UI"]
    end
```

**How to think about it:** the *platform* — the pipeline, the agent, the rules, the audit trail, the compliance PDF — is real. The *bank's internal systems* (Finacle/NPCI/CRM/RBI-CMS) are **integration-shaped stubs**: they have the right interfaces so swapping in the real connector is a config change, not a rewrite. That's the correct call for a hackathon — prove the platform, don't hold production bank credentials.

---

## 13. Tech-choice cheat sheet

The "why this, not that" in one table — useful for Q&A.

| Choice | Why | The alternative it beat |
|---|---|---|
| **Go** for plumbing | Cheap goroutines for thousands of concurrent webhooks; compile-time safety; mature `pgx` | Python (GIL chokes on concurrent I/O) |
| **Python** for AI | The LLM/agent ecosystem (LangGraph, LangChain, fastembed) lives here | Go (no real LLM tooling) |
| **Kafka** event bus | Decoupling, crash-redelivery, replay/audit, easy new consumers | Direct HTTP calls (brittle, blocking, no replay) |
| **Postgres** as record | ACID on banking state; relational + JSON; full-text | NoSQL (loses transactional guarantees) |
| **Qdrant** vectors | Millisecond semantic search; on-prem; open-source | `pgvector` (fine, but Qdrant is purpose-built); cloud vector DBs (data-residency risk) |
| **Redis** | Microsecond cache & rate-limit checks | Hitting Postgres on every inbound message |
| **MinIO** | S3-compatible blob store, self-hosted | Blobs in Postgres (bloat); AWS S3 (off-prem) |
| **Dex** | Drop-in OIDC issuer for dev; swaps for the bank's AD in prod | Hand-rolled auth (don't) |
| **LangGraph** | Explicit, inspectable tool-calling state machine with a step cap | Free-form prompt chains (unauditable, can loop) |
| **LLM provider abstraction** | Same interface for Groq (dev) and on-prem (prod) → swap by env var | Hardcoding one provider (locks you to the cloud) |
| **Confidence-gated HITL** | Honest about AI limits on money decisions; regulator-acceptable | Full automation (unsafe) or full manual (no value) |

---

## Where to go next

- **Exact runtime rules** (every threshold, the full 10 cases): [SAMADHAN-Operations-Spec.md](SAMADHAN-Operations-Spec.md)
- **Business case & USPs**: [SAMADHAN-Master-Plan.md](SAMADHAN-Master-Plan.md)
- **What's real vs. mock, with file:line**: [SAMADHAN-Known-Gaps.md](SAMADHAN-Known-Gaps.md)
- **Event shapes**: `contracts/kafka/*.schema.json` · **Data model**: `contracts/schema.sql` · **Commands**: `make help`

> **One sentence to remember the whole system:** *complaints from any channel become events on a bus; an assembly line identifies, dedups, classifies, and lets a tool-calling AI investigate and draft a citation-grounded reply, which auto-sends only when confident and safe — and every step is written to a tamper-evident log.*
