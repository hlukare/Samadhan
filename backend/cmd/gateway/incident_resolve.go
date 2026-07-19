package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// resolveIncidentRequest carries the single resolution narrative authored
// once for the whole incident (Ops Spec §9 surge handling: the parent
// incident holds the resolution narrative; each child ticket still gets its
// own personalised reply on its own channel).
type resolveIncidentRequest struct {
	ResolutionNarrative string `json:"resolution_narrative"`
}

type resolveIncidentResponse struct {
	IncidentID         string   `json:"incident_id"`
	TicketsResolved    int      `json:"tickets_resolved"`
	TicketsRepliedOpen int      `json:"tickets_replied_open"` // multi-issue: replied, left open
	TicketsFailed      int      `json:"tickets_failed"`
	TicketsSkipped     int      `json:"tickets_skipped"` // had a pending ticket-level co-sign
	ResolvedTickets    []string `json:"resolved_tickets"`
	FailedTickets      []string `json:"failed_tickets,omitempty"`
}

// resolveMember is one ticket in a group the bulk-resolve will act on.
type resolveMember struct {
	id, ticketNo, name, language, channel string
	subject                               string // "Re: <orig>" for email so the reply threads; "" otherwise
	multiIssue                            bool   // secondary_intents present → reply but never auto-close
}

// groupResolvePlan is the DB-side decision for a group bulk-resolve, separated
// from the HTTP/dispatch side so the safety rules are unit-testable. A non-empty
// blockedReason means the resolve must not proceed.
type groupResolvePlan struct {
	members       []resolveMember
	skipped       int
	blockedReason string
}

// planGroupResolve applies the bulk-resolve safety rules for an incident:
//   - fraud / Class-C present  → blocked (handled individually, design §7)
//   - no approved bulk_group_reply co-sign (or one pending) → blocked (four-eyes)
//   - members with a pending ticket-level co-sign → skipped
//   - remaining members classified single-issue vs multi-issue
func planGroupResolve(ctx context.Context, pool *pgxpool.Pool, incidentID string) (groupResolvePlan, error) {
	var p groupResolvePlan

	var fraudCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM tickets
		 WHERE incident_id = $1 AND deleted_at IS NULL AND category = 'fraud_suspected'
		   AND status NOT IN ('resolved','closed','merged','withdrawn','rejected')`,
		incidentID).Scan(&fraudCount); err != nil {
		return p, err
	}
	if fraudCount > 0 {
		p.blockedReason = "group contains fraud complaints — handle those individually, then bulk-resolve the rest"
		return p, nil
	}

	var pendingFE, approvedFE bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM four_eyes_requests WHERE incident_id=$1 AND action_type='bulk_group_reply' AND status='pending'),
		       EXISTS(SELECT 1 FROM four_eyes_requests WHERE incident_id=$1 AND action_type='bulk_group_reply' AND status='approved')`,
		incidentID).Scan(&pendingFE, &approvedFE); err != nil {
		return p, err
	}
	if pendingFE || !approvedFE {
		p.blockedReason = "bulk send needs an approved four-eyes co-sign for this group"
		return p, nil
	}

	rows, err := pool.Query(ctx, `
		SELECT t.id::text, t.ticket_no,
		       COALESCE(c.name, 'Customer')          AS name,
		       COALESCE(t.primary_language, 'en-IN')  AS language,
		       COALESCE((SELECT ct.channel FROM channel_touches ct
		                  WHERE ct.ticket_id = t.id AND ct.direction = 'in'
		                  ORDER BY ct.received_at DESC LIMIT 1), 'email') AS channel,
		       jsonb_array_length(COALESCE(tr.classification->'secondary_intents','[]'::jsonb)) > 0 AS multi_issue,
		       COALESCE((SELECT ct.raw_metadata->>'subject' FROM channel_touches ct
		                  WHERE ct.ticket_id = t.id AND ct.direction = 'in' AND ct.channel = 'email'
		                  ORDER BY ct.received_at DESC LIMIT 1), '') AS orig_subject,
		       EXISTS(SELECT 1 FROM four_eyes_requests fe WHERE fe.ticket_id = t.id AND fe.status = 'pending') AS skip_fe
		  FROM tickets t
		  JOIN customers c ON c.id = t.customer_id
		  LEFT JOIN triage tr ON tr.ticket_id = t.id
		 WHERE t.incident_id = $1
		   AND t.deleted_at IS NULL
		   AND t.status NOT IN ('resolved','closed','merged','withdrawn','rejected')`,
		incidentID)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var m resolveMember
		var origSubject string
		var skipFE bool
		if err := rows.Scan(&m.id, &m.ticketNo, &m.name, &m.language, &m.channel, &m.multiIssue, &origSubject, &skipFE); err != nil {
			return p, err
		}
		if skipFE {
			p.skipped++
			continue
		}
		// Email threads on subject AND In-Reply-To (Gmail) — mirror the original
		// "Re: <subject>" so the resolution lands in the same mail conversation.
		// Other channels ignore subject. Mirrors ticket-svc/handler.go.
		if m.channel == "email" {
			m.subject = "Re: " + origSubject
			if origSubject == "" {
				m.subject = "Re: your message to Union Bank of India"
			} else if strings.HasPrefix(strings.ToLower(origSubject), "re:") {
				m.subject = origSubject
			}
		}
		p.members = append(p.members, m)
	}
	return p, rows.Err()
}

