package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
)

// eventPublisher is the subset of *kafka.Producer the handlers use. An interface
// so tests can substitute a fake without a live broker. *kafka.Producer (wired
// in main.go) satisfies it.
type eventPublisher interface {
	Publish(ctx context.Context, topic string, envelope *events.Envelope) error
}

type handler struct {
	pool     *pgxpool.Pool
	producer eventPublisher
	logger   *zerolog.Logger
}

type createdTicket struct {
	ticketID       uuid.UUID
	ticketNo       string
	channelTouchID uuid.UUID
}

// ackableChannels are async channels with a registered outbound sender, so an
// immediate lodgement acknowledgement can actually be delivered. Branch /
// IVR / RBI-CMS intakes are excluded (no async reply path for an auto-ack).
var ackableChannels = map[string]bool{
	events.ChannelWhatsApp: true,
	events.ChannelEmail:    true,
	events.ChannelTelegram: true,
}

// channelWord renders the channel name for customer-facing copy ("respond on
// email"). Keyed on the same channels as ackableChannels.
var channelWord = map[string]string{
	events.ChannelWhatsApp: "WhatsApp",
	events.ChannelEmail:    "email",
	events.ChannelTelegram: "Telegram",
}

// sendAcknowledgement issues the RBI-expected immediate receipt: a fixed
// system message carrying the complaint reference number, auto-sent on the
// customer's channel. Implemented by reusing the replies.ready → dispatcher
// path (idempotent send + channel_touch + audit all for free); the dispatcher
// resolves the recipient from the customer's identities. Best-effort.
func (h *handler) sendAcknowledgement(
	ctx context.Context,
	t *createdTicket,
	p *events.ComplaintsIdentifiedPayload,
	env *events.Envelope,
) {
	// Complaint lodgement ack: carries the reference number + review promise.
	body := fmt.Sprintf(
		"Thank you for reaching out. We've received your message and registered "+
			"it with reference %s. Our team is reviewing it and will respond on %s. "+
			"— Union Bank of India",
		t.ticketNo, channelWord[p.Channel])
	h.queueAutoReply(ctx, t, p, env, body, "ack")
}

