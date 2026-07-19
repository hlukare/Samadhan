package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// Trends & Root-Cause analytics (PS gaps: trend-over-time + cross-complaint
// root-cause). Read-only management view gated to supervisor/compliance/admin.
//
// Two halves:
//   - Trends: volume, category top-movers, sentiment, SLA/breach, channel mix —
//     all date_trunc aggregates over the window (same pattern as analytics.go).
//   - Root-cause: complaints clustered deterministically in SQL by three
//     signals (emerging geo×category, shared failed beneficiary, active
//     incident). Each cluster's Gen-AI narrative is read from the precomputed
//     root_cause_narratives cache; a cache miss shows the deterministic label
//     only, so the page never blocks on the LLM.

const (
	clusterMinTickets = 3  // a pattern needs at least this many complaints to surface
	clusterMaxResults = 12 // cap the cluster list
	negativeSentiment = "('angry','frustrated','anxious')"
)

type metricDelta struct {
	Current float64 `json:"current"`
	Prior   float64 `json:"prior"`
}

type trendSummary struct {
	Volume         metricDelta `json:"volume"`
	BreachPct      metricDelta `json:"breach_pct"`
	NegativePct    metricDelta `json:"negative_pct"`
	AutoResolvePct metricDelta `json:"auto_resolve_pct"`
}

type trendPoint struct {
	Bucket string `json:"bucket"`
	Count  int    `json:"count"`
}

type categoryMover struct {
	Category  string  `json:"category"`
	Label     string  `json:"label"`
	Curr      int     `json:"curr"`
	Prev      int     `json:"prev"`
	PctChange float64 `json:"pct_change"`
}

type sentimentPoint struct {
	Bucket   string `json:"bucket"`
	Negative int    `json:"negative"`
	Neutral  int    `json:"neutral"`
	Positive int    `json:"positive"`
}

type slaPoint struct {
	Bucket   string `json:"bucket"`
	Breached int    `json:"breached"`
	Total    int    `json:"total"`
}

type channelPoint struct {
	Bucket  string `json:"bucket"`
	Channel string `json:"channel"`
	Count   int    `json:"count"`
}

type sampleTicket struct {
	ID       string `json:"id"`
	TicketNo string `json:"ticket_no"`
}

type rootCauseCluster struct {
	Signature      string         `json:"signature"`
	SignalType     string         `json:"signal_type"`
	Label          string         `json:"label"`
	Category       *string        `json:"category"`
	Product        *string        `json:"product"`
	GeoCity        *string        `json:"geo_city"`
	TicketCount    int            `json:"ticket_count"`
	CustomerCount  int            `json:"customer_count"`
	AmountPaise    int64          `json:"amount_paise"`
	WorstSeverity  *string        `json:"worst_severity"`
	IncidentID     *string        `json:"incident_id"`
	FirstAt        time.Time      `json:"first_at"`
	LastAt         time.Time      `json:"last_at"`
	SampleTickets  []sampleTicket `json:"sample_tickets"`
	Narrative      *string        `json:"narrative"`
	NarrativeModel *string        `json:"narrative_model"`
	NarrativeAt    *time.Time     `json:"narrative_generated_at"`
}

type trendsResponse struct {
	GeneratedAt    time.Time          `json:"generated_at"`
	WindowDays     int                `json:"window_days"`
	Bucket         string             `json:"bucket"`
	Summary        trendSummary       `json:"summary"`
	Volume         []trendPoint       `json:"volume"`
	CategoryMovers []categoryMover    `json:"category_movers"`
	Sentiment      []sentimentPoint   `json:"sentiment"`
	SLA            []slaPoint         `json:"sla"`
	Channel        []channelPoint     `json:"channel"`
	Clusters       []rootCauseCluster `json:"clusters"`
}

// baseFilter is the shared "real, top-level, live" ticket predicate.
// design §4: requests (queries) are not complaints — exclude from all trends/analytics.
const baseFilter = `t.deleted_at IS NULL AND t.parent_ticket_id IS NULL AND t.status <> 'merged' AND t.kind = 'complaint'`

