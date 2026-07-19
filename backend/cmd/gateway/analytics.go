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
		f := parseFilters(r)

		// city × category cells
		cellsFilterSQL, cellsFargs := f.whereSQL(1)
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
			   AND t.kind = 'complaint'   -- design §4: exclude requests (queries) from the complaint heatmap
			   AND t.category IS NOT NULL
			   AND COALESCE(t.geo_city, c.home_city) IS NOT NULL`+cellsFilterSQL+`
			 GROUP BY 1, 2`, cellsFargs...)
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
		// Inside the CTE the ticket alias is `t` so the shared filter lens (which
		// references `t.`) composes; the CTE itself is named `tc`.
		cityFilterSQL, cityFargs := f.whereSQL(1)
		cityRows, err := pool.Query(ctx, `
			WITH tc AS (
			  SELECT COALESCE(t.geo_city, c.home_city) AS city,
			         t.status,
			         t.sla_resolution_deadline
			    FROM tickets t
			    JOIN customers c ON c.id = t.customer_id
			   WHERE t.deleted_at IS NULL
			     AND t.parent_ticket_id IS NULL
			     AND t.status <> 'merged'
			     AND t.kind = 'complaint'
			     AND COALESCE(t.geo_city, c.home_city) IS NOT NULL`+cityFilterSQL+`
			)
			SELECT tc.city,
			       count(*) AS total,
			       count(*) FILTER (WHERE tc.status NOT IN ('resolved','closed','withdrawn','rejected')) AS open_n,
			       count(*) FILTER (WHERE tc.status NOT IN ('resolved','closed','withdrawn','rejected')
			                          AND tc.sla_resolution_deadline IS NOT NULL
			                          AND tc.sla_resolution_deadline < NOW() + INTERVAL '4 hours') AS at_risk,
			       EXISTS (SELECT 1 FROM incidents i
			                WHERE i.geo_city = tc.city AND i.status IN ('open','investigating')) AS has_incident
			  FROM tc
			 GROUP BY tc.city
			 ORDER BY total DESC`, cityFargs...)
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
		hourFilterSQL, hourFargs := f.whereSQL(1)
		hourRows, err := pool.Query(ctx, `
			SELECT to_char(date_trunc('hour', t.opened_at), 'HH24:00') AS hr,
			       count(*) AS n
			  FROM tickets t
			 WHERE t.deleted_at IS NULL
			   AND t.parent_ticket_id IS NULL
			   AND t.status <> 'merged'
			   AND t.kind = 'complaint'
			   AND t.opened_at > NOW() - INTERVAL '24 hours'`+hourFilterSQL+`
			 GROUP BY 1 ORDER BY 1`, hourFargs...)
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
