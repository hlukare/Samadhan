package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
)

// handlePublicComplaintStatus is the ONLY unauthenticated endpoint: a customer
// self-service status lookup by complaint reference + last-4 of their
// registered mobile (anti-enumeration). Returns status + dates only — never
// any PII (no name, phone, or message content). A miss and a wrong-phone both
// return a generic 404 so the reference space can't be probed.
func handlePublicComplaintStatus(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		ref := strings.TrimSpace(r.URL.Query().Get("ref"))
		last4 := strings.TrimSpace(r.URL.Query().Get("phone_last4"))
		if ref == "" || len(last4) != 4 {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_request",
				"ref and a 4-digit phone_last4 are required")
			return
		}

		var status, openedAt string
		var resolvedAt, resDeadline *string
		var rbiReportable bool
		err := pool.QueryRow(ctx, `
			SELECT t.status, t.opened_at::text, t.resolved_at::text,
			       t.sla_resolution_deadline::text, t.rbi_reportable
			  FROM tickets t
			  JOIN identities i ON i.customer_id = t.customer_id AND i.type = 'phone'
			 WHERE t.ticket_no = $1 AND t.deleted_at IS NULL
			   AND right(i.value, 4) = $2
			 LIMIT 1`, ref, last4).
			Scan(&status, &openedAt, &resolvedAt, &resDeadline, &rbiReportable)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "not_found",
				"no complaint matches that reference and mobile number")
			return
		}
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("public status lookup")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"ticket_no":           ref,
			"status":              status,
			"opened_at":           openedAt,
			"resolved_at":         resolvedAt,
			"resolution_deadline": resDeadline,
			"rbi_reportable":      rbiReportable,
		})
	}
}

type publicFeedbackRequest struct {
	Ref        string `json:"ref"`
	PhoneLast4 string `json:"phone_last4"`
	Rating     int    `json:"rating"`
	Comment    string `json:"comment,omitempty"`
}

// handlePublicFeedback captures a CSAT rating from the customer on the public
// status page, after a complaint is resolved/closed. Unauthenticated, guarded
// by the same ref + phone-last4 anti-enumeration check. One rating per ticket
// (latest wins).
func handlePublicFeedback(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var body publicFeedbackRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		ref := strings.TrimSpace(body.Ref)
		last4 := strings.TrimSpace(body.PhoneLast4)
		if ref == "" || len(last4) != 4 || body.Rating < 1 || body.Rating > 5 {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_request",
				"ref, 4-digit phone_last4, and rating 1-5 are required")
			return
		}

		var ticketID, status string
		err := pool.QueryRow(ctx, `
			SELECT t.id::text, t.status
			  FROM tickets t
			  JOIN identities i ON i.customer_id = t.customer_id AND i.type = 'phone'
			 WHERE t.ticket_no = $1 AND t.deleted_at IS NULL
			   AND right(i.value, 4) = $2
			 LIMIT 1`, ref, last4).Scan(&ticketID, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "not_found",
				"no complaint matches that reference and mobile number")
			return
		}
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("public feedback lookup")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if status != "resolved" && status != "closed" {
			httpx.WriteError(w, http.StatusConflict, "not_resolved",
				"feedback can be given once your complaint is resolved")
			return
		}

		if _, err := pool.Exec(ctx, `
			INSERT INTO ticket_feedback (ticket_id, rating, comment)
			VALUES ($1, $2, $3)
			ON CONFLICT (ticket_id)
			DO UPDATE SET rating = EXCLUDED.rating, comment = EXCLUDED.comment, at = NOW()`,
			ticketID, body.Rating, nullIfEmpty(body.Comment)); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("insert ticket_feedback")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}
