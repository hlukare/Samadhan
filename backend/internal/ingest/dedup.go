// Package ingest holds the small set of helpers every channel adapter
// (WhatsApp, email, RBI CMS, future Twitter / IVR / OCR) shares:
// idempotent dedup-claim against `complaints_raw_dedup`, shadow logging
// for dropped events, and the canonical sha256-based dedup key (Ops
// Spec §1).
//
// The WhatsApp adapter inlines its own copies for historical reasons;
// new adapters should import this package.
package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
)

// DedupKey returns the canonical idempotency key for a raw event:
// sha256 hex of "<channel>:<external_id>".
func DedupKey(channel, externalID string) string {
	h := sha256.New()
	h.Write([]byte(channel))
	h.Write([]byte{':'})
	h.Write([]byte(externalID))
	return hex.EncodeToString(h.Sum(nil))
}

// ClaimDedupKey inserts into complaints_raw_dedup and reports whether
// this was the first time we saw the key. False = duplicate; caller
// should skip the Kafka publish and shadow-log instead.
func ClaimDedupKey(
	ctx context.Context, pool *pgxpool.Pool,
	key, channel, externalID string,
) (bool, error) {
	tag, err := pool.Exec(ctx, `
		INSERT INTO complaints_raw_dedup (dedup_key, channel, external_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (dedup_key) DO NOTHING`,
		key, channel, externalID,
	)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// RecordShadow writes a dropped raw event to complaints_shadow. Reasons
// must match the table's CHECK constraint
// ('duplicate','spam','rate_capped','auto_reply','attachment_rejected',
//  'not_a_complaint','unparseable'). Errors are logged but never
// propagated — shadow inserts are best-effort.
func RecordShadow(
	ctx context.Context, pool *pgxpool.Pool,
	channel, externalID, reason string, original any,
	logger *zerolog.Logger,
) {
	payload, err := json.Marshal(original)
	if err != nil {
		payload = []byte(`{}`)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO complaints_shadow (channel, external_id, reason, payload)
		VALUES ($1, NULLIF($2, ''), $3, $4::jsonb)`,
		channel, externalID, reason, payload,
	); err != nil {
		logger.Warn().Err(err).Str("channel", channel).Msg("shadow insert failed")
	}
}
