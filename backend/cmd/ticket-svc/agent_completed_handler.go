package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/kafka"
)

// topicAgentCompleted is produced by ai-service's agent worker. The Go side has
// no generated struct for it (it's otherwise Python-internal), so we decode just
// the fields we need locally.
const topicAgentCompleted = "agent.completed.v1"

// agentCompletedHandler fires the low-AI-confidence escalation (Ops Spec §8) on
// the REAL signal — the agent loop's self-reported confidence — rather than the
// triage classifier's confidence (which is rule-firewalled and a different
// stage). A low-confidence agent run means the drafted reply is uncertain, so a
// senior agent should review it.
type agentCompletedHandler struct {
	pool   *pgxpool.Pool
	logger *zerolog.Logger
}

// agentCompletedPayload mirrors the fields we use from agent.completed.v1
// (confidence is set only when status == "succeeded").
type agentCompletedPayload struct {
	TicketID   string   `json:"ticket_id"`
	Status     string   `json:"status"`
	Confidence *float64 `json:"confidence"`
}

func newAgentCompletedHandler(pool *pgxpool.Pool, l *zerolog.Logger) kafka.HandlerFunc {
	h := &agentCompletedHandler{pool: pool, logger: l}
	return h.handle
}

const lowConfidenceThreshold = 0.5

func (h *agentCompletedHandler) handle(ctx context.Context, value []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(value, &env); err != nil {
		return fmt.Errorf("unmarshal envelope: %w", err)
	}
	rawPayload, err := json.Marshal(env.Payload)
	if err != nil {
		return fmt.Errorf("re-marshal payload: %w", err)
	}
	var p agentCompletedPayload
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		return fmt.Errorf("unmarshal agent.completed payload: %w", err)
	}

	// Only a succeeded run carries a meaningful confidence; a failed/timeout run
	// is handled by the agent-error draft path, not escalated here.
	if p.Status != "succeeded" || p.Confidence == nil {
		return nil
	}
	if *p.Confidence <= 0 || *p.Confidence >= lowConfidenceThreshold {
		return nil
	}
	ticketID, err := uuid.Parse(p.TicketID)
	if err != nil {
		h.logger.Warn().Str("ticket_id", p.TicketID).Msg("agent.completed: bad ticket_id; skipping")
		return nil
	}

	// createEscalation is idempotent on (ticket_id, reason), so a redelivery or a
	// re-run of the agent won't double-escalate.
	createEscalation(ctx, h.pool, h.logger, ticketID, escalationTrigger{
		reason: reasonLowAIConfidence,
		toRole: roleSeniorAgent,
		level:  2,
		detail: fmt.Sprintf("agent-loop confidence %.2f below %.2f — reply needs senior review", *p.Confidence, lowConfidenceThreshold),
	})
	return nil
}
