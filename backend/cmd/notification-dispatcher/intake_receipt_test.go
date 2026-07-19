package main

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestConversationExists(t *testing.T) {
	dsn := os.Getenv("TEST_PG_DSN")
	if dsn == "" {
		t.Skip("set TEST_PG_DSN to run against a real Postgres")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var cust uuid.UUID
	if err := pool.QueryRow(ctx,
		`INSERT INTO customers (cif, name, is_stub, created_via) VALUES ($1,'Intake T',false,'test-intake') RETURNING id`,
		"CIFIN-"+uuid.NewString()[:8]).Scan(&cust); err != nil {
		t.Fatal(err)
	}
	thread := "chat-" + uuid.NewString()[:8]
	if _, err := pool.Exec(ctx,
		`INSERT INTO conversations (customer_id, channel, external_thread_id, last_activity_at) VALUES ($1,'telegram',$2,NOW())`,
		cust, thread); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE customer_id=$1`, cust)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, cust)
	})

	if ok, err := conversationExists(ctx, pool, cust.String(), "telegram", thread); err != nil || !ok {
		t.Fatalf("same customer+channel+thread: want exists=true, got %v err=%v", ok, err)
	}
	if ok, err := conversationExists(ctx, pool, cust.String(), "telegram", "other-thread"); err != nil || ok {
		t.Fatalf("different thread: want exists=false, got %v err=%v", ok, err)
	}
	if ok, err := conversationExists(ctx, pool, cust.String(), "email", thread); err != nil || ok {
		t.Fatalf("different channel: want exists=false, got %v err=%v", ok, err)
	}
}

func TestEmailReplySubject(t *testing.T) {
	cases := []struct{ name string; meta map[string]any; want string }{
		{"original subject → Re: prefix", map[string]any{"subject": "Issues With UPI"}, "Re: Issues With UPI"},
		{"already Re: → unchanged", map[string]any{"subject": "Re: Issues With UPI"}, "Re: Issues With UPI"},
		{"whitespace trimmed", map[string]any{"subject": "  UPI failed  "}, "Re: UPI failed"},
		{"missing subject → generic", map[string]any{}, "Re: your message to Union Bank of India"},
		{"nil meta → generic", nil, "Re: your message to Union Bank of India"},
		{"non-string subject → generic", map[string]any{"subject": 42}, "Re: your message to Union Bank of India"},
	}
	for _, c := range cases {
		if got := emailReplySubject(c.meta); got != c.want {
			t.Errorf("%s: emailReplySubject(%v) = %q, want %q", c.name, c.meta, got, c.want)
		}
	}
}
