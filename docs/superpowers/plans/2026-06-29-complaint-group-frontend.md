# Complaint Group View (frontend) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Goal:** Let a supervisor work a cross-customer complaint group end-to-end in the dashboard: see the group + its members (which will close vs which stay open), raise the `bulk_group_reply` four-eyes co-sign, and bulk-resolve once approved — surfacing resolved / replied-open / skipped counts.

**Architecture:** The group **is** an `incident` (the backend reuses it; `detection_method='transaction_ref_overlap'`). The frontend already renders incidents at `/incidents` + `/incidents/[id]`. This plan **extends** those, not replaces them: the resolve action now routes through the group four-eyes gate the backend enforces, and the affected-tickets table flags multi-issue members. No new top-level pages required.

**Tech Stack:** Next.js 14 App Router (server components + server actions), NextAuth (Dex), Tailwind + shadcn/ui, lucide-react. API client is server-side only (`frontend/src/lib/api.ts`, Bearer from `getServerSession().idToken`).

## Global Constraints

- API calls live in `frontend/src/lib/api.ts` (server-side; `cache: "no-store"`; `Authorization: Bearer ${idToken}`; base `process.env.API_BASE_URL ?? "http://gateway:8080"`). Never call the gateway from a client component.
- Mutations go through **server actions** (`"use server"`) that call api.ts then `revalidatePath(...)`; client components invoke them via `startTransition`.
- Role-gating: supervisor/compliance only for group actions (mirror the existing `canResolve` check on the incident detail page + the sidebar `allowed: [...]` pattern).
- Backend is already built: `POST /v1/incidents/{id}/four-eyes` (raise `bulk_group_reply`), `POST /v1/four-eyes/{id}/decision` (approve), `POST /v1/incidents/{id}/resolve` (hardened — 409 `blocked` if fraud present or no approved co-sign). Frontend tests = `npm run build` + `npm run lint` + a manual click-through (frontend has no unit-test harness).

---

### Task 1: gateway — expose multi-issue + co-sign state on incident detail

**Files:**
- Modify: `backend/cmd/gateway/incident_resolve.go` or the incident-detail handler (the `handleGetIncident` in `backend/cmd/gateway/` that serves `GET /v1/incidents/{id}`) — **read it first** to get the exact `affected_tickets` query + response struct.
- Test: `backend/cmd/gateway/incident_detail_group_test.go`

**Interfaces:**
- Produces on `GET /v1/incidents/{id}`:
  - each `affected_tickets[]` row gains `multi_issue bool` (from `jsonb_array_length(triage.classification->'secondary_intents') > 0`).
  - top-level `group_cosign` object: `{ pending bool, approved bool }` derived from `four_eyes_requests` where `incident_id = $1 AND action_type='bulk_group_reply'` (reuse the predicate from `hasPendingGroupFourEyes`).

- [ ] **Step 1: Read the current handler** — locate `handleGetIncident` (grep `func handleGetIncident`), note its `affected_tickets` SELECT and response struct field names.

- [ ] **Step 2: Write the failing test** `incident_detail_group_test.go` — seed an incident + one single-issue and one multi-issue (`secondary_intents=["card_dispute"]`) ticket + an approved `bulk_group_reply`. Call the handler's data-loading function (extract it if it's inline, mirroring `planGroupResolve`'s extraction) and assert: the multi-issue ticket has `multi_issue=true`, the single-issue `false`, and `group_cosign.approved=true`.

- [ ] **Step 3: Extend the affected-tickets SELECT** — add `jsonb_array_length(COALESCE(tr.classification->'secondary_intents','[]'::jsonb)) > 0 AS multi_issue` via `LEFT JOIN triage tr ON tr.ticket_id = t.id`, add the field to the row struct + JSON.

- [ ] **Step 4: Add the cosign state** — one query:
```sql
SELECT EXISTS(SELECT 1 FROM four_eyes_requests WHERE incident_id=$1 AND action_type='bulk_group_reply' AND status='pending'),
       EXISTS(SELECT 1 FROM four_eyes_requests WHERE incident_id=$1 AND action_type='bulk_group_reply' AND status='approved')
```
add `GroupCosign struct { Pending bool `json:"pending"`; Approved bool `json:"approved"` }` to the detail response.

- [ ] **Step 5: Run** `cd backend && TEST_PG_DSN=... go test ./cmd/gateway/ -run TestIncidentDetailGroup -v` → PASS; then `go build ./... && make validate` (validate only if a contract/openapi shape changed).

- [ ] **Step 6: Commit** `git commit -m "feat(gateway): incident detail exposes multi_issue + group co-sign state"`

---

### Task 2: api.ts — group four-eyes call + result/detail types

**Files:**
- Modify: `frontend/src/lib/api.ts` (incident types + functions, ~lines 888–1006)

**Interfaces:**
- Consumes: Task 1's response shape.
- Produces:
  - `requestGroupFourEyes(incidentId: string): Promise<void>` → `POST /v1/incidents/{id}/four-eyes`.
  - `IncidentTicketRow` gains `multi_issue: boolean`; `IncidentDetail` gains `group_cosign: { pending: boolean; approved: boolean }`.
  - `ResolveIncidentResult` gains `tickets_replied_open: number` and `tickets_skipped: number` (add if absent — the backend now returns them).

