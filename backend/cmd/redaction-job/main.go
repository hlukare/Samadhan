// redaction-job: the scheduled DPDP erasure sweep (Ops Spec §11.3).
//
// Run on demand or via cron. The job is a one-shot — it processes every
// customer whose erasure_requested_at <= NOW() - LEGAL_HOLD_DAYS and whose
// erasure_completed_at is still NULL, then exits.
//
// For each eligible customer, in a single transaction:
//   1. Lock the customer row (FOR UPDATE).
//   2. Wipe PII in channel_touches, draft_replies, tickets, customers.
//   3. Delete the customer's identities rows (PII keyed by value).
//   4. Stamp customers.erasure_completed_at = NOW() + soft-delete the row.
//   5. Append a system-scoped audit_events tombstone with the row counts;
//      one redaction_log row per (table, column-batch) links to it.
//
// Env vars:
//   POSTGRES_DSN      required
//   LEGAL_HOLD_DAYS   integer ≥ 0; defaults to 0 (immediate redaction for demo)
//   BATCH_LIMIT       integer > 0; defaults to 100 (max customers per run)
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
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/storage"
)

const (
	defaultLegalHoldDays = 0
	defaultBatchLimit    = 100
)

type config struct {
	legalHoldDays int
	batchLimit    int
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New("redaction-job")
	cfg, err := loadConfig()
	if err != nil {
		logger.Fatal().Err(err).Msg("load config")
	}

	pool, err := db.NewPool(ctx)
	if err != nil {
		logger.Fatal().Err(err).Msg("postgres pool")
	}
	defer pool.Close()

	// P1b: best-effort MinIO client for attachment-blob deletion. Optional
	// — when env is missing we still complete the Postgres sweep and log
	// warnings; the bucket lifecycle policy is the safety net.
	var store *storage.Client
	if scfg, sErr := storage.FromEnv(); sErr == nil {
		if c, cErr := storage.New(scfg); cErr == nil {
			store = c
		} else {
			logger.Warn().Err(cErr).Msg("storage client init; attachment objects will not be deleted")
		}
	} else {
		logger.Warn().Err(sErr).Msg("MINIO_* env vars missing; attachment objects will not be deleted")
	}

	eligible, err := findEligible(ctx, pool, cfg)
	if err != nil {
		logger.Fatal().Err(err).Msg("find eligible customers")
	}
	if len(eligible) == 0 {
		logger.Info().Int("legal_hold_days", cfg.legalHoldDays).Msg("no customers eligible for redaction")
		return
	}
	logger.Info().Int("count", len(eligible)).Msg("redacting customers")

	processed, failed := 0, 0
	for _, customerID := range eligible {
		if err := redactCustomer(ctx, pool, store, &logger, customerID); err != nil {
			logger.Error().Err(err).Str("customer_id", customerID.String()).Msg("redact failed")
			failed++
			continue
		}
		processed++
	}
	logger.Info().Int("processed", processed).Int("failed", failed).Msg("redaction-job done")
	if failed > 0 {
		os.Exit(1)
	}
}

func loadConfig() (config, error) {
	cfg := config{legalHoldDays: defaultLegalHoldDays, batchLimit: defaultBatchLimit}
	if v := os.Getenv("LEGAL_HOLD_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return config{}, fmt.Errorf("LEGAL_HOLD_DAYS must be a non-negative integer, got %q", v)
		}
		cfg.legalHoldDays = n
	}
	if v := os.Getenv("BATCH_LIMIT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return config{}, fmt.Errorf("BATCH_LIMIT must be a positive integer, got %q", v)
		}
		cfg.batchLimit = n
	}
	return cfg, nil
}

