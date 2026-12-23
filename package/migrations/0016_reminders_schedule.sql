-- Slice L (reminders): reminders to the client before their due date, and sets started
-- automatically when Doc Tender files a matter document as discovery.

-- Staff can turn reminders off on one set. Who turned them off and when is kept.
ALTER TABLE sets
  ADD COLUMN reminders_off BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN reminders_off_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  ADD COLUMN reminders_off_at TIMESTAMPTZ NULL;

-- One row per reminder: remind_on is the firm day the reminder was due (the client due
-- date less days_before), so the reminder for a day can only ever be claimed once, by one
-- copy of the module. items is the open requests it listed; each channel keeps its status
-- and the plain sentence staff read. A channel whose status is failed is sent again on a
-- later check; a channel that went is never sent again for that day.
CREATE TABLE set_reminders (
  set_id TEXT NOT NULL REFERENCES sets (id) ON DELETE CASCADE,
  remind_on DATE NOT NULL,
  days_before INTEGER NOT NULL,
  due_on DATE NOT NULL,
  items JSONB NOT NULL DEFAULT '[]',
  email_status TEXT NOT NULL DEFAULT 'sending',
  email_message TEXT NOT NULL DEFAULT '',
  text_status TEXT NOT NULL DEFAULT 'sending',
  text_message TEXT NOT NULL DEFAULT '',
  sent_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (set_id, remind_on)
);

CREATE INDEX set_reminders_sent_idx ON set_reminders (set_id, sent_at DESC);

-- A set Discovery started because Doc Tender filed the file as discovery. One row per
-- file and direction, kept after staff delete the set, so a file filed as discovery
-- starts a set once and never again. The set waits for staff to check its type.
CREATE TABLE file_auto_starts (
  file_id TEXT NOT NULL REFERENCES core.files (id) ON DELETE RESTRICT,
  direction TEXT NOT NULL CHECK (direction IN ('requests_received', 'answers_received')),
  set_id TEXT NULL REFERENCES sets (id) ON DELETE SET NULL,
  started_at TIMESTAMPTZ NOT NULL,
  type_checked_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  type_checked_at TIMESTAMPTZ NULL,
  deleted_by TEXT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  deleted_at TIMESTAMPTZ NULL,
  PRIMARY KEY (file_id, direction)
);

CREATE UNIQUE INDEX file_auto_starts_set_idx ON file_auto_starts (set_id) WHERE set_id IS NOT NULL;

-- A core deadline Discovery still has to mark waived because staff deleted the set it
-- belonged to. The delete writes the row with the set's removal; the waiver is tried at
-- once, and a waiver that fails stays here for the hourly check to try again. The row
-- goes once the core marks the deadline waived or no longer has it. set_id and matter_id
-- name the deleted set and its matter for the record.
CREATE TABLE deadline_waivers (
  deadline_id TEXT PRIMARY KEY,
  set_id TEXT NOT NULL,
  matter_id TEXT NOT NULL REFERENCES core.matters (id) ON DELETE RESTRICT,
  requested_by TEXT NOT NULL REFERENCES core.users (id) ON DELETE RESTRICT,
  requested_at TIMESTAMPTZ NOT NULL,
  tries INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  last_tried_at TIMESTAMPTZ NULL
);

CREATE INDEX deadline_waivers_set_idx ON deadline_waivers (set_id);
