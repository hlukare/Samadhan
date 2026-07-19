package main

// Analytics BI layer — the shared filter lens + drill-down breakdown + scope
// KPIs + dimension lists that power the PowerBI-style analytics pages
// (dashboard, trends, reports, heatmap).
//
// The lens (analyticsFilters) mirrors the frontend AnalyticsFilters / URL query
// string EXACTLY: ?days=&state=&city=&branch=&agent=&customer=&tier=&category=
// &sub=&channel=&severity=. whereSQL() turns it into a composable, parameterised
// predicate that any analytics query AND-composes onto the canonical baseFilter.
//
// Injection-safe: every value is bound as a $N arg; group_by resolves through a
// fixed whitelist (groupByWhitelist) and is never interpolated raw.

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// analyticsFilters is the cross-page filter lens.
type analyticsFilters struct {
	Days     int
	From     string // YYYY-MM-DD, optional explicit range start (overrides Days)
	To       string // YYYY-MM-DD, optional explicit range end (inclusive)
	State    string
	City     string
	Branch   string // branch UUID
	Agent    string // user UUID
	Customer string // customer UUID
	Tier     string // STANDARD | WEALTH | VIP
	Category string
	Sub      string // sub_category
	Channel  string
	Severity string
}

var ymd = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func validYMD(s string) string {
	s = strings.TrimSpace(s)
	if ymd.MatchString(s) {
		return s
	}
	return ""
}

// dateWindow returns the opened_at window predicate + args, placeholders from
// startIdx, and the next free index. An explicit from+to range (inclusive of
// the whole `to` day) overrides the rolling `days` window.
func (f analyticsFilters) dateWindow(startIdx int) (string, []any, int) {
	if f.From != "" && f.To != "" {
		return fmt.Sprintf(
			" AND t.opened_at >= $%d::date AND t.opened_at < ($%d::date + 1)",
			startIdx, startIdx+1,
		), []any{f.From, f.To}, startIdx + 2
	}
	return fmt.Sprintf(" AND t.opened_at >= NOW() - make_interval(days => $%d)", startIdx),
		[]any{f.Days}, startIdx + 1
}

// priorWindow returns the predicate for the equal-length period immediately
// before the current window — used for period-over-period deltas. With an
// explicit from/to range the prior period is [from-len, from); otherwise it is
// the rolling [now-2d, now-d). $startIdx is reused, so only 2 args are bound.
func (f analyticsFilters) priorWindow(startIdx int) (string, []any, int) {
	if f.From != "" && f.To != "" {
		return fmt.Sprintf(
			" AND t.opened_at >= ($%d::date - (($%d::date - $%d::date) + 1)) AND t.opened_at < $%d::date",
			startIdx, startIdx+1, startIdx, startIdx,
		), []any{f.From, f.To}, startIdx + 2
	}
	return fmt.Sprintf(
		" AND t.opened_at >= NOW() - make_interval(days => $%d) AND t.opened_at < NOW() - make_interval(days => $%d)",
		startIdx, startIdx+1,
	), []any{f.Days * 2, f.Days}, startIdx + 2
}

// windowDays is the effective length of the current window in days, used to
// pick a bucket size (day vs week) for time series.
func (f analyticsFilters) windowDays() int {
	if f.From != "" && f.To != "" {
		t0, e0 := time.Parse("2006-01-02", f.From)
		t1, e1 := time.Parse("2006-01-02", f.To)
		if e0 == nil && e1 == nil {
			d := int(t1.Sub(t0).Hours()/24) + 1
			if d > 0 {
				return d
			}
		}
	}
	return f.Days
}

// clampDays normalises the window to the same {7,30,90} buckets the rest of the
// analytics surface uses (see trends.go parseWindowDays).
func clampDays(v string) int {
	if v == "" {
		return 30
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 30
	}
	switch {
	case n <= 7:
		return 7
	case n <= 30:
		return 30
	default:
		return 90
	}
}

// parseFilters reads the lens from the request query string.
func parseFilters(r *http.Request) analyticsFilters {
	q := r.URL.Query()
	return analyticsFilters{
		Days:     clampDays(q.Get("days")),
		From:     validYMD(q.Get("from")),
		To:       validYMD(q.Get("to")),
		State:    strings.TrimSpace(q.Get("state")),
		City:     strings.TrimSpace(q.Get("city")),
		Branch:   strings.TrimSpace(q.Get("branch")),
		Agent:    strings.TrimSpace(q.Get("agent")),
		Customer: strings.TrimSpace(q.Get("customer")),
		Tier:     strings.TrimSpace(q.Get("tier")),
		Category: strings.TrimSpace(q.Get("category")),
		Sub:      strings.TrimSpace(q.Get("sub")),
		Channel:  strings.TrimSpace(q.Get("channel")),
		Severity: strings.TrimSpace(q.Get("severity")),
	}
}

