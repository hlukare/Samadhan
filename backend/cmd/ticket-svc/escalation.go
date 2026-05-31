package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/contracts/events"
)

// Roles in the Ops Spec section 8 ladder, ordered by level.
//
//	1 agent · 2 senior_agent · 3 supervisor · 4 ops_manager ·
//	5 compliance · 6 branch_head · 7 internal_ombudsman
const (
	roleSeniorAgent       = "senior_agent"
	roleSupervisor        = "supervisor"
	roleOpsManager        = "ops_manager"
	roleCompliance        = "compliance"
	roleBranchHead        = "branch_head"
	roleInternalOmbudsman = "internal_ombudsman"
)

// Trigger reason codes mirror the escalations.reason check constraint.
const (
	reasonRegulatoryPriority = "regulatory_priority"
	reasonLegalThreat        = "legal_threat"
	reasonCustomerRequest    = "customer_request"
	reasonFraudSuspected     = "fraud_suspected"
	reasonLowAIConfidence    = "low_ai_confidence"
	reasonCustomerRejection  = "customer_rejection"
)

// detectAndCreateEscalations fires the event-based triggers from Ops Spec
// section 8 — anything reachable from the triaged payload + first inbound
// channel touch. Time-based triggers (sla_breach_imminent, class_c_unpicked)
// need a background scheduler and land in a follow-up.
//
// Multiple triggers can fire on a single ticket; each one becomes a row.
// Best-effort: a failed insert logs but never blocks the triage pipeline.
func detectAndCreateEscalations(
	ctx context.Context,
	pool *pgxpool.Pool,
	logger *zerolog.Logger,
	ticketID uuid.UUID,
	p *events.ComplaintsTriagedPayload,
) {
	rawText, _ := loadFirstInboundText(ctx, pool, ticketID)
	lowerText := strings.ToLower(rawText)

	triggers := buildTriggers(lowerText, p)
	for _, t := range triggers {
		if _, err := pool.Exec(ctx, `
			INSERT INTO escalations (
			    ticket_id, from_user_id, to_user_id,
			    escalation_to_role, reason, reason_detail, escalation_level
			) VALUES ($1, NULL, NULL, $2, $3, $4, $5)`,
			ticketID, t.toRole, t.reason, t.detail, t.level,
		); err != nil {
			logger.Error().Err(err).
				Str("ticket_id", ticketID.String()).
				Str("reason", t.reason).
				Msg("escalation insert failed")
			continue
		}
		auditAfter, _ := json.Marshal(map[string]any{
			"reason":  t.reason,
			"to_role": t.toRole,
			"level":   t.level,
			"detail":  t.detail,
		})
		if _, err := audit.Append(ctx, pool, audit.Event{
			Scope:      "ticket",
			TicketID:   &ticketID,
			ActorType:  "system",
			ActorID:    "ticket-svc.escalation",
			Action:     "escalation_triggered",
			AfterState: auditAfter,
			Reason:     t.detail,
		}); err != nil {
			logger.Warn().Err(err).
				Str("ticket_id", ticketID.String()).
				Msg("audit escalation_triggered failed (non-fatal)")
		}
		logger.Info().
			Str("ticket_id", ticketID.String()).
			Str("reason", t.reason).
			Str("to_role", t.toRole).
			Int("level", t.level).
			Msg("escalation created")
	}
}

type escalationTrigger struct {
	reason string
	toRole string
	level  int
	detail string
}

// keyword groups are flat string-contains matches against lowercased text.
// Order matters within a list: the first match wins so reason_detail names
// the most specific phrase the customer used.
var (
	regulatorKeywords = []string{"ombudsman", "banking ombudsman", "reserve bank", " rbi "}
	legalKeywords     = []string{"consumer court", "consumer forum", "legal notice", "lawyer", "court"}
	supervisorKeywords = []string{"supervisor", "manager", "escalate this"}
)

func buildTriggers(lowerText string, p *events.ComplaintsTriagedPayload) []escalationTrigger {
	var triggers []escalationTrigger

	// 1. Regulator keyword → compliance
	if kw, ok := firstMatch(lowerText, regulatorKeywords); ok {
		triggers = append(triggers, escalationTrigger{
			reason: reasonRegulatoryPriority,
			toRole: roleCompliance,
			level:  5,
			detail: "regulator keyword in complaint text: " + strings.TrimSpace(kw),
		})
	}

	// 2. Legal threat → compliance
	if kw, ok := firstMatch(lowerText, legalKeywords); ok {
		triggers = append(triggers, escalationTrigger{
			reason: reasonLegalThreat,
			toRole: roleCompliance,
			level:  5,
			detail: "legal-threat keyword in complaint text: " + kw,
		})
	}

	// 3. Customer asks for supervisor → supervisor
	if kw, ok := firstMatch(lowerText, supervisorKeywords); ok {
		triggers = append(triggers, escalationTrigger{
			reason: reasonCustomerRequest,
			toRole: roleSupervisor,
			level:  3,
			detail: "customer asked for " + kw,
		})
	}

	// 4. Fraud (Ops Spec section 5 class C exception)
	if p.Classification.PrimaryIntent == "fraud_suspected" {
		triggers = append(triggers, escalationTrigger{
			reason: reasonFraudSuspected,
			toRole: roleSeniorAgent,
			level:  2,
			detail: "triage classified primary_intent=fraud_suspected",
		})
	}

	// 5. Low confidence → senior agent review
	if p.Confidence > 0 && p.Confidence < 0.5 {
		triggers = append(triggers, escalationTrigger{
			reason: reasonLowAIConfidence,
			toRole: roleSeniorAgent,
			level:  2,
			detail: fmt.Sprintf("triage confidence %.2f below 0.5 threshold", p.Confidence),
		})
	}

	return triggers
}

func firstMatch(haystack string, needles []string) (string, bool) {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return n, true
		}
	}
	return "", false
}

func loadFirstInboundText(ctx context.Context, pool *pgxpool.Pool, ticketID uuid.UUID) (string, error) {
	var text string
	err := pool.QueryRow(ctx, `
		SELECT raw_content
		  FROM channel_touches
		 WHERE ticket_id = $1 AND direction = 'in'
		 ORDER BY received_at ASC
		 LIMIT 1`,
		ticketID,
	).Scan(&text)
	if err != nil {
		return "", err
	}
	return text, nil
}
