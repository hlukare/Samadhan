package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/kafka"
)

type handler struct {
	pool     *pgxpool.Pool
	producer *kafka.Producer
	logger   *zerolog.Logger
}

func newHandler(pool *pgxpool.Pool, p *kafka.Producer, l *zerolog.Logger) kafka.HandlerFunc {
	h := &handler{pool: pool, producer: p, logger: l}
	return h.handle
}

func (h *handler) handle(ctx context.Context, value []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(value, &env); err != nil {
		return fmt.Errorf("unmarshal envelope: %w", err)
	}
	rawPayload, err := json.Marshal(env.Payload)
	if err != nil {
		return fmt.Errorf("re-marshal payload: %w", err)
	}
	var payload events.ComplaintsIdentifiedPayload
	if err := json.Unmarshal(rawPayload, &payload); err != nil {
		return fmt.Errorf("unmarshal identified payload: %w", err)
	}

	created, err := h.createTicket(ctx, &payload, env.OccurredAt)
	if err != nil {
		return fmt.Errorf("create ticket: %w", err)
	}

	h.logger.Info().
		Str("raw_event_id", payload.RawEventID).
		Str("customer_id", payload.CustomerID).
		Str("ticket_no", created.ticketNo).
		Str("channel_touch_id", created.channelTouchID.String()).
		Msg("ticket created")

	causation := env.EventID
	now := time.Now().UTC()
	out := &events.Envelope{
		EventID:       uuid.NewString(),
		EventType:     "complaints.unified",
		SchemaVersion: "1.0",
		OccurredAt:    now,
		ProducedAt:    now,
		ProducedBy:    "ticket-svc",
		TraceID:       env.TraceID,
		CorrelationID: env.CorrelationID,
		CausationID:   &causation,
		TenantID:      env.TenantID,
		Payload: events.ComplaintsUnifiedPayload{
			TicketID:         created.ticketID.String(),
			TicketNo:         created.ticketNo,
			CustomerID:       payload.CustomerID,
			ChannelTouchID:   created.channelTouchID.String(),
			IsNewTicket:      true,
			Channel:          payload.Channel,
			ContentText:      payload.RawContentText,
			ReceivedAt:       env.OccurredAt,
			ExternalThreadID: payload.ExternalThreadID,
			// P1b — echo accepted attachments through to dedup-svc /
			// downstream analytics. Persisted on channel_touches.attachments
			// inside createTicket.
			Attachments: payload.Attachments,
		},
	}
	return h.producer.Publish(ctx, events.TopicComplaintsUnified, out)
}

type createdTicket struct {
	ticketID       uuid.UUID
	ticketNo       string
	channelTouchID uuid.UUID
}

func (h *handler) createTicket(
	ctx context.Context,
	p *events.ComplaintsIdentifiedPayload,
	receivedAt time.Time,
) (*createdTicket, error) {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var seq int
	if err := tx.QueryRow(ctx, "SELECT nextval('ticket_no_seq')").Scan(&seq); err != nil {
		return nil, fmt.Errorf("nextval: %w", err)
	}
	ticketNo := fmt.Sprintf("SAM-%d-%06d", receivedAt.Year(), seq)

	customerID, err := uuid.Parse(p.CustomerID)
	if err != nil {
		return nil, fmt.Errorf("parse customer_id: %w", err)
	}

	// M12: RBI CMS intakes carry the regulator-side complaint reference
	// in raw_metadata; persist it so ticket detail and Annexure-A can cite
	// the same number the customer sees on cms.rbi.org.in.
	var cmsComplaintID *string
	if p.Channel == events.ChannelRBICMS && p.RawMetadata != nil {
		if v, ok := p.RawMetadata["rbi_cms_complaint_id"].(string); ok && v != "" {
			cmsComplaintID = &v
		}
	}

	// M19: Ops Spec §3 Rule 2 channel-thread handle. NULL is fine — the
	// dedup query just won't match against rows without a handle.
	var threadID *string
	if s := p.ExternalThreadID; s != "" {
		threadID = &s
	}

	var ticketID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO tickets (
		    ticket_no, customer_id, status, opened_at,
		    rbi_cms_complaint_id, external_thread_id
		) VALUES ($1, $2, 'open', $3, $4, $5)
		RETURNING id`,
		ticketNo, customerID, receivedAt, cmsComplaintID, threadID,
	).Scan(&ticketID); err != nil {
		return nil, fmt.Errorf("insert ticket: %w", err)
	}

	// P1b — persist accepted attachments alongside the channel_touch. The
	// column already exists (M3); we just stopped silently dropping the data.
	// Marshal to JSON once; pgx writes the bytes as JSONB.
	attachmentsJSON := []byte("[]")
	if len(p.Attachments) > 0 {
		b, err := json.Marshal(p.Attachments)
		if err != nil {
			return nil, fmt.Errorf("marshal attachments: %w", err)
		}
		attachmentsJSON = b
	}

	var touchID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO channel_touches
		    (ticket_id, channel, direction, raw_content, received_at, external_thread_id, attachments)
		VALUES ($1, $2, 'in', $3, $4, $5, $6::jsonb)
		RETURNING id`,
		ticketID, p.Channel, p.RawContentText, receivedAt, threadID, attachmentsJSON,
	).Scan(&touchID); err != nil {
		return nil, fmt.Errorf("insert channel_touch: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return &createdTicket{ticketID: ticketID, ticketNo: ticketNo, channelTouchID: touchID}, nil
}
