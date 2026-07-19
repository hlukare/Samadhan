# Related-Complaint Grouping & Resolve-at-Once — Design Spec

> **Date:** 2026-06-29 · **Status:** approved (design); pending implementation plan
> Brainstormed with the user. Decisions locked by direct choice are marked **[locked]**.

---

## 1. Problem

The PS requires the system to "identify duplicate or **related** complaints" and do "root cause identification across complaint data." Today:
- Dedup is **same-customer only** (explicit-ref / channel-thread / cosine) — it never relates complaints **across** customers.
- The only cross-customer correlation is the `cluster-detector`, which groups by **(geo_city, category) + threshold 5** — narrow, and misses the "many customers, one underlying issue" case when it isn't a geo surge.
- There is a bulk-resolve (`incident_resolve.go`) but its grouping signal is geo-only, it **bypasses four-eyes**, and its personalization is shallow (name + ticket-no + one shared narrative).

We want: **AI suggests a cross-customer group of related complaints → an agent confirms → resolve-at-once sends a personalized reply per ticket, gated by maker-checker.** Each ticket keeps its own identity, SLA, and RBI record — **group to act, never merge to erase.**

This is the industry-standard ITSM **Incident ↔ Problem / Major-Incident** pattern (ServiceNow, Salesforce, Zendesk): a strong deterministic signal forms the record, a soft ML signal *suggests* additions, a human owns the line, and the customer-facing bulk action is gated.

## 2. Goals / Non-goals

**Goals**
- Surface cross-customer groups of related complaints as **suggestions** (never auto-acting on customers).
- Resolve a confirmed group **once**: one root-cause + template → one personalized reply **per** ticket, on each customer's own channel.
- Be **safe in the dangerous cases**: false grouping, multi-issue tickets, mixed severity, PII leakage, already-actioned tickets, races.

**Non-goals (this spec)**
- No merging across customers (regulatory: each grievance is its own record).
- No auto-send of bulk replies — bulk always goes through agent confirm + four-eyes.
- No true many-to-many ticket↔group membership in v1 (see §10 — v2 path).
- No real Finacle/NPCI remediation (the ops-action seam is unchanged/mocked).

## 3. Locked decisions

1. **AI suggests, agent confirms** [locked] — the group is formed as a suggestion; nothing customer-facing happens until a human confirms by resolving.
2. **Two-tier signal** [locked]:
   - **Strong:** shared transaction-ref across customers → **auto-forms a suggested group**.
   - **Soft:** cross-customer semantic cosine → **only suggests** candidate tickets a human pulls in.
3. **Reuse the `incidents` entity** as the group [locked] — its `detection_method` enum already includes `transaction_ref_overlap` and `manual`; `tickets.incident_id` already links. **No new table.**
4. **Multi-issue tickets: include by hand only, never auto-close** [locked] — see §6.
5. **Precision over recall** — a missed group → normal one-by-one handling (cheap); a false group + bulk send → wrong replies to real customers (expensive).

## 4. Architecture

```
[Tier 1] cluster-detector  ── shared transaction_ref across ≥2 customers ──►  incidents row
                                (detection_method='transaction_ref_overlap')  + tickets.incident_id
[Tier 2] ai-service        ── cross-customer cosine (same category+window) ──►  "candidate related" list
                                (suggest-only; NOT linked until an agent adds)
                                                │
dashboard (supervisor) ── review group · curate (add candidate / remove mis-group) · pick root cause + template
                       ── request bulk resolve ──► four_eyes(bulk_group_reply) ──► co-sign
                       ── fan-out: per-ticket personalized draft ──► dispatch ──► each single-issue ticket resolved;
                                                                                  multi-issue tickets replied-but-open
```

The `incidents` row **is** the group. `detection_method` records how it formed (`transaction_ref_overlap`, `manual`, or the existing `geo_time_cluster`). geo/severity columns stay nullable for ref-formed groups.

## 5. Grouping signals

