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
)

// Materialisation helpers for the pre-create reorder (design §3.5). The
// classified-event handler decides — from the dedup merge_decision — whether an
// inbound message becomes a NEW ticket or is APPENDED to / REOPENS an existing
// one, with no transient row. createTicket() (handler.go) covers the new path;
// the helpers here cover append + reopen.

// rowQuerier is satisfied by both *pgxpool.Pool and pgx.Tx, so the helpers work
// inside or outside a transaction.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// appendInboundTouch records an inbound message as a channel_touch on an
// EXISTING ticket — the reorder's "append instead of create" path. Mirrors the
// inbound-touch insert in createTicket; returns the new touch id.
func appendInboundTouch(
	ctx context.Context,
	q rowQuerier,
	ticketID, convoID uuid.UUID,
	channel, content string,
	externalThreadID *string,
	attachmentsJSON []byte,
	receivedAt time.Time,
) (uuid.UUID, error) {
	if len(attachmentsJSON) == 0 {
		attachmentsJSON = []byte("[]")
	}
	var touchID uuid.UUID
	err := q.QueryRow(ctx, `
		INSERT INTO channel_touches
		    (ticket_id, conversation_id, channel, direction, raw_content, received_at, external_thread_id, attachments)
		VALUES ($1, $2, $3, 'in', $4, $5, $6, $7::jsonb)
		RETURNING id`,
		ticketID, convoID, channel, content, receivedAt, externalThreadID, attachmentsJSON,
	).Scan(&touchID)
	return touchID, err
}

// reopenTicket flips a soft-resolved/closed ticket back into the active pool and
// clears its terminal timestamps (design §3.3 / Ops Spec §10). 'triaged' = the
// active pool (there is no 'in_progress' in the status CHECK).
func reopenTicket(ctx context.Context, pool *pgxpool.Pool, ticketID uuid.UUID) error {
	_, err := pool.Exec(ctx, `
		UPDATE tickets SET status='triaged', resolved_at=NULL, closed_at=NULL, updated_at=NOW()
		WHERE id=$1 AND status IN ('resolved','closed')`,
		ticketID)
	return err
}

// materializeResult reports what the classified message became.
type materializeResult struct {
	TicketID uuid.UUID
	Action   string // new | append | reopen | child_of | related
	IsNew    bool   // true => a fresh ticket row was created (needs triage/route/ack)
	TicketNo string // set when IsNew
}

// materializer turns a classified message into the right ticket state with NO
// transient row (design §3.5). It reuses the DB-only halves of the existing
// handlers (createTicket / apply / routeToQueue) — none of which touch the
// producer — so the decision is fully testable against a real Postgres. The
// publishing side (ack, ops event, post-materialize emit) lives in the handler.
type materializer struct {
	pool    *pgxpool.Pool
	logger  *zerolog.Logger
	tickets *handler       // createTicket (DB only)
	triage  *triageHandler // apply, routeToQueue (DB only)
}

func newMaterializer(pool *pgxpool.Pool, logger *zerolog.Logger) *materializer {
	return &materializer{
		pool:    pool,
		logger:  logger,
		tickets: &handler{pool: pool, logger: logger},
		triage:  &triageHandler{pool: pool, logger: logger},
	}
}

