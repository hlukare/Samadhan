package main

// M16 — incidents + compliance read endpoints.
//
//   GET /v1/incidents                    list incidents (status filter + geo agg)
//   GET /v1/incidents/{id}               incident detail + affected tickets
//   GET /v1/compliance/audit             paginated audit_events (compliance-only)
//   GET /v1/compliance/io-reviews        IO review queue   (compliance-only)
//
// Pagination is page-number based to keep the URL trivially shareable.

import (
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
)

type incidentListRow struct {
	ID                    string     `json:"id"`
	Severity              string     `json:"severity"`
	Status                string     `json:"status"`
	AffectedProduct       *string    `json:"affected_product"`
	AffectedCategory      *string    `json:"affected_category"`
	GeoCity               *string    `json:"geo_city"`
	GeoState              *string    `json:"geo_state"`
	AffectedTicketCount   int        `json:"affected_ticket_count"`
	AffectedCustomerCount int        `json:"affected_customer_count"`
	DetectionMethod       *string    `json:"detection_method"`
	DetectedAt            time.Time  `json:"detected_at"`
	ResolvedAt            *time.Time `json:"resolved_at"`
	RootCauseHypothesis   *string    `json:"root_cause_hypothesis"`
}

type geoBucket struct {
	City     string `json:"city"`
	State    string `json:"state"`
	Open     int    `json:"open"`
	Total    int    `json:"total"`
	WorstSev string `json:"worst_severity"`
}

func handleListIncidents(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		status := r.URL.Query().Get("status") // "" = all
		// Whitelist allowed status values to avoid string injection.
		var statusFilter string
		switch status {
		case "open", "investigating", "resolved", "false_positive":
			statusFilter = status
		default:
			statusFilter = ""
		}

		args := []any{}
		whereStatus := ""
		if statusFilter != "" {
			whereStatus = "WHERE status = $1"
			args = append(args, statusFilter)
		}

		listSQL := `
SELECT id::text, severity, status, affected_product, affected_category,
       geo_city, geo_state, affected_ticket_count, affected_customer_count,
       detection_method, detected_at, resolved_at, root_cause_hypothesis
  FROM incidents ` + whereStatus + `
 ORDER BY
    CASE severity WHEN 'P0' THEN 0 WHEN 'P1' THEN 1
                  WHEN 'P2' THEN 2 WHEN 'P3' THEN 3 ELSE 4 END,
    detected_at DESC
 LIMIT 100`

		rows, err := pool.Query(ctx, listSQL, args...)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("query incidents")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		incidents := make([]incidentListRow, 0, 32)
		for rows.Next() {
			var r incidentListRow
			if err := rows.Scan(&r.ID, &r.Severity, &r.Status,
				&r.AffectedProduct, &r.AffectedCategory,
				&r.GeoCity, &r.GeoState,
				&r.AffectedTicketCount, &r.AffectedCustomerCount,
				&r.DetectionMethod, &r.DetectedAt, &r.ResolvedAt,
				&r.RootCauseHypothesis); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("scan incident")
				continue
			}
			incidents = append(incidents, r)
		}
		rows.Close()

		// Geo aggregation across all incidents (independent of the status
		// filter so the sidebar always shows the full picture).
		geoSQL := `
SELECT
    COALESCE(geo_city, '—')  AS city,
    COALESCE(geo_state, '—') AS state,
    SUM(CASE WHEN status IN ('open','investigating') THEN 1 ELSE 0 END)::int AS open_c,
    COUNT(*)::int AS total_c,
    MIN(CASE severity WHEN 'P0' THEN 0 WHEN 'P1' THEN 1
                       WHEN 'P2' THEN 2 WHEN 'P3' THEN 3 ELSE 4 END) AS worst
  FROM incidents
  WHERE geo_city IS NOT NULL
 GROUP BY geo_city, geo_state
 ORDER BY open_c DESC, total_c DESC
 LIMIT 20`
		geoRows, err := pool.Query(ctx, geoSQL)
		geo := make([]geoBucket, 0, 16)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("query incident geo agg")
		} else {
			defer geoRows.Close()
			for geoRows.Next() {
				var b geoBucket
				var worst int
				if err := geoRows.Scan(&b.City, &b.State, &b.Open, &b.Total, &worst); err != nil {
					log.FromContext(ctx).Error().Err(err).Msg("scan geo bucket")
					continue
				}
				b.WorstSev = "P" + strconv.Itoa(worst)
				geo = append(geo, b)
			}
		}

		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"incidents": incidents,
			"by_city":   geo,
			"count":     len(incidents),
		})
	}
}

