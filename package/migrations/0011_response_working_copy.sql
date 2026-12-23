-- Slice G (response): the response working copy, edits read back from it, and imports
-- of prior responses and supplements.

-- One row per response DOCX the module made into the matter. The newest row for a set
-- and kind is the working copy. version_id is the file version last read, so a
-- file.updated for a share or category change reads nothing.
CREATE TABLE response_copies (
  id TEXT PRIMARY KEY,
  set_id TEXT NOT NULL REFERENCES sets (id) ON DELETE CASCADE,
  file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  kind TEXT NOT NULL CHECK (kind IN ('response', 'supplemental')),
  version_id TEXT NOT NULL DEFAULT '',
  version_number INTEGER NOT NULL DEFAULT 0,
  version_at TIMESTAMPTZ NULL,
  final_pdf_file_id TEXT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  final_pdf_at TIMESTAMPTZ NULL,
  final_pdf_version_id TEXT NOT NULL DEFAULT '',
  read_status TEXT NOT NULL DEFAULT 'made' CHECK (read_status IN ('made', 'read', 'failed')),
  read_message TEXT NOT NULL DEFAULT '',
  last_read_at TIMESTAMPTZ NULL,
  created_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  UNIQUE (file_id)
);

CREATE INDEX response_copies_set_idx ON response_copies (set_id, kind, created_at DESC);

-- Each answer as the working copy last had it, and what the last read did with it:
-- unchanged, saved (a new firm answer version), kept_newer (a firm answer saved after
-- the file version stood), or unread (the answer's bookmark wasn't found).
CREATE TABLE response_copy_answers (
  copy_id TEXT NOT NULL REFERENCES response_copies (id) ON DELETE CASCADE,
  question_id TEXT NOT NULL REFERENCES questions (id) ON DELETE CASCADE,
  number TEXT NOT NULL,
  doc_text TEXT NOT NULL DEFAULT '',
  result TEXT NOT NULL DEFAULT 'unchanged' CHECK (result IN ('unchanged', 'saved', 'kept_newer', 'unread')),
  message TEXT NOT NULL DEFAULT '',
  updated_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (copy_id, question_id)
);

-- Where a firm answer version came from when it didn't come from the review screen:
-- edited in the working copy (document) or loaded from a prior response (imported).
CREATE TABLE response_answer_sources (
  firm_answer_id TEXT PRIMARY KEY REFERENCES firm_answers (id) ON DELETE CASCADE,
  source TEXT NOT NULL CHECK (source IN ('document', 'imported')),
  file_id TEXT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  file_version_id TEXT NOT NULL DEFAULT '',
  file_version_number INTEGER NOT NULL DEFAULT 0,
  edited_by TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL
);

-- An import of a prior response or a supplement: a preview staff check, then Load.
-- target is answers (firm answers) before the set is served and supplements after.
CREATE TABLE response_imports (
  id TEXT PRIMARY KEY,
  set_id TEXT NOT NULL REFERENCES sets (id) ON DELETE CASCADE,
  file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  file_name TEXT NOT NULL DEFAULT '',
  target TEXT NOT NULL CHECK (target IN ('answers', 'supplements')),
  status TEXT NOT NULL CHECK (status IN ('preview', 'loaded', 'discarded')),
  matches JSONB NOT NULL DEFAULT '[]',
  extra JSONB NOT NULL DEFAULT '[]',
  created_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL,
  loaded_by TEXT NULL,
  loaded_at TIMESTAMPTZ NULL
);

CREATE INDEX response_imports_set_idx ON response_imports (set_id, created_at DESC);

-- When staff last edited a supplement's firm text directly, so supplemental document
-- read-back never overwrites a newer manual edit.
ALTER TABLE supplements
  ADD COLUMN firm_text_updated_at TIMESTAMPTZ NULL;