// firstTouchChannel is the canonical "ticket's channel" expression: the channel
// of its first inbound touch (matches trends.go queryChannel).
const firstTouchChannel = `(SELECT ct.channel FROM channel_touches ct ` +
	`WHERE ct.ticket_id = t.id AND ct.direction = 'in' ORDER BY ct.received_at ASC LIMIT 1)`

// whereSQL returns the AND-prefixed predicate fragment for the categorical
// filters, with placeholders numbered from startIdx, plus the bound args in the
// same order. The caller owns the date window (it uses make_interval in varied
// ways), so Days is NOT emitted here.
//
// Branch/Tier/Channel need the customer / channel_touches relation; they are
// expressed as correlated EXISTS / scalar subqueries so the caller's FROM/JOIN
// list never has to change — any query stays filter-able by appending this.
func (f analyticsFilters) whereSQL(startIdx int) (string, []any) {
	var b strings.Builder
	var args []any
	idx := startIdx
	add := func(frag string, val any) {
		args = append(args, val)
		b.WriteString(strings.Replace(frag, "?", "$"+strconv.Itoa(idx), 1))
		idx++
	}
	if f.State != "" {
		add(" AND t.geo_state = ?", f.State)
	}
	if f.City != "" {
		add(" AND t.geo_city = ?", f.City)
	}
	if f.Severity != "" {
		add(" AND t.severity = ?", f.Severity)
	}
	if f.Category != "" {
		add(" AND t.category = ?", f.Category)
	}
	if f.Sub != "" {
		add(" AND t.sub_category = ?", f.Sub)
	}
	if f.Agent != "" {
		add(" AND t.assigned_to = ?::uuid", f.Agent)
	}
	if f.Customer != "" {
		add(" AND t.customer_id = ?::uuid", f.Customer)
	}
	if f.Branch != "" {
		add(" AND EXISTS (SELECT 1 FROM customers c WHERE c.id = t.customer_id AND c.home_branch_id = ?::uuid)", f.Branch)
	}
	if f.Tier != "" {
		add(" AND EXISTS (SELECT 1 FROM customers c WHERE c.id = t.customer_id AND c.tier = ?)", f.Tier)
	}
	if f.Channel != "" {
		add(" AND "+firstTouchChannel+" = ?", f.Channel)
	}
	return b.String(), args
}

// ---- drill-down breakdown --------------------------------------------------

// groupSpec describes how to GROUP BY one whitelisted dimension.
type groupSpec struct {
	keyExpr   string // raw value (becomes breakdownRow.Key)
	labelExpr string // display value
	joinSQL   string // extra LEFT JOINs the exprs need
}

// groupByWhitelist is the ONLY set of group-by dimensions accepted. Anything
// not in this map is rejected — group_by is never interpolated from raw input.
var groupByWhitelist = map[string]groupSpec{
	"state":        {"t.geo_state", "t.geo_state", ""},
	"city":         {"t.geo_city", "t.geo_city", ""},
	"severity":     {"t.severity", "t.severity", ""},
	"sentiment":    {"t.sentiment", "t.sentiment", ""},
	"status":       {"t.status", "t.status", ""},
	"sub_category": {"t.sub_category", "t.sub_category", ""},
	"category": {
		"t.category",
		"COALESCE(cc.display_name, INITCAP(REPLACE(COALESCE(t.category,'uncategorised'),'_',' ')))",
		"LEFT JOIN complaint_categories cc ON cc.id = t.category_id",
	},
	"agent": {
		"t.assigned_to::text",
		"COALESCE(u.display_name, 'Unassigned')",
		"LEFT JOIN users u ON u.id = t.assigned_to",
	},
	"branch": {
		"bc.home_branch_id::text",
		"COALESCE(br.name, 'Unknown branch')",
		"LEFT JOIN customers bc ON bc.id = t.customer_id LEFT JOIN branches br ON br.id = bc.home_branch_id",
	},
	"customer": {
		"t.customer_id::text",
		"COALESCE(cu.name, 'Unknown')",
		"LEFT JOIN customers cu ON cu.id = t.customer_id",
	},
	"tier": {
		"tc.tier",
		"tc.tier",
		"LEFT JOIN customers tc ON tc.id = t.customer_id",
	},
	"channel": {firstTouchChannel, firstTouchChannel, ""},
}

