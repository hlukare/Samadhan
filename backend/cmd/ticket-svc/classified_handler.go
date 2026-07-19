package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/kafka"
)

// classifiedHandler consumes complaints.classified.v1 and routes each message
// through its conversation (design: conversation layer). Every inbound lands on
// a conversation; only a genuine grievance becomes a ticket:
//   - chit-chat  → friendly templated reply, NO ticket
//   - request    → inline answer (OTP→balance, else deflect), NO ticket
//   - complaint  → materialise a ticket (new/append/reopen/child_of/related),
//     numbered ack, escalations, class-B ops, post-materialise
//     complaints.triaged.v1 for ai-service's agent + indexer.
//
// Append / reopen are follow-ups onto an existing ticket: no ack (the customer
// already has the reference), no downstream emit (the parent owns resolution).
type classifiedHandler struct {
	pool     *pgxpool.Pool
	producer eventPublisher
	logger   *zerolog.Logger
	mat      *materializer
	tickets  *handler       // producer-ful — ack + ticketless conversation replies
	triage   *triageHandler // producer-ful — requestOpsAction
}

func newClassifiedHandler(pool *pgxpool.Pool, p *kafka.Producer, l *zerolog.Logger) kafka.HandlerFunc {
	h := &classifiedHandler{
		pool:     pool,
		producer: p,
		logger:   l,
		mat:      newMaterializer(pool, l),
		tickets:  &handler{pool: pool, producer: p, logger: l},
		triage:   &triageHandler{pool: pool, producer: p, logger: l},
	}
	return h.handle
}

func (h *classifiedHandler) handle(ctx context.Context, value []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(value, &env); err != nil {
		return fmt.Errorf("unmarshal envelope: %w", err)
	}
	rawPayload, err := json.Marshal(env.Payload)
	if err != nil {
		return fmt.Errorf("re-marshal payload: %w", err)
	}
	var payload events.ComplaintsClassifiedPayload
	if err := json.Unmarshal(rawPayload, &payload); err != nil {
		return fmt.Errorf("unmarshal classified payload: %w", err)
	}
	return h.handleClassified(ctx, &payload, &env)
}

// handleClassified is the producer-driving router (split from handle so it is
// unit-testable against a real Postgres + a fake publisher).
func (h *classifiedHandler) handleClassified(ctx context.Context, payload *events.ComplaintsClassifiedPayload, env *events.Envelope) error {
	customerID, err := uuid.Parse(payload.CustomerID)
	if err != nil {
		h.logger.Warn().Str("raw_event_id", payload.RawEventID).Msg("classified missing customer_id; skipping")
		return nil
	}
	thread := threadPtr(payload.ExternalThreadID)

	convoID, err := resolveOrCreateConversation(ctx, h.pool, customerID, payload.Channel, thread)
	if err != nil {
		return fmt.Errorf("resolve conversation: %w", err)
	}

	// Auth pre-check (design §5): if this conversation has a live OTP challenge,
	// this inbound is the customer's code / last-4 reply — handle it as an auth
	// response so a 6-digit code never becomes a complaint or trips dedup.
	if ch, err := loadLiveChallengeByThread(ctx, h.pool, payload.Channel, payload.ExternalThreadID); err != nil {
		h.logger.Warn().Err(err).Msg("auth pre-check failed (non-fatal); falling through")
	} else if ch != nil {
		return h.handleAuthReply(ctx, ch, payload, env)
	}

	switch payload.Kind {
	case events.KindChitchat:
		if _, err := recordConversationTouch(ctx, h.pool, convoID, payload.Channel, "in",
			payload.ContentText, thread, attachmentsJSON(payload.Attachments), env.OccurredAt); err != nil {
			return fmt.Errorf("record chitchat touch: %w", err)
		}
		h.tickets.queueConversationReply(ctx, convoID, payload.CustomerID, payload.Channel, thread, env,
			chitchatReplyBody, "chat")
		return nil

	case events.KindRequest:
		if _, err := recordConversationTouch(ctx, h.pool, convoID, payload.Channel, "in",
			payload.ContentText, thread, attachmentsJSON(payload.Attachments), env.OccurredAt); err != nil {
			return fmt.Errorf("record request touch: %w", err)
		}
		// Status check ("where's my complaint?") → OTP flow → list active tickets.
		// Checked before the account-data path so "status of my complaint" isn't
		// mistaken for an account query.
		if h.maybeIssueStatusChallenge(ctx, convoID, payload, env) {
			return nil
		}
		// Account-data request from a handle with a known CIF → OTP flow; else deflect.
		if h.maybeIssueAuthChallenge(ctx, convoID, payload, env) {
			return nil
		}
		h.tickets.queueConversationReply(ctx, convoID, payload.CustomerID, payload.Channel, thread, env,
			requestDeflectBody, "deflect")
		return nil

	default: // complaint (and empty/unknown → bias to complaint)
		return h.handleComplaint(ctx, convoID, payload, env)
	}
}

