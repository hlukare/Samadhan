package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/enc"
)

const _matPrefix = "test-materialize-"

// testPool connects to TEST_PG_DSN or skips. Registers cleanup of all rows this
// test family creates (by external_thread_id prefix; channel_touches cascade).
func testPool(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	dsn := os.Getenv("TEST_PG_DSN")
	if dsn == "" {
		t.Skip("set TEST_PG_DSN to run against a real Postgres")
	}
	t.Setenv(enc.EnvVar, "test-enc-key-0123456789abcdef")
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	enc.InstallKey(cfg)
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	var customerID string
	if err := pool.QueryRow(context.Background(), "SELECT id::text FROM customers LIMIT 1").Scan(&customerID); err != nil {
		t.Fatalf("need a seeded customer row: %v", err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, "DELETE FROM tickets WHERE external_thread_id LIKE $1", _matPrefix+"%")
		// Conversations cascade their (ticketless) touches + auth_challenges.
		_, _ = pool.Exec(bg, "DELETE FROM conversations WHERE external_thread_id LIKE $1", _matPrefix+"%")
		pool.Close()
	})
	return pool, customerID
}

// convoFor resolves the conversation for a test (customer, channel, thread) so
// materialize() can link the ticket. Cleaned by testPool's thread-prefix sweep.
func convoFor(t *testing.T, pool *pgxpool.Pool, customerID, channel, thread string) uuid.UUID {
	t.Helper()
	id, err := resolveOrCreateConversation(context.Background(), pool, uuid.MustParse(customerID), channel, &thread)
	if err != nil {
		t.Fatalf("resolve conversation: %v", err)
	}
	return id
}

func classified(customerID, channel, content, thread, action, parent string) *events.ComplaintsClassifiedPayload {
	p := &events.ComplaintsClassifiedPayload{
		RawEventID:       uuid.NewString(),
		CustomerID:       customerID,
		Channel:          channel,
		ContentText:      content,
		ExternalThreadID: thread,
		DetectedLanguage: "en-IN",
		Confidence:       0.9,
		Classification: events.TriageClassification{
			Category: "account_query", PrimaryIntent: "account_query",
			Product: "savings_account", Severity: "P3", Sentiment: "neutral", ResolutionClass: "A",
		},
		ModelFingerprint: events.ModelFingerprint{ModelName: "test", ModelVersion: "v1", PromptVersion: "t.v1", Provider: "groq"},
	}
	if action != "" {
		p.MergeDecision = &events.MergeDecision{Action: action}
		if parent != "" {
			p.MergeDecision.ParentTicketID = &parent
		}
	}
	return p
}

func newMat(pool *pgxpool.Pool) *materializer {
	l := zerolog.Nop()
	return newMaterializer(pool, &l)
}

func TestMaterializeNew(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	thread := _matPrefix + uuid.NewString()
	convo := convoFor(t, pool, customer, "email", thread)
	res, err := newMat(pool).materialize(ctx, convo, classified(customer, "email", "my money is missing", thread, "", ""), time.Now().UTC())
	if err != nil {
		t.Fatalf("materialize: %v", err)
	}
	if !res.IsNew || res.Action != "new" {
		t.Fatalf("want new ticket, got action=%q isNew=%v", res.Action, res.IsNew)
	}
	var tickets, triage int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM tickets WHERE external_thread_id=$1", thread).Scan(&tickets)
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM triage tr JOIN tickets k ON k.id=tr.ticket_id WHERE k.external_thread_id=$1", thread).Scan(&triage)
	if tickets != 1 || triage != 1 {
		t.Fatalf("want 1 ticket + 1 triage row, got tickets=%d triage=%d", tickets, triage)
	}
}

func TestMaterializeAppendNoNewTicket(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	thread := _matPrefix + uuid.NewString()
	convo := convoFor(t, pool, customer, "email", thread)
	parent, err := newMat(pool).materialize(ctx, convo, classified(customer, "email", "first", thread, "", ""), time.Now().UTC())
	if err != nil {
		t.Fatalf("seed parent: %v", err)
	}
	res, err := newMat(pool).materialize(ctx, convo, classified(customer, "email", "any update?", thread, events.MergeActionMergeInto, parent.TicketID.String()), time.Now().UTC())
	if err != nil {
		t.Fatalf("materialize append: %v", err)
	}
	if res.IsNew || res.Action != "append" || res.TicketID != parent.TicketID {
		t.Fatalf("want append onto parent, got action=%q isNew=%v", res.Action, res.IsNew)
	}
	var tickets, inboundTouches int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM tickets WHERE external_thread_id=$1", thread).Scan(&tickets)
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM channel_touches WHERE ticket_id=$1 AND direction='in'", parent.TicketID).Scan(&inboundTouches)
	if tickets != 1 {
		t.Fatalf("append must NOT create a second ticket; got %d", tickets)
	}
	if inboundTouches != 2 {
		t.Fatalf("want 2 inbound touches on parent (original + follow-up), got %d", inboundTouches)
	}
}

