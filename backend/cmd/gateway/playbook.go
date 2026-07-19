package main

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// The resolution playbook is the data-driven SOP per complaint category
// (resolution_playbooks). Each step carries a `signal` that auto-completes it
// from real ticket state (ops_action, reply, 4-eyes, status, annexure…), so the
// checklist reflects what has actually happened; 'manual' steps are ticked by
// the handler (ticket_playbook_progress). This is the "next-best actions"
// surface — what to DO to resolve, not just a canned reply.

type playbookStepDef struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Role   string `json:"role"`
	Signal string `json:"signal"`
	Detail string `json:"detail"`
}

type playbookStep struct {
	playbookStepDef
	Done    bool   `json:"done"`
	DoneVia string `json:"done_via,omitempty"` // "auto" | "manual"
}

type playbookView struct {
	Category        string         `json:"category"`
	ResolutionClass string         `json:"resolution_class"`
	Title           string         `json:"title"`
	Steps           []playbookStep `json:"steps"`
}

// playbookFacts are the per-ticket signals a step can auto-complete on.
type playbookFacts struct {
	otpVerified      bool
	replySent        bool
	opsRequested     bool
	opsCompleted     bool
	cardBlock        bool
	fourEyesApproved bool
	statusResolved   bool
	annexure         bool
	ioReview         bool
}

func autoSignalDone(signal string, f playbookFacts) bool {
	switch signal {
	case "otp_verified":
		return f.otpVerified
	case "reply_sent":
		return f.replySent
	case "ops_requested":
		return f.opsRequested
	case "ops_completed":
		return f.opsCompleted
	case "card_block":
		return f.cardBlock
	case "four_eyes_approved":
		return f.fourEyesApproved
	case "status_resolved":
		return f.statusResolved
	case "annexure":
		return f.annexure
	case "io_review":
		return f.ioReview
	default: // "manual" and anything unknown → only a manual check-off completes it
		return false
	}
}

func terminalStatus(s string) bool {
	switch s {
	case "resolved", "closed":
		return true
	}
	return false
}

// loadPlaybookSteps returns the raw SOP for a category, or (nil,false) if none.
func loadPlaybookSteps(ctx context.Context, pool *pgxpool.Pool, category string) (*playbookView, []byte, bool) {
	var v playbookView
	var stepsJSON []byte
	err := pool.QueryRow(ctx, `
		SELECT category, resolution_class, title, steps
		  FROM resolution_playbooks WHERE category = $1`, category,
	).Scan(&v.Category, &v.ResolutionClass, &v.Title, &stepsJSON)
	if err != nil {
		return nil, nil, false
	}
	return &v, stepsJSON, true
}

func buildSteps(stepsJSON []byte, f playbookFacts, manual map[string]bool) []playbookStep {
	var defs []playbookStepDef
	_ = json.Unmarshal(stepsJSON, &defs)
	out := make([]playbookStep, 0, len(defs))
	for _, d := range defs {
		s := playbookStep{playbookStepDef: d}
		if autoSignalDone(d.Signal, f) {
			s.Done, s.DoneVia = true, "auto"
		} else if manual[d.Key] {
			s.Done, s.DoneVia = true, "manual"
		}
		out = append(out, s)
	}
	return out
}

