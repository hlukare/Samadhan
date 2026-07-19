package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/dispatch/channels"
	"samadhan/backend/internal/kafka"
	"samadhan/backend/internal/log"
)

// Request is the input to Dispatch.
//
// DraftID is the only identifier the caller must provide; the dispatcher
// hydrates everything else from draft_replies + identities. SentBy is a
// user_id UUID for HITL sends, or the literal "system" for auto-sends.
// Recipient is optional — when empty the dispatcher resolves it from the
// customer's identity matching the draft's channel.
// nonResolvingReply lists the system auto-send model_names that must NOT resolve
// the ticket: the lodgement ack and the Slice-3 auth prompts (mid-conversation).
var nonResolvingReply = map[string]bool{
	"system-ack":  true,
	"system-otp":  true,
	"system-auth": true,
}

type Request struct {
	DraftID   uuid.UUID
	SentBy    string // user UUID or "system"
	AutoSent  bool
	MarkFinal bool   // HITL only; flips ticket -> resolved when true
	Recipient string // override; usually empty
	TraceID   string
	Causation string // upstream event_id for replies.sent causation_id
	TenantID  string
}

// Result is what Dispatch returns. AlreadySent is true when the dispatcher
// found an existing outbound_messages row for this (ticket, draft, channel)
// and short-circuited — used by HTTP/HITL to return 200 + idempotent body.
type Result struct {
	OutboundMessageID uuid.UUID
	IdempotencyKey    string
	Status            string // sent | failed | already_sent
	ExternalMessageID string
	AlreadySent       bool
	ErrorCode         string
	ErrorMessage      string
}

// Service is the dispatch dependency bundle. One instance per process; safe
// for concurrent use by the consumer and the HTTP handler.
type Service struct {
	Pool     *pgxpool.Pool
	Producer *kafka.Producer
	Channels *channels.Registry
	Topic    string // replies.sent.v1; injected for tests
}

// NewService wires the production defaults.
func NewService(pool *pgxpool.Pool, producer *kafka.Producer, registry *channels.Registry) *Service {
	return &Service{
		Pool:     pool,
		Producer: producer,
		Channels: registry,
		Topic:    events.TopicRepliesSent,
	}
}

