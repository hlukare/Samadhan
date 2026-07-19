package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/kafka"
)

// triageHandler owns the DB writes that turn a classification into ticket
// state: the triage row + denorms (apply), queue routing (routeToQueue), and
// the class-B ops.action.requested emit (requestOpsAction). The materializer
// reuses the producer-free halves (apply, routeToQueue); classifiedHandler
// drives the producer-ful half (requestOpsAction).
type triageHandler struct {
	pool     *pgxpool.Pool
	producer *kafka.Producer
	logger   *zerolog.Logger
}

// routeToQueue resolves the target queue per Ops Spec section 7 and sets
// tickets.assigned_queue_id atomically. Mapping (in precedence order):
//
//	tier in (WEALTH, VIP)   + home_branch -> q_branch_<code>_wealth
//	class C / kyc_issue                   -> q_central_kyc
//	class C / *                           -> q_central_fraud
//	class B            + home_branch      -> q_branch_<code>_service
//	class B (no home_branch — overflow)   -> q_central_contact_centre
//	class A / unknown                     -> q_central_contact_centre
func (h *triageHandler) routeToQueue(
	ctx context.Context,
	ticketID uuid.UUID,
	class, primaryIntent string,
) error {
	var tier string
	var branchSlug *string // lowercased BR-MUM-01 → "mum"; nil if no home_branch
	err := h.pool.QueryRow(ctx, `
		SELECT c.tier, lower(split_part(b.code, '-', 2))
		  FROM tickets t
		  JOIN customers c ON c.id = t.customer_id
		  LEFT JOIN branches b ON b.id = c.home_branch_id
		 WHERE t.id = $1`,
		ticketID,
	).Scan(&tier, &branchSlug)
	if err != nil {
		return fmt.Errorf("lookup ticket customer: %w", err)
	}

	queueName := resolveQueueName(class, primaryIntent, tier, branchSlug)
	tag, err := h.pool.Exec(ctx, `
		UPDATE tickets SET
		    assigned_queue_id = (SELECT id FROM agent_queues WHERE name = $2),
		    assigned_at       = NOW(),
		    updated_at        = NOW()
		WHERE id = $1`,
		ticketID, queueName,
	)
	if err != nil {
		return fmt.Errorf("assign queue: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("ticket %s not found for queue assign", ticketID)
	}

	// Audit-chain the routing decision so the timeline shows queue selection
	// alongside triage. Best-effort: a chain failure shouldn't block the
	// downstream class-B flow.
	auditAfter, _ := json.Marshal(map[string]any{
		"queue": queueName,
		"class": class,
		"tier":  tier,
	})
	if _, err := audit.Append(ctx, h.pool, audit.Event{
		Scope:      "ticket",
		TicketID:   &ticketID,
		ActorType:  "system",
		ActorID:    "ticket-svc.router",
		Action:     "routing_assigned",
		AfterState: auditAfter,
	}); err != nil {
		h.logger.Warn().Err(err).
			Str("ticket_id", ticketID.String()).
			Msg("audit routing_assigned failed (non-fatal)")
	}

	h.logger.Info().
		Str("ticket_id", ticketID.String()).
		Str("queue", queueName).
		Str("class", class).
		Str("tier", tier).
		Msg("ticket routed to queue")
	return nil
}

// autoAssign pushes a freshly-routed ticket to the least-loaded AVAILABLE agent
// staffing its queue, per the chosen model (auto-push to least-loaded). Eligible
// = a queue_memberships row for the ticket's queue (active), presence
// 'available', skill_level ≥ the queue's skill_required, and current open
// workload below the agent's capacity. No eligible agent → the ticket stays
// unassigned in the queue for claim-next / supervisor assignment (the graceful,
// realistic fallback — never block ticket creation on staffing).
//
// Bookkeeping mirrors the gateway's claim-next exactly (ticket_assignments row
// with reason 'initial_assignment', assigned_by NULL = system, the same
// workload definition) so a ticket assigned three ways — auto, claimed, or
// reassigned — looks identical in the assignment history and audit chain.
// DB-only and best-effort: a failure logs and leaves the ticket queued.
func (h *triageHandler) autoAssign(ctx context.Context, ticketID uuid.UUID) error {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// workloadExpr counts an agent's live (non-terminal) assigned tickets —
	// the same definition the gateway uses for the reassign board.
	const workloadExpr = `(SELECT count(*) FROM tickets wt
	         WHERE wt.assigned_to = u.id
	           AND wt.deleted_at IS NULL
	           AND wt.status NOT IN ('resolved','closed','withdrawn','rejected','merged'))`

	var agentID, agentName, queueID string
	err = tx.QueryRow(ctx, `
		SELECT u.id::text,
		       COALESCE(NULLIF(u.display_name, ''), u.username),
		       qm.queue_id::text
		  FROM users u
		  JOIN user_roles ur        ON ur.user_id = u.id
		  JOIN roles ro             ON ro.id = ur.role_id AND ro.name = 'agent'
		  JOIN queue_memberships qm ON qm.user_id = u.id AND qm.active = TRUE
		  JOIN agent_queues aq      ON aq.id = qm.queue_id
		  JOIN agent_presence p     ON p.user_id = u.id
		 WHERE qm.queue_id = (SELECT assigned_queue_id FROM tickets WHERE id = $1)
		   AND u.status = 'active'
		   AND u.deleted_at IS NULL
		   AND p.status = 'available'
		   AND qm.skill_level >= aq.skill_required
		   AND `+workloadExpr+` < p.capacity
		 ORDER BY `+workloadExpr+` ASC, qm.skill_level DESC, u.id
		 LIMIT 1`,
		ticketID,
	).Scan(&agentID, &agentName, &queueID)
	if errors.Is(err, pgx.ErrNoRows) {
		h.logger.Info().Str("ticket_id", ticketID.String()).
			Msg("auto-assign: no available agent for queue; left for claim-next")
		return nil
	}
	if err != nil {
		return fmt.Errorf("pick agent: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO ticket_assignments (ticket_id, user_id, queue_id, assigned_by, reason)
		VALUES ($1, $2, $3, NULL, 'initial_assignment')`,
		ticketID, agentID, queueID); err != nil {
		return fmt.Errorf("insert assignment: %w", err)
	}
	// Set the denorm + advance status to 'assigned' (only from the early states
	// a freshly-materialised ticket can be in; never clobber a later state).
	if _, err := tx.Exec(ctx, `
		UPDATE tickets SET
		    assigned_to = $2,
		    assigned_at = NOW(),
		    status      = CASE WHEN status IN ('open','triaged') THEN 'assigned' ELSE status END,
		    updated_at  = NOW()
		 WHERE id = $1`,
		ticketID, agentID); err != nil {
		return fmt.Errorf("set assigned_to: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	// Audit best-effort on the pool, matching routeToQueue's separate-append
	// pattern (a chain hiccup must not undo a committed assignment).
	after, _ := json.Marshal(map[string]any{"assigned_to": agentID, "via": "auto_load_balance"})
	if _, err := audit.Append(ctx, h.pool, audit.Event{
		Scope:      "ticket",
		TicketID:   &ticketID,
		ActorType:  "system",
		ActorID:    "ticket-svc.assigner",
		Action:     "ticket_auto_assigned",
		AfterState: after,
	}); err != nil {
		h.logger.Warn().Err(err).Str("ticket_id", ticketID.String()).
			Msg("audit ticket_auto_assigned failed (non-fatal)")
	}

	h.logger.Info().
		Str("ticket_id", ticketID.String()).
		Str("agent", agentName).
		Msg("ticket auto-assigned (least-loaded)")
	return nil
}

func resolveQueueName(class, primaryIntent, tier string, branchSlug *string) string {
	hasBranch := branchSlug != nil && *branchSlug != ""
	if (tier == "WEALTH" || tier == "VIP") && hasBranch {
		return "q_branch_" + *branchSlug + "_wealth"
	}
	switch class {
	case events.ResolutionClassC:
		if primaryIntent == "kyc_issue" {
			return "q_central_kyc"
		}
		return "q_central_fraud"
	case events.ResolutionClassB:
		if hasBranch {
			return "q_branch_" + *branchSlug + "_service"
		}
		return "q_central_contact_centre"
	default: // A and any unknown
		return "q_central_contact_centre"
	}
}

func (h *triageHandler) apply(
	ctx context.Context,
	ticketID, triageID uuid.UUID,
	p *events.ComplaintsTriagedPayload,
) error {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	classificationJSON, err := json.Marshal(p.Classification)
	if err != nil {
		return fmt.Errorf("marshal classification: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO triage (
		    ticket_id, triage_id, classification, confidence,
		    rbi_reportable, rbi_reporting_reason, root_cause_hypothesis,
		    rationale, detected_language,
		    model_name, model_version, prompt_version, provider
		) VALUES (
		    $1, $2, $3::jsonb, $4,
		    $5, $6, $7,
		    $8, $9,
		    $10, $11, $12, $13
		)
		ON CONFLICT (ticket_id) DO UPDATE SET
		    triage_id              = EXCLUDED.triage_id,
		    classification         = EXCLUDED.classification,
		    confidence             = EXCLUDED.confidence,
		    rbi_reportable         = EXCLUDED.rbi_reportable,
		    rbi_reporting_reason   = EXCLUDED.rbi_reporting_reason,
		    root_cause_hypothesis  = EXCLUDED.root_cause_hypothesis,
		    rationale              = EXCLUDED.rationale,
		    detected_language      = EXCLUDED.detected_language,
		    model_name             = EXCLUDED.model_name,
		    model_version          = EXCLUDED.model_version,
		    prompt_version         = EXCLUDED.prompt_version,
		    provider               = EXCLUDED.provider,
		    created_at             = NOW()
		`,
		ticketID, triageID, classificationJSON, p.Confidence,
		p.RBIReportable, p.RBIReportingReason, p.RootCauseHypothesis,
		p.Rationale, p.DetectedLanguage,
		p.ModelFingerprint.ModelName, p.ModelFingerprint.ModelVersion,
		p.ModelFingerprint.PromptVersion, p.ModelFingerprint.Provider,
	); err != nil {
		return fmt.Errorf("upsert triage: %w", err)
	}

	primary := p.Classification.PrimaryIntent
	if primary == "" {
		primary = p.Classification.Category
	}

	// Multi-label triage (Ops Spec §4): persist secondary intents instead of
	// discarding them. Empty/nil → '[]' so the column stays a valid JSON array.
	secondaryJSON, _ := json.Marshal(p.Classification.SecondaryIntents)
	if len(p.Classification.SecondaryIntents) == 0 {
		secondaryJSON = []byte("[]")
	}

	// $2 cast explicitly so pgx can deduce a single type for the placeholder
	// used in both the column assignment and the subquery predicate.
	if _, err := tx.Exec(ctx, `
		UPDATE tickets SET
		    category          = $2::text,
		    category_id       = (SELECT id FROM complaint_categories WHERE code = $2::text),
		    sub_category      = $3,
		    product           = $4,
		    severity          = $5,
		    sentiment         = $6,
		    primary_language  = $7,
		    rbi_reportable    = $8,
		    secondary_intents = $9::jsonb,
		    status            = CASE WHEN status = 'open' THEN 'triaged' ELSE status END,
		    updated_at        = NOW()
		WHERE id = $1`,
		ticketID,
		primary,
		p.Classification.SubCategory,
		p.Classification.Product,
		p.Classification.Severity,
		p.Classification.Sentiment,
		p.DetectedLanguage,
		p.RBIReportable,
		string(secondaryJSON),
	); err != nil {
		return fmt.Errorf("update ticket denorms: %w", err)
	}

	// Hash-chained audit (Ops Spec §11.4). Atomic with the state writes
	// above — if the chain append fails we roll back the triage row too.
	auditAfter, _ := json.Marshal(map[string]any{
		"primary_intent":   primary,
		"resolution_class": p.Classification.ResolutionClass,
		"severity":         p.Classification.Severity,
		"rbi_reportable":   p.RBIReportable,
		"confidence":       p.Confidence,
	})
	if _, err := audit.AppendInTx(ctx, tx, audit.Event{
		Scope:      "ticket",
		TicketID:   &ticketID,
		ActorType:  "ai",
		ActorID:    "ai-service.triage",
		Action:     "triage_applied",
		AfterState: auditAfter,
	}); err != nil {
		return fmt.Errorf("audit triage_applied: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// ----- class-B → ops.action.requested ----------------------------------------

func (h *triageHandler) requestOpsAction(
	ctx context.Context,
	ticketID uuid.UUID,
	env *events.Envelope,
	p *events.ComplaintsTriagedPayload,
) error {
	primary := p.Classification.PrimaryIntent
	if primary == "" {
		primary = p.Classification.Category
	}
	kind, ok := categoryToActionKind[primary]
	if !ok {
		// Class B but we don't have a mapped action — log + skip rather than crash.
		h.logger.Warn().
			Str("category", primary).
			Str("ticket_id", ticketID.String()).
			Msg("class B with no mapped ops action kind; skipping")
		return nil
	}
	return h.requestOpsActionKind(ctx, ticketID, env, p, kind)
}

// requestOpsActionKind emits a specific ops.action.requested for a ticket. The
// class-B path resolves the kind from the category map; the fraud path (Ops Spec
// §5 Case 3) calls this directly with card_block — the one auto-action allowed
// in fraud. Persists the ops_actions row, audits it, and publishes the event.
func (h *triageHandler) requestOpsActionKind(
	ctx context.Context,
	ticketID uuid.UUID,
	env *events.Envelope,
	p *events.ComplaintsTriagedPayload,
	kind string,
) error {
	ticketNo, err := h.lookupTicketNo(ctx, ticketID)
	if err != nil {
		return fmt.Errorf("lookup ticket_no: %w", err)
	}

	reqPayload := buildRequestPayload(p)
	reqPayloadJSON, err := json.Marshal(reqPayload)
	if err != nil {
		return fmt.Errorf("marshal request_payload: %w", err)
	}

	actionID := uuid.New()
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO ops_actions (id, ticket_id, kind, status, request_payload, requested_at)
		VALUES ($1, $2, $3, 'requested', $4::jsonb, NOW())`,
		actionID, ticketID, kind, reqPayloadJSON,
	); err != nil {
		return fmt.Errorf("insert ops_actions: %w", err)
	}

	auditAfter, _ := json.Marshal(map[string]any{
		"action_id": actionID.String(),
		"kind":      kind,
	})
	if _, err := audit.Append(ctx, h.pool, audit.Event{
		Scope:      "ticket",
		TicketID:   &ticketID,
		ActorType:  "system",
		ActorID:    "ticket-svc.ops_dispatch",
		Action:     "ops_action_requested",
		AfterState: auditAfter,
	}); err != nil {
		h.logger.Warn().Err(err).
			Str("ticket_id", ticketID.String()).
			Msg("audit ops_action_requested failed (non-fatal)")
	}

	now := time.Now().UTC()
	causation := env.EventID
	priority := p.Classification.Severity
	out := &events.Envelope{
		EventID:       uuid.NewString(),
		EventType:     "ops.action.requested",
		SchemaVersion: "1.0",
		OccurredAt:    now,
		ProducedAt:    now,
		ProducedBy:    "ticket-svc",
		TraceID:       env.TraceID,
		CorrelationID: env.CorrelationID,
		CausationID:   &causation,
		TenantID:      env.TenantID,
		Payload: events.OpsActionRequestedPayload{
			ActionID:       actionID.String(),
			TicketID:       ticketID.String(),
			TicketNo:       ticketNo,
			Kind:           kind,
			RequestPayload: reqPayload,
			RequestedBy:    "ticket-svc",
			Priority:       &priority,
		},
	}
	if err := h.producer.Publish(ctx, events.TopicOpsActionRequested, out); err != nil {
		return fmt.Errorf("publish ops.action.requested: %w", err)
	}

	h.logger.Info().
		Str("ticket_id", ticketID.String()).
		Str("ticket_no", ticketNo).
		Str("action_id", actionID.String()).
		Str("kind", kind).
		Msg("ops action requested")
	return nil
}

func (h *triageHandler) lookupTicketNo(ctx context.Context, ticketID uuid.UUID) (string, error) {
	var ticketNo string
	err := h.pool.QueryRow(ctx, `SELECT ticket_no FROM tickets WHERE id = $1`, ticketID).Scan(&ticketNo)
	if err != nil {
		if err == pgx.ErrNoRows {
			return "", fmt.Errorf("ticket %s not found", ticketID)
		}
		return "", err
	}
	return ticketNo, nil
}

// categoryToActionKind maps the primary triage intent to a class-B downstream
// action kind (Ops Spec §5). Categories not listed here are class A or C and
// produce no ops action.
var categoryToActionKind = map[string]string{
	"upi_dispute":            events.OpsActionChargeback,
	"atm_dispute":            events.OpsActionChargeback,
	"card_dispute":           events.OpsActionChargeback,
	"neft_imps_dispute":      events.OpsActionNEFTTrace,
	"loan_grievance":         events.OpsActionLoanReview,
	"deposit_grievance":      events.OpsActionDepositReview,
	"internet_banking_issue": events.OpsActionTechInvestigation,
	"mobile_banking_issue":   events.OpsActionTechInvestigation,
	"branch_service":         events.OpsActionBranchFollowup,
}

// buildRequestPayload extracts the fields the actioner needs from the
// triage entities (amounts, transaction refs). Free-form on purpose — the
// actioner reads what it understands and ignores the rest.
func buildRequestPayload(p *events.ComplaintsTriagedPayload) map[string]any {
	payload := map[string]any{
		"primary_intent": p.Classification.PrimaryIntent,
		"product":        p.Classification.Product,
	}
	if p.Classification.SubCategory != nil && *p.Classification.SubCategory != "" {
		payload["sub_category"] = *p.Classification.SubCategory
	}
	if amounts, ok := p.Classification.Entities["amounts"]; ok {
		payload["amounts"] = amounts
	}
	if refs, ok := p.Classification.Entities["transaction_refs"]; ok {
		payload["transaction_refs"] = refs
	}
	return payload
}
