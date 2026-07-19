package main

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func seedIncidentGR(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO incidents (severity, status, detection_method, affected_category, detected_at, affected_ticket_count)
		VALUES ('P2','open','transaction_ref_overlap','upi_dispute',NOW(),0) RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("seed incident: %v", err)
	}
	return id
}

func grCustomer(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO customers (cif, name, is_stub, created_via) VALUES ($1,$2,false,'test-groupresolve') RETURNING id`,
		"CIFGR-"+uuid.NewString()[:8], "GR "+uuid.NewString()[:4]).Scan(&id); err != nil {
		t.Fatalf("mk customer: %v", err)
	}
	return id
}

func seedGRTicket(t *testing.T, pool *pgxpool.Pool, cust, incident uuid.UUID, category, secondaryJSON, status string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO tickets (ticket_no, customer_id, status, opened_at, category, incident_id, external_thread_id)
		VALUES ($1,$2,$3,NOW(),$4,$5,$6) RETURNING id`,
		"TEST-"+uuid.NewString()[:12], cust, status, category, incident, "test-groupresolve-"+uuid.NewString()).Scan(&id); err != nil {
		t.Fatalf("seed ticket: %v", err)
	}
	cls := `{"category":"` + category + `","secondary_intents":` + secondaryJSON + `}`
	if _, err := pool.Exec(ctx, `
		INSERT INTO triage (ticket_id, classification, confidence, rbi_reportable, detected_language,
		    model_name, model_version, prompt_version, provider, created_at)
		VALUES ($1,$2::jsonb,0.9,false,'en-IN','test','v1','t','test',NOW())`, id, cls); err != nil {
		t.Fatalf("seed triage: %v", err)
	}
	return id
}

func approveGroupFE(t *testing.T, pool *pgxpool.Pool, incident uuid.UUID) {
	t.Helper()
	maker := seededUserID(t, pool, "agent")
	checker := seededUserID(t, pool, "supervisor")
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO four_eyes_requests (incident_id, action_type, status, requested_by, approver_id, approved_at)
		VALUES ($1,'bulk_group_reply','approved',$2,$3,NOW())`, incident, maker, checker); err != nil {
		t.Fatalf("approve group FE: %v", err)
	}
}

func TestGroupResolvePlan_Guards(t *testing.T) {
	pool := feGroupPool(t)
	ctx := context.Background()
	inc := seedIncidentGR(t, pool)
	s := seedGRTicket(t, pool, grCustomer(t, pool), inc, "upi_dispute", "[]", "triaged")
	m := seedGRTicket(t, pool, grCustomer(t, pool), inc, "upi_dispute", `["card_dispute"]`, "triaged")
	_ = seedGRTicket(t, pool, grCustomer(t, pool), inc, "upi_dispute", "[]", "resolved") // already actioned → excluded

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM triage WHERE ticket_id IN (SELECT id FROM tickets WHERE incident_id=$1)`, inc)
		_, _ = pool.Exec(ctx, `DELETE FROM tickets WHERE incident_id=$1`, inc)
		_, _ = pool.Exec(ctx, `DELETE FROM incidents WHERE id=$1`, inc) // cascades four_eyes_requests
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE created_via='test-groupresolve'`)
	})

	// 1. No approved four-eyes → blocked.
	plan, err := planGroupResolve(ctx, pool, inc.String())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.blockedReason, "four-eyes") {
		t.Fatalf("want four-eyes block, got %q", plan.blockedReason)
	}

	// 2. Approved four-eyes → unblocked; members are S + M (R excluded); M is multi-issue.
	approveGroupFE(t, pool, inc)
	plan, err = planGroupResolve(ctx, pool, inc.String())
	if err != nil {
		t.Fatal(err)
	}
	if plan.blockedReason != "" {
		t.Fatalf("unexpected block: %q", plan.blockedReason)
	}
	if len(plan.members) != 2 {
		t.Fatalf("want 2 members (single + multi; resolved excluded), got %d", len(plan.members))
	}
	var sM, mM *resolveMember
	for i := range plan.members {
		switch plan.members[i].id {
		case s.String():
			sM = &plan.members[i]
		case m.String():
			mM = &plan.members[i]
		}
	}
	if sM == nil || mM == nil {
		t.Fatal("both S and M should be members")
	}
	if sM.multiIssue {
		t.Fatal("S must be single-issue")
	}
	if !mM.multiIssue {
		t.Fatal("M must be multi-issue (so it is replied-but-never-closed)")
	}

	// 3. A fraud member → blocked (never bulk-resolved), even with four-eyes approved.
	_ = seedGRTicket(t, pool, grCustomer(t, pool), inc, "fraud_suspected", "[]", "triaged")
	plan, err = planGroupResolve(ctx, pool, inc.String())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.blockedReason, "fraud") {
		t.Fatalf("want fraud block, got %q", plan.blockedReason)
	}
}

func TestPersonalizedBody_NoLeak(t *testing.T) {
	body := personalizedBody("Asha Rao", "SAM-2026-000111", "The UPI outage has been fixed.")
	for _, want := range []string{"Asha Rao", "SAM-2026-000111", "The UPI outage has been fixed."} {
		if !strings.Contains(body, want) {
			t.Fatalf("body must contain %q", want)
		}
	}
	if strings.Contains(body, "Bhuvan") {
		t.Fatal("a reply must never contain another customer's name (PII-leak guard)")
	}
}