### 5.1 Strong tier — shared transaction-ref (`transaction_ref_overlap`)
A new pass in `cluster-detector` scans unclustered, **single-issue** tickets whose `triage.classification.entities.transaction_refs` overlap across **≥2 distinct customers** within the window, and forms/attaches an incident with `detection_method='transaction_ref_overlap'`.

```sql
WITH refs AS (
  SELECT t.id AS ticket_id, t.customer_id, t.category, t.opened_at,
         jsonb_array_elements_text(tr.classification->'entities'->'transaction_refs') AS ref
    FROM tickets t JOIN triage tr ON tr.ticket_id = t.id
   WHERE t.incident_id IS NULL AND t.deleted_at IS NULL
     AND t.parent_ticket_id IS NULL
     AND t.status NOT IN ('merged','closed','resolved','withdrawn','rejected')
     AND jsonb_array_length(COALESCE(tr.classification->'entities'->'transaction_refs','[]'::jsonb)) > 0
     AND jsonb_array_length(COALESCE(tr.classification->'secondary_intents','[]'::jsonb)) = 0  -- single-issue only (§6)
     AND t.opened_at >= NOW() - ($WINDOW)::interval
)
SELECT ref, array_agg(ticket_id) AS ticket_ids, count(DISTINCT customer_id) AS n_customers
  FROM refs GROUP BY ref HAVING count(DISTINCT customer_id) >= 2;
```
**Threshold 2** is safe here — a shared RRN/UTR is near-undeniable. Forms a *suggestion*; no customer-facing effect.

### 5.2 Soft tier — cross-customer semantic (suggest-only)
A new Qdrant search drops today's hardcoded `customer_id` filter (in `qdrant_db.find_similar_open`) and adds a category filter:

`find_related_cross_customer(vector, category, within_days, exclude_customer_id, limit)` → nearest open tickets across **other** customers, cosine ≥ 0.85, same category, within window.

Exposed as a **"possibly related" candidate list** on a group (or a ticket). The agent pulls candidates in (sets `incident_id`). It **never** auto-forms a group and **never** triggers a bulk action.

## 6. Multi-issue tickets (the A=X, B=X+Y case)

**Invariant:** a group resolution resolves an **issue**; a ticket closes only when **all** its issues are resolved.

- A ticket is **multi-issue** when `secondary_intents` is non-empty (or it carries transaction-refs spanning >1 category). This is derivable from `triage.classification` — **no schema flag needed**.
- The auto-grouper (§5.1) **excludes multi-issue tickets** (`secondary_intents = []` filter). They surface as **"multiple issues — handle individually."**
- An agent **may manually add** a multi-issue ticket to a group. Then, on resolve-at-once, it **receives the group's reply for the shared issue but is NOT auto-closed** — it stays open with the remaining sub-issue surfaced for one-on-one handling.
- **Hard guard:** bulk-resolve never sets a multi-issue ticket to `resolved`.
- The resolve screen shows, before commit, which members **will close** (single-issue) vs **reply-but-stay-open** (multi-issue).

## 7. Resolve-at-once (harden `incident_resolve.go`)

Reuse the existing supervisor/compliance bulk-resolve flow, with these changes:
- **Per-ticket personalized draft** from a chosen **root-cause + next-best-action template**, filled **only from that ticket's own fields** (name, ticket-no, amount, ref). A draft must never reference another ticket's data — the **PII-leak guard**.
- **Four-eyes on every bulk send** — a `bulk_group_reply` always raises a `four_eyes_requests`; a second approver (≠ requester) must co-sign before the fan-out dispatches. A bulk customer-facing send is exactly where maker-checker matters most, so it is **never** optional.
- **Fraud / Class-C is never bulk-resolved** — Class-C (fraud) members are excluded from the fan-out (they need individual investigation — the same stance as the never-auto-send rule). A group that **mixes** a Class-C fraud with Class-B disputes is **blocked** from a single-template bulk (the user chose *block*, not warn); the supervisor handles the fraud individually, then bulk-resolves the rest.
- **State-aware** — skip members already `resolved/closed/merged/withdrawn/rejected/awaiting_customer` or with a pending four-eyes; report skipped counts (already partly done — extend the existing `WHERE status NOT IN (...)`).
- **Per-ticket records + audit** — each member gets its own `resolution_summary`, its own outbound, and its own hash-chain audit entry (so a bad batch is individually traceable and correctable).
- Each reply goes on **that customer's own channel** (from the last inbound touch — already done).

