package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
)

// fakePublisher captures published envelopes so router tests can assert on the
// ticketless replies without a live Kafka broker.
type fakePublisher struct{ sent []*events.Envelope }

func (f *fakePublisher) Publish(_ context.Context, _ string, e *events.Envelope) error {
	f.sent = append(f.sent, e)
	return nil
}

func (f *fakePublisher) reply(t *testing.T) events.ConversationReplyReadyPayload {
	t.Helper()
	for _, e := range f.sent {
		if p, ok := e.Payload.(events.ConversationReplyReadyPayload); ok {
			return p
		}
	}
	t.Fatal("no conversation.reply.ready published")
	return events.ConversationReplyReadyPayload{}
}

// autoReplies returns the bodies of every replies.ready with the given tag on a
// channel — used to assert cross-channel ack vs same-channel follow-up copy.
func (f *fakePublisher) autoReplies(channel, tag string) []string {
	var out []string
	for _, e := range f.sent {
		if p, ok := e.Payload.(events.RepliesReadyPayload); ok &&
			p.ModelFingerprint.PromptVersion == tag && p.Channel == channel {
			out = append(out, p.Body)
		}
	}
	return out
}

func ticketsForThread(t *testing.T, h *classifiedHandler, thread string) int {
	t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(),
		"SELECT count(*) FROM tickets WHERE external_thread_id=$1", thread).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func envFor() *events.Envelope {
	return &events.Envelope{EventID: uuid.NewString(), TraceID: uuid.NewString(), OccurredAt: time.Now().UTC()}
}

func TestRouter_Chitchat_NoTicket(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	fake := &fakePublisher{}
	l := zerolog.Nop()
	h := &classifiedHandler{
		pool: pool, producer: fake, logger: &l,
		mat:     newMaterializer(pool, &l),
		tickets: &handler{pool: pool, producer: fake, logger: &l},
		triage:  &triageHandler{pool: pool, logger: &l},
	}

	thread := _matPrefix + uuid.NewString()
	p := classified(customer, "telegram", "thanks!", thread, "", "")
	p.Kind = events.KindChitchat

	if err := h.handleClassified(ctx, p, envFor()); err != nil {
		t.Fatal(err)
	}
	if n := ticketsForThread(t, h, thread); n != 0 {
		t.Fatalf("chit-chat must not create a ticket, found %d", n)
	}
	if tag := fake.reply(t).Tag; tag != "chat" {
		t.Fatalf("want a system-chat reply, got tag=%q", tag)
	}
	// The inbound message was recorded as a ticketless conversation touch.
	var ticketless int
	_ = pool.QueryRow(ctx, `
		SELECT count(*) FROM channel_touches ct JOIN conversations c ON c.id=ct.conversation_id
		 WHERE c.external_thread_id=$1 AND ct.direction='in' AND ct.ticket_id IS NULL`, thread).Scan(&ticketless)
	if ticketless != 1 {
		t.Fatalf("want 1 ticketless inbound touch, got %d", ticketless)
	}
}

func TestRouter_Request_Deflect_NoTicket(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	fake := &fakePublisher{}
	l := zerolog.Nop()
	h := &classifiedHandler{
		pool: pool, producer: fake, logger: &l,
		mat:     newMaterializer(pool, &l),
		tickets: &handler{pool: pool, producer: fake, logger: &l},
		triage:  &triageHandler{pool: pool, logger: &l},
	}

	thread := _matPrefix + uuid.NewString()
	p := classified(customer, "telegram", "what are your branch hours?", thread, "", "")
	p.Kind = events.KindRequest
	p.Classification.PrimaryIntent = "branch_info" // not account-data → deflect, not OTP

	if err := h.handleClassified(ctx, p, envFor()); err != nil {
		t.Fatal(err)
	}
	if n := ticketsForThread(t, h, thread); n != 0 {
		t.Fatalf("a request must not create a ticket, found %d", n)
	}
	if tag := fake.reply(t).Tag; tag != "deflect" {
		t.Fatalf("want a deflect reply, got tag=%q", tag)
	}
}