func clusterSig(signalType, key string) string {
	sum := sha256.Sum256([]byte(signalType + "|" + key))
	return hex.EncodeToString(sum[:])
}

func parseWindowDays(r *http.Request) int {
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			switch {
			case n <= 7:
				days = 7
			case n <= 30:
				days = 30
			default:
				days = 90
			}
		}
	}
	return days
}

func bucketUnit(days int) string {
	if days <= 30 {
		return "day"
	}
	return "week"
}

func handleTrends(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if !user.HasAnyRole(pii.RoleSupervisor, pii.RoleCompliance, pii.RoleAdmin) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden",
				"trends are restricted to supervisor, compliance, and admin roles")
			return
		}

		f := parseFilters(r)
		days := f.windowDays()
		unit := bucketUnit(days)
		resp := trendsResponse{
			GeneratedAt:    time.Now().UTC(),
			WindowDays:     days,
			Bucket:         unit,
			Volume:         []trendPoint{},
			CategoryMovers: []categoryMover{},
			Sentiment:      []sentimentPoint{},
			SLA:            []slaPoint{},
			Channel:        []channelPoint{},
			Clusters:       []rootCauseCluster{},
		}

		fail := func(stage string, err error) bool {
			if err != nil {
				log.FromContext(ctx).Error().Err(err).Str("stage", stage).Msg("trends")
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return true
			}
			return false
		}

		// 1) Summary — current window vs the equal prior window.
		cur, err := windowAgg(ctx, pool, false, f)
		if fail("summary_cur", err) {
			return
		}
		prv, err := windowAgg(ctx, pool, true, f)
		if fail("summary_prv", err) {
			return
		}
		resp.Summary = trendSummary{
			Volume:         metricDelta{Current: float64(cur.vol), Prior: float64(prv.vol)},
			BreachPct:      metricDelta{Current: pct(cur.breached, cur.withSLA), Prior: pct(prv.breached, prv.withSLA)},
			NegativePct:    metricDelta{Current: pct(cur.negative, cur.sentTotal), Prior: pct(prv.negative, prv.sentTotal)},
			AutoResolvePct: metricDelta{Current: pct(cur.autoResolved, cur.resolved), Prior: pct(prv.autoResolved, prv.resolved)},
		}

		// 2) Volume series.
		resp.Volume, err = queryVolume(ctx, pool, unit, f)
		if fail("volume", err) {
			return
		}

		// 3) Category top-movers (current window vs prior window).
		resp.CategoryMovers, err = queryCategoryMovers(ctx, pool, f)
		if fail("movers", err) {
			return
		}

		// 4) Sentiment series.
		resp.Sentiment, err = querySentiment(ctx, pool, unit, f)
		if fail("sentiment", err) {
			return
		}

		// 5) SLA / breach-rate series.
		resp.SLA, err = querySLA(ctx, pool, unit, f)
		if fail("sla", err) {
			return
		}

		// 6) Channel mix series.
		resp.Channel, err = queryChannel(ctx, pool, unit, f)
		if fail("channel", err) {
			return
		}

		// 7) Root-cause clusters + cached narratives.
		clusters, err := computeClusters(ctx, pool, days)
		if fail("clusters", err) {
			return
		}
		if err := attachNarratives(ctx, pool, clusters); err != nil {
			// Non-fatal: the page still renders with deterministic labels.
			log.FromContext(ctx).Warn().Err(err).Msg("trends narrative attach")
		}
		resp.Clusters = clusters

		httpx.WriteJSON(w, http.StatusOK, resp)
	}
}

// ---- summary --------------------------------------------------------------

type windowMetrics struct {
	vol, withSLA, breached, negative, sentTotal, autoResolved, resolved int
}

