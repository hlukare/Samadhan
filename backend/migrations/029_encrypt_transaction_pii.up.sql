-- Encrypt transaction-side PII at rest:
--   mock_transactions.beneficiary_account  → _enc (pgp_sym_encrypt) + _bidx (hmac)
--   auth_challenges.verified_account        → _enc (pgp_sym_encrypt, write-only)
--
-- beneficiary_account needs a blind index because the root-cause cluster query
-- (gateway/trends.go) GROUPs failed credits by beneficiary. verified_account is
-- never searched, so it gets ciphertext only. beneficiary_ifsc stays plaintext
-- (public bank-branch routing code, not personal data).
--
-- REQUIRES app.enc_key set before running if the tables have rows:
--   SET app.enc_key = '<key>';
--
-- Idempotent: guarded so a re-run after a partial apply is safe.

ALTER TABLE mock_transactions ADD COLUMN IF NOT EXISTS beneficiary_account_enc  BYTEA;
ALTER TABLE mock_transactions ADD COLUMN IF NOT EXISTS beneficiary_account_bidx BYTEA;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.columns
               WHERE table_name = 'mock_transactions' AND column_name = 'beneficiary_account') THEN
        UPDATE mock_transactions SET
            beneficiary_account_enc  = pgp_sym_encrypt(beneficiary_account, current_setting('app.enc_key')),
            beneficiary_account_bidx = hmac(beneficiary_account, current_setting('app.enc_key'), 'sha256')
         WHERE beneficiary_account IS NOT NULL
           AND (beneficiary_account_enc IS NULL OR beneficiary_account_bidx IS NULL);
    END IF;
END $$;

ALTER TABLE mock_transactions DROP COLUMN IF EXISTS beneficiary_account;

ALTER TABLE auth_challenges ADD COLUMN IF NOT EXISTS verified_account_enc BYTEA;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.columns
               WHERE table_name = 'auth_challenges' AND column_name = 'verified_account') THEN
        UPDATE auth_challenges SET
            verified_account_enc = pgp_sym_encrypt(verified_account, current_setting('app.enc_key'))
         WHERE verified_account IS NOT NULL
           AND verified_account_enc IS NULL;
    END IF;
END $$;

ALTER TABLE auth_challenges DROP COLUMN IF EXISTS verified_account;
