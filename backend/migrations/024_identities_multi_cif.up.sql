-- Slice 3b (design §3): one phone/email can front several CIFs (shared family
-- number, joint holders). Replace the GLOBAL (type,value) uniqueness with a
-- PER-CUSTOMER one — a value may now map to multiple customers; identity-svc
-- resolution picks one deterministically and the auth handler considers all
-- CIFs behind the handle. Keep a plain index so (type,value) lookups stay fast.
ALTER TABLE identities DROP CONSTRAINT IF EXISTS identities_type_value_key;
-- Guarded so the migration is re-runnable (ADD CONSTRAINT has no IF NOT EXISTS).
DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'identities_customer_type_value_key') THEN
        ALTER TABLE identities ADD CONSTRAINT identities_customer_type_value_key UNIQUE (customer_id, type, value);
    END IF;
END $$;
CREATE INDEX IF NOT EXISTS idx_identities_type_value ON identities(type, value);
