-- Slice B: record the agreement to answer the set without objections.
ALTER TABLE sets
  ADD COLUMN no_objections BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN no_objections_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  ADD COLUMN no_objections_at TIMESTAMPTZ NULL;
