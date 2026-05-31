package dispatch

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/kafka"
	"samadhan/backend/internal/log"
)

// ConsumerGroupID is the canonical consumer group for the dispatcher. Pinned
// here so the value is observable from both the service main and any tooling
// that wants to inspect offsets (kafka-consumer-groups.sh ...).
const ConsumerGroupID = "notification-dispatcher"

// NewConsumer returns a *kafka.Consumer wired to call Dispatch for every
// replies.ready.v1 event whose auto_send flag is true. auto_send=false is
// skipped at the handler level (HITL drives those via HTTP).
func NewConsumer(svc *Service, brokers []string) *kafka.Consumer {
	return kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers: brokers,
		GroupID: ConsumerGroupID,
		Topic:   events.TopicRepliesReady,
	}, func(ctx context.Context, value []byte) error {
		return handleRepliesReady(ctx, svc, value)
	})
}

func handleRepliesReady(ctx context.Context, svc *Service, value []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(value, &env); err != nil {
		return fmt.Errorf("unmarshal envelope: %w", err)
	}
	rawPayload, err := json.Marshal(env.Payload)
	if err != nil {
		return fmt.Errorf("re-marshal payload: %w", err)
	}
	var p events.RepliesReadyPayload
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		return fmt.Errorf("unmarshal replies.ready payload: %w", err)
	}

	logger := log.FromContext(ctx).With().
		Str("trace_id", env.TraceID).
		Str("ticket_id", p.TicketID).
		Str("draft_id", p.DraftID).
		Str("channel", p.Channel).
		Logger()
	ctx = log.WithLogger(ctx, logger)

	if !p.AutoSend {
		logger.Debug().Msg("dispatch_skipped requires_hitl")
		return nil
	}

	draftID, err := uuid.Parse(p.DraftID)
	if err != nil {
		logger.Warn().Err(err).Msg("dispatch_skipped bad_draft_id")
		return nil // skip malformed payloads rather than blocking the consumer
	}

	var recipient string
	switch p.Channel {
	case events.ChannelWhatsApp:
		if p.Recipient.WhatsAppNumber != nil {
			recipient = *p.Recipient.WhatsAppNumber
		} else if p.Recipient.Phone != nil {
			recipient = *p.Recipient.Phone
		}
	case events.ChannelEmail:
		if p.Recipient.Email != nil {
			recipient = *p.Recipient.Email
		}
	case events.ChannelRBICMS:
		if p.Recipient.RBICMSComplaintID != nil {
			recipient = *p.Recipient.RBICMSComplaintID
		}
	}

	req := Request{
		DraftID:   draftID,
		SentBy:    "system",
		AutoSent:  true,
		MarkFinal: false, // ticket auto-resolves on auto-send anyway
		Recipient: recipient,
		TraceID:   env.TraceID,
		Causation: env.EventID,
		TenantID:  env.TenantID,
	}
	if _, err := svc.Dispatch(ctx, req); err != nil {
		logger.Error().Err(err).Msg("auto_dispatch_failed")
		// Don't return — consumer.Run treats a returned error as
		// "log & skip"; we've already persisted the failure row and
		// emitted replies.sent.v1 with delivery_status='failed'. The
		// safest thing is to commit the Kafka offset and move on.
	}
	return nil
}
