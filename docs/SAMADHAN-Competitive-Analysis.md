# SAMADHAN — Practicality, Usability & Competitive Gap Analysis

> **What this answers:** Is SAMADHAN practical and usable, how does it stack up against real banking and non-banking complaint/support systems, and what's *missing, incomplete, or wrong* — measured against (a) the official problem statement and (b) the live market (2024–2026).
>
> Companions: [`SAMADHAN-System-Guide.md`](SAMADHAN-System-Guide.md) (what it does), [`SAMADHAN-Known-Gaps.md`](SAMADHAN-Known-Gaps.md) (code-level bugs/stubs).

---

## 0. Verdict (the one-paragraph answer)

SAMADHAN **covers 100% of the problem statement and meaningfully exceeds it** — and on the dimensions a *bank* jury cares about most (RBI-citation-grounded replies, one-click Ombudsman Annexure-A, hash-chained tamper-evident audit, on-prem agentic AI), it does things **no commercial platform ships out of the box**. Its practicality risk is **not the core engine** — that's real and event-driven. The risks are three: (1) a **demo-config trap** (the LLM provider defaults to a stub, so the AI silently won't run); (2) a handful of **regulatory flows that are scaffolded but not operational** (Internal-Ombudsman lifecycle, auto-acknowledgement, category-specific TATs, compensation); and (3) **day-to-day agent "feel" features** that mature CX tools have and a hackathon build usually lacks (global search, bulk actions, an in-context knowledge base / template library, customer self-service). Bottom line: **strong, defensible, regulator-native core; thin on operational completeness and usability polish.** Lead the pitch on the former; pre-empt the latter.

---

## 1. Problem-statement compliance matrix

Every clause of *"Unified Customer Complaint Communication Dashboard"* mapped to what's built.

| PS requirement | Status | Where |
|---|---|---|
| Aggregate complaints from **all channels** into one platform | ✅ **Done** | 5 real channel adapters → unified Kafka pipeline; 8-channel model |
| Auto-**categorise** by type, product, severity, sentiment | ✅ **Done** | Triage: rule-engine class A/B/C + severity + sentiment + RBI flag |
| **Extract key issues** | ✅ **Done** | Triage rationale + `root_cause_hypothesis` + agent findings |
| Identify **duplicate / related** complaints | ✅ **Done + exceeds** | Dedup rules 1/2/3 (ref, thread, cosine) + reopen/related, all audited |
| Suggest **resolution templates or next-best actions** | ⚠️ **Exceeds-but-differs** | Generates *full* RAG-grounded drafts + agent next-steps; **no managed template/macro library** to pick from |
| **360° view** with full communication history | ✅ **Done** | Ticket detail: cross-channel Conversation timeline + AI + Audit tabs |
| **SLA tracking** | ✅ **Done + exceeds** | Business-hours scheduler with pause/resume, warn, breach |
| **Escalation management** | ✅ **Done** | Event + time-based escalation ladder |
| **Regulatory reporting** | ✅ **Done + exceeds** | Annexure-A PDF, RBI CMS two-way, DSB returns, MIS reports |
| **Automated draft responses** for agent review | ✅ **Done** | HITL draft queue + auto-send gate |
| **Trend analysis** | ✅ **Done** | `/trends` with deltas, series, top-movers |
| **Root-cause identification** across complaints | ✅ **Done** | Cross-complaint RCA clustering + Gen-AI narratives |

**Beyond the PS:** hash-chained audit, maker-checker (4-eyes), incident "fix once, reply to all", DPDP erasure, on-prem agentic LangGraph, RBI-citation grounding, OIDC RBAC + PII masking. **Verdict: PS fully satisfied; scope clearly exceeded.**

---

## 2. Versus banking / regulatory systems (the most important comparison)

The RBI machinery (RB-IOS 2021, Internal Ombudsman Directions 2023, Master Direction on Customer Service, **RBI FREE-AI** 2025) sets a hard checklist. Here's SAMADHAN against it.

