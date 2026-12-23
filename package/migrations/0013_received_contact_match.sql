-- Answers received (slice I): remember whether Add as witness linked a person found to
-- a contact that already existed (the duplicate check) or made a new one, so the
-- people tab can show the check's result after the page reloads.
ALTER TABLE people_found
  ADD COLUMN contact_matched BOOLEAN NOT NULL DEFAULT false;
