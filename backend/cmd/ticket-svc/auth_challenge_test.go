package main

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Slice 3a auth/balance logic against a real Postgres (ops/test-svc-pg.sh).
// Reuses testPool from materialize_test.go (tickets cleaned by thread prefix;
// auth_challenges cascade). mock_accounts cleaned by source tag.

// authConversation creates a conversation to hang an OTP challenge on (the auth
// flow is conversation-scoped now — no ticket). Cleaned up per-test.
func authConversation(t *testing.T, pool *pgxpool.Pool, customerID string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	thread := _matPrefix + uuid.NewString()
	id, err := resolveOrCreateConversation(ctx, pool, uuid.MustParse(customerID), "telegram", &thread)
	if err != nil {
		t.Fatalf("create auth conversation: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, "DELETE FROM conversations WHERE id=$1", id) })
	return id
}

func seedAcct(t *testing.T, pool *pgxpool.Pool, cif, account string, paise int64) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx,
		`INSERT INTO mock_accounts (cif, account_number, balance_paise, source) VALUES ($1,$2,$3,'test-slice3')`,
		cif, account, paise); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM mock_accounts WHERE source='test-slice3'`) })
}

func testCIF() string { return "CIF-T-" + uuid.NewString()[:8] }

// mkCustomer inserts a non-stub customer + a phone identity (no per-helper
// cleanup — the test registers one FK-safe cleanup). Slice 3b: several customers
// may share a phone now.
func mkCustomer(t *testing.T, pool *pgxpool.Pool, cif, phone string) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := pool.QueryRow(ctx,
		`INSERT INTO customers (cif, name, is_stub, created_via) VALUES ($1,$2,false,'test-slice3') RETURNING id::text`,
		cif, "T "+cif).Scan(&id); err != nil {
		t.Fatalf("mk customer: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO identities (customer_id, type, value_enc, value_bidx, source)
		 VALUES ($1::uuid,'phone',
		         pgp_sym_encrypt($2, current_setting('app.enc_key')),
		         hmac($2, current_setting('app.enc_key'), 'sha256'),
		         'test-slice3')`,
		id, phone); err != nil {
		t.Fatalf("mk identity: %v", err)
	}
	return id
}

func TestAuthMultiCIFSharedPhone(t *testing.T) {
	pool, _ := testPool(t)
	ctx := context.Background()
	// FK-safe teardown (tickets RESTRICT customers): tickets → accounts → customers.
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM tickets WHERE customer_id IN (SELECT id FROM customers WHERE created_via='test-slice3')`)
		_, _ = pool.Exec(ctx, `DELETE FROM mock_accounts WHERE source='test-slice3'`)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE created_via='test-slice3'`)
	})

	phone := "9100" + uuid.NewString()[:9]
	cifA, cifB := testCIF(), testCIF()
	custA := mkCustomer(t, pool, cifA, phone) // two customers, ONE phone (3b)
	_ = mkCustomer(t, pool, cifB, phone)
	seedAcct(t, pool, cifA, "5000000001111", 100000)
	seedAcct(t, pool, cifB, "6000000002222", 200000)

	cifs, err := candidateCIFsForCustomer(ctx, pool, custA)
	if err != nil {
		t.Fatalf("candidate cifs: %v", err)
	}
	if len(cifs) != 2 {
		t.Fatalf("shared phone must surface both CIFs, got %d: %v", len(cifs), cifs)
	}

	cid := authConversation(t, pool, custA)
	if _, err := issueChallenge(ctx, pool, cid, "whatsapp", cifs, "222222", time.Now().Add(5*time.Minute), "balance", nil); err != nil {
		t.Fatalf("issue: %v", err)
	}
	ch, _ := loadLiveChallenge(ctx, pool, cid)
	status, bound, _ := submitOTP(ctx, pool, ch, "222222")
	if status != "advance" || bound != nil {
		t.Fatalf("shared-phone multi-CIF want advance (disambiguate), got %q", status)
	}
	ch2, _ := loadLiveChallenge(ctx, pool, cid)
	acc, ok, err := submitKnowledge(ctx, pool, ch2, "2222")
	if err != nil || !ok || acc.cif != cifB || acc.account != "6000000002222" {
		t.Fatalf("last-4 must bind customer B's account, got ok=%v acc=%+v err=%v", ok, acc, err)
	}
}