## 8. Schema & contract changes (contracts-first)

No new table. Deltas:
- `four_eyes_requests.action_type` CHECK: add `'bulk_group_reply'`.
- `four_eyes_requests`: make `ticket_id` **nullable** and add `incident_id UUID REFERENCES incidents(id)`, with `CHECK (ticket_id IS NOT NULL OR incident_id IS NOT NULL)` — a bulk co-sign is scoped to the **group**, not one ticket. `action_payload` carries `{incident_id, ticket_ids, template_id}`.
- `contracts/`: widen the four-eyes action enum wherever mirrored; reuse `incidents.detected.v1` for ref-formed groups (add `detection_method='transaction_ref_overlap'` emissions). Run `make validate` (+ `make codegen-go`; `datamodel-codegen` is absent on host — `make validate` is the gate).

## 9. Components changed

- `backend/cmd/cluster-detector/` — add the transaction-ref pass (§5.1) alongside the geo pass.
- `ai-service/app/qdrant_db.py` — add `find_related_cross_customer` (drop customer filter, add category) + a router/endpoint to serve candidates.
- `backend/cmd/gateway/incident_resolve.go` — template fill, mixed-kind guard, multi-issue exclusion, skip logic, four-eyes gate.
- `backend/cmd/gateway/four_eyes.go` — `bulk_group_reply` action type; group-scoped request/approve.
- `backend/migrations/` — new migration for the `four_eyes_requests` deltas.
- `frontend/` — group view (members, shared signal, candidate "possibly related" panel, curate controls, will-close vs reply-but-open preview).

## 10. Phasing

- **v1:** strong tier (auto-group by ref) · group review/confirm UI · hardened resolve-at-once · four-eyes bulk · multi-issue flag-and-exclude.
- **v1.1:** soft semantic candidates (cross-customer search + candidate panel).
- **v2 (not now):** true many-to-many ticket↔group (B formally a member of both the X and Y groups via a `ticket_group_members` join table; a ticket closes only when all its groups resolve). v1's single `incident_id` + flag-and-exclude is the safe subset.

## 11. Safety rails (the "all cases" answer)
Precision-first (Tier-1 exact ref, threshold 2; Tier-2 suggest-only) · multi-issue never auto-closed · mixed-kind blocked · PII-leak guard (per-ticket-only draft fill) · idempotent + group locked during resolve (handles the detector re-grouping mid-resolve) · four-eyes on every bulk send · per-ticket audit · fail-safe (when unsure, don't group).

## 12. Tests
Real-Postgres (testcontainers; DB mocks banned):
- **transaction-ref grouping**: ≥2 customers sharing a ref → one incident; single customer → no group.
- **multi-issue exclusion**: a ticket with `secondary_intents` is not auto-grouped; if manually added, bulk-resolve replies but leaves it `open` (never `resolved`).
- **mixed-kind block**: a group mixing fraud + dispute → bulk-resolve refused.
- **PII-leak**: customer A's name/amount/ref never appears in customer B's generated draft.
- **skip-already-actioned**: resolved/closed/pending-four-eyes members are skipped and reported.
- **four-eyes gate**: bulk send blocked until a second approver co-signs; requester ≠ approver.
- **cross-customer search** (v1.1): returns other-customer neighbours; same-customer dedup still customer-scoped.

## 13. Risks
- `four_eyes_requests.ticket_id` going nullable touches readers that assume it's set — audit them.
- Reusing `incidents` for ref-groups means geo/severity columns are null for those — UI must handle.
- Transaction-ref quality depends on the LLM extracting the ref into `entities.transaction_refs`; a missed extraction → a missed group (acceptable, precision-first).
- The detector re-grouping while a supervisor resolves — the group lock (§11) must hold.
