-- Reverse 029: restore plaintext beneficiary_account + verified_account
-- (requires app.enc_key set if the tables have rows — the backfill decrypts).

ALTER TABLE mock_transactions ADD COLUMN beneficiary_account VARCHAR(20);

UPDATE mock_transactions SET
    beneficiary_account = pgp_sym_decrypt(beneficiary_account_enc, current_setting('app.enc_key'))
 WHERE beneficiary_account_enc IS NOT NULL;

ALTER TABLE mock_transactions
    DROP COLUMN beneficiary_account_enc,
    DROP COLUMN beneficiary_account_bidx;

ALTER TABLE auth_challenges ADD COLUMN verified_account VARCHAR(40);

UPDATE auth_challenges SET
    verified_account = pgp_sym_decrypt(verified_account_enc, current_setting('app.enc_key'))
 WHERE verified_account_enc IS NOT NULL;

ALTER TABLE auth_challenges DROP COLUMN verified_account_enc;
