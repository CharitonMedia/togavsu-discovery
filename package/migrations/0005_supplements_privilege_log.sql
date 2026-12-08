-- Firm review of a client supplement: the firm's version, notes and who marked it reviewed.
-- The client's own supplement text is never changed.
ALTER TABLE supplements
  ADD COLUMN firm_text TEXT NULL,
  ADD COLUMN firm_notes TEXT NOT NULL DEFAULT '',
  ADD COLUMN reviewed_by TEXT NULL;

-- One privilege log per matter. It takes the next exhibit number for the matter's side
-- the first time it is needed, and keeps it; every entry shows that number.
ALTER TABLE exhibit_counters
  ADD COLUMN privilege_log_number TEXT NULL,
  ADD COLUMN privilege_log_ordinal INTEGER NULL;