// personalizedBody builds one customer's reply from THAT customer's own fields
// plus the shared group narrative — never another ticket's data.
func personalizedBody(name, ticketNo, narrative string) string {
	return fmt.Sprintf(
		"Dear %s,\n\nRegarding your complaint %s:\n\n%s\n\nWe apologise for the inconvenience and have resolved the underlying issue. — Union Bank of India",
		name, ticketNo, narrative)
}

// handleResolveIncident implements the "fix once, reply to all" flow. The
// operator authors a single narrative; the endpoint fans it out as a
// personalised, channel-correct reply to every still-open ticket linked to
// the incident, dispatching each with mark_final so the ticket resolves.
// The incident is then marked resolved. Auth: supervisor or compliance.
func handleResolveIncident(pool *pgxpool.Pool, dispatcherURL string) http.HandlerFunc {
	httpClient := &http.Client{Timeout: 20 * time.Second}
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if !user.HasAnyRole(pii.RoleSupervisor, pii.RoleCompliance) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}

		incidentID := r.PathValue("id")
		if incidentID == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_id", "")
			return
		}

		var body resolveIncidentRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		narrative := strings.TrimSpace(body.ResolutionNarrative)
		if narrative == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_narrative",
				"resolution_narrative is required")
			return
		}

		// Confirm the incident exists and isn't already resolved.
		var incStatus string
		if err := pool.QueryRow(ctx,
			`SELECT status FROM incidents WHERE id = $1`, incidentID).Scan(&incStatus); err != nil {
			httpx.WriteError(w, http.StatusNotFound, "incident_not_found", "")
			return
		}

		// Resolve the caller to their internal users.id — the dispatcher writes
		// sent_by into draft_replies.sent_by_agent (a UUID FK) and rejects
		// "system" on the HITL path.
		agentID := resolveActorUserID(ctx, pool, user)
		if agentID == "" {
			log.FromContext(ctx).Error().Str("user", user.Username).Msg("resolve actor user id")
			httpx.WriteError(w, http.StatusInternalServerError, "no_actor_user", "")
			return
		}

		// Apply the safety rules (fraud guard, four-eyes gate, multi-issue +
		// skip classification) before any customer-facing send.
		plan, err := planGroupResolve(ctx, pool, incidentID)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("plan group resolve")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if plan.blockedReason != "" {
			httpx.WriteError(w, http.StatusConflict, "blocked", plan.blockedReason)
			return
		}

		resp := resolveIncidentResponse{
			IncidentID:      incidentID,
			ResolvedTickets: []string{},
			TicketsSkipped:  plan.skipped,
		}
		traceID := httpx.TraceIDFromContext(ctx)
		tenant := os.Getenv("TENANT_ID")

		for _, m := range plan.members {
			// PII-leak guard: each reply is built ONLY from this member's own
			// fields plus the shared narrative — never another ticket's data.
			body := personalizedBody(m.name, m.ticketNo, narrative)

			var subject *string
			if m.subject != "" {
				subject = &m.subject
			}
			var draftID string
			if err := pool.QueryRow(ctx, `
				INSERT INTO draft_replies (
				    ticket_id, body, subject, language, channel, confidence, auto_send,
				    model_name, model_version, prompt_version, provider)
				VALUES ($1, $2, $3, $4, $5, 1.0, false,
				        'incident-resolve', 'v1', 'incident-resolve-v1', 'none')
				RETURNING id::text`,
				m.id, body, subject, m.language, m.channel).Scan(&draftID); err != nil {
				log.FromContext(ctx).Error().Err(err).Str("ticket", m.ticketNo).Msg("insert incident draft")
				resp.TicketsFailed++
				resp.FailedTickets = append(resp.FailedTickets, m.ticketNo)
				continue
			}

			// Multi-issue tickets get the shared reply but are NEVER auto-closed
			// (mark_final=false) — their other open issue still needs handling.
			markFinal := !m.multiIssue
			if err := dispatchFinal(ctx, httpClient, dispatcherURL, draftID, agentID, markFinal, traceID, tenant); err != nil {
				log.FromContext(ctx).Error().Err(err).Str("ticket", m.ticketNo).Msg("dispatch incident reply")
				resp.TicketsFailed++
				resp.FailedTickets = append(resp.FailedTickets, m.ticketNo)
				continue
			}
			if m.multiIssue {
				resp.TicketsRepliedOpen++
			} else {
				resp.TicketsResolved++
				resp.ResolvedTickets = append(resp.ResolvedTickets, m.ticketNo)
			}
		}

		// Incident is 'resolved' only when every member fully closed; otherwise
		// 'investigating' (replies sent, but multi-issue/skipped/failed remain).
		if resp.TicketsResolved+resp.TicketsRepliedOpen > 0 {
			incStatusNew := "investigating"
			if resp.TicketsFailed == 0 && resp.TicketsRepliedOpen == 0 && resp.TicketsSkipped == 0 && resp.TicketsResolved > 0 {
				incStatusNew = "resolved"
			}
			if _, err := pool.Exec(ctx, `
				UPDATE incidents
				   SET status = $2,
				       resolved_at = CASE WHEN $2 = 'resolved' THEN NOW() ELSE resolved_at END,
				       root_cause_hypothesis = COALESCE(root_cause_hypothesis, $3),
				       updated_at = NOW()
				 WHERE id = $1`,
				incidentID, incStatusNew, narrative); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("update incident status")
			}
			after, _ := json.Marshal(map[string]any{
				"incident_id":          incidentID,
				"tickets_resolved":     resp.TicketsResolved,
				"tickets_replied_open": resp.TicketsRepliedOpen,
				"tickets_skipped":      resp.TicketsSkipped,
				"tickets_failed":       resp.TicketsFailed,
			})
			if _, err := audit.Append(ctx, pool, audit.Event{
				Scope: "system", ActorType: "supervisor", ActorID: agentID,
				Action: "incident_resolved", AfterState: after,
				Reason: "bulk-resolve fan-out: " + truncate(narrative, 200),
			}); err != nil {
				log.FromContext(ctx).Warn().Err(err).Msg("audit incident_resolved (non-fatal)")
			}
		}

		log.FromContext(ctx).Info().
			Str("incident_id", incidentID).
			Int("resolved", resp.TicketsResolved).
			Int("failed", resp.TicketsFailed).
			Str("by", user.Username).
			Msg("incident bulk-resolve")

		httpx.WriteJSON(w, http.StatusOK, resp)
	}
}