func TestRouter_Request_AccountData_IssuesOTP_NoTicket(t *testing.T) {
	pool, _ := testPool(t)
	ctx := context.Background()
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE customer_id IN (SELECT id FROM customers WHERE created_via='test-slice3')`)
		_, _ = pool.Exec(ctx, `DELETE FROM mock_accounts WHERE source='test-slice3'`)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE created_via='test-slice3'`)
	})
	cif := testCIF()
	cust := mkCustomer(t, pool, cif, "9100"+uuid.NewString()[:9])
	seedAcct(t, pool, cif, "9000000001234", 12345)

	fake := &fakePublisher{}
	l := zerolog.Nop()
	h := &classifiedHandler{
		pool: pool, producer: fake, logger: &l,
		mat:     newMaterializer(pool, &l),
		tickets: &handler{pool: pool, producer: fake, logger: &l},
		triage:  &triageHandler{pool: pool, logger: &l},
	}

	thread := _matPrefix + uuid.NewString()
	p := classified(cust, "telegram", "what's my balance?", thread, "", "")
	p.Kind = events.KindRequest
	p.Classification.PrimaryIntent = "account_query"

	if err := h.handleClassified(ctx, p, envFor()); err != nil {
		t.Fatal(err)
	}
	if n := ticketsForThread(t, h, thread); n != 0 {
		t.Fatalf("account-data request must not create a ticket, found %d", n)
	}
	r := fake.reply(t)
	if r.Tag != "otp" {
		t.Fatalf("want an OTP prompt, got tag=%q", r.Tag)
	}
	// A live challenge exists on the conversation (ticketless).
	convoID := uuid.MustParse(r.ConversationID)
	if ch, _ := loadLiveChallenge(ctx, pool, convoID); ch == nil {
		t.Fatal("expected a live OTP challenge on the conversation")
	}
}

func TestIsNonBalanceAccountData(t *testing.T) {
	// These must deflect (never get a balance).
	for _, s := range []string{"what is my account number?", "send my statement", "what's my account no", "a/c number please", "ifsc code?", "cheque book request"} {
		if !isNonBalanceAccountData(s) {
			t.Errorf("isNonBalanceAccountData(%q) = false, want true", s)
		}
	}
	// These are balance questions (any phrasing) → must NOT match → get the balance.
	for _, s := range []string{"what is my balance?", "whats the money I have?", "whats the money I have in my bank account?", "how much do I have", "available funds"} {
		if isNonBalanceAccountData(s) {
			t.Errorf("isNonBalanceAccountData(%q) = true, want false", s)
		}
	}
}

// An account-data request that is NOT a balance question (e.g. "what's my
// account number") must DEFLECT — never run the verify→balance flow and answer
// with a balance.
func TestRouter_Request_AccountNumber_Deflects(t *testing.T) {
	pool, _ := testPool(t)
	ctx := context.Background()
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE customer_id IN (SELECT id FROM customers WHERE created_via='test-slice3')`)
		_, _ = pool.Exec(ctx, `DELETE FROM mock_accounts WHERE source='test-slice3'`)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE created_via='test-slice3'`)
	})
	cif := testCIF()
	cust := mkCustomer(t, pool, cif, "9100"+uuid.NewString()[:9])
	seedAcct(t, pool, cif, "9000000009999", 5000)

	fake := &fakePublisher{}
	l := zerolog.Nop()
	h := &classifiedHandler{
		pool: pool, producer: fake, logger: &l,
		mat:     newMaterializer(pool, &l),
		tickets: &handler{pool: pool, producer: fake, logger: &l},
		triage:  &triageHandler{pool: pool, logger: &l},
	}
	thread := _matPrefix + uuid.NewString()
	p := classified(cust, "telegram", "what is my account number?", thread, "", "")
	p.Kind = events.KindRequest
	p.Classification.PrimaryIntent = "account_query" // triage lumps it with balance

	if err := h.handleClassified(ctx, p, envFor()); err != nil {
		t.Fatal(err)
	}
	if n := ticketsForThread(t, h, thread); n != 0 {
		t.Fatalf("account-number request must not create a ticket, found %d", n)
	}
	if tag := fake.reply(t).Tag; tag != "deflect" {
		t.Fatalf("account-number must deflect (not OTP/balance), got tag=%q", tag)
	}
}

