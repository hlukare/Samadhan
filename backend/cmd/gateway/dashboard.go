package main

// M14 — GET /v1/dashboard/summary
//
// Single batched read powering the post-login dashboard. Returns:
//   - KPI counters (24h opened/resolved with 48h-prior delta, awaiting-triage,
//     escalated-open, SLA-at-risk count, active-incident count, A/B/C 24h split)
//   - 24-hour hourly sparkline buckets (opened + resolved)
//   - SLA-at-risk tickets (deadline within 4h, not yet resolved)
//   - Active P0 incidents
//   - Recent audit-event activity feed (last 20 events with ticket_no join)
//
// All counts come from materialised aggregate queries — one round-trip per
// concern, parallelised via errgroup. PII matrix applied to phone numbers
// surfaced in the SLA-at-risk list.

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

type dashboardKPIs struct {
	TicketsOpened24h   int `json:"tickets_opened_24h"`
	TicketsOpened48h   int `json:"tickets_opened_24_48h"`
	TicketsResolved24h int `json:"tickets_resolved_24h"`
	TicketsResolved48h int `json:"tickets_resolved_24_48h"`
	AwaitingTriage     int `json:"awaiting_triage"`
	EscalatedOpen      int `json:"escalated_open"`
	SLAAtRiskCount     int `json:"sla_at_risk_count"`
	ActiveIncidents    int `json:"active_incidents"`
	ClassA24h          int `json:"class_a_24h"`
	ClassB24h          int `json:"class_b_24h"`
	ClassC24h          int `json:"class_c_24h"`
	AutoResolved24h    int `json:"auto_resolved_24h"`
}

type dashboardSparklines struct {
	OpenedHourly   []int `json:"opened_hourly"`   // 24 buckets, oldest -> newest
	ResolvedHourly []int `json:"resolved_hourly"` // 24 buckets, oldest -> newest
}

type slaAtRiskRow struct {
	ID            string    `json:"id"`
	TicketNo      string    `json:"ticket_no"`
	Status        string    `json:"status"`
	Severity      *string   `json:"severity"`
	Category      *string   `json:"category"`
	CategoryLabel *string   `json:"category_label"`
	CustomerPhone *string   `json:"customer_phone"`
	QueueName     *string   `json:"queue_name"`
	BranchCode    *string   `json:"branch_code"`
	Deadline      time.Time `json:"sla_resolution_deadline"`
	MinutesLeft   int       `json:"minutes_left"`
}

type p0IncidentRow struct {
	ID                    string    `json:"id"`
	Severity              string    `json:"severity"`
	Status                string    `json:"status"`
	AffectedCategory      *string   `json:"affected_category"`
	AffectedProduct       *string   `json:"affected_product"`
	GeoCity               *string   `json:"geo_city"`
	GeoState              *string   `json:"geo_state"`
	AffectedTicketCount   int       `json:"affected_ticket_count"`
	AffectedCustomerCount int       `json:"affected_customer_count"`
	DetectedAt            time.Time `json:"detected_at"`
}

type activityRow struct {
	ID        string    `json:"id"`
	At        time.Time `json:"at"`
	Action    string    `json:"action"`
	Scope     string    `json:"scope"`
	ActorType string    `json:"actor_type"`
	TicketID  *string   `json:"ticket_id"`
	TicketNo  *string   `json:"ticket_no"`
	Reason    *string   `json:"reason"`
}

type dashboardSummary struct {
	GeneratedAt time.Time           `json:"generated_at"`
	KPIs        dashboardKPIs       `json:"kpis"`
	Sparklines  dashboardSparklines `json:"sparklines"`
	SLAAtRisk   []slaAtRiskRow      `json:"sla_at_risk"`
	P0Incidents []p0IncidentRow     `json:"p0_incidents"`
	Activity    []activityRow       `json:"activity"`
}