func TestAuthSingleAccountOTPVerifies(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	cif := testCIF()
	seedAcct(t, pool, cif, "9876500001234", 5231000) // ₹52,310.00
	cid := authConversation(t, pool, customer)
	if _, err := issueChallenge(ctx, pool, cid, "whatsapp", []string{cif}, "483920", time.Now().Add(5*time.Minute), "balance", nil); err != nil {
		t.Fatalf("issue: %v", err)
	}
	ch, err := loadLiveChallenge(ctx, pool, cid)
	if err != nil || ch == nil {
		t.Fatalf("load live: %v ch=%v", err, ch)
	}
	status, bound, err := submitOTP(ctx, pool, ch, "483920")
	if err != nil {
		t.Fatalf("submitOTP: %v", err)
	}
	if status != "verified" || bound == nil || bound.account != "9876500001234" || bound.balancePaise != 5231000 {
		t.Fatalf("want verified+bound 9876500001234/5231000, got status=%q bound=%+v", status, bound)
	}
}

func TestAuthMultiAccountNeedsKnowledge(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	cifA, cifB := testCIF(), testCIF()
	seedAcct(t, pool, cifA, "1111100001234", 1000)
	seedAcct(t, pool, cifB, "2222200005678", 2000)
	cid := authConversation(t, pool, customer)
	if _, err := issueChallenge(ctx, pool, cid, "whatsapp", []string{cifA, cifB}, "111111", time.Now().Add(5*time.Minute), "balance", nil); err != nil {
		t.Fatalf("issue: %v", err)
	}
	ch, _ := loadLiveChallenge(ctx, pool, cid)
	status, bound, err := submitOTP(ctx, pool, ch, "111111")
	if err != nil || status != "advance" || bound != nil {
		t.Fatalf("multi-account want advance, got status=%q bound=%+v err=%v", status, bound, err)
	}
	ch2, _ := loadLiveChallenge(ctx, pool, cid) // stage now 'knowledge'
	if ch2 == nil || ch2.stage != "knowledge" {
		t.Fatalf("want knowledge stage, got %+v", ch2)
	}
	acc, ok, err := submitKnowledge(ctx, pool, ch2, "5678")
	if err != nil || !ok || acc.account != "2222200005678" || acc.balancePaise != 2000 {
		t.Fatalf("want bind to ...5678/2000, got ok=%v acc=%+v err=%v", ok, acc, err)
	}
}

func TestAuthWrongOTPLocksOut(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	cif := testCIF()
	seedAcct(t, pool, cif, "3333300001234", 1)
	cid := authConversation(t, pool, customer)
	if _, err := issueChallenge(ctx, pool, cid, "whatsapp", []string{cif}, "999999", time.Now().Add(5*time.Minute), "balance", nil); err != nil {
		t.Fatalf("issue: %v", err)
	}
	for i := 1; i <= 3; i++ {
		ch, _ := loadLiveChallenge(ctx, pool, cid)
		if ch == nil {
			t.Fatalf("challenge gone at attempt %d", i)
		}
		status, _, _ := submitOTP(ctx, pool, ch, "000000")
		want := "retry"
		if i == 3 {
			want = "failed"
		}
		if status != want {
			t.Fatalf("attempt %d: want %q got %q", i, want, status)
		}
	}
	if ch, _ := loadLiveChallenge(ctx, pool, cid); ch != nil {
		t.Fatal("challenge must be failed (not live) after 3 wrong attempts")
	}
}

func TestAuthExpiredNotLive(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	cif := testCIF()
	seedAcct(t, pool, cif, "4444400001234", 1)
	cid := authConversation(t, pool, customer)
	if _, err := issueChallenge(ctx, pool, cid, "whatsapp", []string{cif}, "555555", time.Now().Add(-1*time.Minute), "balance", nil); err != nil {
		t.Fatalf("issue: %v", err)
	}
	ch, err := loadLiveChallenge(ctx, pool, cid)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if ch != nil {
		t.Fatal("an expired challenge must not be returned as live")
	}
}