// handleComplaint materialises a grievance ticket (linked to the conversation)
// and drives the post-materialise publishing the materializer can't.
func (h *classifiedHandler) handleComplaint(ctx context.Context, convoID uuid.UUID, payload *events.ComplaintsClassifiedPayload, env *events.Envelope) error {
	res, err := h.mat.materialize(ctx, convoID, payload, env.OccurredAt)
	if err != nil {
		return fmt.Errorf("materialize: %w", err)
	}

	// Append / reopen: the inbound touch is recorded on the parent; nothing new
	// to triage or run — the parent already owns the conversation + resolution.
	// But the message still gets a reply (Ops Spec Case 4): a NEW channel is told
	// the unified reference + where it was first raised; a same-channel follow-up
	// gets a genuine "still under review" assurance. Either way the customer is
	// never left on a channel that looks ignored.
	if !res.IsNew {
		h.replyToAbsorbed(ctx, res.TicketID, payload, env)
		h.logger.Info().
			Str("raw_event_id", payload.RawEventID).
			Str("ticket_id", res.TicketID.String()).
			Str("action", res.Action).
			Msg("classified absorbed into existing ticket")
		return nil
	}

	h.logger.Info().
		Str("raw_event_id", payload.RawEventID).
		Str("ticket_no", res.TicketNo).
		Str("action", res.Action).
		Msg("ticket materialised")

	created := &createdTicket{ticketID: res.TicketID, ticketNo: res.TicketNo}

	// Numbered lodgement ack (RBI customer-service expectation). Best-effort.
	h.tickets.sendAcknowledgement(ctx, created, classifiedToIdentified(payload), env)

	// triage row + queue routing already persisted by materialize(); the
	// remaining downstream work needs the producer / first-touch text.
	triaged := classifiedToTriaged(payload, res.TicketID)

	detectAndCreateEscalations(ctx, h.pool, h.logger, res.TicketID, triaged)

	if triaged.Classification.ResolutionClass == events.ResolutionClassB {
		if err := h.triage.requestOpsAction(ctx, res.TicketID, env, triaged); err != nil {
			h.logger.Error().Err(err).
				Str("ticket_id", res.TicketID.String()).
				Msg("ops action dispatch failed")
		}
	}

	// Fraud (Class C): auto-block the card — the one auto-action allowed in fraud
	// (Ops Spec §5, Case 3). Every other Class C category stays fully manual.
	if triaged.Classification.ResolutionClass == events.ResolutionClassC && isFraudIntent(triaged.Classification) {
		if err := h.triage.requestOpsActionKind(ctx, res.TicketID, env, triaged, events.OpsActionCardBlock); err != nil {
			h.logger.Error().Err(err).
				Str("ticket_id", res.TicketID.String()).
				Msg("fraud card_block dispatch failed")
		}
	}

	// Post-materialise emit: complaints.triaged with the REAL ticket_id. Feeds
	// ai-service's agent_worker (draft) + indexer (Qdrant upsert via the carried
	// intent_vector). Carry customer_id + vector + is_new for the indexer.
	triaged.CustomerID = payload.CustomerID
	triaged.IntentVector = payload.IntentVector
	triaged.IsNewTicket = true

	causation := env.EventID
	now := time.Now().UTC()
	out := &events.Envelope{
		EventID:       uuid.NewString(),
		EventType:     "complaints.triaged",
		SchemaVersion: "1.0",
		OccurredAt:    now,
		ProducedAt:    now,
		ProducedBy:    "ticket-svc",
		TraceID:       env.TraceID,
		CorrelationID: env.CorrelationID,
		CausationID:   &causation,
		TenantID:      env.TenantID,
		Payload:       triaged,
	}
	return h.producer.Publish(ctx, events.TopicComplaintsTriaged, out)
}