// materialize applies the dedup/identity decision. merge_decision maps to:
//   - nil/none  -> new ticket
//   - merge_into -> append onto parent (same issue; no new ticket)
//   - reopen    -> reopen parent + append (re-contact within grace)
//   - child_of  -> new ticket linked via parent_ticket_id
//   - related   -> new ticket linked via related_ticket_id
func (m *materializer) materialize(
	ctx context.Context,
	convoID uuid.UUID,
	p *events.ComplaintsClassifiedPayload,
	occurredAt time.Time,
) (*materializeResult, error) {
	action := events.MergeActionNone
	var parent *uuid.UUID
	if p.MergeDecision != nil && p.MergeDecision.Action != "" {
		action = p.MergeDecision.Action
		if p.MergeDecision.ParentTicketID != nil && *p.MergeDecision.ParentTicketID != "" {
			pid, err := uuid.Parse(*p.MergeDecision.ParentTicketID)
			if err != nil {
				return nil, fmt.Errorf("parse parent_ticket_id: %w", err)
			}
			parent = &pid
		}
	}
	// Same-CUSTOMER guard: honor a merge/link/reopen only when the parent ticket
	// belongs to the same customer. Dedup already scopes its cosine search to the
	// customer and checks category, so a surviving merge is a genuine duplicate —
	// unify it into one ticket even ACROSS channels (Ops Spec Case 4: "same
	// customer, three channels, same issue → single ticket id"; the inbound touch
	// carries its own channel, so the merged ticket shows the full cross-channel
	// thread). We still refuse to swallow a message into a DIFFERENT customer's
	// grievance — e.g. an explicit ticket-no reference (Rule 1) to someone else's.
	if parent != nil {
		var parentCustomer uuid.UUID
		if err := m.pool.QueryRow(ctx,
			`SELECT customer_id FROM tickets WHERE id=$1`, *parent).Scan(&parentCustomer); err != nil {
			return nil, fmt.Errorf("load parent customer: %w", err)
		}
		thisCustomer, perr := uuid.Parse(p.CustomerID)
		if perr != nil || parentCustomer != thisCustomer {
			m.logger.Info().
				Str("parent_ticket_id", parent.String()).
				Str("customer_id", p.CustomerID).
				Msg("dropped cross-customer merge → new ticket")
			parent = nil
		}
	}
	// A merge/reopen/link action with no parent degrades to a plain new ticket.
	if parent == nil {
		action = events.MergeActionNone
	}

	switch action {
	case events.MergeActionMergeInto, events.MergeActionReopen:
		if action == events.MergeActionReopen {
			if err := reopenTicket(ctx, m.pool, *parent); err != nil {
				return nil, fmt.Errorf("reopen parent: %w", err)
			}
		}
		thread := threadPtr(p.ExternalThreadID)
		if _, err := appendInboundTouch(ctx, m.pool, *parent, convoID, p.Channel, p.ContentText,
			thread, attachmentsJSON(p.Attachments), occurredAt); err != nil {
			return nil, fmt.Errorf("append touch to parent: %w", err)
		}
		m.auditDedupDecision(ctx, *parent, action, cosineOf(p))
		act := "append"
		if action == events.MergeActionReopen {
			act = "reopen"
		}
		return &materializeResult{TicketID: *parent, Action: act, IsNew: false}, nil

	default: // none, child_of, related -> a new ticket (optionally linked)
		created, err := m.tickets.createTicket(ctx, classifiedToIdentified(p), convoID, occurredAt)
		if err != nil {
			return nil, fmt.Errorf("create ticket: %w", err)
		}
		if parent != nil {
			col := "related_ticket_id"
			if action == events.MergeActionChildOf {
				col = "parent_ticket_id"
			}
			if _, err := m.pool.Exec(ctx,
				fmt.Sprintf("UPDATE tickets SET %s=$2, updated_at=NOW() WHERE id=$1", col),
				created.ticketID, *parent); err != nil {
				return nil, fmt.Errorf("link %s: %w", col, err)
			}
			m.auditDedupDecision(ctx, created.ticketID, action, cosineOf(p))
		}
		// Persist triage either way (360 view + audit trail) — DB-only.
		triaged := classifiedToTriaged(p, created.ticketID)
		if err := m.triage.apply(ctx, created.ticketID, uuid.New(), triaged); err != nil {
			return nil, fmt.Errorf("persist triage: %w", err)
		}

		// NB: requests (kind=request) and chit-chat never reach materialize —
		// the conversation router answers them ticketlessly. Only grievances
		// (kind=complaint) materialise here.
		if err := m.triage.routeToQueue(ctx, created.ticketID,
			p.Classification.ResolutionClass, p.Classification.PrimaryIntent); err != nil {
			m.logger.Warn().Err(err).Str("ticket_id", created.ticketID.String()).Msg("route failed (non-fatal)")
		}
		// Auto-push to the least-loaded available agent staffing the queue. Best-
		// effort: an unstaffed queue just leaves the ticket for claim-next.
		if err := m.triage.autoAssign(ctx, created.ticketID); err != nil {
			m.logger.Warn().Err(err).Str("ticket_id", created.ticketID.String()).Msg("auto-assign failed (non-fatal)")
		}
		resAction := "new"
		switch action {
		case events.MergeActionChildOf:
			resAction = "child_of"
		case events.MergeActionRelated:
			resAction = "related"
		}
		return &materializeResult{TicketID: created.ticketID, Action: resAction, IsNew: true, TicketNo: created.ticketNo}, nil
	}
}

// auditDedupDecision records why this message was linked to / absorbed into a
// parent (Ops Spec §11.4) — the forensic trail the pre-create reorder would
// otherwise lose, since the decision moved out of the old applyMergeDecision.
// Action names match the old code: merge_into → "merged_into_parent", the link
// actions (child_of/related/reopen) → "child_linked". Best-effort.
func (m *materializer) auditDedupDecision(ctx context.Context, ticketID uuid.UUID, action string, cosine *float64) {
	score := 0.0
	if cosine != nil {
		score = *cosine
	}
	name := "child_linked"
	if action == events.MergeActionMergeInto {
		name = "merged_into_parent"
	}
	after, _ := json.Marshal(map[string]any{"action": action, "cosine_score": score})
	if _, err := audit.Append(ctx, m.pool, audit.Event{
		Scope:      "ticket",
		TicketID:   &ticketID,
		ActorType:  "ai",
		ActorID:    "ai-service.dedup",
		Action:     name,
		AfterState: after,
	}); err != nil {
		m.logger.Warn().Err(err).Str("ticket_id", ticketID.String()).
			Msg("audit dedup decision failed (non-fatal)")
	}
}

func cosineOf(p *events.ComplaintsClassifiedPayload) *float64 {
	if p.MergeDecision == nil {
		return nil
	}
	return p.MergeDecision.CosineScore
}

func threadPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func attachmentsJSON(a []events.Attachment) []byte {
	if len(a) == 0 {
		return []byte("[]")
	}
	b, err := json.Marshal(a)
	if err != nil {
		return []byte("[]")
	}
	return b
}

func classifiedToIdentified(p *events.ComplaintsClassifiedPayload) *events.ComplaintsIdentifiedPayload {
	return &events.ComplaintsIdentifiedPayload{
		RawEventID:       p.RawEventID,
		CustomerID:       p.CustomerID,
		Channel:          p.Channel,
		RawContentText:   p.ContentText,
		ExternalThreadID: p.ExternalThreadID,
		RawMetadata:      p.RawMetadata,
		Attachments:      p.Attachments,
	}
}

func classifiedToTriaged(p *events.ComplaintsClassifiedPayload, ticketID uuid.UUID) *events.ComplaintsTriagedPayload {
	return &events.ComplaintsTriagedPayload{
		TicketID:            ticketID.String(),
		TriageID:            uuid.NewString(),
		Classification:      p.Classification,
		RBIReportable:       p.RBIReportable,
		RBIReportingReason:  p.RBIReportingReason,
		RootCauseHypothesis: p.RootCauseHypothesis,
		Confidence:          p.Confidence,
		Rationale:           p.Rationale,
		DetectedLanguage:    p.DetectedLanguage,
		ModelFingerprint:    p.ModelFingerprint,
	}
}
