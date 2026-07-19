package main

// Analytics CSV export — GET /v1/analytics/export.csv?<filters>
// Streams the filtered complaint rows for whatever entity the lens selects
// (a branch, a city, an agent, a customer, a tier segment). Same filter lens
// as every other analytics endpoint, so "what you see is what you export".
// Gated to management roles (bulk row extract incl. customer names).

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/log"
)

func handleAnalyticsExportCSV(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if !requireAnalyticsRole(w, r) {
			return
		}
		f := parseFilters(r)
		dateSQL, dateArgs, next := f.dateWindow(1)
		filterSQL, fargs := f.whereSQL(next)
		q := `
SELECT t.ticket_no,
       to_char(t.opened_at,   'YYYY-MM-DD"T"HH24:MI') AS opened,
       COALESCE(to_char(t.resolved_at, 'YYYY-MM-DD"T"HH24:MI'), '') AS resolved,
       t.status,
       COALESCE(t.severity, '')      AS severity,
       COALESCE(t.sentiment, '')     AS sentiment,
       COALESCE(t.category, '')      AS category,
       COALESCE(t.sub_category, '')  AS sub_category,
       COALESCE(t.geo_state, '')     AS state,
       COALESCE(t.geo_city, '')      AS city,
       COALESCE(br.name, '')         AS branch,
       COALESCE(u.display_name, '')  AS agent,
       COALESCE(cu.name, '')         AS customer,
       COALESCE(cu.tier, '')         AS tier,
       COALESCE(` + firstTouchChannel + `, '') AS channel,
       (t.sla_breach_count > 0)      AS sla_breached
  FROM tickets t
  LEFT JOIN users u                 ON u.id = t.assigned_to
  LEFT JOIN customers cu            ON cu.id = t.customer_id
  LEFT JOIN branches br             ON br.id = cu.home_branch_id
 WHERE ` + baseFilter + dateSQL + filterSQL + `
 ORDER BY t.opened_at DESC
 LIMIT 50000`
		args := append(append([]any{}, dateArgs...), fargs...)

		rows, err := pool.Query(ctx, q, args...)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("export csv query")
			http.Error(w, "export failed", http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		filename := fmt.Sprintf("samadhan-complaints-%s.csv", time.Now().UTC().Format("20060102-1504"))
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=\""+filename+"\"")

		cw := csv.NewWriter(w)
		_ = cw.Write([]string{
			"ticket_no", "opened_at", "resolved_at", "status", "severity",
			"sentiment", "category", "sub_category", "state", "city", "branch",
			"agent", "customer", "tier", "channel", "sla_breached",
		})
		for rows.Next() {
			var (
				ticketNo, opened, resolved, status, severity, sentiment               string
				category, subCat, state, city, branch, agent, customer, tier, channel string
				breached                                                              bool
			)
			if err := rows.Scan(&ticketNo, &opened, &resolved, &status, &severity,
				&sentiment, &category, &subCat, &state, &city, &branch,
				&agent, &customer, &tier, &channel, &breached); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("export csv scan")
				break
			}
			_ = cw.Write([]string{
				ticketNo, opened, resolved, status, severity, sentiment,
				category, subCat, state, city, branch, agent, customer, tier,
				channel, boolStr(breached),
			})
		}
		cw.Flush()
		if err := rows.Err(); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("export csv rows")
		}
	}
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
