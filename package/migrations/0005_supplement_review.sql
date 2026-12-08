-- Firm review of a client supplement: the firm's version, notes and who marked it reviewed.
-- The client's own supplement text is never changed.
ALTER TABLE supplements
  ADD COLUMN firm_text TEXT NULL,
  ADD COLUMN firm_notes TEXT NOT NULL DEFAULT '',
  ADD COLUMN reviewed_by TEXT NULL;
