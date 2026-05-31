package main

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
)

type heatmapCell struct {
	City     string `json:"city"`
	Category string `json:"category"`
	Count    int    `json:"count"`
	Open     int    `json:"open"`
}

type heatmapCity struct {
	City              string `json:"city"`
	Total             int    `json:"total"`
	Open              int    `json:"open"`
	AtRisk            int    `json:"at_risk"`
	HasActiveIncident bool   `json:"has_active_incident"`
}

type heatmapHour struct {
	Hour  string `json:"hour"`
	Count int    `json:"count"`
}

type heatmapResponse struct {
	Cities     []heatmapCity `json:"cities"`
	Categories []string      `json:"categories"`
	Cells      []heatmapCell `json:"cells"`
	Hourly     []heatmapHour `json:"hourly"`
}

// handleHeatmap powers the geo×category complaint heatmap. Geo is resolved
// through COALESCE(tickets.geo_city, customers.home_city) so seeded
// customers without an explicit ticket geo still bucket correctly. Counts
// exclude merged/child rows so a unified complaint counts once.
func handleHeatmap(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		// city × category cells
		cellRows, err := pool.Query(ctx, `
			SELECT COALESCE(t.geo_city, c.home_city) AS city,
			       t.category,
			       count(*) AS n,
			       count(*) FILTER (WHERE t.status NOT IN ('resolved','closed','merged','withdrawn','rejected')) AS open_n
			  FROM tickets t
			  JOIN customers c ON c.id = t.customer_id
			 WHERE t.deleted_at IS NULL
			   AND t.parent_ticket_id IS NULL
			   AND t.status <> 'merged'
			   AND t.category IS NOT NULL
			   AND COALESCE(t.geo_city, c.home_city) IS NOT NULL
			 GROUP BY 1, 2`)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("heatmap cells")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		cells := make([]heatmapCell, 0)
		catSet := map[string]bool{}
		for cellRows.Next() {
			var c heatmapCell
			if err := cellRows.Scan(&c.City, &c.Category, &c.Count, &c.Open); err != nil {
				cellRows.Close()
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			cells = append(cells, c)
			catSet[c.Category] = true
		}
		cellRows.Close()

		// city totals + at-risk + active incident
		cityRows, err := pool.Query(ctx, `
			WITH t AS (
			  SELECT COALESCE(tk.geo_city, c.home_city) AS city,
			         tk.status,
			         tk.sla_resolution_deadline
			    FROM tickets tk
			    JOIN customers c ON c.id = tk.customer_id
			   WHERE tk.deleted_at IS NULL
			     AND tk.parent_ticket_id IS NULL
			     AND tk.status <> 'merged'
			     AND COALESCE(tk.geo_city, c.home_city) IS NOT NULL
			)
			SELECT t.city,
			       count(*) AS total,
			       count(*) FILTER (WHERE t.status NOT IN ('resolved','closed','withdrawn','rejected')) AS open_n,
			       count(*) FILTER (WHERE t.status NOT IN ('resolved','closed','withdrawn','rejected')
			                          AND t.sla_resolution_deadline IS NOT NULL
			                          AND t.sla_resolution_deadline < NOW() + INTERVAL '4 hours') AS at_risk,
			       EXISTS (SELECT 1 FROM incidents i
			                WHERE i.geo_city = t.city AND i.status IN ('open','investigating')) AS has_incident
			  FROM t
			 GROUP BY t.city
			 ORDER BY total DESC`)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("heatmap cities")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		cities := make([]heatmapCity, 0)
		for cityRows.Next() {
			var c heatmapCity
			if err := cityRows.Scan(&c.City, &c.Total, &c.Open, &c.AtRisk, &c.HasActiveIncident); err != nil {
				cityRows.Close()
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			cities = append(cities, c)
		}
		cityRows.Close()

		// last-24h hourly volume (overall)
		hourRows, err := pool.Query(ctx, `
			SELECT to_char(date_trunc('hour', opened_at), 'HH24:00') AS hr,
			       count(*) AS n
			  FROM tickets
			 WHERE deleted_at IS NULL
			   AND parent_ticket_id IS NULL
			   AND status <> 'merged'
			   AND opened_at > NOW() - INTERVAL '24 hours'
			 GROUP BY 1 ORDER BY 1`)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("heatmap hourly")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		hourly := make([]heatmapHour, 0)
		for hourRows.Next() {
			var h heatmapHour
			if err := hourRows.Scan(&h.Hour, &h.Count); err != nil {
				hourRows.Close()
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			hourly = append(hourly, h)
		}
		hourRows.Close()

		categories := make([]string, 0, len(catSet))
		for c := range catSet {
			categories = append(categories, c)
		}

		httpx.WriteJSON(w, http.StatusOK, heatmapResponse{
			Cities: cities, Categories: categories, Cells: cells, Hourly: hourly,
		})
	}
}
