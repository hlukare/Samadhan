# SAMADHAN — Understanding It From Basics

The whole job: **a customer complains somewhere → we figure out what it is → we write a correct reply → a human checks it → we send it back.** Every component below exists to make one step of that easier or safer.

---

## The big picture in one diagram

```mermaid
flowchart LR
    C[Customer complains<br/>WhatsApp, email, etc.] --> GO[Go backend<br/>receives & organizes]
    GO --> PY[Python AI<br/>understands & drafts reply]
    PY --> GO
    GO --> H[Human agent<br/>checks & sends]
    H --> C
```

That's it. **Go** handles moving messages around. **Python** handles the thinking. They hand work to each other.

---

## Why two languages?

| | Used for | Why |
|---|---|---|
| **Go (backend)** | receiving messages, talking to databases, sending replies | Go is fast and reliable at handling lots of network traffic at once |
| **Python (AI service)** | reading the complaint, deciding what it's about, writing the reply | All the AI/LLM tools live in Python |

We split where the two worlds naturally divide. Go does the "plumbing," Python does the "brain."

---

## Why each piece of infrastructure exists

Think of these as the tools the two services rely on. Each solves **one** problem:

| Component | What it is | The problem it solves |
|---|---|---|
| **Postgres** | A normal database (tables) | Stores the real data — customers, tickets, replies. The source of truth. |
| **Kafka** | A message queue (a conveyor belt) | Lets Go and Python pass work without calling each other directly. If Python is busy, work waits on the belt instead of getting lost. |
| **Qdrant** | A "search by meaning" database | Finds the right **RBI rule** for a complaint, even if the words don't match exactly. Normal databases can't search by meaning. |
| **Redis** | A fast temporary memory | Quick lookups & spam limits (e.g. "this number already sent 50 messages"). Too fast/throwaway for Postgres. |
| **Neo4j** | A relationship database | Knows that one phone + one email + one UPI ID = the **same person**, so 3 complaints become 1 ticket. |
| **MinIO** | File storage | Holds PDFs and attachments (the Ombudsman report files). Databases are bad at storing big files. |
| **Dex** | A login provider | Handles "who are you and are you allowed?" so every service doesn't reinvent login. |

> **The key idea:** we don't use one giant database for everything. Each tool is good at one thing, so we use the right one for each job.

---

## What the Go backend actually does

It's split into small services, each with one job:

| Service | Its one job | Why separate |
|---|---|---|
| **Ingestion adapters** (one per channel) | Receive complaints from WhatsApp / email / Telegram / etc. | Each channel is different. One adapter per channel = adding a new channel doesn't break the others. |
| **identity-svc** | Figure out *which customer* sent this | Same person uses many channels — we need to recognize them. |
| **ticket-svc** | Create **one ticket** per real issue (the heart of it) | Stops 3 duplicate complaints becoming 3 tickets, 3 timers, 3 agents. |
| **notification-dispatcher** | Actually send the reply out | Only this one service sends, so a reply can never accidentally go out twice. |
| **scheduler** | Watch the clock (SLA deadlines) | RBI gives a 30-day deadline; this warns/escalates before we breach it. |
| **gateway** | The single front door for the website | One place to check login + permissions, instead of every service doing it. |

---

## What the Python AI service actually does

Three steps, in order:

```mermaid
flowchart LR
    A["1. Triage<br/>What is this complaint about?"] --> B["2. Agent<br/>Gather the facts"]
    B --> C["3. Drafter<br/>Write the reply"]
```

### 1. Triage — "what kind of complaint is this?"
The AI reads the text and tags it: UPI dispute? fraud? just a question? It also pulls out the amount, transaction IDs, and how angry the customer is.
**Why:** so the system knows how urgent it is and what to do next.
*(Important: the AI only **suggests** the category — fixed rules decide the legally-important flags, because those must be reliable, not guesswork.)*

### 2. Agent — "get the facts before answering"
Before replying, the AI looks things up using tools: *check the transaction*, *look up the customer*, *find the relevant RBI rule*.
**Why:** a reply must be based on real facts, not made up. This is the difference between "your refund of ₹500 is processing" and a generic non-answer.

### 3. Drafter — "write the actual reply"
It writes a proper reply, **quoting the RBI rule it used**, translates it to the customer's language, then a second AI **double-checks it's safe and correct**.
**Why the double-check:** if the AI is confident and it's a simple case, it can send automatically. If not, a human reviews it first. We never let it send risky replies on its own.

---

## Why "grounding in RBI rules" matters (the RAG part)

If the AI just makes up an answer, the bank can't defend it when the regulator asks "why did you say that?"

So instead: the AI **searches the actual RBI circulars** (using Qdrant), finds the matching rule, and writes the reply *based on that rule* — and shows which rule it used. Every reply is backed by a real document.

---

## Why the LLM can be swapped

Right now it uses a cloud AI (Groq/Llama) because it's fast and free for the demo. But banks can't send customer data to the cloud.

The code is written so the AI model is just a **setting** — flip one config value and it runs a model **on the bank's own servers** instead. No code rewrite. That's the answer to "but this isn't allowed in a real bank."

---

## The one rule that ties it all together

> **Confidence-gated human-in-the-loop.** The AI does the heavy lifting, but a human stays in control. Simple + confident → auto-send. Anything risky → a human checks first. And **everything is logged** so it can always be audited.

---

*Want more detail on any single piece? Master Plan = the vision, Operations Spec = the exact rules, this doc = the plain-English overview.*
