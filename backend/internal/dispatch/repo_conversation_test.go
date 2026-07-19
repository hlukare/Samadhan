package dispatch

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestMarkSentStampsConversationID verifies an outbound grievance reply is
// mirrored to channel_touches carrying the ticket's conversation_id — so an
// agent's HITL resolution reply lands in the same chat thread as the customer's
// message. Real Postgres (TEST_PG_DSN), no DB mocks (CLAUDE.md).
func TestMarkSentStampsConversationID(t *testing.T) {
	dsn := os.Getenv("TEST_PG_DSN")
	if dsn == "" {
		t.Skip("set TEST_PG_DSN to run against a real Postgres")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()

	var customerID uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT id FROM customers LIMIT 1").Scan(&customerID); err != nil {
		t.Fatalf("need a seeded customer: %v", err)
	}

	var convoID uuid.UUID
	if err := pool.QueryRow(ctx,
		`INSERT INTO conversations (customer_id, channel) VALUES ($1,'telegram') RETURNING id`,
		customerID).Scan(&convoID); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}
	var ticketID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO tickets (ticket_no, customer_id, status, opened_at, conversation_id)
		VALUES ($1,$2,'open',NOW(),$3) RETURNING id`,
		"TEST-"+uuid.NewString()[:12], customerID, convoID).Scan(&ticketID); err != nil {
		t.Fatalf("seed ticket: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM tickets WHERE id=$1", ticketID)
		_, _ = pool.Exec(ctx, "DELETE FROM conversations WHERE id=$1", convoID)
	})

	var draftID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO draft_replies (ticket_id, body, language, channel, confidence, auto_send,
		    model_name, model_version, prompt_version, provider)
		VALUES ($1,'Your complaint is resolved.','en-IN','telegram',0.95,false,'agent','v1','test','agent')
		RETURNING id`, ticketID).Scan(&draftID); err != nil {
		t.Fatalf("seed draft: %v", err)
	}
	var outboundID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO outbound_messages (ticket_id, draft_id, channel, idempotency_key, status)
		VALUES ($1,$2,'telegram',$3,'queued') RETURNING id`,
		ticketID, draftID, uuid.NewString()).Scan(&outboundID); err != nil {
		t.Fatalf("seed outbound: %v", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	draft := &Draft{ID: draftID, TicketID: ticketID, Body: "Your complaint is resolved.", Language: "en-IN", Channel: "telegram", ModelName: "agent"}
	if err := markSent(ctx, tx, outboundID, draft, "ext-msg-1", "system", false); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("markSent: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}

	var gotConvo *uuid.UUID
	if err := pool.QueryRow(ctx,
		`SELECT conversation_id FROM channel_touches WHERE ticket_id=$1 AND direction='out'`,
		ticketID).Scan(&gotConvo); err != nil {
		t.Fatalf("read outbound touch: %v", err)
	}
	if gotConvo == nil || *gotConvo != convoID {
		t.Fatalf("outbound touch must carry the ticket's conversation_id %s, got %v", convoID, gotConvo)
	}
}

// TestLoadDraft_ThreadsOnDraftChannel: on a cross-channel-merged ticket (raised
// on Telegram, then unified with an Email touch), an EMAIL draft must thread
// under the email's Message-Id (the email inbound touch), NOT the ticket-level
// Telegram handle — else the reply lands as a new mail thread.
func TestLoadDraft_ThreadsOnDraftChannel(t *testing.T) {
	dsn := os.Getenv("TEST_PG_DSN")
	if dsn == "" {
		t.Skip("set TEST_PG_DSN to run against a real Postgres")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()

	var customerID uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT id FROM customers LIMIT 1").Scan(&customerID); err != nil {
		t.Fatalf("need a seeded customer: %v", err)
	}

	const tgHandle = "telegram-chat-99999"
	const emailMsgID = "<orig-email-msgid@example.com>"

	var convoID uuid.UUID
	if err := pool.QueryRow(ctx,
		`INSERT INTO conversations (customer_id, channel) VALUES ($1,'telegram') RETURNING id`,
		customerID).Scan(&convoID); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}

	// Ticket first raised on Telegram → ticket-level handle is the Telegram chat_id.
	var ticketID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO tickets (ticket_no, customer_id, status, opened_at, external_thread_id, conversation_id)
		VALUES ($1,$2,'open',NOW(),$3,$4) RETURNING id`,
		"TEST-"+uuid.NewString()[:12], customerID, tgHandle, convoID).Scan(&ticketID); err != nil {
		t.Fatalf("seed ticket: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM tickets WHERE id=$1", ticketID)
		_, _ = pool.Exec(ctx, "DELETE FROM conversations WHERE id=$1", convoID)
	})

	// Cross-channel unify: an EMAIL inbound touch carrying the customer's Message-Id.
	if _, err := pool.Exec(ctx, `
		INSERT INTO channel_touches (ticket_id, conversation_id, channel, direction, raw_content, received_at, external_thread_id)
		VALUES ($1,$2,'email','in','the same issue, via email',NOW(),$3)`,
		ticketID, convoID, emailMsgID); err != nil {
		t.Fatalf("seed email touch: %v", err)
	}

	var draftID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO draft_replies (ticket_id, body, language, channel, confidence, auto_send,
		    model_name, model_version, prompt_version, provider)
		VALUES ($1,'ack body','en-IN','email',1.0,true,'system-ack','v1','ack','system')
		RETURNING id`, ticketID).Scan(&draftID); err != nil {
		t.Fatalf("seed email draft: %v", err)
	}

	d, err := loadDraft(ctx, pool, draftID)
	if err != nil {
		t.Fatalf("loadDraft: %v", err)
	}
	if d.ThreadID != emailMsgID {
		t.Fatalf("email draft must thread on the email Message-Id %q (not the Telegram handle %q); got %q",
			emailMsgID, tgHandle, d.ThreadID)
	}
}
