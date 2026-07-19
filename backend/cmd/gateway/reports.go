package main

import (
	"math"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// Reports / MIS analytics. Read-only management view: ticket aging, SLA
// compliance, first-contact-resolution, and per-agent productivity over a
// rolling window. Gated to supervisor/compliance/admin (the heatmap is open to
// all staff, but agent-productivity comparison is a management concern).

type agingBucket struct {
	Bucket   string `json:"bucket"`
	Count    int    `json:"count"`
	Breached int    `json:"breached"`
}

type slaCompliance struct {
	WithSLA       int     `json:"with_sla"`
	Met           int     `json:"met"`
	Breached      int     `json:"breached"`
	CompliancePct float64 `json:"compliance_pct"`
}

type fcrStats struct {
	Resolved  int     `json:"resolved"`
	FCR       int     `json:"fcr"`
	Reopened  int     `json:"reopened"`
	FCRPct    float64 `json:"fcr_pct"`
	ReopenPct float64 `json:"reopen_pct"`
}

type agentProductivity struct {
	Username      string  `json:"username"`
	DisplayName   string  `json:"display_name"`
	Resolved      int     `json:"resolved"`
	AvgHours      float64 `json:"avg_hours"`
	SLAMet        int     `json:"sla_met"`
	CompliancePct float64 `json:"compliance_pct"`
}

type csatStats struct {
	Count     int     `json:"count"`
	AvgRating float64 `json:"avg_rating"`
}

type reportsResponse struct {
	GeneratedAt time.Time           `json:"generated_at"`
	WindowDays  int                 `json:"window_days"`
	Aging       []agingBucket       `json:"aging"`
	SLA         slaCompliance       `json:"sla_compliance"`
	FCR         fcrStats            `json:"fcr"`
	CSAT        csatStats           `json:"csat"`
	Agents      []agentProductivity `json:"agents"`
}

// pct returns num/den as a percentage rounded to 1dp; 0 when den is 0.
func pct(num, den int) float64 {
	if den == 0 {
		return 0
	}
	return math.Round(float64(num)/float64(den)*1000) / 10
}

// agingOrder fixes the bucket sequence (and zero-fills empty buckets).
var agingOrder = []string{"0-1d", "1-3d", "3-7d", "7-30d", "30d+"}

func handleReports(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if !user.HasAnyRole(pii.RoleSupervisor, pii.RoleCompliance, pii.RoleAdmin) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden",
				"reports are restricted to supervisor, compliance, and admin roles")
			return
		}

		// Window for the in-period metrics (SLA / FCR / agents).
		f := parseFilters(r)

		resp := reportsResponse{
			GeneratedAt: time.Now().UTC(),
			WindowDays:  f.windowDays(),
			Aging:       make([]agingBucket, 0, len(agingOrder)),
			Agents:      make([]agentProductivity, 0),
		}

		// 1) Aging — point-in-time, currently-open tickets by age bucket.
		agingFilterSQL, agingFargs := f.whereSQL(1)
		agingRows, err := pool.Query(ctx, `
			SELECT bucket,
			       count(*) AS n,
			       count(*) FILTER (WHERE breached) AS breached
			  FROM (
			    SELECT CASE
			             WHEN NOW() - t.opened_at < INTERVAL '1 day'  THEN '0-1d'
			             WHEN NOW() - t.opened_at < INTERVAL '3 days' THEN '1-3d'
			             WHEN NOW() - t.opened_at < INTERVAL '7 days' THEN '3-7d'
			             WHEN NOW() - t.opened_at < INTERVAL '30 days' THEN '7-30d'
			             ELSE '30d+'
			           END AS bucket,
			           t.sla_breach_count > 0 AS breached
			      FROM tickets t
			     WHERE t.deleted_at IS NULL
			       AND t.parent_ticket_id IS NULL
			       AND t.status IN ('open','triaged','assigned','in_review',
			                      'awaiting_customer','awaiting_third_party','escalated')`+agingFilterSQL+`
			  ) q
			 GROUP BY bucket`, agingFargs...)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("reports aging")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		agingByBucket := map[string]agingBucket{}
		for agingRows.Next() {
			var b agingBucket
			if err := agingRows.Scan(&b.Bucket, &b.Count, &b.Breached); err != nil {
				agingRows.Close()
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			agingByBucket[b.Bucket] = b
		}
		agingRows.Close()
		for _, name := range agingOrder {
			if b, ok := agingByBucket[name]; ok {
				resp.Aging = append(resp.Aging, b)
			} else {
				resp.Aging = append(resp.Aging, agingBucket{Bucket: name})
			}
		}

		// 2) SLA compliance — resolved tickets opened in window that carried an SLA.
		slaDateSQL, slaDateArgs, slaNext := f.dateWindow(1)
		slaFilterSQL, slaFargs := f.whereSQL(slaNext)
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FILTER (WHERE t.sla_resolution_deadline IS NOT NULL) AS with_sla,
			       count(*) FILTER (WHERE t.sla_resolution_deadline IS NOT NULL AND t.sla_breach_count = 0) AS met,
			       count(*) FILTER (WHERE t.sla_resolution_deadline IS NOT NULL AND t.sla_breach_count > 0) AS breached
			  FROM tickets t
			 WHERE t.deleted_at IS NULL
			   AND t.parent_ticket_id IS NULL
			   AND t.status <> 'merged'
			   AND t.kind = 'complaint'   -- design §4: exclude requests (queries) from complaint metrics
			   AND t.resolved_at IS NOT NULL`+slaDateSQL+slaFilterSQL,
			append(append([]any{}, slaDateArgs...), slaFargs...)...).Scan(&resp.SLA.WithSLA, &resp.SLA.Met, &resp.SLA.Breached); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("reports sla")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		resp.SLA.CompliancePct = pct(resp.SLA.Met, resp.SLA.WithSLA)

		// 3) FCR — opened-in-window & resolved, no reopen child, <=2 inbound touches.
		fcrDateSQL, fcrDateArgs, fcrNext := f.dateWindow(1)
		fcrFilterSQL, fcrFargs := f.whereSQL(fcrNext)
		if err := pool.QueryRow(ctx, `
			SELECT count(*) AS resolved,
			       count(*) FILTER (
			           WHERE NOT EXISTS (SELECT 1 FROM tickets ch WHERE ch.parent_ticket_id = t.id)
			             AND (SELECT count(*) FROM channel_touches cx
			                   WHERE cx.ticket_id = t.id AND cx.direction = 'in') <= 2
			       ) AS fcr,
			       count(*) FILTER (
			           WHERE EXISTS (SELECT 1 FROM tickets ch WHERE ch.parent_ticket_id = t.id)
			       ) AS reopened
			  FROM tickets t
			 WHERE t.deleted_at IS NULL
			   AND t.parent_ticket_id IS NULL
			   AND t.kind = 'complaint'
			   AND t.status IN ('resolved','closed')
			   AND t.resolved_at IS NOT NULL`+fcrDateSQL+fcrFilterSQL,
			append(append([]any{}, fcrDateArgs...), fcrFargs...)...).Scan(&resp.FCR.Resolved, &resp.FCR.FCR, &resp.FCR.Reopened); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("reports fcr")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		resp.FCR.FCRPct = pct(resp.FCR.FCR, resp.FCR.Resolved)
		resp.FCR.ReopenPct = pct(resp.FCR.Reopened, resp.FCR.Resolved)

		// 4) Agent productivity — resolved-in-window per agent.
		// Filter lens narrows the joined tickets inside the LEFT JOIN ON clause so
		// agents with no matching tickets still surface with a zero count.
		agentDateSQL, agentDateArgs, agentNext := f.dateWindow(1)
		agentFilterSQL, agentFargs := f.whereSQL(agentNext)
		agentRows, err := pool.Query(ctx, `
			SELECT u.username,
			       COALESCE(NULLIF(u.display_name, ''), u.username) AS display_name,
			       count(t.id) AS resolved,
			       AVG(EXTRACT(EPOCH FROM (t.resolved_at - t.opened_at))) AS avg_seconds,
			       count(t.id) FILTER (WHERE t.sla_breach_count = 0) AS sla_met
			  FROM users u
			  JOIN user_roles ur ON ur.user_id = u.id
			  JOIN roles r       ON r.id = ur.role_id AND r.name = 'agent'
			  LEFT JOIN tickets t ON t.assigned_to = u.id
			                     AND t.deleted_at IS NULL
			                     AND t.parent_ticket_id IS NULL
			                     AND t.status IN ('resolved','closed')
			                     AND t.resolved_at IS NOT NULL`+agentDateSQL+agentFilterSQL+`
			 WHERE u.status = 'active'
			 GROUP BY u.id, u.username, u.display_name
			 ORDER BY resolved DESC, display_name ASC`,
			append(append([]any{}, agentDateArgs...), agentFargs...)...)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("reports agents")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		for agentRows.Next() {
			var a agentProductivity
			var avgSeconds *float64
			if err := agentRows.Scan(&a.Username, &a.DisplayName, &a.Resolved, &avgSeconds, &a.SLAMet); err != nil {
				agentRows.Close()
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			if avgSeconds != nil {
				a.AvgHours = math.Round(*avgSeconds/3600*10) / 10
			}
			a.CompliancePct = pct(a.SLAMet, a.Resolved)
			resp.Agents = append(resp.Agents, a)
		}
		agentRows.Close()

		// 5) CSAT — customer satisfaction from the public status page (all-time).
		_ = pool.QueryRow(ctx, `
			SELECT count(*), COALESCE(AVG(rating), 0)::float FROM ticket_feedback`).
			Scan(&resp.CSAT.Count, &resp.CSAT.AvgRating)
		resp.CSAT.AvgRating = math.Round(resp.CSAT.AvgRating*10) / 10

		httpx.WriteJSON(w, http.StatusOK, resp)
	}
}
