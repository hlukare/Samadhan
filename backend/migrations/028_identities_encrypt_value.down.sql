-- Reverse 028: restore plaintext identities.value (requires app.enc_key set
-- if the table has rows — the backfill decrypts value_enc).

ALTER TABLE identities ADD COLUMN value VARCHAR(255);

UPDATE identities SET
    value = pgp_sym_decrypt(value_enc, current_setting('app.enc_key'));

ALTER TABLE identities ALTER COLUMN value SET NOT NULL;

DROP INDEX IF EXISTS idx_identities_type_value;
ALTER TABLE identities DROP CONSTRAINT identities_customer_id_type_value_bidx_key;

ALTER TABLE identities
    ADD CONSTRAINT identities_customer_type_value_key
    UNIQUE (customer_id, type, value);
CREATE INDEX idx_identities_type_value ON identities(type, value);
CREATE INDEX idx_identities_phone_trgm ON identities USING gin (value gin_trgm_ops) WHERE type = 'phone';

ALTER TABLE identities
    DROP COLUMN value_enc,
    DROP COLUMN value_bidx;