type breakdownRow struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

type breakdownResponse struct {
	GeneratedAt time.Time      `json:"generated_at"`
	GroupBy     string         `json:"group_by"`
	WindowDays  int            `json:"window_days"`
	Total       int            `json:"total"`
	Rows        []breakdownRow `json:"rows"`
}

// queryBreakdown returns the complaint count per value of one whitelisted
// dimension, under the current filter lens + date window. Top 20 by count.
func queryBreakdown(ctx context.Context, pool *pgxpool.Pool, f analyticsFilters, groupBy string) ([]breakdownRow, error) {
	spec, ok := groupByWhitelist[groupBy]
	if !ok {
		return nil, fmt.Errorf("invalid group_by %q", groupBy)
	}
	dateSQL, dateArgs, next := f.dateWindow(1)
	filterSQL, fargs := f.whereSQL(next)
	q := `
SELECT s.k, s.lbl, s.c FROM (
    SELECT ` + spec.keyExpr + ` AS k,
           ` + spec.labelExpr + ` AS lbl,
           count(*) AS c
      FROM tickets t ` + spec.joinSQL + `
     WHERE ` + baseFilter + dateSQL + filterSQL + `
     GROUP BY 1, 2
) s
WHERE s.k IS NOT NULL
ORDER BY s.c DESC
LIMIT 20`
	args := append(append([]any{}, dateArgs...), fargs...)
	rows, err := pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []breakdownRow{}
	for rows.Next() {
		var br breakdownRow
		if err := rows.Scan(&br.Key, &br.Label, &br.Count); err != nil {
			return nil, err
		}
		out = append(out, br)
	}
	return out, rows.Err()
}

// handleBreakdown — GET /v1/analytics/breakdown?group_by=&<filters>
func handleBreakdown(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if !requireAnalyticsRole(w, r) {
			return
		}
		groupBy := r.URL.Query().Get("group_by")
		if groupBy == "" {
			groupBy = "city"
		}
		if _, ok := groupByWhitelist[groupBy]; !ok {
			httpx.WriteError(w, http.StatusBadRequest, "bad_request",
				"unknown group_by: "+groupBy)
			return
		}
		f := parseFilters(r)
		rows, err := queryBreakdown(ctx, pool, f, groupBy)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Str("group_by", groupBy).Msg("breakdown")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		total := 0
		for _, x := range rows {
			total += x.Count
		}
		httpx.WriteJSON(w, http.StatusOK, breakdownResponse{
			GeneratedAt: time.Now().UTC(),
			GroupBy:     groupBy,
			WindowDays:  f.Days,
			Total:       total,
			Rows:        rows,
		})
	}
}

// ---- scope KPIs ------------------------------------------------------------

type scopeKPIs struct {
	GeneratedAt time.Time `json:"generated_at"`
	WindowDays  int       `json:"window_days"`
	Total       int       `json:"total"`
	Resolved    int       `json:"resolved"`
	Customers   int       `json:"customers"`
	BreachedPct float64   `json:"breached_pct"`
	NegativePct float64   `json:"negative_pct"`
	AvgResHours float64   `json:"avg_resolution_hours"`
	WealthVIP   int       `json:"wealth_vip"`
}

