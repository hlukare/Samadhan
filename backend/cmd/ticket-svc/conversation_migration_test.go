package main

import (
	"context"
	"testing"
)

func TestMigration025Applied(t *testing.T) {
	pool, _ := testPool(t)
	ctx := context.Background()

	var ok bool
	if err := pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name='conversations')`).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("conversations table missing — apply migration 025")
	}

	var nullable string
	if err := pool.QueryRow(ctx,
		`SELECT is_nullable FROM information_schema.columns WHERE table_name='channel_touches' AND column_name='ticket_id'`).Scan(&nullable); err != nil {
		t.Fatal(err)
	}
	if nullable != "YES" {
		t.Fatalf("channel_touches.ticket_id should be nullable, got is_nullable=%s", nullable)
	}

	var orphans int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM channel_touches WHERE conversation_id IS NULL`).Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if orphans != 0 {
		t.Fatalf("backfill incomplete: %d touches without conversation_id", orphans)
	}
}
