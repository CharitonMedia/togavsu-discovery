-- The setup checklist (slice K): firm templates as empty slots the firm fills, the
-- attorneys on the firm block, the caption layout, and the dates an admin checked a
-- group of settings.
--
-- Templates. Build 1 published response, motion and letter text it wrote into the firm
-- library on first use. No template ships now, so those rows stop counting: origin marks
-- them build1, and only templates the firm uploads (origin firm) are used. The old
-- library files stay in the core.
ALTER TABLE templates DROP CONSTRAINT IF EXISTS templates_kind_check;
ALTER TABLE templates
  ADD CONSTRAINT templates_kind_check CHECK (kind IN (
    'entry_of_appearance', 'notice_of_hearing', 'continuance', 'motion', 'letter',
    'response', 'supplemental', 'privilege_log')),
  ADD COLUMN origin TEXT NOT NULL DEFAULT 'build1' CHECK (origin IN ('build1', 'firm')),
  ADD COLUMN file_name TEXT NOT NULL DEFAULT '',
  ADD COLUMN fields TEXT[] NOT NULL DEFAULT '{}',
  ADD COLUMN uploaded_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT;

CREATE UNIQUE INDEX templates_one_active_idx ON templates (kind) WHERE active AND origin = 'firm';

-- The firm block's attorneys. Firm name, address, phone and email come from the core's
-- firm profile and are never copied here.
CREATE TABLE setup_attorneys (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  bar_number TEXT NOT NULL DEFAULT '',
  email TEXT NOT NULL DEFAULT '',
  phone TEXT NOT NULL DEFAULT '',
  sort_order INTEGER NOT NULL DEFAULT 0,
  updated_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  updated_at TIMESTAMPTZ NOT NULL
);

-- The caption layout the firm saved. One row; none until an admin saves one.
CREATE TABLE setup_caption (
  id TEXT PRIMARY KEY CHECK (id = 'firm'),
  layout TEXT NOT NULL CHECK (layout IN ('box', 'centered')),
  heading TEXT NOT NULL DEFAULT '',
  case_label TEXT NOT NULL DEFAULT '',
  upper_names BOOLEAN NOT NULL DEFAULT true,
  updated_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  updated_at TIMESTAMPTZ NOT NULL
);

-- A group of module settings an admin checked (deadlines, reminders), with the values
-- they saw.
CREATE TABLE setup_checks (
  item TEXT PRIMARY KEY,
  checked_values JSONB NOT NULL DEFAULT '{}',
  checked_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  checked_at TIMESTAMPTZ NOT NULL
);