// windowAgg aggregates a single window: the current window (prior=false) or the
// equal-length immediately-preceding window (prior=true), both range-aware.
func windowAgg(ctx context.Context, pool *pgxpool.Pool, prior bool, f analyticsFilters) (windowMetrics, error) {
	var m windowMetrics
	dateSQL, dateArgs, next := f.dateWindow(1)
	if prior {
		dateSQL, dateArgs, next = f.priorWindow(1)
	}
	filterSQL, fargs := f.whereSQL(next)
	args := append(append([]any{}, dateArgs...), fargs...)
	err := pool.QueryRow(ctx, `
		SELECT
		  count(*) AS vol,
		  count(*) FILTER (WHERE t.sla_resolution_deadline IS NOT NULL) AS with_sla,
		  count(*) FILTER (WHERE t.sla_resolution_deadline IS NOT NULL AND t.sla_breach_count > 0) AS breached,
		  count(*) FILTER (WHERE t.sentiment IN `+negativeSentiment+`) AS negative,
		  count(*) FILTER (WHERE t.sentiment IS NOT NULL) AS sent_total,
		  count(*) FILTER (WHERE t.status IN ('resolved','closed') AND cc.resolution_class = 'A') AS auto_resolved,
		  count(*) FILTER (WHERE t.status IN ('resolved','closed')) AS resolved
		  FROM tickets t
		  LEFT JOIN complaint_categories cc ON cc.id = t.category_id
		 WHERE `+baseFilter+dateSQL+filterSQL,
		args...).Scan(
		&m.vol, &m.withSLA, &m.breached, &m.negative, &m.sentTotal, &m.autoResolved, &m.resolved)
	return m, err
}

// ---- series ---------------------------------------------------------------