// findEligible returns the customer IDs whose erasure window has elapsed
// and whose redaction hasn't yet run. Ordered FIFO by request time.
func findEligible(ctx context.Context, pool *pgxpool.Pool, cfg config) ([]uuid.UUID, error) {
	rows, err := pool.Query(ctx, `
		SELECT id
		  FROM customers
		 WHERE erasure_requested_at IS NOT NULL
		   AND erasure_completed_at IS NULL
		   AND erasure_requested_at <= NOW() - make_interval(days => $1)
		 ORDER BY erasure_requested_at
		 LIMIT $2`,
		cfg.legalHoldDays, cfg.batchLimit,
	)
	if err != nil {
		return nil, fmt.Errorf("query eligible: %w", err)
	}
	defer rows.Close()

	out := make([]uuid.UUID, 0, cfg.batchLimit)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan id: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// redactCounts holds the row counts emitted by a single customer's sweep.
// Used twice: in the audit_events.after_state payload and as the source of
// redaction_log entries.
type redactCounts struct {
	ChannelTouches int64
	DraftReplies   int64
	Tickets        int64
	Identities     int64
	Customers      int64
}

const (
	redactionSentinel = "[REDACTED]"
	emptyJSONB        = "{}"
	emptyJSONBArr     = "[]"
)

// redactCustomer is the per-customer transactional sweep. Everything below
// either commits atomically or rolls back — partial redactions are not a
// valid state.
//
// MinIO blob deletion runs AFTER the DB commit, on best effort. A failed
// delete is logged and contributes a redaction_log row with kind=
// `object_delete_failed`; the customer is still marked redacted because the
// DPDP request has been honoured at the row level. The bucket lifecycle
// rule + operator alerting cover residual cleanup.
func redactCustomer(
	ctx context.Context, pool *pgxpool.Pool, store *storage.Client,
	logger *zerolog.Logger, customerID uuid.UUID,
) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock the customer; if it's already completed (raced with another run),
	// bail out clean.
	var alreadyCompleted *time.Time
	err = tx.QueryRow(ctx,
		`SELECT erasure_completed_at FROM customers WHERE id = $1 FOR UPDATE`,
		customerID,
	).Scan(&alreadyCompleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("customer disappeared during sweep")
	}
	if err != nil {
		return fmt.Errorf("lock customer: %w", err)
	}
	if alreadyCompleted != nil {
		logger.Info().Str("customer_id", customerID.String()).Msg("already redacted; skip")
		return tx.Rollback(ctx)
	}

	// P1b: harvest MinIO attachment URIs BEFORE the wipe so we can clean
	// up blobs after commit.
	attachmentURIs, harvestErr := harvestAttachmentURIs(ctx, tx, customerID)
	if harvestErr != nil {
		return fmt.Errorf("harvest attachment URIs: %w", harvestErr)
	}

	counts, err := wipeCustomerPII(ctx, tx, customerID)
	if err != nil {
		return fmt.Errorf("wipe: %w", err)
	}

	after, _ := json.Marshal(map[string]any{
		"customer_id":         customerID.String(),
		"channel_touches":     counts.ChannelTouches,
		"draft_replies":       counts.DraftReplies,
		"tickets":             counts.Tickets,
		"identities_deleted":  counts.Identities,
		"customers_redacted":  counts.Customers,
	})
	ev, err := audit.AppendInTx(ctx, tx, audit.Event{
		Scope:      "system",
		ActorType:  "system",
		ActorID:    "redaction-job",
		Action:     "pii_redaction",
		AfterState: after,
		Reason:     fmt.Sprintf("DPDP erasure sweep for customer %s", customerID),
	})
	if err != nil {
		return fmt.Errorf("audit append: %w", err)
	}

	if err := writeRedactionLog(ctx, tx, customerID, ev.ID, counts); err != nil {
		return fmt.Errorf("redaction_log: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	// P1b: after the DB commit, sweep the corresponding MinIO objects.
	// Each delete records a redaction_log row outside the tx so even
	// partial failures leave a forensic trail.
	objDeleted, objFailed := deleteAttachmentObjects(ctx, pool, store, logger, customerID, ev.ID, attachmentURIs)

	logger.Info().
		Str("customer_id", customerID.String()).
		Str("audit_event_id", ev.ID.String()).
		Int64("channel_touches", counts.ChannelTouches).
		Int64("draft_replies", counts.DraftReplies).
		Int64("tickets", counts.Tickets).
		Int64("identities", counts.Identities).
		Int("objects_deleted", objDeleted).
		Int("objects_failed", objFailed).
		Msg("customer redacted")
	return nil
}

// harvestAttachmentURIs collects every s3:// URI referenced by the
// customer's channel_touches.attachments JSONB arrays. Uses jsonb_array_
// elements to flatten in SQL; returns a deduplicated slice (same SHA-256
// can appear under multiple touches when a customer re-sent the same file).
func harvestAttachmentURIs(ctx context.Context, tx pgx.Tx, customerID uuid.UUID) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT a->>'uri'
		  FROM channel_touches ct
		  JOIN tickets t ON t.id = ct.ticket_id
		  CROSS JOIN LATERAL jsonb_array_elements(ct.attachments) AS a
		 WHERE t.customer_id = $1
		   AND a ? 'uri'`,
		customerID,
	)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	uris := make([]string, 0, 8)
	for rows.Next() {
		var uri string
		if err := rows.Scan(&uri); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		if uri != "" {
			uris = append(uris, uri)
		}
	}
	return uris, rows.Err()
}

// deleteAttachmentObjects deletes each MinIO object referenced by URIs
// and records a redaction_log row per outcome. Returns (deleted, failed)
// counts for the structured log.
//
// We log success and failure to the same table with distinct kinds so a
// compliance dashboard can compute completeness without rejoining MinIO.
func deleteAttachmentObjects(
	ctx context.Context, pool *pgxpool.Pool, store *storage.Client,
	logger *zerolog.Logger,
	customerID, auditEventID uuid.UUID, uris []string,
) (deleted, failed int) {
	if len(uris) == 0 {
		return 0, 0
	}
	if store == nil {
		// No store configured — log every URI as a failure so the trail is
		// honest about what didn't run.
		for _, uri := range uris {
			recordRedactionLogObject(ctx, pool, logger, customerID, auditEventID, uri, "object_delete_skipped")
		}
		return 0, len(uris)
	}
	for _, uri := range uris {
		_, key, err := storage.ParseObjectURI(uri)
		if err != nil {
			logger.Warn().Err(err).Str("uri", uri).Msg("attachment URI parse failed")
			recordRedactionLogObject(ctx, pool, logger, customerID, auditEventID, uri, "object_delete_failed")
			failed++
			continue
		}
		if err := store.Delete(ctx, key); err != nil {
			logger.Warn().Err(err).Str("key", key).Msg("minio delete failed")
			recordRedactionLogObject(ctx, pool, logger, customerID, auditEventID, uri, "object_delete_failed")
			failed++
			continue
		}
		recordRedactionLogObject(ctx, pool, logger, customerID, auditEventID, uri, "object_deleted")
		deleted++
	}
	return deleted, failed
}

// recordRedactionLogObject writes a single MinIO outcome row. table_name is
// the synthetic "minio:samadhan" bucket so downstream queries can group on
// it; column_name carries the object key for forensic lookups.
func recordRedactionLogObject(
	ctx context.Context, pool *pgxpool.Pool, logger *zerolog.Logger,
	customerID, auditEventID uuid.UUID, uri, kind string,
) {
	bucket, key, _ := storage.ParseObjectURI(uri)
	tbl := "minio:" + bucket
	if bucket == "" {
		tbl = "minio:unknown"
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO redaction_log
		    (customer_id, table_name, column_name, redaction_kind, rows_affected, audit_event_id)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		customerID, tbl, key, kind, 1, auditEventID,
	); err != nil {
		logger.Warn().Err(err).Str("uri", uri).Msg("redaction_log insert failed")
	}
}

// wipeCustomerPII issues the UPDATE/DELETE statements in a fixed order.
// Order: leaf data (touches, drafts) -> parent (tickets) -> identifying
// (identities, customers). Counts are returned for the audit + redaction_log
// payloads.
func wipeCustomerPII(ctx context.Context, tx pgx.Tx, customerID uuid.UUID) (redactCounts, error) {
	var c redactCounts

	tag, err := tx.Exec(ctx, `
		UPDATE channel_touches
		   SET raw_content  = $2,
		       raw_metadata = $3::jsonb,
		       attachments  = $4::jsonb
		 WHERE ticket_id IN (SELECT id FROM tickets WHERE customer_id = $1)`,
		customerID, redactionSentinel, emptyJSONB, emptyJSONBArr,
	)
	if err != nil {
		return c, fmt.Errorf("wipe channel_touches: %w", err)
	}
	c.ChannelTouches = tag.RowsAffected()

	tag, err = tx.Exec(ctx, `
		UPDATE draft_replies
		   SET body        = $2,
		       subject     = NULL,
		       agent_trace = NULL
		 WHERE ticket_id IN (SELECT id FROM tickets WHERE customer_id = $1)`,
		customerID, redactionSentinel,
	)
	if err != nil {
		return c, fmt.Errorf("wipe draft_replies: %w", err)
	}
	c.DraftReplies = tag.RowsAffected()

	tag, err = tx.Exec(ctx, `
		UPDATE tickets
		   SET resolution_summary = NULL,
		       geo_city           = NULL,
		       geo_state          = NULL
		 WHERE customer_id = $1`,
		customerID,
	)
	if err != nil {
		return c, fmt.Errorf("wipe tickets: %w", err)
	}
	c.Tickets = tag.RowsAffected()

	tag, err = tx.Exec(ctx,
		`DELETE FROM identities WHERE customer_id = $1`, customerID,
	)
	if err != nil {
		return c, fmt.Errorf("delete identities: %w", err)
	}
	c.Identities = tag.RowsAffected()

	// Customers: wipe display fields, stamp completion, soft-delete the row.
	// cif is left intact — it's a bank reference number, not consumer PII,
	// and it's needed for audit references.
	tag, err = tx.Exec(ctx, `
		UPDATE customers
		   SET name                 = NULL,
		       home_city            = NULL,
		       home_state           = NULL,
		       created_via          = NULL,
		       erasure_completed_at = NOW(),
		       deleted_at           = NOW()
		 WHERE id = $1`,
		customerID,
	)
	if err != nil {
		return c, fmt.Errorf("wipe customer master: %w", err)
	}
	c.Customers = tag.RowsAffected()

	return c, nil
}

// writeRedactionLog records one row per (table, column-batch) wiped so the
// forensic trail has structured data, not just an audit JSON blob.
func writeRedactionLog(ctx context.Context, tx pgx.Tx, customerID, auditEventID uuid.UUID, c redactCounts) error {
	entries := []struct {
		table  string
		column *string
		kind   string
		rows   int64
	}{
		{"channel_touches", ptr("raw_content"), "field_wipe", c.ChannelTouches},
		{"channel_touches", ptr("raw_metadata"), "field_wipe", c.ChannelTouches},
		{"channel_touches", ptr("attachments"), "field_wipe", c.ChannelTouches},
		{"draft_replies", ptr("body"), "field_wipe", c.DraftReplies},
		{"draft_replies", ptr("subject"), "field_wipe", c.DraftReplies},
		{"draft_replies", ptr("agent_trace"), "field_wipe", c.DraftReplies},
		{"tickets", ptr("resolution_summary"), "field_wipe", c.Tickets},
		{"tickets", ptr("geo_city"), "field_wipe", c.Tickets},
		{"tickets", ptr("geo_state"), "field_wipe", c.Tickets},
		{"identities", nil, "row_delete", c.Identities},
		{"customers", ptr("name"), "field_wipe", c.Customers},
		{"customers", ptr("home_city"), "field_wipe", c.Customers},
		{"customers", ptr("home_state"), "field_wipe", c.Customers},
		{"customers", ptr("created_via"), "field_wipe", c.Customers},
	}
	for _, e := range entries {
		if e.rows == 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO redaction_log
			    (customer_id, table_name, column_name, redaction_kind, rows_affected, audit_event_id)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			customerID, e.table, e.column, e.kind, e.rows, auditEventID,
		); err != nil {
			return fmt.Errorf("insert redaction_log %s.%v: %w", e.table, e.column, err)
		}
	}
	return nil
}

func ptr[T any](v T) *T { return &v }