func handleDashboardSummary(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		logger := log.FromContext(ctx)

		var (
			kpis    dashboardKPIs
			spark   dashboardSparklines
			slaRows = make([]slaAtRiskRow, 0, 10)
			incRows = make([]p0IncidentRow, 0, 10)
			actRows = make([]activityRow, 0, 20)
		)

		g, gctx := errgroup.WithContext(ctx)
		g.Go(func() error { return loadDashboardKPIs(gctx, pool, &kpis) })
		g.Go(func() error { return loadDashboardSparklines(gctx, pool, &spark) })
		g.Go(func() error { return loadSLAAtRisk(gctx, pool, &slaRows) })
		g.Go(func() error { return loadP0Incidents(gctx, pool, &incRows) })
		g.Go(func() error { return loadActivity(gctx, pool, &actRows) })

		if err := g.Wait(); err != nil {
			logger.Error().Err(err).Msg("dashboard summary load")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		// PII matrix: mask phone in SLA list for non-compliance roles.
		role := effectiveRole(r)
		for i := range slaRows {
			if slaRows[i].CustomerPhone != nil {
				masked := pii.MaskPhoneForRole(role, *slaRows[i].CustomerPhone)
				slaRows[i].CustomerPhone = &masked
			}
		}

		httpx.WriteJSON(w, http.StatusOK, dashboardSummary{
			GeneratedAt: time.Now().UTC(),
			KPIs:        kpis,
			Sparklines:  spark,
			SLAAtRisk:   slaRows,
			P0Incidents: incRows,
			Activity:    actRows,
		})
	}
}

func loadDashboardKPIs(ctx context.Context, pool *pgxpool.Pool, out *dashboardKPIs) error {
	// One aggregate per concern — kept as a single CTE so we make one
	// round-trip. NOW() is evaluated server-side so the buckets are
	// consistent across all sub-queries.
	const q = `
WITH now_t AS (SELECT NOW() AS n),
opened_24h AS (
    SELECT COUNT(*) AS c FROM tickets, now_t
     WHERE opened_at >= n - INTERVAL '24 hours'
       AND deleted_at IS NULL
       AND kind = 'complaint'),   -- design §4: requests (queries) are not complaints
opened_48h AS (
    SELECT COUNT(*) AS c FROM tickets, now_t
     WHERE opened_at >= n - INTERVAL '48 hours'
       AND opened_at <  n - INTERVAL '24 hours'
       AND deleted_at IS NULL
       AND kind = 'complaint'),
resolved_24h AS (
    SELECT COUNT(*) AS c FROM tickets, now_t
     WHERE resolved_at IS NOT NULL
       AND resolved_at >= n - INTERVAL '24 hours'
       AND deleted_at IS NULL
       AND kind = 'complaint'),
resolved_48h AS (
    SELECT COUNT(*) AS c FROM tickets, now_t
     WHERE resolved_at IS NOT NULL
       AND resolved_at >= n - INTERVAL '48 hours'
       AND resolved_at <  n - INTERVAL '24 hours'
       AND deleted_at IS NULL
       AND kind = 'complaint'),
awaiting_triage AS (
    SELECT COUNT(*) AS c FROM tickets
     WHERE status = 'open'
       AND deleted_at IS NULL),
escalated_open AS (
    SELECT COUNT(*) AS c FROM tickets
     WHERE status = 'escalated'
       AND deleted_at IS NULL),
sla_risk AS (
    SELECT COUNT(*) AS c FROM tickets, now_t
     WHERE sla_resolution_deadline IS NOT NULL
       AND sla_resolution_deadline >  n
       AND sla_resolution_deadline <  n + INTERVAL '4 hours'
       AND status NOT IN ('resolved','closed','withdrawn','rejected','merged')
       AND deleted_at IS NULL),
active_incidents AS (
    SELECT COUNT(*) AS c FROM incidents
     WHERE status IN ('open','investigating')),
class_split AS (
    SELECT cc.resolution_class AS cls, COUNT(*) AS c
      FROM tickets t
      LEFT JOIN complaint_categories cc ON cc.id = t.category_id
      , now_t
     WHERE t.opened_at >= n - INTERVAL '24 hours'
       AND t.deleted_at IS NULL
       AND t.kind = 'complaint'
     GROUP BY cc.resolution_class),
auto_resolved AS (
    SELECT COUNT(*) AS c FROM tickets t
      LEFT JOIN complaint_categories cc ON cc.id = t.category_id
      , now_t
     WHERE t.resolved_at IS NOT NULL
       AND t.resolved_at >= n - INTERVAL '24 hours'
       AND cc.resolution_class = 'A'
       AND t.deleted_at IS NULL
       AND t.kind = 'complaint')
SELECT
    (SELECT c FROM opened_24h),
    (SELECT c FROM opened_48h),
    (SELECT c FROM resolved_24h),
    (SELECT c FROM resolved_48h),
    (SELECT c FROM awaiting_triage),
    (SELECT c FROM escalated_open),
    (SELECT c FROM sla_risk),
    (SELECT c FROM active_incidents),
    (SELECT COALESCE(SUM(c), 0) FROM class_split WHERE cls = 'A'),
    (SELECT COALESCE(SUM(c), 0) FROM class_split WHERE cls = 'B'),
    (SELECT COALESCE(SUM(c), 0) FROM class_split WHERE cls = 'C'),
    (SELECT c FROM auto_resolved)
`
	return pool.QueryRow(ctx, q).Scan(
		&out.TicketsOpened24h, &out.TicketsOpened48h,
		&out.TicketsResolved24h, &out.TicketsResolved48h,
		&out.AwaitingTriage, &out.EscalatedOpen,
		&out.SLAAtRiskCount, &out.ActiveIncidents,
		&out.ClassA24h, &out.ClassB24h, &out.ClassC24h,
		&out.AutoResolved24h,
	)
}

