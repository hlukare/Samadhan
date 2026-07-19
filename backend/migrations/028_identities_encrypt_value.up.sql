-- Encrypt identities.value at rest (PII: phone/email/vpa/account_number).
--
-- value_enc  = pgp_sym_encrypt(plaintext, app.enc_key)  — ciphertext on disk
-- value_bidx = hmac(plaintext, app.enc_key, 'sha256')   — deterministic blind
--              index for equality lookup + per-customer uniqueness
--
-- REQUIRES the app.enc_key GUC to be set before running if the table has rows
-- (the backfill decrypts/encrypts with it):  SET app.enc_key = '<key>';
-- Fresh installs apply schema.sql (no rows) so the backfill is a no-op.
--
-- Idempotent: guarded so a partial earlier run (columns added but the
-- constraint not yet swapped) re-applies cleanly.

ALTER TABLE identities ADD COLUMN IF NOT EXISTS value_enc  BYTEA;
ALTER TABLE identities ADD COLUMN IF NOT EXISTS value_bidx BYTEA;

-- Backfill only while the plaintext column still exists and rows are unmigrated.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.columns
               WHERE table_name = 'identities' AND column_name = 'value') THEN
        UPDATE identities SET
            value_enc  = pgp_sym_encrypt(value, current_setting('app.enc_key')),
            value_bidx = hmac(value, current_setting('app.enc_key'), 'sha256')
         WHERE value_enc IS NULL OR value_bidx IS NULL;
    END IF;
END $$;

ALTER TABLE identities ALTER COLUMN value_enc  SET NOT NULL;
ALTER TABLE identities ALTER COLUMN value_bidx SET NOT NULL;

DROP INDEX IF EXISTS idx_identities_phone_trgm;
DROP INDEX IF EXISTS idx_identities_type_value;

-- The plaintext unique constraint was created by migration 024 as
-- identities_customer_type_value_key. Drop that real name (and the
-- auto-generated name, whichever this install happens to carry).
ALTER TABLE identities DROP CONSTRAINT IF EXISTS identities_customer_type_value_key;
ALTER TABLE identities DROP CONSTRAINT IF EXISTS identities_customer_id_type_value_key;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint
                   WHERE conname = 'identities_customer_id_type_value_bidx_key') THEN
        ALTER TABLE identities
            ADD CONSTRAINT identities_customer_id_type_value_bidx_key
            UNIQUE (customer_id, type, value_bidx);
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_identities_type_value ON identities(type, value_bidx);

ALTER TABLE identities DROP COLUMN IF EXISTS value;
