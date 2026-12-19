-- Slice B (setpage): the No objections needed switch on a set, and the client link
-- for a set until the core's portal link API (C2) serves a discovery link kind.

-- No objections needed: the firm agreed to answer this set without objections. Firm
-- review hides the objection picker and the export leaves objection text out.
ALTER TABLE sets
  ADD COLUMN no_objections BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN no_objections_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  ADD COLUMN no_objections_at TIMESTAMPTZ NULL;

-- One row per client link made for a set. At most one is active; Regenerate retires the
-- active row (superseded_at) and makes a new one, Revoke turns it off (revoked_at). A
-- client is refused a set whose links are all retired, revoked or past expires_at.
CREATE TABLE set_shares (
  id TEXT PRIMARY KEY,
  set_id TEXT NOT NULL REFERENCES sets (id) ON DELETE CASCADE,
  active BOOLEAN NOT NULL DEFAULT true,
  expires_at TIMESTAMPTZ NOT NULL,
  created_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL,
  superseded_at TIMESTAMPTZ NULL,
  revoked_at TIMESTAMPTZ NULL,
  revoked_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  last_opened_at TIMESTAMPTZ NULL
);

CREATE INDEX set_shares_set_idx ON set_shares (set_id, created_at);
CREATE UNIQUE INDEX set_shares_one_active ON set_shares (set_id) WHERE active;

-- Each outstanding items notice sent for a set: the open requests it listed and how each
-- channel went. Kept so staff can see what the client was last told.
CREATE TABLE set_notices (
  id TEXT PRIMARY KEY,
  set_id TEXT NOT NULL REFERENCES sets (id) ON DELETE CASCADE,
  items JSONB NOT NULL DEFAULT '[]',
  email_status TEXT NOT NULL DEFAULT '',
  text_status TEXT NOT NULL DEFAULT '',
  sent_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  sent_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX set_notices_set_idx ON set_notices (set_id, sent_at);
