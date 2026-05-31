package main

import (
	"math"
	"net/http"
	"strconv"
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

type reportsResponse struct {
	GeneratedAt time.Time           `json:"generated_at"`
	WindowDays  int                 `json:"window_days"`
	Aging       []agingBucket       `json:"aging"`
	SLA         slaCompliance       `json:"sla_compliance"`
	FCR         fcrStats            `json:"fcr"`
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

		// Window for the resolved-in-period metrics (SLA / FCR / agents).
		days := 30
		if v := r.URL.Query().Get("days"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 365 {
				days = n
			}
		}

		resp := reportsResponse{
			GeneratedAt: time.Now().UTC(),
			WindowDays:  days,
			Aging:       make([]agingBucket, 0, len(agingOrder)),
			Agents:      make([]agentProductivity, 0),
		}

		// 1) Aging — point-in-time, currently-open tickets by age bucket.
		agingRows, err := pool.Query(ctx, `
			SELECT bucket,
			       count(*) AS n,
			       count(*) FILTER (WHERE breached) AS breached
			  FROM (
			    SELECT CASE
			             WHEN NOW() - opened_at < INTERVAL '1 day'  THEN '0-1d'
			             WHEN NOW() - opened_at < INTERVAL '3 days' THEN '1-3d'
			             WHEN NOW() - opened_at < INTERVAL '7 days' THEN '3-7d'
			             WHEN NOW() - opened_at < INTERVAL '30 days' THEN '7-30d'
			             ELSE '30d+'
			           END AS bucket,
			           sla_breach_count > 0 AS breached
			      FROM tickets
			     WHERE deleted_at IS NULL
			       AND parent_ticket_id IS NULL
			       AND status IN ('open','triaged','assigned','in_review',
			                      'awaiting_customer','awaiting_third_party','escalated')
			  ) q
			 GROUP BY bucket`)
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

		// 2) SLA compliance — resolved-in-window tickets that carried an SLA.
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FILTER (WHERE sla_resolution_deadline IS NOT NULL) AS with_sla,
			       count(*) FILTER (WHERE sla_resolution_deadline IS NOT NULL AND sla_breach_count = 0) AS met,
			       count(*) FILTER (WHERE sla_resolution_deadline IS NOT NULL AND sla_breach_count > 0) AS breached
			  FROM tickets
			 WHERE deleted_at IS NULL
			   AND parent_ticket_id IS NULL
			   AND status <> 'merged'
			   AND resolved_at IS NOT NULL
			   AND resolved_at >= NOW() - make_interval(days => $1)`,
			days).Scan(&resp.SLA.WithSLA, &resp.SLA.Met, &resp.SLA.Breached); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("reports sla")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		resp.SLA.CompliancePct = pct(resp.SLA.Met, resp.SLA.WithSLA)

		// 3) FCR — resolved-in-window, no reopen child, <=2 inbound touches.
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
			   AND t.status IN ('resolved','closed')
			   AND t.resolved_at IS NOT NULL
			   AND t.resolved_at >= NOW() - make_interval(days => $1)`,
			days).Scan(&resp.FCR.Resolved, &resp.FCR.FCR, &resp.FCR.Reopened); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("reports fcr")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		resp.FCR.FCRPct = pct(resp.FCR.FCR, resp.FCR.Resolved)
		resp.FCR.ReopenPct = pct(resp.FCR.Reopened, resp.FCR.Resolved)

		// 4) Agent productivity — resolved-in-window per agent.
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
			                     AND t.resolved_at IS NOT NULL
			                     AND t.resolved_at >= NOW() - make_interval(days => $1)
			 WHERE u.status = 'active'
			 GROUP BY u.id, u.username, u.display_name
			 ORDER BY resolved DESC, display_name ASC`,
			days)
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

		httpx.WriteJSON(w, http.StatusOK, resp)
	}
}