| Regulatory requirement | SAMADHAN | Note |
|---|---|---|
| Unique complaint reference number, all channels | ✅ | `SAM-YYYY-NNNNNN` |
| **Auto-acknowledgement (SMS+email) on lodgement** | ❌ **Missing** | Replies are sent on resolution; no immediate receipt ack |
| Resolve within 30 days / ~15 business-day endeavour | ✅ | Business-hours SLA + 30-day regulatory deadline |
| **20-day auto-escalation of rejected complaints to IO, *no manual intervention*** | ❌ **Missing** | IO review opens only on a *manual* customer-rejection action; no 20-day timer. *Industry-wide this is the single most under-built mandate.* |
| IO decision in 30 days / **7-day overrule notification** | ❌ **Missing** | IO reviews are stuck `pending` — no way to record a decision |
| **IO exclusion list** (HR/commercial/court/CIC → refer back) | ❌ **Missing** | No exclusion filter |
| Root-cause / pattern analysis (product/category/geo) | ✅ **Strong** | `/trends` RCA — *ahead* of most banks |
| Quarterly Board/CSC reporting | ⚠️ Partial | MIS/DSB data exists; not packaged as the board report |
| Full dated audit trail proving every timeline | ✅✅ **Exceeds** | Hash-chained, append-only — beyond a mutable status log |
| Complaint-statistics disclosure (RBI returns) | ✅ | DSB returns endpoint |
| **Multilingual customer materials (Hindi/English/regional)** | ⚠️ Partial | Replies translate to hi/mr; **UI is English-only**; not all regional languages |
| Regulator interop — RBI CMS / SPGRS / CPGRAMS / DAKSH | ⚠️ Partial | RBI CMS two-way (mock); SPGRS/CPGRAMS/DAKSH not wired |
| **Category-specific TATs** (ATM/POS/card NPCI timelines, exempt from std matrix) | ❌ **Missing** | SLA is severity-only; no per-category regulatory TAT branching |
| **Compensation computation** (refund+interest, ₹20L/₹1L ceilings) | ❌ **Missing** | No compensation engine |
| Reopen within 30 days; second reopen → escalate | ⚠️ Partial | Reopen ≤30d exists in dedup; second-reopen escalation not wired |
| RBI FREE-AI: model inventory, explainability, drift monitoring, board AI policy | ⚠️ Partial | Has model provenance + rationale (explainability); **no model inventory / drift monitoring / AI-policy artifact** |

**Key finding from the research:** *no* commercial platform (Pega, Salesforce FSC, ServiceNow FSO) ships prebuilt RBI Ombudsman / Annexure-A outputs — they give a configurable shell. **SAMADHAN's one-click Annexure-A is genuine whitespace.** But the IO lifecycle (auto-escalation + decision + exclusions) is where SAMADHAN is weakest *and* where regulators probe hardest.

---

## 3. Versus enterprise CX / CRM platforms (table-stakes check)

Surveyed: Salesforce Service Cloud/FSC, ServiceNow CSM/FSO, Pega, Dynamics 365, Zendesk, Freshdesk, Sprinklr, Kapture, Ameyo, Haptik.

| Table-stakes capability | SAMADHAN | Gap severity |
|---|---|---|
| Omnichannel ingestion + unified conversation view | ✅ | — |
| Case lifecycle, queues, internal-notes-vs-reply | ✅ | — |
| **Skills/load-based routing & assignment** | ⚠️ Queue auto-routes; agent assignment is **manual pull** (no skill/load auto-assign) | Medium |
| SLA: business hours, pause, escalation | ✅✅ (closes the usual hackathon gap) | — |
| **Knowledge base + canned responses / macros / template library** | ❌ **None** | **High** (PS itself says "resolution templates") |
| **Customer self-service portal + status tracking + deflection bot** | ❌ **None** (agent-facing only) | High |
| **CSAT / feedback survey on closure** | ❌ **None** | Medium-High |
| Reporting & analytics dashboards | ✅ (MIS + Trends) — but no custom report builder / scheduled export | Low-Med |
| No-code workflow/admin builder | ❌ (config in code) | Low (OK for hackathon) |
| RBAC + audit | ✅✅ (audit *exceeds* market) | — |
| Gen-AI agent assist (draft/summarise/classify) | ✅ | — |
| **Quality management (auto-score conversations)** | ❌ **None** | Medium |

**Usability "feel" features** (very visible in a live demo): global/semantic **search** ❌ (queue filter only), **saved views** ✅, **bulk actions** ❌, in-context **KB panel** ❌, **real-time push** ⚠️ (30s poll), **collaboration / @mentions / swarming** ❌ (notes only), SLA timers ✅, **mobile app** ❌, **i18n UI** ❌, **WCAG accessibility** ❌.

---

