-- Slice H (production). Files staff attach to a request by hand, beside the client's
-- uploads, so the produced list per request shows both.
CREATE TABLE request_files (
  question_id TEXT NOT NULL REFERENCES questions (id) ON DELETE CASCADE,
  file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  attached_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  attached_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (question_id, file_id)
);

CREATE INDEX request_files_matter_idx ON request_files (matter_id);

-- Redacted copies the PDF module made through pdf.redact.v1. Each copy is a new core
-- file on the matter; the original is never changed. A production uses the newest copy.
CREATE TABLE redacted_copies (
  id TEXT PRIMARY KEY,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  redacted_file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  request_id TEXT NOT NULL UNIQUE,
  created_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL,
  CHECK (redacted_file_id <> file_id)
);

CREATE INDEX redacted_copies_file_idx ON redacted_copies (file_id, created_at DESC);

-- The file a production item was stamped from: the redacted copy when there was one.
-- file_id stays the original, whose producibility mark the production checked.
ALTER TABLE production_items
  ADD COLUMN source_file_id TEXT NULL REFERENCES core.files (id) ON DELETE RESTRICT;
