package main

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// convoIdleDays bounds how long a conversation stays the "active" one for a
// (customer, channel, thread): a message after this gap opens a fresh
// conversation rather than reviving a stale session.
const convoIdleDays = 7

// resolveOrCreateConversation returns the active conversation for this
// (customer, channel, thread) within the idle window, creating one if none
// exists. Reuses rowQuerier (materialize.go) so it works on a pool or a tx.
func resolveOrCreateConversation(ctx context.Context, q rowQuerier, customerID uuid.UUID, channel string, threadID *string) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `
		SELECT id FROM conversations
		 WHERE customer_id = $1 AND channel = $2
		   AND external_thread_id IS NOT DISTINCT FROM $3
		   AND last_activity_at > NOW() - ($4 * INTERVAL '1 day')
		 ORDER BY last_activity_at DESC
		 LIMIT 1`,
		customerID, channel, threadID, convoIdleDays).Scan(&id)
	if err == nil {
		// Bump activity so the window slides forward on every touch.
		return id, q.QueryRow(ctx,
			`UPDATE conversations SET last_activity_at = NOW(), status = 'active', updated_at = NOW()
			  WHERE id = $1 RETURNING id`, id).Scan(&id)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	err = q.QueryRow(ctx, `
		INSERT INTO conversations (customer_id, channel, external_thread_id)
		VALUES ($1, $2, $3) RETURNING id`,
		customerID, channel, threadID).Scan(&id)
	return id, err
}

// recordConversationTouch inserts a ticketless inbound/outbound message on a
// conversation (conversation_id set, ticket_id NULL). Mirrors appendInboundTouch
// (materialize.go) but for touches that do not belong to a grievance.
func recordConversationTouch(ctx context.Context, q rowQuerier, convoID uuid.UUID, channel, direction, content string, threadID *string, attachmentsJSON []byte, receivedAt time.Time) (uuid.UUID, error) {
	if len(attachmentsJSON) == 0 {
		attachmentsJSON = []byte("[]")
	}
	var id uuid.UUID
	err := q.QueryRow(ctx, `
		INSERT INTO channel_touches
		    (conversation_id, ticket_id, channel, direction, raw_content, received_at, external_thread_id, attachments)
		VALUES ($1, NULL, $2, $3, $4, $5, $6, $7::jsonb)
		RETURNING id`,
		convoID, channel, direction, content, receivedAt, threadID, attachmentsJSON).Scan(&id)
	return id, err
}
