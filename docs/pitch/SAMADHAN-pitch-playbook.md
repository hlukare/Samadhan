# SAMADHAN — Pitch Playbook (10 min, solo)

> Your off-screen script. Slides live in `SAMADHAN-pitch-deck.html` (open it, present full-screen, navigate with **↑ / ↓** arrows). Demo runs in the live app on the other half of the screen.
>
> Format: **balanced** — ~3.5 min slides framing · ~5 min live demo · ~1.5 min close. Single presenter narrates and drives.

---

## 0. Pre-flight checklist (do this BEFORE judges walk in)

These three can silently kill the demo. Verified against `SAMADHAN-Known-Gaps.md`.

- [ ] **Set a real LLM provider.** Default config ships `LLM_PROVIDER=stub` → triage runs canned output and **the agent + drafter workers never start**. The AI pipeline looks dead. Set `LLM_PROVIDER` + key (Groq or Gemini) in `.env`, restart the AI service.
- [ ] **Bring the stack up clean:** `make up` → `make seed` → `make demo-full` → `make demo-trends`. This gives deterministic, fully-populated demo state.
- [ ] **Log in as `compliance / samadhan`** — this role sees every screen (4-eyes, audit, Annexure-A, CMS, trends).
- [ ] **Pre-open the tabs you'll need** (one parent ticket already AI-resolved, one fraud/Class-C ticket, `/incidents`, `/trends`, `/compliance/four-eyes`, `/compliance/audit`). Don't hunt during the demo.
- [ ] **Frame auto-send as *informational* Class A** — assurance tier is always `STUB`, so the "OTP-VERIFIED auto-send" path never fires. Say "informational auto-send," never "OTP-verified auto-send."
- [ ] **Record a 90-sec screen capture of the demo path as backup.** If anything hangs live, narrate over the recording — same script, no panic.
- [ ] **Have `SAMADHAN-Known-Gaps.md` open** on your laptop. It's your honesty cheat-sheet for "is this real?"

---

## 1. Run-of-show (minute-by-minute)

| Time | Slide / screen | Say (compressed) | Rubric |
|---|---|---|---|
| **0:00–0:30** | S1 Title | "SAMADHAN — *resolution*. Union Bank gets complaints on eight channels. We unify, triage, draft, and resolve them with AI grounded in actual RBI circulars — fully on-prem." | 1 |
| **0:30–1:30** | S2 Problem · S3 Business | "Today it's eight inboxes stitched by hand. ~20 person-days a month just on Annexure-A drafting. A 30-day RBI clock with penalties. This is a *regulatory obligation*, not a support nicety — and the answer has to run inside the bank." | 1 |
| **1:30–2:30** | S4 Solution · S5 Visual flow · S6 Tech flow | "Five jobs: unify, triage, draft, govern, close. Here's the journey — any channel to a grounded, auditable resolution. Under it: Go services on a Kafka spine, and a **real LangGraph agent** — the model only proposes; a rule engine decides class and severity." | 2 |
| **2:30–7:30** | **LIVE APP** (S7 marker) | Five demo beats — see §2. | 2 + 3 |
| **7:30–8:30** | S8 Security · S9 Real-vs-mock | "On-prem, OIDC + RBAC, PII masking, append-only hash-chained audit, 4-eyes. And honestly: the **engine is real and running**; the bank's systems — Finacle, NPCI, CRM, RBI CMS — are integration-shaped mocks. We'd never hold UBI production creds in a hackathon." | 3 |
| **8:30–9:15** | S10 Lead · S11 Roadmap | "What we lead on: one-click Annexure-A, circular-grounded replies, a tamper-evident ledger, on-prem agentic AI — things the big platforms make you assemble. Next to harden: the IO lifecycle, a draft-critic, a server-side audit verifier. All scoped, none architectural." | 1+3 |
| **9:15–10:00** | S12 Close | "Commercial tools hand a bank a generic shell. SAMADHAN is built around RBI's actual obligations — grounded, gated, provably auditable. Questions?" | — |