## 4. Versus the Gen-AI support frontier (Sierra, Decagon, Agentforce, Fin, Zendesk AI…)

The bar moved from "deflection" to **outcome/resolution**, with layered guardrails and evaluation.

| Modern Gen-AI capability | SAMADHAN | Note |
|---|---|---|
| Real agentic loop with tool calls | ✅ | Real LangGraph + 3 tools (genuinely strong) |
| **Grounded, cited replies** | ✅✅ | RBI-circular citations — *more specialised* than generic KB RAG |
| Confidence → autonomy gate | ⚠️ | 0.85 threshold exists, but confidence is **model self-reported**, not an independent score |
| **Supervisor / critic layer** (2nd model validates each reply pre-send) | ❌ **Missing** | *Every* leader has this (Decagon supervisor, Sierra supervisory agents, Fin validation). #1 AI gap. |
| **Verified resolution** (2nd LLM confirms it was actually solved) | ❌ Missing | SAMADHAN counts "sent + mark-final" as resolved |
| Escalation triggers: low-confidence / sentiment / **"talk to human"** / sensitive-topic | ⚠️ | Has low-confidence + fraud/sensitive hard-block; **missing explicit "talk to a person" + sustained-negative-sentiment** |
| Action approval gates on sensitive actions | ✅ | 4-eyes maker-checker = banking-native HITL (matches LangGraph `interrupt` pattern) |
| Agent-run **tracing / observability** | ⚠️ | `agent_runs.trace` persisted (good!); no OTel/eval harness |
| **Offline eval suite / regression** (LangSmith, τ-bench, RAGAS) | ❌ Missing | Concede — but even a small eval slice would impress |
| **Learning loop from agent edits** | ⚠️ | `draft_edits` is *captured* but **not yet fed back** into prompts |
| Brand-voice / tone controls | ❌ | Translation yes; no tone config |
| Cross-complaint RCA / emerging-issue detection | ✅ | Matches Forethought Discover / Einstein Conversation Mining |

> **Reality check to cite, not hide:** independent τ-bench shows even GPT-4o agents score **<50%** task success. So claim **bounded, gated autonomy** (Class-A auto-send + HITL for B/C), *not* full autonomy — which is exactly what SAMADHAN's gate already does. That's a *strength*, framed correctly.

---

## 5. Where SAMADHAN legitimately leads the field

These are the pitch headlines — each verified against the research as rare or absent in the market:

1. **One-click RBI Ombudsman Annexure-A** — *no* commercial platform ships this; they give a configurable shell. Whitespace.
2. **RBI-citation-grounded replies** — grounding to the specific circular paragraph, not a generic KB. The trust mechanism the leaders converge on, specialised for the regulator.
3. **Hash-chained, append-only audit** — *exceeds* the commercial bar (even Pega's field-level history isn't a tamper-evident ledger). Cheap to build, disproportionately convincing to a banking jury.
4. **On-prem agentic AI for a regulated Indian bank** — the SaaS giants are all cloud; only Kapture among India vendors offers on-prem. Data-residency story is yours.
5. **Maker-checker (4-eyes) on sensitive actions** — banking-native approval gates that map exactly to the LangGraph HITL / refund-approval pattern the leaders describe.
6. **Surge "fix once, reply to all"** — matches ServiceNow Major Issue Management *plus* automatic detection and bulk personalised resolution.
7. **DPDP erasure with audit tombstones** — genuine right-to-erasure, ahead of most demos.

---

## 6. What's missing / incomplete / wrong — prioritized

Pulling the gaps together (code-level bugs are in [`SAMADHAN-Known-Gaps.md`](SAMADHAN-Known-Gaps.md)).

### Tier 1 — Regulatory completeness (a bank jury *will* ask)
- **Internal Ombudsman lifecycle** — the 20-day automatic escalation of rejected complaints (no manual click), the ability to **record an IO decision**, the 30-day/7-day notification clocks, and the **exclusion list**. *This is the highest-value regulatory gap.*
- **Auto-acknowledgement on lodgement** (ref number via SMS+email immediately) — a basic RBI expectation, currently absent.
- **Category-specific TATs** for ATM/POS/card disputes (NPCI timelines), branching off the standard SLA.
- **Compensation computation** tied to the Board policy + ₹20L/₹1L ceilings.
- **Multilingual UI** (not just replies) — Hindi + regional languages.

