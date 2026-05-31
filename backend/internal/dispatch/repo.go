// Package dispatch owns the notification-dispatcher core: idempotent
// outbound-message persistence, channel-adapter selection, audit-chained
// state transitions, and replies.sent.v1 emission.
//
// Entry points (defined across the package):
//
//   - Dispatch(ctx, Request) -> Result           // the core path
//   - NewConsumer(...)        -> *Consumer       // consumes replies.ready.v1
//   - NewHTTPHandler(...)     -> http.Handler    // HITL POST /v1/internal/dispatch
//
// Both entry points funnel into the same Dispatch call, so idempotency,
// audit chaining, and Kafka emission are identical regardless of how a
// send was initiated.
package dispatch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Draft is the subset of draft_replies the dispatcher needs to actually send.
// Loaded by loadDraft at Dispatch-time so the HTTP entry point doesn't need
// to trust client-provided body/recipient (which would defeat idempotency).
type Draft struct {
	ID         uuid.UUID
	TicketID   uuid.UUID
	Body       string
	Subject    *string
	Language   string
	Channel    string
	Confidence float64
	AutoSend   bool
	Sent       bool
	SentAt     *time.Time
}

// outboundRow mirrors the columns of outbound_messages we read back.
type outboundRow struct {
	ID                uuid.UUID
	Status            string
	ExternalMessageID *string
	IdempotencyKey    string
	SentBy            string
	AutoSent          bool
}

// loadDraft fetches the draft + verifies the ticket exists. Returns
// pgx.ErrNoRows if the draft is missing; callers translate to 404.
func loadDraft(ctx context.Context, pool *pgxpool.Pool, draftID uuid.UUID) (*Draft, error) {
	d := &Draft{ID: draftID}
	err := pool.QueryRow(ctx, `
		SELECT ticket_id, body, subject, language, channel,
		       confidence, auto_send, sent, sent_at
		  FROM draft_replies
		 WHERE id = $1`,
		draftID,
	).Scan(
		&d.TicketID, &d.Body, &d.Subject, &d.Language, &d.Channel,
		&d.Confidence, &d.AutoSend, &d.Sent, &d.SentAt,
	)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// claimOutbound INSERTs an outbound_messages row in 'queued' status, or
// returns the existing row when the idempotency key already exists. The
// first return value is true when this caller won the race (i.e. it now
// owns the send); false means another caller already claimed it and the
// existing row is returned for inspection.
func claimOutbound(
	ctx context.Context,
	tx pgx.Tx,
	draft *Draft,
	idemKey string,
	sentBy string,
	autoSent bool,
) (claimed bool, row outboundRow, err error) {
	row = outboundRow{}
	insertErr := tx.QueryRow(ctx, `
		INSERT INTO outbound_messages (
		    ticket_id, draft_id, channel, idempotency_key,
		    status, sent_by, auto_sent
		) VALUES ($1, $2, $3, $4, 'queued', $5, $6)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING id, status, external_message_id, idempotency_key, sent_by, auto_sent`,
		draft.TicketID, draft.ID, draft.Channel, idemKey, sentBy, autoSent,
	).Scan(&row.ID, &row.Status, &row.ExternalMessageID, &row.IdempotencyKey, &row.SentBy, &row.AutoSent)

	if insertErr == nil {
		return true, row, nil
	}
	if !errors.Is(insertErr, pgx.ErrNoRows) {
		return false, row, fmt.Errorf("claim outbound: %w", insertErr)
	}

	// Conflict — read back the existing row.
	if err := tx.QueryRow(ctx, `
		SELECT id, status, external_message_id, idempotency_key, sent_by, auto_sent
		  FROM outbound_messages
		 WHERE idempotency_key = $1`,
		idemKey,
	).Scan(&row.ID, &row.Status, &row.ExternalMessageID, &row.IdempotencyKey, &row.SentBy, &row.AutoSent); err != nil {
		return false, row, fmt.Errorf("read existing outbound: %w", err)
	}
	return false, row, nil
}

// markSent transitions an outbound_messages row to 'sent', stamps the
// external_message_id and sent_at, and writes the matching channel_touches
// row so the conversation timeline reflects the outbound message. Returns
// the channel_touch id for downstream callers (currently unused but logged).
func markSent(
	ctx context.Context,
	tx pgx.Tx,
	outboundID uuid.UUID,
	draft *Draft,
	externalMessageID string,
	sentBy string,
	autoSent bool,
) error {
	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE outbound_messages
		   SET status              = 'sent',
		       external_message_id = $2,
		       sent_at             = $3
		 WHERE id = $1 AND status = 'queued'`,
		outboundID, externalMessageID, now,
	); err != nil {
		return fmt.Errorf("update outbound to sent: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE draft_replies
		   SET sent          = TRUE,
		       sent_at       = $2,
		       sent_by_agent = CASE WHEN $3 = 'system' THEN NULL ELSE $3::uuid END
		 WHERE id = $1 AND sent = FALSE`,
		draft.ID, now, sentBy,
	); err != nil {
		return fmt.Errorf("update draft as sent: %w", err)
	}

	// Mirror to channel_touches so the Conversation tab on ticket detail
	// shows the outbound message alongside the inbound one.
	if _, err := tx.Exec(ctx, `
		INSERT INTO channel_touches (
		    ticket_id, channel, direction, external_message_id,
		    raw_content, language, delivery_status, received_at
		) VALUES ($1, $2, 'out', $3, $4, $5, 'sent', $6)`,
		draft.TicketID, draft.Channel, externalMessageID,
		draft.Body, draft.Language, now,
	); err != nil {
		return fmt.Errorf("insert channel_touch: %w", err)
	}

	_ = autoSent // reserved for future analytics; intentionally unused here.
	return nil
}

