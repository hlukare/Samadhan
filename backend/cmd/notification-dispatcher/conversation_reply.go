package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/dispatch/channels"
)

// conversationReplyHandler sends a TICKETLESS conversation reply (chit-chat ack,
// request deflect, OTP prompt, authenticated balance) emitted by ticket-svc, and
// records it as an outbound channel_touch on the conversation. No ticket/draft
// exists, so it bypasses the draft-centric dispatch.Service (same pattern as the
// intake receipt). Best-effort: failures log and are skipped.
//
// Wired StartFromLatest so a fresh deploy doesn't replay history and re-send
// past replies. ponytail: at-least-once — a rare duplicate reply on consumer
// redelivery is benign; add an idempotency log only if duplicates start mattering.
type conversationReplyHandler struct {
	pool     *pgxpool.Pool
	registry *channels.Registry
	logger   *zerolog.Logger
}

func (h *conversationReplyHandler) handle(ctx context.Context, value []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(value, &env); err != nil {
		return fmt.Errorf("unmarshal envelope: %w", err)
	}
	raw, err := json.Marshal(env.Payload)
	if err != nil {
		return fmt.Errorf("re-marshal payload: %w", err)
	}
	var p events.ConversationReplyReadyPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("unmarshal conversation reply payload: %w", err)
	}

	adapter, err := h.registry.Lookup(p.Channel)
	if err != nil {
		h.logger.Warn().Str("channel", p.Channel).Msg("no adapter for conversation reply; skipping")
		return nil
	}

	thread := ""
	if p.ExternalThreadID != nil {
		thread = *p.ExternalThreadID
	}
	recipient, err := resolveChannelRecipient(ctx, h.pool, p.Channel, p.CustomerID, thread)
	if err != nil || recipient == "" {
		h.logger.Warn().Err(err).Str("channel", p.Channel).Str("conversation_id", p.ConversationID).
			Msg("conversation reply: could not resolve recipient; skipping")
		return nil
	}

	out := channels.Outbound{Channel: p.Channel, Recipient: recipient, Body: p.Body, Language: p.Language}
	if p.Channel == events.ChannelEmail {
		if p.Subject != nil {
			out.Subject = *p.Subject
		}
		out.ThreadID = thread
	}
	res, err := adapter.Send(ctx, out)
	if err != nil {
		h.logger.Warn().Err(err).Str("channel", p.Channel).Msg("conversation reply send failed (non-fatal)")
		return nil
	}

	// Record the outbound message on the conversation (ticketless) so the chat
	// history is complete on the agent's conversation view.
	var extID *string
	if res.ExternalMessageID != "" {
		extID = &res.ExternalMessageID
	}
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO channel_touches
		    (conversation_id, ticket_id, channel, direction, raw_content, language,
		     delivery_status, external_message_id, external_thread_id, received_at)
		VALUES ($1, NULL, $2, 'out', $3, $4, 'sent', $5, $6, NOW())`,
		p.ConversationID, p.Channel, p.Body, p.Language, extID, p.ExternalThreadID,
	); err != nil {
		h.logger.Warn().Err(err).Str("conversation_id", p.ConversationID).
			Msg("record outbound conversation touch failed (non-fatal)")
	}
	h.logger.Info().Str("channel", p.Channel).Str("tag", p.Tag).Str("conversation_id", p.ConversationID).
		Msg("conversation reply sent")
	return nil
}

// resolveChannelRecipient resolves the destination for a customer on a channel.
// Shared by the intake receipt + conversation reply — both send before/without a
// ticket. Telegram's chat_id is the conversation's external_thread_id; email and
// WhatsApp resolve from the customer's identities.
func resolveChannelRecipient(ctx context.Context, pool *pgxpool.Pool, channel, customerID, externalThreadID string) (string, error) {
	switch channel {
	case events.ChannelTelegram:
		if externalThreadID == "" {
			return "", errors.New("telegram has no chat_id (external_thread_id)")
		}
		return externalThreadID, nil
	case events.ChannelEmail:
		return identityValueFor(ctx, pool, customerID, "email")
	case events.ChannelWhatsApp:
		return identityValueFor(ctx, pool, customerID, "phone")
	default:
		return "", fmt.Errorf("no recipient resolver for channel %q", channel)
	}
}

func identityValueFor(ctx context.Context, pool *pgxpool.Pool, customerID, typ string) (string, error) {
	var v string
	err := pool.QueryRow(ctx, `
		SELECT pgp_sym_decrypt(value_enc, current_setting('app.enc_key')) FROM identities
		 WHERE customer_id = $1::uuid AND type = $2
		 ORDER BY created_at ASC LIMIT 1`,
		customerID, typ,
	).Scan(&v)
	return v, err
}