type incidentDetail struct {
	incidentListRow
	FirstTicketAt   *time.Time          `json:"first_ticket_at"`
	GeoPincode      *string             `json:"geo_pincode"`
	ResolutionNotes *string             `json:"resolution_notes"`
	CreatedAt       time.Time           `json:"created_at"`
	UpdatedAt       time.Time           `json:"updated_at"`
	AffectedTickets []incidentTicketRow `json:"affected_tickets"`
	// Recommended resolution procedure for the cluster's category, with each
	// step's done-state aggregated from the affected tickets (a step is done
	// only when every affected ticket has completed it).
	Playbook *playbookView `json:"playbook,omitempty"`
	// State of the bulk_group_reply four-eyes co-sign that gates bulk-resolve:
	// "none" | "pending" | "approved". The UI uses it to show the authorise step.
	GroupCosignStatus string `json:"group_cosign_status"`
}

type incidentTicketRow struct {
	ID         string    `json:"id"`
	TicketNo   string    `json:"ticket_no"`
	Status     string    `json:"status"`
	Severity   *string   `json:"severity"`
	Category   *string   `json:"category"`
	OpenedAt   time.Time `json:"opened_at"`
	QueueName  *string   `json:"queue_name"`
	BranchCode *string   `json:"branch_code"`
}

func handleGetIncident(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id := r.PathValue("id")
		if id == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_id", "")
			return
		}

		var d incidentDetail
		err := pool.QueryRow(ctx, `
SELECT id::text, severity, status, affected_product, affected_category,
       geo_city, geo_state, affected_ticket_count, affected_customer_count,
       detection_method, detected_at, resolved_at, root_cause_hypothesis,
       first_ticket_at, geo_pincode, resolution_notes, created_at, updated_at
  FROM incidents
 WHERE id = $1`, id).Scan(
			&d.ID, &d.Severity, &d.Status,
			&d.AffectedProduct, &d.AffectedCategory,
			&d.GeoCity, &d.GeoState,
			&d.AffectedTicketCount, &d.AffectedCustomerCount,
			&d.DetectionMethod, &d.DetectedAt, &d.ResolvedAt,
			&d.RootCauseHypothesis,
			&d.FirstTicketAt, &d.GeoPincode, &d.ResolutionNotes,
			&d.CreatedAt, &d.UpdatedAt,
		)
		if err != nil {
			if err == pgx.ErrNoRows {
				httpx.WriteError(w, http.StatusNotFound, "not_found", "")
				return
			}
			log.FromContext(ctx).Error().Err(err).Msg("query incident detail")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		d.AffectedTickets = make([]incidentTicketRow, 0, 16)
		tRows, tErr := pool.Query(ctx, `
SELECT t.id::text, t.ticket_no, t.status, t.severity, t.category, t.opened_at,
       q.name, b.code
  FROM tickets t
  LEFT JOIN agent_queues q ON q.id = t.assigned_queue_id
  LEFT JOIN branches b     ON b.id = q.branch_id
 WHERE t.incident_id = $1 AND t.deleted_at IS NULL
 ORDER BY t.opened_at ASC
 LIMIT 100`, d.ID)
		if tErr != nil {
			log.FromContext(ctx).Error().Err(tErr).Msg("query incident tickets")
		} else {
			defer tRows.Close()
			for tRows.Next() {
				var t incidentTicketRow
				if err := tRows.Scan(&t.ID, &t.TicketNo, &t.Status, &t.Severity,
					&t.Category, &t.OpenedAt, &t.QueueName, &t.BranchCode); err != nil {
					log.FromContext(ctx).Error().Err(err).Msg("scan incident ticket")
					continue
				}
				d.AffectedTickets = append(d.AffectedTickets, t)
			}
		}

		// Resolution procedure for the cluster's category — the per-incident
		// next-best-action, with each step aggregated from the affected tickets.
		if d.AffectedCategory != nil && *d.AffectedCategory != "" {
			d.Playbook = incidentPlaybook(ctx, pool, d.ID, *d.AffectedCategory, d.Status)
		}

		// Bulk-resolve co-sign gate state (latest bulk_group_reply request).
		d.GroupCosignStatus = "none"
		_ = pool.QueryRow(ctx, `
			SELECT COALESCE((SELECT status FROM four_eyes_requests
			                  WHERE incident_id = $1 AND action_type = 'bulk_group_reply'
			                  ORDER BY requested_at DESC LIMIT 1), 'none')`,
			d.ID).Scan(&d.GroupCosignStatus)

		httpx.WriteJSON(w, http.StatusOK, d)
	}
}

