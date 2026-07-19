package main

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func feGroupPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_PG_DSN")
	if dsn == "" {
		t.Skip("set TEST_PG_DSN to run against a real Postgres")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func seededUserID(t *testing.T, pool *pgxpool.Pool, username string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(),
		`SELECT id FROM users WHERE username=$1 LIMIT 1`, username).Scan(&id); err != nil {
		t.Fatalf("seeded user %q: %v", username, err)
	}
	return id
}

func TestGroupFourEyes_PendingAndCosign(t *testing.T) {
	pool := feGroupPool(t)
	ctx := context.Background()
	agent := seededUserID(t, pool, "agent")
	supervisor := seededUserID(t, pool, "supervisor")

	var incidentID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO incidents (severity, status, detection_method, affected_category, detected_at, affected_ticket_count)
		VALUES ('P2','open','transaction_ref_overlap','upi_dispute',NOW(),0) RETURNING id`).Scan(&incidentID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM four_eyes_requests WHERE incident_id=$1", incidentID)
		_, _ = pool.Exec(ctx, "DELETE FROM incidents WHERE id=$1", incidentID)
	})

	// A group-scoped request: incident_id set, ticket_id NULL.
	var reqID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO four_eyes_requests (incident_id, action_type, requested_by)
		VALUES ($1,'bulk_group_reply',$2) RETURNING id`, incidentID, agent).Scan(&reqID); err != nil {
		t.Fatalf("insert group four-eyes (ticket_id must be nullable): %v", err)
	}

	if pend, err := hasPendingGroupFourEyes(ctx, pool, incidentID); err != nil || !pend {
		t.Fatalf("want pending=true, got %v err=%v", pend, err)
	}

	// Maker cannot self-approve (the four-eyes invariant: requested_by <> approver).
	tag, err := pool.Exec(ctx, `
		UPDATE four_eyes_requests SET status='approved', approver_id=$2, approved_at=NOW()
		 WHERE id=$1 AND status='pending' AND requested_by <> $2`, reqID, agent)
	if err != nil {
		t.Fatal(err)
	}
	if tag.RowsAffected() != 0 {
		t.Fatal("the maker must not be able to self-approve a bulk group reply")
	}

	// A different approver co-signs.
	tag, err = pool.Exec(ctx, `
		UPDATE four_eyes_requests SET status='approved', approver_id=$2, approved_at=NOW()
		 WHERE id=$1 AND status='pending' AND requested_by <> $2`, reqID, supervisor)
	if err != nil {
		t.Fatal(err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatalf("a different approver should co-sign; rows=%d", tag.RowsAffected())
	}

	if pend, err := hasPendingGroupFourEyes(ctx, pool, incidentID); err != nil || pend {
		t.Fatalf("want pending=false after approval, got %v err=%v", pend, err)
	}
}