// Dispatch is the core path. Idempotent on (ticket_id, draft_id, channel).
// Roughly: claim the outbound row -> call the channel adapter -> persist
// the result + audit chain -> emit replies.sent.v1. Errors are returned to
// the caller AFTER the failed-state has been persisted, so a fresh kick
// from Kafka or HITL retry sees a coherent row.
func (s *Service) Dispatch(ctx context.Context, req Request) (Result, error) {
	logger := log.FromContext(ctx)

	draft, err := loadDraft(ctx, s.Pool, req.DraftID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Result{}, ErrDraftNotFound
		}
		return Result{}, fmt.Errorf("load draft: %w", err)
	}

	// Four-eyes gate (Ops Spec §8 maker-checker). A *resolving* send — auto-send
	// or HITL mark-final — must not commit while a co-sign is pending. The gateway
	// HTTP handlers pre-check, but the Kafka auto-send consumer and the incident
	// bulk-resolve fan-out route straight through Dispatch; this is the single
	// chokepoint they all share, so the guard can no longer be bypassed by path.
	if req.AutoSent || req.MarkFinal {
		pending, ferr := hasPendingFourEyes(ctx, s.Pool, draft.TicketID.String())
		if ferr != nil {
			return Result{}, fmt.Errorf("four-eyes check: %w", ferr)
		}
		if pending {
			logger.Warn().
				Str("ticket_id", draft.TicketID.String()).
				Str("draft_id", draft.ID.String()).
				Bool("auto_sent", req.AutoSent).
				Msg("dispatch_blocked four_eyes_pending")
			return Result{
				Status:       "blocked",
				ErrorCode:    "four_eyes_pending",
				ErrorMessage: "resolving send held: a 4-eyes co-sign is pending on this ticket",
			}, nil
		}
	}

	idemKey := IdempotencyKey(draft.TicketID.String(), draft.ID.String(), draft.Channel)

	// --- Tx 1: claim or read-back the outbound row -------------------------
	tx1, err := s.Pool.Begin(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("begin claim tx: %w", err)
	}
	claimed, row, err := claimOutbound(ctx, tx1, draft, idemKey, req.SentBy, req.AutoSent)
	if err != nil {
		_ = tx1.Rollback(ctx)
		return Result{}, err
	}
	if err := tx1.Commit(ctx); err != nil {
		return Result{}, fmt.Errorf("commit claim tx: %w", err)
	}

	// Already terminal? Return idempotently.
	if !claimed && (row.Status == "sent" || row.Status == "delivered" || row.Status == "read") {
		ext := ""
		if row.ExternalMessageID != nil {
			ext = *row.ExternalMessageID
		}
		logger.Info().
			Str("ticket_id", draft.TicketID.String()).
			Str("draft_id", draft.ID.String()).
			Str("idempotency_key", idemKey).
			Str("status", row.Status).
			Msg("dispatch_skipped already_sent")
		return Result{
			OutboundMessageID: row.ID,
			IdempotencyKey:    idemKey,
			Status:            "already_sent",
			ExternalMessageID: ext,
			AlreadySent:       true,
		}, nil
	}

	// --- Call the channel adapter (off-tx) ---------------------------------
	adapter, err := s.Channels.Lookup(draft.Channel)
	if err != nil {
		// Persist as failed so the operator sees it.
		s.persistFailed(ctx, row.ID, draft, req, idemKey, "no_adapter", err.Error(), logger)
		return Result{
			OutboundMessageID: row.ID,
			IdempotencyKey:    idemKey,
			Status:            "failed",
			ErrorCode:         "no_adapter",
			ErrorMessage:      err.Error(),
		}, err
	}

	recipient, recErr := resolveRecipient(ctx, s.Pool, draft, req.Recipient)
	if recErr != nil {
		code := "missing_recipient"
		msg := recErr.Error()
		s.persistFailed(ctx, row.ID, draft, req, idemKey, code, msg, logger)
		return Result{
			OutboundMessageID: row.ID,
			IdempotencyKey:    idemKey,
			Status:            "failed",
			ErrorCode:         code,
			ErrorMessage:      msg,
		}, nil
	}

	subject := ""
	if draft.Subject != nil {
		subject = *draft.Subject
	}
	sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	chanRes, sendErr := adapter.Send(sendCtx, channels.Outbound{
		TicketID:  draft.TicketID.String(),
		DraftID:   draft.ID.String(),
		Channel:   draft.Channel,
		Recipient: recipient,
		Subject:   subject,
		Body:      draft.Body,
		Language:  draft.Language,
		ThreadID:  draft.ThreadID,
	})
	if sendErr != nil {
		code := classifyError(sendErr)
		s.persistFailed(ctx, row.ID, draft, req, idemKey, code, sendErr.Error(), logger)
		return Result{
			OutboundMessageID: row.ID,
			IdempotencyKey:    idemKey,
			Status:            "failed",
			ErrorCode:         code,
			ErrorMessage:      sendErr.Error(),
		}, nil
	}

	// --- Tx 2: mark sent + (maybe) resolve ticket + audit chain ------------
	if err := s.persistSent(ctx, row.ID, draft, req, idemKey, chanRes.ExternalMessageID, logger); err != nil {
		// Persistence failed AFTER a successful send — leave the queued row
		// in place; a later replay will see the existing row in 'queued'
		// with a non-null external_message_id (set by markSent on retry).
		return Result{
			OutboundMessageID: row.ID,
			IdempotencyKey:    idemKey,
			Status:            "failed",
			ErrorCode:         "persist_failed",
			ErrorMessage:      err.Error(),
		}, err
	}

	logger.Info().
		Str("ticket_id", draft.TicketID.String()).
		Str("draft_id", draft.ID.String()).
		Str("channel", draft.Channel).
		Str("external_message_id", chanRes.ExternalMessageID).
		Bool("auto_sent", req.AutoSent).
		Bool("mark_final", req.MarkFinal).
		Str("sent_by", req.SentBy).
		Msg("dispatch_sent")

	return Result{
		OutboundMessageID: row.ID,
		IdempotencyKey:    idemKey,
		Status:            "sent",
		ExternalMessageID: chanRes.ExternalMessageID,
	}, nil
}

// ErrDraftNotFound is returned when DraftID does not exist. HTTP callers
// translate this to 404; the Kafka consumer logs and commits the offset.
var ErrDraftNotFound = errors.New("draft not found")

