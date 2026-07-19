package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
)

// ----- GET /v1/compliance/erasure-requests --------------------------------
// Lists customers with a pending DPDP erasure request (Ops Spec §11.3) plus
// every customer whose redaction has already been completed in the last
// 30 days, so the compliance dashboard can show recent activity.

type erasureRow struct {
	CustomerID         string     `json:"customer_id"`
	CIF                *string    `json:"cif"`
	Name               *string    `json:"name"`
	ErasureRequestedAt time.Time  `json:"erasure_requested_at"`
	ErasureCompletedAt *time.Time `json:"erasure_completed_at"`
	RedactionEvents    int        `json:"redaction_events"`
}

func handleListErasureRequests(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		rows, err := pool.Query(ctx, `
			SELECT c.id::text, c.cif, c.name,
			       c.erasure_requested_at, c.erasure_completed_at,
			       (SELECT count(*) FROM redaction_log rl WHERE rl.customer_id = c.id)
			  FROM customers c
			 WHERE c.erasure_requested_at IS NOT NULL
			   AND (c.erasure_completed_at IS NULL
			        OR c.erasure_completed_at > NOW() - INTERVAL '30 days')
			 ORDER BY c.erasure_completed_at IS NULL DESC,
			          c.erasure_requested_at DESC`)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("query erasure_requests")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()

		out := make([]erasureRow, 0, 32)
		for rows.Next() {
			var e erasureRow
			if err := rows.Scan(&e.CustomerID, &e.CIF, &e.Name,
				&e.ErasureRequestedAt, &e.ErasureCompletedAt,
				&e.RedactionEvents); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("scan erasure row")
				continue
			}
			out = append(out, e)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"erasure_requests": out,
			"count":            len(out),
		})
	}
}

// ----- POST /v1/customers/{id}/erasure-request -----------------------------
// Marks a customer for DPDP erasure (Ops Spec §11.3). Idempotent: a second
// call on the same customer returns 200 with the original timestamp.
//
// Writes a system-scoped audit_events row in the same transaction so the
// request is hash-chained from the moment it's recorded.

type erasureRequestResponse struct {
	CustomerID         string    `json:"customer_id"`
	ErasureRequestedAt time.Time `json:"erasure_requested_at"`
	AuditEventID       string    `json:"audit_event_id"`
	AlreadyRequested   bool      `json:"already_requested"`
}

func handleRequestErasure(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		idStr := r.PathValue("id")
		customerID, err := uuid.Parse(idStr)
		if err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "")
			return
		}
		user := auth.FromContext(ctx)
		if user == nil { // belt and braces — RequireRole already ran
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}

		tx, err := pool.Begin(ctx)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("begin tx")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		// Lock the customer row so a concurrent retry sees a consistent state.
		var existing *time.Time
		err = tx.QueryRow(ctx,
			`SELECT erasure_requested_at FROM customers WHERE id = $1 FOR UPDATE`,
			customerID,
		).Scan(&existing)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "not_found", "")
			return
		}
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("lock customer")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		already := existing != nil
		var requestedAt time.Time
		if already {
			requestedAt = *existing
		} else {
			if err := tx.QueryRow(ctx, `
				UPDATE customers SET erasure_requested_at = NOW()
				 WHERE id = $1 RETURNING erasure_requested_at`,
				customerID,
			).Scan(&requestedAt); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("update customer")
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
		}

		after, _ := json.Marshal(map[string]any{
			"customer_id":          customerID.String(),
			"erasure_requested_at": requestedAt,
			"requested_by":         user.Username,
		})
		ev, err := audit.AppendInTx(ctx, tx, audit.Event{
			Scope:      "system",
			ActorType:  "compliance",
			ActorID:    resolveActorUserID(ctx, pool, user),
			Action:     "erasure_requested",
			AfterState: after,
			Reason:     fmt.Sprintf("DPDP erasure requested for customer %s", customerID),
		})
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("audit append")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		if err := tx.Commit(ctx); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("commit")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		status := http.StatusCreated
		if already {
			status = http.StatusOK
		}
		log.FromContext(ctx).Info().
			Str("customer_id", customerID.String()).
			Str("by", user.Username).
			Bool("already_requested", already).
			Msg("erasure requested")
		httpx.WriteJSON(w, status, erasureRequestResponse{
			CustomerID:         customerID.String(),
			ErasureRequestedAt: requestedAt,
			AuditEventID:       ev.ID.String(),
			AlreadyRequested:   already,
		})
	}
}
