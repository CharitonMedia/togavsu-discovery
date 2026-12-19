-- Slice K2 (checklists): firm checklists, checklist sets on a matter, and courts' local rules.

-- A firm checklist, read from a dropped .txt or .ts file. The file is read as data and
-- never run; only the title and items it holds are kept. A draft is an upload waiting
-- for its preview to be saved; a draft that replaces a saved checklist names it.
CREATE TABLE checklists (
  id TEXT PRIMARY KEY,
  title TEXT NOT NULL,
  items JSONB NOT NULL DEFAULT '[]',
  source_name TEXT NOT NULL DEFAULT '',
  source_kind TEXT NOT NULL CHECK (source_kind IN ('txt', 'ts')),
  state TEXT NOT NULL CHECK (state IN ('draft', 'saved')),
  replaces_id TEXT NULL REFERENCES checklists (id) ON DELETE CASCADE,
  created_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX checklists_state_idx ON checklists (state, title);

-- A checklist put on a matter is a set of type checklist with no source file: its
-- requests are the checklist's items. Every other set still needs its served file.
ALTER TABLE sets ALTER COLUMN source_file_id DROP NOT NULL;
ALTER TABLE sets DROP CONSTRAINT IF EXISTS sets_set_type_check;
ALTER TABLE sets ADD CONSTRAINT sets_set_type_check CHECK (set_type IN (
  'interrogatories', 'requests_for_production', 'requests_for_admission', 'mixed', 'unknown', 'checklist'
));
ALTER TABLE sets ADD CONSTRAINT sets_source_file_needed CHECK (source_file_id IS NOT NULL OR set_type = 'checklist');
ALTER TABLE sets ADD COLUMN checklist_id TEXT NULL REFERENCES checklists (id) ON DELETE SET NULL;

ALTER TABLE questions DROP CONSTRAINT IF EXISTS questions_item_type_check;
ALTER TABLE questions ADD CONSTRAINT questions_item_type_check CHECK (item_type IN (
  'interrogatory', 'request_for_production', 'request_for_admission', 'checklist_item'
));

-- A court's local rules, named by the court's name and county the way the core stores a
-- matter's court. court_key is the name in lower case with single spaces; county_id is
-- the core county's id (counties are not a record a module can link to), or empty for
-- rules that apply in any county. The source is a core file: plain text is read as it
-- is, a PDF or DOCX through its Doc Tender Markdown copy.
CREATE TABLE local_rule_courts (
  id TEXT PRIMARY KEY,
  court TEXT NOT NULL,
  court_key TEXT NOT NULL,
  county_id TEXT NOT NULL DEFAULT '',
  county_name TEXT NOT NULL DEFAULT '',
  source_file_id TEXT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  source_name TEXT NOT NULL DEFAULT '',
  source_kind TEXT NOT NULL CHECK (source_kind IN ('text', 'markdown')),
  status TEXT NOT NULL CHECK (status IN ('waiting', 'parsed', 'failed')),
  parsed_by TEXT NOT NULL DEFAULT '' CHECK (parsed_by IN ('', 'ai', 'rules')),
  message TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  UNIQUE (court_key, county_id)
);

-- One numbered rule with its heading, text and topic tags (discovery, deadlines,
-- motions_to_compel, meet_and_confer, other). A reference only: nothing in the module
-- changes a deadline, template or document because of a local rule.
CREATE TABLE local_rules (
  id TEXT PRIMARY KEY,
  court_id TEXT NOT NULL REFERENCES local_rule_courts (id) ON DELETE CASCADE,
  sort_order INTEGER NOT NULL,
  number TEXT NOT NULL,
  heading TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL DEFAULT '',
  topics TEXT[] NOT NULL DEFAULT '{}',
  created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX local_rules_court_idx ON local_rules (court_id, sort_order);
