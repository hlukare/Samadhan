# Related-Complaint Grouping (v1 backend) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Suggest cross-customer groups of related complaints (shared transaction-ref), and let a supervisor resolve a confirmed group at once — one personalized reply per ticket, gated by maker-checker, never harming multi-issue or fraud tickets.

**Architecture:** Reuse the existing `incidents` entity as the group (its `detection_method` enum already includes `transaction_ref_overlap`). A new pass in `cluster-detector` forms ref-based groups from single-issue tickets. The existing `incident_resolve` bulk-resolve is hardened (per-ticket personalized drafts, multi-issue exclusion, fraud/mixed-kind block, four-eyes gate). No new table.

**Tech Stack:** Go (cluster-detector, gateway), Postgres (golang-migrate), real-Postgres tests via `TEST_PG_DSN`.

## Global Constraints

- **Contracts-first:** edit `contracts/` before service code; run `make validate` after (the binding gate — `datamodel-codegen` is absent on host, so `make codegen` partial-fails; `make codegen-go` is fine). (CLAUDE.md rule 1)
- **Never hand-edit `*.gen.go`.** `backend/internal/contracts/events/events.go` is hand-written and may be edited.
- **trace_id everywhere** on logs/events/responses. (rule 5)
- **Real-Postgres tests only** (`TEST_PG_DSN=postgres://samadhan:$POSTGRES_PASSWORD@localhost:15432/samadhan`); DB mocks banned. (rule 7)
- **Migrations re-runnable** (`IF EXISTS`/`IF NOT EXISTS`); next file is `026_*`.
- **Commit after every task**, no Co-Authored-By trailer, on a feature branch.
- **Locked decisions:** group = `incidents`; strong signal = shared transaction-ref (threshold 2 distinct customers); multi-issue tickets are auto-excluded and never auto-closed; fraud/Class-C never bulk-resolved; mixed-kind groups blocked; four-eyes required on every bulk send; precision over recall.
- **Scope:** this plan is the **backend v1**. Out of scope here (separate plans): the frontend group view, and the **v1.1 soft semantic tier** (cross-customer Qdrant search + candidate panel).

---

### Task 1: Contracts + migration — four-eyes goes group-scoped

**Files:**
- Modify: `contracts/schema.sql` (the `four_eyes_requests` block — `action_type` CHECK, `ticket_id` nullability, add `incident_id`)
- Create: `backend/migrations/026_four_eyes_group.up.sql`
- Create: `backend/migrations/026_four_eyes_group.down.sql`
- Test: `backend/cmd/gateway/four_eyes_group_migration_test.go`

**Interfaces:**
- Produces: `four_eyes_requests` now accepts `action_type='bulk_group_reply'`, `ticket_id` is nullable, and `incident_id UUID REFERENCES incidents(id)` exists, with `CHECK (ticket_id IS NOT NULL OR incident_id IS NOT NULL)`. A bulk co-sign is scoped to a group via `incident_id`.

- [ ] **Step 1: Edit `contracts/schema.sql`** — in the `four_eyes_requests` table, replace the `ticket_id` line and the `action_type` CHECK, and add `incident_id` + a scope CHECK:
```sql
    ticket_id       UUID REFERENCES tickets(id) ON DELETE CASCADE,        -- nullable: a bulk request is group-scoped
    incident_id     UUID REFERENCES incidents(id) ON DELETE CASCADE,      -- set for action_type='bulk_group_reply'
    action_type     VARCHAR(40) NOT NULL
                    CHECK (action_type IN (
                        'manual_merge_override','close_without_reply',
                        'audit_redaction_edit','large_refund','class_b_auto_send_borderline',
                        'bulk_group_reply')),
```
and after the table's columns add a table-level constraint:
```sql
    CONSTRAINT four_eyes_scope_chk CHECK (ticket_id IS NOT NULL OR incident_id IS NOT NULL)
```