- [ ] **Step 1: Add `requestGroupFourEyes`** next to `resolveIncident`, mirroring its Bearer/fetch pattern:
```typescript
export async function requestGroupFourEyes(incidentId: string): Promise<void> {
  const token = await bearer();                       // use the file's existing token helper
  if (!token) throw new Error("unauthenticated");
  const res = await fetch(`${gatewayBase()}/v1/incidents/${encodeURIComponent(incidentId)}/four-eyes`, {
    method: "POST",
    headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
    body: "{}",
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`group four-eyes returned ${res.status}`);
}
```
(Match the exact helper names already used in api.ts — `bearer()`/`gatewayBase()` may be named differently; use whatever `resolveIncident` uses.)

- [ ] **Step 2: Extend the types** — add `multi_issue: boolean` to `IncidentTicketRow`, `group_cosign: { pending: boolean; approved: boolean }` to `IncidentDetail`, and the two count fields to `ResolveIncidentResult` if not present.

- [ ] **Step 3: Verify it compiles** — `cd frontend && npx tsc --noEmit` (or `npm run lint`) → no type errors.

- [ ] **Step 4: Commit** `git commit -m "feat(web/api): group four-eyes request + multi_issue/co-sign types"`

---

### Task 3: incident detail — group-resolve card + multi-issue flags

**Files:**
- Create: `frontend/src/app/(app)/incidents/[id]/GroupResolveCard.tsx` (client component)
- Modify: `frontend/src/app/(app)/incidents/[id]/actions.ts` (+ `raiseGroupFourEyesAction`)
- Modify: `frontend/src/app/(app)/incidents/[id]/page.tsx` (render the card for `transaction_ref_overlap` incidents; flag multi-issue rows in the affected-tickets table)

**Interfaces:**
- Consumes: `requestGroupFourEyes`, `resolveIncident`, the new `group_cosign` + `multi_issue` fields.
- Produces: a co-sign-gated resolve UX; no new exported types.

- [ ] **Step 1: Add the server action** in `actions.ts`:
```typescript
export async function raiseGroupFourEyesAction(id: string) {
  "use server";
  try {
    await requestGroupFourEyes(id);
    revalidatePath(`/incidents/${id}`);
    return { ok: true as const };
  } catch (e) {
    return { ok: false as const, message: e instanceof Error ? e.message : "failed" };
  }
}
```
(Keep `resolveIncidentAction` as-is; it already calls `resolveIncident` + revalidates.)

- [ ] **Step 2: Build `GroupResolveCard.tsx`** (client) — props: `{ incidentId, cosign: {pending,approved}, openCount, hasMultiIssue }`. Renders the three states:
  - `!cosign.pending && !cosign.approved` → **"Request co-sign"** button → `raiseGroupFourEyesAction` (via `startTransition`).
  - `cosign.pending` → muted "Awaiting a second approver (4-eyes)" + a link to `/compliance/four-eyes`.
  - `cosign.approved` → the narrative textarea + **"Resolve group"** button → `resolveIncidentAction`; on success toast the result breakdown (`x resolved · y replied (still open) · z skipped`) and `router.refresh()`.
  Disable Resolve while pending / empty narrative / `openCount === 0`. Model the toast + `startTransition` exactly on the existing `ResolveIncidentButton.tsx`.

- [ ] **Step 3: Wire it into `page.tsx`** — when `incident.detection_method === "transaction_ref_overlap"` (or any group), render `<GroupResolveCard ...>` **instead of** the bare `ResolveIncidentButton` (which would 409 now). In the affected-tickets table, add a small `<Badge variant="warning">multi-issue · stays open</Badge>` on rows where `multi_issue` is true, so the supervisor sees pre-commit which tickets won't close. Keep the supervisor/compliance gate already used for `canResolve`.

- [ ] **Step 4: Sidebar (optional, 1 line)** — in `frontend/src/components/layout/Sidebar.tsx`, the existing **Incidents** link already covers groups; no new link needed. (Skip unless a dedicated filtered view is wanted later.)

- [ ] **Step 5: Verify** — `cd frontend && npm run lint && npm run build` → clean. Then manual click-through against the running stack: open a `transaction_ref_overlap` incident → Request co-sign → approve as supervisor in `/compliance/four-eyes` → Resolve group → see the resolved/replied-open/skipped breakdown; multi-issue rows show the badge and stay open.

- [ ] **Step 6: Commit** `git commit -m "feat(web): complaint-group resolve card (co-sign gated) + multi-issue flags"`

---

## Self-review notes
- **Spec coverage** (grouping design §2 group review/confirm): members + which-close-vs-open → Task 3 badges + result breakdown; raise co-sign → Tasks 2/3; resolve gated on approval → Task 3 states. The **soft semantic "candidate related" panel (§5.2 / v1.1)** is NOT in this plan — it needs the cross-customer Qdrant search first (separate plan).
- **Honest gaps:** Tasks 1 & 3 tell the implementer to read `handleGetIncident` / `ResolveIncidentButton` / api.ts helper names and mirror them — frontend + the incident GET handler weren't read line-for-line here, so exact field/helper names must be confirmed at implementation. All structural decisions (states, gating, the new fields, the SQL) are concrete.
- **Testing reality:** frontend has no unit harness, so Tasks 2–3 verify via `tsc`/`lint`/`build` + manual click-through; only Task 1 (gateway) carries a real-Postgres test.

## Out of scope (follow-on)
- v1.1 soft semantic "possibly related" candidate panel (cross-customer Qdrant search).
- A dedicated `/incidents/groups` filtered route (the existing `/incidents` already lists them).