func TestMaterializeReopen(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	thread := _matPrefix + uuid.NewString()
	convo := convoFor(t, pool, customer, "email", thread)
	var parentID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO tickets (ticket_no, customer_id, status, opened_at, external_thread_id, resolved_at, conversation_id)
		VALUES ($1,$2::uuid,'resolved', NOW()-interval '12 hours', $3, NOW()-interval '10 hours', $4)
		RETURNING id`,
		"TEST-"+uuid.NewString()[:12], customer, thread, convo).Scan(&parentID); err != nil {
		t.Fatalf("seed resolved parent: %v", err)
	}
	res, err := newMat(pool).materialize(ctx, convo, classified(customer, "email", "still not fixed", thread, events.MergeActionReopen, parentID.String()), time.Now().UTC())
	if err != nil {
		t.Fatalf("materialize reopen: %v", err)
	}
	if res.IsNew || res.Action != "reopen" || res.TicketID != parentID {
		t.Fatalf("want reopen of parent, got action=%q isNew=%v", res.Action, res.IsNew)
	}
	var status string
	_ = pool.QueryRow(ctx, "SELECT status FROM tickets WHERE id=$1", parentID).Scan(&status)
	if status != "triaged" {
		t.Fatalf("reopened ticket should be back in the active pool ('triaged'), got %q", status)
	}
}

// TestAppendInboundTouch verifies the reorder's "append instead of create" path
// against a REAL Postgres (no DB mocks; CLAUDE.md). Skips unless TEST_PG_DSN is
// set, so `make test` stays green without a DB.
//
//	TEST_PG_DSN="postgresql://samadhan:<pw>@localhost:15432/samadhan" \
//	  go test ./cmd/ticket-svc/ -run TestAppendInboundTouch -v
func TestAppendInboundTouch(t *testing.T) {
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

	// Use an existing customer to avoid the customer→branch FK chain.
	var customerID uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT id FROM customers LIMIT 1").Scan(&customerID); err != nil {
		t.Fatalf("need a seeded customer row: %v", err)
	}

	thread := "test-materialize-" + uuid.NewString()
	convo, err := resolveOrCreateConversation(ctx, pool, customerID, "telegram", &thread)
	if err != nil {
		t.Fatalf("resolve conversation: %v", err)
	}
	var ticketID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO tickets (ticket_no, customer_id, status, opened_at, external_thread_id, conversation_id)
		VALUES ($1, $2, 'open', NOW(), $3, $4) RETURNING id`,
		"TEST-"+uuid.NewString()[:12], customerID, thread, convo,
	).Scan(&ticketID); err != nil {
		t.Fatalf("insert host ticket: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM tickets WHERE id=$1", ticketID)
		_, _ = pool.Exec(ctx, "DELETE FROM conversations WHERE id=$1", convo)
	})

	touchID, err := appendInboundTouch(ctx, pool, ticketID, convo, "telegram", "any update?", &thread, nil, time.Now().UTC())
	if err != nil {
		t.Fatalf("appendInboundTouch: %v", err)
	}
	if touchID == uuid.Nil {
		t.Fatal("got nil touch id")
	}

	// The inbound message landed on the EXISTING ticket — and no new ticket was
	// created for this thread (the whole point of the reorder).
	var touches int
	if err := pool.QueryRow(ctx,
		"SELECT count(*) FROM channel_touches WHERE ticket_id=$1 AND direction='in'", ticketID,
	).Scan(&touches); err != nil {
		t.Fatal(err)
	}
	if touches != 1 {
		t.Fatalf("want 1 inbound touch on the ticket, got %d", touches)
	}

	var tickets int
	if err := pool.QueryRow(ctx,
		"SELECT count(*) FROM tickets WHERE external_thread_id=$1", thread,
	).Scan(&tickets); err != nil {
		t.Fatal(err)
	}
	if tickets != 1 {
		t.Fatalf("append must not create a second ticket; got %d for the thread", tickets)
	}
}