// markFailed flips the outbound_messages row to 'failed' and records the
// error. Used when a channel adapter call returns an error.
func markFailed(
	ctx context.Context,
	tx pgx.Tx,
	outboundID uuid.UUID,
	errorCode, errorMessage string,
) error {
	if _, err := tx.Exec(ctx, `
		UPDATE outbound_messages
		   SET status        = 'failed',
		       error_code    = $2,
		       error_message = $3,
		       failed_at     = NOW()
		 WHERE id = $1 AND status = 'queued'`,
		outboundID, errorCode, errorMessage,
	); err != nil {
		return fmt.Errorf("update outbound to failed: %w", err)
	}
	return nil
}

// resolveRecipient fills in the channel-appropriate destination identifier
// when the producer left it blank. Looks up the customer's identities for
// the channel (or pulls rbi_cms_complaint_id off the ticket).
//
// Returns the destination address (phone / email / rbi-cms-id) or an empty
// string + error if none can be resolved — the caller treats that as
// "missing_recipient" and short-circuits to a failed status.
func resolveRecipient(
	ctx context.Context,
	pool *pgxpool.Pool,
	draft *Draft,
	provided string,
) (string, error) {
	if provided != "" {
		return provided, nil
	}
	switch draft.Channel {
	case "whatsapp", "sms", "ivr_callback":
		var v string
		err := pool.QueryRow(ctx, `
			SELECT i.value
			  FROM identities i
			  JOIN tickets    t ON t.customer_id = i.customer_id
			 WHERE t.id   = $1
			   AND i.type = 'phone'
			 ORDER BY i.created_at ASC
			 LIMIT 1`,
			draft.TicketID,
		).Scan(&v)
		return v, err
	case "email":
		var v string
		err := pool.QueryRow(ctx, `
			SELECT i.value
			  FROM identities i
			  JOIN tickets    t ON t.customer_id = i.customer_id
			 WHERE t.id   = $1
			   AND i.type = 'email'
			 ORDER BY i.created_at ASC
			 LIMIT 1`,
			draft.TicketID,
		).Scan(&v)
		return v, err
	case "rbi_cms":
		var v *string
		err := pool.QueryRow(ctx, `
			SELECT rbi_cms_complaint_id
			  FROM tickets
			 WHERE id = $1`,
			draft.TicketID,
		).Scan(&v)
		if err != nil {
			return "", err
		}
		if v == nil || *v == "" {
			return "", errors.New("ticket has no rbi_cms_complaint_id")
		}
		return *v, nil
	default:
		return "", fmt.Errorf("no recipient resolver for channel %q", draft.Channel)
	}
}
