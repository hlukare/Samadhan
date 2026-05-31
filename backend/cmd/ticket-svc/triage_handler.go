package main

import (
	"context"
	"encoding/json"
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

// newTriageHandler wires the consumer of complaints.triaged.v1.
//
// Persists the triage row (1:1 with tickets) and updates the denormalised
// triage columns on the ticket row, plus the category_id FK. Single
// transaction — either both writes land or neither.
//
// When the triage assigns resolution_class=B (Ops Spec §5), also:
//   - inserts an ops_actions row in 'requested' state
//   - publishes ops.action.requested.v1 so the ops-actioner can pick it up
//
// Idempotent on ticket_id: re-triage of the same ticket overwrites the
// existing triage row and re-applies the denorm. A re-trigger of class-B
// flow emits a fresh ops.action.requested — dedup is the consumer's job.
func newTriageHandler(pool *pgxpool.Pool, producer *kafka.Producer, l *zerolog.Logger) kafka.HandlerFunc {
	h := &triageHandler{pool: pool, producer: producer, logger: l}
	return h.handle
}

type triageHandler struct {
	pool     *pgxpool.Pool
	producer *kafka.Producer
	logger   *zerolog.Logger
}

func (h *triageHandler) handle(ctx context.Context, value []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(value, &env); err != nil {
		return fmt.Errorf("unmarshal envelope: %w", err)
	}
	rawPayload, err := json.Marshal(env.Payload)
	if err != nil {
		return fmt.Errorf("re-marshal payload: %w", err)
	}
	var payload events.ComplaintsTriagedPayload
	if err := json.Unmarshal(rawPayload, &payload); err != nil {
		return fmt.Errorf("unmarshal triaged payload: %w", err)
	}

	ticketID, err := uuid.Parse(payload.TicketID)
	if err != nil {
		return fmt.Errorf("parse ticket_id: %w", err)
	}
	triageID, err := uuid.Parse(payload.TriageID)
	if err != nil {
		triageID = uuid.New()
	}

	if err := h.apply(ctx, ticketID, triageID, &payload); err != nil {
		return fmt.Errorf("apply triage: %w", err)
	}

	h.logger.Info().
		Str("ticket_id", payload.TicketID).
		Str("primary_intent", payload.Classification.PrimaryIntent).
		Strs("secondary_intents", payload.Classification.SecondaryIntents).
		Str("resolution_class", payload.Classification.ResolutionClass).
		Str("severity", payload.Classification.Severity).
		Bool("rbi_reportable", payload.RBIReportable).
		Float64("confidence", payload.Confidence).
		Msg("ticket triaged")

	merged := false
	if payload.MergeDecision != nil && payload.MergeDecision.Action != events.MergeActionNone {
		if err := h.applyMergeDecision(ctx, ticketID, payload.MergeDecision); err != nil {
			h.logger.Error().Err(err).
				Str("ticket_id", payload.TicketID).
				Str("action", payload.MergeDecision.Action).
				Msg("merge decision apply failed")
		} else {
			// Both merge_into and reopen absorb this transient ticket into a
			// parent, so it inherits the parent's downstream work.
			merged = payload.MergeDecision.Action == events.MergeActionMergeInto ||
				payload.MergeDecision.Action == events.MergeActionReopen
		}
	}

	// Merged children inherit the parent's queue/ops/escalations — skip all
	// downstream work.
	if !merged {
		if err := h.routeToQueue(ctx, ticketID,
			payload.Classification.ResolutionClass,
			payload.Classification.PrimaryIntent,
		); err != nil {
			h.logger.Error().Err(err).
				Str("ticket_id", payload.TicketID).
				Msg("queue routing failed")
		}

		// Event-based escalations (Ops Spec section 8). Best-effort; never
		// blocks the rest of the pipeline.
		detectAndCreateEscalations(ctx, h.pool, h.logger, ticketID, &payload)

		// Class-B ops actions only fire for non-merged tickets — the parent
		// already owns (or will own) the chargeback / trace.
		if payload.Classification.ResolutionClass == events.ResolutionClassB {
			if err := h.requestOpsAction(ctx, ticketID, &env, &payload); err != nil {
				h.logger.Error().Err(err).
					Str("ticket_id", payload.TicketID).
					Msg("ops action dispatch failed")
			}
		}
	}
	return nil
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

// applyMergeDecision links the current ticket to the parent (Ops Spec §3
// rules 3–5). merge_into → status='merged' + parent_ticket_id; child_of →
// parent_ticket_id only (status stays 'triaged'). Audit-logged separately.
func (h *triageHandler) applyMergeDecision(
	ctx context.Context,
	ticketID uuid.UUID,
	d *events.MergeDecision,
) error {
	if d.ParentTicketID == nil || *d.ParentTicketID == "" {
		return fmt.Errorf("merge decision has no parent_ticket_id")
	}
	parentID, err := uuid.Parse(*d.ParentTicketID)
	if err != nil {
		return fmt.Errorf("parse parent_ticket_id: %w", err)
	}
	if parentID == ticketID {
		return fmt.Errorf("parent_ticket_id equals ticket_id; refusing self-merge")
	}

	switch d.Action {
	case events.MergeActionMergeInto:
		if _, err := h.pool.Exec(ctx, `
			UPDATE tickets SET
			    parent_ticket_id = $2,
			    status           = 'merged',
			    updated_at       = NOW()
			WHERE id = $1 AND status NOT IN ('resolved','closed','withdrawn','rejected')`,
			ticketID, parentID,
		); err != nil {
			return fmt.Errorf("merge_into update: %w", err)
		}
	case events.MergeActionChildOf:
		if _, err := h.pool.Exec(ctx, `
			UPDATE tickets SET
			    parent_ticket_id = $2,
			    updated_at       = NOW()
			WHERE id = $1`,
			ticketID, parentID,
		); err != nil {
			return fmt.Errorf("child_of update: %w", err)
		}
	case events.MergeActionReopen:
		// Re-contact within 30d (Ops Spec §10): reopen the resolved/closed
		// parent and absorb this transient ticket into it (its touch then
		// shows in the parent's conversation via the merged-child rollup).
		// 'triaged' = back in the active pool (there is no 'in_progress' in
		// the tickets_status_check constraint).
		if _, err := h.pool.Exec(ctx, `
			UPDATE tickets SET status = 'triaged', closed_at = NULL,
			    resolved_at = NULL, updated_at = NOW()
			WHERE id = $1 AND status IN ('resolved','closed')`,
			parentID,
		); err != nil {
			return fmt.Errorf("reopen parent update: %w", err)
		}
		if _, err := h.pool.Exec(ctx, `
			UPDATE tickets SET parent_ticket_id = $2, status = 'merged', updated_at = NOW()
			WHERE id = $1 AND status NOT IN ('resolved','closed','withdrawn','rejected')`,
			ticketID, parentID,
		); err != nil {
			return fmt.Errorf("reopen child merge: %w", err)
		}
	case events.MergeActionRelated:
		// Re-contact after 30d: keep this as a NEW ticket, link it to the
		// old one so the 360 view shows the prior history. Fresh SLA clock.
		if _, err := h.pool.Exec(ctx, `
			UPDATE tickets SET related_ticket_id = $2, updated_at = NOW()
			WHERE id = $1`,
			ticketID, parentID,
		); err != nil {
			return fmt.Errorf("related link update: %w", err)
		}
	default:
		return fmt.Errorf("unknown merge action: %s", d.Action)
	}

	score := 0.0
	if d.CosineScore != nil {
		score = *d.CosineScore
	}

	// Audit-chain the merge so the dedup decision is forensically reproducible.
	action := "child_linked"
	if d.Action == events.MergeActionMergeInto {
		action = "merged_into_parent"
	}
	auditAfter, _ := json.Marshal(map[string]any{
		"parent_ticket_id": parentID.String(),
		"action":           d.Action,
		"cosine_score":     score,
	})
	if _, err := audit.Append(ctx, h.pool, audit.Event{
		Scope:      "ticket",
		TicketID:   &ticketID,
		ActorType:  "ai",
		ActorID:    "ai-service.dedup",
		Action:     action,
		AfterState: auditAfter,
	}); err != nil {
		h.logger.Warn().Err(err).
			Str("ticket_id", ticketID.String()).
			Msg("audit merge failed (non-fatal)")
	}

	h.logger.Info().
		Str("ticket_id", ticketID.String()).
		Str("parent_ticket_id", parentID.String()).
		Str("action", d.Action).
		Float64("cosine", score).
		Msg("dedup merge applied")
	return nil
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

	// $2 cast explicitly so pgx can deduce a single type for the placeholder
	// used in both the column assignment and the subquery predicate.
	if _, err := tx.Exec(ctx, `
		UPDATE tickets SET
		    category         = $2::text,
		    category_id      = (SELECT id FROM complaint_categories WHERE code = $2::text),
		    sub_category     = $3,
		    product          = $4,
		    severity         = $5,
		    sentiment        = $6,
		    primary_language = $7,
		    rbi_reportable   = $8,
		    status           = CASE WHEN status = 'open' THEN 'triaged' ELSE status END,
		    updated_at       = NOW()
		WHERE id = $1`,
		ticketID,
		primary,
		p.Classification.SubCategory,
		p.Classification.Product,
		p.Classification.Severity,
		p.Classification.Sentiment,
		p.DetectedLanguage,
		p.RBIReportable,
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
