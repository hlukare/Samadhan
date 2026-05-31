-- M19: dedup rules 1 + 2 (Ops Spec §3).
--
-- Adds the channel-native thread handle to tickets + channel_touches.
-- Populated at ingest time per-channel:
--   WhatsApp -> wa_id (customer phone, since each business number gives
--               one thread per customer)
--   email    -> first non-empty of In-Reply-To, last token of References
--   RBI CMS  -> cms_complaint_id
--
-- A partial index over open tickets only keeps the index slim and lets
-- the dedup-rule query stay a one-liner. We deliberately do NOT add a
-- channel column on tickets — our three channels' thread-id shapes don't
-- collide (phone digits / <message-id@host> / RBICMS-YYYY-NNNNNNN), so a
-- single index suffices. If a fourth channel ever overlaps, we'll add
-- tickets.origin_channel then.

ALTER TABLE channel_touches
    ADD COLUMN IF NOT EXISTS external_thread_id VARCHAR(255);

ALTER TABLE tickets
    ADD COLUMN IF NOT EXISTS external_thread_id VARCHAR(255);

COMMENT ON COLUMN tickets.external_thread_id IS
    'Channel-native conversation handle (WA wa_id / email In-Reply-To Message-Id / RBI CMS id). NULL for legacy rows. Ops Spec §3 Rule 2.';
COMMENT ON COLUMN channel_touches.external_thread_id IS
    'Same handle as tickets.external_thread_id; denormalised onto every inbound touch so the chain can be reconstructed after a merge.';

CREATE INDEX IF NOT EXISTS idx_tickets_open_thread
    ON tickets (external_thread_id)
    WHERE external_thread_id IS NOT NULL
      AND status NOT IN ('closed', 'resolved', 'merged');

CREATE INDEX IF NOT EXISTS idx_channel_touches_thread
    ON channel_touches (channel, external_thread_id)
    WHERE external_thread_id IS NOT NULL;
