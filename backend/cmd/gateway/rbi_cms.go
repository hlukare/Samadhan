package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// RBI CMS two-way: submit a ticket's Annexure-A to the (mock) RBI Complaint
// Management System and sync the status back, plus a monthly DSB/MIS aggregate
// return. All endpoints are compliance-only (wired via complianceOnly in
// main.go). The inbound direction (RBI CMS -> us) is ingestion-rbi-cms.

var rbiCMSClient = &http.Client{Timeout: 15 * time.Second}

// ----- POST /v1/tickets/{id}/rbi-cms/submit --------------------------------

func handleSubmitRBICMS(pool *pgxpool.Pool, rbiCMSURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		tid, err := parseUUID(r.PathValue("id"))
		if err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_ticket_id", "")
			return
		}
		ticketID := tid.String()

		// Latest Annexure-A for this ticket is what we submit.
		var ticketNo, annexureID string
		err = pool.QueryRow(ctx, `
			SELECT t.ticket_no, a.id::text
			  FROM tickets t
			  JOIN annexure_a_reports a ON a.ticket_id = t.id
			 WHERE t.id = $1 AND t.deleted_at IS NULL
			 ORDER BY a.generated_at DESC
			 LIMIT 1`, ticketID).Scan(&ticketNo, &annexureID)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusBadRequest, "no_annexure",
				"generate Annexure-A for this ticket before submitting to RBI CMS")
			return
		}
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		// Submit to the (mock) RBI CMS.
		payload, _ := json.Marshal(map[string]any{
			"ticket_no":         ticketNo,
			"annexure_ref":      annexureID,
			"complaint_summary": "Annexure-A for " + ticketNo,
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, rbiCMSURL+"/cms/submit", bytes.NewReader(payload))
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Trace-Id", httpx.TraceIDFromContext(ctx))
		res, err := rbiCMSClient.Do(req)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("rbi cms submit call")
			httpx.WriteError(w, http.StatusBadGateway, "rbi_cms_unreachable", "could not reach RBI CMS")
			return
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusCreated && res.StatusCode != http.StatusOK {
			httpx.WriteError(w, http.StatusBadGateway, "rbi_cms_rejected",
				fmt.Sprintf("RBI CMS returned %d", res.StatusCode))
			return
		}
		var cms struct {
			CMSSubmissionID string `json:"cms_submission_id"`
			Status          string `json:"status"`
		}
		if err := json.NewDecoder(res.Body).Decode(&cms); err != nil || cms.CMSSubmissionID == "" {
			httpx.WriteError(w, http.StatusBadGateway, "rbi_cms_bad_response", "")
			return
		}

		actor := callerUserID(ctx, pool, user)
		tx, err := pool.Begin(ctx)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		var submissionID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO rbi_cms_submissions
			       (ticket_id, annexure_report_id, cms_submission_id, status, submitted_by, submitted_at, last_synced_at)
			VALUES ($1, $2, $3, $4, $5, NOW(), NOW())
			ON CONFLICT (ticket_id) DO UPDATE
			   SET annexure_report_id = EXCLUDED.annexure_report_id,
			       cms_submission_id  = EXCLUDED.cms_submission_id,
			       status             = EXCLUDED.status,
			       submitted_by       = EXCLUDED.submitted_by,
			       submitted_at       = NOW(),
			       last_synced_at     = NOW(),
			       error_message      = NULL,
			       updated_at         = NOW()
			RETURNING id::text`,
			ticketID, annexureID, cms.CMSSubmissionID, cms.Status, nullUUID(actor)).Scan(&submissionID); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("insert rbi_cms_submission")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		// Keep the annexure stub columns in sync for the ticket-detail view.
		if _, err := tx.Exec(ctx, `
			UPDATE annexure_a_reports
			   SET submitted_to_rbi = TRUE, submitted_at = NOW(), rbi_acknowledgement_no = $2
			 WHERE id = $1`, annexureID, cms.CMSSubmissionID); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		after, _ := json.Marshal(map[string]any{"cms_submission_id": cms.CMSSubmissionID, "status": cms.Status})
		if _, err := audit.AppendInTx(ctx, tx, audit.Event{
			Scope: "ticket", TicketID: tid, ActorType: pii.HighestRole(user.Roles),
			ActorID: actor, Action: "rbi_cms_submitted", AfterState: after,
			Reason: "Annexure-A submitted to RBI CMS as " + cms.CMSSubmissionID,
		}); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		log.FromContext(ctx).Info().
			Str("ticket_no", ticketNo).Str("cms_submission_id", cms.CMSSubmissionID).Str("by", user.Username).
			Msg("rbi cms submitted")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"submission_id":     submissionID,
			"cms_submission_id": cms.CMSSubmissionID,
			"status":            cms.Status,
		})
	}
}

// ----- POST /v1/rbi-cms/submissions/{id}/sync ------------------------------

func handleSyncRBICMS(pool *pgxpool.Pool, rbiCMSURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		sid, err := parseUUID(r.PathValue("id"))
		if err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_submission_id", "")
			return
		}
		var cmsID string
		var ticketID string
		if err := pool.QueryRow(ctx,
			`SELECT cms_submission_id, ticket_id::text FROM rbi_cms_submissions WHERE id = $1`,
			sid.String()).Scan(&cmsID, &ticketID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.WriteError(w, http.StatusNotFound, "submission_not_found", "")
				return
			}
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rbiCMSURL+"/cms/status/"+cmsID, nil)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		req.Header.Set("X-Trace-Id", httpx.TraceIDFromContext(ctx))
		res, err := rbiCMSClient.Do(req)
		if err != nil {
			httpx.WriteError(w, http.StatusBadGateway, "rbi_cms_unreachable", "could not reach RBI CMS")
			return
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			httpx.WriteError(w, http.StatusBadGateway, "rbi_cms_rejected",
				fmt.Sprintf("RBI CMS returned %d", res.StatusCode))
			return
		}
		var cms struct {
			Status string `json:"status"`
		}
		if err := json.NewDecoder(res.Body).Decode(&cms); err != nil || cms.Status == "" {
			httpx.WriteError(w, http.StatusBadGateway, "rbi_cms_bad_response", "")
			return
		}
		if _, err := pool.Exec(ctx,
			`UPDATE rbi_cms_submissions SET status = $2, last_synced_at = NOW(), updated_at = NOW() WHERE id = $1`,
			sid.String(), cms.Status); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		tkID, _ := parseUUID(ticketID)
		after, _ := json.Marshal(map[string]any{"cms_submission_id": cmsID, "status": cms.Status})
		if _, err := audit.Append(ctx, pool, audit.Event{
			Scope: "ticket", TicketID: tkID, ActorType: pii.HighestRole(user.Roles),
			ActorID: callerUserID(ctx, pool, user), Action: "rbi_cms_synced", AfterState: after,
			Reason: "RBI CMS status synced: " + cms.Status,
		}); err != nil {
			log.FromContext(ctx).Warn().Err(err).Msg("audit rbi cms sync (non-fatal)")
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"submission_id": sid.String(), "status": cms.Status, "last_synced_at": time.Now().UTC(),
		})
	}
}

// ----- GET /v1/rbi-cms/submissions -----------------------------------------

type rbiSubmissionRow struct {
	ID              string     `json:"id"`
	TicketID        string     `json:"ticket_id"`
	TicketNo        string     `json:"ticket_no"`
	CMSSubmissionID *string    `json:"cms_submission_id"`
	Status          string     `json:"status"`
	SubmittedAt     time.Time  `json:"submitted_at"`
	LastSyncedAt    *time.Time `json:"last_synced_at"`
}

func handleListRBICMSSubmissions(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		rows, err := pool.Query(ctx, `
			SELECT s.id::text, s.ticket_id::text, t.ticket_no, s.cms_submission_id,
			       s.status, s.submitted_at, s.last_synced_at
			  FROM rbi_cms_submissions s
			  JOIN tickets t ON t.id = s.ticket_id
			 ORDER BY s.submitted_at DESC`)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("list rbi cms submissions")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		out := make([]rbiSubmissionRow, 0)
		for rows.Next() {
			var s rbiSubmissionRow
			if err := rows.Scan(&s.ID, &s.TicketID, &s.TicketNo, &s.CMSSubmissionID,
				&s.Status, &s.SubmittedAt, &s.LastSyncedAt); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			out = append(out, s)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"submissions": out})
	}
}

// ----- GET /v1/analytics/dsb-returns?month=YYYY-MM -------------------------

type dsbReturn struct {
	Month             string `json:"month"`
	TotalReceived     int    `json:"total_received"`
	RBIReportable     int    `json:"rbi_reportable"`
	Resolved          int    `json:"resolved"`
	ResolvedWithinSLA int    `json:"resolved_within_sla"`
	Pending           int    `json:"pending"`
	EscalatedToIO     int    `json:"escalated_to_io"`
	SubmittedToCMS    int    `json:"submitted_to_cms"`
}

func handleDSBReturns(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		// Month window: first day of the requested (or current) month, [start, next).
		monthStr := r.URL.Query().Get("month")
		var start time.Time
		if monthStr != "" {
			t, err := time.Parse("2006-01", monthStr)
			if err != nil {
				httpx.WriteError(w, http.StatusBadRequest, "invalid_month", "month must be YYYY-MM")
				return
			}
			start = t
		} else {
			now := time.Now().UTC()
			start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		}
		end := start.AddDate(0, 1, 0)

		out := dsbReturn{Month: start.Format("2006-01")}
		if err := pool.QueryRow(ctx, `
			SELECT
			  count(*) AS total_received,
			  count(*) FILTER (WHERE rbi_reportable) AS rbi_reportable,
			  count(*) FILTER (WHERE status IN ('resolved','closed')) AS resolved,
			  count(*) FILTER (WHERE status IN ('resolved','closed') AND sla_breach_count = 0) AS resolved_within_sla,
			  count(*) FILTER (WHERE status NOT IN ('resolved','closed','withdrawn','rejected','merged')) AS pending,
			  (SELECT count(DISTINCT ior.ticket_id)
			     FROM internal_ombudsman_reviews ior
			     JOIN tickets t2 ON t2.id = ior.ticket_id
			    WHERE t2.opened_at >= $1 AND t2.opened_at < $2) AS escalated_to_io,
			  (SELECT count(*)
			     FROM rbi_cms_submissions s
			     JOIN tickets t3 ON t3.id = s.ticket_id
			    WHERE t3.opened_at >= $1 AND t3.opened_at < $2) AS submitted_to_cms
			 FROM tickets
			WHERE deleted_at IS NULL
			  AND parent_ticket_id IS NULL
			  AND status <> 'merged'
			  AND kind = 'complaint'   -- design §4: requests (queries) are not complaints; exclude from RBI MIS
			  AND opened_at >= $1 AND opened_at < $2`,
			start, end).Scan(&out.TotalReceived, &out.RBIReportable, &out.Resolved,
			&out.ResolvedWithinSLA, &out.Pending, &out.EscalatedToIO, &out.SubmittedToCMS); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("dsb returns")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, out)
	}
}