func queryVolume(ctx context.Context, pool *pgxpool.Pool, unit string, f analyticsFilters) ([]trendPoint, error) {
	dateSQL, dateArgs, next := f.dateWindow(1)
	filterSQL, fargs := f.whereSQL(next)
	rows, err := pool.Query(ctx, `
		SELECT to_char(date_trunc('`+unit+`', t.opened_at), 'YYYY-MM-DD') AS bucket, count(*)
		  FROM tickets t
		 WHERE `+baseFilter+dateSQL+filterSQL+`
		 GROUP BY 1 ORDER BY 1`, append(append([]any{}, dateArgs...), fargs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []trendPoint{}
	for rows.Next() {
		var p trendPoint
		if err := rows.Scan(&p.Bucket, &p.Count); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func queryCategoryMovers(ctx context.Context, pool *pgxpool.Pool, f analyticsFilters) ([]categoryMover, error) {
	// Curr = current window; Prev = the equal-length window before it. Both are
	// range-aware; the curr/prev split uses FILTER clauses with each window's
	// own predicate, and the outer WHERE scans the union (curr OR prev).
	currSQL, currArgs, next := f.dateWindow(1)
	priorSQL, priorArgs, next := f.priorWindow(next)
	filterSQL, fargs := f.whereSQL(next)
	args := append(append(append([]any{}, currArgs...), priorArgs...), fargs...)
	rows, err := pool.Query(ctx, `
		SELECT COALESCE(t.category, 'uncategorised') AS category,
		       COALESCE(MAX(cc.display_name), INITCAP(REPLACE(COALESCE(t.category,'uncategorised'),'_',' '))) AS label,
		       count(*) FILTER (WHERE TRUE`+currSQL+`) AS curr,
		       count(*) FILTER (WHERE TRUE`+priorSQL+`) AS prev
		  FROM tickets t
		  LEFT JOIN complaint_categories cc ON cc.id = t.category_id
		 WHERE `+baseFilter+` AND ((TRUE`+currSQL+`) OR (TRUE`+priorSQL+`))`+filterSQL+`
		 GROUP BY 1`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []categoryMover{}
	for rows.Next() {
		var m categoryMover
		if err := rows.Scan(&m.Category, &m.Label, &m.Curr, &m.Prev); err != nil {
			return nil, err
		}
		m.PctChange = moverPctChange(m.Curr, m.Prev)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Rank by absolute movement so the biggest risers/fallers lead.
	sort.Slice(out, func(i, j int) bool {
		ai, aj := out[i].Curr+out[i].Prev, out[j].Curr+out[j].Prev
		if absF(out[i].PctChange) != absF(out[j].PctChange) {
			return absF(out[i].PctChange) > absF(out[j].PctChange)
		}
		return ai > aj
	})
	if len(out) > 8 {
		out = out[:8]
	}
	return out, nil
}

func querySentiment(ctx context.Context, pool *pgxpool.Pool, unit string, f analyticsFilters) ([]sentimentPoint, error) {
	dateSQL, dateArgs, next := f.dateWindow(1)
	filterSQL, fargs := f.whereSQL(next)
	rows, err := pool.Query(ctx, `
		SELECT to_char(date_trunc('`+unit+`', t.opened_at), 'YYYY-MM-DD') AS bucket,
		       count(*) FILTER (WHERE t.sentiment IN `+negativeSentiment+`) AS negative,
		       count(*) FILTER (WHERE t.sentiment = 'neutral') AS neutral,
		       count(*) FILTER (WHERE t.sentiment IN ('polite','appreciative')) AS positive
		  FROM tickets t
		 WHERE `+baseFilter+dateSQL+filterSQL+`
		 GROUP BY 1 ORDER BY 1`, append(append([]any{}, dateArgs...), fargs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []sentimentPoint{}
	for rows.Next() {
		var p sentimentPoint
		if err := rows.Scan(&p.Bucket, &p.Negative, &p.Neutral, &p.Positive); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func querySLA(ctx context.Context, pool *pgxpool.Pool, unit string, f analyticsFilters) ([]slaPoint, error) {
	dateSQL, dateArgs, next := f.dateWindow(1)
	filterSQL, fargs := f.whereSQL(next)
	rows, err := pool.Query(ctx, `
		SELECT to_char(date_trunc('`+unit+`', t.opened_at), 'YYYY-MM-DD') AS bucket,
		       count(*) FILTER (WHERE t.sla_resolution_deadline IS NOT NULL AND t.sla_breach_count > 0) AS breached,
		       count(*) FILTER (WHERE t.sla_resolution_deadline IS NOT NULL) AS total
		  FROM tickets t
		 WHERE `+baseFilter+dateSQL+filterSQL+`
		 GROUP BY 1 ORDER BY 1`, append(append([]any{}, dateArgs...), fargs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []slaPoint{}
	for rows.Next() {
		var p slaPoint
		if err := rows.Scan(&p.Bucket, &p.Breached, &p.Total); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func queryChannel(ctx context.Context, pool *pgxpool.Pool, unit string, f analyticsFilters) ([]channelPoint, error) {
	// A ticket's channel = the channel of its first inbound touch.
	dateSQL, dateArgs, next := f.dateWindow(1)
	filterSQL, fargs := f.whereSQL(next)
	rows, err := pool.Query(ctx, `
		WITH first_touch AS (
		  SELECT DISTINCT ON (ct.ticket_id) ct.ticket_id, ct.channel
		    FROM channel_touches ct
		   WHERE ct.direction = 'in'
		   ORDER BY ct.ticket_id, ct.received_at ASC
		)
		SELECT to_char(date_trunc('`+unit+`', t.opened_at), 'YYYY-MM-DD') AS bucket,
		       COALESCE(ft.channel, 'unknown') AS channel,
		       count(*)
		  FROM tickets t
		  LEFT JOIN first_touch ft ON ft.ticket_id = t.id
		 WHERE `+baseFilter+dateSQL+filterSQL+`
		 GROUP BY 1, 2 ORDER BY 1, 2`, append(append([]any{}, dateArgs...), fargs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []channelPoint{}
	for rows.Next() {
		var p channelPoint
		if err := rows.Scan(&p.Bucket, &p.Channel, &p.Count); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ---- clustering -----------------------------------------------------------

// computeClusters runs the three deterministic cluster queries, assigns a
// stable signature to each, ranks them by impact, and caps the list. The same
// function feeds both the read endpoint and the refresh endpoint, so signatures
// stay consistent between narrative generation and display.
func computeClusters(ctx context.Context, pool *pgxpool.Pool, days int) ([]rootCauseCluster, error) {
	var clusters []rootCauseCluster

	geo, err := clusterGeoCategory(ctx, pool, days)
	if err != nil {
		return nil, fmt.Errorf("geo_category: %w", err)
	}
	clusters = append(clusters, geo...)

	ben, err := clusterSharedBeneficiary(ctx, pool, days)
	if err != nil {
		return nil, fmt.Errorf("shared_beneficiary: %w", err)
	}
	clusters = append(clusters, ben...)

	inc, err := clusterIncidents(ctx, pool, days)
	if err != nil {
		return nil, fmt.Errorf("incident: %w", err)
	}
	clusters = append(clusters, inc...)

	// Rank by ticket count, then ₹ impact — the biggest patterns lead.
	sort.Slice(clusters, func(i, j int) bool {
		if clusters[i].TicketCount != clusters[j].TicketCount {
			return clusters[i].TicketCount > clusters[j].TicketCount
		}
		return clusters[i].AmountPaise > clusters[j].AmountPaise
	})
	if len(clusters) > clusterMaxResults {
		clusters = clusters[:clusterMaxResults]
	}
	return clusters, nil
}

// Signal 1 — emerging geo×category clusters NOT yet promoted to an incident.
func clusterGeoCategory(ctx context.Context, pool *pgxpool.Pool, days int) ([]rootCauseCluster, error) {
	// City falls back to the customer's home city when the ticket has no
	// explicit geo (same COALESCE the heatmap uses — ticket geo is often unset).
	rows, err := pool.Query(ctx, `
		SELECT t.category, t.product, COALESCE(t.geo_city, c.home_city) AS city,
		       MAX(cc.display_name) AS label,
		       count(*) AS ticket_count,
		       count(DISTINCT t.customer_id) AS customer_count,
		       MIN(t.severity) AS worst_severity,
		       MIN(t.opened_at) AS first_at,
		       MAX(t.opened_at) AS last_at,
		       (array_agg(t.id::text ORDER BY t.opened_at))[1:3] AS sample_ids,
		       (array_agg(t.ticket_no ORDER BY t.opened_at))[1:3] AS sample_nos
		  FROM tickets t
		  LEFT JOIN complaint_categories cc ON cc.id = t.category_id
		  LEFT JOIN customers c ON c.id = t.customer_id
		 WHERE `+baseFilter+`
		   AND t.incident_id IS NULL
		   AND t.category IS NOT NULL
		   AND COALESCE(t.geo_city, c.home_city) IS NOT NULL
		   AND t.opened_at >= NOW() - make_interval(days => $1)
		 GROUP BY t.category, t.product, COALESCE(t.geo_city, c.home_city)
		HAVING count(*) >= $2`, days, clusterMinTickets)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rootCauseCluster{}
	for rows.Next() {
		var (
			category, product, geoCity, label, worst *string
			c                                        rootCauseCluster
			ids, nos                                 []string
		)
		if err := rows.Scan(&category, &product, &geoCity, &label,
			&c.TicketCount, &c.CustomerCount, &worst, &c.FirstAt, &c.LastAt, &ids, &nos); err != nil {
			return nil, err
		}
		c.SignalType = "geo_category"
		c.Category, c.Product, c.GeoCity, c.WorstSeverity = category, product, geoCity, worst
		labelTxt := deref(label)
		if labelTxt == "" {
			labelTxt = deref(category)
		}
		c.Label = fmt.Sprintf("%s · %s", labelTxt, deref(geoCity))
		c.Signature = clusterSig(c.SignalType,
			deref(category)+"|"+deref(product)+"|"+deref(geoCity))
		c.SampleTickets = zipSamples(ids, nos)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Signal 2 — complaints whose cited transactions all failed crediting the same
// beneficiary (a likely systemic issue at that counterparty bank).
func clusterSharedBeneficiary(ctx context.Context, pool *pgxpool.Pool, days int) ([]rootCauseCluster, error) {
	rows, err := pool.Query(ctx, `
		WITH tx AS (
		  SELECT DISTINCT t.id AS ticket_id, t.ticket_no, t.customer_id, t.severity, t.opened_at,
		         mt.beneficiary_ifsc, mt.beneficiary_account_enc, mt.beneficiary_account_bidx,
		         mt.amount_paise, mt.rrn
		    FROM tickets t
		    JOIN triage tr ON tr.ticket_id = t.id
		    CROSS JOIN LATERAL jsonb_array_elements_text(
		           COALESCE(tr.classification->'entities'->'transaction_refs', '[]'::jsonb)) AS ref(rrn)
		    JOIN mock_transactions mt ON mt.rrn = ref.rrn
		   WHERE `+baseFilter+`
		     AND t.opened_at >= NOW() - make_interval(days => $1)
		     AND mt.status LIKE 'failed%'
		     AND mt.beneficiary_account_enc IS NOT NULL
		)
		-- Group on the blind index (deterministic); decrypt one ciphertext per
		-- group for the label (every row in a group shares the same account).
		SELECT beneficiary_ifsc,
		       MIN(pgp_sym_decrypt(beneficiary_account_enc, current_setting('app.enc_key'))) AS beneficiary_account,
		       count(DISTINCT ticket_id) AS ticket_count,
		       count(DISTINCT customer_id) AS customer_count,
		       SUM(amount_paise) AS amount_paise,
		       MIN(severity) AS worst_severity,
		       MIN(opened_at) AS first_at,
		       MAX(opened_at) AS last_at,
		       (array_agg(DISTINCT ticket_id::text))[1:3] AS sample_ids,
		       (array_agg(DISTINCT ticket_no))[1:3] AS sample_nos
		  FROM tx
		 GROUP BY beneficiary_ifsc, beneficiary_account_bidx
		HAVING count(DISTINCT ticket_id) >= $2`, days, clusterMinTickets)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rootCauseCluster{}
	for rows.Next() {
		var (
			ifsc, account, worst *string
			amount               *int64
			c                    rootCauseCluster
			ids, nos             []string
		)
		if err := rows.Scan(&ifsc, &account, &c.TicketCount, &c.CustomerCount,
			&amount, &worst, &c.FirstAt, &c.LastAt, &ids, &nos); err != nil {
			return nil, err
		}
		c.SignalType = "shared_beneficiary"
		c.WorstSeverity = worst
		if amount != nil {
			c.AmountPaise = *amount
		}
		acct := deref(account)
		last4 := acct
		if len(acct) > 4 {
			last4 = acct[len(acct)-4:]
		}
		c.Label = fmt.Sprintf("Failed credits → %s · a/c …%s", deref(ifsc), last4)
		c.Signature = clusterSig(c.SignalType, deref(ifsc)+"|"+acct)
		c.SampleTickets = zipSamples(ids, nos)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Signal 3 — complaints already grouped into an active surge incident.
func clusterIncidents(ctx context.Context, pool *pgxpool.Pool, days int) ([]rootCauseCluster, error) {
	rows, err := pool.Query(ctx, `
		SELECT i.id::text, i.affected_category, i.affected_product, i.geo_city,
		       i.severity, i.root_cause_hypothesis,
		       GREATEST(i.affected_ticket_count, count(t.id)) AS ticket_count,
		       GREATEST(i.affected_customer_count, count(DISTINCT t.customer_id)) AS customer_count,
		       COALESCE(i.first_ticket_at, i.detected_at) AS first_at,
		       i.detected_at AS last_at,
		       (array_agg(t.id::text ORDER BY t.opened_at) FILTER (WHERE t.id IS NOT NULL))[1:3] AS sample_ids,
		       (array_agg(t.ticket_no ORDER BY t.opened_at) FILTER (WHERE t.id IS NOT NULL))[1:3] AS sample_nos
		  FROM incidents i
		  LEFT JOIN tickets t ON t.incident_id = i.id AND t.deleted_at IS NULL AND t.kind = 'complaint'
		 WHERE i.status <> 'false_positive'
		   AND i.detected_at >= NOW() - make_interval(days => $1)
		 GROUP BY i.id`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rootCauseCluster{}
	for rows.Next() {
		var (
			id                                      string
			category, product, geoCity, worst, hypo *string
			c                                       rootCauseCluster
			ids, nos                                []string
		)
		if err := rows.Scan(&id, &category, &product, &geoCity, &worst, &hypo,
			&c.TicketCount, &c.CustomerCount, &c.FirstAt, &c.LastAt, &ids, &nos); err != nil {
			return nil, err
		}
		c.SignalType = "incident"
		c.Category, c.Product, c.GeoCity, c.WorstSeverity = category, product, geoCity, worst
		c.IncidentID = &id
		labelTxt := deref(category)
		if labelTxt == "" {
			labelTxt = "Incident"
		}
		c.Label = fmt.Sprintf("INC-%s · %s · %s", id[:8], labelTxt, deref(geoCity))
		c.Signature = clusterSig(c.SignalType, id)
		c.SampleTickets = zipSamples(ids, nos)
		// Incident already carries a detector-authored hypothesis — use it as the
		// baseline narrative; the LLM refresh may later overwrite it via cache.
		if h := deref(hypo); h != "" {
			c.Narrative = &h
			m := "incident-detector"
			c.NarrativeModel = &m
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---- narrative cache ------------------------------------------------------

func attachNarratives(ctx context.Context, pool *pgxpool.Pool, clusters []rootCauseCluster) error {
	if len(clusters) == 0 {
		return nil
	}
	sigs := make([]string, len(clusters))
	for i, c := range clusters {
		sigs[i] = c.Signature
	}
	rows, err := pool.Query(ctx, `
		SELECT signature, narrative, model_name, generated_at
		  FROM root_cause_narratives
		 WHERE signature = ANY($1)`, sigs)
	if err != nil {
		return err
	}
	defer rows.Close()
	type cached struct {
		narrative string
		model     *string
		at        time.Time
	}
	byID := map[string]cached{}
	for rows.Next() {
		var sig string
		var cv cached
		if err := rows.Scan(&sig, &cv.narrative, &cv.model, &cv.at); err != nil {
			return err
		}
		byID[sig] = cv
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range clusters {
		if cv, ok := byID[clusters[i].Signature]; ok {
			n := cv.narrative
			at := cv.at
			clusters[i].Narrative = &n
			clusters[i].NarrativeModel = cv.model
			clusters[i].NarrativeAt = &at
		}
	}
	return nil
}

// ---- refresh (precompute) -------------------------------------------------

type narrateRequest struct {
	Label            string   `json:"label"`
	SignalType       string   `json:"signal_type"`
	Category         string   `json:"category"`
	Product          string   `json:"product"`
	GeoCity          string   `json:"geo_city"`
	TicketCount      int      `json:"ticket_count"`
	CustomerCount    int      `json:"customer_count"`
	AmountRupees     int64    `json:"amount_rupees"`
	WorstSeverity    string   `json:"worst_severity"`
	SampleComplaints []string `json:"sample_complaints"`
}

type narrateResponse struct {
	Narrative    string `json:"narrative"`
	ModelName    string `json:"model_name"`
	ModelVersion string `json:"model_version"`
}

type refreshResult struct {
	Clusters  int `json:"clusters"`
	Generated int `json:"generated"`
	Skipped   int `json:"skipped"`
	Failed    int `json:"failed"`
}

// handleRefreshRootCause recomputes the current clusters and, for each one,
// generates a Gen-AI narrative via ai-service and upserts it into the cache.
// Idempotent and safe to run repeatedly (e.g. from `make demo-trends`).
func handleRefreshRootCause(pool *pgxpool.Pool, aiURL string) http.HandlerFunc {
	// Generous per-call timeout: this is the precompute/refresh path, not a page
	// load. On-prem/local LLMs (e.g. Ollama qwen2.5:14b) can take 30-60s per
	// narrative; the page reads the cache and never waits on any of this.
	client := &http.Client{Timeout: 120 * time.Second}
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if !user.HasAnyRole(pii.RoleCompliance, pii.RoleAdmin) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden",
				"root-cause refresh is restricted to compliance and admin")
			return
		}
		days := parseWindowDays(r)
		clusters, err := computeClusters(ctx, pool, days)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("refresh clusters")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		res := refreshResult{Clusters: len(clusters)}
		for _, c := range clusters {
			samples, _ := sampleComplaints(ctx, pool, c.SampleTickets)
			body := narrateRequest{
				Label:            c.Label,
				SignalType:       c.SignalType,
				Category:         deref(c.Category),
				Product:          deref(c.Product),
				GeoCity:          deref(c.GeoCity),
				TicketCount:      c.TicketCount,
				CustomerCount:    c.CustomerCount,
				AmountRupees:     c.AmountPaise / 100,
				WorstSeverity:    deref(c.WorstSeverity),
				SampleComplaints: samples,
			}
			nr, err := callNarrate(ctx, client, aiURL, body)
			if err != nil {
				log.FromContext(ctx).Warn().Err(err).Str("signature", c.Signature).Msg("narrate")
				res.Failed++
				continue
			}
			if nr.Narrative == "" {
				res.Skipped++
				continue
			}
			if _, err := pool.Exec(ctx, `
				INSERT INTO root_cause_narratives
				    (signature, signal_type, cluster_label, narrative, model_name, model_version, generated_at)
				VALUES ($1,$2,$3,$4,$5,$6, NOW())
				ON CONFLICT (signature) DO UPDATE
				   SET narrative = EXCLUDED.narrative,
				       cluster_label = EXCLUDED.cluster_label,
				       model_name = EXCLUDED.model_name,
				       model_version = EXCLUDED.model_version,
				       generated_at = NOW()`,
				c.Signature, c.SignalType, c.Label, nr.Narrative, nr.ModelName, nr.ModelVersion); err != nil {
				log.FromContext(ctx).Warn().Err(err).Msg("narrate upsert")
				res.Failed++
				continue
			}
			res.Generated++
		}
		httpx.WriteJSON(w, http.StatusOK, res)
	}
}

func callNarrate(ctx context.Context, client *http.Client, aiURL string, body narrateRequest) (narrateResponse, error) {
	var out narrateResponse
	buf, err := json.Marshal(body)
	if err != nil {
		return out, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		aiURL+"/v1/analytics/root-cause/narrate", bytes.NewReader(buf))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out, fmt.Errorf("ai-service narrate status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return out, err
	}
	return out, nil
}

// sampleComplaints fetches the first inbound message text for each sample
// ticket, to give the narrator concrete grounding.
func sampleComplaints(ctx context.Context, pool *pgxpool.Pool, samples []sampleTicket) ([]string, error) {
	if len(samples) == 0 {
		return nil, nil
	}
	ids := make([]string, len(samples))
	for i, s := range samples {
		ids[i] = s.ID
	}
	rows, err := pool.Query(ctx, `
		SELECT DISTINCT ON (ct.ticket_id) ct.raw_content
		  FROM channel_touches ct
		 WHERE ct.ticket_id = ANY($1::uuid[]) AND ct.direction = 'in'
		 ORDER BY ct.ticket_id, ct.received_at ASC`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		if len(s) > 400 {
			s = s[:400]
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ---- small helpers --------------------------------------------------------

// moverPctChange is the period-over-period percentage shift for a category.
// A category with no prior-period complaints that appears this period reads as
// "brand new" (+100%); a category absent from both periods is flat (0%).
func moverPctChange(curr, prev int) float64 {
	switch {
	case prev == 0 && curr == 0:
		return 0
	case prev == 0:
		return 100
	default:
		return float64(curr-prev) / float64(prev) * 100
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func absF(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

func zipSamples(ids, nos []string) []sampleTicket {
	out := []sampleTicket{}
	for i := range ids {
		if i >= len(nos) {
			break
		}
		out = append(out, sampleTicket{ID: ids[i], TicketNo: nos[i]})
	}
	return out
}
