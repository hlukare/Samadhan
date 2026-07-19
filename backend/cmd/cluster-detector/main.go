// cluster-detector: surface surge incidents from clustered tickets.
//
// Master Plan §5 + §8 + Ops Spec §12 case 7. Periodically scans the
// last `window` of triaged tickets, groups by (home_city, category),
// and when a bucket crosses `threshold` it either:
//
//   - attaches the bucket's tickets to an open incident covering the
//     same (city, category) within the last `incident_recency`, OR
//   - inserts a new `incidents` row + bumps tickets.incident_id.
//
// Either way an `incidents.detected.v1` event is published so the
// dashboard can hoist a banner and ops can investigate before the
// call-centre floods.
//
// Stateless: lossy crashes are fine — the next tick re-scans the
// same window.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/db"
	"samadhan/backend/internal/kafka"
	"samadhan/backend/internal/log"
)

const (
	serviceName     = "cluster-detector"
	eventTopic      = "incidents.detected.v1"
	eventType       = "incidents.detected"
	schemaVersion   = "1.0"
	detectionMethod = "geo_time_cluster"
	// refThreshold is the distinct-customer count for transaction-ref grouping —
	// fixed low (2) because a shared RRN/UTR is high-precision, independent of the
	// (larger) geo-surge threshold.
	refThreshold = 2
)

type config struct {
	tickInterval    time.Duration
	scanWindow      time.Duration
	threshold       int
	incidentRecency time.Duration
	tenantID        string
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New(serviceName)
	cfg, err := loadConfig()
	if err != nil {
		logger.Fatal().Err(err).Msg("config")
	}
	logger.Info().
		Dur("tick_interval", cfg.tickInterval).
		Dur("scan_window", cfg.scanWindow).
		Int("threshold", cfg.threshold).
		Dur("incident_recency", cfg.incidentRecency).
		Msg("cluster-detector starting")

	pool, err := db.NewPool(ctx)
	if err != nil {
		logger.Fatal().Err(err).Msg("postgres pool")
	}
	defer pool.Close()

	kcfg, err := kafka.FromEnv()
	if err != nil {
		logger.Fatal().Err(err).Msg("kafka config")
	}
	producer := kafka.NewProducer(kcfg)
	defer func() {
		if err := producer.Close(); err != nil {
			logger.Error().Err(err).Msg("kafka producer close")
		}
	}()

	d := &detector{pool: pool, producer: producer, logger: &logger, cfg: cfg}

	// First tick fires immediately so smoke tests don't have to wait a full
	// interval for the first scan.
	if err := d.scan(ctx); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error().Err(err).Msg("initial scan failed")
	}

	ticker := time.NewTicker(cfg.tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			logger.Info().Msg("shutdown signal received")
			return
		case <-ticker.C:
			if err := d.scan(ctx); err != nil && !errors.Is(err, context.Canceled) {
				logger.Error().Err(err).Msg("scan failed")
			}
		}
	}
}

// ---------- config ----------------------------------------------------------

func loadConfig() (config, error) {
	cfg := config{
		tickInterval:    30 * time.Second,
		scanWindow:      10 * time.Minute,
		threshold:       5,
		incidentRecency: 30 * time.Minute,
		tenantID:        envOr("TENANT_ID", "ubi"),
	}
	if v := os.Getenv("CLUSTER_TICK_INTERVAL_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("CLUSTER_TICK_INTERVAL_SECONDS must be a positive integer, got %q", v)
		}
		cfg.tickInterval = time.Duration(n) * time.Second
	}
	if v := os.Getenv("CLUSTER_WINDOW_MINUTES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("CLUSTER_WINDOW_MINUTES must be a positive integer, got %q", v)
		}
		cfg.scanWindow = time.Duration(n) * time.Minute
	}
	if v := os.Getenv("CLUSTER_THRESHOLD"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 2 {
			return cfg, fmt.Errorf("CLUSTER_THRESHOLD must be >= 2, got %q", v)
		}
		cfg.threshold = n
	}
	if v := os.Getenv("CLUSTER_INCIDENT_RECENCY_MINUTES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("CLUSTER_INCIDENT_RECENCY_MINUTES must be a positive integer, got %q", v)
		}
		cfg.incidentRecency = time.Duration(n) * time.Minute
	}
	return cfg, nil
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// ---------- detector --------------------------------------------------------

type detector struct {
	pool     *pgxpool.Pool
	producer *kafka.Producer
	logger   *zerolog.Logger
	cfg      config
}