// hasPendingFourEyes reports whether the ticket has an unresolved co-sign
// request. Mirrors the gateway's pre-check so every resolve path enforces the
// maker-checker gate, not just the HTTP handlers. ponytail: any pending request
// blocks a resolving send; we don't match action_type to the specific path.
func hasPendingFourEyes(ctx context.Context, pool *pgxpool.Pool, ticketID string) (bool, error) {
	var pending bool
	err := pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM four_eyes_requests WHERE ticket_id = $1 AND status = 'pending')`,
		ticketID).Scan(&pending)
	return pending, err
}

// persistSent commits a tx that: updates the outbound row, the draft, and
// the channel_touch; flips the ticket to resolved when (auto-sent OR
// mark_final); writes a hash-chained audit event. Followed by a Kafka emit.
func (s *Service) persistSent(
	ctx context.Context,
	outboundID uuid.UUID,
	draft *Draft,
	req Request,
	idemKey, externalID string,
	logger *zerolog.Logger,
) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin persist tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := markSent(ctx, tx, outboundID, draft, externalID, req.SentBy, req.AutoSent); err != nil {
		return err
	}
	// Some auto-sent system replies are NOT resolutions and must not close the
	// ticket: 'system-ack' (lodgement receipt — resolving would close it the
	// instant it opens), and the Slice-3 auth prompts 'system-otp' / 'system-auth'
	// (mid-conversation OTP / last-4 prompts — the ticket stays awaiting_customer
	// until verified). A real resolution draft (agent reply, deflect, balance
	// answer) still resolves.
	shouldResolve := (req.AutoSent || req.MarkFinal) && !nonResolvingReply[draft.ModelName]
	if shouldResolve {
		if _, err := tx.Exec(ctx, `
			UPDATE tickets
			   SET status      = 'resolved',
			       resolved_at = NOW()
			 WHERE id = $1
			   AND status NOT IN ('resolved', 'closed')`,
			draft.TicketID,
		); err != nil {
			return fmt.Errorf("resolve ticket: %w", err)
		}
	}

	auditAfter, _ := json.Marshal(map[string]any{
		"outbound_message_id": outboundID.String(),
		"draft_id":            draft.ID.String(),
		"channel":             draft.Channel,
		"external_message_id": externalID,
		"auto_sent":           req.AutoSent,
		"ticket_resolved":     shouldResolve,
	})
	actorType := "system"
	if !req.AutoSent {
		actorType = "agent" // covers agent / supervisor / compliance HITL sends
	}
	tID := draft.TicketID
	if _, err := audit.AppendInTx(ctx, tx, audit.Event{
		Scope:      "ticket",
		TicketID:   &tID,
		ActorType:  actorType,
		ActorID:    req.SentBy,
		Action:     "reply_sent",
		AfterState: auditAfter,
	}); err != nil {
		return fmt.Errorf("audit reply_sent: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit persist tx: %w", err)
	}

	// Best-effort emit. A failure here leaves the DB consistent and is
	// loud in logs — operator can re-emit by replaying the consumer.
	if err := s.emitSent(ctx, outboundID, draft, req, idemKey, externalID, events.DeliveryStatusSent, nil, nil); err != nil {
		logger.Error().Err(err).Msg("replies.sent emit failed (DB is consistent)")
	}
	return nil
}

// persistFailed records the failure on outbound_messages and emits a
// replies.sent.v1 with delivery_status='failed' so consumers (analytics,
// dashboards) see the terminal state. Best-effort; logs and swallows
// errors so the caller can still return a failure Result to its caller.
func (s *Service) persistFailed(
	ctx context.Context,
	outboundID uuid.UUID,
	draft *Draft,
	req Request,
	idemKey, errCode, errMsg string,
	logger *zerolog.Logger,
) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		logger.Error().Err(err).Msg("begin failed-tx")
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := markFailed(ctx, tx, outboundID, errCode, errMsg); err != nil {
		logger.Error().Err(err).Msg("mark outbound failed")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		logger.Error().Err(err).Msg("commit failed-tx")
		return
	}
	if err := s.emitSent(ctx, outboundID, draft, req, idemKey, "", events.DeliveryStatusFailed, &errCode, &errMsg); err != nil {
		logger.Error().Err(err).Msg("replies.sent emit failed (failed-state)")
	}
}

func (s *Service) emitSent(
	ctx context.Context,
	outboundID uuid.UUID,
	draft *Draft,
	req Request,
	idemKey, externalID string,
	deliveryStatus string,
	errorCode, errorMessage *string,
) error {
	var causation *string
	if req.Causation != "" {
		c := req.Causation
		causation = &c
	}
	var extPtr *string
	if externalID != "" {
		e := externalID
		extPtr = &e
	}
	now := time.Now().UTC()
	env := &events.Envelope{
		EventID:       uuid.NewString(),
		EventType:     "replies.sent",
		SchemaVersion: "1.0",
		OccurredAt:    now,
		ProducedAt:    now,
		ProducedBy:    "notification-dispatcher",
		TraceID:       req.TraceID,
		CorrelationID: draft.TicketID.String(),
		CausationID:   causation,
		TenantID:      req.TenantID,
		Payload: events.RepliesSentPayload{
			TicketID:          draft.TicketID.String(),
			DraftID:           draft.ID.String(),
			OutboundMessageID: outboundID.String(),
			Channel:           draft.Channel,
			ExternalMessageID: extPtr,
			IdempotencyKey:    idemKey,
			SentBy:            req.SentBy,
			AutoSent:          req.AutoSent,
			DeliveryStatus:    deliveryStatus,
			ErrorCode:         errorCode,
			ErrorMessage:      errorMessage,
		},
	}
	return s.Producer.Publish(ctx, s.Topic, env)
}

// classifyError maps an adapter error to a stable error_code so dashboards
// can group failures without parsing strings. Unknown errors fall through
// to "adapter_error".
func classifyError(err error) string {
	if errors.Is(err, channels.ErrMissingRecipient) {
		return "missing_recipient"
	}
	s := err.Error()
	switch {
	case strings.Contains(s, "smtp dial"):
		return "smtp_unreachable"
	case strings.Contains(s, "RCPT TO"), strings.Contains(s, "invalid recipient"):
		return "bad_recipient"
	default:
		return "adapter_error"
	}
}
