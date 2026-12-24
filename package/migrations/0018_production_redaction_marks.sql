-- Slice H (production). Files marked Needs redaction, with who set the mark and when. It is
-- separate from the producibility mark, and taking it off removes the row. While a file has
-- the mark and no redacted copy, a production or exhibit stamp that includes it is refused.
CREATE TABLE redaction_marks (
  file_id TEXT PRIMARY KEY REFERENCES core.files (id) ON DELETE RESTRICT,
  marked_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  marked_at TIMESTAMPTZ NOT NULL
);
