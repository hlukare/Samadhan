package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
)

const _refPrefix = "test-refcluster-"

func refPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_PG_DSN")
	if dsn == "" {
		t.Skip("set TEST_PG_DSN to run against a real Postgres")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		// FK-safe: triage → tickets → customers, all scoped to this test's customers.
		_, _ = pool.Exec(bg, `DELETE FROM triage WHERE ticket_id IN
			(SELECT id FROM tickets WHERE customer_id IN
			 (SELECT id FROM customers WHERE created_via='test-refcluster'))`)
		_, _ = pool.Exec(bg, `DELETE FROM tickets WHERE customer_id IN
			(SELECT id FROM customers WHERE created_via='test-refcluster')`)
		_, _ = pool.Exec(bg, `DELETE FROM customers WHERE created_via='test-refcluster'`)
		pool.Close()
	})
	return pool
}

func refCustomer(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO customers (cif, name, is_stub, created_via) VALUES ($1,$2,false,'test-refcluster') RETURNING id`,
		"CIFREF-"+uuid.NewString()[:8], "Ref Customer").Scan(&id); err != nil {
		t.Fatalf("mk customer: %v", err)
	}
	return id
}

func seedRefTicket(t *testing.T, pool *pgxpool.Pool, cust uuid.UUID, city, ref, secondaryJSON string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO tickets (ticket_no, customer_id, status, opened_at, category, external_thread_id, geo_city)
		VALUES ($1,$2,'triaged',NOW(),'upi_dispute',$3,$4) RETURNING id`,
		"TEST-"+uuid.NewString()[:12], cust, _refPrefix+uuid.NewString(), city).Scan(&id); err != nil {
		t.Fatalf("seed ticket: %v", err)
	}
	cls := `{"category":"upi_dispute","secondary_intents":` + secondaryJSON +
		`,"entities":{"transaction_refs":["` + ref + `"]}}`
	if _, err := pool.Exec(ctx, `
		INSERT INTO triage (ticket_id, classification, confidence, rbi_reportable, detected_language,
		    model_name, model_version, prompt_version, provider, created_at)
		VALUES ($1,$2::jsonb,0.9,false,'en-IN','test','v1','t','test',NOW())`, id, cls); err != nil {
		t.Fatalf("seed triage: %v", err)
	}
	return id
}

func TestFindRefClusters_GroupsAcrossCustomers(t *testing.T) {
	pool := refPool(t)
	ctx := context.Background()
	cA := refCustomer(t, pool)
	cB := refCustomer(t, pool)
	ref := "RRN" + uuid.NewString()[:10]
	seedRefTicket(t, pool, cA, "Pune", ref, "[]")               // customer A, single-issue
	seedRefTicket(t, pool, cB, "Mumbai", ref, "[]")             // customer B, single-issue, same ref
	seedRefTicket(t, pool, cB, "Mumbai", ref, `["card_dispute"]`) // multi-issue → must be excluded

	nop := zerolog.Nop()
	d := &detector{pool: pool, logger: &nop, cfg: config{scanWindow: time.Hour, threshold: 2}}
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
		t.Fatalf("detectionMethod = %q, want transaction_ref_overlap", got.detectionMethod)
	}
	if len(got.ticketIDs) != 2 {
		t.Fatalf("want 2 single-issue tickets (multi-issue excluded), got %d", len(got.ticketIDs))
	}
}

// The LLM extracts the same reference inconsistently ("RRN 600..." vs "600...").
// Normalization must collapse those variants into one group.
func TestFindRefClusters_NormalizesRefVariants(t *testing.T) {
	pool := refPool(t)
	ctx := context.Background()
	cA := refCustomer(t, pool)
	cB := refCustomer(t, pool)
	digits := "600" + uuid.NewString()[:9]
	seedRefTicket(t, pool, cA, "Pune", "RRN "+digits, "[]") // labelled + spaced
	seedRefTicket(t, pool, cB, "Mumbai", digits, "[]")      // bare

	nop := zerolog.Nop()
	d := &detector{pool: pool, logger: &nop, cfg: config{scanWindow: time.Hour, threshold: 2}}
	clusters, err := d.findRefClusters(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var matched int
	for _, c := range clusters {
		if strings.Contains(strings.ToUpper(strings.ReplaceAll(c.refKey, " ", "")), strings.ToUpper(digits)) {
			matched++
			if len(c.ticketIDs) != 2 {
				t.Fatalf("ref variants must group into one cluster of 2, got %d", len(c.ticketIDs))
			}
		}
	}
	if matched != 1 {
		t.Fatalf("want exactly 1 normalized cluster for %s, got %d", digits, matched)
	}
}

func TestFindRefClusters_SingleCustomerNoGroup(t *testing.T) {
	pool := refPool(t)
	ctx := context.Background()
	cA := refCustomer(t, pool)
	ref := "RRN" + uuid.NewString()[:10]
	seedRefTicket(t, pool, cA, "Pune", ref, "[]")
	seedRefTicket(t, pool, cA, "Pune", ref, "[]") // same customer twice → below distinct-customer threshold

	nop := zerolog.Nop()
	d := &detector{pool: pool, logger: &nop, cfg: config{scanWindow: time.Hour, threshold: 2}}
	clusters, err := d.findRefClusters(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range clusters {
		if c.refKey == ref {
			t.Fatalf("one customer must not form a cross-customer group (ref %s)", ref)
		}
	}
}