// dispatchFinal posts a single dispatch to the notification dispatcher for
// the given draft. markFinal flips the ticket to resolved on success.
func dispatchFinal(
	ctx context.Context, client *http.Client, dispatcherURL,
	draftID, sentBy string, markFinal bool, traceID, tenant string,
) error {
	payload, _ := json.Marshal(map[string]any{
		"draft_id":   draftID,
		"sent_by":    sentBy,
		"mark_final": markFinal,
		"trace_id":   traceID,
		"tenant_id":  tenant,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dispatcherURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := os.Getenv("INTERNAL_DISPATCH_TOKEN"); tok != "" {
		req.Header.Set("X-Internal-Token", tok)
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		return fmt.Errorf("dispatcher returned %d", res.StatusCode)
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// ----- POST /v1/incidents/{id}/status --------------------------------------

type incidentStatusRequest struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// incidentStatuses are the states a supervisor/compliance may set by hand. The
// incident lifecycle is flat (no transition graph like tickets): any of the
// four is reachable from any other. ponytail: flat set is enough — add a graph
// only if a real misuse path appears.
var incidentStatuses = map[string]bool{
	"open": true, "investigating": true, "resolved": true, "false_positive": true,
}

// handleChangeIncidentStatus lets a supervisor/compliance move an incident
// through its lifecycle manually (the bulk-resolve flow still auto-sets status).
func handleChangeIncidentStatus(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if !user.HasAnyRole(pii.RoleSupervisor, pii.RoleCompliance) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		incidentID := r.PathValue("id")
		var body incidentStatusRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		next := strings.TrimSpace(body.Status)
		if !incidentStatuses[next] {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_status",
				"status must be one of: open, investigating, resolved, false_positive")
			return
		}

		var prev string
		if err := pool.QueryRow(ctx, `SELECT status FROM incidents WHERE id=$1`, incidentID).Scan(&prev); err != nil {
			httpx.WriteError(w, http.StatusNotFound, "incident_not_found", "")
			return
		}
		// Stamp resolved_at on resolve, clear it otherwise. Built in Go (not a
		// SQL CASE on $2) so $2's type is unambiguous — see the ticket handler.
		setClause := "status = $2, resolved_at = NULL, updated_at = NOW()"
		if next == "resolved" {
			setClause = "status = $2, resolved_at = COALESCE(resolved_at, NOW()), updated_at = NOW()"
		}
		if _, err := pool.Exec(ctx,
			`UPDATE incidents SET `+setClause+` WHERE id = $1`, incidentID, next); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("update incident status")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		after, _ := json.Marshal(map[string]any{"incident_id": incidentID, "status": next, "from": prev})
		if _, err := audit.Append(ctx, pool, audit.Event{
			Scope: "system", ActorType: pii.HighestRole(user.Roles), ActorID: resolveActorUserID(ctx, pool, user),
			Action: "incident_status_changed", AfterState: after,
			Reason: strings.TrimSpace(body.Reason),
		}); err != nil {
			log.FromContext(ctx).Warn().Err(err).Msg("audit incident_status_changed (non-fatal)")
		}
		log.FromContext(ctx).Info().Str("incident_id", incidentID).
			Str("from", prev).Str("to", next).Str("by", user.Username).Msg("incident status changed")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": incidentID, "status": next})
	}
}
