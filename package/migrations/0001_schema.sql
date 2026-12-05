-- Discovery sets start from a core file on a matter. Times are timestamptz (AGENTS.md).
CREATE TABLE sets (
  id TEXT PRIMARY KEY,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  source_file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  direction TEXT NOT NULL CHECK (direction IN ('requests_received', 'answers_received')),
  set_type TEXT NOT NULL CHECK (set_type IN ('interrogatories', 'requests_for_production', 'requests_for_admission', 'mixed', 'unknown')),
  type_override TEXT NULL CHECK (type_override IS NULL OR type_override IN ('interrogatories', 'requests_for_production', 'requests_for_admission', 'mixed')),
  status TEXT NOT NULL CHECK (status IN (
    'processing', 'ready', 'shared', 'in_progress', 'submitted', 'firm_reviewed',
    'attorney_approved', 'served', 'analyzing', 'analyzed', 'failed', 'source_trashed'
  )),
  title TEXT NOT NULL DEFAULT '',
  serving_party TEXT NOT NULL DEFAULT '',
  date_served DATE NULL,
  response_deadline DATE NULL,
  deadline_id TEXT NULL REFERENCES core.deadlines (id) ON DELETE RESTRICT,
  metadata JSONB NOT NULL DEFAULT '{}',
  shared_at TIMESTAMPTZ NULL,
  submitted_at TIMESTAMPTZ NULL,
  firm_review_done_at TIMESTAMPTZ NULL,
  attorney_approved_at TIMESTAMPTZ NULL,
  served_at TIMESTAMPTZ NULL,
  client_position_asked BOOLEAN NOT NULL DEFAULT false,
  party_role TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX sets_matter_idx ON sets (matter_id);
CREATE INDEX sets_deadline_idx ON sets (response_deadline) WHERE response_deadline IS NOT NULL;

CREATE TABLE set_texts (
  set_id TEXT PRIMARY KEY REFERENCES sets (id) ON DELETE CASCADE,
  definitions TEXT NOT NULL DEFAULT '',
  instructions TEXT NOT NULL DEFAULT '',
  markdown_body TEXT NOT NULL DEFAULT '',
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE questions (
  id TEXT PRIMARY KEY,
  set_id TEXT NOT NULL REFERENCES sets (id) ON DELETE CASCADE,
  number TEXT NOT NULL,
  sort_order INTEGER NOT NULL,
  item_type TEXT NOT NULL CHECK (item_type IN ('interrogatory', 'request_for_production', 'request_for_admission')),
  exact_text TEXT NOT NULL,
  plain_text TEXT NOT NULL DEFAULT '',
  sub_parts JSONB NOT NULL DEFAULT '[]',
  objection_flags TEXT[] NOT NULL DEFAULT '{}',
  answer_type TEXT NOT NULL DEFAULT 'text',
  validation_hint TEXT NOT NULL DEFAULT '',
  client_answer TEXT NOT NULL DEFAULT '',
  client_answer_files JSONB NOT NULL DEFAULT '[]',
  answer_state TEXT NOT NULL DEFAULT 'empty' CHECK (answer_state IN ('empty', 'draft', 'locked')),
  validation_status TEXT NULL CHECK (validation_status IS NULL OR validation_status IN ('pass', 'needs_attention', 'fail', 'unchecked')),
  validation_message TEXT NOT NULL DEFAULT '',
  validation_missing TEXT NOT NULL DEFAULT '',
  review_notes TEXT NOT NULL DEFAULT '',
  come_back BOOLEAN NOT NULL DEFAULT false,
  objection_text TEXT NOT NULL DEFAULT '',
  origin TEXT NOT NULL DEFAULT 'parser' CHECK (origin IN ('parser', 'staff')),
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  UNIQUE (set_id, number)
);

CREATE INDEX questions_set_idx ON questions (set_id, sort_order);

CREATE TABLE answer_history (
  id TEXT PRIMARY KEY,
  question_id TEXT NOT NULL REFERENCES questions (id) ON DELETE CASCADE,
  version_number INTEGER NOT NULL CHECK (version_number >= 1),
  answer_text TEXT NOT NULL,
  answer_files JSONB NOT NULL DEFAULT '[]',
  saved_by TEXT NOT NULL,
  validation_status TEXT NULL,
  validation_message TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL,
  UNIQUE (question_id, version_number)
);

CREATE TABLE firm_answers (
  id TEXT PRIMARY KEY,
  question_id TEXT NOT NULL REFERENCES questions (id) ON DELETE CASCADE,
  version_number INTEGER NOT NULL CHECK (version_number >= 1),
  answer_text TEXT NOT NULL,
  authored_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL,
  UNIQUE (question_id, version_number)
);

CREATE TABLE supplements (
  id TEXT PRIMARY KEY,
  set_id TEXT NOT NULL REFERENCES sets (id) ON DELETE CASCADE,
  question_id TEXT NOT NULL REFERENCES questions (id) ON DELETE CASCADE,
  answer_text TEXT NOT NULL DEFAULT '',
  answer_files JSONB NOT NULL DEFAULT '[]',
  reviewed_at TIMESTAMPTZ NULL,
  created_by TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE privilege_entries (
  id TEXT PRIMARY KEY,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  set_id TEXT NULL REFERENCES sets (id) ON DELETE CASCADE,
  question_id TEXT NULL REFERENCES questions (id) ON DELETE CASCADE,
  file_id TEXT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  description TEXT NOT NULL DEFAULT '',
  basis TEXT NOT NULL DEFAULT '',
  date_of_communication DATE NULL,
  authors TEXT NOT NULL DEFAULT '',
  recipients TEXT NOT NULL DEFAULT '',
  exhibit_number TEXT NOT NULL DEFAULT '',
  exhibit_ordinal INTEGER NULL,
  created_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX privilege_matter_idx ON privilege_entries (matter_id);

CREATE TABLE objections (
  id TEXT PRIMARY KEY,
  key TEXT NOT NULL UNIQUE,
  label TEXT NOT NULL,
  body TEXT NOT NULL,
  sort_order INTEGER NOT NULL DEFAULT 0,
  active BOOLEAN NOT NULL DEFAULT true,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE people_found (
  id TEXT PRIMARY KEY,
  set_id TEXT NOT NULL REFERENCES sets (id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('person', 'organization')),
  role_hint TEXT NOT NULL DEFAULT '',
  context TEXT NOT NULL DEFAULT '',
  contact_id TEXT NULL REFERENCES core.contacts (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE analyses (
  id TEXT PRIMARY KEY,
  set_id TEXT NOT NULL REFERENCES sets (id) ON DELETE CASCADE,
  pass TEXT NOT NULL CHECK (pass IN (
    'metadata', 'questions', 'validate', 'inventory', 'people',
    'sufficiency', 'consistency', 'candor', 'admissions'
  )),
  status TEXT NOT NULL CHECK (status IN ('running', 'done', 'failed')),
  result JSONB NOT NULL DEFAULT '{}',
  error_message TEXT NOT NULL DEFAULT '',
  started_at TIMESTAMPTZ NOT NULL,
  finished_at TIMESTAMPTZ NULL,
  UNIQUE (set_id, pass)
);

CREATE TABLE file_producibility (
  file_id TEXT PRIMARY KEY REFERENCES core.files (id) ON DELETE RESTRICT,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  status TEXT NOT NULL CHECK (status IN ('unreviewed', 'discoverable', 'privileged')),
  marked_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  marked_at TIMESTAMPTZ NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE exhibit_counters (
  matter_id TEXT PRIMARY KEY REFERENCES core.matters (id) ON DELETE RESTRICT,
  next_ordinal INTEGER NOT NULL DEFAULT 1 CHECK (next_ordinal >= 1),
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE exhibit_assignments (
  id TEXT PRIMARY KEY,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  ordinal INTEGER NOT NULL CHECK (ordinal >= 1),
  exhibit_number TEXT NOT NULL,
  stamped_file_id TEXT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  assigned_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  assigned_at TIMESTAMPTZ NOT NULL,
  cleared_at TIMESTAMPTZ NULL,
  UNIQUE (matter_id, ordinal),
  UNIQUE (matter_id, file_id)
);

CREATE TABLE recommendations (
  id TEXT PRIMARY KEY,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  status TEXT NOT NULL CHECK (status IN ('unreviewed', 'discoverable', 'privileged')),
  note TEXT NOT NULL DEFAULT '',
  recommended_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL,
  accepted_at TIMESTAMPTZ NULL,
  accepted_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT
);

CREATE TABLE productions (
  id TEXT PRIMARY KEY,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  name TEXT NOT NULL,
  bates_prefix TEXT NOT NULL,
  bates_start INTEGER NOT NULL,
  privilege_log_file_id TEXT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  served_at TIMESTAMPTZ NULL,
  created_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE production_items (
  id TEXT PRIMARY KEY,
  production_id TEXT NOT NULL REFERENCES productions (id) ON DELETE CASCADE,
  file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  position INTEGER NOT NULL,
  bates_number TEXT NOT NULL,
  stamped_file_id TEXT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  UNIQUE (production_id, position),
  UNIQUE (production_id, file_id)
);

CREATE TABLE templates (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('response', 'motion', 'letter')),
  name TEXT NOT NULL,
  file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  active BOOLEAN NOT NULL DEFAULT true,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE received_events (
  event_id TEXT PRIMARY KEY,
  action TEXT NOT NULL,
  record_id TEXT NOT NULL DEFAULT '',
  received_at TIMESTAMPTZ NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'done', 'failed')),
  attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt_at TIMESTAMPTZ NULL,
  last_error TEXT NOT NULL DEFAULT ''
);

CREATE INDEX received_events_claim_idx
  ON received_events (status, next_attempt_at, received_at);