// handleScopeKPIs — GET /v1/analytics/scope?<filters>
// Headline numbers for whatever entity the filter lens currently selects
// (a branch, a city, an agent, a customer, a tier segment, …).
func handleScopeKPIs(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if !requireAnalyticsRole(w, r) {
			return
		}
		f := parseFilters(r)
		dateSQL, dateArgs, next := f.dateWindow(1)
		filterSQL, fargs := f.whereSQL(next)
		q := `
SELECT
    count(*)                                                              AS total,
    count(*) FILTER (WHERE t.status IN ('resolved','closed')
                       AND t.resolved_at IS NOT NULL)                     AS resolved,
    count(DISTINCT t.customer_id)                                         AS customers,
    count(*) FILTER (WHERE t.sla_breach_count > 0)                        AS breached,
    count(*) FILTER (WHERE t.sentiment IN ('angry','frustrated','anxious')) AS negative,
    COALESCE(AVG(EXTRACT(EPOCH FROM (t.resolved_at - t.opened_at)) / 3600.0)
             FILTER (WHERE t.resolved_at IS NOT NULL), 0)                 AS avg_res_hours,
    count(*) FILTER (WHERE EXISTS (
        SELECT 1 FROM customers wc WHERE wc.id = t.customer_id
           AND wc.tier IN ('WEALTH','VIP')))                             AS wealth_vip
  FROM tickets t
 WHERE ` + baseFilter + dateSQL + filterSQL
		args := append(append([]any{}, dateArgs...), fargs...)

		var k scopeKPIs
		var total, resolved, breached, negative int
		if err := pool.QueryRow(ctx, q, args...).Scan(
			&total, &resolved, &k.Customers, &breached, &negative,
			&k.AvgResHours, &k.WealthVIP,
		); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("scope kpis")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		k.Total = total
		k.Resolved = resolved
		if total > 0 {
			k.BreachedPct = float64(breached) / float64(total) * 100
			k.NegativePct = float64(negative) / float64(total) * 100
		}
		k.GeneratedAt = time.Now().UTC()
		k.WindowDays = f.Days
		httpx.WriteJSON(w, http.StatusOK, k)
	}
}

// ---- dimensions (dropdown options) -----------------------------------------

type dimOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Group string `json:"group,omitempty"` // e.g. branch's city
}

type dimensionsResponse struct {
	States     []dimOption `json:"states"`
	Cities     []dimOption `json:"cities"`
	Branches   []dimOption `json:"branches"`
	Categories []dimOption `json:"categories"`
	Channels   []dimOption `json:"channels"`
	Severities []dimOption `json:"severities"`
	Tiers      []dimOption `json:"tiers"`
	Agents     []dimOption `json:"agents"`
}

// handleDimensions — GET /v1/analytics/dimensions
func handleDimensions(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if !requireAnalyticsRole(w, r) {
			return
		}
		resp := dimensionsResponse{
			States:     []dimOption{},
			Cities:     []dimOption{},
			Branches:   []dimOption{},
			Categories: []dimOption{},
			Channels:   []dimOption{},
			Severities: []dimOption{{Value: "P0", Label: "P0"}, {Value: "P1", Label: "P1"}, {Value: "P2", Label: "P2"}, {Value: "P3", Label: "P3"}, {Value: "P4", Label: "P4"}},
			Tiers:      []dimOption{{Value: "STANDARD", Label: "Standard"}, {Value: "WEALTH", Label: "Wealth"}, {Value: "VIP", Label: "VIP"}},
			Agents:     []dimOption{},
		}
		simple := func(q string, into *[]dimOption, withGroup bool) error {
			rows, err := pool.Query(ctx, q)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var o dimOption
				if withGroup {
					if err := rows.Scan(&o.Value, &o.Label, &o.Group); err != nil {
						return err
					}
				} else {
					if err := rows.Scan(&o.Value, &o.Label); err != nil {
						return err
					}
				}
				*into = append(*into, o)
			}
			return rows.Err()
		}
		var err error
		if err = simple(`SELECT DISTINCT state, state FROM branches WHERE type='branch' ORDER BY 1`, &resp.States, false); err == nil {
			err = simple(`SELECT DISTINCT city, city, state FROM branches WHERE type='branch' ORDER BY 1`, &resp.Cities, true)
		}
		if err == nil {
			err = simple(`SELECT id::text, name, city FROM branches WHERE type='branch' ORDER BY city, name`, &resp.Branches, true)
		}
		if err == nil {
			err = simple(`SELECT code, display_name FROM complaint_categories ORDER BY display_name`, &resp.Categories, false)
		}
		if err == nil {
			err = simple(`SELECT DISTINCT channel, channel FROM channel_touches WHERE channel IS NOT NULL ORDER BY 1`, &resp.Channels, false)
		}
		if err == nil {
			err = simple(`SELECT id::text, display_name FROM users WHERE status='active' AND deleted_at IS NULL ORDER BY display_name`, &resp.Agents, false)
		}
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("dimensions")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, resp)
	}
}

// ---- scope tickets (for the per-entity report) -----------------------------

type scopeTicketRow struct {
	TicketNo    string `json:"ticket_no"`
	OpenedAt    string `json:"opened_at"`
	ResolvedAt  string `json:"resolved_at"`
	Category    string `json:"category"`
	Severity    string `json:"severity"`
	Status      string `json:"status"`
	Channel     string `json:"channel"`
	Sentiment   string `json:"sentiment"`
	Description string `json:"description"`
}

