-- Sequence used by ticket-svc to generate human-readable ticket numbers
-- of the form SAM-{year}-{nextval:06d}. Independent of the underlying UUID PK.

CREATE SEQUENCE IF NOT EXISTS ticket_no_seq AS INTEGER START WITH 1 MINVALUE 1;