- [ ] **Step 2: Write `026_four_eyes_group.up.sql`**
```sql
ALTER TABLE four_eyes_requests DROP CONSTRAINT IF EXISTS four_eyes_requests_action_type_check;
ALTER TABLE four_eyes_requests ADD  CONSTRAINT four_eyes_requests_action_type_check
  CHECK (action_type IN ('manual_merge_override','close_without_reply','audit_redaction_edit',
                         'large_refund','class_b_auto_send_borderline','bulk_group_reply'));
ALTER TABLE four_eyes_requests ALTER COLUMN ticket_id DROP NOT NULL;
ALTER TABLE four_eyes_requests ADD COLUMN IF NOT EXISTS incident_id UUID REFERENCES incidents(id) ON DELETE CASCADE;
ALTER TABLE four_eyes_requests DROP CONSTRAINT IF EXISTS four_eyes_scope_chk;
ALTER TABLE four_eyes_requests ADD  CONSTRAINT four_eyes_scope_chk CHECK (ticket_id IS NOT NULL OR incident_id IS NOT NULL);
```

- [ ] **Step 3: Write `026_four_eyes_group.down.sql`**
```sql
ALTER TABLE four_eyes_requests DROP CONSTRAINT IF EXISTS four_eyes_scope_chk;
ALTER TABLE four_eyes_requests DROP COLUMN IF EXISTS incident_id;
ALTER TABLE four_eyes_requests ALTER COLUMN ticket_id SET NOT NULL;
ALTER TABLE four_eyes_requests DROP CONSTRAINT IF EXISTS four_eyes_requests_action_type_check;
ALTER TABLE four_eyes_requests ADD  CONSTRAINT four_eyes_requests_action_type_check
  CHECK (action_type IN ('manual_merge_override','close_without_reply','audit_redaction_edit',
                         'large_refund','class_b_auto_send_borderline'));
```

- [ ] **Step 4: Apply to the test DB**

Run: `docker compose exec -T postgres psql -U samadhan -d samadhan -v ON_ERROR_STOP=1 -f - < backend/migrations/026_four_eyes_group.up.sql`
Expected: `ALTER TABLE` lines, no error.

- [ ] **Step 5: Write the migration test** `backend/cmd/gateway/four_eyes_group_migration_test.go`
```go
package main

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMigration026FourEyesGroup(t *testing.T) {
	dsn := os.Getenv("TEST_PG_DSN")
	if dsn == "" {
		t.Skip("set TEST_PG_DSN")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var nullable string
	if err := pool.QueryRow(ctx,
		`SELECT is_nullable FROM information_schema.columns
		  WHERE table_name='four_eyes_requests' AND column_name='ticket_id'`).Scan(&nullable); err != nil {
		t.Fatal(err)
	}
	if nullable != "YES" {
		t.Fatalf("four_eyes_requests.ticket_id should be nullable, got %s", nullable)
	}
	var hasIncident bool
	if err := pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.columns
		  WHERE table_name='four_eyes_requests' AND column_name='incident_id')`).Scan(&hasIncident); err != nil {
		t.Fatal(err)
	}
	if !hasIncident {
		t.Fatal("four_eyes_requests.incident_id missing — apply migration 026")
	}
}
```

- [ ] **Step 6: Run it** — `cd backend && TEST_PG_DSN=... go test ./cmd/gateway/ -run TestMigration026FourEyesGroup -v` → PASS

- [ ] **Step 7: Validate + commit**
```bash
make validate
git add contracts/schema.sql backend/migrations/026_four_eyes_group.up.sql backend/migrations/026_four_eyes_group.down.sql backend/cmd/gateway/four_eyes_group_migration_test.go
git commit -m "feat(contracts): four_eyes_requests group-scoped (bulk_group_reply, nullable ticket_id, incident_id)"
```

---

### Task 2: cluster-detector — transaction-ref grouping pass

**Files:**
- Modify: `backend/cmd/cluster-detector/main.go` (add `detectionMethod`/`refKey` to the `cluster` struct; add `findRefClusters`; call it from `scan`; thread `detection_method` through `attachOrCreateIncident`'s INSERT)
- Test: `backend/cmd/cluster-detector/ref_cluster_test.go`

**Interfaces:**
- Consumes: `triage.classification->'entities'->'transaction_refs'` (JSONB string array), `triage.classification->'secondary_intents'` (JSONB array — empty ⇒ single-issue).
- Produces: `findRefClusters(ctx) ([]cluster, error)` — clusters of **single-issue** tickets sharing a transaction-ref across **≥2 distinct customers** within the scan window; each `cluster` has `detectionMethod="transaction_ref_overlap"`. `attachOrCreateIncident` writes `incidents.detection_method` from `cluster.detectionMethod`.

- [ ] **Step 1: Write the failing test** `backend/cmd/cluster-detector/ref_cluster_test.go`

```go
package main

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const _refPrefix = "test-refcluster-"

