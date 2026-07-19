package main

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// Allowed IO decisions (mirror the internal_ombudsman_reviews.decision CHECK,
// minus 'pending' which is the open state, not a decision).
var ioDecisions = map[string]bool{
	"upheld": true, "reversed": true, "partially_reversed": true,
}

type ioDecisionRequest struct {
	Decision       string `json:"decision"`
	Rationale      string `json:"rationale,omitempty"`
	NotifyCustomer bool   `json:"notify_customer,omitempty"`
}

// handleDecideIOReview records the Internal Ombudsman's decision on a pending
// review (RBI Internal Ombudsman Directions 2023 — the IO must independently
// decide and the customer be informed). Compliance-only. Closes the gap where
// IO reviews could only ever be opened, never resolved.
func handleDecideIOReview(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		// Route is already complianceOnly-wrapped; defensive re-check.
		if !user.HasAnyRole(pii.RoleCompliance) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		reviewID := r.PathValue("id")
		var body ioDecisionRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		decision := strings.TrimSpace(body.Decision)
		if !ioDecisions[decision] {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_decision",
				"decision must be one of: upheld, reversed, partially_reversed")
			return
		}
		reviewerID := resolveActorUserID(ctx, pool, user)

		// Only a pending review may be decided (no double-decide).
		tag, err := pool.Exec(ctx, `
			UPDATE internal_ombudsman_reviews
			   SET decision = $2,
			       reviewer_id = $3,
			       decided_at = NOW(),
			       rationale = NULLIF($4, ''),
			       customer_notified_at = CASE WHEN $5 THEN NOW() ELSE customer_notified_at END
			 WHERE id = $1 AND (decision IS NULL OR decision = 'pending')`,
			reviewID, decision, nullUUID(reviewerID), strings.TrimSpace(body.Rationale), body.NotifyCustomer)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("decide io review")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if tag.RowsAffected() == 0 {
			httpx.WriteError(w, http.StatusConflict, "not_decidable",
				"review not found or already decided")
			return
		}

		var ticketID string
		_ = pool.QueryRow(ctx, `SELECT ticket_id::text FROM internal_ombudsman_reviews WHERE id=$1`, reviewID).
			Scan(&ticketID)

		// A reversed / partially-reversed decision means the bank's resolution
		// was wrong — re-open the ticket so it can be re-worked under the IO's
		// direction. 'upheld' leaves it terminal. Non-fatal: the decision is
		// already recorded; a failed reopen is logged, not rolled back.
		if decision != "upheld" && ticketID != "" {
			if _, err := pool.Exec(ctx, `
				UPDATE tickets SET status = 'triaged', resolved_at = NULL,
				    closed_at = NULL, updated_at = NOW()
				 WHERE id = $1 AND status IN ('resolved','closed')`,
				ticketID,
			); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("reopen on io reversal (non-fatal)")
			}
		}

		tid, _ := parseUUID(ticketID)
		after, _ := json.Marshal(map[string]any{
			"decision": decision, "notified_customer": body.NotifyCustomer,
		})
		if _, err := audit.Append(ctx, pool, audit.Event{
			Scope: "ticket", TicketID: tid, ActorType: pii.HighestRole(user.Roles),
			ActorID: reviewerID, Action: "io_review_decided", AfterState: after,
			Reason: "IO decision: " + decision,
		}); err != nil {
			log.FromContext(ctx).Warn().Err(err).Msg("audit io_review_decided (non-fatal)")
		}
		log.FromContext(ctx).Info().Str("review_id", reviewID).Str("decision", decision).
			Str("by", user.Username).Msg("io review decided")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": reviewID, "decision": decision})
	}
}
