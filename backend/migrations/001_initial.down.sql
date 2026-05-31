-- Reverse of 001_initial.up.sql.
-- Nukes everything in the public schema. Used by `make reset` and CI teardown.

DROP SCHEMA public CASCADE;
CREATE SCHEMA public;
GRANT ALL ON SCHEMA public TO PUBLIC;
