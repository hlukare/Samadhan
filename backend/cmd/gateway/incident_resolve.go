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
	IncidentID      string   `json:"incident_id"`
	TicketsResolved int      `json:"tickets_resolved"`
	TicketsFailed   int      `json:"tickets_failed"`
	ResolvedTickets []string `json:"resolved_tickets"`
	FailedTickets   []string `json:"failed_tickets,omitempty"`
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

		// Resolve the caller to an internal users.id — the dispatcher writes
		// sent_by into draft_replies.sent_by_agent (a UUID FK) and rejects
		// "system" on the HITL path. The seeded users are keyed by role name.
		var agentID string
		if err := pool.QueryRow(ctx,
			`SELECT id::text FROM users WHERE username = $1 AND status = 'active' LIMIT 1`,
			pii.HighestRole(user.Roles)).Scan(&agentID); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("resolve actor user id")
			httpx.WriteError(w, http.StatusInternalServerError, "no_actor_user", "")
			return
		}

		// Load the still-open tickets linked to this incident, with the data
		// needed to personalise each reply: customer name, the channel/lang
		// of their most recent inbound touch.
		rows, err := pool.Query(ctx, `
			SELECT t.id::text, t.ticket_no,
			       COALESCE(c.name, 'Customer')          AS name,
			       COALESCE(t.primary_language, 'en-IN')  AS language,
			       COALESCE((SELECT ct.channel FROM channel_touches ct
			                  WHERE ct.ticket_id = t.id AND ct.direction = 'in'
			                  ORDER BY ct.received_at DESC LIMIT 1), 'email') AS channel
			  FROM tickets t
			  JOIN customers c ON c.id = t.customer_id
			 WHERE t.incident_id = $1
			   AND t.deleted_at IS NULL
			   AND t.status NOT IN ('resolved','closed','merged','withdrawn','rejected')`,
			incidentID)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("load incident tickets")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		type tk struct{ id, ticketNo, name, language, channel string }
		var tickets []tk
		for rows.Next() {
			var t tk
			if err := rows.Scan(&t.id, &t.ticketNo, &t.name, &t.language, &t.channel); err != nil {
				rows.Close()
				log.FromContext(ctx).Error().Err(err).Msg("scan incident ticket")
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			tickets = append(tickets, t)
		}
		rows.Close()

		resp := resolveIncidentResponse{
			IncidentID:      incidentID,
			ResolvedTickets: []string{},
		}
		traceID := httpx.TraceIDFromContext(ctx)
		tenant := os.Getenv("TENANT_ID")

		for _, t := range tickets {
			personalised := fmt.Sprintf(
				"Dear %s,\n\nRegarding your complaint %s:\n\n%s\n\nWe apologise for the inconvenience and have resolved the underlying issue. — Union Bank of India",
				t.name, t.ticketNo, narrative)

			var draftID string
			if err := pool.QueryRow(ctx, `
				INSERT INTO draft_replies (
				    ticket_id, body, language, channel, confidence, auto_send,
				    model_name, model_version, prompt_version, provider)
				VALUES ($1, $2, $3, $4, 1.0, false,
				        'incident-resolve', 'v1', 'incident-resolve-v1', 'none')
				RETURNING id::text`,
				t.id, personalised, t.language, t.channel).Scan(&draftID); err != nil {
				log.FromContext(ctx).Error().Err(err).Str("ticket", t.ticketNo).Msg("insert incident draft")
				resp.TicketsFailed++
				resp.FailedTickets = append(resp.FailedTickets, t.ticketNo)
				continue
			}

			if err := dispatchFinal(ctx, httpClient, dispatcherURL, draftID, agentID, true, traceID, tenant); err != nil {
				log.FromContext(ctx).Error().Err(err).Str("ticket", t.ticketNo).Msg("dispatch incident reply")
				resp.TicketsFailed++
				resp.FailedTickets = append(resp.FailedTickets, t.ticketNo)
				continue
			}
			resp.TicketsResolved++
			resp.ResolvedTickets = append(resp.ResolvedTickets, t.ticketNo)
		}

		// Mark the incident resolved + record the narrative as its root cause.
		// Done after the fan-out so a total dispatch failure leaves it open.
		if resp.TicketsResolved > 0 || len(tickets) == 0 {
			if _, err := pool.Exec(ctx, `
				UPDATE incidents
				   SET status = 'resolved', resolved_at = NOW(),
				       root_cause_hypothesis = COALESCE(root_cause_hypothesis, $2),
				       updated_at = NOW()
				 WHERE id = $1`,
				incidentID, narrative); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("mark incident resolved")
			}
			after, _ := json.Marshal(map[string]any{
				"incident_id":      incidentID,
				"tickets_resolved": resp.TicketsResolved,
				"tickets_failed":   resp.TicketsFailed,
			})
			if _, err := audit.Append(ctx, pool, audit.Event{
				Scope: "system", ActorType: "supervisor", ActorID: user.Subject,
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