> If running long, the compressible parts are S3 (business) and S10/S11. Never cut the audit-chain beat (demo #4) or real-vs-mock (S9) — they win Rubric 3.

---

## 2. Demo choreography (the ~5 live minutes)

Exact click-path. Each beat has a **fallback line** for when something misbehaves.

### Beat 1 — Unify / dedup (~45s)
- **Do:** `/mock` → inject the same complaint on two channels (e.g. WhatsApp + email). Open `/tickets` → show they converged to **one** ticket with **both** channel touches.
- **Say:** "Same grievance, two channels — one ticket, both touches recorded. No agent re-works a duplicate."
- **Fallback:** If injection lags, open a pre-merged ticket and show the Conversation tab's two channel touches. *"Here's one that already merged across channels."*

### Beat 2 — AI resolution (~90s) — *the technical centerpiece*
- **Do:** Open a **Class A** ticket → point to the **triage badge** (class / severity / RBI-reportable) + rationale. Toggle **"Show technical details"** → show the **agent tool-trace** (check_transaction, fetch_customer, retrieve_policy). Open the **draft** → show the **RBI circular citation**. Show it was **auto-sent**.
- **Say:** "The model *proposed*; the rule engine *decided* this is Class A. The agent actually called tools against the database, retrieved the governing RBI circular, and grounded the reply in it — then auto-sent, because it's safe and informational."
- **Fallback:** If the trace is empty, your LLM provider is still on stub — say *"on a live key this shows the full tool-trace"* and show the cited draft (which is template-assembled and still renders).

### Beat 3 — Human-in-the-loop (~45s)
- **Do:** Open a **Class C** (fraud) ticket → draft is **held "awaiting HITL"** with the **reason** shown → edit a line → send.
- **Say:** "Fraud doesn't auto-send. The draft is *held*, the reason is explicit, a human edits and sends. Bounded autonomy — Class A goes, B and C wait for a person."

### Beat 4 — Governance (~75s) — *the Rubric-3 winner*
- **Do:** On a ticket, **request a 4-eyes co-sign** → try to **resolve** → it's **blocked**. Go to `/compliance/four-eyes` → **approve** → resolve now succeeds. Show the **SLA countdown**. Open the **Audit** tab → show the **chain-intact** badge.
- **Say:** "Sensitive actions need a second pair of eyes — resolve is *blocked* until approved, maker can't be checker. And every step is on a SHA-256 hash chain that's append-only at the database. When the regulator asks 'prove the timeline,' this is evidence, not a mutable status field."
- **Fallback:** If approval round-trips slowly, show the `/compliance/audit` explorer with its integrity check instead.

### Beat 5 — Regulatory close (~60s)
- **Do:** Compliance generates the **Annexure-A PDF** in one click → open it → submit to **RBI CMS** → show the **DSB return**. Then `/incidents` → **"fix once, reply to all."** Then `/trends` → the **root-cause narrative**.
- **Say:** "The thing that costs 20 person-days a month — one click, a real 10-section PDF, hashed and stored. Submitted to RBI CMS. And when 200 people hit the same outage, it's *one* incident — fix once, reply to all — with a Gen-AI root-cause summary across complaints."
- **Fallback:** The PDF is genuinely generated — if CMS submit errors, just show the downloaded PDF and the incidents bulk-resolve.

---

## 3. Rubric talking points & likely Q&A

### Rubric 1 — Problem understanding & business relevance
- **One-liner:** "This is RB-IOS compliance with a UI, not a chatbot. The pain is regulatory exposure + manual cost + un-provable timelines."
- **PS coverage:** every clause of the problem statement is built — aggregate all channels ✓, categorise by type/product/severity/sentiment ✓, extract key issues ✓, dedup/related ✓, draft responses ✓, 360° view ✓, SLA ✓, escalation ✓, regulatory reporting ✓, trend + root-cause ✓. *We satisfy the PS fully and exceed it* (hash-chained audit, 4-eyes, incident fix-once, DPDP erasure).

### Rubric 2 — Technology & engineering quality
- **One-liner:** "Event-driven microservices on Kafka; the AI is a real compiled LangGraph agent with tool calls, not a prompt-and-pray script."
- **Strongest proof points:** rule-firewalled triage (model can't decide class/severity), idempotent pipeline end-to-end, RAG grounded to the *specific* circular, real OIDC.

### Rubric 3 — Security, credibility & enterprise readiness
- **One-liner:** "On-prem, RBAC, PII masking, maker-checker, and a tamper-evident audit ledger. Credibility = we tell you exactly what's real vs mocked."
- Lead with the **append-only hash-chained audit** and **4-eyes** — both rare and convincing to a banking jury.

### Anticipated judge questions (rehearse these)
- **"Is the AI real?"** → "Yes — real LangGraph agent, real tool calls on the DB, real RAG over RBI circulars, real LLM. The only caveat: default config ships a stub provider; set a key and it's live. We're running live now."
- **"Are you integrated with the bank / RBI?"** → "No, by design. Finacle, NPCI, CRM, RBI CMS are integration-shaped mocks. A hackathon proves the *platform*; we'd never hold UBI production credentials."
- **"Is it fully autonomous?"** → "Deliberately not. Class A auto-sends; B and C are human-in-the-loop. Even GPT-4o scores under 50% on τ-bench — **gated autonomy is the responsible design for a bank**, and ours is auditable end-to-end."
- **"Is the audit trail trustworthy?"** → "Append-only at the database — triggers reject mutation — and SHA-256 hash-chained, with a client-side integrity check. The honest gap: no server-side re-verification job *yet*. That's roadmap."
- **"Where's the eval / supervisor layer?"** → "The classification path is rule-firewalled, so the model can't mis-decide severity. A draft-critic and a RAGAS eval slice are the next build — roadmap, not pretend."
- **"Self-service / mobile / multilingual UI?"** → "Roadmap. Replies translate to Hindi/Marathi today; the dashboard is the PS scope. Customer-facing surfaces are the next phase."

> **Golden rule for credibility:** never oversell. Saying "that's a mock, by design" and "that's roadmap" out loud is what *wins* Rubric 3 — it reads as engineering maturity, not weakness.
