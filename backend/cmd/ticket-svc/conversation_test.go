package main

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestResolveOrCreateConversation_ReusesWithinWindow(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	cust := uuid.MustParse(customer)
	thread := _matPrefix + uuid.NewString()

	id1, err := resolveOrCreateConversation(ctx, pool, cust, "telegram", &thread)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := resolveOrCreateConversation(ctx, pool, cust, "telegram", &thread)
	if err != nil {
		t.Fatal(err)
	}
	if id1 != id2 {
		t.Fatalf("expected the same conversation reused within the window, got %s and %s", id1, id2)
	}
	// Different channel → different conversation (per-channel isolation).
	id3, err := resolveOrCreateConversation(ctx, pool, cust, "email", &thread)
	if err != nil {
		t.Fatal(err)
	}
	if id3 == id1 {
		t.Fatal("email must be a separate conversation from telegram")
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM conversations WHERE id = ANY($1)", []uuid.UUID{id1, id3})
	})
}

func TestRecordConversationTouch_IsTicketless(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	cust := uuid.MustParse(customer)
	thread := _matPrefix + uuid.NewString()

	convo, err := resolveOrCreateConversation(ctx, pool, cust, "telegram", &thread)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, "DELETE FROM conversations WHERE id=$1", convo) })

	touchID, err := recordConversationTouch(ctx, pool, convo, "telegram", "in", "hi", &thread, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	var ticketID *uuid.UUID
	var gotConvo uuid.UUID
	if err := pool.QueryRow(ctx,
		"SELECT ticket_id, conversation_id FROM channel_touches WHERE id=$1", touchID).Scan(&ticketID, &gotConvo); err != nil {
		t.Fatal(err)
	}
	if ticketID != nil {
		t.Fatalf("expected a ticketless touch, got ticket_id=%v", ticketID)
	}
	if gotConvo != convo {
		t.Fatalf("touch attached to wrong conversation: got %s want %s", gotConvo, convo)
	}
}
