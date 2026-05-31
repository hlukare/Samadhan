package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/kafka"
)

// newOpsCompletedHandler consumes ops.action.completed.v1 and closes the
// matching ops_actions row. ticket-svc remains the single writer to that
// table — the ops-actioner publishes events but does not touch Postgres.
//
// Idempotent: a re-delivery updates the same row with the same terminal
// state, no-op on a row already in that state.
func newOpsCompletedHandler(pool *pgxpool.Pool, l *zerolog.Logger) kafka.HandlerFunc {
	h := &opsCompletedHandler{pool: pool, logger: l}
	return h.handle
}

type opsCompletedHandler struct {
	pool   *pgxpool.Pool
	logger *zerolog.Logger
}

func (h *opsCompletedHandler) handle(ctx context.Context, value []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(value, &env); err != nil {
		return fmt.Errorf("unmarshal envelope: %w", err)
	}
	rawPayload, err := json.Marshal(env.Payload)
	if err != nil {
		return fmt.Errorf("re-marshal payload: %w", err)
	}
	var payload events.OpsActionCompletedPayload
	if err := json.Unmarshal(rawPayload, &payload); err != nil {
		return fmt.Errorf("unmarshal completed payload: %w", err)
	}

	actionID, err := uuid.Parse(payload.ActionID)
	if err != nil {
		return fmt.Errorf("parse action_id: %w", err)
	}

	var resultJSON []byte
	if payload.ResultPayload != nil {
		resultJSON, err = json.Marshal(payload.ResultPayload)
		if err != nil {
			return fmt.Errorf("marshal result_payload: %w", err)
		}
	}

	tag, err := h.pool.Exec(ctx, `
		UPDATE ops_actions SET
		    status         = $2,
		    result_payload = COALESCE($3::jsonb, result_payload),
		    failed_reason  = $4,
		    completed_at   = NOW()
		WHERE id = $1`,
		actionID,
		payload.Outcome,
		resultJSON,
		payload.FailedReason,
	)
	if err != nil {
		return fmt.Errorf("update ops_actions: %w", err)
	}

	if tag.RowsAffected() == 0 {
		// Out-of-order: completion arrived before the requested row was
		// written. Log + drop — re-delivery is the consumer's job.
		h.logger.Warn().
			Str("action_id", payload.ActionID).
			Str("ticket_id", payload.TicketID).
			Str("kind", payload.Kind).
			Msg("ops.action.completed for unknown action_id; dropped")
		return nil
	}

	if ticketID, err := uuid.Parse(payload.TicketID); err == nil {
		auditAfter, _ := json.Marshal(map[string]any{
			"action_id":     payload.ActionID,
			"kind":          payload.Kind,
			"outcome":       payload.Outcome,
			"failed_reason": payload.FailedReason,
		})
		if _, aerr := audit.Append(ctx, h.pool, audit.Event{
			Scope:      "ticket",
			TicketID:   &ticketID,
			ActorType:  "system",
			ActorID:    "ops-actioner",
			Action:     "ops_action_completed",
			AfterState: auditAfter,
		}); aerr != nil {
			h.logger.Warn().Err(aerr).
				Str("ticket_id", payload.TicketID).
				Msg("audit ops_action_completed failed (non-fatal)")
		}
	}

	h.logger.Info().
		Str("action_id", payload.ActionID).
		Str("ticket_id", payload.TicketID).
		Str("ticket_no", payload.TicketNo).
		Str("kind", payload.Kind).
		Str("outcome", payload.Outcome).
		Msg("ops action applied")
	return nil
}