type cluster struct {
	geoCity         string
	geoState        *string
	category        string
	product         *string
	ticketIDs       []uuid.UUID
	firstOpenedAt   time.Time
	detectionMethod string // "geo_time_cluster" | "transaction_ref_overlap"
	refKey          string // the shared transaction reference, for ref clusters ("" otherwise)
}

func (d *detector) scan(ctx context.Context) error {
	geo, err := d.findClusters(ctx)
	if err != nil {
		return fmt.Errorf("find clusters: %w", err)
	}
	ref, err := d.findRefClusters(ctx)
	if err != nil {
		return fmt.Errorf("find ref clusters: %w", err)
	}
	for _, c := range append(geo, ref...) {
		incidentID, isNew, customers, err := d.attachOrCreateIncident(ctx, c)
		if err != nil {
			d.logger.Error().Err(err).
				Str("detection_method", c.detectionMethod).
				Str("category", c.category).
				Msg("attach or create incident failed")
			continue
		}
		if err := d.publishEvent(ctx, incidentID, c, customers, isNew); err != nil {
			d.logger.Error().Err(err).
				Str("incident_id", incidentID.String()).
				Msg("publish incidents.detected failed")
			continue
		}
		d.logger.Info().
			Str("incident_id", incidentID.String()).
			Bool("new_incident", isNew).
			Str("detection_method", c.detectionMethod).
			Str("category", c.category).
			Int("tickets", len(c.ticketIDs)).
			Int("customers", customers).
			Msg("cluster handled")
	}
	return nil
}

