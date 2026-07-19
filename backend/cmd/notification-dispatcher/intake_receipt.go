package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/dispatch/channels"
)

// intakeReceiptHandler sends the first half of the two-stage acknowledgement
// (design §3.6): an instant, numberless "we've received your message" the
// moment a complaint is identified — well before the (LLM-gated) triage →
// materialise chain stamps a ticket number. The numbered ack (ticket-svc,
// after materialise) is the second stage.
//
// It consumes complaints.identified.v1 and sends directly through the channel
// adapters — there is no ticket/draft yet, so it bypasses the draft-centric
// dispatch.Service. Best-effort: any failure logs and is skipped.
//
// Wired with StartFromLatest so a fresh deploy doesn't replay history and
// receipt-spam every past customer. ponytail: at-least-once — a rare duplicate
// receipt on consumer-crash redelivery is benign; add an idempotency log only
// if duplicates start mattering.
type intakeReceiptHandler struct {
	pool     *pgxpool.Pool
	registry *channels.Registry
	logger   *zerolog.Logger
}

// receiptChannels = channels with a real async outbound path (same set as
// ticket-svc's numbered ack). Branch / IVR / RBI-CMS have no auto-reply path.
var receiptChannels = map[string]bool{
	events.ChannelWhatsApp: true,
	events.ChannelEmail:    true,
	events.ChannelTelegram: true,
}

const receiptBody = "Thank you for reaching out to Union Bank of India. We've received " +
	"your message and our team is reviewing it — you'll get a confirmation with " +
	"your complaint reference shortly."

func (h *intakeReceiptHandler) handle(ctx context.Context, value []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(value, &env); err != nil {
		return fmt.Errorf("unmarshal envelope: %w", err)
	}
	rawPayload, err := json.Marshal(env.Payload)
	if err != nil {
		return fmt.Errorf("re-marshal payload: %w", err)
	}
	var p events.ComplaintsIdentifiedPayload
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		return fmt.Errorf("unmarshal identified payload: %w", err)
	}

	if !receiptChannels[p.Channel] {
		return nil
	}
	// Skip the "we've received your message" receipt for chit-chat — otherwise a
	// "thanks"/greeting gets this receipt AND the router's friendly chat reply.
	// Bias to sending: only PURE small talk is skipped (see isChitchat).
	if isChitchat(p.RawContentText) {
		h.logger.Info().Str("channel", p.Channel).Str("customer_id", p.CustomerID).
			Msg("intake receipt skipped (chit-chat)")
		return nil
	}
	// The receipt is a FIRST-CONTACT ack, not a per-message one. If an active
	// conversation already exists for this customer+channel, this is a follow-up
	// / OTP reply / mid-chat turn — the router handles it contextually; don't
	// re-send "we've received your message" on every turn.
	if existing, err := conversationExists(ctx, h.pool, p.CustomerID, p.Channel, p.ExternalThreadID); err != nil {
		h.logger.Warn().Err(err).Msg("conversation pre-check failed (non-fatal); sending receipt")
	} else if existing {
		h.logger.Info().Str("channel", p.Channel).Str("customer_id", p.CustomerID).
			Msg("intake receipt skipped (existing conversation)")
		return nil
	}
	adapter, err := h.registry.Lookup(p.Channel)
	if err != nil {
		h.logger.Warn().Str("channel", p.Channel).Msg("no adapter for intake receipt; skipping")
		return nil
	}
	recipient, err := resolveChannelRecipient(ctx, h.pool, p.Channel, p.CustomerID, p.ExternalThreadID)
	if err != nil || recipient == "" {
		h.logger.Warn().Err(err).Str("channel", p.Channel).Str("customer_id", p.CustomerID).
			Msg("intake receipt: could not resolve recipient; skipping")
		return nil
	}

	out := channels.Outbound{
		Channel:   p.Channel,
		Recipient: recipient,
		Body:      receiptBody,
		Language:  "en-IN",
	}
	if p.Channel == events.ChannelEmail {
		// Mirror the original subject so the receipt lands in the SAME mail
		// conversation. In-Reply-To alone isn't enough — Gmail also threads on
		// subject, so a generic subject splits the receipt off into its own thread.
		out.Subject = emailReplySubject(p.RawMetadata)
		out.ThreadID = p.ExternalThreadID
	}
	if _, err := adapter.Send(ctx, out); err != nil {
		h.logger.Warn().Err(err).Str("channel", p.Channel).
			Msg("intake receipt send failed (non-fatal)")
		return nil
	}
	h.logger.Info().Str("channel", p.Channel).Str("customer_id", p.CustomerID).
		Str("raw_event_id", p.RawEventID).Msg("intake receipt sent")
	return nil
}

// Recipient resolution + identity lookup are shared with the conversation-reply
// handler — see resolveChannelRecipient in conversation_reply.go.

// emailReplySubject renders the original mail's subject as "Re: <subject>" so
// Gmail keeps the reply in the same conversation (it threads on subject AND
// In-Reply-To). Falls back to a generic subject when none is on the metadata.
// ponytail: mirrors ticket-svc handler.go's ack-subject logic; not worth a
// shared package for ~12 lines across two services — promote if a third needs it.
func emailReplySubject(meta map[string]any) string {
	orig := ""
	if meta != nil {
		if s, ok := meta["subject"].(string); ok {
			orig = strings.TrimSpace(s)
		}
	}
	switch {
	case orig == "":
		return "Re: your message to Union Bank of India"
	case strings.HasPrefix(strings.ToLower(orig), "re:"):
		return orig
	default:
		return "Re: " + orig
	}
}

// conversationExists reports whether an active conversation already exists for
// this (customer, channel, thread) — matching ticket-svc's resolve-or-create key
// (the 7-day idle window = convoIdleDays there). Used to make the intake receipt
// first-contact-only.
func conversationExists(ctx context.Context, pool *pgxpool.Pool, customerID, channel, externalThreadID string) (bool, error) {
	var thread *string
	if externalThreadID != "" {
		thread = &externalThreadID
	}
	var exists bool
	err := pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM conversations
		  WHERE customer_id = $1::uuid AND channel = $2
		    AND external_thread_id IS NOT DISTINCT FROM $3
		    AND last_activity_at > NOW() - INTERVAL '7 days')`,
		customerID, channel, thread).Scan(&exists)
	return exists, err
}