### Tier 2 — AI maturity (judges who know the space will ask)
- **Supervisor/critic layer** validating each draft for grounding + safety before send — the #1 thing every leader has and SAMADHAN lacks.
- **Verified-resolution** signal (a second check that the issue was actually solved).
- **Wire the learning loop** — `draft_edits` is captured; feed it back (even as a "most-edited templates" insight).
- **A thin eval slice** — a small RAGAS-style faithfulness check or an LLM-as-judge over a fixed set, to show evaluation discipline.
- **RBI FREE-AI artifacts** — a model inventory + an explainability/drift note. Cheap narrative, high regulatory credibility.

### Tier 3 — Product / usability (visible in a live demo)
- **Knowledge base + template/macro library** (the PS literally says "resolution templates").
- **Customer self-service** — a status-tracking page by reference number (even read-only).
- **CSAT survey** on closure + the feedback loop.
- **Agent feel:** global search, bulk actions, in-context KB panel, real-time updates, light collaboration.
- **Mobile / accessibility (WCAG) / i18n** — usually conceded in a hackathon; worth naming as roadmap.

### Tier 0 — Must-fix before the demo (from Known-Gaps)
- **Set a real LLM provider key** (default is `stub` → AI silently won't run).
- IO-decision endpoint + erasure request button (so those screens aren't dead-ends).
- The small correctness bugs (escalation `"court"` false-positive; persist `secondary_intents`; Qdrant stale-status dedup).

---

## 7. How to present this (honest framing)

**Lead with:** regulator-native design (Annexure-A, RBI citations, RBI FREE-AI alignment), tamper-evident audit, bounded/gated autonomy with maker-checker, and cross-complaint RCA. These are real, verified, and rare.

**Pre-empt the gaps you can't close in time:**
- *"Is it fully autonomous?"* → No, deliberately. Class A auto-sends; B/C are human-in-the-loop. Even GPT-4o scores <50% on τ-bench — **gated autonomy is the responsible design for a bank**, and ours is auditable end-to-end.
- *"Where's the eval / supervisor layer?"* → The classification path is rule-firewalled (the model can't decide class/severity); a draft-critic layer and an eval suite are the next build — name them as roadmap, not pretend they exist.
- *"Is it integrated with banks/RBI?"* → The platform is real; the bank's internal systems (Finacle/NPCI/CRM/RBI-CMS) are integration-shaped mocks by design — you wouldn't hold UBI prod creds in a hackathon.
- *"Self-service / mobile / multilingual UI?"* → Roadmap. The internal dashboard is the PS scope; customer-facing surfaces are the next phase.

**The winning narrative:** *Commercial platforms give a bank a configurable shell and a generic AI assistant. SAMADHAN is built around RBI's specific obligations from the ground up — grounded, gated, and provably auditable — which is exactly what a regulator-facing complaint channel needs and what the incumbents make you assemble yourself.*

---

## 8. Sources

Synthesised from three current (2024–2026) research sweeps; full URL lists are in the research transcripts. Primary anchors:
- **Banking/RBI:** RB-IOS 2021; RBI Internal Ombudsman Directions 2023 (20-day auto-escalation, 30/7-day clocks, exclusions, quarterly board reporting, annual audit); RBI Master Direction on Customer Service (compensation, multilingual, ~15-business-day endeavour); RBI CMS / SPGRS / CPGRAMS / DAKSH; **RBI FREE-AI framework, Aug 2025** (7 Sutras, model inventory, explainability, audit-readiness, drift monitoring).
- **Enterprise CX/CRM:** Salesforce Service Cloud/FSC, ServiceNow CSM/FSO (incl. Major Issue Management), Pega Customer Service (Complaint Management, Smart Dispute), Dynamics 365, Zendesk (+ QA/Klaus), Freshdesk, Sprinklr, Kapture, Ameyo, Haptik — official product docs.
- **Gen-AI support:** Sierra (τ-bench, supervisory agents), Decagon (layered guardrails, escalation policy), Salesforce Agentforce (Testing Center, Trust Layer), Intercom Fin, Zendesk AI / Resolution Platform, Forethought (Discover/Agent QA), Cresta; LangSmith / OpenTelemetry GenAI conventions / RAGAS for eval.

*Quantitative vendor claims (resolution %, hallucination %, AHT) are marketing figures, not audited benchmarks; independent anchors (τ-bench, RAGAS, RBI directions) are noted as such in the research.*
