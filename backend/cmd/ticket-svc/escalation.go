package main

import (
	"context"
	"encoding/json"
	"regexp"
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

	for _, t := range buildTriggers(lowerText, p) {
		createEscalation(ctx, pool, logger, ticketID, t)
	}
}

// createEscalation inserts ONE escalation idempotently — a duplicate (ticket_id,
// reason) is a no-op, so a Kafka redelivery or a re-triage never double-fires
// the same escalation. On a real insert it audit-chains the event. Shared by the
// triage-time detector and the agent-completed (low-confidence) path.
func createEscalation(
	ctx context.Context,
	pool *pgxpool.Pool,
	logger *zerolog.Logger,
	ticketID uuid.UUID,
	t escalationTrigger,
) {
	tag, err := pool.Exec(ctx, `
		INSERT INTO escalations (
		    ticket_id, from_user_id, to_user_id,
		    escalation_to_role, reason, reason_detail, escalation_level
		)
		SELECT $1, NULL, NULL, $2, $3, $4, $5
		 WHERE NOT EXISTS (
		     SELECT 1 FROM escalations WHERE ticket_id = $1 AND reason = $3
		 )`,
		ticketID, t.toRole, t.reason, t.detail, t.level,
	)
	if err != nil {
		logger.Error().Err(err).
			Str("ticket_id", ticketID.String()).
			Str("reason", t.reason).
			Msg("escalation insert failed")
		return
	}
	if tag.RowsAffected() == 0 {
		return // already escalated for this reason — skip duplicate audit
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

type escalationTrigger struct {
	reason string
	toRole string
	level  int
	detail string
}

// keyword groups are WORD-BOUNDARY matches against lowercased text — so
// "court" no longer fires on "courtesy"/"Court Road", and "rbi" needs no
// space-padding hack. Order matters within a list: the first match wins so
// reason_detail names the most specific phrase the customer used.
type keyword struct {
	display string
	re      *regexp.Regexp
}

func words(ws ...string) []keyword {
	out := make([]keyword, len(ws))
	for i, w := range ws {
		out[i] = keyword{display: w, re: regexp.MustCompile(`\b` + regexp.QuoteMeta(w) + `\b`)}
	}
	return out
}

var (
	regulatorKeywords = words("ombudsman", "banking ombudsman", "reserve bank", "rbi")
	legalKeywords     = words("consumer court", "consumer forum", "legal notice", "lawyer", "court")
	// Explicit "talk to a human" requests are a canonical escalation trigger.
	supervisorKeywords = words("supervisor", "manager", "escalate this",
		"talk to a person", "talk to a human", "speak to someone", "real person", "human agent")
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

	// NB: low-AI-confidence escalation is NOT fired here — triage confidence is
	// the classifier's, not the reply pipeline's. It fires on agent.completed
	// (the agent-loop score) in agentCompletedHandler, which is the signal
	// Ops Spec §8 actually means.

	return triggers
}

func firstMatch(haystack string, needles []keyword) (string, bool) {
	for _, n := range needles {
		if n.re.MatchString(haystack) {
			return n.display, true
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
