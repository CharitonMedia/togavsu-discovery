-- Deadlines for a set of requests received (slice A). The firm deadline stays the set's
-- response_deadline and its core deadline (sets.deadline_id). This table keeps what the
-- deadlines are counted from and the second core deadline, the one the client sees.
--
-- received_on is the served file's upload date in the firm's time zone. The served date
-- from the certificate of service stays sets.date_served; its method is service_method.
-- basis says which date the deadlines count from; basis_needs_pick is set when the two
-- dates differ and staff haven't picked. Each date keeps its calculated value beside a
-- staff override, with who changed it and when.
CREATE TABLE set_deadlines (
  set_id TEXT PRIMARY KEY REFERENCES sets (id) ON DELETE CASCADE,
  received_on DATE NULL,
  service_method TEXT NOT NULL DEFAULT ''
    CHECK (service_method IN ('', 'mail', 'electronic', 'hand', 'fax', 'other')),
  basis TEXT NOT NULL DEFAULT 'received' CHECK (basis IN ('received', 'served')),
  basis_needs_pick BOOLEAN NOT NULL DEFAULT false,
  basis_picked_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  basis_picked_at TIMESTAMPTZ NULL,
  firm_calculated DATE NULL,
  legacy_firm_due DATE NULL,
  firm_override DATE NULL,
  firm_override_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  firm_override_at TIMESTAMPTZ NULL,
  client_calculated DATE NULL,
  client_due_date DATE NULL,
  client_override DATE NULL,
  client_override_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  client_override_at TIMESTAMPTZ NULL,
  client_deadline_id TEXT NULL REFERENCES core.deadlines (id) ON DELETE RESTRICT,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX set_deadlines_pick_idx ON set_deadlines (set_id) WHERE basis_needs_pick;