// replyToAbsorbed responds when a deduped complaint is absorbed into an existing
// ticket (Ops Spec Case 4) — the path that used to go silent. It sends one of
// two honest messages, chosen by whether THIS channel was already told the
// reference (a synchronous system-ack draft — not the async outbound touch the
// dispatcher writes later, so the decision is race-free against redelivery):
//   - new channel  → numbered ack that names where the complaint was first
//     raised, so the customer sees their two messages are one case.
//   - same channel → a genuine "still under review" assurance: it confirms the
//     follow-up landed against reference X, with no invented SLA or promise.
//
// Best-effort; gated to channels with an async reply path.
func (h *classifiedHandler) replyToAbsorbed(
	ctx context.Context,
	ticketID uuid.UUID,
	payload *events.ComplaintsClassifiedPayload,
	env *events.Envelope,
) {
	if !ackableChannels[payload.Channel] {
		return
	}
	var ticketNo string
	if err := h.pool.QueryRow(ctx,
		`SELECT ticket_no FROM tickets WHERE id=$1`, ticketID).Scan(&ticketNo); err != nil {
		h.logger.Warn().Err(err).Str("ticket_id", ticketID.String()).
			Msg("absorbed reply: ticket_no lookup failed (non-fatal); skipping")
		return
	}
	var acked bool
	if err := h.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM draft_replies
		  WHERE ticket_id=$1 AND channel=$2 AND model_name='system-ack')`,
		ticketID, payload.Channel).Scan(&acked); err != nil {
		h.logger.Warn().Err(err).Str("ticket_id", ticketID.String()).
			Msg("absorbed reply pre-check failed (non-fatal); skipping")
		return
	}

	var body, tag string
	if acked {
		// Same-channel follow-up — assure, don't re-register. No SLA we can't keep,
		// just the truth: it's logged and actively with the team.
		body = fmt.Sprintf(
			"We've received your follow-up on complaint %s. It's logged and with our "+
				"team — we're still working on it and will update you here as soon as "+
				"there's progress. Thank you for your patience. — Union Bank of India",
			ticketNo)
		tag = "followup"
	} else {
		// New channel — name where it was first raised so the customer knows this is
		// one case, not a second complaint. tag "ack" so a later same-channel
		// follow-up here detects the ack and switches to the assurance copy.
		via := ""
		if w := channelWord[h.originChannel(ctx, ticketID, payload.Channel)]; w != "" {
			via = " via " + w
		}
		body = fmt.Sprintf(
			"Thank you for reaching out. We've matched this to a complaint you already "+
				"raised%s — it's registered with reference %s and our team is reviewing "+
				"it. We'll respond on %s. — Union Bank of India",
			via, ticketNo, channelWord[payload.Channel])
		tag = "ack"
	}
	h.tickets.queueAutoReply(ctx, &createdTicket{ticketID: ticketID, ticketNo: ticketNo},
		classifiedToIdentified(payload), env, body, tag)
}

// originChannel returns the channel a ticket was first lodged on (earliest
// inbound touch), excluding the channel now replying — used to tell a newly
// unified channel where the complaint already lives. "" if none nameable.
func (h *classifiedHandler) originChannel(ctx context.Context, ticketID uuid.UUID, exclude string) string {
	var ch string
	if err := h.pool.QueryRow(ctx, `
		SELECT channel FROM channel_touches
		WHERE ticket_id=$1 AND direction='in' AND channel <> $2
		ORDER BY received_at LIMIT 1`, ticketID, exclude).Scan(&ch); err != nil {
		return ""
	}
	return ch
}

// ----- Conversation reply bodies -------------------------------------------

const chitchatReplyBody = "Hello! 👋 I'm the Union Bank of India assistant. I can help with " +
	"your accounts or register a complaint if something's wrong — just tell me what you need."

// requestDeflectBody answers a pure query (no deficiency) when we can't run the
// authenticated look-up: points to self-service and invites a complaint.
const requestDeflectBody = "Thank you for reaching out to Union Bank of India. For account details " +
	"such as your balance or statements, please use UnionBank net banking or the " +
	"mobile app, *99# UPI, the 1800-208-2244 helpline, or your nearest branch — we " +
	"can't share account information unverified on this channel. If something looks " +
	"wrong (a failed payment, money debited, a charge you didn't authorise), just " +
	"reply and we'll register a complaint right away. — Union Bank of India"

// ----- Slice 3: authenticated balance-fetch (conversation-scoped) ----------

// accountDataIntents are the request intents that warrant verification + an
// account look-up rather than the deflect.
var accountDataIntents = map[string]bool{
	"account_query":     true,
	"statement_request": true,
}

// nonBalanceAccountDataRe matches account-data asks the verify→balance flow must
// NOT answer with a balance: a full account number (a bank won't disclose it over
// chat), a statement, passbook, cheque book, or IFSC (self-service). Anything
// else under account_query — "balance", "money in my account", "how much do I
// have", etc. — gets the balance. Negative gate (deflect-list) so we don't have
// to enumerate every way a customer phrases "balance".
var nonBalanceAccountDataRe = regexp.MustCompile(`(?i)(account\s*(number|no\b|num)|\ba/?c\s*(number|no\b|num)|statement|passbook|cheque[\s-]*book|chequebook|\bifsc\b)`)

func isNonBalanceAccountData(text string) bool { return nonBalanceAccountDataRe.MatchString(text) }

// isFraudIntent reports whether a classification is the fraud category — the
// Class-C case that gets the one allowed auto-action (card_block, Ops Spec §5).
func isFraudIntent(c events.TriageClassification) bool {
	return c.PrimaryIntent == "fraud_suspected" || c.Category == "fraud_suspected"
}

// maybeIssueAuthChallenge starts the OTP flow for an account-data request from a
// handle with a known CIF, keyed on the CONVERSATION (no ticket). Returns false
// when not eligible (wrong intent / stub / no CIF) — the caller then deflects.
func (h *classifiedHandler) maybeIssueAuthChallenge(
	ctx context.Context,
	convoID uuid.UUID,
	p *events.ComplaintsClassifiedPayload,
	env *events.Envelope,
) bool {
	if !accountDataIntents[p.Classification.PrimaryIntent] {
		return false
	}
	// Deflect non-balance account-data asks (account number / statement / IFSC) —
	// they must never receive a balance. Any other account_query (balance, "money
	// in my account", "how much do I have"…) proceeds to verify→balance.
	if isNonBalanceAccountData(p.ContentText) {
		return false
	}
	cifs, err := candidateCIFsForCustomer(ctx, h.pool, p.CustomerID)
	if err != nil {
		h.logger.Warn().Err(err).Str("conversation_id", convoID.String()).Msg("candidate CIF lookup failed")
		return false
	}
	if len(cifs) == 0 {
		return false // stub / no CIF on file → can't authenticate
	}

	code := genOTP()
	if _, err := issueChallenge(ctx, h.pool, convoID, p.Channel, cifs, code, time.Now().Add(otpTTL), "balance", nil); err != nil {
		h.logger.Error().Err(err).Str("conversation_id", convoID.String()).Msg("issue challenge failed")
		return false
	}

	// ponytail: simulated OTP — the code rides the channel (demo stand-in). Prod
	// swaps this body for an out-of-band SMS to the registered mobile (design §6).
	body := fmt.Sprintf(
		"To share account details we first need to verify you. Your one-time code is %s "+
			"(valid 5 minutes). Please reply with this code. — Union Bank of India", code)
	h.tickets.queueConversationReply(ctx, convoID, p.CustomerID, p.Channel, threadPtr(p.ExternalThreadID), env, body, "otp")
	h.logger.Info().Str("conversation_id", convoID.String()).Int("candidate_cifs", len(cifs)).
		Msg("auth challenge issued (account-data request)")
	return true
}

// handleAuthReply processes the customer's OTP / last-4 reply against a live
// challenge: verify → (disambiguate) → answer balance, or re-prompt / fail closed.
func (h *classifiedHandler) handleAuthReply(
	ctx context.Context,
	ch *authChallenge,
	p *events.ComplaintsClassifiedPayload,
	env *events.Envelope,
) error {
	// Record the reply as a ticketless touch on the conversation (never a complaint).
	_, _ = recordConversationTouch(ctx, h.pool, ch.conversationID, p.Channel, "in", p.ContentText,
		threadPtr(p.ExternalThreadID), attachmentsJSON(p.Attachments), env.OccurredAt)

	answer := digitsOnly(p.ContentText)

	// Status checks need only OTP (no account binding / knowledge stage).
	if ch.purpose == "status" {
		status, err := verifyOTPForStatus(ctx, h.pool, ch, answer)
		if err != nil {
			return fmt.Errorf("verify status otp: %w", err)
		}
		switch status {
		case "verified":
			return h.answerStatus(ctx, ch, p, env)
		case "retry":
			h.tickets.queueConversationReply(ctx, ch.conversationID, p.CustomerID, p.Channel, threadPtr(p.ExternalThreadID), env,
				"That code isn't right. Please re-enter the 6-digit code we sent.", "auth")
		case "failed":
			h.tickets.queueConversationReply(ctx, ch.conversationID, p.CustomerID, p.Channel, threadPtr(p.ExternalThreadID), env,
				"For your security we couldn't verify you and have stopped here. Please visit your branch or reply to speak with an agent.", "auth")
		}
		return nil
	}

	if ch.stage == "knowledge" {
		acc, ok, err := submitKnowledge(ctx, h.pool, ch, answer)
		if err != nil {
			return fmt.Errorf("submit knowledge: %w", err)
		}
		if !ok {
			h.tickets.queueConversationReply(ctx, ch.conversationID, p.CustomerID, p.Channel, threadPtr(p.ExternalThreadID), env,
				"That doesn't match our records. Please reply the last 4 digits of your account, or reply HELP to reach an agent.", "auth")
			return nil
		}
		return h.answerBalance(ctx, ch.conversationID, p, env, acc)
	}

	status, bound, err := submitOTP(ctx, h.pool, ch, answer)
	if err != nil {
		return fmt.Errorf("submit otp: %w", err)
	}
	switch status {
	case "verified":
		return h.answerBalance(ctx, ch.conversationID, p, env, *bound)
	case "advance":
		h.tickets.queueConversationReply(ctx, ch.conversationID, p.CustomerID, p.Channel, threadPtr(p.ExternalThreadID), env,
			"Thanks — you're verified. You have more than one account with us. Please reply the last 4 digits of the account you're asking about.", "auth")
	case "retry":
		h.tickets.queueConversationReply(ctx, ch.conversationID, p.CustomerID, p.Channel, threadPtr(p.ExternalThreadID), env,
			"That code isn't right. Please re-enter the 6-digit code we sent.", "auth")
	case "failed":
		h.tickets.queueConversationReply(ctx, ch.conversationID, p.CustomerID, p.Channel, threadPtr(p.ExternalThreadID), env,
			"For your security we couldn't verify you and have stopped here. Please visit your branch or reply to speak with an agent.", "auth")
	}
	return nil
}

// answerBalance marks the CONVERSATION verified (time-boxed), replies with the
// masked account + balance, and audits the disclosure. No ticket is involved.
func (h *classifiedHandler) answerBalance(
	ctx context.Context,
	convoID uuid.UUID,
	p *events.ComplaintsClassifiedPayload,
	env *events.Envelope,
	a acct,
) error {
	if _, err := h.pool.Exec(ctx, `
		UPDATE conversations SET assurance_tier='VERIFIED', verified_until=$2, updated_at=NOW() WHERE id=$1`,
		convoID, time.Now().Add(verifiedTTL)); err != nil {
		return fmt.Errorf("mark conversation verified: %w", err)
	}
	body := fmt.Sprintf(
		"Your %s account %s has an available balance of ₹%s. Is there anything else? — Union Bank of India",
		a.atype, a.masked(), formatPaise(a.balancePaise))
	h.tickets.queueConversationReply(ctx, convoID, p.CustomerID, p.Channel, threadPtr(p.ExternalThreadID), env, body, "balance")

	// Sensitive action — audit the disclosure (design §6). Scope 'auth' (no ticket).
	// Best-effort.
	after, _ := json.Marshal(map[string]any{"account": a.masked(), "cif": a.cif, "conversation_id": convoID.String()})
	if _, err := audit.Append(ctx, h.pool, audit.Event{
		Scope: "auth", ActorType: "system",
		ActorID: "ticket-svc.auth", Action: "balance_disclosed", AfterState: after,
	}); err != nil {
		h.logger.Warn().Err(err).Str("conversation_id", convoID.String()).Msg("audit balance_disclosed failed (non-fatal)")
	}
	h.logger.Info().Str("conversation_id", convoID.String()).Str("account", a.masked()).Msg("balance disclosed (verified)")
	return nil
}

// ----- Status check (ticketless): "where's my complaint?" → OTP → ticket list -

// ticketRefRe matches a quoted complaint reference (ticket_no format
// SAM-YYYY-NNNNNN), tolerating loose spacing/dashes a customer might type.
var ticketRefRe = regexp.MustCompile(`(?i)\bSAM[-\s]?(\d{4})[-\s]?(\d{6})\b`)

// statusWordRe / statusSubjectRe gate the status intent: a status verb AND a
// grievance noun (so "update my email" doesn't trigger), OR a quoted reference.
var statusWordRe = regexp.MustCompile(`(?i)\b(status|track|tracking|update|updates|progress|follow[\s-]?up|resolved|resolution|happening|where)\b`)
var statusSubjectRe = regexp.MustCompile(`(?i)\b(complaint|complaints|complain|grievance|ticket|tickets|case|reference|ref|issue|issues)\b`)

// isStatusIntent reports whether a request is asking after an existing complaint.
func isStatusIntent(text string) bool {
	if ticketRefRe.MatchString(text) {
		return true
	}
	return statusWordRe.MatchString(text) && statusSubjectRe.MatchString(text)
}

// quotedTicketID resolves a SAM-… reference in the text to a ticket id OWNED by
// this customer (scoped so a customer can't probe others' tickets). nil = no
// owned reference quoted → answer lists all the customer's active tickets.
func (h *classifiedHandler) quotedTicketID(ctx context.Context, customerID, text string) *uuid.UUID {
	m := ticketRefRe.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	ticketNo := fmt.Sprintf("SAM-%s-%s", m[1], m[2])
	var id uuid.UUID
	if err := h.pool.QueryRow(ctx,
		`SELECT id FROM tickets WHERE ticket_no=$1 AND customer_id=$2::uuid AND deleted_at IS NULL`,
		ticketNo, customerID).Scan(&id); err != nil {
		return nil // not found / not owned → fall back to listing all
	}
	return &id
}

// maybeIssueStatusChallenge starts the OTP flow for a status check from a handle
// with a known CIF, keyed on the conversation (no ticket created). Returns false
// when not eligible (not a status ask / stub / no CIF) — the caller then deflects.
func (h *classifiedHandler) maybeIssueStatusChallenge(
	ctx context.Context,
	convoID uuid.UUID,
	p *events.ComplaintsClassifiedPayload,
	env *events.Envelope,
) bool {
	if !isStatusIntent(p.ContentText) {
		return false
	}
	cifs, err := candidateCIFsForCustomer(ctx, h.pool, p.CustomerID)
	if err != nil {
		h.logger.Warn().Err(err).Str("conversation_id", convoID.String()).Msg("candidate CIF lookup failed (status)")
		return false
	}
	if len(cifs) == 0 {
		return false // can't verify the requester → deflect
	}

	ticketID := h.quotedTicketID(ctx, p.CustomerID, p.ContentText)

	code := genOTP()
	if _, err := issueChallenge(ctx, h.pool, convoID, p.Channel, cifs, code, time.Now().Add(otpTTL), "status", ticketID); err != nil {
		h.logger.Error().Err(err).Str("conversation_id", convoID.String()).Msg("issue status challenge failed")
		return false
	}
	// ponytail: simulated OTP rides the channel (demo stand-in); prod sends it
	// out-of-band to the registered mobile (same as the balance flow, design §6).
	body := fmt.Sprintf(
		"To share your complaint status we first need to verify you. Your one-time code is %s "+
			"(valid 5 minutes). Please reply with this code. — Union Bank of India", code)
	h.tickets.queueConversationReply(ctx, convoID, p.CustomerID, p.Channel, threadPtr(p.ExternalThreadID), env, body, "otp")
	h.logger.Info().Str("conversation_id", convoID.String()).Bool("scoped_ticket", ticketID != nil).
		Msg("auth challenge issued (status check)")
	return true
}

// answerStatus marks the conversation verified, lists the customer's active
// tickets (or the single quoted one), and audits the disclosure. No ticket is
// created. Mirrors answerBalance.
func (h *classifiedHandler) answerStatus(
	ctx context.Context,
	ch *authChallenge,
	p *events.ComplaintsClassifiedPayload,
	env *events.Envelope,
) error {
	if _, err := h.pool.Exec(ctx, `
		UPDATE conversations SET assurance_tier='VERIFIED', verified_until=$2, updated_at=NOW() WHERE id=$1`,
		ch.conversationID, time.Now().Add(verifiedTTL)); err != nil {
		return fmt.Errorf("mark conversation verified: %w", err)
	}

	// Active = anything not terminally closed. resolved IS shown (the happy
	// outcome a status check most wants to hear), closed/merged/etc. are not.
	const cols = `ticket_no, category, status, updated_at, resolved_at, sla_resolution_deadline`
	var (
		rows pgx.Rows
		err  error
	)
	if ch.ticketID != nil {
		rows, err = h.pool.Query(ctx, `SELECT `+cols+` FROM tickets WHERE id=$1 AND customer_id=$2::uuid AND deleted_at IS NULL`,
			*ch.ticketID, p.CustomerID)
	} else {
		rows, err = h.pool.Query(ctx, `SELECT `+cols+`
			FROM tickets
			WHERE customer_id=$1::uuid AND deleted_at IS NULL
			  AND status NOT IN ('closed','merged','withdrawn','rejected')
			ORDER BY opened_at DESC LIMIT 10`, p.CustomerID)
	}
	if err != nil {
		return fmt.Errorf("load tickets for status: %w", err)
	}
	defer rows.Close()

	var lines []string
	for rows.Next() {
		var (
			ticketNo string
			category *string
			status   string
			updated  time.Time
			resolved *time.Time
			slaDue   *time.Time
		)
		if err := rows.Scan(&ticketNo, &category, &status, &updated, &resolved, &slaDue); err != nil {
			return fmt.Errorf("scan status row: %w", err)
		}
		lines = append(lines, formatStatusLine(ticketNo, category, status, updated, resolved, slaDue))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate status rows: %w", err)
	}

	var body string
	if len(lines) == 0 {
		body = "Thanks — you're verified. We couldn't find any open complaints linked to you. " +
			"If something's wrong, just reply and we'll register one right away. — Union Bank of India"
	} else {
		body = "Thanks — you're verified. Here's where things stand:\n• " +
			strings.Join(lines, "\n• ") + "\nReply if you need anything else. — Union Bank of India"
	}
	h.tickets.queueConversationReply(ctx, ch.conversationID, p.CustomerID, p.Channel, threadPtr(p.ExternalThreadID), env, body, "status")

	after, _ := json.Marshal(map[string]any{"conversation_id": ch.conversationID.String(), "tickets_disclosed": len(lines)})
	if _, err := audit.Append(ctx, h.pool, audit.Event{
		Scope: "auth", ActorType: "system",
		ActorID: "ticket-svc.auth", Action: "ticket_status_disclosed", AfterState: after,
	}); err != nil {
		h.logger.Warn().Err(err).Str("conversation_id", ch.conversationID.String()).Msg("audit ticket_status_disclosed failed (non-fatal)")
	}
	h.logger.Info().Str("conversation_id", ch.conversationID.String()).Int("tickets", len(lines)).Msg("ticket status disclosed (verified)")
	return nil
}

// statusLabels maps the ticket status enum to plain customer-facing wording.
var statusLabels = map[string]string{
	"open":                 "Received",
	"triaged":              "Received",
	"assigned":             "In progress",
	"in_review":            "Under review",
	"awaiting_customer":    "Waiting on your reply",
	"awaiting_third_party": "With an external party",
	"escalated":            "Escalated",
	"resolved":             "Resolved",
}

// categoryAcronyms keeps banking initialisms upper-cased when humanising a
// category code ("upi_dispute" → "UPI dispute").
var categoryAcronyms = map[string]string{
	"upi": "UPI", "atm": "ATM", "neft": "NEFT", "imps": "IMPS",
	"kyc": "KYC", "rbi": "RBI", "ifsc": "IFSC",
}

func humanizeCategory(category *string) string {
	if category == nil || *category == "" {
		return "complaint"
	}
	words := strings.Split(*category, "_")
	for i, w := range words {
		if ac, ok := categoryAcronyms[w]; ok {
			words[i] = ac
		}
	}
	return strings.Join(words, " ")
}

// formatStatusLine renders one ticket for the status reply.
func formatStatusLine(ticketNo string, category *string, status string, updated time.Time, resolved, slaDue *time.Time) string {
	label := statusLabels[status]
	if label == "" {
		label = status
	}
	line := fmt.Sprintf("%s (%s): %s", ticketNo, humanizeCategory(category), label)
	if status == "resolved" && resolved != nil {
		return line + fmt.Sprintf(" on %s.", resolved.Format("2 Jan"))
	}
	line += fmt.Sprintf(" — updated %s.", updated.Format("2 Jan"))
	if slaDue != nil {
		line += fmt.Sprintf(" Expected by %s.", slaDue.Format("2 Jan"))
	}
	return line
}

// digitsOnly strips everything but digits so "code: 4 8 3 9 2 0" / "...1234" parse.
func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// formatPaise renders paise as a rupee amount (standard commas — exact Indian
// grouping isn't load-bearing here).
func formatPaise(paise int64) string {
	return fmt.Sprintf("%.2f", float64(paise)/100.0)
}
