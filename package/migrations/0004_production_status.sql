-- Productions that fail mid-publish are marked failed so their Bates ranges are released.
ALTER TABLE productions
  ADD COLUMN status TEXT NOT NULL DEFAULT 'active'
  CHECK (status IN ('active', 'failed'));
