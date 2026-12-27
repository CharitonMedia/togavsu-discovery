-- C01: the split's quality is read with the requests and kept on the set, so an empty or
-- partial parse is flagged for correction before the set is shared with the client or
-- finalized, and the firm's review of the requests is stamped once. parse_flag is '' when
-- the split read the document completely, 'empty' when it read no requests, and 'partial'
-- when numbered request lines went untaken (their numbers in parse_missed).
ALTER TABLE sets
  ADD COLUMN parse_flag TEXT NOT NULL DEFAULT '' CHECK (parse_flag IN ('', 'empty', 'partial')),
  ADD COLUMN parse_missed TEXT[] NOT NULL DEFAULT '{}',
  ADD COLUMN parse_reviewed_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  ADD COLUMN parse_reviewed_at TIMESTAMPTZ NULL;
