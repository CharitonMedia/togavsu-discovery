-- C02: a late override is a change past the deadline it would displace (a client
-- deadline past the firm deadline, or a firm deadline before a client deadline the set
-- already carries). It needs a deliberate acknowledgement and a recorded reason; the
-- reason is kept beside the override's who and when.
ALTER TABLE set_deadlines
  ADD COLUMN firm_override_reason TEXT NULL,
  ADD COLUMN client_override_reason TEXT NULL;