func (d *detector) findClusters(ctx context.Context) ([]cluster, error) {
	rows, err := d.pool.Query(ctx, `
		WITH unclustered AS (
		    SELECT
		        t.id,
		        COALESCE(t.geo_city,  c.home_city)  AS geo_city,
		        COALESCE(t.geo_state, c.home_state) AS geo_state,
		        t.category,
		        t.product,
		        t.opened_at
		      FROM tickets t
		      JOIN customers c ON c.id = t.customer_id
		     WHERE t.opened_at >= NOW() - $1::interval
		       AND t.deleted_at  IS NULL
		       AND t.incident_id IS NULL
		       AND t.parent_ticket_id IS NULL
		       AND t.status      NOT IN ('merged','closed','resolved','withdrawn','rejected')
		       AND t.category    IS NOT NULL
		)
		SELECT geo_city,
		       max(geo_state)              AS geo_state,
		       category,
		       max(product)                AS product,
		       count(*)                    AS n,
		       array_agg(id ORDER BY opened_at) AS ticket_ids,
		       min(opened_at)              AS first_opened_at
		  FROM unclustered
		 WHERE geo_city IS NOT NULL
		 GROUP BY geo_city, category
		 HAVING count(*) >= $2`,
		intervalString(d.cfg.scanWindow), d.cfg.threshold,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	clusters := make([]cluster, 0, 4)
	for rows.Next() {
		var c cluster
		var ids []uuid.UUID
		if err := rows.Scan(
			&c.geoCity, &c.geoState, &c.category, &c.product,
			new(int), &ids, &c.firstOpenedAt,
		); err != nil {
			return nil, fmt.Errorf("scan cluster: %w", err)
		}
		c.ticketIDs = ids
		c.detectionMethod = detectionMethod // geo_time_cluster
		clusters = append(clusters, c)
	}
	return clusters, rows.Err()
}

// findRefClusters groups SINGLE-ISSUE tickets that cite the same transaction
// reference across >= threshold distinct customers within the scan window. A
// shared RRN/UTR is high-precision, so a low threshold (2) is safe. Multi-issue
// tickets (non-empty secondary_intents) are excluded — they must never be
// auto-grouped or auto-closed (design §6).
func (d *detector) findRefClusters(ctx context.Context) ([]cluster, error) {
	rows, err := d.pool.Query(ctx, `
		WITH refs AS (
		    SELECT t.id, t.customer_id, t.category, t.product, t.geo_city, t.geo_state, t.opened_at,
		           jsonb_array_elements_text(tr.classification->'entities'->'transaction_refs') AS ref
		      FROM tickets t
		      JOIN triage  tr ON tr.ticket_id = t.id
		     WHERE t.opened_at  >= NOW() - $1::interval
		       AND t.deleted_at IS NULL
		       AND t.incident_id IS NULL
		       AND t.parent_ticket_id IS NULL
		       AND t.status NOT IN ('merged','closed','resolved','withdrawn','rejected')
		       AND jsonb_array_length(COALESCE(tr.classification->'entities'->'transaction_refs','[]'::jsonb)) > 0
		       AND jsonb_array_length(COALESCE(tr.classification->'secondary_intents','[]'::jsonb)) = 0
		),
		norm AS (
		    -- Canonicalise the ref so the LLM's variants ("RRN 600..." vs "600...")
		    -- group together: drop non-alphanumerics, upper-case, strip a leading
		    -- label token. Grouping keys on nref; the raw ref is kept for display.
		    SELECT id, customer_id, category, product, geo_city, geo_state, opened_at, ref,
		           regexp_replace(upper(regexp_replace(ref, '[^A-Za-z0-9]', '', 'g')),
		                          '^(RRN|UTR|REF|TXN)', '') AS nref
		      FROM refs
		)
		SELECT min(ref)                               AS ref,
		       array_agg(DISTINCT id)                 AS ticket_ids,
		       (array_agg(category))[1]               AS category,
		       (array_agg(product))[1]                AS product,
		       COALESCE((array_agg(geo_city))[1], '') AS geo_city,
		       (array_agg(geo_state))[1]              AS geo_state,
		       min(opened_at)                         AS first_opened_at
		  FROM norm
		 WHERE nref <> ''
		 GROUP BY nref
		HAVING count(DISTINCT customer_id) >= $2`,
		intervalString(d.cfg.scanWindow), refThreshold,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	clusters := make([]cluster, 0, 4)
	for rows.Next() {
		var c cluster
		var ids []uuid.UUID
		if err := rows.Scan(
			&c.refKey, &ids, &c.category, &c.product, &c.geoCity, &c.geoState, &c.firstOpenedAt,
		); err != nil {
			return nil, fmt.Errorf("scan ref cluster: %w", err)
		}
		c.ticketIDs = ids
		c.detectionMethod = "transaction_ref_overlap"
		clusters = append(clusters, c)
	}
	return clusters, rows.Err()
}

// attachOrCreateIncident looks for an open incident covering the same
// (geo_city, category) within incidentRecency; if found, it appends the
// new tickets. Otherwise it inserts a fresh incident. Returns the
// incident's UUID, whether the incident was just created, and the
// number of distinct customers in the cluster.
func (d *detector) attachOrCreateIncident(
	ctx context.Context, c cluster,
) (uuid.UUID, bool, int, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, false, 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var incidentID uuid.UUID
	var isNew bool

	if c.detectionMethod == "transaction_ref_overlap" {
		// Ref groups are keyed on the shared transaction reference, not geo —
		// always a fresh incident (avoids two different refs collapsing into one;
		// late-attach of a stray same-ref ticket is a v1.1 item).
		isNew = true
	} else {
		err = tx.QueryRow(ctx, `
			SELECT id
			  FROM incidents
			 WHERE status IN ('open','investigating')
			   AND detection_method = $1
			   AND affected_category = $2
			   AND geo_city = $3
			   AND detected_at >= NOW() - $4::interval
			 ORDER BY detected_at DESC
			 LIMIT 1`,
			c.detectionMethod, c.category, c.geoCity, intervalString(d.cfg.incidentRecency),
		).Scan(&incidentID)
		if errors.Is(err, pgx.ErrNoRows) {
			isNew = true
		} else if err != nil {
			return uuid.Nil, false, 0, fmt.Errorf("lookup existing incident: %w", err)
		}
	}

	if isNew {
		severity := pickSeverity(len(c.ticketIDs))
		var rootCause *string
		if c.refKey != "" {
			s := "shared transaction reference: " + c.refKey
			rootCause = &s
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO incidents (
			    severity, status, affected_product, affected_category,
			    geo_city, geo_state, detection_method, root_cause_hypothesis,
			    first_ticket_at, detected_at, affected_ticket_count
			)
			VALUES ($1, 'open', $2, $3, $4, $5, $6, $7, $8, NOW(), 0)
			RETURNING id`,
			severity, c.product, c.category, c.geoCity, c.geoState, c.detectionMethod, rootCause, c.firstOpenedAt,
		).Scan(&incidentID)
		if err != nil {
			return uuid.Nil, false, 0, fmt.Errorf("insert incident: %w", err)
		}
	}

	tag, err := tx.Exec(ctx, `
		UPDATE tickets SET incident_id = $1
		 WHERE id = ANY($2) AND incident_id IS NULL`,
		incidentID, c.ticketIDs,
	)
	if err != nil {
		return uuid.Nil, false, 0, fmt.Errorf("link tickets: %w", err)
	}
	linked := int(tag.RowsAffected())
	if linked == 0 && isNew {
		// Edge case: another scanner attached the tickets between our
		// SELECT and UPDATE. Roll back the fresh incident so we don't
		// leave it orphan.
		return uuid.Nil, false, 0, fmt.Errorf("incident %s created but no tickets linked", incidentID)
	}

	// Maintain affected_ticket_count + affected_customer_count.
	var ticketCount, customerCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*)                          AS ticket_count,
		       count(DISTINCT customer_id)       AS customer_count
		  FROM tickets WHERE incident_id = $1`,
		incidentID,
	).Scan(&ticketCount, &customerCount); err != nil {
		return uuid.Nil, false, 0, fmt.Errorf("count incident tickets: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE incidents
		   SET affected_ticket_count   = $2,
		       affected_customer_count = $3,
		       updated_at = NOW()
		 WHERE id = $1`,
		incidentID, ticketCount, customerCount,
	); err != nil {
		return uuid.Nil, false, 0, fmt.Errorf("update incident counts: %w", err)
	}

	// Audit the cluster decision. System-scoped (no single ticket owns it);
	// the after_state names the incident + impact so it's reproducible.
	action := "incident_extended"
	if isNew {
		action = "incident_detected"
	}
	auditAfter, _ := json.Marshal(map[string]any{
		"incident_id":             incidentID.String(),
		"category":                c.category,
		"geo_city":                c.geoCity,
		"affected_ticket_count":   ticketCount,
		"affected_customer_count": customerCount,
		"linked_now":              linked,
	})
	if _, err := audit.AppendInTx(ctx, tx, audit.Event{
		Scope:      "system",
		ActorType:  "system",
		ActorID:    "cluster-detector",
		Action:     action,
		AfterState: auditAfter,
	}); err != nil {
		return uuid.Nil, false, 0, fmt.Errorf("audit incident: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, false, 0, fmt.Errorf("commit: %w", err)
	}
	return incidentID, isNew, customerCount, nil
}

// ---------- publish ---------------------------------------------------------

func (d *detector) publishEvent(
	ctx context.Context, incidentID uuid.UUID, c cluster, customers int, isNew bool,
) error {
	sample := c.ticketIDs
	if len(sample) > 10 {
		sample = sample[:10]
	}
	sampleStr := make([]string, len(sample))
	for i, id := range sample {
		sampleStr[i] = id.String()
	}
	now := time.Now().UTC()
	payload := map[string]any{
		"incident_id":              incidentID.String(),
		"severity":                 pickSeverity(len(c.ticketIDs)),
		"affected_product":         coalescePtrString(c.product, c.category),
		"affected_category":        c.category,
		"affected_ticket_count":    len(c.ticketIDs),
		"affected_customer_count":  customers,
		"sample_ticket_ids":        sampleStr,
		"pattern_detected_at":      now.Format(time.RFC3339),
		"first_ticket_at":          c.firstOpenedAt.UTC().Format(time.RFC3339),
		"detection_method":         detectionMethod,
		"new_incident":             isNew,
		"affected_geo": map[string]any{
			"city":  c.geoCity,
			"state": derefOrNil(c.geoState),
		},
	}
	envelope := map[string]any{
		"event_id":       uuid.NewString(),
		"event_type":     eventType,
		"schema_version": schemaVersion,
		"occurred_at":    now.Format(time.RFC3339),
		"produced_at":    now.Format(time.RFC3339),
		"produced_by":    serviceName,
		"trace_id":       uuid.NewString(),
		"correlation_id": incidentID.String(),
		"tenant_id":      d.cfg.tenantID,
		"payload":        payload,
	}
	body, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("marshal envelope: %w", err)
	}
	if err := d.producer.PublishBytes(ctx, eventTopic, incidentID.String(), body); err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	return nil
}

// ---------- helpers ---------------------------------------------------------

func pickSeverity(n int) string {
	switch {
	case n >= 50:
		return "P0"
	case n >= 20:
		return "P1"
	case n >= 10:
		return "P2"
	default:
		return "P3"
	}
}

func intervalString(d time.Duration) string {
	// e.g. "10 minutes" — Postgres accepts the standard interval input.
	return fmt.Sprintf("%d seconds", int(d.Seconds()))
}

func coalescePtrString(p *string, fallback string) string {
	if p != nil && *p != "" {
		return *p
	}
	return fallback
}

func derefOrNil(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}
