-- Best-effort reverse: fails if a value now maps to multiple customers (the
-- whole point of the up migration). Dedupe first if rolling back.
DROP INDEX IF EXISTS idx_identities_type_value;
ALTER TABLE identities DROP CONSTRAINT IF EXISTS identities_customer_type_value_key;
ALTER TABLE identities ADD CONSTRAINT identities_type_value_key UNIQUE (type, value);