// queueAutoReply inserts a system draft and publishes replies.ready (auto-send),
// reusing the dispatcher path (idempotent send + channel_touch + audit for
// free; recipient resolved from identities). tag distinguishes ack vs deflect
// in the model fingerprint. Best-effort; gated to channels with an async reply
// path. Never blocks ticketing.
func (h *handler) queueAutoReply(
	ctx context.Context,
	t *createdTicket,
	p *events.ComplaintsIdentifiedPayload,
	env *events.Envelope,
	body, tag string,
) {
	if !ackableChannels[p.Channel] {
		return
	}
	const lang = "en-IN"
	modelName := "system-" + tag

	// Email replies thread under the original. The dispatcher sets In-Reply-To
	// from external_thread_id, but Gmail also groups by subject — so echo
	// "Re: <original subject>" to keep the conversation together.
	var subject *string
	if p.Channel == events.ChannelEmail {
		orig := ""
		if p.RawMetadata != nil {
			if s, ok := p.RawMetadata["subject"].(string); ok {
				orig = strings.TrimSpace(s)
			}
		}
		s := "Re: " + orig
		switch {
		case orig == "":
			s = "Re: your message to Union Bank of India"
		case strings.HasPrefix(strings.ToLower(orig), "re:"):
			s = orig
		}
		subject = &s
	}

	var draftID string
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO draft_replies (
		    ticket_id, body, subject, language, channel, confidence, auto_send,
		    model_name, model_version, prompt_version, provider)
		VALUES ($1, $2, $3, $4, $5, 1.0, true,
		        $6, 'v1', $7, 'system')
		RETURNING id::text`,
		t.ticketID.String(), body, subject, lang, p.Channel, modelName, tag,
	).Scan(&draftID); err != nil {
		h.logger.Warn().Err(err).Str("ticket_no", t.ticketNo).Str("tag", tag).
			Msg("auto-reply draft insert failed (non-fatal)")
		return
	}

	now := time.Now().UTC()
	causation := env.EventID
	out := &events.Envelope{
		EventID:       uuid.NewString(),
		EventType:     "replies.ready",
		SchemaVersion: "1.0",
		OccurredAt:    now,
		ProducedAt:    now,
		ProducedBy:    "ticket-svc",
		TraceID:       env.TraceID,
		CorrelationID: env.CorrelationID,
		CausationID:   &causation,
		TenantID:      env.TenantID,
		Payload: events.RepliesReadyPayload{
			TicketID:   t.ticketID.String(),
			DraftID:    draftID,
			Channel:    p.Channel,
			Recipient:  events.RepliesRecipient{}, // dispatcher resolves from identities
			Subject:    subject,
			Language:   lang,
			Body:       body,
			Confidence: 1.0,
			AutoSend:   true,
			ModelFingerprint: events.ModelFingerprint{
				ModelName: modelName, ModelVersion: "v1",
				PromptVersion: tag, Provider: "system",
			},
		},
	}
	if err := h.producer.Publish(ctx, events.TopicRepliesReady, out); err != nil {
		h.logger.Warn().Err(err).Str("ticket_no", t.ticketNo).Str("tag", tag).
			Msg("auto-reply publish failed (non-fatal)")
		return
	}
	h.logger.Info().Str("ticket_no", t.ticketNo).Str("channel", p.Channel).Str("tag", tag).
		Msg("auto-reply queued")
}

// queueConversationReply publishes a TICKETLESS reply for a conversation
// (chit-chat ack, request deflect, OTP prompt, balance). The dispatcher
// resolves the recipient from the customer's identities and records the
// outbound channel_touch on the conversation. Best-effort; gated to channels
// with an async reply path. tag → model fingerprint "system-"+tag.
func (h *handler) queueConversationReply(
	ctx context.Context,
	convoID uuid.UUID,
	customerID, channel string,
	threadID *string,
	env *events.Envelope,
	body, tag string,
) {
	if !ackableChannels[channel] {
		return
	}
	const lang = "en-IN"
	var subject *string
	if channel == events.ChannelEmail {
		// Ticketless replies thread under the original with a generic subject;
		// the precise "Re: <orig>" is reserved for the numbered grievance ack.
		s := "Re: your message to Union Bank of India"
		subject = &s
	}

	now := time.Now().UTC()
	causation := env.EventID
	out := &events.Envelope{
		EventID:       uuid.NewString(),
		EventType:     "conversation.reply.ready",
		SchemaVersion: "1.0",
		OccurredAt:    now,
		ProducedAt:    now,
		ProducedBy:    "ticket-svc",
		TraceID:       env.TraceID,
		CorrelationID: env.CorrelationID,
		CausationID:   &causation,
		TenantID:      env.TenantID,
		Payload: events.ConversationReplyReadyPayload{
			ConversationID:   convoID.String(),
			CustomerID:       customerID,
			Channel:          channel,
			ExternalThreadID: threadID,
			Subject:          subject,
			Body:             body,
			Language:         lang,
			Tag:              tag,
		},
	}
	if err := h.producer.Publish(ctx, events.TopicConversationReplyReady, out); err != nil {
		h.logger.Warn().Err(err).Str("tag", tag).Str("conversation_id", convoID.String()).
			Msg("conversation reply publish failed (non-fatal)")
		return
	}
	h.logger.Info().Str("channel", channel).Str("tag", tag).Str("conversation_id", convoID.String()).
		Msg("conversation reply queued")
}

func (h *handler) createTicket(
	ctx context.Context,
	p *events.ComplaintsIdentifiedPayload,
	convoID uuid.UUID,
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
		    rbi_cms_complaint_id, external_thread_id, conversation_id
		) VALUES ($1, $2, 'open', $3, $4, $5, $6)
		RETURNING id`,
		ticketNo, customerID, receivedAt, cmsComplaintID, threadID, convoID,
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
		    (ticket_id, conversation_id, channel, direction, raw_content, received_at, external_thread_id, attachments)
		VALUES ($1, $2, $3, 'in', $4, $5, $6, $7::jsonb)
		RETURNING id`,
		ticketID, convoID, p.Channel, p.RawContentText, receivedAt, threadID, attachmentsJSON,
	).Scan(&touchID); err != nil {
		return nil, fmt.Errorf("insert channel_touch: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return &createdTicket{ticketID: ticketID, ticketNo: ticketNo, channelTouchID: touchID}, nil
}