// attachTicketPlaybook computes the resolution checklist for a fully-populated
// ticket detail and sets t.Playbook. Best-effort: no playbook for the category
// (or no category yet) just leaves it nil.
func attachTicketPlaybook(ctx context.Context, pool *pgxpool.Pool, t *ticketDetail) {
	if t.Category == nil || *t.Category == "" {
		return
	}
	view, stepsJSON, ok := loadPlaybookSteps(ctx, pool, *t.Category)
	if !ok {
		return
	}

	f := playbookFacts{
		otpVerified:    t.AssuranceTier == "VERIFIED",
		statusResolved: terminalStatus(t.Status),
		annexure:       t.LatestAnnexure != nil,
		ioReview:       len(t.IOReviews) > 0,
	}
	for _, ct := range t.ChannelTouches {
		if ct.Direction == "out" {
			f.replySent = true
			break
		}
	}
	for _, a := range t.OpsActions {
		f.opsRequested = true
		if a.Status == "completed" {
			f.opsCompleted = true
		}
		if a.Kind == "card_block" {
			f.cardBlock = true
		}
	}
	// 4-eyes approved is the one signal not already on the detail payload.
	_ = pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM four_eyes_requests
		         WHERE ticket_id = $1 AND status = 'approved')`, t.ID,
	).Scan(&f.fourEyesApproved)

	manual := loadManualProgress(ctx, pool, t.ID)
	view.Steps = buildSteps(stepsJSON, f, manual)
	t.Playbook = view
}

// incidentPlaybook returns the category SOP for an incident — the per-incident
// next-best-action (the procedure to apply to every affected ticket). Each
// signal is aggregated from the affected tickets: a step is "done" only when
// EVERY affected (non-deleted) ticket has completed it, so the cluster checklist
// stays consistent with the per-ticket playbooks instead of drifting.
func incidentPlaybook(ctx context.Context, pool *pgxpool.Pool, incidentID, category, status string) *playbookView {
	view, stepsJSON, ok := loadPlaybookSteps(ctx, pool, category)
	if !ok {
		return nil
	}
	view.Steps = buildSteps(stepsJSON, aggregateIncidentFacts(ctx, pool, incidentID, status), map[string]bool{})
	return view
}

// aggregateIncidentFacts rolls the per-ticket playbook signals up to the
// incident: a signal is true only when ALL affected tickets satisfy it (n>0).
// otp_verified is per-customer, not a cluster action, so it's left false.
func aggregateIncidentFacts(ctx context.Context, pool *pgxpool.Pool, incidentID, status string) playbookFacts {
	var n, replyN, opsReqN, opsDoneN, cardN, annexN, ioN, resolvedN int
	err := pool.QueryRow(ctx, `
		SELECT count(*),
		       count(*) FILTER (WHERE EXISTS(SELECT 1 FROM channel_touches ct WHERE ct.ticket_id=t.id AND ct.direction='out')),
		       count(*) FILTER (WHERE EXISTS(SELECT 1 FROM ops_actions o WHERE o.ticket_id=t.id)),
		       count(*) FILTER (WHERE EXISTS(SELECT 1 FROM ops_actions o WHERE o.ticket_id=t.id AND o.status='completed')),
		       count(*) FILTER (WHERE EXISTS(SELECT 1 FROM ops_actions o WHERE o.ticket_id=t.id AND o.kind='card_block')),
		       count(*) FILTER (WHERE EXISTS(SELECT 1 FROM annexure_a_reports a WHERE a.ticket_id=t.id)),
		       count(*) FILTER (WHERE EXISTS(SELECT 1 FROM internal_ombudsman_reviews i WHERE i.ticket_id=t.id)),
		       count(*) FILTER (WHERE t.status IN ('resolved','closed'))
		  FROM tickets t
		 WHERE t.incident_id=$1 AND t.deleted_at IS NULL`,
		incidentID).Scan(&n, &replyN, &opsReqN, &opsDoneN, &cardN, &annexN, &ioN, &resolvedN)
	if err != nil || n == 0 {
		return playbookFacts{statusResolved: status == "resolved"}
	}
	var fourEyes bool
	_ = pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM four_eyes_requests
		         WHERE incident_id=$1 AND action_type='bulk_group_reply' AND status='approved')`,
		incidentID).Scan(&fourEyes)
	return playbookFacts{
		replySent:        replyN == n,
		opsRequested:     opsReqN == n,
		opsCompleted:     opsDoneN == n,
		cardBlock:        cardN == n,
		annexure:         annexN == n,
		ioReview:         ioN == n,
		fourEyesApproved: fourEyes,
		statusResolved:   status == "resolved" || resolvedN == n,
	}
}

func loadManualProgress(ctx context.Context, pool *pgxpool.Pool, ticketID string) map[string]bool {
	done := map[string]bool{}
	rows, err := pool.Query(ctx,
		`SELECT step_key FROM ticket_playbook_progress WHERE ticket_id = $1`, ticketID)
	if err != nil {
		return done
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err == nil {
			done[k] = true
		}
	}
	return done
}

// ----- POST /v1/tickets/{id}/playbook/{step_key} ---------------------------

type playbookCheckRequest struct {
	Done bool    `json:"done"`           // true = check, false = uncheck
	Note *string `json:"note,omitempty"` // optional handler note
}

// handlePlaybookCheck records (or clears) a manual playbook step completion.
// Auto-signalled steps don't need this — they derive from ticket state — but a
// handler may still tick one to mark it done / not-applicable. Audited.
func handlePlaybookCheck(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if !user.HasAnyRole(pii.RoleAgent, pii.RoleSupervisor, pii.RoleCompliance) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		ticketID := r.PathValue("id")
		stepKey := r.PathValue("step_key")
		tid, err := parseUUID(ticketID)
		if err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_ticket_id", "")
			return
		}
		if stepKey == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_step_key", "")
			return
		}
		var body playbookCheckRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		actor := callerUserID(ctx, pool, user)

		if body.Done {
			if _, err := pool.Exec(ctx, `
				INSERT INTO ticket_playbook_progress (ticket_id, step_key, completed_by, note)
				VALUES ($1, $2, $3, $4)
				ON CONFLICT (ticket_id, step_key) DO UPDATE
				   SET completed_by = EXCLUDED.completed_by,
				       completed_at = NOW(),
				       note         = EXCLUDED.note`,
				ticketID, stepKey, nullUUID(actor), body.Note); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("playbook check insert")
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
		} else {
			if _, err := pool.Exec(ctx,
				`DELETE FROM ticket_playbook_progress WHERE ticket_id = $1 AND step_key = $2`,
				ticketID, stepKey); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
		}

		action := "playbook_step_checked"
		if !body.Done {
			action = "playbook_step_unchecked"
		}
		after, _ := json.Marshal(map[string]any{"step_key": stepKey, "done": body.Done})
		if _, err := audit.Append(ctx, pool, audit.Event{
			Scope: "ticket", TicketID: tid, ActorType: pii.HighestRole(user.Roles),
			ActorID: actor, Action: action, AfterState: after,
		}); err != nil {
			log.FromContext(ctx).Warn().Err(err).Msg("audit playbook step (non-fatal)")
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"step_key": stepKey, "done": body.Done})
	}
}