// seeds a complaint ticket + triage carrying transaction_refs + secondary_intents.
func seedRefTicket(t *testing.T, pool *pgxpool.Pool, custID, city, ref string, secondary string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO tickets (ticket_no, customer_id, status, opened_at, category, external_thread_id, geo_city)
		VALUES ($1,$2,'triaged',NOW(),'upi_dispute',$3,$4) RETURNING id`,
		"TEST-"+uuid.NewString()[:12], custID, _refPrefix+uuid.NewString(), city).Scan(&id); err != nil {
		t.Fatalf("seed ticket: %v", err)
	}
	cls := `{"category":"upi_dispute","secondary_intents":` + secondary +
		`,"entities":{"transaction_refs":["` + ref + `"]}}`
	if _, err := pool.Exec(ctx, `
		INSERT INTO triage (ticket_id, classification, confidence, detected_language, model_name, model_version, prompt_version, provider, created_at)
		VALUES ($1,$2::jsonb,0.9,'en-IN','test','v1','t','test',NOW())`, id, cls); err != nil {
		t.Fatalf("seed triage: %v", err)
	}
	return id
}

func TestFindRefClusters_GroupsAcrossCustomers(t *testing.T) {
	pool, _ := refTestPool(t) // see Step 3 helper
	ctx := context.Background()
	cA, cB := twoCustomers(t, pool)
	ref := "RRN-" + uuid.NewString()[:10]
	tA := seedRefTicket(t, pool, cA, "Pune", ref, "[]")
	tB := seedRefTicket(t, pool, cB, "Mumbai", ref, "[]")           // same ref, different customer + city
	tMulti := seedRefTicket(t, pool, cB, "Mumbai", ref, `["card_dispute"]`) // multi-issue → excluded
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM tickets WHERE id = ANY($1)", []uuid.UUID{tA, tB, tMulti})
	})

	d := &detector{pool: pool, window: "1 hour", threshold: 2}
	clusters, err := d.findRefClusters(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got *cluster
	for i := range clusters {
		if clusters[i].refKey == ref {
			got = &clusters[i]
		}
	}
	if got == nil {
		t.Fatalf("expected a ref cluster for %s", ref)
	}
	if got.detectionMethod != "transaction_ref_overlap" {
		t.Fatalf("detectionMethod = %q", got.detectionMethod)
	}
	if len(got.ticketIDs) != 2 {
		t.Fatalf("want 2 single-issue tickets (multi-issue excluded), got %d", len(got.ticketIDs))
	}
}
```
(Helpers `refTestPool`, `twoCustomers` mirror the existing test setup in this package / `materialize_test.go` — a pool from `TEST_PG_DSN` and two `customers` rows created with `created_via='test-refcluster'`, cleaned up. Reuse the package's existing helpers if present; otherwise add them in this file.)

- [ ] **Step 2: Run it** — `cd backend && TEST_PG_DSN=... go test ./cmd/cluster-detector/ -run TestFindRefClusters -v` → FAIL (undefined: findRefClusters / cluster.refKey).

- [ ] **Step 3: Add fields to the `cluster` struct** (near line 175) — `refKey string` and `detectionMethod string`. Default existing geo clusters to `detectionMethod="geo_time_cluster"` where they're built in `findClusters`.

- [ ] **Step 4: Implement `findRefClusters`** (add after `findClusters`):
```go
// findRefClusters groups SINGLE-ISSUE tickets that cite the same transaction
// reference across ≥ threshold distinct customers within the scan window. A
// shared RRN/UTR is high-precision, so threshold can be as low as 2.
func (d *detector) findRefClusters(ctx context.Context) ([]cluster, error) {
	rows, err := d.pool.Query(ctx, `
		WITH refs AS (
		  SELECT t.id AS ticket_id, t.customer_id, t.category, t.product, t.geo_city, t.geo_state, t.opened_at,
		         jsonb_array_elements_text(tr.classification->'entities'->'transaction_refs') AS ref
		    FROM tickets t JOIN triage tr ON tr.ticket_id = t.id
		   WHERE t.incident_id IS NULL AND t.deleted_at IS NULL AND t.parent_ticket_id IS NULL
		     AND t.status NOT IN ('merged','closed','resolved','withdrawn','rejected')
		     AND jsonb_array_length(COALESCE(tr.classification->'entities'->'transaction_refs','[]'::jsonb)) > 0
		     AND jsonb_array_length(COALESCE(tr.classification->'secondary_intents','[]'::jsonb)) = 0
		     AND t.opened_at >= NOW() - ($1)::interval
		)
		SELECT ref,
		       array_agg(ticket_id ORDER BY opened_at) AS ticket_ids,
		       (array_agg(category))[1] AS category,
		       (array_agg(product))[1]  AS product,
		       (array_agg(geo_city))[1] AS geo_city,
		       (array_agg(geo_state))[1] AS geo_state,
		       min(opened_at) AS first_opened_at
		  FROM refs
		 GROUP BY ref
		HAVING count(DISTINCT customer_id) >= $2`,
		d.window, d.threshold)
	if err != nil {
		return nil, fmt.Errorf("find ref clusters: %w", err)
	}
	defer rows.Close()
	var out []cluster
	for rows.Next() {
		var c cluster
		c.detectionMethod = "transaction_ref_overlap"
		if err := rows.Scan(&c.refKey, &c.ticketIDs, &c.category, &c.product,
			&c.geoCity, &c.geoState, &c.firstOpenedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
```
(Match the exact `cluster` field names already in the file — `geoCity`/`geoState`/`category`/`product`/`ticketIDs`/`firstOpenedAt`. Adjust scan targets to the real field names if they differ.)

- [ ] **Step 5: Call it from `scan`** — after the geo `findClusters` loop, run the same attach/publish loop over `findRefClusters` results. Reuse `attachOrCreateIncident` + `publishEvent`. Thread `cluster.detectionMethod` into the incident INSERT in `attachOrCreateIncident` (replace the hardcoded `'geo_time_cluster'` with `c.detectionMethod`), and into the existing-incident match (so ref clusters only match ref incidents). Record `refKey` in `incidents.root_cause_hypothesis` as `"shared transaction reference: <ref>"` so the group's reason is visible.

- [ ] **Step 6: Run** — `go test ./cmd/cluster-detector/ -run TestFindRefClusters -v` → PASS. Then `go test ./cmd/cluster-detector/...` → all PASS (geo path unbroken).

- [ ] **Step 7: Commit**
```bash
git add backend/cmd/cluster-detector/
git commit -m "feat(cluster-detector): transaction-ref grouping pass (single-issue, cross-customer, threshold 2)"
```

> **v1 limitation (note, don't fix):** ref clusters form from currently-unclustered tickets per tick; a late single arrival with an already-grouped ref isn't auto-attached (handled manually). Late-attach is a v1.1 item.

---

### Task 3: four-eyes — `bulk_group_reply` (group-scoped co-sign)

**Files:**
- Modify: `backend/cmd/gateway/four_eyes.go` (allow `bulk_group_reply`; accept a group-scoped request keyed on `incident_id`; the approve path is unchanged but must enforce requester ≠ approver)
- Add: a helper `hasPendingGroupFourEyes(ctx, pool, incidentID) (bool, error)` mirroring the existing `hasPendingFourEyes` but on `incident_id`
- Test: `backend/cmd/gateway/four_eyes_group_test.go`

**Interfaces:**
- Consumes: migration 026 (Task 1).
- Produces:
  - request path accepts `action_type="bulk_group_reply"` with `action_payload` `{incident_id, ticket_ids[], template_id}` and writes a row with `incident_id` set, `ticket_id` NULL.
  - `hasPendingGroupFourEyes(ctx, pool, incidentID uuid.UUID) (bool, error)` — true if an open `bulk_group_reply` exists for the incident. Consumed by Task 4's resolve gate.
  - approve/deny unchanged (`requested_by <> approver`, sets `status`,`approver_id`,`approved_at`).

- [ ] **Step 1: Add `"bulk_group_reply": true`** to the `fourEyesActions` map (the validation set near the top of `four_eyes.go`).

- [ ] **Step 2: Write the failing test** `backend/cmd/gateway/four_eyes_group_test.go` — create an incident, INSERT a `four_eyes_requests` row with `action_type='bulk_group_reply'`, `incident_id=<inc>`, `ticket_id=NULL`, `requested_by=<userA>`; assert `hasPendingGroupFourEyes` → true; approve as `<userB>`; assert it → false; assert approving as the requester is rejected. (Reuse a seeded `users` row id; `agent`/`supervisor` exist.)

- [ ] **Step 3: Implement `hasPendingGroupFourEyes`** (mirror `hasPendingFourEyes`, swap the predicate):
```go
func hasPendingGroupFourEyes(ctx context.Context, pool *pgxpool.Pool, incidentID uuid.UUID) (bool, error) {
	var n int
	err := pool.QueryRow(ctx,
		`SELECT count(*) FROM four_eyes_requests
		  WHERE incident_id = $1 AND action_type = 'bulk_group_reply' AND status = 'pending'`,
		incidentID).Scan(&n)
	return n > 0, err
}
```
Ensure the request-creation handler writes `incident_id` (from payload) and leaves `ticket_id` NULL for `bulk_group_reply` (the existing handler assumes `ticket_id` from the URL — add the group branch).

- [ ] **Step 4: Run** — `go test ./cmd/gateway/ -run TestFourEyesGroup -v` → PASS.

- [ ] **Step 5: Commit**
```bash
git add backend/cmd/gateway/four_eyes.go backend/cmd/gateway/four_eyes_group_test.go
git commit -m "feat(gateway): four-eyes bulk_group_reply (group-scoped co-sign)"
```

---

### Task 4: Harden resolve-at-once (multi-issue, fraud, mixed-kind, four-eyes, PII-safe)

**Files:**
- Modify: `backend/cmd/gateway/incident_resolve.go` (the `handleResolveIncident` flow + per-ticket draft generation)
- Test: `backend/cmd/gateway/incident_resolve_safety_test.go`

**Interfaces:**
- Consumes: `hasPendingGroupFourEyes` (Task 3); `incidents`/`tickets`/`triage` as today.
- Produces: a hardened resolve that (a) **requires** an approved `bulk_group_reply` four-eyes for the incident before dispatching; (b) **excludes** Class-C/fraud members and **blocks** if the group mixes fraud with non-fraud; (c) **never sets a multi-issue ticket to `resolved`** — it sends the reply and leaves it `triaged`/open with a flag; (d) builds each draft **only from that ticket's own row** (PII-safe). Returns `{tickets_resolved, tickets_replied_open, tickets_skipped, blocked_reason}`.

- [ ] **Step 1: Write the failing tests** `backend/cmd/gateway/incident_resolve_safety_test.go` — seed an incident with four linked tickets: single-issue dispute (S), multi-issue dispute (M, `secondary_intents=["card_dispute"]`), a fraud ticket (F, category `fraud_suspected`), and an already-resolved ticket (R). Cover:
  - **mixed-kind block:** with F present, resolve returns `blocked_reason` containing `"fraud"` and resolves nothing.
  - after removing F from the group: **S** ends `resolved`; **M** ends NOT `resolved` (still open) but has an outbound draft; **R** is skipped (counted in `tickets_skipped`).
  - **four-eyes gate:** without an approved `bulk_group_reply`, resolve returns `blocked_reason` containing `"four-eyes"`.
  - **PII-safe:** S's draft body never contains M's customer name/ticket-no.

- [ ] **Step 2: Run** — `go test ./cmd/gateway/ -run TestIncidentResolveSafety -v` → FAIL.

- [ ] **Step 3: Add the guards at the top of `handleResolveIncident`** (after loading the incident, before the fan-out):
```go
// Fraud / mixed-kind guard: a Class-C fraud is never bulk-resolved.
var fraudCount, totalOpen int
if err := pool.QueryRow(ctx, `
	SELECT count(*) FILTER (WHERE category = 'fraud_suspected'), count(*)
	  FROM tickets WHERE incident_id = $1 AND deleted_at IS NULL
	    AND status NOT IN ('resolved','closed','merged','withdrawn','rejected')`,
	incidentID).Scan(&fraudCount, &totalOpen); err != nil {
	httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
	return
}
if fraudCount > 0 {
	httpx.WriteError(w, http.StatusConflict, "blocked",
		"group contains fraud complaints — handle those individually, then bulk-resolve the rest")
	return
}

// Four-eyes gate: a bulk customer-facing send needs an approved co-sign.
pending, err := hasPendingGroupFourEyes(ctx, pool, incidentID)
if err != nil { httpx.WriteError(w, http.StatusInternalServerError, "internal", ""); return }
var approved bool
_ = pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM four_eyes_requests
	WHERE incident_id=$1 AND action_type='bulk_group_reply' AND status='approved')`, incidentID).Scan(&approved)
if pending || !approved {
	httpx.WriteError(w, http.StatusConflict, "blocked",
		"bulk send needs an approved four-eyes co-sign for this group")
	return
}
```

- [ ] **Step 4: Make the member query multi-issue-aware** — extend the "load open tickets" SELECT (incident_resolve.go) to also return, per ticket, whether it is multi-issue:
```sql
       jsonb_array_length(COALESCE(tr.classification->'secondary_intents','[]'::jsonb)) > 0 AS multi_issue
  ...  JOIN triage tr ON tr.ticket_id = t.id
```
Then in the fan-out: build the personalized draft **from this ticket's own fields only** (name, ticketNo, narrative). For `multi_issue` tickets, send the draft via `dispatchFinal(..., markFinal=false, ...)` (reply, no resolve) and tag the ticket (e.g. set `status` unchanged + write an `internal_notes` row "partially addressed by INC-…; open sub-issue"); for single-issue tickets, `markFinal=true` (resolve) as today. Count into `tickets_resolved` vs `tickets_replied_open`.

- [ ] **Step 5: Run** — `go test ./cmd/gateway/ -run TestIncidentResolveSafety -v` → PASS. Then `go test ./cmd/gateway/...` → all PASS.

- [ ] **Step 6: Commit**
```bash
git add backend/cmd/gateway/incident_resolve.go backend/cmd/gateway/incident_resolve_safety_test.go
git commit -m "feat(gateway): hardened group resolve — fraud/mixed-kind block, four-eyes gate, multi-issue never auto-closed, PII-safe drafts"
```

---

## Self-review notes
- **Spec coverage:** §5.1 ref grouping → Task 2; §6 multi-issue → Task 4 (exclude in detector Task 2 + never-close in resolve Task 4); §7 hardened resolve (four-eyes, fraud, mixed-kind, PII, skip) → Tasks 3+4; §8 schema deltas → Task 1. §5.2 soft semantic + frontend group view → **deferred (v1.1 / UI plan)**, called out in Global Constraints.
- **No new table** — reuses `incidents`.
- **Frontend** (group view, candidate panel, will-close-vs-stay-open preview) and **v1.1 semantic candidates** are follow-on plans; this backend v1 is independently testable via the gateway API + detector + DB.

## Follow-on plans (not this one)
1. **Frontend group view** — surface a group, its members (will-close vs reply-open), the shared signal, and a resolve action that first raises the `bulk_group_reply` four-eyes.
2. **v1.1 soft tier** — `ai-service` cross-customer Qdrant search (`find_related_cross_customer`) + a "possibly related" candidate panel the agent pulls into a group.