// A balance question phrased without the word "balance" ("money I have") must
// still run the verify→balance flow, not deflect.
func TestRouter_Request_MoneyPhrasing_IssuesOTP(t *testing.T) {
	pool, _ := testPool(t)
	ctx := context.Background()
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE customer_id IN (SELECT id FROM customers WHERE created_via='test-slice3')`)
		_, _ = pool.Exec(ctx, `DELETE FROM mock_accounts WHERE source='test-slice3'`)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE created_via='test-slice3'`)
	})
	cif := testCIF()
	cust := mkCustomer(t, pool, cif, "9100"+uuid.NewString()[:9])
	seedAcct(t, pool, cif, "9000000007777", 4242)

	fake := &fakePublisher{}
	l := zerolog.Nop()
	h := &classifiedHandler{
		pool: pool, producer: fake, logger: &l,
		mat:     newMaterializer(pool, &l),
		tickets: &handler{pool: pool, producer: fake, logger: &l},
		triage:  &triageHandler{pool: pool, logger: &l},
	}
	thread := _matPrefix + uuid.NewString()
	p := classified(cust, "telegram", "Whats the money I have in my bank account?", thread, "", "")
	p.Kind = events.KindRequest
	p.Classification.PrimaryIntent = "account_query"

	if err := h.handleClassified(ctx, p, envFor()); err != nil {
		t.Fatal(err)
	}
	if tag := fake.reply(t).Tag; tag != "otp" {
		t.Fatalf("a 'money I have' balance question must verify (OTP), got tag=%q", tag)
	}
}

// TestIsStatusIntent: the gate that routes a request to the status flow vs the
// account/deflect path. False positives would OTP-challenge ordinary requests.
func TestIsStatusIntent(t *testing.T) {
	yes := []string{
		"what's the status of my complaint?",
		"any update on my grievance",
		"track my complaint",
		"where is my complaint",
		"status of SAM-2026-000123",
		"SAM-2026-000123",
		"is my ticket resolved yet",
		"progress on my case",
	}
	for _, s := range yes {
		if !isStatusIntent(s) {
			t.Errorf("isStatusIntent(%q) = false, want true", s)
		}
	}
	no := []string{
		"what's my balance?",
		"update my email address",
		"what are your branch hours?",
		"I want to open an account",
	}
	for _, s := range no {
		if isStatusIntent(s) {
			t.Errorf("isStatusIntent(%q) = true, want false", s)
		}
	}
}

// seedStatusTicket inserts a ticket for the customer so a status check has
// something to disclose. resolved flips status + resolved_at.
func seedStatusTicket(t *testing.T, pool *pgxpool.Pool, customerID, ticketNo, category string, resolved bool) {
	t.Helper()
	ctx := context.Background()
	openedAt := time.Now().Add(-48 * time.Hour)
	status := "in_review"
	var resolvedAt *time.Time
	if resolved {
		status = "resolved"
		r := time.Now().Add(-1 * time.Hour) // after opened_at, satisfies tickets_check
		resolvedAt = &r
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tickets (ticket_no, customer_id, kind, category, status, opened_at, resolved_at, sla_resolution_deadline)
		VALUES ($1,$2::uuid,'complaint',$3,$4,$5,$6,$7)`,
		ticketNo, customerID, category, status, openedAt, resolvedAt, time.Now().Add(72*time.Hour)); err != nil {
		t.Fatalf("seed ticket: %v", err)
	}
}

func statusHandler(pool *pgxpool.Pool, fake *fakePublisher) *classifiedHandler {
	l := zerolog.Nop()
	return &classifiedHandler{
		pool: pool, producer: fake, logger: &l,
		mat:     newMaterializer(pool, &l),
		tickets: &handler{pool: pool, producer: fake, logger: &l},
		triage:  &triageHandler{pool: pool, logger: &l},
	}
}

// TestRouter_Request_Status_IssuesOTP_NoTicket: a status question from a known
// handle issues an OTP challenge (purpose='status') and creates no ticket.
func TestRouter_Request_Status_IssuesOTP_NoTicket(t *testing.T) {
	pool, _ := testPool(t)
	ctx := context.Background()
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM tickets WHERE customer_id IN (SELECT id FROM customers WHERE created_via='test-slice3')`)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE customer_id IN (SELECT id FROM customers WHERE created_via='test-slice3')`)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE created_via='test-slice3'`)
	})
	cust := mkCustomer(t, pool, testCIF(), "9100"+uuid.NewString()[:9])

	fake := &fakePublisher{}
	h := statusHandler(pool, fake)

	thread := _matPrefix + uuid.NewString()
	p := classified(cust, "telegram", "what's the status of my complaint?", thread, "", "")
	p.Kind = events.KindRequest

	if err := h.handleClassified(ctx, p, envFor()); err != nil {
		t.Fatal(err)
	}
	if n := ticketsForThread(t, h, thread); n != 0 {
		t.Fatalf("a status check must not create a ticket, found %d", n)
	}
	r := fake.reply(t)
	if r.Tag != "otp" {
		t.Fatalf("want an OTP prompt, got tag=%q", r.Tag)
	}
	ch, _ := loadLiveChallenge(ctx, pool, uuid.MustParse(r.ConversationID))
	if ch == nil || ch.purpose != "status" {
		t.Fatalf("want a live challenge with purpose=status, got %+v", ch)
	}
}

