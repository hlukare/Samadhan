-- Revert 021. Will fail if any telegram rows exist (expected — dev rollback only).
ALTER TABLE channel_touches DROP CONSTRAINT IF EXISTS channel_touches_channel_check;
ALTER TABLE channel_touches ADD CONSTRAINT channel_touches_channel_check
    CHECK (channel IN ('whatsapp','email','ivr','rbi_cms','twitter','branch','letter','internet_banking','mobile_app','atm','sms','twitter_dm','ivr_callback'));

ALTER TABLE identities DROP CONSTRAINT IF EXISTS identities_type_check;
ALTER TABLE identities ADD CONSTRAINT identities_type_check
    CHECK (type IN ('phone','email','vpa','account_number','twitter_handle','branch_walk_in_id'));