// handleScopeTickets — GET /v1/analytics/tickets?<filters>
// The individual complaints behind the current lens (newest first, capped),
// each with a short description. Powers the tickets section of the report.
func handleScopeTickets(pool *pgxpool.Pool) http.HandlerFunc {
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
       to_char(t.opened_at, 'YYYY-MM-DD')                        AS opened,
       COALESCE(to_char(t.resolved_at, 'YYYY-MM-DD'), '')        AS resolved,
       COALESCE(cc.display_name,
                INITCAP(REPLACE(COALESCE(t.category, 'uncategorised'), '_', ' '))) AS category,
       COALESCE(t.severity, '')                                  AS severity,
       t.status,
       COALESCE(` + firstTouchChannel + `, '')                   AS channel,
       COALESCE(t.sentiment, '')                                 AS sentiment,
       COALESCE(
         NULLIF(t.resolution_summary, ''),
         LEFT((SELECT ct.raw_content FROM channel_touches ct
                WHERE ct.ticket_id = t.id AND ct.direction = 'in'
                ORDER BY ct.received_at ASC LIMIT 1), 160),
         '—')                                                    AS description
  FROM tickets t
  LEFT JOIN complaint_categories cc ON cc.id = t.category_id
 WHERE ` + baseFilter + dateSQL + filterSQL + `
 ORDER BY t.opened_at DESC
 LIMIT 200`
		args := append(append([]any{}, dateArgs...), fargs...)
		rows, err := pool.Query(ctx, q, args...)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("scope tickets")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		out := []scopeTicketRow{}
		for rows.Next() {
			var t scopeTicketRow
			if err := rows.Scan(&t.TicketNo, &t.OpenedAt, &t.ResolvedAt, &t.Category,
				&t.Severity, &t.Status, &t.Channel, &t.Sentiment, &t.Description); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			out = append(out, t)
		}

		// When the lens is a single customer, resolve a label for the report header.
		customerName := ""
		if f.Customer != "" {
			_ = pool.QueryRow(ctx, `
				SELECT concat_ws(' · ',
				    COALESCE(NULLIF(name, ''), '(unnamed)'),
				    NULLIF(tier, 'STANDARD'), home_city, NULLIF(cif, ''))
				  FROM customers WHERE id = $1::uuid`, f.Customer).Scan(&customerName)
		}

		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"generated_at":  time.Now().UTC(),
			"customer_name": customerName,
			"rows":          out,
		})
	}
}

// handleCustomerSearch — GET /v1/analytics/customers/search?q=
// Typeahead for the customer-level lens: there are too many customers to list,
// so the filter bar searches by name or CIF. Returns up to 20 matches.
func handleCustomerSearch(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if !requireAnalyticsRole(w, r) {
			return
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		out := []dimOption{}
		if len(q) < 2 {
			httpx.WriteJSON(w, http.StatusOK, out)
			return
		}
		rows, err := pool.Query(ctx, `
			SELECT c.id::text,
			       COALESCE(NULLIF(c.name, ''), '(unnamed)') AS name,
			       NULLIF(concat_ws(' · ',
			           NULLIF(c.tier, 'STANDARD'),
			           c.home_city,
			           NULLIF(c.cif, '')), '') AS meta
			  FROM customers c
			 WHERE c.deleted_at IS NULL
			   AND (c.name ILIKE '%' || $1 || '%' OR c.cif ILIKE $1 || '%')
			 ORDER BY (c.tier = 'VIP') DESC, (c.tier = 'WEALTH') DESC, c.name
			 LIMIT 20`, q)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("customer search")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		for rows.Next() {
			var o dimOption
			var meta *string
			if err := rows.Scan(&o.Value, &o.Label, &meta); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			if meta != nil {
				o.Group = *meta
			}
			out = append(out, o)
		}
		httpx.WriteJSON(w, http.StatusOK, out)
	}
}

// requireAnalyticsRole gates the analytics BI endpoints to management roles,
// consistent with the existing trends/reports/heatmap endpoints.
func requireAnalyticsRole(w http.ResponseWriter, r *http.Request) bool {
	user := auth.FromContext(r.Context())
	if user == nil {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
		return false
	}
	if !user.HasAnyRole(pii.RoleSupervisor, pii.RoleCompliance, pii.RoleAdmin) {
		httpx.WriteError(w, http.StatusForbidden, "forbidden",
			"analytics are restricted to supervisor, compliance, and admin roles")
		return false
	}
	return true
}
