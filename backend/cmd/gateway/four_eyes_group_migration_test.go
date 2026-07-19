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