// ----- compliance: paginated audit chain ----------------------------------

type auditPageRow struct {
	ID        string    `json:"id"`
	At        time.Time `json:"at"`
	Scope     string    `json:"scope"`
	Action    string    `json:"action"`
	ActorType string    `json:"actor_type"`
	ActorID   *string   `json:"actor_id"`
	Reason    *string   `json:"reason"`
	TicketID  *string   `json:"ticket_id"`
	TicketNo  *string   `json:"ticket_no"`
	PrevHash  string    `json:"prev_hash"`
	ThisHash  string    `json:"this_hash"`
}

func handleListAudit(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		// Page numbering starts at 1; clamp page_size to [10, 200].
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page < 1 {
			page = 1
		}
		pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
		if pageSize < 10 {
			pageSize = 50
		}
		if pageSize > 200 {
			pageSize = 200
		}
		offset := (page - 1) * pageSize

		var total int
		if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM audit_events").Scan(&total); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("count audit_events")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		rows, err := pool.Query(ctx, `
SELECT a.id::text, a.at, a.scope, a.action, a.actor_type, a.actor_id, a.reason,
       a.ticket_id::text, t.ticket_no, a.prev_hash, a.this_hash
  FROM audit_events a
  LEFT JOIN tickets t ON t.id = a.ticket_id
 ORDER BY a.at ASC
 LIMIT $1 OFFSET $2`, pageSize, offset)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("query audit_events page")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		events := make([]auditPageRow, 0, pageSize)
		for rows.Next() {
			var e auditPageRow
			if err := rows.Scan(&e.ID, &e.At, &e.Scope, &e.Action,
				&e.ActorType, &e.ActorID, &e.Reason,
				&e.TicketID, &e.TicketNo, &e.PrevHash, &e.ThisHash); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("scan audit page row")
				continue
			}
			events = append(events, e)
		}
		rows.Close()

		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"events":    events,
			"page":      page,
			"page_size": pageSize,
			"total":     total,
		})
	}
}

// ----- compliance: IO review queue ----------------------------------------

type ioReviewQueueRow struct {
	ID                 string     `json:"id"`
	TicketID           string     `json:"ticket_id"`
	TicketNo           string     `json:"ticket_no"`
	TicketCategory     *string    `json:"category"`
	TicketSeverity     *string    `json:"severity"`
	Decision           *string    `json:"decision"`
	RequestedAt        time.Time  `json:"requested_at"`
	DecidedAt          *time.Time `json:"decided_at"`
	CustomerNotifiedAt *time.Time `json:"customer_notified_at"`
	Rationale          *string    `json:"rationale"`
}

func handleListIOReviews(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		// "pending" filter shows reviews awaiting a decision (decision NULL
		// or = 'pending'); "" shows everything.
		filter := r.URL.Query().Get("decision")
		var where string
		switch filter {
		case "pending":
			where = "WHERE ior.decision IS NULL OR ior.decision = 'pending'"
		case "upheld", "reversed", "partially_reversed":
			where = "WHERE ior.decision = '" + filter + "'"
		default:
			where = ""
		}

		rows, err := pool.Query(ctx, `
SELECT ior.id::text, ior.ticket_id::text, t.ticket_no,
       t.category, t.severity,
       ior.decision, ior.requested_at, ior.decided_at,
       ior.customer_notified_at, ior.rationale
  FROM internal_ombudsman_reviews ior
  JOIN tickets t ON t.id = ior.ticket_id
  `+where+`
 ORDER BY ior.requested_at DESC
 LIMIT 200`)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("query io reviews")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		out := make([]ioReviewQueueRow, 0, 32)
		for rows.Next() {
			var r ioReviewQueueRow
			if err := rows.Scan(&r.ID, &r.TicketID, &r.TicketNo,
				&r.TicketCategory, &r.TicketSeverity,
				&r.Decision, &r.RequestedAt, &r.DecidedAt,
				&r.CustomerNotifiedAt, &r.Rationale); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("scan io review")
				continue
			}
			out = append(out, r)
		}

		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"reviews": out,
			"count":   len(out),
		})
	}
}