// TestRouter_Status_VerifyListsTickets: after a correct OTP, the status flow
// lists the customer's active tickets (open + recently resolved), ticketless.
func TestRouter_Status_VerifyListsTickets(t *testing.T) {
	pool, _ := testPool(t)
	ctx := context.Background()
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM tickets WHERE customer_id IN (SELECT id FROM customers WHERE created_via='test-slice3')`)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE customer_id IN (SELECT id FROM customers WHERE created_via='test-slice3')`)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE created_via='test-slice3'`)
	})
	cif := testCIF()
	cust := mkCustomer(t, pool, cif, "9100"+uuid.NewString()[:9])
	noOpen := fmt.Sprintf("SAM-2026-%06d", 100000+(time.Now().UnixNano()%800000))
	noResolved := fmt.Sprintf("SAM-2025-%06d", 100000+((time.Now().UnixNano()+1)%800000))
	seedStatusTicket(t, pool, cust, noOpen, "upi_dispute", false)
	seedStatusTicket(t, pool, cust, noResolved, "atm_dispute", true)

	cid := authConversation(t, pool, cust)
	if _, err := issueChallenge(ctx, pool, cid, "telegram", []string{cif}, "654321", time.Now().Add(otpTTL), "status", nil); err != nil {
		t.Fatalf("issue status challenge: %v", err)
	}
	ch, _ := loadLiveChallenge(ctx, pool, cid)
	if st, err := verifyOTPForStatus(ctx, pool, ch, "654321"); err != nil || st != "verified" {
		t.Fatalf("verifyOTPForStatus: st=%q err=%v", st, err)
	}

	fake := &fakePublisher{}
	h := statusHandler(pool, fake)
	p := classified(cust, "telegram", "", "", "", "")
	if err := h.answerStatus(ctx, ch, p, envFor()); err != nil {
		t.Fatalf("answerStatus: %v", err)
	}
	r := fake.reply(t)
	if r.Tag != "status" {
		t.Fatalf("want a status reply, got tag=%q", r.Tag)
	}
	for _, want := range []string{noOpen, noResolved, "UPI", "Resolved"} {
		if !strings.Contains(r.Body, want) {
			t.Errorf("status body missing %q\nbody: %s", want, r.Body)
		}
	}
}

// TestMaterialize_CrossChannelMerge: a customer's complaints unify into ONE
// ticket across channels (Ops Spec Case 4) — a same-customer merge_into is
// honored even when the parent is in a different conversation/channel. The guard
// only refuses a merge into a DIFFERENT customer's ticket.
func TestMaterialize_CrossChannelMerge(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()

	// T1 lodged on Telegram.
	tgThread := _matPrefix + uuid.NewString()
	c1 := convoFor(t, pool, customer, "telegram", tgThread)
	t1, err := newMat(pool).materialize(ctx, c1,
		classified(customer, "telegram", "money debited but the transfer failed", tgThread, "", ""), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if !t1.IsNew {
		t.Fatal("T1 should be a new ticket")
	}

	// Same customer, EMAIL channel, merge_into T1 → must APPEND to T1 (one ticket
	// across channels), not spawn a second ticket.
	emThread := _matPrefix + uuid.NewString()
	c2 := convoFor(t, pool, customer, "email", emThread)
	res, err := newMat(pool).materialize(ctx, c2,
		classified(customer, "email", "the same failed transfer, money still debited", emThread,
			events.MergeActionMergeInto, t1.TicketID.String()), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if res.IsNew || res.TicketID != t1.TicketID {
		t.Fatalf("same-customer cross-channel merge must append to T1; got isNew=%v id=%s (t1=%s)",
			res.IsNew, res.TicketID, t1.TicketID)
	}

	// A DIFFERENT customer must NOT be able to merge into T1 (anti-leak guard).
	var other string
	if err := pool.QueryRow(ctx,
		"SELECT id::text FROM customers WHERE id <> $1::uuid AND deleted_at IS NULL LIMIT 1",
		customer).Scan(&other); err != nil {
		t.Skipf("need a second customer for the cross-customer case: %v", err)
	}
	oThread := _matPrefix + uuid.NewString()
	co := convoFor(t, pool, other, "telegram", oThread)
	res2, err := newMat(pool).materialize(ctx, co,
		classified(other, "telegram", "money debited but the transfer failed", oThread,
			events.MergeActionMergeInto, t1.TicketID.String()), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if !res2.IsNew || res2.TicketID == t1.TicketID {
		t.Fatalf("cross-customer merge must be refused (own ticket); got isNew=%v id=%s (t1=%s)",
			res2.IsNew, res2.TicketID, t1.TicketID)
	}
}

// TestRouter_AbsorbedComplaint_Replies: a deduped complaint absorbed into an
// existing ticket still gets a reply — a new channel is told the unified
// reference + where it was first raised; a same-channel follow-up gets a genuine
// assurance (and is NOT re-acked).
func TestRouter_AbsorbedComplaint_Replies(t *testing.T) {
	pool, customer := testPool(t)
	ctx := context.Background()
	fake := &fakePublisher{}
	l := zerolog.Nop()
	h := &classifiedHandler{
		pool: pool, producer: fake, logger: &l,
		mat:     newMaterializer(pool, &l),
		tickets: &handler{pool: pool, producer: fake, logger: &l},
		triage:  &triageHandler{pool: pool, logger: &l},
	}

	// T1 lodged on WhatsApp → new ticket, ack on WhatsApp.
	waThread := _matPrefix + uuid.NewString()
	if err := h.handleClassified(ctx, classified(customer, "whatsapp",
		"money debited but the transfer failed", waThread, "", ""), envFor()); err != nil {
		t.Fatal(err)
	}
	var ticketID, ticketNo string
	if err := pool.QueryRow(ctx,
		"SELECT id::text, ticket_no FROM tickets WHERE external_thread_id=$1", waThread).Scan(&ticketID, &ticketNo); err != nil {
		t.Fatalf("T1 not created: %v", err)
	}
	if got := fake.autoReplies("whatsapp", "ack"); len(got) != 1 {
		t.Fatalf("new ticket must ack WhatsApp once; got %d", len(got))
	}

	// Same customer, EMAIL, merge_into T1 → email never saw the reference. It must
	// now get an ack that names the reference AND where it was first raised.
	emThread := _matPrefix + uuid.NewString()
	if err := h.handleClassified(ctx, classified(customer, "email",
		"the same failed transfer, money still debited", emThread,
		events.MergeActionMergeInto, ticketID), envFor()); err != nil {
		t.Fatal(err)
	}
	emailAcks := fake.autoReplies("email", "ack")
	if len(emailAcks) != 1 {
		t.Fatalf("cross-channel merge must ack the email channel once; got %d", len(emailAcks))
	}
	if !strings.Contains(emailAcks[0], ticketNo) || !strings.Contains(emailAcks[0], "WhatsApp") {
		t.Fatalf("cross-channel ack must name the reference (%s) and origin channel (WhatsApp); got %q", ticketNo, emailAcks[0])
	}

	// Same-channel follow-up on EMAIL: a genuine assurance (tag "followup"), NOT a
	// second ack.
	if err := h.handleClassified(ctx, classified(customer, "email",
		"any update on this?", emThread, events.MergeActionMergeInto, ticketID), envFor()); err != nil {
		t.Fatal(err)
	}
	if got := fake.autoReplies("email", "ack"); len(got) != 1 {
		t.Fatalf("same-channel follow-up must not re-ack email; want 1 email ack, got %d", len(got))
	}
	followups := fake.autoReplies("email", "followup")
	if len(followups) != 1 || !strings.Contains(followups[0], ticketNo) {
		t.Fatalf("same-channel follow-up must send one assurance naming %s; got %v", ticketNo, followups)
	}
}