func loadDashboardSparklines(ctx context.Context, pool *pgxpool.Pool, out *dashboardSparklines) error {
	// generate_series gives us a stable 24-bucket axis even when no tickets
	// land in a given hour — left-join keeps zeros.
	const q = `
WITH hours AS (
    SELECT generate_series(
        date_trunc('hour', NOW()) - INTERVAL '23 hours',
        date_trunc('hour', NOW()),
        INTERVAL '1 hour'
    ) AS bucket
),
opened AS (
    SELECT date_trunc('hour', opened_at) AS bucket, COUNT(*) AS c
      FROM tickets
     WHERE opened_at >= date_trunc('hour', NOW()) - INTERVAL '23 hours'
       AND deleted_at IS NULL
       AND kind = 'complaint'
     GROUP BY 1
),
resolved AS (
    SELECT date_trunc('hour', resolved_at) AS bucket, COUNT(*) AS c
      FROM tickets
     WHERE resolved_at IS NOT NULL
       AND resolved_at >= date_trunc('hour', NOW()) - INTERVAL '23 hours'
       AND deleted_at IS NULL
       AND kind = 'complaint'
     GROUP BY 1
)
SELECT
    COALESCE(o.c, 0) AS opened_c,
    COALESCE(r.c, 0) AS resolved_c
  FROM hours h
  LEFT JOIN opened   o ON o.bucket = h.bucket
  LEFT JOIN resolved r ON r.bucket = h.bucket
 ORDER BY h.bucket ASC
`
	rows, err := pool.Query(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	out.OpenedHourly = make([]int, 0, 24)
	out.ResolvedHourly = make([]int, 0, 24)
	for rows.Next() {
		var o, r int
		if err := rows.Scan(&o, &r); err != nil {
			return err
		}
		out.OpenedHourly = append(out.OpenedHourly, o)
		out.ResolvedHourly = append(out.ResolvedHourly, r)
	}
	return rows.Err()
}

func loadSLAAtRisk(ctx context.Context, pool *pgxpool.Pool, out *[]slaAtRiskRow) error {
	const q = `
SELECT t.id::text, t.ticket_no, t.status, t.severity,
       t.category, cc.display_name AS category_label,
       (SELECT pgp_sym_decrypt(i.value_enc, current_setting('app.enc_key')) FROM identities i
         WHERE i.customer_id = t.customer_id AND i.type = 'phone'
         LIMIT 1) AS customer_phone,
       q.name AS queue_name, b.code AS branch_code,
       t.sla_resolution_deadline,
       GREATEST(0, EXTRACT(EPOCH FROM (t.sla_resolution_deadline - NOW())) / 60)::int AS minutes_left
  FROM tickets t
  LEFT JOIN complaint_categories cc ON cc.id = t.category_id
  LEFT JOIN agent_queues q          ON q.id = t.assigned_queue_id
  LEFT JOIN branches b              ON b.id = q.branch_id
 WHERE t.sla_resolution_deadline IS NOT NULL
   AND t.sla_resolution_deadline >  NOW()
   AND t.sla_resolution_deadline <  NOW() + INTERVAL '4 hours'
   AND t.status NOT IN ('resolved','closed','withdrawn','rejected','merged')
   AND t.deleted_at IS NULL
 ORDER BY t.sla_resolution_deadline ASC
 LIMIT 10
`
	rows, err := pool.Query(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r slaAtRiskRow
		if err := rows.Scan(&r.ID, &r.TicketNo, &r.Status, &r.Severity,
			&r.Category, &r.CategoryLabel, &r.CustomerPhone,
			&r.QueueName, &r.BranchCode, &r.Deadline, &r.MinutesLeft); err != nil {
			return err
		}
		*out = append(*out, r)
	}
	return rows.Err()
}

func loadP0Incidents(ctx context.Context, pool *pgxpool.Pool, out *[]p0IncidentRow) error {
	// Returns every active incident (status in open/investigating) so the
	// count on the dashboard KPI matches what the widget actually lists.
	// Sort puts P0 first then P1 etc., so highest-severity incidents are
	// always on top regardless of detection time.
	const q = `
SELECT id::text, severity, status,
       affected_category, affected_product,
       geo_city, geo_state,
       affected_ticket_count, affected_customer_count,
       detected_at
  FROM incidents
 WHERE status IN ('open','investigating')
 ORDER BY
    CASE severity WHEN 'P0' THEN 0 WHEN 'P1' THEN 1
                  WHEN 'P2' THEN 2 WHEN 'P3' THEN 3 ELSE 4 END,
    detected_at DESC
 LIMIT 10
`
	rows, err := pool.Query(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r p0IncidentRow
		if err := rows.Scan(&r.ID, &r.Severity, &r.Status,
			&r.AffectedCategory, &r.AffectedProduct,
			&r.GeoCity, &r.GeoState,
			&r.AffectedTicketCount, &r.AffectedCustomerCount,
			&r.DetectedAt); err != nil {
			return err
		}
		*out = append(*out, r)
	}
	return rows.Err()
}

func loadActivity(ctx context.Context, pool *pgxpool.Pool, out *[]activityRow) error {
	const q = `
SELECT a.id::text, a.at, a.action, a.scope, a.actor_type,
       a.ticket_id::text, t.ticket_no, a.reason
  FROM audit_events a
  LEFT JOIN tickets t ON t.id = a.ticket_id
 ORDER BY a.at DESC
 LIMIT 20
`
	rows, err := pool.Query(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r activityRow
		if err := rows.Scan(&r.ID, &r.At, &r.Action, &r.Scope, &r.ActorType,
			&r.TicketID, &r.TicketNo, &r.Reason); err != nil {
			return err
		}
		*out = append(*out, r)
	}
	return rows.Err()
}
